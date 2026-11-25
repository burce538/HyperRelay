# TLS 单流写入优化与 Linux A/B 复测

基线先提交为 `094a693`。基线和候选均使用同一 Go 工具链、`linux/amd64`、`CGO_ENABLED=0`、`-trimpath` 构建。候选只对 TLS 的可取消 smux v1 双帧大块写入做预编码。在入队前生成连续帧，发送线程直接调用 TLS 写入，减少一次载荷复制。帧格式、实际完成字节映射、取消和缓冲归还继续沿用原契约。

## 测试方式

- 在原 Linux Master 下发真实测试规则，使用 VM4 → VM1 → TLS → VM2 → VM3 路径。两个版本各用临时节点，使用相同 VM、四槽连接池、iperf3 3.12、VM4 CPU1，所有发压串行。测试前后核对实际 TLS 协议、已连接槽位、规则实例和节点进程。
- TCP 单流正向和反向各三对，顺序为 A/B、B/A、A/B。另对 TCP 四流和固定 200 Mbps 的 UDP 单流、四流各测一对。每个窗口先省略 3 秒，再测 20 秒。
- 吞吐以接收端有效字节为准。CPU 成本是入口和出口 Node 合计核秒/GiB。UDP 丢包取接收端最终包数。
- Linux 功能回归共 356 项通过。3 项跳过涉及流量账本迁移故障夹具、指定旧二进制或受控 ENOSPC 环境。预编码的跨帧短写和取消后调用方缓冲覆盖用例已通过。

## Linux 实测结果

TCP 单流为三次中位值，TCP 四流和 UDP 为一对短测。

| 工况 | 基线接收 | 候选接收 | 吞吐变化 | 两端核秒/GiB 基线 → 候选 |
| --- | ---: | ---: | ---: | ---: |
| TCP 正向单流 | 1.667 Gbps | 1.618 Gbps | -2.95% | 17.85 → 17.99 |
| TCP 反向单流 | 1.683 Gbps | 1.647 Gbps | -2.13% | 17.79 → 17.85 |
| TCP 正向四流 | 2.244 Gbps | 2.247 Gbps | +0.12% | 17.68 → 18.30 |
| UDP 单流 200 Mbps | 199.58 Mbps | 199.80 Mbps | +0.11% | 145.39 → 146.37 |
| UDP 四流总 200 Mbps | 199.99 Mbps | 200.00 Mbps | +0.003% | 165.44 → 158.69 |

正向单流三对吞吐变化为 -2.79%、-3.49%、-13.15%。反向三对为 -17.12%、-2.13%、+1.46%，基线的反向单次值介于 1.655–1.948 Gbps，存在明显批内波动。两方向的单位流量 CPU 成本均接近基线。UDP 两个版本均满足总量和逐流发压门槛，单流丢包由 0.212% 到 0.101%，四流均为零。这是单对 UDP 回归记录。

两套临时规则使用同一组 VM 上的不同监听端口和节点进程。校验每窗的二进制身份、四槽状态和原始采样 SHA。两套规则累计原始流量分别为 40,035,716,170 B 和 38,328,942,024 B，各自与入口及出口组一致。两段各 1 倍计费后，账户累计 156,729,316,388 B，待处理批次为 0。临时规则、账号、设备组和计费记录已清理，测试前后的原节点进程、网卡和规则定义通过核对。

## 处置

此轮大块预编码省掉了一个载荷复制步骤，Linux A/B 未测出单流吞吐或 CPU 效率收益。已撤回工作区的候选启用代码，保留测试过的完整补丁和二进制记录。原 Linux 节点在两套临时实例发压期间保持原部署。

基线二进制 SHA-256 为 `de3b7c23929497e72e4fa71cb3811ed3194661ecdbde0763cb924160678d8304`。候选二进制 SHA-256 为 `03b27ad2eeb500106076c81e7b2e2ef2ec2766a12d61c6a339b39559de0cf887`。

[逐次吞吐、CPU、RSS 和丢包](<D:/nyanpass/release/bin/tls-ab-20261112/tlsab261112-958e6f/comparison.json>) · [已测试候选补丁](<D:/nyanpass/release/bin/tls-ab-20261112/tls-preencode.patch>) · [Linux 功能回归记录](<D:/nyanpass/release/bin/tls-ab-20261112/regression.json>)

