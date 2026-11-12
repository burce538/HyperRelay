# RF05a1：正常FIN被误报closed pipe

2026-11-03：完成修复、原三Node发布、验证与记录。TLS完整响应后偶发`io: read/write on closed pipe`对应的smux正常FIN/清理竞态门限已通过；**RF05整体未完成，QUIC远端物理退出五秒门限仍未通过**。

## 原因与修复

本地smux同时使用`chFinEvent`表示收到对端有序FIN，`die`表示流清理/关闭。两边FIN均已发出且接收buffer为空时，`tryHalfCloseCleanup`会同时形成“对端FIN已收到”和“流已清理”状态。此前`waitRead`在两个信号均可读时随机选择：FIN分支返回正常EOF，die分支返回ClosedPipe，因此等待最后一次读取的调用方可能已收到完整载荷，却得到异常关闭错误。TLS更容易在原测量时序中观察到该问题，但缺陷位置是共享的smux，不是TLS加密本身。

最终修改仅在本地`third_party/smux/stream.go`：正常FIN分支和“die已触发且对端FIN已确认”分支统一调用`readFIN`。仍有接收数据则继续排空；已排空则直接返回EOF，Read和WriteTo均适用，不依靠反复选中FIN才退出。没有对端FIN的本地中止仍返回原ClosedPipe；socket/protocol/deadline分支保持原错误。没有全局吞掉ClosedPipe，也没有更改FIN顺序、wire格式、目标授权、超时、预算、流控窗口、复制buffer、计量点或依赖版本。

补丁来源与保留条件已补充到[smux本地说明](../../../third_party/smux/UPSTREAM.md)。根模块继续使用本地replacement，没有修改全局Go缓存。

## 复现与验证

先加入受控测试，在**未修改smux生产源码**的原VM1运行：[旧版复现](2026-11-03T01-12-09-929Z-093594/smux-tests.json)有2项失败，分别覆盖正常FIN/清理同时唤醒和带缓存的终止唤醒；原有abort/传输错误保护检查通过。测试直接构造可同时到达的终止信号，避免只依赖偶然的TLS调度。

[最终检查](2026-11-03T01-18-50-002Z-cd123b/summary.json)：

| 范围 | 结果 |
| --- | --- |
| 原VM1 smux相关检查 | 24项通过；含新3项顶层检查及v1/v2正常终止、缓存排空、Read/WriteTo、取消/超时/错误语义、既有半关闭回归 |
| 原VM1项目检查 | 200项通过：完整tunnel78、完整forwarder76、relay3、Agent范围43 |
| 额外重复 | [20个顶层检查](2026-11-03T01-18-50-002Z-cd123b/eof-repeat.json)：原四协议半关闭各10次，共40个协议场景；另10次TLS循环用例，每次100轮64KiB完整响应，共1000轮，每次要求旁路业务仍可读写、原物理会话未替换 |
| Windows | 只编译测试二进制、交叉编译和静态go vet，最终验证没有启动Windows测试exe或网络测试；用例名从源码读取 |

200项中的新TLS循环本身还包含100轮，不与额外1000轮拼成单一连续长稳；重复验证不是最大容量/峰值测试。Agent原生20轮五秒退出检查仍归QUIC未通过项，本次未运行，不把完整Agent或所有物理退出记作通过。没有运行race detector，没有执行上游8GB/Speed之类与本修复无关的大流量测试，也没有新建环境或安装工具链。

开发记录保留：首次共享流用例失败，是测试辅助函数在已开启旁路流后增加第二个授权目标，触发了产品预期的授权fingerprint变更撤销；[该次失败](2026-11-03T01-15-13-755Z-fbe837/development-checks.json)没有抹去。最终夹具在开流前固定两个授权目标，再使用原认证客户端运行，产品授权逻辑不改，旁路/物理会话断言不放宽。中间成功检查后进一步收敛为两个终止分支共享同一EOF决定，最终源码重新跑完整上述范围。

最早开发验证曾用非网络的`go test -list`枚举Windows测试名；此操作实际会启动测试程序，相关旧开发证据已准确标记“只枚举、不运行测试方法/网络”。最终流程改读源码，满足后续不启动Windows网络测试exe的约定。

## 原环境发布

[发布摘要](2026-11-03T01-20-45-599Z-ef4292/summary.json)：原三Node实际为`a5c3131ca2ed1f03f22dc255c483858506d59584a5f9d311c99c0d62ccd4cb6d`，前版RF04 `3a2940e094047309ffd5e0f85d6d67db734b1f0bbbbe9cd95669d36ca3d5c27f`备份保留。沿用原构建/离线包、嵌入哈希、备份和恢复保护，出口→入口→目标备用Node逐台发布；Master保持原哈希和PID。

420 UDP内容、12 TCP半关闭、8精确计费通过，实际/预期用户字节均1084172B。原8规则/组/schema、NIC、计量待处理、自有临时用户/规则/服务/防火墙与三个恢复timer清理核对通过；[10项实际启动额度](2026-11-03T01-20-45-599Z-ef4292/active-admission-limits.json)不变。未复制完整参数/环境或凭据，没有恢复历史数据库。

发布`substep=RF05a1`、`whole_task_complete=false`；Windows测试标记为未执行，构建/静态检查单独标记通过。TLS门限在resolved_gates记录，原失败路径保留作来源，实际本次验证在validation及上述检查目录；known_limitations仍保留QUIC门限`gate_passed=false`。

下一项按[推进记录](PROGRESS.md)处理QUIC远端物理退出。当前修复不代表真实断网、协议损坏、主动取消或所有传输关闭场景都会返回干净EOF；没有新增吞吐、CPU、容量或正式长稳结论，原暂缓项和后续门限保持。
