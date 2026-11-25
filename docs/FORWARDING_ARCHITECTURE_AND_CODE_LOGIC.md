# Nyanpass 转发架构与当前代码逻辑

校正日期：2026-11-04。当前三台测试Node为HP05版 `08dd01f74c6d59dc9a35d13500cdfb21e6ec24ddaf8fbf9ca7694d114f8d5dcf`，Master为`300cc402f7f0a8b78dc0b8f4359d30b6cc8e8f6505229a6191a68b9064cc232d`，现有8条规则。L08正式故障验收时使用原13规则及Master `1ead821ff62cb90b6195501a9e515e3931aa7ffead6a786e08cf590a7489231e`；修复与故障验收通过，正常四流峰值仍待核验，见[L08报告](L08_QUIC_CLOSE_RECOVERY_RESULTS.md)。M02/M03及其他历史验证按各报告版本理解，工作区不能仅用Git HEAD代表运行版本。原D01校正及其历史哈希见[校正记录](FORWARDING_DOCUMENTATION_CORRECTIONS.md)，当前进度见[路线](FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md)。

RF01已增加流/报文/物理会话能力契约和旧Client适配，现有转发引擎与线格式保持，定向回归及原三Node发布验收见[RF01结果](refactor/RF01/RESULTS.md)。当前版本未补作峰值/容量/长稳，L08四流性能未决项不变。

RF02a/b1/b2已缩短管理锁、解除接收与跨批次的整批等待，并保护准备结果代际、用户预算及端口依赖。RF02c进一步由ListenerManager持有socket，候选提交前不转发；兼容同端口更新保留socket，但仍关闭旧业务，并不承诺无损切换。规则先停止接入再并行回收，出站/授权慢关闭使用有界队列及残留准入；诊断输出准备、停止和等待回收状态，Master同步支持这些字段。RF02已完成阶段验收，见[RF02c结果](refactor/RF02/LISTENER_AND_CLOSE_RESULTS.md)及[推进记录](refactor/RF02/PROGRESS.md)。

RF03已完成资源租约、应用报文凭据和预算映射。TCP默认进程16,384，入口UDP4096、规则1024，授权出口UDP另有进程4096。资源在实际I/O退出后归还。业务pending为进程1,024、端点/认证peer128、规则128。入站物理所有者1,024、逻辑建立1,024、每物理连接建立128。入口UDP入队按载荷加附加头的长度选2 KiB或66 KiB存储。x86-64每个报文分别按2,168 B或67,704 B占用进程、用户、规则三层预算，对应默认上限128 MiB、64 MiB和32 MiB。QUIC应用接收队列按载荷和所有权元数据计入其独立内存预算。用户流量按成功写入的业务字节计量。

RF03最终补齐主动出站配置槽进程1,024/端点64（每池1..16，冷池也预留）和转发物理监听1,024；共享引用/交接不重复扣，迟到拨号、开流、关闭及仍持有的工作保留原额度。三Node原环境发布、211项、70个CLI用例及四协议20轮循环通过，见[最终验收](refactor/RF03/FINAL_RESULTS.md)。完整分类、结构大小及原生协议/内核/运行时边界见[内存映射和移交门限](refactor/RF03/MEMORY_ACCOUNTING_AND_HANDOFF.md)；统一严格RSS、provider/磁盘/完整观测及新版峰值/长稳仍归后续阶段，不计成通过。

RF06已把Master配置快照、路径/授权编译和发布分开；计算/编码/摘要不持状态锁，也不在数据库事务等待网络。schema/必需能力/授权版本、连接nonce/boot和摘要经身份绑定协商；预检和实际应用回执分开，旧连接/内容冲突拒绝，RF05档0兼容保留。配置写入/展开/Node输入有界，链式配置和派生跳点原子提交，后台按组去重调度、删除旧索引并拒绝断裂链缩短授权。109项Linux及最终Node/Master滚动、实际换路/删除验收见[RF06最终结果](refactor/RF06/FINAL_RESULTS.md)；门限不是RSS或生产容量承诺，后续RF07～RF10继续推进。

RF07已为本地journal增加有界读取、批次形状与原子存储健康视图。空间/只读/探测或写入异常、归属冲突和观察到ACK积压时，新计费TCP/UDP源会话由RulePolicy读快照保护；既有业务和纯中继保持原处理。同步不确定不重复恢复已进入journal的增量。Master明确received/applied，永久保留去重水位，限制新增stream/pending并安全压缩连续历史；本地SQLite空间不足时拒绝新接收，已有持久批次仍可确认/应用。Node/Master增量用meter.Counters安全退休空索引。版本2认证绑定主控账本归属/设备组/stream与应用水位；独立sidecar及离线traffic-migrate命令保护目录/token迁移，保持原四字段journal。旧组件未确认接管、原环境旧新Node/Master组合和211项Linux通过，见[RF07结果及保证边界](refactor/RF07/FINAL_RESULTS.md)。磁盘保护不等于逐字节崩溃零损失或精确文件配额。