## 2026-11-20 当前 Go Node 的直连 TCP 与 TLS 热点

用现有 Go Master 的真实规则和独立 Linux Node 测量直连 TCP 及默认协商 SMUX v2 的 TLS。两种路径各做两轮，每轮正反向各一条流。每个有效流量窗口 14 秒，从窗口内取 11 秒 Go CPU profile。直连采样入口，TLS 分别采样入口、出口，合计保存 12 份。采样构建的 pprof 只通过临时 Unix socket 提供。 [逐轮及热点汇总](../release/bin/go-tcp-profile/tcp-prof-0d6ede02/summary.json)

直连入口的系统调用占 97.2%–98.1% 的 CPU 样本，socket 写路径累计占 63.5%–72.0%。TLS 节点的系统调用占 81.6%–87.3%，AES-GCM 占 3.2%–4.2%，`runtime.memmove` 占 0.5%–2.2%。本轮 TLS 保留已有实现。在内网只减少用户态整段复制的收益空间有限。 [CPU 样本及排行](../release/bin/go-tcp-profile/tcp-prof-0d6ede02/summary.json) · [环境清理](../release/bin/go-tcp-profile/tcp-prof-0d6ede02/cleanup-audit.json)

## 直连 TCP 复制缓冲对照

在真实不限速直连规则上比较 32 KiB 基线和按方向固定 64 KiB 的临时候选。两个方向各三对，每窗预热 2 秒后采样 8 秒，A/B 交错进行。固定 64 KiB 的吞吐中位数由正向 3.86 增至 4.50 Gbps，反向由 3.83 增至 4.18 Gbps。入口 CPU 核秒/GiB 由 2.599 降至 2.246，反向由 2.619 降至 2.435。 [固定缓冲 A/B](../release/bin/go-tcp-profile/tcp-prof-015ed203/summary.json)

保留的实现按方向先借 32 KiB 缓冲，成功写完首个 32 KiB 后归还该缓冲并借 64 KiB，直到该方向的复制退出。满足两端为原生 TCP、无速率限制且使用按实际写入计量包装时才使用这条路径。每个增长方向的缓冲容量增加 32 KiB。 [选路及计费](../pkg/forwarder/counter.go) · [缓冲切换](../pkg/relay/relay.go)

按相同口径再进行三个 A/B 配对，以下取每组中位数。

| 直连单流 | 32 KiB 吞吐 Gbps | 按流量放大 Gbps | 32 KiB CPU 核秒/GiB | 按流量放大 CPU 核秒/GiB | 入口峰值 RSS MiB |
| --- | ---: | ---: | ---: | ---: | ---: |
| 正向 | 3.79 | 4.08 | 2.676 | 2.548 | 23.89 → 24.38 |
| 反向 | 4.08 | 4.62 | 2.435 | 2.159 | 23.89 → 23.76 |

吞吐中位数正向提高 7.6%，反向提高 13.4%。正向有一对下降约 2.7%，反向三对吞吐均提高。峰值 RSS 来自短时单流采样，高并发的内存占用取决于累计有多少方向进入 64 KiB 阶段。改动在工作区直接启用，临时 Node、规则、账户和目录已清理，尚未发布。 [最终 A/B 汇总](../release/bin/go-tcp-profile/tcp-prof-323d1305/summary.json) · [逐轮数据](../release/bin/go-tcp-profile/tcp-prof-323d1305/results.json) · [环境清理](../release/bin/go-tcp-profile/tcp-prof-323d1305/cleanup-audit.json)

Linux 回归通过 relay 7 项、forwarder 96 项、tunnel 108 项、agent 69 项，另有 3 项专用夹具测试跳过。缓冲切换、跨切换的双向内容与半关闭、精确写入计费和父级限速各重复 20 轮通过。 [缓冲切换回归](../release/bin/go-tcp-profile/tcp-prof-323d1305/buffer-threshold-repeat.json) · [内容与计费回归](../release/bin/go-tcp-profile/tcp-prof-323d1305/direct-content-billing-repeat.json)
