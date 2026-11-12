# HP04a 协议预算局部信用

2026-11-04完成，见[最终汇总](2026-11-04T03-33-27-904Z-c4ddd4/summary.json)、[完整性](2026-11-04T03-33-27-904Z-c4ddd4/acceptance.json)、[账本](2026-11-04T03-33-27-904Z-c4ddd4/ledger-audit.json)。下一项HP04b，HP04整体尚未完成。

Claim/已知smux存储拥有者在同一连接/通道预算内复用已扣额度的小额信用。仅在还有至少两个实际存储拥有者时保留，最多64KiB且不超过本域限额1/8；不提前整额预留，每次缺少多少才向所有祖先补多少。命中只更新本地状态，不再向祖先TryAcquire/Release。预算压力回收空闲信用，实际在途存储不退款；排空、退休和最后持有者退出清掉信用及登记索引。

共享Process和QUIC监听/接收预算不启用缓存。QUIC连接在metadata固定预留之后显式启用，子通道继承；smux在固定session metadata申请完成之后显式启用，固定metadata不混入可复用存储拥有者计数。旧原始TryAcquire/Release保留，固定AcquireReserve不进入缓存。MoveTo仍先成功补齐目标层级，才移交拥有者/归还源；祖先不重复扣减，失败不动源。512/256/48/8MiB限额不改。

charged_bytes继续包括实际存储及未使用信用，reserved_bytes仍表示原固定metadata预留；新增local_cached_bytes/cache_available只描述该预算本地信用，不冒充递归汇总、RSS或有效载荷。Master同步发布保留新增观测字段。非准入分类统计尚保留，交给HP04b单独处理。

最终351项原Linux通过：nativebudget6、smux27、ACK/history2、QUIC10，以及pool/relay/tunnel/forwarder/Agent/Master service306；最终候选无结果复用。覆盖迁移/回滚/压力/退休、smux半关闭/取消、重传历史、四协议回收及原计费契约。此前两个未发布候选因共享接收祖先保留1408B信用而失败，原始失败保留；显式缩到连接/通道后，回收专项及整组重新通过。空wire包执行目标导致的工具失败也保留，没有把它计为产品通过项。

Node与Master发布后分别复验420包内容、12半关闭、8精确计费（每8组用户1,084,172B）。当前TLS UDP1200B/5000PPS/24秒收到120000/120000包，P99 3.220ms，FD/pidfd增长0，规则288000008B、用户576000016B精确；不据此声称峰值或提速。原规则/组/schema/NIC/额度保持，临时资源/恢复timer清理，owner/stream/sidecar及确认连续，无pending/backlog，没有恢复旧库/journal。

Node 074a41ff78277645de5ba54678a15c3e3475db777dc27e9f8c5da5f0d481bda7；Master e4956901f5c18dc103bde329828d64af4041319df6ac76cecc88ac55fdf7b7a7。Windows只编译/静态/编排，运行在原Linux；未运行race detector，不称全仓。HP04b/HP05/HP06及原暂缓/受限项目保持后续。