RF08a新增Agent独立观测工作器：主机指标和详细诊断不在心跳协程同步采集，心跳原子读取最后完成frame；单工作器不因重连/慢采样叠加。3秒完成后间隔、200ms合作式预算、10秒陈旧与缺失/截断元数据经原管理员接口保留。规则/UDP分片/池/计量/回收忙锁跳过，不在管理锁内读池槽；256规则/128池在复制前限制。285项原Linux及原Node/Master发布通过，见[RF08a结果](refactor/RF08/SAMPLING_RESULTS.md)。RF08b/c随后完成资源预算/拒绝/真实持有与退役、固定本地阶段计时、Master单后台查询/缓存读取、1MiB详情及有限标签保护，并通过最终322项、原环境24秒六轮成本/权限/句柄/精确计费验收，见[RF08最终结果](refactor/RF08/FINAL_RESULTS.md)。报文等待诊断复用必要过期检查时间，保持原五秒策略。原8秒未过成本门限的样本保留，不保证硬中断系统调用或所有短窗口达标；RF09随后复用PacketEngine入口到包时间刷新会话，观察到较晚活动时仍重新取时；活动基准与旧的查表后取时在长调度暂停下有差异，不新增并发严格单调保证。324项Linux、原环境固定TLS UDP六轮版本对照及三Node发布通过，见[RF09结果](refactor/RF09/FINAL_RESULTS.md)。组件耗时约降49%、本组进程CPU耗时约降1.42%，不是峰值吞吐结论；下一项RF10。

## 1. 控制面、数据面与部署

Master负责账号、规则、授权、配置推送、状态与计量落库；Node Agent/PortManager管理转发实例，业务字节在Node之间流动。控制面和数据面职责分开，但规则、授权与版本收敛仍依赖控制面。

```mermaid
flowchart LR
    Admin[管理员] --> Master[Master API / 配置与授权 / 计量]
    Master <--> DB[(原环境 SQLite)]
    Master <-->|WebSocket 控制与状态| Agent[Node Agent / PortManager]
    Client[客户端 VM4] --> Fwd[入口 VM1 TCP或UDP转发器]
    Agent --> Fwd
    Fwd --> Policy[用户与规则策略 / 目标选择]
    Policy --> Direct[本机直连或指定代理]
    Policy --> Pool[共享物理隧道池]
    Pool --> Egress[出口 VM2 认证与目标授权]
    Egress --> Out[直连 / 链式出口 / 指定代理]
    Direct --> Target[目标 VM3]
    Out --> Target
```

原测试环境沿用Master、VM1～VM4和VMXNET3；VM3保留iperf3:5201/Nginx:8081。临时29190出口和回显端口是原环境内自有隔离进程，不是产品固定端口。构建/发布使用`release/scripts`，环境与凭据以原基础设施文档为准，本文不复制凭据。

控制WebSocket是否加密取决于ws/wss与TLS部署；WebSocket本身不保证加密。数据隧道的加密和授权另见第5节。

## 2. TCP转发与退出语义

接受连接后应用用户/规则并发、独立IP、带宽与配额策略，选择目标，在建连上下文中拨号；路径可以是直连、指定代理或跨节点隧道。启用PROXY Protocol时，在业务计量包装前处理/发送相应头部。目标选择在相应转发/出口策略中执行，不能一概画成只在出口选择。

RF04a将上述业务处理移到[StreamEngine](../pkg/forwarder/stream_engine.go)，[TCPForwarder](../pkg/forwarder/tcp.go)保留监听接入并委托引擎。引擎不绑定端口，在停止接入的同一短锁内登记连接与工作计数，独立调用时也等待同步准入、迟到拨号和慢Close实际退出；适配器负责关闭监听、等待引擎及accept循环后归还监听额度。见[RF04a验收](refactor/RF04/STREAM_ENGINE_RESULTS.md)，UDP PacketEngine和32片会话表也已实施，见[RF04阶段结果](refactor/RF04/FINAL_RESULTS.md)；[RF04b结果](refactor/RF04/PACKET_ENGINE_RESULTS.md)保留当时的原生失败。当前正常FIN/清理竞态已由[RF05a1](refactor/RF05/TLS_EOF_RESULTS.md)修复并验证，QUIC取消/远端退出与原生门限已由[RF05](refactor/RF05/FINAL_RESULTS.md)验收，关闭通知完全丢失仍等待协议超时。

RF05a1修复本地smux的正常终止唤醒：FIN和清理die均可读时，两个分支使用同一buffer排空/EOF决定，避免完整响应后随机ClosedPipe；没有peer FIN的本地中止、socket/protocol/deadline错误仍保留，Read/WriteTo及共享流经过原Linux环境验证。不是把所有ClosedPipe吞成EOF，见[修复与范围](refactor/RF05/TLS_EOF_RESULTS.md)。

成功后启动双向relay。正常EOF只关闭目标写方向，允许反向响应排空；错误、取消或不支持半关闭时中止双方。规则关闭取消建连、关闭跟踪连接并等待所属工作结束，客户端半关闭不等于整条连接立即销毁。见[relay](../pkg/relay/relay.go)。

业务计量按两个方向成功Write返回的有效载荷合计，包括部分成功写入的正字节，排除PROXY/隧道头。它是本节点写入确认口径，不是远端最终收到的交付证明。限速与计费不同，未开始成功转发的丢弃/过期报文不计为成功转发。验收见[执行记录](FORWARDING_REVIEW_EXECUTION_LOG.md)。

