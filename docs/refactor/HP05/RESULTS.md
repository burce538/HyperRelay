# HP05 受控分发屏障与有界拒绝日志

2026-11-04完成，见[汇总](2026-11-04T07-09-45-620Z-b78e7f/summary.json)、[完整性](2026-11-04T07-09-45-620Z-b78e7f/acceptance.json)、[账本](2026-11-04T07-09-45-620Z-b78e7f/ledger-audit.json)。HP00～HP05实施项完成，下一项HP06最终验收。

受控ListenerManager分发已经持有endpoint代际读锁；该路径不再逐包再持PacketEngine.packetGate。绑定时显式登记stopSource，StopAdmission停止通用入口、设置关闭、停用并汇合受控回调，再关闭arena和排空/等待工作者。直接调用Engine.Close也必须完成该汇合，不能只依赖RunningRule外层关闭。普通HandlePacket/独立UDP读循环保留原packetGate。队列sendMu、会话表分片锁、旧代际校验和返回路径lease检查保护范围不同，保留。

入队时间仍在入口取值，五秒有效期不延后；完整报文/源隔离/预算和计费点保持。拒绝日志移出endpoint分发锁，并通过进程级单工作器/单槽队列尽力输出；入口按原30秒窗口限频，队列满可丢警告，准确拒绝计数始终由准入维护。警告不保留报文/连接/工作引用，不让任意慢日志写入阻塞接收线程和套接字回收；没有重写其余既有日志。

376项原Linux契约通过，其中314项本次执行、62项按重建测试二进制完全相同及原日志校验复用。范围含原生预算/smux/ACK/QUIC、resource、pool、relay、tunnel、forwarder、Agent和Master service。新增3项检查证明：受控路径在通用packetGate被持有时仍能完成回显；Engine直接关闭等待实际受控回调；日志写入阻塞时套接字与工作额度仍能回收。初始专项夹具的目标类型/IPv4地址错误修正后，专项及最终完整相关包通过，未发布未验收候选。

原三Node发布后420包内容、12组半关闭、8组确定字节计费通过（用户1,084,172B精确）。当前TLS UDP1200B/5000PPS/24秒发送接收120000/120000包，丢失/重复/内容错误0，P99 2.099ms，FD/pidfd增长0；规则288000008B及用户576000016B精确。原8规则/组/schema/NIC/额度及账本归属/序号/确认保持，pending/backlog为0，临时资源/恢复timer清理，没有回灌数据库/journal。

Node 08dd01f74c6d59dc9a35d13500cdfb21e6ec24ddaf8fbf9ca7694d114f8d5dcf；Master仍300cc402f7f0a8b78dc0b8f4359d30b6cc8e8f6505229a6191a68b9064cc232d，本项未重复发布兼容Master，Windows/Linux Master产物核对保持。数据/诊断格式未改变。Windows只构建/静态/编排，网络与运行契约在原Linux，未运行race detector。没有旧新A/B或吞吐提升百分比，HP06、原暂缓/受限项及一次编排超时观察尚待后续记录。
