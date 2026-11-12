# D01：转发文档校正与证据范围

状态：已完成内容、链接、数值、源码与版本核对（2026-10-29）。本项仅修改文档，不重新发布或发压；沿用P03-4已验收的Node `eef5996f88477abc545bee066a02b47e8fbcf10f86686bc173d0bbf46006aeb3`。

## 当前阅读入口

- [架构与代码逻辑](FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md)：当前实现、资源预算、认证、计费、生命周期及代码入口。
- [TCP/UDP历史测量](udp_vs_tcp_tunnel_performance_analysis.md)、[异步与Datagram历史校正](udp_quic_datagram_and_async_performance_analysis.md)：保留历史数值，撤回不能由当时证据支持的机制/容量结论。
- [P01全协议表](P01_BENCHMARK_RESULTS.md)、[P02弱网](P02_WEAK_NETWORK_RESULTS.md)、[P02-C](P02_SOAK_RESULTS.md)、[P03窗口](P03_TCP_WINDOW_FIX_RESULTS.md)、[P03同槽](P03_SMALL_REQUEST_RESULTS.md)：各自有版本、条件与未覆盖范围，不混为同一轮成绩。
- [推进路线](FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md)、[执行记录](FORWARDING_REVIEW_EXECUTION_LOG.md)：已完成、暂缓与观测限制的主索引。

## 校正映射

| 原描述 | 校正后的含义 | 主要核对依据 |
| --- | --- | --- |
| 未调用SendDatagram/ReceiveDatagram | 旧代码阶段摘录；当前确有原生路径及可靠流回退 | `pkg/tunnel/quic_datagram.go` |
| 300Mbps物理上限/固定协议冠军 | 只能作为原条件观测；各报告版本/参数/环境不同 | P01、P02、P03原始及报告 |
| 125000PPS×1400B×8≈350Mbps | 正确为1400000000bit/s=1.4Gbps；不能把两VM调用扣到一个核 | 算术复算、分主机口径 |
| UDP有边界所以禁止批处理；GRO全是网卡硬件 | Linux有批量/分段/接收卸载，收益与支持依具体路径，GSO可由软件执行 | Linux UDP手册与内核卸载文档 |
| syscall/softirq/splice/GC/分片是唯一瓶颈 | 缺少匹配采样则保留为假设；已有窗口/积压根因用实际连接证据 | P03实际窗口/槽/阶段与CPU限制 |
| http隧道执行HTTP升级 | 当前是裸TCP+smux；WS才执行HTTP Upgrade；与HTTP出站代理另行区分 | `pool.go`的DialHTTPPlaintext/DialWS |
| 32KB池、4096/8192当前队列 | 当前池66KiB，forwarder每会话128包、规则32MiB/进程128MiB；旧值注明历史 | `pool/pool.go`、`forwarder/udp.go` |
| 每规则一个ChannelID | 按UDP逻辑会话/通道分配，规则可有多个源会话 | `quic_datagram.go` |
| 零握手/零GC/消灭背压/无感恢复/100%连通 | 预热仍需逻辑建立，池仍有分配/GC，队列仍会等待/丢弃，已有TCP不能透明重放；MTU恢复有未通过项 | 源码、P02-C事件、P02-MTU及P03 |
| WebSocket就是加密控制信道 | ws/wss由URL与部署决定；数据面身份授权与内容加密分别说明 | Agent、wsutil、安全交换 |
| 截图评级可代表弱网/所有业务 | 仅限当时条件；jitter、吞吐和用户容量不能替代请求失败/尾延迟 | P01口径、P02弱网、P03 |
| 单向/读入计费、任意EOF全关闭 | 双向成功Write业务字节，排除协议头；正常半关闭允许反向排空 | TCP/UDP、relay、已知字节/半关闭验收 |

## 历史保留与验收规则

原文逐字节保存于`benchmarks/2026-10-29/D01/docs-before-1793239522878/`，该目录manifest记录四份文档SHA256。其内容包含当时推测，属于历史存档。两份历史性能页保留第一份测量矩阵的全部数值/命令/包率/抖动列，共7与9条记录；去掉的机制评级列和业务容量推算仍在完整原文，未改写为实测。

现行架构不再把旧未鉴权帧格式、共享池简化键、单向计费或无损热更新当成当前协议；读实现时以scope/身份/配置代际与成功Write口径为准。没有独立证据的历史测量不反推精确源码日期或网卡配置。

验证包括本地文件链接、表格列数、存档哈希、历史数值逐格比对、算术和关键默认值/调用路径校验，并复核文档修改没有改变已验收Go源码/运行二进制。数据证据见`benchmarks/2026-10-27/forwarding-review/D01-history-table-validation.json`与`D01-docs-validation.json`。

## 继续保留的限制

- QUIC运行中热降MTU后的持续失效/自动恢复按用户要求暂缓，未验收仍未验收。
- P02-C是旧P02-A版本中等负载3660秒；新版全协议峰值、容量边界和3660秒连续长稳已分别完成，见[P05性能表](P05_BENCHMARK_RESULTS.md)、[P06容量表](P06_CAPACITY_RESULTS.md)、[P04长稳](P04_SOAK_RESULTS.md)。三项属于各自负载和时长的证据，不合并为满峰值一小时或最大用户SLA；P04零稳定缺失目标达到。原三个历史问题继续暂缓。
- C历史CPU进程/整机总账差异与旧单个UDP未回显的原因没有被文档改写成已解决；按本次用户要求暂缓专项排查，保留观察与原始证据。
- 新P03的TLS工作点与小请求成功是明确条件下的证据，不承诺任意RTT、丢包、并发、方向或OS的SLA。

三项后续记录的状态和恢复条件以[路线中的暂缓表](FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md)为准。新版全协议峰值、容量边界和3660秒连续长稳已分别完成，见[P05性能表](P05_BENCHMARK_RESULTS.md)、[P06容量表](P06_CAPACITY_RESULTS.md)、[P04长稳](P04_SOAK_RESULTS.md)。三项属于各自负载和时长的证据，不合并为满峰值一小时或最大用户SLA；P04零稳定缺失目标达到。原三个历史问题继续暂缓。
