# RF07 进度

2026-11-03：RF07a/b/c及最终验收已完成。[最终结果](FINAL_RESULTS.md)、[最终汇总](2026-11-03T12-17-38-914Z-795415/summary.json)记录211项最终候选Linux检查、原环境发布、旧新版本组合、迁移与计费验收；下一项RF08。

| 子项 | 范围 | 状态 |
| --- | --- | --- |
| a Node存储健康与读取边界 | 有界读取/批次校验、空间/只读/写失败保护、新业务准入、同步不确定重试及最小健康字段 | 已完成173项及原环境发布验收；真实ENOSPC夹具已卸载 |
| b 接收/应用状态及历史索引 | 明确Master持久接收与应用/连续水位，Master磁盘/积压准入、历史stream/receipt索引预算、Node/Master零值计数索引安全回收 | 已完成203项及原Node/Master发布；[b结果](RECEPTION_AND_INDEX_RESULTS.md) |
| c 显式状态目录/控制身份迁移与回滚接管 | 保留未确认stream/sequence/内容，防止切换目录/token新建空账本；旧版接管与崩溃中断恢复 | 已完成；[迁移与回退](MIGRATION_AND_ROLLBACK_RESULTS.md)，旧journal格式保持 |
| 最终 | 固定最终版本核对批次/扣减、故障恢复、迁移/回滚及磁盘保护 | 已完成211项和原环境兼容矩阵，whole_task_complete=true仅指RF07 |

当前Node：`b08e0d76930e4e20607f603b3cf1349d3e019a8a4fce0c561c0cb71fc4ab16aa`；Master：`6a4375c2825ca428ba73c6a5566d2eb77aa23187e984cb1f07ca53f6929c27eb`。原8规则/组/schema及VMXNET3/MTU1500保持，测试资源与恢复timer清理，计量结清，备份保留，无数据库/journal回灌。

继续使用原Master/VM1～VM4。Windows只构建/静态/SSH/API编排；网络监听、转发和发压在原Linux。RF08完整观测/统一计时预算、RF09证据优化、RF10新版峰值/最大容量/正式长稳及原三暂缓、L08四流性能未决保持。