`relay`普通复制分支使用独立32KiB缓冲；源支持`io.WriterTo`或目标支持`io.ReaderFrom`时先交给标准`io.Copy`，避免无用预借并保留接口优先级。计费/限速包装器不展开；是否最终使用Linux splice仍取决于暴露类型及Go实现，不将此称为零分配或所有路径零拷贝。

## 3. UDP会话、队列与所有权

[UDPForwarder](../pkg/forwarder/udp.go)持有监听/lease及读者，[PacketEngine](../pkg/forwarder/packet_engine.go)持有会话、队列、限速、五秒策略、计费与实际回收。报文和新会话源地址在HandlePacket返回前复制，回程通过调用方持有的PacketReturnPath；同步入队与停止由每引擎短门保护，拒绝日志位于门外。组件迁移不代表全局原生退出验收。当前正常FIN、QUIC取消/远端退出和原生存储门限均已由[RF05](refactor/RF05/FINAL_RESULTS.md)阶段验收；不能把关闭通知黑洞等同正常五秒退出。

两个读取goroutine共享一个UDP监听socket，不保证双核线速。会话源键为标准化IP/端口/IPv6 zone，限定在独立引擎/固定监听绑定的命名空间内，分32片。命中只锁对应片；同源首次建连在片内唯一占位，额度仍按整规则收口，拨号在片锁/准入锁外启动。旧会话退出按session指针匹配，只能删除自身；物理socket交接的新引擎使用新表，不串入旧代，见[分片验收](refactor/RF04/SESSION_SHARDS_RESULTS.md)。

```mermaid
flowchart TD
    Listen[UDP读取] --> Admit[策略 / 会话与拨号准入]
    Admit --> Session[建立或复用客户端逻辑会话]
    Session --> Queue[复制到自有buffer / 有界发送队列]
    Queue --> Age[建连与排队 / 限速资格检查]
    Age --> Write[开始写入目标或隧道]
    Session --> Reply[读取目标返回 / 独立回程资格检查]
    Reply --> Client[写回客户端]
    Queue --> Drop[满队列 / 资源 / 过期丢弃并归还]
```

| 资源或策略 | 当前值/含义 | 不覆盖的范围 |
| --- | --- | --- |
| 公用buffer池 | 实际66KiB；借出/归还恢复完整可写长度 | 不承诺零分配/零GC，启动不等于全部分配 |
| 会话发送队列 | 默认每会话128包 | 历史4096/8192不是当前默认 |
| forwarder发送buffer预算 | 每规则32MiB、用户默认64MiB、进程128MiB，共同约束排队/发送I/O buffer | 不含监听/回程读取buffer及全部Go/协议栈/内核内存 |
| 会话/建连准入 | 入口每规则1024会话、128 pending；入口进程4096；授权出口UDP独立4096；共享pending见RF03 | 工作准入值不是已测容量，两个4096不是同一个合并计数 |
| 报文发送资格 | 本节点默认5秒，含建连/应用排队和用户+规则限速等待；回程独立计时 | 不含已开始Write后的等待/传输，不是端到端RTT上限 |
| 空闲回收 | 空闲60秒，30秒周期检查 | 不代替报文年龄，不是精确到时回收 |
| UDP socket请求 | 读写各16MiB，原Linux返回各32MiB | 容量不是即时占用，也不保证不会溢出 |

写入/关闭遵循所有权、取消与回收规则，满队列、资源与过期丢弃分别统计。不用增大队列掩盖持续过载；已开始写长度帧时不能丢弃剩余部分破坏流边界。见[UDP](../pkg/forwarder/udp.go)、[buffer池](../pkg/pool/pool.go)、[预算](../pkg/pool/budget.go)、[资源实测](P02_RESOURCE_RESULTS.md)、[五秒策略](P02_PACKET_AGE_RESULTS.md)。

## 4. 物理池与四种承载

默认4槽、异步预热、按逻辑请求轮询。一个业务流通常留在一条物理连接，不会自动拆成四条。预热可减少物理建连冷启动，逻辑开流、认证和目标确认仍有成本；以实际connected状态为准。新请求可重拨/尝试可用槽，不会透明重放已断开的TCP字节流。

共享身份还含池大小、UDP模式、预热选项、对端身份/配置代际等，不是只有`protocol@serverAddr`；引用归零后销毁，代际变化隔离旧连接。见[pool](../pkg/tunnel/pool.go)、[shared manager](../pkg/tunnel/shared_manager.go)。

| 承载 | 实际底座 | 业务UDP及边界 |
| --- | --- | --- |
| tls_simple / tls | TCP + TLS1.3 + smux | 长度分帧，共享TCP有序队列/拥塞影响其他流 |
| http | 裸TCP + smux | 客户端不执行HTTP Upgrade；明文限显式允许的私网场景 |
| ws | HTTP/1.1 Upgrade + WebSocket + smux | 有WS握手/帧，与http裸TCP不同 |
| quic | UDP上的QUIC Stream与RFC9221 DATAGRAM | TCP用可靠Stream；UDP可原生或回退，仍受拥塞与预算影响 |

