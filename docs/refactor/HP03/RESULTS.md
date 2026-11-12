# HP03 UDP拥有域缓冲复用

2026-11-04完成，见[汇总](2026-11-04T03-13-58-920Z-6e8b9b/summary.json)、[最终审计](2026-11-04T03-13-58-920Z-6e8b9b/acceptance.json)、[账本](2026-11-04T03-13-58-920Z-6e8b9b/ledger-audit.json)、[Master观测字段](2026-11-04T03-13-58-920Z-6e8b9b/cache-observation.json)。下一项HP04a，整体优化尚未完成。

PacketArena按规则运行实例绑定不可变的进程/用户/规则预算。只复用已经扣足容量和元数据的槽位；每域最多一个空闲槽，且只有另有至少两个活跃报文才保留。槽位补充/实际退款才遍历祖先预算，缓存命中不再逐包跨层申请和释放，也不取得新的buffer/元数据对象。未按每会话预留大块；排空后缓存全部退款。

压力申请先尝试回收确实空闲的槽位，保留在途报文；预算注册表只在建立/退出、压力路径使用，TryLock避免跨域锁反转。停止生产时关闭arena，立即清掉空闲，真正持有者稍后归还时才退款；旧票据、重复归还和代际保护保持。PacketMetadataBytes按新增拥有指针的实际结构大小相应增加，限额数值和66KiB底层存储未改；arena/预算索引自身属于固定运行元数据，不声称预算等于RSS。

保留旧queued_buffer_bytes作为已扣额度总量，仍含在I/O存储，现在也含缓存预留；新增cached_buffer_bytes和buffer_cache_available明确空闲缓存及忙锁不可用。各字段是非事务诊断采样，不用于替代硬预算裁决；未把缓存伪装成已释放内存或业务有效载荷。Master同步构建发布以保留新增观测字段，现有授权/账本/线协议不变。

306项原Linux检查全部新执行通过：pool12、relay3、tunnel92、forwarder85、Agent69、Master service45。新增4项顶层测试覆盖复用及旧票据、稳态零新增逐包分配、跨域压力、部分失败回滚、关闭时在途保留、并发关闭与多轮回收。原队列满/用户隔离/时效/关闭/确定字节检查保持通过。Windows只构建/静态/编排，未跑Windows网络exe或race detector；不是全仓测试。

Node滚动发布和Master发布后分别完成420个UDP内容报文、12组TCP半关闭、8组确定字节计费，用户每8组实际/预期均1,084,172B。当前单一TLS UDP1200B/5000PPS/24秒工作点发送接收120000/120000包，丢失/重复/内容错误0，P99 5.052ms，FD/pidfd增长0；规则288000008B、用户576000016B精确。未做旧新A/B，未推算吞吐提升。

最终503项源/依赖及五产物、原8规则/组/schema/NIC/额度核对通过，owner/stream/sidecar保持、序号和Master确认连续，pending/backlog为0。临时规则/用户/fixture和恢复timer已清理，没有回灌数据库或journal。Node ee2d6c2a7e38809de1c4eb6b7709d1be96a3fd47c482c577eb2d37b3a01148f9；Master 7075448d452f55e2b3cc6e86eaa1ce2c3b9bc53ce81d39c11610bf74a33f0744。HP04～HP06、RF10剩余最终验收及原暂缓/L08未决保持后续。
