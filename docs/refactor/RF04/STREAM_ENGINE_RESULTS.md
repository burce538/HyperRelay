# RF04a StreamEngine拆分结果

2026-11-02：RF04a已完成修改、原三Node发布、验证和记录。RF04b PacketEngine、RF04c UDP会话分片仍待处理，RF04整体未结案。

## 实现与关闭顺序

`pkg/forwarder/stream_engine.go`新增独立StreamEngine及构造配置，接受调用方提供的业务连接，不绑定端口，也不持有物理隧道池。负责TCP/用户规则准入、pending、目标选择/拨号、PROXY头发送、双向有效载荷计费、策略包装、relay、半关闭及真正退出后的归还。

`TCPForwarder`保留原构造/Start/PrepareListener接口，作为监听适配器持有监听额度、监听lease及accept循环；实际接入委托给引擎，ListenerManager的提交与代际交接不变。目标选择、PROXY头、计量包装和relay主体逐段与RF03上一版比对，除接收者名称外一致，未引入新线格式、错误码或配置项。

引擎现在可脱离accept循环独立使用，因此在同一短锁内登记连接和工作计数，并与StopAdmission互斥。不能依赖原适配器的accept工作计数来覆盖“已接入、尚未启动业务协程”的窗口。同步准入失败也先真实Close、归还所持额度，再结束工作计数；慢Close及迟到拨号保留原额度。这是拆分后必须具备的生命周期契约，不据此声称旧适配器已有相同窗口的产品故障。

适配器退出顺序为：停止引擎接入/取消建立 → 关闭监听 → 引擎关闭跟踪连接并等待准入/业务实际退出 → 等待accept循环 → 归还直接Start的监听额度。先关闭业务连接可解除接入阶段PROXY地址读取的等待。引擎配置一旦接入或退休，旧配置setter拒绝替换，避免改换额度归还对象。取消不能强制结束不配合的第三方Close/I/O；仍保留实际回收屏障，不承诺任意组件五秒退出。

TCP/UDP双向成功Write计费、RF03所有默认额度、原限速/配额语义保持。未提前借出两个大buffer，未修改复制器或UDP数据路径，RF01完整传输适配仍归RF05。

## 验证

[测试摘要](2026-11-02T13-38-27-802Z-a24aa5/summary.json)：Windows定向TCP/引擎检查及完整Agent/resource/relay/pool/lifecycle通过；原VM1 Linux完整相关包共**212项**，forwarder61、Agent44、tunnel77、resource18、relay3、pool8、lifecycle1。新引擎5项检查覆盖：

1. 无引擎监听器的调用方式、客户端半关闭后的完整响应及双向精确计费。
2. pending拒绝时慢Close仍持有TCP/规则额度，Close等待同步准入结束，不拨号、不归还其他pending所有者。
3. 接入阻塞在RemoteAddr、业务协程尚未启动时，Close仍能关闭并等待；停止后不新拨号，拒绝连接被关闭。
4. 取消后迟到非空目标连接的慢Close，实际处理结束前保留TCP、规则和pending，结束后归零。
5. 独立引擎已开始接入或退休后，适配器不能替换策略/peer配置。

完整Agent回归中复用既有[20轮四协议回收](2026-11-02T13-38-27-802Z-a24aa5/native-cycles.json)：QUIC auto/stream交替、TCP/UDP、规则/用户策略变更与删除；14类计数前后均0，最终goroutine20、FD10，双向计费5280B一致。该测试属于本次完整包运行，未另起独立进程重复测量，不将短循环写成长稳或最大容量。测试二进制交叉编译后在原VM1运行，没有新建环境或安装工具链；没有运行race detector。Windows完整forwarder原时钟/ICMP限制保持，完整包在Linux验收。

## 原环境发布

[发布摘要](2026-11-02T13-39-25-892Z-98a5b3/summary.json)明确`substep=RF04a`、`whole_task_complete=false`、`performance_claim=false`。沿用原构建和离线打包，校验包内Node哈希，备份和恢复保护后按出口→入口→目标备用Node逐台发布。

三Node实际运行：`56f85e1e2c88fb26605a9d9073d4eb3061cc9f3e96aab82a7c8d57fe9268ed04`；上一版备份：`2a8ee326f43d37aff86ffa0300546c5c411392aeea68598059d0665a34bdb778`。Master原进程和`1bd30171b27e750c45210f21563f1ec927231ab193650f61e9aa5e1f2674c789`保持。

原环境420 UDP内容、12 TCP半关闭、8精确计费场景通过，实际/预期均1,084,172B。原8规则、组/schema、NIC、计量待处理和自有临时用户/规则/服务/防火墙核对通过；三个恢复timer均已撤销。[实际启动额度](2026-11-02T13-39-25-892Z-98a5b3/active-admission-limits.json)核对原10项数值，未导出完整参数/环境；[清理](2026-11-02T13-39-25-892Z-98a5b3/cleanup.json)通过。日志、二进制和备份按运行ID保留，未恢复历史数据库。

本次交付是职责和生命周期边界调整，没有整链吞吐、CPU或分配收益结论。下一项按[推进记录](PROGRESS.md)进入RF04b；原暂缓项、L08四流性能和后续内存/容量/长稳门限保持。