Go Node 的 TLS 隧道默认通过 ALPN 优先协商 SMUX v2，旧对端在同一次握手中选回 v1。可用 `-tls-smux-v2=false` 或 `HYPERRELAY_TLS_SMUX_V2=0` 强制使用 v1，命令行参数优先。WS 和内网明文 SMUX 仍使用 v1。4 MiB 会话预算计 SMUX 有效载荷，元数据和单帧接收越界另计。TLS v2 默认每流 2 MiB，Linux 在握手后读到至少 40 ms 的平滑 TCP RTT 时，为该物理会话配置 3 MiB 的单流窗口。RTT 在每次物理建连时读取一次。 [双帧、ALPN 与 RTT 验证](P03_SMALL_REQUEST_RESULTS.md)

QUIC Stream接收窗口初始16MiB/最高64MiB，连接初始32MiB/最高128MiB；是配置边界，不是启动即占用或已验收容量。当前使用`quic.DialAddr`，不能因库支持0-RTT就宣称项目已使用。

TLS 和明文 SMUX 隧道在 connect/listen 前各请求 4 MiB 的 TCP 读写缓冲，原 Linux 返回各 8 MiB。实际接收窗口取决于运行环境。Linux 对 TLS 和明文拨号 socket、共用监听器接受的 socket 及完成升级后的 WS 拨号 socket 设置 64 KiB `TCP_NOTSENT_LOWAT`。内核按此阈值决定写入就绪，分段和写入粒度可以使队列越过阈值。在途数据另计。不支持此选项时，每个进程记录一次警告并沿用系统行为。其他系统沿用原队列行为。 [窗口修复](P03_TCP_WINDOW_FIX_RESULTS.md) · [同槽修复与 WS 复测](P03_SMALL_REQUEST_RESULTS.md)

### HTTP/2 CONNECT 出站兼容评估

