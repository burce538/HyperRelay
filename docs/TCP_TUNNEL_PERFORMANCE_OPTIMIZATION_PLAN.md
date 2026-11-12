# 四种物理隧道的 TCP 性能优化方案

2026-11-05。状态：**TC01～TC06已实施/原环境发布/短验收，23项TCP/UDP测量完成；UDP350M/1G目标容量因输入不足尚未通过。后续WS写缓冲和TC07 HTTP空闲槽修复均已发布验证**。目标是在现有 Go 架构、原四槽物理池内，减少 TCP 复制、逐帧提交和调度成本；保持授权、双向实际转发计费、限速、半关闭、资源有界和故障隔离。本文承接 HP/UB 优化，不重做已经完成的工作。结果见[实施与性能记录](refactor/HP06/TCP_OPTIMIZATION_RESULTS.md)及[后续专项](refactor/HP06/WS_BUFFER_AND_HTTP_READY_RESULTS.md)。

## 1. 优化前测量基线

单位为接收端 Gbps，TCP 四流为合计值。

| 路径 | TCP 单流 | TCP 四流 | 数据来源 |
| --- | ---: | ---: | --- |
| Realm 原生双节点 | 2.09 | 2.56 | 2026-11-04，每条件一次 |
| GOST 原生双节点 | 2.66 | 2.92 | 同上 |
| 本项目原生双节点 | 2.43 | 2.83 | 同上 |
| 本项目 HTTP 明文 + smux | 1.85 | 2.51 | 2026-11-05，每条件一次 |
| 本项目 TLS + smux | 1.30 | 2.35 | 同上 |
| 本项目 WS + smux | 0.90 | 2.47 | 同上 |
| 本项目 QUIC 可靠 Stream | 0.76 | 1.25 | 同上 |

原环境、业务流数和 iperf 参数沿用，但两轮日期、承载功能不同；不能把差值全部归因于某个函数，也不据单次值计算严格优化增幅。本项目原生 TCP 已接近 GOST，本轮需要缩短的是**物理隧道路径**。HTTP/TLS/WS 四流较接近，单流差异更大；QUIC 单流及四流都值得单独处理。

UDP 优化后，已测工作点的吞吐与原生工具处于相近范围；但此前输入未达到目标 350M/总 1G，CPU、丢包和容量仍有区别，不能据此认为 UDP 已达到全部上限。

基线：[TCP 隧道](refactor/HP06/TCP_PHYSICAL_TUNNEL_RESULTS.md)、[Realm/GOST 原生](refactor/HP06/REALM_GOST_NATIVE_RESULTS.md)、[UDP 优化](refactor/HP06/UDP_BATCHING_RESULTS.md)。分析基线 Node SHA256：`7e9952123bededb2904826b48f99a6d84fbbee11090d018c710ae691e93cc3a1`；本轮分析起点 Git `2f42b17`。

## 2. 实际查阅的参考源码

按**已测试的发布版本**读取，不拿最新 master 代替发布实现。源码仅下载到忽略目录 `release/bin/refactor/TCP_SOURCE_REVIEW/`，没有运行第三方程序或修改测试环境。版本、文件摘要和链接保存在[源码清单](refactor/HP06/TCP_SOURCE_REVIEW.json)。

| 项目 | 固定版本/提交 | 看到了什么 | 可借鉴范围 |
| --- | --- | --- | --- |
| Realm | v2.9.6 / `7e9f44c4b6414079fdd7ed27eea155066df80dd9` | Linux 原生 TCP 先走 pipe/splice，InvalidInput 时回退用户态复制；加密/WS transport 走握手后用户态双向复制 | 按传输能力选简单数据路径；**不是所有承载都能 splice** |
| GOST | v3.3.3 / `3d514c57230bfa524aa89087da5580b314f1cd36` | 具体转发实现依赖 `go-gost/x v0.28.1` | 不能只读 gost 命令入口 |
| GOST x | v0.28.1 / `006b432a7d0472d49ec3ca77a37a133c71e8c0f3` | 原生 forward 调 `xnet.Pipe`，两个方向各复用 32KiB 缓冲；WS 调 Gorilla WriteMessage；smux 是可选的另一层，QUIC 原生复用流 | 无配置功能不装包装器；复用成熟协议快速路径，不照搬全部行为 |

参考入口：

