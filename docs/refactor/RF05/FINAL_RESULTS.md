# RF05阶段最终结果

2026-11-03：RF05a1/a2/b/c/d已按修改、原Linux验证、发布、验收与记录完成。最终汇总：[2026-11-03T06-52-11-830Z-74c8ac/summary.json](2026-11-03T06-52-11-830Z-74c8ac/summary.json)。whole_task_complete=true仅指RF05阶段，不代表整个重构或正式上线验收完成。

## 交付范围

| 子项 | 结果 |
| --- | --- |
| a1 正常EOF | smux正常FIN与清理信号竞争时统一排空/EOF；保留真实取消、socket、协议、超时错误。[详细结果](TLS_EOF_RESULTS.md) |
| a2 QUIC取消/远端退出 | 取消拨号时通知已准入远端，修复静默destroy遗留；正常通知路径回收通过，完全丢失通知仍按协议超时。[详细结果](QUIC_EXIT_RESULTS.md) |
| b 传输能力/阶段错误 | 生产接入流/完整报文适配，保留报文模式和尺寸边界；授权/配额拒绝不误判目标故障、不触发错误回退。[详细结果](POOL_AND_TRANSPORT_RESULTS.md) |
| c 共享物理池/provider | 结构化身份/代际隔离、同槽拨号合并、有界池内重试、逻辑容量及真实I/O归还；原始provider准入及关闭生命周期。[详细结果](POOL_AND_TRANSPORT_RESULTS.md) |
| d 原生存储/诊断 | smux和项目QUIC原生buffer、碎片元数据、accept、重组、重传/history、closed-CID聚合保护；退役仍持额可见；Master保留新字段。[范围及限制](NATIVE_MEMORY_RESULTS.md) |

已关闭槽在选槽时同步重建；选槽后突然断链仍可能使当前请求失败，不承诺断链期间首包零失败。provider与原始所有者关闭同时启动并加入实际结束，避免先后等待，重复Close只执行一次。

## 最终验证

最终测试清单：[2026-11-03T06-33-20-666Z-5b1069](2026-11-03T06-33-20-666Z-5b1069/summary.json)。共309项顶层检查通过：

| 范围 | 项数 |
| --- | ---: |
| tunnel | 87 |
| forwarder | 78 |
| Agent | 45 |
| relay / resource / pool / lifecycle / diagnostics | 3 / 18 / 8 / 1 / 3 |
| Master service / middleware | 22 / 3 |
| 原生smux / QUIC / budget / sent history | 27 / 10 / 2 / 2 |

测试业务监听、转发和压力程序在原VM1执行。对未受影响的9个包，重建后的Linux测试二进制SHA256与已通过版本完全一致才复用原环境结果；记录有reused_from和重建校验，不声称所有用例都在最终编排中重跑。改动涉及的provider/Agent、Master接收及smux检查已重验。Windows用于构建、打包和go vet，没有运行Windows测试exe；没有运行race detector。

受控检查包含：四协议40轮内容和断连后原生额度归零；Agent原20轮循环增加native/provider所有者核对，空闲监听batch的15,712B保持基线，最后关闭整个测试包后归零；小帧、未accept SYN、碎片/gap、Datagram先准入后复制、coalesced引用、split、ACK/丢包/history、closed-CID及真实QUIC堵读回收。初始失败与夹具调整记录均保留，见[d结果](NATIVE_MEMORY_RESULTS.md)和[开发失败记录](DEVELOPMENT_FAILURES.md)。

原VM1 allocator微基准显示生产四层预算Get/Put为53.62～54.80ns/op，0 B/op、0 allocs/op；这是增加保护后的成本观察，不是转发吞吐/CPU无回退证明。

## 发布与最终审计

三台Node均为：`aa0119a70baf9c1540906451466e9d323705246188cfc66cd5679f2c8bf54748`。Master为：`f1ee052fa11a12974fddc7480c4e05d7fba22cbfe6a6822984465353790457a8`。Master仅随共享诊断接收结构更新，未更改计量模型或恢复数据库。

- [Node发布](2026-11-03T06-37-55-111Z-3c5ee8/summary.json)：原三Node逐台备份/替换，420个UDP内容校验、12个TCP半关闭场景、8组双向计费通过，实际与预期均1,084,172B。
- [Master发布](2026-11-03T06-40-31-470Z-031ef8/summary.json)：原Docker Master备份/替换；新增字段经Node心跳→Master→管理API可见；重启后另8组双向计费通过，仍为1,084,172B。
- [最终审计](2026-11-03T06-52-11-830Z-74c8ac/runtime-audit.json)：原8条规则/组定义、schema、主机boot及发布后PID符合预期；无测试用户/规则、未结计量、运行测试单元或测试防火墙表残留；四VM继续VMXNET3/MTU1500。原10项启动额度保持，新增native/provider默认值单独说明。
- 备份保留，自动恢复timer/service均撤销；本地Linux/Windows产物已构建，离线Node包内二进制SHA与运行Node一致。

最终运行节点仍持有原业务物理池和空闲收包buffer，其额度保持非零是正常现象；仅已关闭的测试所有者要求归零。charged_bytes包括固定状态预留，不是RSS。

## 后续边界

原生默认是编译期保护值。触线会拒绝、丢弃不可靠报文或关闭物理连接，同一物理连接上的逻辑流可能一并受影响。不能根据原1024个配置物理槽推导新版最大容量。TLS/WS外层、内核、Go运行时/缓存、第三方provider不透明内部存储没有成为精确RSS总账。

下一项RF06计划编译/版本应用；RF07磁盘、RF08完整观测、RF09有证据的优化、RF10固定新版峰值/容量/正式长稳仍需执行。旧性能表不作为当前二进制的新结论。用户暂缓的运行中MTU恢复、历史CPU差异、旧UDP单包缺口保持暂缓；L08正常四流峰值未决保持。