现有 `http` 节点间承载走可信内网的明文 TCP 和 SMUX v1。另有独立的 `https://` 出站代理路径，当前使用 HTTP/1.1 CONNECT。实验构建通过出站代理路径发送标准 HTTP/2 CONNECT，每个 CONNECT 使用一条 HTTP/2 流并复用到代理的 TLS 连接。请求携带实际目标的 authority 和代理认证。 [现有代理拨号](../pkg/forwarder/http_proxy.go) · [标准](https://www.rfc-editor.org/rfc/rfc9113.html#section-8.5) · [GOST connector](https://github.com/go-gost/x/blob/v0.28.1/connector/http2/connector.go)

在 Linux 上使用现有 Master 下发真实转发规则。HTTP/1.1 和 HTTP/2 共用同一个受限代理端点和 TLS 证书，明文 SMUX 作为独立参照。每种路径按方向各测两轮单流，每轮采样 8 秒。测得的 CPU 为入口和处理 CONNECT 或 SMUX 的出口进程之和，以下取各轮中位数。

| 路径 | 正向 Gbps | 反向 Gbps | 正向 CPU 核秒/GiB | 反向 CPU 核秒/GiB |
| --- | ---: | ---: | ---: | ---: |
| 明文 SMUX v1 | 3.28 | 3.49 | 6.39 | 6.67 |
| HTTPS HTTP/1.1 CONNECT | 2.81 | 2.89 | 6.01 | 5.93 |
| HTTPS HTTP/2 CONNECT 原型 | 1.90 | 1.61 | 13.64 | 14.15 |

实验代理日志确认每个 HTTP/2 窗口中，iperf 的控制流和业务流在同一 TLS 连接上完成两次 CONNECT，HTTP/1.1 使用两条 TLS 连接。两个 CONNECT 版本都验证了客户端先半关闭后收到 256 KiB 上传数据的 SHA-256 回执、拒绝未允许的目标。HTTP/2 专项还验证了错误凭据、非可信证书、仅 HTTP/1 的对端和握手取消。初测使用标准 Go 代理夹具。临时规则、用户、组、进程和路径均已清理。 [性能数据](../release/bin/go-http2-connect/h2-lab-13bd3dad/summary.json) · [兼容性测试](../release/bin/go-http2-connect/h2-lab-13bd3dad/linux-compatibility.json) · [清理审计](../release/bin/go-http2-connect/h2-lab-13bd3dad/cleanup-audit.json)

后续使用 GOST v3.3.3 官方 Linux 二进制作为代理，通过现有 Master 下发规则。入口以 Basic 认证建立 CONNECT，GOST 对来源和目标应用白名单。旧版和逐流超时版原型各验证了 8 条并发 CONNECT，通过代理日志核对每组均复用 1 条 TLS 连接。关闭其中 1 条后，其余 7 条仍可收发。两个版本都通过客户端先半关闭后的 256 KiB SHA-256 回执和目标白名单用例。 [GOST v3.3.3](https://github.com/go-gost/gost/releases/tag/v3.3.3) · [互通结果](../release/bin/go-http2-connect/h2-gost-2868a586/summary.json)

实验适配器为每条流实现独立读写期限，下载方向每条活跃流使用一个复制 goroutine 和一个 32 KiB 池化缓冲。Linux 专项以可控制流窗口的 Go HTTP/2 对端连续验证 10 次。清除读或写期限后，同一流可继续传输，发生部分写入后补发剩余字节可完整交付 8 MiB。超时和关闭期间，同一 TLS 连接中另一条流仍通过回显。共享连接窗口耗尽仍会让同一连接的多条流等待。 [原型](../release/bin/go-http2-connect/h2_connect_lab.go) · [逐流期限测试](../release/bin/go-http2-connect/h2-gost-2868a586/linux-deadlines.json)

固定 GOST 出口，按 A/B/B/A 顺序在 Linux 上测两个 HTTP/2 原型。每个方向各两轮，每轮采样 8 秒，表中为中位数。CPU 合计入口与出口，RSS 合计两个进程各自的采样峰值。

| HTTP/2 CONNECT 原型 | 正向 Gbps | 反向 Gbps | 正向 CPU 核秒/GiB | 反向 CPU 核秒/GiB | 正向 RSS MiB | 反向 RSS MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 基线 | 2.03 | 1.70 | 12.28 | 13.37 | 83.69 | 84.32 |
| 逐流超时 | 1.94 | 1.66 | 12.94 | 14.01 | 84.47 | 89.38 |

逐流超时版通过功能验收，本轮吞吐下降约 2%–4%，单位流量 CPU 增加约 5%。HTTP/2 CONNECT 保留在实验构建，生产 `http` 节点间转发继续使用 SMUX v1，`https://` 出站代理继续使用 HTTP/1.1 CONNECT。临时规则、用户、组、进程和文件均已审计清理。 [A/B 汇总](../release/bin/go-http2-connect/h2-gost-2868a586/summary.json) · [清理审计](../release/bin/go-http2-connect/h2-gost-2868a586/cleanup-audit.json)

### 五类转发优化的采用结果

| 转发路径 | Go 源码中的默认行为和实测依据 |
| --- | --- |
| 原生 UDP 及隧道 UDP 入口 | 入队按 2 KiB 和 66 KiB 分档，按实际容量扣减缓冲预算，继续保留大包收发能力。限速突发的入队预算峰值从 31.96 降至 6.29 MiB，入口进程 RSS 峰值从 59.80 降至 36.23 MiB。 [分档结果](UDP_PACKET_BUCKETS_2026-11-19.md) |
| QUIC | DATAGRAM 回程直接交接接收缓冲，入队少一次复制和一次分配。默认继续预热 4 槽。2 槽在四出口测试中减少约 4.5 MiB 空闲 RSS 和 8 个 FD，四流吞吐低约 11%。此证据用于保留 4 槽默认和显式槽数配置。 [缓冲交接](QUIC_TCP_UDP_OPTIMIZATION_2026-11-12.md) · [槽数 A/B](QUIC_POOL_SIZE_2026-11-19.md) |
| WS | 出口默认共用 HTTP 升级服务。持有 256 条物理连接时，新增 goroutine 从 1,536 降至 1,280。额外的 TCP 向量写候选在固定速率下未稳定降低 CPU，保留实验结果。 [共享升级](WS_SHARED_UPGRADE_2026-11-19.md) · [向量写复测](WS_TCP_IO_2026-11-20.md) |
| 直连 TCP、TLS/SMUX | 无速率限制且满足原生 TCP 按实际写入计量条件时，复制缓冲由 32 KiB 按需增长至 64 KiB。直连单流正向、反向中位吞吐分别提高 7.6%、13.4%。TLS v2 随握手测得的 RTT 选择单流窗口，约 81 ms 的单流吞吐提高约 50%。 [直连 A/B 与热点](TLS_SINGLE_STREAM_AB_2026-11-12.md) · [TLS 窗口 A/B](P03_SMALL_REQUEST_RESULTS.md) |
| 内网 HTTP/SMUX | 明文承载保留 SMUX v1，TCP 未发送队列的写入就绪阈值为 64 KiB。已做同槽多流、慢流停读、大流恢复及内容校验。独立的 HTTP/2 CONNECT 兼容原型已完成真实 GOST 互通和性能 A/B。 [同槽 P99 和停读压测](P03_SMALL_REQUEST_RESULTS.md) · [GOST 互通](#http2-connect-出站兼容评估) |

用当前 Go 源码构建入口和出口，在 Linux 临时节点接入现有 Master。直连、QUIC、TLS、WS 和内网 HTTP 各通过一条 TCP 半关闭规则和一条 UDP 规则。TCP 每条上传 256 KiB 并核对回程 SHA-256。UDP 每条核对含空包、2 KiB 附近及 65,507 B 大包的 11 个报文。10 条规则的账本增量均等于实际收发，QUIC 默认 4 槽全部连通。七个 Linux 测试包共通过 384 项，3 项因依赖专用夹具跳过。缓冲分档、直连复制扩容、QUIC 缓冲交接、WS 服务关闭和 TLS ALPN 专项共 100 次复跑通过。临时规则、进程及文件已核验清理。 [五路径联测](../release/bin/go-udp-buckets/forward-five-f952d16f/acceptance.json) · [Linux 回归](../release/bin/go-tls-smux-delay/tls-window-74b73460/linux-regression-summary.json) · [清理审计](../release/bin/go-udp-buckets/forward-five-f952d16f/cleanup-audit.json)

## 5. 认证、Datagram与回退

Master控制面认证、Node对端身份及出口目标授权分别承担不同职责。数据面以身份密钥/签名、scope和目标授权约束连接，出口检查后才拨目标。TLS/QUIC加密与应用授权不同，HTTP/WS明文还受显式私网许可约束。见[安全交换](../pkg/tunnel/security_exchange.go)、[授权](../pkg/tunnel/security_policy.go)。

QUIC原生UDP当前调用本地quic-go v0.64.1兼容补丁的`SendDatagramContext`/`ReceiveDatagram`。逻辑通道关闭、写期限和出口回程退出可取消等待入队，已成功入队的帧不撤回，其他通道共享的物理连接保留。该修改针对满发送队列阻塞规则关闭及后续规则应用的问题，不改变拥塞或MTU恢复策略，范围见[L08报告](L08_QUIC_CLOSE_RECOVERY_RESULTS.md)。ChannelID按UDP逻辑会话/通道建立，不是一条规则一个ID；通道建立与授权仍有控制交换，预热后也不是“零握手”。

DATAGRAM前置4字节ChannelID，丢失不重传该帧，但仍加密、受拥塞控制并可能等发送队列；API成功入队不代表内核已发送或对端收到。可靠流回退可改善部分大包/能力不匹配的连通性，也引入保序、重传和排队，不保证100%连通。大小边界由协商和路径决定，不写死1400B，不把IP分片当作必然处理。见[实现](../pkg/tunnel/quic_datagram.go)及[quic-go说明](https://quic-go.net/docs/quic/datagrams/)。

Datagram接收另有每通道128项、4 MiB和全局64 MiB预算。入口forwarder的独立UDP队列按所选缓冲容量与所有权元数据占用预算。QUIC运行中1500→1280后的持续失效和自动恢复验收暂缓。 [MTU 记录](P02_QUIC_MTU_RECOVERY_PATH.md)

## 6. 规则、出站、计量与观测

PortManager对期望规则与实例做差异处理，报告desired/applied/pending和实际状态。修改/暂停/删除按生命周期回收，旧连接可能终止；热更新不是无损迁移。链式出口保持最终目标语义；目标、代理和授权失败不能用未配置的直连绕过策略。

多目标支持轮询、最少负载、IP哈希、随机和主备策略，失败重试在请求/预算内进行，不保证任意故障无感恢复。出站URI支持HTTP(S)、SOCKS5、SS、Trojan、TUIC等，TCP/UDP能力与失败处理依具体路径，不一概称“全部无缝支持”。

流量由Agent journal/批次序号和Master确认配合重试去重；已持久化待确认批次不能因发送失败直接丢弃。采集、持久化、发送、确认和落库状态需分别看，诊断快照不等于计费事务。见[执行记录](FORWARDING_REVIEW_EXECUTION_LOG.md)。

详细诊断默认关闭，启用后经管理员接口报告规则/池、槽、原生/回退、丢弃、预算和资源。累计值只在相同boot/instance/pool下作差，缺字段或无采样不代表0。口径见[O01说明](FORWARDING_OBSERVABILITY.md)。成功创建的自身进程观测对象串行复用，构造返回错误时不缓存，即使同时返回非空对象也在下次采样重试；诊断周期及生产GC未因此改变，见[M02验收](M02_PIDFD_RESULTS.md)。

## 7. 性能证据与未覆盖范围

| 证据 | 可以说明什么 | 不外推什么 |
| --- | --- | --- |
| [P01表](P01_BENCHMARK_RESULTS.md) | 对应旧版本/VMXNET3的全协议多流测量 | 不补为最新峰值或用户容量 |
| [M01内存循环](M01_MEMORY_RECLAMATION_RESULTS.md) | 四协议各3轮高并发回收、FD/HeapAlloc/RSS与诊断pidfd隔离复现 | 原P03-4版固定连接数/低频回显；候选另由M02/M03验证，不替代多日长稳 |
| [M02诊断对象复用](M02_PIDFD_RESULTS.md) | 诊断/Agent回归、原三Node至少360秒有效观察、pidfd不随采样累积 | 不等于转发大缓冲内存或长期吞吐已改善 |
| [M03 TCP缓冲验收](M03_TCP_BUFFER_RESULTS.md) | 四协议TCP单/四流各3次配对、TLS前后各3循环、候选四协议12循环及功能/限速/竞争回归 | 不是新版全部UDP峰值、最大容量或多日混合长稳 |
| [新版P06容量](P06_CAPACITY_RESULTS.md) | P03-4 eef599版固定回显负载下的UDP工作点、TCP连接和会话准入边界 | 不是绝对最大用户数，受实验资源预算和端点能力限制 |
| [新版P04长稳](P04_SOAK_RESULTS.md) | P03-4 eef599版128 UDP源/16 TCP流、3660秒及计划更新/重启恢复 | 不是最大容量同时满速跑一小时 |
| [新版P05表](P05_BENCHMARK_RESULTS.md) | P03-4 eef599版本6路径×TCP/UDP单/四流×5次，共120轮上行测量 | 固定1400B与iperf3/CPU条件，UDP有过载丢失及实发波动，不等于最大容量/反向/长稳 |
| [P02弱网](P02_WEAK_NETWORK_RESULTS.md) | 指定时延/丢失/抖动/带宽单变量 | 不等于所有公网条件/SLA |
| [P02-C](P02_SOAK_RESULTS.md) | 旧P02-A版128 UDP源/16 TCP流、3660秒中等负载、更新/故障恢复 | 不等于新版/满载小时或最大用户/PPS |
| [P03同槽](P03_SMALL_REQUEST_RESULTS.md) | TLS无故障约2.24Gbps；约80ms RTT约120Mbps、小请求40/40、成功者p99约345ms | 每条件单轮，不代表全协议/方向/负载 |

旧截图协议评级只适用于当时条件。iperf jitter不是应用RTT或丢失者尾延迟；高吞吐不能抵消失败。历史CPU总账差异、旧单UDP缺口原因仍保留，无采样时不将syscall/softirq/GC/分片/splice定为唯一瓶颈。

P03-4版容量边界和3660秒连续长稳已按[P06/P04路径](P04_P05_P06_VALIDATION_PATH.md)分别记录；P04零稳定缺失目标达到。QUIC热降MTU恢复继续暂缓。

Linux支持UDP批量接口、UDP分段/接收卸载，可用性和收益取决于内核、驱动、socket及实际代码；消息边界不意味着禁止批处理。GSO可由软件执行，也不能把GRO/TSO一律称为网卡硬件。见[UDP手册](https://man7.org/linux/man-pages/man7/udp.7.html)、[内核卸载文档](https://docs.kernel.org/6.5/networking/segmentation-offloads.html)。没有新瓶颈证据时保留候选，不强行重构。

## 8. 核心代码入口

| 职责 | 代码 |
| --- | --- |
| 规则/策略/计量 | [Agent](../internal/node/agent/port_manager.go) |
| TCP/UDP | [TCP](../pkg/forwarder/tcp.go)、[UDP](../pkg/forwarder/udp.go) |
| 关闭/复用 | [relay](../pkg/relay/relay.go)、[pool](../pkg/pool/pool.go) |
| 物理池/共享/期限 | [pool](../pkg/tunnel/pool.go)、[shared](../pkg/tunnel/shared_manager.go)、[establishment](../pkg/tunnel/establishment.go) |
| 协议服务 | [TCP服务](../pkg/tunnel/tls.go)、[QUIC](../pkg/tunnel/quic.go)、[Datagram](../pkg/tunnel/quic_datagram.go) |
| TCP参数 | [control](../pkg/tunnel/socket_control.go)、[Linux hint](../pkg/tunnel/socket_lowat_linux.go) |
| 目标/代理 | [LB](../pkg/forwarder/loadbalancer.go)、[outbound](../pkg/forwarder/outbound.go) |


### RF05传输、池与原生存储（2026-11-03）

生产PortManager通过Stream/Packet能力适配开流，完整报文保留65535B逻辑上限与QUIC声明回退。共享池键包含规范协议/端点、身份/对端、代际、槽数、模式及明文许可；槽逻辑上限、拨号合并、有界重试和真实I/O所有权见[池结果](refactor/RF05/POOL_AND_TRANSPORT_RESULTS.md)。

项目smux/QUIC原生存储共享进程/池/物理/通道保护，固定元数据预留单列，buffer、fragment/map高水位、history和closed-CID按实际持有归还。退役未退出的池继续保留配置物理额度。Node和Master传递native_memory/native_storage及池额度，见[当前内存模型与限制](refactor/RF05/NATIVE_MEMORY_RESULTS.md)。原窗口不等于实际存储/RSS，新增默认保护值可能比旧工作槽更早限制容量；当前性能结论须等待RF10。

## RF10a发布兼容记录（2026-11-04）

固定上述RF09 Node/RF08 Master，当前入口＋上一Node出口、上一Node入口＋当前出口、全部上一Node、上一Master＋当前Node四组合完成1680个UDP内容报文、48组TCP半关闭、32组计费；恢复当前版本另做8组计费，均精确。原规则/组/schema/NIC和账本归属保持，回退中持久stream身份与确认水位连续，没有回灌数据库/journal；重启仍会中断连接，不称为无损升级。相邻镜像SHA、实际覆盖与清理见[RF10a报告](refactor/RF10/RELEASE_COMPATIBILITY_RESULTS.md)。RF10整体未完成，下一项b峰值，其后容量/目标负载故障长稳及最终覆盖/退役审阅；原暂缓项保持。

## RF10b基础测量（2026-11-04）

当前固定版本完成12直连校准＋36四承载TCP单/四流及UDP1400B单流不限速样本，见[性能表](refactor/RF10/PEAK_RESULTS.md)和[边界](refactor/RF10/PEAK_BASIC_RESULTS.md)。TCP接收中位约0.89～2.51Gbps；UDP不限速存在大量入口队列满丢弃及端点接收缓冲丢弃，不能用接收吞吐当作低丢失容量。四流目标1Gbps的直连实发仅约368～401Mbps，正式转发条件停止；方向/其他包长、容量/故障/长稳仍待后续。原服务/规则/配置/产物保持，仅测试工具及报告变化；不凭历史不同条件数字作重构提速或回退结论。

## RF10b方向及应用包长扩展（2026-11-04）

新增30个方向样本及15直连包长校准＋12QUIC包长样本均已验收/记录，见[扩展表](refactor/RF10/PEAK_EXTENDED_RESULTS.md)与[包长边界](refactor/RF10/PACKET_RESULTS.md)。TCP反向及双向两侧分别完整统计；QUIC1200B原生Datagram，1472/2000/60000B主要尺寸回退到Stream，少量4B原生报文不代表大负载走Datagram。100Mbps四种有效包长均具备输入，存在部分序列丢失和入口队列满，不能把回退错误0当成无丢失。64B100Mbps与四流1Gbps输入受限仍未测成，其他物理池档位未覆盖；MTU未变化，原三暂缓与后续容量/长稳/最终退役审阅保持。


## HP01计费热路径优化（2026-11-04）

规则运行实例在启动时绑定稳定meter.Producer，稳态字节累加不再查询共享表或获取/归还逐次引用；collector仍按原节奏提取活跃增量，checkpoint失败沿原Add恢复，Master调用保持。句柄只能在实际I/O和Close汇合后释放，不能在Release期间或之后继续Add；同RuleID多代际独立持有，最后退出后提取并退休索引。计费点、双向口径、费率、归属、持久化节奏和ACK语义保持，连接包装器已有私有计数暂留。128项原Linux、原三Node发布、420包内容/12半关闭/8精确计费及单一24秒TLS UDP工作点通过，见[结果及边界](refactor/HP01/RESULTS.md)。本项减少高频管理操作，未做新旧A/B、未推算吞吐提升；下一项HP02，RF10未完项和原暂缓记录保持。


## HP02按工作者持有I/O引用（2026-11-04）

已知TCP复制组、UDP会话收发及隧道出口独立协程通过relay.BorrowIO一次取得poolChannel/authorizedConn/直接可见providerConn的工作引用，稳态Read/Write不反复借还该层引用；关闭/撤销检查保留，真实工作者及Close完成前继续占额度。StreamEngine在计费/限速之前取得视图，LB/观测/已知完整报文适配层保持原语义；未知第三方内部I/O及QUIC物理连接共享Datagram分发仍用原保护。249项原Linux、三Node发布、420包内容/12半关闭/8精确计费及当前版本24秒TLS UDP工作点通过，见[HP02结果](refactor/HP02/RESULTS.md)。不做新旧A/B、不推算吞吐收益；下一项HP03，原RF10未完与暂缓记录保持。


## HP03 UDP拥有域缓冲复用（2026-11-04）

PacketEngine绑定规则运行实例的PacketArena，只在繁忙域内保留一个已扣足预算的空闲槽；另有两个活跃报文才保留，排空全部退款。缓存命中不做祖先预算往返，压力仅回收空闲，真实I/O和旧票据保护保持。缓存容量/可用性字段经Master保留；原queued_buffer_bytes继续表示已扣总额，含缓存，不等于有效载荷或RSS。306项原Linux、Node/Master发布和当前版本质量/精确计费/账本审计通过，见[结果](refactor/HP03/RESULTS.md)。下一项HP04a，整体优化未完成。


## HP04a局部协议信用（2026-11-04）

只在真实连接/通道复用小额已扣信用，共享进程/监听接收域不启用。命中不再逐次协调祖先额度，固定metadata预留、MoveTo先申请后移交、压力回收及实际释放语义保持；local_cached_bytes/cache_available是本地信用而非祖先递归和RSS。351项原Linux和Node/Master发布验证通过，见[HP04a](refactor/HP04/A_RESULTS.md)；共享接收域失败候选未发布且保留，缩小范围后重新验证。下一项HP04b。


## HP04b分类统计（2026-11-04）

详细诊断关闭时不更新非准入帧分类原子，native_storage_available=false且分类内容null；硬预算不受开关影响。开启时保留完整类别，原生小包/StreamFrame按最终类别直接申请，重复同Kind不再做抵消更新。353项原Linux与Node/Master发布、内容/半关闭/确定字节及质量/账本审计通过；一次编排超时回退/清理后同SHA全量复验通过，原因未确认继续观察。见[HP04b](refactor/HP04/B_RESULTS.md)，下一项HP05。


## HP05受控分发（2026-11-04）

受控监听器显式登记停止/回调汇合屏障，以endpoint代际锁覆盖该路径重复的Engine准入锁；通用入口保留packetGate，队列/分片/回程lease校验继续保留。Engine直接关闭同样等待实际回调退出，报文计时与预算/计费不变。拒绝警告在锁外经单工作器/单槽队列限频输出，准确拒绝计数不依赖日志。376项原Linux覆盖、原Node发布和内容/半关闭/计费/质量/账本审计通过，见[HP05](refactor/HP05/RESULTS.md)。下一项HP06，尚无吞吐收益比例或完整最终验收结论。