- [Realm plain.rs](https://github.com/zhboner/realm/blob/v2.9.6/realm_core/src/tcp/plain.rs)、[splice 实现](https://github.com/zhboner/realm/blob/v2.9.6/realm_io/src/linux/zero_copy.rs)、[transport.rs](https://github.com/zhboner/realm/blob/v2.9.6/realm_core/src/tcp/transport.rs)。
- [GOST go.mod](https://github.com/go-gost/gost/blob/v3.3.3/go.mod)、[原生 forward](https://github.com/go-gost/x/blob/v0.28.1/handler/forward/local/forward.go)、[Pipe](https://github.com/go-gost/x/blob/v0.28.1/internal/net/pipe.go)、[WS](https://github.com/go-gost/x/blob/v0.28.1/internal/util/ws/ws.go)、[mux](https://github.com/go-gost/x/blob/v0.28.1/internal/util/mux/mux.go)。

两个容易误读的地方：GOST 另有 64KiB 的 Transport 工具，但本轮原生 forward 实际走 Pipe 的 32KiB 路径，不能归因于“GOST 缓冲翻倍”。其 smux 同为 v1.5.57、Gorilla 同为 v1.5.3，QUIC 为 v0.63.0；本项目分别为本地修改的 smux v1.5.57、Gorilla v1.5.3、QUIC v0.64.1。仅换语言或升级依赖，没有已证实的吞吐收益。

## 3. 优化前 TCP 路径与源码证据

下表保留分析起点的事实，用于解释为何实施这些改动；现行结果见实施记录。

```text
入口客户端 TCP
 → StreamEngine 已完成的准入、拨号和所有权固定
 → CountingConn / 可选策略包装
 → 32KiB 通用复制
 → observedConn → WorkerIO 关闭检查 → managedStream
 → TLS/HTTP/WS：smux WriteContext
      → 可取消请求复制载荷 → shaper → sendLoop
      → 组成帧 → 逐帧物理 Write → 每帧等待结果
 → 出口 smux stream → 已授权目标连接 → 目标 TCP

QUIC 分支：逻辑流直接进入 quic-go reliable Stream，无额外 smux。
```

| 代码事实 | 依据 | 判断 |
| --- | --- | --- |
| 两方向复制缓冲已经为池化 32KiB，并先识别 WriterTo/ReaderFrom | `pkg/relay/relay.go:19` | 不再把“增加 sync.Pool/io.Copy”作为新方案 |
| 计费 producer 已绑定到规则，正常 Add 是一次字节原子操作 | `pkg/meter/counters.go:47`、`internal/node/agent/port_manager.go:133` | 不再以“去掉每次查规则 map”为新收益 |
| BorrowIO 已把生命周期引用固定在 worker 上，仍保留撤销/关闭检查 | `pkg/relay/worker_io.go`、`pkg/tunnel/pool_channel.go:50` | 不能再次宣称消除了当前已不存在的逐读写引用增减 |
| 写计费包装器仍同时维护私有 bytesRead/bytesWritten；本仓库生产代码未找到这些累计值的读取方 | `pkg/forwarder/counter.go:34` | 可窄化为只在成功 Write 后发计费回调，减少无用原子操作 |
| policy 非 nil 时仍安装策略包装，即使规则/用户均不限速 | `pkg/forwarder/stream_engine.go`、`pkg/forwarder/policy.go:125` | 可在构建代际时确定有效限速；当前不限速 WaitN 很快返回，**不是在此每块调用 time.Now** |
| managedStream、WorkerIO、CountingConn 等的 net.Conn 接口隐藏了底层部分复制能力 | `pkg/tunnel/managed_stream.go`、`pkg/relay/worker_io.go` | 需要显式能力传递；不能简单 Unwrap 后绕过策略/所有权 |
| 出口原始 smux.Stream → target 方向已经能命中 WriterTo | `pkg/tunnel/tls.go:324`、`third_party/smux/stream.go:349` | 不把这条已生效路径列为新优化；入口返回方向更值得补齐 |
| smux 32KiB 帧逐帧提交并等结果，可取消帧另有 owned payload copy，sendLoop 再复制头和数据 | `third_party/smux/stream.go:563`、`session.go:692/776` | 机制确定；是否为本轮主热点尚待 TCP 短采样 |
| WS 每次 NextWriter/Write/Close；Gorilla WriteMessage 有服务端未压缩快速路径 | `pkg/tunnel/tunnel.go:42`、Gorilla `conn.go:753` | 可替换调用，但服务端快速路径主要惠及反向业务；不能承诺改善当前上行单流全部差距 |
| QUIC 窗口已较大，quic-go 已包含 ReadBatch/GSO 能力检测 | `pkg/tunnel/pool.go:642`、`third_party/quic-go/sys_conn*.go` | 先核对实际启用情况，不能把重复添加 batch I/O 当成新优化 |

以上区分“代码确实存在此工作”和“该工作占多少 CPU”。本轮只测吞吐/进程 CPU，尚无 TCP 热点栈；不把 UDP 的历史热点比例套到 TCP。

## 4. 分项执行顺序

默认维持四槽池、现有协议和 wire 语义。每项单独修改、原 Linux 环境验收、记录后再进入下一项；没有收益或风险不合算则停止该项，不为清空清单继续叠复杂度。

| 编号 | 内容 | 适用协议 | 优先级与条件 | 当前状态 |
| --- | --- | --- | --- | --- |
| TC00 | 冻结当前基线、源码及最小诊断口径 | 四协议 | 先完成资料；热点采样嵌入后续一次短测 | 资料及10秒QUIC采样完成 |
| TC01 | TCP 成功写计费窄包装、未限速直通 | 四协议 | 第一项，低风险减法 | 实施/回归/发布通过 |
| TC02 | HTTP 物理写接入 scatter/gather | HTTP | 第二项，保留 smux 帧协议 | 实施/回归/发布通过 |
| TC03 | smux 有界批提交和已有帧合写 | HTTP/TLS/WS | 重点，先解决实际提交次数 | 同流双帧实施通过；TC03b不启用 |
| TC04 | WS WriteMessage 与写缓冲策略 | WS | 窄改；区分上下行收益 | WriteMessage通过；后续客户端32KiB写缓冲已验证 |
| TC05 | 已固定所有权下的 smux 读取能力传递 | HTTP/TLS/WS | 主攻返回方向，保留所有策略 | 实施/回归/发布通过 |
| TC06 | QUIC 按热点减少协议处理成本 | QUIC | 必须先拿本协议短采样再选子项 | 批接收取时已实施/回归/发布/测量完成 |
| TC07 | 连接池在线状态与新流分配 | 四协议 | HTTP 关闭槽先解释；不扩大连接数 | HTTP探测期限与首个心跳竞争已复现并修复；四槽空闲后直接承载业务，无重拨 |
| TC08 | 可选的 TCP 专用非复用承载 | HTTP/TLS/WS | 前述优化不足时另立项目，不默认实施 | 备选 |

### TC01：收窄 TCP 公共路径

1. 建立 TCP 专用“成功 Write 计费”适配，不再维护无人使用的私有读写累计值。业务双向各在目的 Write 返回 n>0 后计 n；`n>0, err!=nil` 仍计 n，失败/未写入部分不计。保留通用 CountingConn API 的既有调用兼容，不顺带更改 UDP。
2. 规则构建时判断本规则和父用户是否有有效带宽限制。都没有则不装 RateLimitedConn；准入、连接/IP 限制、授权和存储健康检查继续在原位置。有限速则走原策略，不能用“单规则没限速”绕过共享用户限速。
3. 策略更新仍绑定新运行代际；不能把启动时的不限速状态永久用于后来已限速/撤销的规则。
4. 初始维持 32KiB，先观察纯减法。只有 TC03 能批提交时，再试至多 64KiB 的 bulk 工作缓冲；低负载不为凑大缓冲等第二次 Read。

预期是小到中等的 CPU 改善，不承诺单靠几个原子操作恢复到原生 TCP 吞吐。复用现有计费、部分写、EOF 双向半关闭、撤销和有限速测试；补仅针对“父用户有限速而规则不限速”的快速分支检查。

### TC02：HTTP 明文 smux 的向量写

smux sendLoop 已检测 `WriteBuffers`，但当前普通 TCP/PeekConn 不提供该接口，所以会把 header+payload 再复制到连续缓冲。

给**确知的明文 TCP**物理适配器提供 WriteBuffers，内部用 `net.Buffers.WriteTo` 尝试内核向量写；服务端保留 PeekConn 已读前缀，不能在读方向绕过前缀。所有物理写仍由现有 sender 串行执行。

这是减少用户态拼接复制，**不是整个隧道零拷贝**；接收解析、smux 缓冲和计费仍存在。TLS/WS 不可直接对底层 TCP 做同样旁路，否则会漏加密/封装。必须用测试/短采样确认实际命中向量写，避免包装器导致退回多次普通 Write。

测试重点：跨 iovec 的部分写和错误、头已写而 payload 未写、字节数准确、无重放、探测前缀不丢失。若不命中向量写或没有收益，保留原路径。

### TC03：减少 smux 的逐帧交接——本方案重点

需要同时解决“提交多少次”和“物理写多少次”，不能只把外层缓冲变大。

1. 初始不改 wire 版本和 32768B 帧上限。在一次较大逻辑 Write 内，有界提交至多两个现有数据帧，避免每帧都在 producer/shaper/sender 之间同步往返；整体待处理 payload 初始上限 64KiB。参数是候选起点，不是已测最优值。
2. sender 只合并已经就绪的帧，不等凑满、不增加批次 timer。HTTP 可向量提交；TLS/WS 先采用有界连续合写。多业务流合并必须保留 sid、每流 FIFO、FIN 顺序和控制帧响应机会；每批后让调度器重新选择，不能让一个大流占满发送队列。
3. **只在 sender 收集已有请求，对单流改善有限**：当前同一流前一帧完成前不会提交下一帧。因此“仅 sendLoop 合写”不能作为单流问题的完整答案；若不做第1点，就如实只评价多流收益。
4. 每个请求按实际完成的业务字节返回结果，物理部分写跨越多个帧时准确分配完成前缀；错误后不能重发整个批次。头、握手、FIN 不计业务流量。不得把入队成功改成 Write 成功，改变现有计费边界。
5. 先保留可取消写的载荷所有权复制，减少提交次数后再看剩余热点。要去掉 owned copy，必须引入明确的缓冲借用协议：取消返回后 sender 可能仍持有字节，不能让调用方复用/归还。借用的 live/retiring 字节始终计入既有预算，实际发送结束或失败才释放。
6. 第5点风险高，独立作为 TC03b，默认不与首版合并。不能通过等待一条拥塞物理连接写完来阻塞规则关闭，也不能关闭共享连接来取消单个逻辑流；若无法同时保持当前 L08 关闭边界和资源上限，保留复制。

约束：不扩大无界发送队列；不回退 L04 半关闭和 L08 取消修复；不增加物理池槽数。共享 smux sender 会影响 UDP-over-stream，必须运行既有 UDP 短内容、边界、过期及计费回归，不能以 TCP 提速换 UDP 退化。

### TC04：WS 优化要分上下行

- 将 wrapper 写入改为 `WriteMessage(BinaryMessage, payload)`，借鉴 GOST 的成熟用法。服务端无压缩路径可避免普通 NextWriter 的部分开销；客户端仍需 mask，不能宣称也获得同等优化。
- 复用同一物理 sender 保证单写者；保留 WS 控制帧/关闭处理，不关 mask、不跳过 WS 协议、不默认启用压缩。
- 若上行采样显示大量 4KiB 分片及系统调用，再单独试客户端 16/32KiB 写缓冲与受控池化，按连接数核算常驻内存；不全局盲增读写缓冲。首版不重写 WebSocket 库。
- 与 TC03 配合减少每个 smux frame 对应的消息/系统调用。由于当前测的是客户端→目标，上行收益主要寄希望于批提交、客户端分片和公共路径，服务端 WriteMessage 快速路径须用一次对应反向短测判断。
- 不照搬 GOST wrapper 在出错时也返回 len(b) 的行为。本项目要遵循自身写完成/错误契约，保持跨消息字节流正确；物理失败后不得按整消息重试造成重复。

### TC05：补齐受控读取能力，而非透传所有接口

入口返回方向的 managedStream 及多层包装会隐藏 smux WriterTo。可增加**显式、受控的复制能力**，由已固定生命周期的 worker 使用底层已排队的 smux buffer，减少一次 Read→工作缓冲复制。

目的写入端始终保留限速、成功写计费、诊断和撤销检查；使用期间原 owner 被固定，撤销后停止新工作并打断原连接，等真实 I/O 结束再退还资源。不能直接对所有包装器公开 ReaderFrom/WriterTo，也不能 Unwrap 至原始 TCP 后交给 io.Copy 自动旁路。有限速而无法保持相同语义时回退普通路径。

出口原始 stream 的 WriterTo 已生效，不重复优化；还须检查 smux WriterTo 对短写/EOF 的行为符合本项目契约，不能因“上游有接口”就省略检查。本项优先解决返回方向，不把其预期收益冒充当前上行数据的解释。

### TC06：QUIC 走独立路线

当前单流 0.76Gbps 时入口/出口约2.31/1.84核，四流约2.74/2.75核，说明值得看每字节 CPU 成本；不能单凭这些均值认定整台 VM 已 CPU 饱和。窗口已经是流16MiB起步/64MiB上限、连接32/128MiB，不先增窗口，更不关闭拥塞控制。

下一次 QUIC 单流测量中，仅嵌入一次约8～10秒短采样，入口/出口同步留栈摘要；低频记录实际 GSO/batch 能力、UDP socket 错误、丢失/重传、RTT/cwnd/流控阻塞。若已有接口不能给出某指标，则标为未知；不为了指标新建庞大采集层，不默认开启全量逐包 qlog。

按证据择一推进：

| 采样结果 | 对应动作 | 边界 |
| --- | --- | --- |
| GSO/batch 未启用或被 PacketConn 包装隐藏 | 保留原始 UDP 的 OOB/SyscallConn 能力，修复实际阻断点 | quic-go 已有这些功能，不再在其外层叠一套 UDP 队列；不承诺虚拟网卡必定支持 |
| 本地 nativebudget credit 锁/帧申请成为显著热点 | 减少重复 claim/分类更新，按已持有 buffer 生命周期摊销；仅必要时改局部额度域 | 当前已经有64KiB credit cache，不重复实施；实际总字节及关闭归还必须准确 |
| pacer/ACK/clock 成本显著 | 检查同一协议处理轮次是否重复取时，可在库允许的边界复用时间 | 不把 UDP 应用层时钟缓存强加给 QUIC，不延迟 ACK/重传定时语义，不改运行时 MTU恢复 |
| 加解密占主导 | 核对硬件加速及实际 cipher；只在有效证据下调整 | 不降低认证/加密强度；不默认强制某 cipher 或改 Rust |
| 真正出现 flow-control 阻塞 | 用实际 RTT×目标速率估 BDP，在原预算内修局部瓶颈 | 不据内存窗口配置数直接推导实际吞吐；不盲目倍增窗口 |

QUIC 承载 TCP 必须继续使用可靠有序 Stream，不能改成 Datagram 丢弃语义换吞吐。GOST 的 QUIC 也不是绕过这套协议成本的裸 TCP；此前没有测它的 QUIC 模式，不能宣称其 QUIC 一定更快。

### TC07：连接池状态和分配

HTTP 单流测前4槽就绪，测后槽3关闭且 opens/read/write 均为0，业务使用槽1/2。先结合已有日志和状态生命周期解释该变化，不能把未使用槽关闭直接当作单流瓶颈，也不能将其忽略为“池全程正常”。后续只针对确认原因修复，并验回收及按需恢复。

当前分配是轮转加逻辑容量检查，不按活跃负载选槽。仅当短测证实长流集中造成拥塞，再尝试新流选较空槽；已有流不搬迁、不按块轮换物理连接。一个业务 TCP 拆到多物理连接将引入排序和重传协调，**不在本方案内**。扩大到8/16槽可能只是消耗更多资源掩盖成本，不作默认优化。

## 5. 协议侧取舍

| 协议 | 第一目标 | 不优先采用 |
| --- | --- | --- |
| HTTP 明文 | 作为 smux 基础成本标尺；TC01→TC02→TC03 | 假称标准 HTTP/CDN 承载；盲增 socket 缓冲 |
| TLS | TC01+TC03 减少逐帧提交和小物理 Write，保持现有安全/半关闭 | 先改 TLS cipher、关闭动态 record sizing、用 session resume 解释30秒稳态吞吐 |
| WS | TC03+TC04；客户端 mask/分片、服务端消息快速路径分别评价 | 仅换 WriteMessage 就承诺上行追平；取消 mask/压缩换成绩 |
| QUIC | TC01 后按 TC06 的采样选择一项主要成本 | 扩大窗口、换拥塞算法、改 Datagram、叠加 smux、重复 batch 实现 |

4MiB TCP socket 握手前配置及 `TCP_NOTSENT_LOWAT=64KiB`已有历史依据，后者用于抑制同槽小请求被大流未发送积压拖慢。见[P03窗口](P03_TCP_WINDOW_FIX_RESULTS.md)、[同槽验收](P03_SMALL_REQUEST_RESULTS.md)。本方案默认保留；如果以后尝试放大阈值，必须同时看 bulk 和同槽小请求，不能只留吞吐最高值。

## 6. TC08：必要时增加专用 TCP 承载模式

如果目标是少量大流尽量接近原生 TCP，而以上减法仍不足，可另加显式“TCP专用物理连接”模式：一条业务流对应一条 TLS/明文/WS 物理连接，握手/认证/目标确认后持续复制，省去 smux 帧和共享 sender。

这是结构性备选，借鉴 Realm transport 的直接传输思路，**不是当前四槽复用池的普通优化**。收益来自去掉复用成本，代价是连接/握手/FD/内存和连接风暴风险增加。必须有显式模式及版本协商、连接准入上限、授权目标和epoch隔离、双向计费、撤销/半关闭，以及独立回滚；不能悄悄把所有流改成专线。不能以“物理连接来自已认证节点”代替每流目标授权。

QUIC 本来已有原生流复用，不在其上再造这个模式。若本阶段有足够收益，就不进入 TC08；不默认换 Rust、整体替换 Realm/GOST 或重写全部控制面。

## 7. 最小验证与记录方式

用户已授权实施及TCP/UDP性能测试，沿用原 Linux VM，不另建环境；Windows只做构建及必要静态检查。各项先做原Linux专项检查，合并候选统一发布一次，再测一次TCP/UDP矩阵并记录。

1. **每项先做对应契约检查**：成功/部分写计费、n>0+EOF、客户端和服务端半关闭、有限速/父用户共享限速、背压、取消不拖累其他流、真实缓冲持有到结束。复用现有检查，不为包装层机械补大量重复用例。
2. 性能只测该项影响的协议、业务1/4流，四槽预热、客户端CPU1、iperf3.12、omit3s＋30s、每条件先一次。TC05及TC04服务端快速路径至少包含一次对应反向业务短测，明确方向，不把上行结果代替双向覆盖。默认不重测第三方、不重测旧版本、不铺开所有参数组合。
3. 公共修改最终合成一个候选后，做一次四协议TCP 1/4流矩阵；沿用本轮作为描述性基线。一次变化只能作为观测，接近波动范围时不宣称提速；是否需要受影响条件的有限复核由结果决定，不自动反复刷分。
4. TC03涉及共享sender，复用已有UDP短内容/过期/计费验证，必要时只补一个受影响承载的UDP性能哨兵并记录实际输入；不默认重跑完整UDP峰值矩阵。关注低负载小请求及大流同槽时响应，不仅看吞吐。
5. 记录接收Mbps、发送Mbps、每节点CPU、每传输GiB的CPU秒、RSS及缓冲/退役资源、客户端首段TCP重传，物理层指标另列。CPU采样与吞吐窗口不一致时明确注明；不得把业务TCP重传当作隧道总重传。
6. 有效改善可以是吞吐增加，或同等吞吐下CPU/调度/复制成本下降。内容错误、乱序重复、计费错误、资源超限、半关闭/撤销失败是拒收条件；小请求明显退化也不接受只提高bulk吞吐的改动。未改善就回退该项，不保留额外复杂度。
7. 大日志/栈/原始JSON留忽略目录；文档只保留摘要、产物SHA、关键原始哈希及失败原因。每项结束清理临时规则/用户/服务，核对原规则、当前版本与账本连续性；不回灌旧数据库/journal。

长稳、QUIC运行中降MTU恢复、历史CPU差异、旧UDP单包缺口仍按既有指令暂缓。当前方案不将这些记录补记为通过。

## 8. 推荐推进范围

优先做 **TC01～TC04**，重点看 TC03 对 TLS/HTTP/WS 单流是否有效；同时在一次 QUIC 单流短测中取得 TC06 需要的证据。TC05针对返回方向补齐，TC07先解释状态。若收益已满足实际使用，不再推进高风险的去复制和专用连接模式。

不预填“优化后达到多少Gbps”：目前尚未证明主要瓶颈占比。可以合理预期现有路径有可减的工作，但不能承诺四种协议都追平 GOST 原生 TCP，特别是 QUIC；最终以原环境接收吞吐、CPU效率和原可靠性契约共同验收。
