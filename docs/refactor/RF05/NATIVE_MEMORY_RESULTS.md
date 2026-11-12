# RF05d：原生存储、退役及诊断

2026-11-03代码与原Linux检查完成；发布、最终版本和Master接收验证统一以[阶段最终结果](FINAL_RESULTS.md)为准。

## 保护口径

共用的nativebudget位于本地quic-go fork公开子包，smux与项目QUIC共享进程账本。当前编译期默认（尚未新增运行时调参入口）：进程512 MiB、池/服务监听范围256 MiB、物理会话48 MiB、逻辑通道8 MiB；QUIC双向Stream的两个方向受共同的8 MiB父额度约束。它们是同一持有物的多层约束，不能相加当作多份实际分配。

charged_bytes包含活动存储按容量/元数据额度计费，以及明确的固定状态预留；reserved_bytes单独显示QUIC每物理连接8 MiB固定元数据预留。8 MiB先于项目QUIC拨号/服务端连接构建准入，覆盖有数量边界的控制帧/accept/流/握手和历史处理临时状态，不是预先make一块8 MiB缓冲。sent-history本身另按实际保留的Frame/StreamFrame slice容量申请。不是精确堆分配或严格RSS总账。

| 持有物 | 申请与真实归还 |
| --- | --- |
| smux session/accept/shaper固定存储 | 创建前256 KiB保守额度；读、shaper、send真实工作结束，关闭排队请求/未accept流后归还。 |
| smux stream/小帧 | 流创建前1280B；ring初始8槽×32B，扩容时先申请新容量、复制完成再退旧容量，保留容量直到流清理。payload按1..65536B二次幂容量＋24B，allocator所有者保留到实际Read/丢弃/Close归池。未认证SYN也先受保护。 |
| smux取消写 | 排队副本和128B请求额度由队列持有；实际send完成或关闭排空才归还，取消调用不能提前退款。 |
| QUIC packet/GSO | 普通1452B＋512B额度，大buffer为20 KiB＋512B；接收前、发送打包前申请。coalesced引用最后释放、实际发送/丢弃/批量读退出后归还；预CID缓冲也计账，能路由后只增加下层额度，不重复申请已有父层字节。 |
| QUIC Stream/retransmit | 小帧按准确Data长度＋256B；池帧按1452B＋256B；特殊大帧与split副本也申请。收到后转入流范围，ACK、取消、关闭及重传实际转移按所有者归还。 |
| QUIC sorter | map/gap元数据按队列高水位每项256B保守额度；Pop后仍保留map容量额度，Clear才归还。切片沿用原frame所有者，不产生未计费的小片副本。 |
| QUIC sent history | 256B＋cap(Frames)×sizeof(Frame)＋cap(StreamFrames)×sizeof(StreamFrame)；ACK/丢包/路径探测移出历史、Retry及最终关闭处理退款，未发出的payload也在错误路径释放。 |
| QUIC原生Datagram队列 | send32/receive128数量限制保留；先验字节与槽位再复制，send长度＋128B/receive长度＋64B；Pop/Receive后交给受固定预留保护的有界打包/调用交接，关闭排空实际队列。接收解析借用当前packet，队列接管时才复制。 |
| closed-CID | 保留payload容量＋1024B＋每CID128B；关闭重发队列副本另持有额度。协议定时到期或Transport实际关闭、回调退出后清理，不提前忽略退役状态。 |

原流控参数、拥塞窗口、MTU算法保持。触及内存保护线时会拒绝建立/分配、丢弃不可靠报文或结束对应物理连接；同一物理连接上的逻辑流可能共同受影响。正常流控窗口不保证所有允许的待接收字节都能同时获得本地内存额度。默认数值以防止无界增长为起点，RF10还需按真实并发、RTT、堵读比例和内存调优，不能据此承诺原1024个物理槽都可同时建立QUIC。

## 真实退出与适配收尾

池关闭等待逻辑I/O；原生scope退役后，配置物理额度和共享退役条目仍保留到原生存储归还。正常收尾最多额外等待25ms，较慢退出异步保留额度和可见状态，避免阻塞配置工作器。不是25ms强制释放。

provider原始连接所有者和provider.Close同时启动、两边实际结束才返回，Close只执行一次；这避免关闭顺序互相等待。仍不宣称可强杀忽略关闭的第三方代码或覆盖所有provider私有内存。

Node诊断新增native_memory的charged/reserved/peak/limit/rejected、固定十类native_storage和池native_memory。字段不含端点、身份或代理URI，快照时读取原子计数；Master需同步构建共享接收类型，旧Master会丢弃新增字段。RF08完整预算/退役/观测成本工作仍未代办。

## 验证与证据

最终测试清单：2026-11-03T06-33-20-666Z-5b1069。项目268项、原生41项；受影响用例在原VM1实际运行，部分未受影响结果重建Linux测试二进制、SHA256完全相同时复用2026-11-03T03-07-20-764Z-faae31原环境结果。清单逐项记录来源，不伪称全部重新执行。Windows仅交叉编译和go vet，未运行Windows测试exe，未运行race。

覆盖：小帧/ring上限及20次回收、未accept SYN保护、碎片/gap及20次回收、父子额度回滚与并发退役、原生Datagram先准入后复制/关闭、coalesced引用、split、ACK/丢包/history失败清理、100次closed-CID销毁及超时、真实QUIC堵读触线关闭与归还。项目四协议40轮内容与断连后native额度归零；原Agent20轮循环同时检查native/provider真实所有者，并在整个包退出后要求归零。

测试发现并修复了客户端1-RTT crypto sorter元数据未归还、连接ID构建失败收包未归还；普通EOF完成也清理sorter保留容量，当前frame回调只调用一次。原Agent用例的监听器空闲收包batch是仍在工作的所有者：先等空闲基线稳定，再比较循环前后。本次Linux空闲batch为15,712B，20轮前后相同；最终关闭监听器和整个测试包后native/provider额度仍须归零。初始失败日志保持在各证据目录，不改写成通过。

分配器微基准（原VM1、1400B、每组100万次×3）：无额度9.779～10.24ns/op，单层额度25.27～26.98ns/op，生产四层额度53.62～54.80ns/op；全部0 B/op、0 allocs/op。这只反映allocator Get/Put开销，不能换算为隧道吞吐，也不能替代新版峰值/容量/长稳。

当前Linux amd64实际浅层布局：MultiSessionPool312B、poolChannel72B、Claim24B、native Budget72B；均不含其引用的动态对象。真实QUIC堵读夹具将server门限降为256KiB，峰值261,369B、拒绝2次、实际关闭后0；该夹具值不替代生产默认。

TLS/HTTP/WS外层封装、内核socket、Go size class/池/GC/栈及不透明provider内部内存不属于精确活动字节账本；原应用UDP预算保持独立。RF06计划、RF07磁盘、RF08完整观测、RF09有效收益优化和RF10最终性能/容量/长稳继续按主方案。运行中MTU恢复、历史CPU差异、旧UDP单包缺口仍按用户决定暂缓。
