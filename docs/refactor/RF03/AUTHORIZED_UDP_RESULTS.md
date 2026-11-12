# RF03c5a：授权出口UDP活动工作准入

2026-11-02完成修改、原环境发布、验证和记录。新增同进程各ServerSecurity共享的授权UDP工作额度，默认4096，`-authorized-udp-limit`或`NYANPASS_AUTHORIZED_UDP_LIMIT`正整数启动配置，首次使用后禁止替换。入口forwarder的原4096保持，两类独立处理阶段分别计数，不是全Node合并4096，也不重复用户计费。

授权通过、目标拨号前申请，满时不拨号；pending拒绝及拨号失败回滚。目标接受后持续占用，实际Close及最后Read/Write/CloseWrite退出后才归还，复用c1对象内原子工作持有逻辑，不为每次I/O分配租约。TCP/UDP通过同一WorkBudget实现使用独立对象，拒绝来源为process_tcp/authorized_udp，无目标/用户材料。未改线格式或业务计费。

原VM1 resource15＋tunnel72＋Agent43，共130项；Windows相关检查及7个CLI非法值/环境优先级用例通过。涵盖mode1/2、跨服务共享、忽略Close的在途Read、未授权拒绝、pending回滚、失败同时返回socket的慢Close、25次回收及每轮1000次Read/Write显示0每I/O分配。保护值不是容量实测，未测新增原子操作的整链CPU影响，未重跑无关峰值/长稳。

[测试摘要](2026-11-02T12-32-33-012Z-10dc0c/summary.json)和[发布摘要](2026-11-02T12-33-29-788Z-16b062/summary.json)保存源码、产物、日志及备份/清理关联。三Node发布`33f9a2978139231a3ac0b7d3209756002ff522259d4b3cf985ebcae22211f73d`，实际授权UDP上限均4096；420 UDP内容、12 TCP半关闭、8精确计费通过，实际/预期1,084,172字节。原8规则、Master/PID、组/schema、NIC、计量待处理、自有测试资源及恢复timer清理核对通过；Master保持`1bd30171b27e750c45210f21563f1ec927231ab193650f61e9aa5e1f2674c789`。

没有添加用户/peer的出口活动公平调度；授权范围、c2 pending、入口策略继续生效。RF03未完成，继续c5b主动出站物理池总量、c6映射及多类循环回收。
