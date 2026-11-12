# TLS 和 QUIC 性能优化可行性报告

2026-11-12。分析基于现有 Linux 部署、最近一次 VM4 → VM1 → VM2 → VM3 全链路测试、当前源码和历史 CPU 采样。入口、出口只读复核的运行二进制 SHA-256 均以 `6a6d2065` 开头，与最近一轮基准一致。本次工作为分析与报告，收益仍需候选版本的同条件实测确认。

## 优先级

| 优先级 | 优化项 | 为什么可行 | 预期验证项 |
| --- | --- | --- | --- |
| 1 | TLS 单流合并两次载荷复制 | 可取消的 smux 写先复制载荷，发送端又将载荷拼进连续帧缓冲。可在建立请求所有权时直接编码成最终帧。 | TCP 单流接收吞吐、两端核秒/GiB、复制占比、半关闭和计费。 |
| 1 | QUIC UDP Datagram 合并拼包和入队复制 | 项目先把通道号和载荷拼进临时缓冲，本地 quic-go 随后为发送队列复制整包。两次复制可以合成一次所有权复制。 | 同一实际发包速率下的接收量、丢包、队列等待、核秒/GiB。 |
| 2 | QUIC TCP 按现版热点处理网络 I/O 和取时 | 历史采样已找到这两类热点，批量收包内共用一次时间也已实现。下一步应量到实际批大小、GSO 回退和剩余重复取时，再改一个具体点。 | TCP 单流和四流的吞吐、两端核秒/GiB、每 MiB 系统调用数与批大小。 |

## 当前基准

| 承载 | TCP 单流 / 四流 Gbps | TCP 单流两端合计 CPU 核/Gbps | TCP 四流两端合计 CPU 核/Gbps |
| --- | ---: | ---: | ---: |
| TLS | 1.759 / 2.531 | 1.95 | 1.86 |
| QUIC | 0.964 / 1.381 | 5.13 | 4.43 |
| HTTP 明文 smux | 2.251 / 2.584 | 1.54 | 1.77 |

TLS 相比同场明文 smux，单流吞吐低约 22%，四流低约 2%，因此首个改动以单流为主。QUIC 的 TCP 单流和四流均有明显的每字节 CPU 成本。固定 200 Mbps 的 UDP 单流中，QUIC 和 TLS 都收到约 200 Mbps。QUIC 不限速单流发送约 498 Mbps、接收约 238 Mbps，丢包 52.20%，入口诊断同时看到大量队列满丢弃。发压端实际发送量随路径变化，容量验证要使用共同发包速率。 [本轮全链路基准及原始数据](<D:/nyanpass/docs/LINUX_TRANSPORT_PERFORMANCE_2026-11-12.md>)

## TLS TCP 单流

**建议先做一版保留所有权复制的帧预编码。** 当前 smux v1 已能把同一业务写入中的两帧、最多 64 KiB 载荷放进一次提交。可取消写在入队前复制业务数据，保证调用方在取消返回后能复用原缓冲。TLS 底层没有明文 TCP 的向量写能力，发送线程再把两帧头部和载荷复制进连续缓冲后调用 `tls.Conn.Write`。两次复制发生在明确的两个位置。 [smux 写入所有权](<D:/nyanpass/third_party/smux/session.go:771>) · [smux 连续帧写入](<D:/nyanpass/third_party/smux/batch_write.go:35>) · [TLS 连接初始化](<D:/nyanpass/pkg/tunnel/pool.go:659>)

候选实现仅在 TLS 启用，让入队请求持有已经编码的帧，发送线程直接把它交给 `tls.Conn.Write`。仍按现有帧长和顺序发送，业务字节数按实际写入前缀计算，两个 smux 帧头都从计费字节里扣除。缓冲计入既有资源预算，发送完成或回收后释放。现有分配器最大为 65,536 B，双帧编码最大为 65,552 B，候选需要单独的有界缓冲规格，并核算每条连接的常驻内存。取消后仍可能有在途请求，候选缓冲的寿命必须覆盖实际物理写入。 [分配器上限](<D:/nyanpass/third_party/smux/alloc.go:67>) · [短写用例](<D:/nyanpass/third_party/smux/tc03_batch_test.go:27>)

