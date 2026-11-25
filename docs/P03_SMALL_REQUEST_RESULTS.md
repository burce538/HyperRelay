# P03-4：同槽小请求等待与未发送积压验收

状态：已完成修改→构建发布原测试环境→验证→记录（2026-10-29）。本项限TLS四槽池、下述负载及网络条件；不承诺任意拥塞下小请求永不超时。QUIC热降MTU恢复仍按用户要求暂缓。

## 根因定位与边界

- 窗口修复版本00bf下，约80ms RTT、大流与小请求并行时仍出现超时。临时Go构建overlay只对自有19182/19183连接记录端口哈希、池/槽、物理连接哈希及同机单调阶段时间；正式转发源码在诊断阶段不改，记录上限2048，独立900秒恢复timer。阶段日志不含业务内容、完整地址或控制凭据；另有自有实验socket端点元数据，正式发布不含这套临时追踪。
- 五轮实际连接哈希与iperf源端口核对，每轮948条阶段记录，负载期每槽10个小请求。大流在本批次槽1，槽号本身没有特殊含义。复核基线的4次负载超时均属于同一bulk物理连接；其他槽未失败，直接确认了同槽关联。
- 基线首轮同槽响应中位1229.90ms，其他槽约244ms；复核同槽认证挑战读取中位642.43ms、目标ACK读取561.40ms，其他槽均约80～81ms。等待横跨smux开流和多个认证/目标确认往返；匹配的socket未发送积压峰7428240B、Send-Q峰8079840B，已进入TCP有序队列的字节不能被smux控制帧优先级越过。
- 临时追踪从入口处理函数开始，未测内核Accept到该函数的调度时间；各段同VM1单调时钟计算，不跨VM时钟相减。探针期限3秒，Node建连预算10秒，二者未改。节点在客户端超时后才完成的连接没有补算为客户端成功。

## 候选对照：全部轮次

顺序为基线→64KiB→256KiB→基线复核→64KiB复核；每轮TLS单TCP bulk，3秒省略/20秒稳态，64B UDP及小TCP探针保持原口径，各方向40ms，原VMXNET3/MTU1500。每配置只有1～2轮，非随机交叉，不用最快值替代范围，不作统计显著性或普遍吞吐倍数结论。

| 顺序/配置 | TCP接收 Mbps | 小TCP成功/总数 | 成功者p99 ms | UDP回显/发送 | 同槽notsent采样峰 B |
| --- | ---: | --- | ---: | --- | ---: |
| 1 / OS原行为 | 156.72 | 40/40 | 1646.95 | 1865/1865 | 5473440 |
| 2 / 64KiB | 119.63 | 40/40 | 354.75 | 1865/1865 | 99912 |
| 3 / 256KiB | 97.92 | 40/40 | 419.10 | 1850/1850 | 195480 |
| 4 / OS原行为 | 102.58 | 36/40 | 2052.53 | 1872/1872 | 7428240 |
| 5 / 64KiB | 126.83 | 40/40 | 318.85 | 1866/1866 | 127424 |

