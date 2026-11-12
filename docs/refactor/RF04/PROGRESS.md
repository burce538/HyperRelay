# RF04推进记录

后续追踪：RF05a1已修复并发布正常FIN/TLS门限，QUIC退出继续未通过，见[当前RF05进度](../RF05/PROGRESS.md)。以下保留RF04结案时状态与原失败证据。

2026-11-03：按“修改 → 原环境发布 → 验证 → 记录”逐项执行。RF04a/b/c组件迁移阶段已完成，见[阶段结果](FINAL_RESULTS.md)；两项RF05原生退出/EOF门限仍未通过，不计成全部回归或整个项目通过。

| 子项 | 交付及验收边界 | 状态 |
| --- | --- | --- |
| RF04a StreamEngine | TCP监听接入与业务准入、建连、计费relay、半关闭和实际回收分离；独立引擎关闭边界及旧路径回归 | 已发布原三Node并验收，见[结果](STREAM_ENGINE_RESULTS.md) |
| RF04b PacketEngine | UDP监听接入与完整报文处理分离；保持所有权、三层字节额度、会话额度、双向计费及应用等待五秒策略 | 组件已发布验收，见[结果及两项失败边界](PACKET_ENGINE_RESULTS.md) |
| RF04c UDP会话分片 | 稳定键分片、同键占位唯一、锁外拨号；旧实例退出不能删除新实例；规则代际/监听身份隔离 | 已发布原三Node并验收，见[分片结果](SESSION_SHARDS_RESULTS.md) |

RF04结案版三Node：`3a2940e094047309ffd5e0f85d6d67db734b1f0bbbbe9cd95669d36ca3d5c27f`。Master未变，原8条规则未改。a/b摘要保留当时未完成状态；最终发布`substep=RF04`、`whole_task_complete=true`只指组件阶段完成。c最终范围119项通过；QUIC远端物理退出五秒门限（旧RF04a也复现）、TLS完整载荷后偶发closed pipe（未改原生二进制）保留为RF05未通过项，本轮未重测，不称Linux Agent/tunnel完整回归通过。旧版复现不证明新旧触发概率相同。

下一项RF05先处理上述两项门限，再按方案推进适配、池与原生内存。继续只扩大到受影响路径验证，复用原环境和有界夹具，保存完整日志、聊天输出摘要。RF03[内存分类与后续门限](../RF03/MEMORY_ACCOUNTING_AND_HANDOFF.md)继续有效，原三个暂缓项及L08正常四流性能未决不变。RF04未补测新版峰值、最大容量或正式长稳，也未宣称整链性能收益。
