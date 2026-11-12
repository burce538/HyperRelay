# RF05a2：取消握手后的远端退出

2026-11-03：原VM1在服务端刚完成物理准入时取消客户端拨号，旧生产源码复现远端所有者等待idle超时，见[基线](2026-11-03T01-52-57-600Z-dc27a6/linux-tests.json)。根因是quic-go Transport.doDial的取消分支调用立即destroy，不发CONNECTION_CLOSE；取消可能与远端握手完成竞态。改走正常CloseWithError，再保留原本等待run退出及context cause返回，不提前退款、不改变生产超时。

[检查](2026-11-03T01-56-21-483Z-dc930e/summary.json)：原VM1完整tunnel80/Agent44通过；取消通知用例额外20次、原生四协议20轮回收额外独立3次通过，原五秒门限不变。黑洞夹具验证通知全丢时额度继续保持，协议timeout真实发生后归还；夹具缩短超时仅为有界验证，生产握手5秒/连接idle30秒未变，不承诺黑洞必在五秒退出。原目标/网络条件恢复与MTU动态恢复没有混为一项。

[发布](2026-11-03T01-57-18-160Z-2f10b0/summary.json)：三Node为3a7c7428f66adca05e75c256c1c34492f27ad83fbd386595193644749fe14bdd，原a5c3131ca2ed1f03f22dc255c483858506d59584a5f9d311c99c0d62ccd4cb6d备份保留。420 UDP内容、12半关闭、8精确计费及Master/8规则/组/schema/NIC/账本/临时资源/恢复timer清理通过。RF05b/c/d仍待处理，本项未结案整个RF05；Windows未运行测试exe。
