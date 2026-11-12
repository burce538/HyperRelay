# RF03：阶段完成

2026-11-02完成a/b/c1～c6的修改、原环境发布、验证及记录。当前三Node为2a8ee326f43d37aff86ffa0300546c5c411392aeea68598059d0665a34bdb778；Master仍为1bd30171b27e750c45210f21563f1ec927231ab193650f61e9aa5e1f2674c789，原8条规则。RF04尚未启动。

[最终验收](FINAL_RESULTS.md)汇总全部结论；[内存映射及移交门限](MEMORY_ACCOUNTING_AND_HANDOFF.md)明确尚未实现的协议聚合、provider、计划、磁盘和观测职责。阶段完成不等于全部生产资源或新版性能已验收。

| 分项 | 结果及记录 |
| --- | --- |
| a 接入租约 | 原策略/地址捕获，最后真实工作退出后归还；[结果](ADMISSION_LEASE_RESULTS.md) |
| b 报文所有权 | UDP/QUIC代际票据，完整占用及原预算绑定；[结果](PACKET_OWNERSHIP_RESULTS.md) |
| c1 TCP进程工作 | 默认16,384，真实Close/I/O持有；[结果](TCP_PROCESS_BUDGET_RESULTS.md) |
| c2 业务pending | 进程1,024、端点/认证peer128、规则128；[结果](PENDING_ADMISSION_RESULTS.md) |
| c3 用户UDP应用字节 | 默认64 MiB，与进程128 MiB/规则32 MiB共同生效；[结果](USER_UDP_BUFFER_RESULTS.md) |
| c4 入站物理/逻辑建立 | 物理1,024、建立1,024、每连接建立128，真实持有及QUIC失败清理；[结果](INBOUND_ADMISSION_RESULTS.md) |
| c5a 授权出口UDP | 独立进程默认4096，含未结束I/O；入口原4096保持；[结果](AUTHORIZED_UDP_RESULTS.md) |
| c5b 主动出站物理池 | 配置槽进程1,024、端点64、每池1..16，冷池/迟到工作也预留；[结果](OUTBOUND_SLOT_RESULTS.md) |
| c6 监听、映射与循环 | 物理规则监听1,024，共享交接、布局、9包211项及独立四协议20轮回收；[结果](FINAL_RESULTS.md) |

最终Windows相关范围、70个CLI用例、原VM1 Linux211项通过；另独立20轮循环14类活动计数均0，goroutine20→20，FD11→10，逐规则计费5,280B一致。原三Node420 UDP内容、12半关闭、8精确计费均通过（1,084,172B）；原Master/PID、规则/组/schema、NIC、账本待处理及自有资源/恢复timer清理核对通过。

失败开发检查和原始日志保留，不记成通过；8个清理工作器的延迟初始化通过真实撤销预热纳入基线，资源/FD/增长断言未放宽。详情见最终记录。

不重跑无关峰值/容量/正式长稳；原三个暂缓项及L08性能未决保持。下一阶段RF04须保持全部准入/退出/计费契约，后续未完成项按主方案RF05/RF06/RF07/RF08/RF10门限推进。
