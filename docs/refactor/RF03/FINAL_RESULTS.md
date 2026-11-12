# RF03最终验收

2026-11-02：RF03阶段完成。a/b/c1～c5b及c6均完成修改、原环境验证、记录；最后版本已发布到原三台Node。阶段交付为资源租约/应用报文所有权、所列准入保护、内存分类映射和循环回收验收。**未把原生协议全部内存、磁盘、观测和新版容量/长稳列作通过**，它们有明确后续责任和门限，见[映射与移交](MEMORY_ACCOUNTING_AND_HANDOFF.md)。RF04尚未开始。

## 本次连续完成的剩余项

| 项目 | 结果 |
| --- | --- |
| c5a授权出口UDP | 进程共享默认4096，可启动配置，拨号前申请，Close及最后I/O退出才归还；入口原4096独立保留，见[结果](AUTHORIZED_UDP_RESULTS.md) |
| c5b主动出站物理池 | 建池数组/预热前预留配置槽，进程1024/端点64可配置，每池最多16；跨协议/epoch/共享引用不能绕过，迟到工作持有，见[结果](OUTBOUND_SLOT_RESULTS.md) |
| c6转发监听器 | 进程共享默认1024，`-listener-limit`或`NYANPASS_LISTENER_LIMIT`正整数启动配置；Manager与直接Start路径都保护，真实关闭/读者退出后归还，交接Pin不重复计数、绑定失败回滚 |
| c6完整映射 | 应用/队列/读复制buffer、已知对象大小、原生协议/内核/运行时/配置/磁盘逐类映射；保留已知上限、未覆盖项及后续门限 |
| c6循环回收 | 四协议、TCP/UDP、QUIC Datagram/Stream交替，规则变更/删除与精确计费；14类活动计数回到基线，FD/goroutine/内存满足预先声明的短循环门限 |

监听器计数覆盖规则转发的物理监听，TCP/UDP分别占槽，不等于所有OS监听FD；隧道基础监听及控制面仍按各组件和后续计划处理。默认值不预分配内存，也不是4 GiB VM可同时满载所有上限的承诺。

## 最终测试

[测试摘要](2026-11-02T13-07-51-358Z-9cc82c/summary.json)：原VM1 Linux共**211项**，resource18、forwarder56、tunnel77、Agent44、pool8、relay3、lifecycle1、limiter1、diagnostics3。Windows完整resource/Agent/pool/relay/lifecycle及相关forwarder/tunnel检查通过；原Windows完整forwarder时钟/ICMP限制维持，完整包在Linux执行。10项启动配置共**70个CLI用例**通过，包含非法值、溢出、无效环境和参数覆盖环境。未安装工具链、未新建环境，未运行race detector。

同一原VM的完整Agent回归包含20轮原生四协议循环；另起独立测试进程再验[20轮循环](2026-11-02T13-07-51-358Z-9cc82c/final-native-cycles.json)，不是把两次拼成连续长稳。独立运行结果：

| 指标 | 预热基线 | 最终 |
| --- | --- | --- |
| TCP、授权UDP、监听、入站所有者/建立、出站槽/端点、pending总量/规则/peer、入口UDP会话/字节、QUIC应用字节、共享池，共14类 | 均0 | 均0 |
| goroutine | 20 | 20 |
| FD（同一/proc口径） | 11 | 10 |
| GC后HeapAlloc | 779,160B | 869,296B |
| GC后HeapObjects | 2,629 | 3,000 |
| RSS | 25,673,728B | 27,021,312B |
| 20轮逐规则对账 | 按成功双向载荷预期计算 | 5,280B一致 |

预先声明的门限为：额度严格归零；FD不高于基线；goroutine最多增加4；HeapAlloc最多增加32 MiB、对象5000、RSS最多增加64 MiB，等待退出最多5秒。最终实际变化远低于这些增长门限，goroutine没有净增长；不外推长期趋势、峰值或总RSS硬预算。

开发检查有失败，均保留在[development-checks](2026-11-02T13-07-51-358Z-9cc82c/development-checks.json)。初次完整运行有一个入站所有者未在观察窗口归零；后续独立检查额度归零，但goroutine比基线多8。调用栈确认是原有CloseQueue首次启用后保留的8个工作器。通过预热中真实撤销活跃授权，确定性初始化该固定池，**不放宽资源、FD或增长断言**；最终完整回归及独立复测通过。早期运行不记作通过，也不据最终通过承诺所有单侧故障均五秒内远端退出。

## 实际布局与关键校正

[memory-map.json](2026-11-02T13-07-51-358Z-9cc82c/memory-map.json)关联Go实际布局及原生源文件哈希；[完整说明](MEMORY_ACCOUNTING_AND_HANDOFF.md)包含容量公式和不适用范围。当前Packet表示88B、固定池化额度67,696B、队列槽48B、UDPSession152B；池对象232B、每配置槽已知表示80B，均不含全部动态对象/运行时头。

smux当前v1：4 MiB为载荷token，不包括全部帧元数据，接收可有一帧越界；配置的2 MiB流缓冲不能当作v1每流硬上限。QUIC窗口、原生DATAGRAM/包/碎片/closed-CID与应用64 MiB接收预算分别列出，未称全局实际内存已统一保护。具体未实现内容保留在RF05-NATIVE/POOL、RF06-PLAN、RF07-DISK、RF08-OBS和RF10-ACCEPT门限中。

## 最终发布与清理

三Node实际运行：`2a8ee326f43d37aff86ffa0300546c5c411392aeea68598059d0665a34bdb778`。原c5b备份为`a7030121bf0b272b8a458f63a5b355efbfcedf13f8f19213ddbea1c91a872d93`。沿用原构建和离线包，出口→入口→原目标备用Node发布，各自备份/恢复保护及包内嵌Node哈希校验。

[发布摘要](2026-11-02T13-10-10-418Z-b77142/summary.json)明确`substep=RF03`、`whole_task_complete=true`，含义为本阶段完成；`performance_claim=false`。420 UDP内容、12 TCP半关闭、8精确计费通过，实际/预期1,084,172字节。三台所有相关启动数值已[核对](2026-11-02T13-10-10-418Z-b77142/active-admission-limits.json)，只导出指定数值、来源、PID及哈希，不导出完整参数/环境。

Master保持原进程和`1bd30171b27e750c45210f21563f1ec927231ab193650f61e9aa5e1f2674c789`；原8规则、组/schema、NIC、计量待处理、自有临时用户/规则/服务/防火墙和三个恢复timer清理核对通过。没有恢复历史数据库。原始日志、测试产物和备份按阶段保留，失败证据未删除。

后续按主方案进入RF04，继续保留原三个暂缓项及L08性能未决；未补新版全协议峰值、最大容量或正式长稳，不以旧版报告替代。
