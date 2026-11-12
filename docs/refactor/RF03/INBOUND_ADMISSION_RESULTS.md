# RF03c4：入站物理所有者及待认证通道准入

状态：2026-11-02完成修改、原环境发布、验证和记录。保护TCP/QUIC入站物理连接所有者及建立阶段处理工作，RF03整体未完成；授权出口UDP活动会话、出站物理池总量与完整内存映射仍需推进。

## 问题与选择

原TCP出口在Accept后直接启动协议探测/握手goroutine；smux及QUIC接受逻辑stream后也直接启动业务认证。十秒建立期限限制等待时长，不限制同一时刻的工作数量。QUIC的`Listener.Accept`发生在TLS握手完成后，仅在应用Accept处限制，不能保护握手中的连接状态。

物理TCP在TLS/WS/明文smux建立后仍可能空闲，QUIC也可在没有任何合法业务请求时维持连接。本项选择对**整个入站物理所有者生命周期**设限，而非只对最初十秒计数；同时单独限制逻辑通道的待认证/建立阶段，保留原预热连接的行为。

| 额度 | 默认值 | 配置及范围 |
| --- | --- | --- |
| 入站物理连接所有者 | 1,024 | `-inbound-transport-limit`或`NYANPASS_INBOUND_TRANSPORT_LIMIT`；同进程所有TCP/QUIC出口共享 |
| 入站逻辑建立处理工作 | 1,024 | `-inbound-auth-limit`或`NYANPASS_INBOUND_AUTH_LIMIT`；同进程所有协议共享 |
| 每物理连接逻辑建立工作 | 128 | 固定保护，跨该连接上的TCP/UDP请求；不是认证peer/IP总量 |

前两项均为正整数，参数优先于环境；首次取得预算后不能替换，调整需重启。默认值是起始保护值，未预留对应内存，不是容量/最佳参数实测。不能与c2的业务pending或TCP工作槽相加，当成多份物理工作/内存；一段真实工作可同时受不同准入条件限制。

## 实现及持有边界

- **TCP/TLS/HTTP/WS**：实际Accept后，在启动探测/握手goroutine前申请；先登记真实连接再启动，避免Close遗漏刚接收的连接。TLS握手、WS升级、明文smux及之后的空闲物理连接共用该所有者。实际Close返回后才移出登记并释放根句柄。
- **QUIC**：使用已有quic-go `Transport.ConnContext`，在创建本连接状态/启动握手工作前申请；不是等`Listener.Accept`才保护。context随握手失败或连接主循环退出而取消，通过`context.AfterFunc`归还根句柄。明确持有Transport与UDP socket并在关闭时清理；原QUIC配置/ALPN/业务线格式不变。
- **逻辑通道**：接受stream后，在启动认证goroutine之前申请进程和本连接额度；满时关闭该stream，不增加预算等待队列、不启动目标拨号。挑战、签名验证、授权目标拨号及建立ACK均在建立额度内。只有目标准入与ACK成功后才结束该阶段；仅有有效签名或TLS完成不足以释放额度。
- **失败及退出**：失败通道的实际关闭完成后才归还建立额度。成功通道结束建立额度，但处理器继续保有物理所有者引用；UDP双向工作和QUIC Datagram统一接收工作各自保留句柄。即使物理Close已返回，旧UDP Read/Write忽略取消时仍占物理所有者额度，直到工作实际退出；重复归还幂等。
- **拒绝与观测**：使用`inbound_transport/inbound_auth/connection_auth`区分本地拒绝来源，限速日志在组件锁外输出，每预算30秒至多一次，无IP/用户/认证材料。没有每报文查表或准入分配；完整在线数值观测仍由RF08处理。

smux被拒通道的Close沿用原库有界FIN关闭；该调用可能等待原30秒关闭期限，并非保证客户端立即收到拒绝。不会为此创建额外关闭goroutine，影响范围是该物理连接的接收循环；本项不宣称解决所有关闭尾延迟。QUIC失败建立则取消读写，成功流保留既有FIN/半关闭行为。

## QUIC错误清理修复

检查实际本地库发现：`ConnContext`已经创建后，连接ID生成若返回错误，旧`server.go`直接返回，没有取消context。新增预算会在此路径遗留。本项只补`cancel(err)`，让该真实构造失败走既有context退役链；强制连接ID生成失败的项目级集成测试验证占用回到0。没有升级依赖或改变库版本，manifest单独纳入该vendored文件哈希。

## 验证

