# Go Node UDP 入队缓冲分档

入口 UDP 队列按业务载荷加附加头的长度选 2 KiB 或 66 KiB 缓冲。Linux x86-64 的活动预算对两种包分别记 2,168 B 和 67,704 B，包含缓冲容量及所有权元数据。队列先取得包数额度再借缓冲，规则、用户和进程按实际容量扣减额度并在最后持有者释放缓冲时归还。监听收包、发送批处理的 66 KiB 暂存、QUIC DATAGRAM 及大包回退使用现有实现。

## 功能验收

在现有 HTTPS Go Master 下创建临时用户、设备组和规则。基线与候选分别在直连、QUIC、TLS/SMUX、WS/SMUX、HTTP/SMUX 五条路径做逐字节回显。每条规则核对含空包、2 KiB 附近及 45,000 B 和 65,507 B 在内的 11 个报文。Master 每条规则累计增加恰好 239,160 B 原始流量。

Linux VM3 上的 pool、forwarder、tunnel、agent 四个测试包通过。分档专项覆盖混合大小、边界、跨档回收、预算压力、关闭后的退款和陈旧所有权凭据。 [功能原始结果](../release/bin/go-udp-buckets/udp-buckets-72bcc767/acceptance.json)

## 限速突发的内存

在单独的直连 UDP 测试规则上配置 25,000 B/s，预建 32 个 UDP 会话后发送 3,072 个 1,400 B 报文。两版各一次。

| 入口指标 | 基线 | 2 KiB 候选 |
| --- | ---: | ---: |
| 入队缓冲预算峰值 | 31.96 MiB | 6.29 MiB |
| 峰值 RSS | 59.80 MiB | 36.23 MiB |
| 资源额度丢弃计数 | 2,545 | 0 |

这组测试观察限速队列的内存峰值和准入计数。处于队列中的包仍受发送资格时限限制。

## 固定 PPS 短测

VM4 客户端 → VM1 入口，直连到 VM3 目标。QUIC 路径经 VM2 出口，四个物理槽均已连接。四个源会话合计提供约 15,000 包/秒，分别使用 64 B、1,400 B 两档载荷。每次发压 5 秒，先逐个预热源会话，收取回显尾包的窗口再延长 350 ms。基线与候选交错，各工况各三轮。P99 为成功回显的往返时间，RSS 为每端样本内峰值求和。直连只计入口，QUIC 计入口和出口。

| 工况 | P99 毫秒（基线 → 候选） | CPU 核（基线 → 候选） | RSS MiB（基线 → 候选） |
| --- | ---: | ---: | ---: |
| 直连 64 B | 0.885 → 0.946 | 1.549 → 1.570 | 28.90 → 28.17 |
| 直连 1,400 B | 1.059 → 0.756 | 1.589 → 1.544 | 32.60 → 28.17 |
| QUIC 64 B | 2.156 → 1.583 | 4.172 → 4.090 | 77.26 → 69.27 |
| QUIC 1,400 B | 1.837 → 3.407 | 4.242 → 4.268 | 81.37 → 71.53 |

24 个样本实际输入都在 14,999.8 至 15,000 包/秒，全部发送报文按预期回显。QUIC 样本均观测到原生 DATAGRAM，回退发送计数未增加。 [汇总 JSON](../release/bin/go-udp-buckets/udp-buckets-72bcc767/summary.json) · [逐轮数据](../release/bin/go-udp-buckets/udp-buckets-72bcc767/results.json)

基线 SHA-256 为 a58623d512925fadc662871ae4fe2fcc8dc2d2c7472ff578a065909caf2c29f8。候选 SHA-256 为 707906c0ef8228a7897e83e1987f15436727b7e1f55d38bf89646f09c1beebf6。 [压测运行脚本](../release/bin/go-udp-buckets/run.cjs)

## QUIC 1,400 B 延迟复测

固定 15,000 包/秒，四对交错窗口，每窗 8 秒。所有已发送报文均正确回显。入口观测到 5 次和 3 次流回退发送，按基线和候选顺序，主要承载仍为原生 DATAGRAM。

| 指标 | 基线 | 2 KiB 候选 |
| --- | ---: | ---: |
| P99 中位数 | 1.863 ms | 1.741 ms |
| 各轮 P99 范围 | 1.699–2.365 ms | 1.649–1.977 ms |
| CPU 中位数 | 4.184 核 | 4.151 核 |
| RSS 中位数 | 75.18 MiB | 65.66 MiB |

复测未复现首批的 P99 上升。两批的 RSS 均下降，CPU 中位数接近。候选保留在 Go 源码中，验证使用临时 Linux 节点。 [复测汇总](../release/bin/go-udp-buckets/udp-buckets-96adf362/summary.json) · [逐轮数据](../release/bin/go-udp-buckets/udp-buckets-96adf362/results.json) · [首批回收验证](../release/bin/go-udp-buckets/udp-buckets-72bcc767/cleanup-verified.json)
