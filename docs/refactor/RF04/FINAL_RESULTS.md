# RF04阶段结果

后续追踪：正常FIN/TLS门限已由[RF05a1](../RF05/TLS_EOF_RESULTS.md)修复发布；QUIC退出继续未通过。以下保留RF04结案时结论，当前状态见[RF05进度](../RF05/PROGRESS.md)。

2026-11-03：RF04a StreamEngine、b PacketEngine、c UDP会话分片均完成组件修改、原环境发布、验证与记录，阶段迁移结案。**RF05两项原生退出/EOF门限未通过，整个项目重构、正式上线和全局回收验收没有结案。**

| 子项 | 已交付及证据 |
| --- | --- |
| a | [StreamEngine](STREAM_ENGINE_RESULTS.md)：监听接入与TCP业务、计费relay、半关闭/真实回收分离 |
| b | [PacketEngine](PACKET_ENGINE_RESULTS.md)：监听与报文业务分离、借用输入/源地址复制、固定回程接口、五秒应用等待/原预算与计费；保留原生门限失败 |
| c | [会话分片](SESSION_SHARDS_RESULTS.md)：每引擎32片、同源唯一占位、规则总额度、IPv6 zone与代际/监听隔离、锁外拨号/关闭、真实socket交接与绑定失败回滚 |

最终原VM1 Linux119项（forwarder76、Agent范围43）及Windows相关检查通过。Agent的原生五秒退出用例仍归RF05未通过项，本轮未重测；不称整个Agent/tunnel全包通过。新旧短微基准说明局部多源并发查表竞争改善、单CPU查表约多12ns，复制入队夹具接近原版、显示无新增每包分配；不推导整链吞吐、峰值/容量或长稳。

最终三Node为`3a2940e094047309ffd5e0f85d6d67db734b1f0bbbbe9cd95669d36ca3d5c27f`。420 UDP内容、12 TCP半关闭、8精确计费（实际/预期1084172B）通过；原Master/PID、8规则/组/schema、NIC、计量、自有临时资源、恢复timer和10项启动额度核对通过。详见[发布摘要](2026-11-03T00-53-54-881Z-899d67/summary.json)。`whole_task_complete=true`只指RF04组件阶段，摘要仍附两项`gate_passed=false`。

下一项RF05优先核对QUIC远端物理退出和TLS干净EOF，保留旧版对照及失败日志，不能通过放宽原超时或只取成功复测结案；随后处理适配、池共享隔离及原生内存门限。原运行中MTU恢复、历史CPU口径、旧UDP单包缺口三项暂缓和L08性能未决不变。后续RF06～RF10责任仍按[主方案](../../FORWARDING_HIGH_PERFORMANCE_RELIABILITY_REFACTOR_PLAN.md)与[RF03移交门限](../RF03/MEMORY_ACCOUNTING_AND_HANDOFF.md)执行。