| 检查 | 结果 |
| --- | --- |
| 三种准入边界、成功转阶段、重复释放及真实工作持有 | 不越界；已接受处理器可保留物理引用；全部退出后归零 |
| 16工作器并发、每工作器200轮 | 物理峰值≤4、建立峰值≤3，结束后两类占用为0 |
| 配置冻结和0/负数/非数值/空值/溢出 | 拒绝非法值，不替换已使用对象 |
| TCP不发首字节，占满物理额度 | 第二条TCP拒绝；共享QUIC在握手状态创建前拒绝；释放后QUIC恢复 |
| TLS/HTTP/WS/QUIC每连接待认证压力 | 拒绝不达目标；旧通道关闭后恢复；建立额度满时已有TCP回显仍正确 |
| TLS与QUIC共同竞争进程待认证额度 | 同一进程保护生效，未授权新请求不拨号；释放后恢复 |
| 物理连接实际Close阻塞 | 额度不提前归还；Close完成后恢复 |
| TLS UDP、QUIC Datagram和强制Stream回退，目标Read忽略Close | 已关闭物理连接的旧UDP工作仍占所有者，新连接不能绕过；读取退出后归还 |
| QUIC构造时强制连接ID生成失败 | 失败context被取消，物理占用归零 |
| 显式QUIC Transport/UDP关闭 | 关闭后原UDP端口能再次绑定 |
| 原VM1 Linux | resource14＋tunnel69＋Agent43，共126项顶层检查通过 |
| Windows | 完整resource/Agent、四协议/安全/建立寿命/新准入相关检查通过 |
| 实际Node CLI | 两参数各5个非法值、环境拒绝及参数覆盖无效环境，共14例通过 |

[验证摘要](2026-11-02T12-16-30-664Z-fc1909/summary.json)及同目录manifest/linux-tests/cli-validation关联源码、vendored修复、测试二进制及日志哈希。初次定向Windows夹具拨号QUIC通配绑定地址，被OS在到达服务端前拒绝；改为显式loopback拨号后边界断言通过，保留development-checks说明，不将首次开发运行记成正式通过。

只运行受影响的resource/tunnel/Agent及Node入口；未重复未改动的forwarder/pool整包、报文微基准或全量峰值/容量/长稳矩阵。未执行race detector，没有新建环境或安装工具链。新增额度只在建立/关闭阶段申请，未测新建连接率或高竞争成本，不能宣称性能提升或不变。

## 发布及清理

当前三Node：`77cfbfeaea42ba991546b38b1fd477b05d5f236d1dc6bcad4eba89b92b70aea2`；前版c3为`ed55ee4cd5af5bf3ac072905d656fd37c784aa21ce822d1df9deec160bbe0544`。原Linux/Windows构建和离线包，三台独立备份/恢复保护，出口→入口→原目标备用Node发布，包内嵌Node哈希一致。

- [三台实际配置](2026-11-02T12-17-46-581Z-dc88cc/active-admission-limits.json)：入站物理及逻辑建立额度均默认1,024，原TCP16,384、业务pending1,024/peer128、用户UDP64 MiB保持。审计只导出指定数值、来源、PID和哈希，不输出完整参数/环境，也不冒充线上占用接口。
- 420个UDP内容、12个TCP半关闭、8个精确计费用例通过，实际/预期均1,084,172字节。低阈值压力在原VM1受控测试二进制验证，未在正式服务撞满1,024条连接。
- Master仍是原进程与`1bd30171b27e750c45210f21563f1ec927231ab193650f61e9aa5e1f2674c789`；原8规则、组配置/schema、NIC、计量待处理以及自有临时用户/规则/服务/防火墙、三个恢复timer核对通过。

[发布摘要](2026-11-02T12-17-46-581Z-dc88cc/summary.json)和同目录release/runtime-audit/guard-audit/cleanup关联发布、备份及最终核对，明确`whole_task_complete=false`。

## 后续及校正

本项不是所有OS FD/内存或完整抗攻击保护。QUIC在ConnContext前仍有报文接收、解析、验证与库队列；每连接默认stream额度和窗口不等于进程内存账本。入站保护不覆盖本机主动创建的隧道池，也没有按未认证源IP模拟可信peer公平分组。

核对确认：**原4096 UDP会话上限仅位于入口forwarder**，不包括`ServerSecurity.Dial`后的授权出口活动UDP目标。c2 pending和本项建立额度会在成功后释放，物理额度及QUIC原生每连接stream限制不能替代该活动会话上限，smux授权客户端仍可在单物理连接上创建许多成功UDP目标。此项明确纳入RF03c5a，不能再写成“Node全部UDP会话已保护”。

后续按[预算清单](RESOURCE_BUDGET_MAP.md)顺序推进：**c5a授权出口UDP活动工作准入 → c5b出站物理池进程/对端总量 → c6完整内存映射与多类循环回收**。跨节点阶段错误分类、协议库/池适配、计量磁盘与完整观测仍按RF05/RF07/RF08保留。原三个暂缓项及L08性能未决不变，不进入RF04。