该改动能从这条代码路径去掉一次整段载荷复制。吞吐收益取决于当前 TLS 单流采样中复制与排队占比。握手恢复主要影响冷启动。Go TLS 的动态记录尺寸在长流达到阈值后会使用最大应用数据记录，所以切换该选项不是当前 20 秒稳态的优先项。两台 VM 已暴露 AES、PCLMUL 和 VAES 特性，先记录实际协商套件与加解密采样占比，再判断密码算法是否值得单独做对照。 [Go TLS 配置说明](https://pkg.go.dev/crypto/tls#Config) · [TLS 记录保护](https://www.rfc-editor.org/rfc/rfc8446.html#section-5.2)

## QUIC TCP 与 UDP

**TCP 优先补齐当前版本的 I/O 证据。** 11 月 5 日 QUIC TCP 单流短采样的主要热点是网络系统调用和单调时钟，批量收包已改为同一批共用一次时间。历史采样的规则实例前后不一致，其热点可用于定位，本轮吞吐以正式样本为准。当前入口、出口时钟源均为 `tsc`。VMXNET3 上的 `tx-udp-segmentation` 显示 `off [fixed]`，这个字段反映网卡特性，QUIC 是否实际使用内核软件 GSO 还要从发送端运行计数判断。历史样本曾命中 GSO，本地 quic-go 在 GSO 写入报错时会改为逐包发送。 [历史热点和批次取时](<D:/nyanpass/docs/refactor/HP06/TCP_OPTIMIZATION_RESULTS.md:22>) · [当前 ReadBatch 实现](<D:/nyanpass/third_party/quic-go/sys_conn_oob.go:146>) · [GSO 错误回退](<D:/nyanpass/third_party/quic-go/send_conn.go:72>) · [Linux 分段卸载说明](https://docs.kernel.org/networking/segmentation-offloads.html)

采样时同时看两端的实际每批包数、GSO 成功和回退次数、socket 错误、收发系统调用及单调时钟的调用路径。若发现真实流量频繁退回逐包发送，按错误来源修复或验证该路径。若批量读写正常而取时仍占主要成本，先复测裸时钟调用，再检查当前热点是否在一次处理迭代内反复读取同一时点。只在相同处理边界内合并取时，保留 ACK、pacing、丢包计时、流控和 MTU 更新语义。现有流接收窗口上限 64 MiB，连接上限 128 MiB，窗口调整应由实际流控阻塞和 RTT 支持。 [连接参数](<D:/nyanpass/pkg/tunnel/pool.go:640>) · [QUIC 丢包检测和发送节奏](https://www.rfc-editor.org/rfc/rfc9002.html)

**UDP 优先合并发送路径的两次复制。** `QuicDatagramConn.Write` 当前用一个临时缓冲拼接 4 B 通道号和 UDP 载荷，`AddContext` 拿到发送队列位置后再为队列分配并复制。可以在本地 quic-go 增加一个接收固定前缀与载荷的内部入口，在实际取得队列位置后，直接把两段复制到队列持有的缓冲。PMTU 校验按前缀加业务载荷的长度计算，排队取消、已接收帧的所有权、成功字节数和回退顺序沿用现有语义。TCP 可靠流和现有 UDP 发送队列大小保持原有配置。 [项目 Datagram 拼包](<D:/nyanpass/pkg/tunnel/quic_datagram.go:257>) · [quic-go Datagram 准入](<D:/nyanpass/third_party/quic-go/connection.go:3151>) · [队列所有权复制](<D:/nyanpass/third_party/quic-go/datagram_queue.go:62>)

这个改动可以减少每包复制和临时缓冲租借。若重测仍出现入口队列满，应结合 `AddContext` 等待时长、QUIC 发送节奏和实际发包速率定位。放大队列主要能吸收短时突发，对长时间发送速率超过处理能力的情况，只会推迟队列填满。 [发包队列与过期处理](<D:/nyanpass/pkg/forwarder/packet_sender.go:14>) · [本次不限速观测](<D:/nyanpass/docs/LINUX_TRANSPORT_PERFORMANCE_2026-11-12.md:51>)

## 实施与验收顺序

1. **冻结基线并做短采样。** 保留原 VM、MTU、四槽、业务流数和发压 CPU。用现版同步采 TLS TCP 单流、QUIC TCP 单流与四流、QUIC UDP 单流。短采样只用于定位，独立窗口采吞吐与丢包。
2. **分别交付两个复制候选。** TLS 与 QUIC UDP 各自独立开关、各自交错测现版与候选，至少三轮成对。TCP 复测上行单流与四流并抽测反向，UDP 复用已验证的 200 Mbps、1400 B、单流和四流。向上加压前先验证直连能持续发到设定值，再用相同工作点对照。
3. **按实际收益决定合入。** 建议以成对中位数的接收吞吐或核秒/GiB 改善至少 5% 作为工程门槛，且收益需高于基线波动。固定 UDP 速率还要看端到端丢包、入口队列丢弃、抖动和峰值 RSS。TLS 验证跨帧短写、取消后缓冲复用、半关闭、限速及计费。QUIC UDP 验证内容顺序、取消与队列满、MTU 回退、资源回收、成功提交前缀计费。
4. **根据采样处理 QUIC TCP。** 只选已证实的一个 I/O、取时或流控问题做独立改动，再跑同一套 TCP 回归。涉及 GSO 或收包方式的改动还要复测 IPv4/IPv6、MTU 回退和 UDP Datagram，分开记录吞吐和质量。

优先项都是局部实现，可在当前 Go 架构、部署拓扑和协议格式内验证。当前证据支持投入小范围候选，具体提升以 A/B 结果为准。