- 两个基线负载请求合计76/80成功，两次64KiB为80/80；成功者p99各轮范围1646.95～2052.53ms→318.85～354.75ms。分位数只覆盖成功请求，基线另有失败，不能脱离成功/总数阅读。256KiB未显示更好的吞吐/响应平衡，保留原始结果但不采用。
- 基线TCP102.58～156.72Mbps，64KiB119.63～126.83Mbps；两组各两轮描述性中心约129.65/123.23Mbps，样本少且范围重叠，不能据此宣称吞吐提高或完全没有成本。选择64KiB依据是同槽等待反复减少，吞吐仍处于已观察工作范围；发布后再核对低RTT吞吐。
- 同槽认证挑战/目标ACK读取在64KiB下大多回到约82ms，未发送积压峰降至127424B。TCP_NOTSENT_LOWAT是写入/可写通知阈值，受分段和写入粒度影响，不是严格64KiB队列上限；Send-Q还包含已发未确认数据，不能把它也当成64KiB预算。依据见[Linux内核说明](https://github.com/torvalds/linux/blob/master/Documentation/networking/ip-sysctl.rst)。

## 正式修改与Linux回归

- Linux TCP隧道在拨号socket设置TCP_NOTSENT_LOWAT=64KiB；统一TCP隧道服务对每个已接受TCP连接显式设置。4MiB读写缓冲请求仍在connect/listen前，实际返回各8MiB，保留已修复的约4MiB接收窗口。四槽、smux窗口、UDP五秒、3秒探针期限及全局sysctl均保持。
- 真实Linux socket回归在旧版读到拨号/接受两端均为0，按预期失败；初版修改又发现只设置监听socket时已接受socket仍为0，保留失败后补上接受端显式设置。最终新测试检查真实拨号和接受端均为65536，相关Linux回归共95项通过。
- 该延迟提示在旧内核/受限环境设置失败时每进程警告一次并保留OS原行为，不中断隧道建立。其他操作系统保持原队列行为；Windows构建及选定TLS测试通过，不据Linux数据宣称Windows收益。
- 本次性能验收是TLS场景。HTTP共用拨号设置，TLS/HTTP/WS共用接受端设置；WS客户端拨号路径未加入这个选项，不外推所有承载/双方向的高负载SLA。没有更换smux/QUIC或重构调度。

## 原环境发布后验证

| 条件 | TCP接收 Mbps | 小TCP成功/总数 | 成功者p99 ms | UDP回显/发送 |
| --- | ---: | --- | ---: | --- |
| 无故障 | 2238.77 | 40/40 | 7.22 | 1745/1745 |
| 各方向40ms | 119.95 | 40/40 | 345.22 | 1871/1871 |

- 表中每条件一次，使用正式发布二进制及原低率探针，没有临时阶段追踪；所有阶段的小TCP也均成功，收到内容一致。低RTT约2.24Gbps，未观察到此前约2.22Gbps工作点的大幅下降；这是本轮观察，未重跑完整P01全协议表或新版本小时长稳。
- 发布后四承载UDP完整内容420包、TCP半关闭12项和双向计费8场景均通过；扣费1084172B与已知字节预期一致，含链式与失败写入。

| 条件 | 入口RSS采样峰 MiB | 专用出口RSS采样峰 MiB |
| --- | ---: | ---: |
| 无故障 | 35.77 | 30.78 |
| 各方向40ms | 35.41 | 30.78 |

- RSS未触及测试保护线；不把新进程与历史负载后的旧进程RSS直接比较成优化收益。RSS不包含全部内核socket内存，短轮次不能证明长期无泄漏。当前短测CPU进程/cgroup口径相符；P02-C历史CPU总账差异仍保留，不据此推算最大容量。
- Node SHA256：eef5996f88477abc545bee066a02b47e8fbcf10f86686bc173d0bbf46006aeb3；Windows Node：10f493f0e8790c4c91b77d57236e5d73b4ac6f6b410e701044748755c673b0da；离线包：06cf0d65d57c0ccae5d6bef8f7733e15469efd0f6c54fff884b4368539e7e49d，包内Node与发布文件一致。VM2→VM1及原VM3备用Node均更新，Master仍为1ead821ff62cb90b6195501a9e515e3931aa7ffead6a786e08cf590a7489231e。
- 首次发布工具误用了原来无返回值的backupNode函数，触发入口/出口回滚后核对发现备用Node仍为新版本；已将备用Node恢复并审计三机统一旧版本，再修正函数返回与提前登记回滚对象，重新发布及核对全部新版本。该失败保留为发布工具问题，没有作为项目转发缺陷或成功验收。
- 本机旧Node/离线包在release/bin/review/P03-4/before，三机窗口版回滚点为/opt/nyanpass/review-backups/P03-lowat/node。正常回滚不回滚业务DB。源码变更与旧文件快照见下；旧TLS文件与此前窗口修复独立哈希核对一致。
- 所有检查完成后再审计原13规则、二进制/配置/计量状态、五机NIC、路由/qdisc/过滤器及自有规则/身份/进程/timer/token清理，最终通过。原13规则配置保留；诊断换版和正式发布均曾重启入口，未声称切换期间业务无中断。

## 结果、余项与证据

- P03-4在上述条件下闭环：确认同槽及等待阶段，候选比较后选择64KiB，正式修改/发布与正确性、资源和环境回收验收完成。保留TCP有序传输与拥塞的固有限制，不承诺任意链路和任意并发下无超时。
- 此前无故障不限速轮的1个UDP未回显原因仍未确定；本轮全部回显不能倒推旧缺口已解释。QUIC热降MTU按用户要求暂缓；CPU历史记账、最大用户/PPS和新版本全协议/小时测试的未覆盖范围保留。
- 正式原始：D:\nyanpass\docs\benchmarks\2026-10-29\P03\weak-trace-lowat-release-1793238134089；源码快照/窄补丁：docs/benchmarks/2026-10-29/P03/unsent-change-1793237490866。临时诊断五批来源逐一见P03-lowat-trials-summary.json，实际上传工具与覆盖源码等价性核对见P03-stage-tool-validation.json（早期清单列了未用legacy客户端，另有实际上传哈希补充，没有改写原清单）。
- 构建/检查：P03-lowat-release-package、P03-lowat-before/final-go-tests、P03-lowat-initial-not-inherited-go-tests、P03-lowat-windows-go-tests、P03-lowat-after-payload/halfclose/billing、P03-tcp-trace-lowat-release-final-audit；发布失败/恢复另存P03-lowat-release-failure和P03-lowat-release-tool-recovery。均在benchmarks/2026-10-27/forwarding-review。

## 2026-11-20 WS 入口同槽复测

Go Node 的 WS 拨号端在 HTTP 升级后复用 64 KiB 的 `TCP_NOTSENT_LOWAT` 设置。使用 Linux 实验节点和现有 Go Master 下发临时规则。新旧版只轮换入口，出口使用同一基线。限速中继把入口到出口的物理连接限在约 100 Mbps，每轮将持续 TCP 大流与 100 个 64 B TCP 回显请求放进同一个 SMUX 槽。诊断在测量前后确认两条规则的池 ID、连接槽和拨号计数一致。

| 场景 | 版本 | 轮数 | 大流接收 Mbps | 小请求 P99 ms | 入口未发送队列峰值 KiB | 成功数 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| WS 同槽 | 基线 | 3 | 99.90 | 114.97 | 360.59 | 300/300 |
| WS 同槽 | 候选 | 3 | 99.87 | 52.79 | 79.19 | 300/300 |
| TLS 同槽 | 对照 | 2 | 99.76 | 53.63 | 79.19 | 200/200 |
| 内网明文 SMUX 同槽 | 对照 | 2 | 99.91 | 54.24 | 79.19 | 200/200 |
| WS 内网无限速单流 | 基线 | 3 | 3111.61 | — | — | — |
| WS 内网无限速单流 | 候选 | 3 | 3123.04 | — | — | — |

吞吐、每轮 P99 和每轮队列峰值均取各组中位数。WS 的小请求尾延迟降低 54%，采样的未发送积压降低 78%。无限速单流结果在轮次波动范围内。短测覆盖正向人工限速及内网吞吐，未覆盖广域网、反向压力和进程 CPU/RSS。保留工作区改动，未部署新版本。临时规则、用户、组、会话、systemd 单元和目录经独立复核已清理。 [逐轮数据](../release/bin/go-smux-hol/smux-hol-31c25a81/results.json) · [汇总](../release/bin/go-smux-hol/smux-hol-31c25a81/summary.json) · [清理复核](../release/bin/go-smux-hol/smux-hol-31c25a81/cleanup-audit.json)

Linux 上 `pkg/tunnel` 通过 104 项顶层测试，`internal/node/agent` 通过 69 项，另有 3 项依赖专用故障或旧版夹具而跳过。HTTP 和 WS 的 socket 测试重复 20 轮，均从拨号及接受端读到 65536。 [隧道回归](../release/bin/go-smux-hol/smux-hol-31c25a81/tunnel-tests.json) · [节点回归](../release/bin/go-smux-hol/smux-hol-31c25a81/agent-tests.json) · [socket 复测](../release/bin/go-smux-hol/smux-hol-31c25a81/lowat-tests.json)

独立的 Linux `net.Pipe` 停读实验使用 Node 的 4 MiB 会话和 2 MiB 单流配置。SMUX v1 的一条流填满 4 MiB 会话窗口后，新流 5/5 次在 500 ms 到期。v2 停读流在初始 256 KiB 窗口处停发，新流 5/5 次正确回显。这个实验隔离了接收端流控，现有 Node 继续使用 v1。 [停读探针](../release/bin/go-smux-hol/flow_probe.go) · [停读原始数据](../release/bin/go-smux-hol/smux-hol-31c25a81/flow-rows.json)

## SMUX v2 的真实转发对照

在已有 Go Master 上下发临时规则，入口、出口和目标均使用独立的 Linux 测试进程。每种承载的大流和小请求使用同一条已预热的物理连接。两端用同一个实验构建轮换 v1 和 v2，保留 4 MiB 会话接收窗口、2 MiB 流窗口配置和 WS 入口写队列阈值。SMUX 版本选择只在实验构建中生效。 [主对照脚本](../release/bin/go-smux-v2/run.cjs) · [构建和规则清单](../release/bin/go-smux-v2/smux-v2-5093efa1/fixtures.json)

- 目标发送就绪标记后停读 6 秒。在停读中段，每轮发送 20 个 64 B 回显请求，单次期限 750 ms。TLS、WS 和明文 SMUX 各重复两次。v1 合计成功 0/120，v2 成功 120/120，v2 各承载每轮 P99 的中位数为 6.7–6.8 ms。恢复读取后，12 轮的 16 MiB 大流均通过 SHA-256 校验，原物理连接上的新回显全部成功。 [停读及逐轮结果](../release/bin/go-smux-v2/smux-v2-5093efa1/results.json)
- 两端分别强制使用 v1/v2 和 v2/v1，每种承载每个组合 3 次。合计 0/18 次成功。SMUX 验证帧头的版本固定等于会话版本，逐端升级需要在开流前确认双方支持同一版本。 [版本检查](../third_party/smux/session.go#L495)
- 双向内网单流各测 3 轮，每轮预热 1 秒后采样 4 秒。正向是客户端发向目标，反向是目标发向客户端。下表按轮取中位数。每 Gbps CPU 为入口与出口采样 CPU 使用率之和除以接收 Gbps，100% 对应一个逻辑核。 [汇总](../release/bin/go-smux-v2/smux-v2-5093efa1/summary.json)

| 承载 | 方向 | v1 Gbps | v2 Gbps | v1 每 Gbps CPU | v2 每 Gbps CPU |
| --- | --- | ---: | ---: | ---: | ---: |
| TLS | 正向 | 3.08 | 2.31 | 87.8% | 104.8% |
| TLS | 反向 | 2.75 | 2.27 | 87.1% | 110.3% |
| WS | 正向 | 3.39 | 2.37 | 80.7% | 100.3% |
| WS | 反向 | 3.59 | 2.71 | 81.4% | 94.9% |
| 明文 SMUX | 正向 | 3.55 | 3.09 | 74.9% | 84.5% |
| 明文 SMUX | 反向 | 3.38 | 2.93 | 75.8% | 88.0% |

原版 v2 的单流吞吐降低 13%–30%，每 Gbps CPU 上升约 13%–27%。进程 RSS 峰值按轮取中位数，v1 为 27.7–37.3 MiB，v2 为 25.2–30.9 MiB。短轮次的进程 RSS 受工作集和吞吐影响，采样未包含内核 socket 内存。 [主对照清理审计](../release/bin/go-smux-v2/smux-v2-5093efa1/cleanup-audit.json)

### v2 双帧提交

现有 SMUX v1 写路径可把同一流的两帧交给调度器一次提交，v2 原本逐帧提交。v2 现复用既有写路径，每批最多两帧、总载荷最多 64 KiB，且先按对端的可用流窗口截取数据。每帧的头部及最大帧大小沿用原规则。 [批量写代码](../third_party/smux/stream.go#L659)

第二批使用同一实验构建，按双帧、逐帧、逐帧、双帧的顺序切换。每承载、方向和状态各有两轮吞吐，表中为中位数。双帧组停读期间 120/120 个小请求成功，各承载 P99 中位数为 7.1–7.7 ms，六轮 16 MiB 大流均通过内容校验并在原槽恢复。 [双帧逐轮结果](../release/bin/go-smux-v2/smux-v2-06535c28/results.json) · [双帧汇总](../release/bin/go-smux-v2/smux-v2-06535c28/summary.json)

| 承载 | 方向 | 逐帧 Gbps | 双帧 Gbps | 逐帧每 Gbps CPU | 双帧每 Gbps CPU |
| --- | --- | ---: | ---: | ---: | ---: |
| TLS | 正向 | 2.34 | 2.80 | 108.2% | 88.3% |
| TLS | 反向 | 2.19 | 3.05 | 111.8% | 83.8% |
| WS | 正向 | 2.63 | 3.35 | 93.0% | 82.0% |
| WS | 反向 | 2.76 | 3.34 | 94.5% | 83.0% |
| 明文 SMUX | 正向 | 3.06 | 3.59 | 85.2% | 71.3% |
| 明文 SMUX | 反向 | 3.03 | 3.53 | 88.5% | 76.4% |

双帧版相对同批 v2 逐帧版的单流吞吐提高 16%–39%，每 Gbps CPU 降低约 12%–25%。结果来自单槽、单条流停读和无注入时延的内网，尚未验证多条流同时停读或跨地域链路。双帧优化已保留在 SMUX 库，Node 默认仍使用 v1，实验构建未发布。 [双帧运行脚本](../release/bin/go-smux-v2/run-batch.cjs) · [批次清理审计](../release/bin/go-smux-v2/smux-v2-06535c28/cleanup-audit.json)

用保留的源码编出 Linux 测试产物。SMUX v2 定向 9 项及 v1 定向 4 项通过，涵盖随机长度 1 GiB 传输、并发流、半关闭和取消。新增用例在剩余流窗口为 48 KiB 时验证两帧合成一次底层写入，后续数据等待窗口恢复，20 次重复全部通过。隧道和节点测试各通过 104 项、69 项，另有 3 项专用故障或旧版夹具测试跳过。 [窗口复测](../release/bin/go-smux-v2/smux-v2-06535c28/v2-credit-repeat.json) · [源码回归](../release/bin/go-smux-v2/smux-v2-06535c28/v2-source-tests.json)

### TLS 的 SMUX 版本协商

首轮联调时，Go Node 默认使用 v1。配置 `-tls-smux-v2` 或 `HYPERRELAY_TLS_SMUX_V2=1` 后，入口优先提出 `hyperrelay-tls-smux-v2`，出口优先选择该协议，双方均保留原 ALPN `hyperrelay-tls`。TLS 握手选中 v2 ALPN 后才使用 v2，普通凭据验证、对端公钥校验和规则授权仍执行。旧节点在初次握手中直接匹配 v1，兼容未提供 ALPN 的旧 TLS 客户端。版本由物理连接确定。 [拨号实现](../pkg/tunnel/pool.go#L668) · [出口实现](../pkg/tunnel/tls.go#L375)

在 Linux 临时节点上接入现有 Go Master，对照的是引入 ALPN 前的实际 Go 二进制和当前候选。首轮之后每次只重启一侧，核对另一侧进程代际保持。八次状态合计 24/24 个 TCP 请求和 160/160 个 UDP 报文通过内容校验。UDP 覆盖 64、512、1200、1472 字节。新入口用建连日志确认版本，实验 Master 继续使用旧版，管理端快照省略新增字段。 [规则和二进制清单](../release/bin/go-tls-smux-alpn/tls-alpn-456077e2/fixtures.json) · [汇总](../release/bin/go-tls-smux-alpn/tls-alpn-456077e2/summary.json)

| 切换顺序 | 入口 | 出口 | SMUX |
| --- | --- | --- | --- |
| 1 | 旧版 | 旧版 | v1 |
| 2 | 旧版 | 新版启用 | v1 |
| 3 | 新版启用 | 新版启用 | v2 |
| 4 | 新版启用 | 回滚到旧版 | v1 |
| 5 | 新版启用 | 新版关闭 | v1 |
| 6 | 新版关闭 | 新版关闭 | v1 |
| 7 | 新版关闭 | 新版启用 | v1 |
| 8 | 新版启用 | 新版启用 | v2 |

两次 v2 单槽停读试验合计 40/40 个小请求成功，单轮 P99 为 7.26 和 7.58 ms。v1 对照为 0/20。恢复后的 16 MiB 大流均通过 SHA-256 校验。同一 v2 环境由 Master 暂停一条规则时，3/3 新探针被拒绝，恢复后 3/3 通过。实际重启的物理连接需重建，验证覆盖重连后的新流。

两次每版本、每方向的 4 秒内网单槽短测中，v1 接收吞吐中位数为正向 2.32、反向 2.46 Gbps。通过 ALPN 选中的 v2 为 2.64、2.63 Gbps。此处 v1 取旧版两端和新版两端关闭时各一轮，v2 取两次新版两端启用的结果。 [逐轮数据](../release/bin/go-tls-smux-alpn/tls-alpn-456077e2/results.json)

Linux 回归通过隧道包 107 项、节点包 69 项和 Master 诊断 4 项。节点包中 3 项依赖专用或旧版夹具而跳过。协商相关 3 项均通过 20 次，覆盖证书公钥校验、非法 scope 拒绝、在途授权撤销、无 ALPN 的客户端和连接池隔离。真实联调的临时进程、规则、组、账户、会话及路径已完成清理。候选尚未部署。 [协商回归](../release/bin/go-tls-smux-alpn/tls-alpn-456077e2/tls-alpn-repeat.json) · [清理](../release/bin/go-tls-smux-alpn/tls-alpn-456077e2/cleanup-audit.json)

### TLS 默认优先协商 v2

Node 启动时默认开启 TLS 的 v2 协商。旧节点仍在首次握手中使用 v1。设置 `HYPERRELAY_TLS_SMUX_V2=0` 或 `-tls-smux-v2=false` 可关闭协商。新版在 Linux 临时节点上连入现有 Master，所有新版默认组均省略旗标并移除相应环境变量。

八个切换状态共通过 24 个 TCP 请求和 160 个 UDP 报文的内容验证。两个默认端协商 v2，逐端换回旧版、用环境变量关闭，或在环境变量为 `1` 时显式关闭命令行开关，均协商 v1。两次默认 v2 的同槽停读小请求共 40/40 成功，单轮 P99 为 6.95 和 7.27 ms，两组 16 MiB 大流通过 SHA-256 校验。暂停、恢复规则各核对 3 个探针。工作区修改尚未发布，临时节点和规则已完成清理。 [逐轮数据](../release/bin/go-tls-smux-default/tls-default-bd34f74c/results.json) · [清理审计](../release/bin/go-tls-smux-default/tls-default-bd34f74c/cleanup-audit.json)

### 约 81 ms RTT 的 TLS 单流

同一 Linux Node 构建，按 v1、v2、v2、v1 顺序测试。双向各加 40 ms 时延，过滤仅匹配两个临时节点之间的专用 TCP 端口。TLS 外层 TCP 实测 RTT 为 81.33–81.48 ms。每轮两方向各 4 秒有效窗口，单槽单条业务流。每个方向和版本有两轮，下表采用中位数。

| TLS 单流 | v1 Mbps | v2 Mbps |
| --- | ---: | ---: |
| 正向接收 | 410.13 | 189.10 |
| 反向接收 | 410.33 | 190.80 |

此条件下 v2 吞吐降低约 54%。测量值接近 2 MiB 流窗口按该 RTT 换算的约 206 Mbps 单流速率，结果与流窗口约束一致。TLS 源码默认仍优先协商 v2，部署时可用关闭开关选择 v1。双端原有网卡队列和过滤规则、临时进程与记录均已核验回收。 [逐轮数据](../release/bin/go-tls-smux-delay/tls-delay-d9b33fc5/results.json) · [外层 socket RTT](../release/bin/go-tls-smux-delay/tls-delay-d9b33fc5/1-outer-rtt.json) · [网络清理](../release/bin/go-tls-smux-delay/tls-delay-d9b33fc5/network-cleanup.json)

### TLS v2 按握手 RTT 选择窗口

先测试固定 3 MiB 流窗口，确认约 81 ms RTT 下吞吐提升，内网两个方向的结果有涨有跌。采用的版本在 Linux 握手后通过 `TCP_INFO` 读取平滑 RTT。若已协商 v2 且 RTT 至少 40 ms，单流窗口设为 3 MiB。RTT 低于阈值、读取不可用或使用其他系统时采用 2 MiB。入口和出口各自按接收方向选择并沿用已有 v2 窗口帧发送额度。会话接收预算为 4 MiB，单流占用有独立上限。 [固定 3 MiB 试验](../release/bin/go-tls-smux-delay/tls-window-d3ad6573/summary.json) · [窗口代码](../pkg/tunnel/tls.go)

使用现有 Master 和两个临时 Linux Node。延时只作用于试验隧道端口，外层 TCP RTT 80.62–81.57 ms。基线和候选按 A/B/B/A 顺序运行，均默认协商 v2。每个方向各测两轮单流，每轮采样 6 秒，表中取中位数。CPU 和 RSS 均合计两端，RSS 为各进程峰值之和。

| 约 81 ms RTT | 基线 v2 | 按 RTT 选窗 |
| --- | ---: | ---: |
| 正向接收 Mbps | 187.24 | 281.74 |
| 反向接收 Mbps | 186.10 | 279.99 |
| 正向 CPU 核秒/GiB | 14.52 | 10.75 |
| 反向 CPU 核秒/GiB | 13.58 | 11.42 |
| 正向 RSS MiB | 55.37 | 58.82 |
| 反向 RSS MiB | 54.80 | 57.82 |

在 81 ms 条件下，基线和候选停读轮各成功 20/20 个同槽小请求，P99 为 249.01 和 248.36 ms。恢复后的 16 MiB 长流均通过 SHA-256 校验。2 MiB 与 3 MiB 流窗口在两个滚动升级方向均通过 TCP/UDP 内容验证。v1 回退也通过。历史 v1 单流约 410 Mbps，仍高于本轮 v2 的单流吞吐。 [按 RTT 选窗的 A/B](../release/bin/go-tls-smux-delay/tls-window-74b73460/summary.json) · [网络清理](../release/bin/go-tls-smux-delay/tls-window-74b73460/network-cleanup.json)

两套构建的内网正向、反向中位数分别为 2.93 → 2.50 Gbps 和 2.85 → 2.94 Gbps。再用同一个带观测日志的试验二进制切换固定窗口与按 RTT 选择，两端确认内网实际均为 2 MiB，正向 2.61 → 2.70 Gbps，反向 2.86 → 2.71 Gbps，两个方向变化与先前测量相反。高 RTT 用例确认入口 80.55 ms、出口 80.68 ms，实际均使用 3 MiB。本轮启用依据为高 RTT 测量。 [内网同构建复测](../release/bin/go-tls-smux-delay/tls-proof-64f0221d/results.json) · [高 RTT 窗口观测](../release/bin/go-tls-smux-delay/tls-proof-64f0221d/5-selected-windows.json) · [清理审计](../release/bin/go-tls-smux-delay/tls-proof-64f0221d/cleanup-audit.json)
