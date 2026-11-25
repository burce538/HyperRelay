# Go Master 接入验收与 QUIC 性能

现有 Go Master 通过 HTTPS 下发临时规则与出口授权。入口和出口使用同一个 Go Node 构建，测试 Rust 时两端的 QUIC 端点与连接均由 Quinn 子进程承担。Go Agent 在两组都执行规则、授权撤销、业务限速和流量账本。Rust 的本地 Unix socket 交接计入资源开销。

## 验收

| 验收项 | Go QUIC | 双端 Rust QUIC |
| --- | ---: | ---: |
| 单条规则限制 250,000 B/s，1 MiB 原样回显（双向共 2 MiB） | 8.13 s | 8.13 s |
| 冻结入口后从 Master 暂停，出口关闭已有目标连接 | 6.74 s | 1.93 s |
| 恢复后可建立新流，暂停后拒绝新入站连接 | 通过 | 通过 |
| 正常停机前尚未入账，重启后补记的原始字节 | 32,634 B | 32,634 B |
| 验收新增规则原始流量 | 2,195,330 B | 2,195,330 B |
| 验收新增用户计费流量，入口、出口倍率各为 1 | 4,390,660 B | 4,390,660 B |

暂停验证观察出口目标 socket 的关闭，入口在此期间被冻结。表内撤销时间包含 Master 派发耗时。第二轮功能回归中，Rust 和 Go 的撤销时间分别为 2.03 s 和 0.92 s。计量验收在同一持久目录正常停机、启动后检查 Master 原始字节、两个节点组和用户账单，Master 无待应用批次，节点已收到持久回执。重启验收使用 SIGTERM，意外掉电和 SIGKILL 的计量恢复仍需单独实测。见 [功能回归原始结果](../../release/bin/rust-node-poc/quic-stage3-fb126b12/acceptance.json)。

另在 Linux 完成 Go/Rust QUIC 双向互通、错误 scope 拒绝、TCP 半关闭、UDP DATAGRAM 和 45 KB / 65 KB 大包回退测试，并执行 Go 隧道、Agent、Master 流量回归及 Rust 单元测试。

## 压测口径

- VM4 客户端 → VM1 入口 → VM2 出口 → VM3 目标。四台为 x86_64 Linux 6.1 虚拟机，各 4 vCPU，使用 iperf3 3.12。
- 同一条 Master 转发规则，入口四个物理池槽位均已连接，启用签名授权、双向计量和诊断。吞吐规则限速为 0，限速通过单独的回显规则验收。
- 每种后端和工况三轮，交错顺序。每个样本预热 2 秒、测量 6 秒。接收端统计有效吞吐，UDP 并发 4 流、每流标称 40 Mbps，应用载荷 1,400 B。
- CPU 为入口和出口的 systemd cgroup 合计使用核数，RSS 为各端采样峰值之和。在 Rust 模式计入两个 Go Agent 和两个 Rust 进程。CPU 核秒/GiB 按接收端有效吞吐计算。
- 现有 Master 的诊断保留规则、物理槽位、DATAGRAM 和账本字段。新加的 quic_backend 字段由当前 Go Node 生成，本轮用 systemd 日志和进程数量确认后端。

## 三轮中位数

| 工况 | 接收 Mbps Go / Rust | CPU 核 Go / Rust | CPU 核秒/GiB Go / Rust | RSS MiB Go / Rust |
| --- | ---: | ---: | ---: | ---: |
| TCP 1 流 | 1,056 / 799 | 3.67 / 2.82 | 29.81 / 30.12 | 55.2 / 62.5 |
| TCP 4 流 | 1,887 / 1,751 | 5.59 / 4.84 | 25.25 / 23.51 | 70.4 / 124.7 |
| UDP 4 流，160 Mbps 负载 | 159.99 / 160.00 | 1.71 / 2.71 | 91.96 / 145.44 | 65.6 / 89.4 |

| TCP 接收范围 | Go Mbps | Rust Mbps |
| --- | ---: | ---: |
| 1 流 | 1,039–1,062 | 783–939 |
| 4 流 | 1,884–1,900 | 1,647–1,896 |

TCP 单流的 Rust 模式吞吐低 24.4%，每 GiB 的 CPU 成本基本持平。4 流中位吞吐低 7.2%，每 GiB 的 CPU 成本低 6.9%，RSS 高 77.2%。UDP 六轮均跑满约 160 Mbps、零丢包，入口诊断在各轮观察到原生 DATAGRAM，期间流回退计数未增加。相同 UDP 负载下 Rust 模式的 CPU 高 58.2%、RSS 高 36.4%。

这些数据支持保留 Go QUIC 作为默认。TCP 四流的 CPU 效率收益小于同项目预设的 20% 投入门槛。当前 Rust 模式经过 Unix socket 搬运数据，UDP 发送还要逐包等待本地入队确认。测试覆盖这套受管架构的完整成本，单独测量 Quinn、Unix socket 和进程调度的成本需要分项采样。此次覆盖正向短测，UDP 饱和上限、反向和长稳仍待实测。

构建 SHA-256

- Go a58623d512925fadc662871ae4fe2fcc8dc2d2c7472ff578a065909caf2c29f8
- Rust bd17adafda39f7e195a2d93c0a68351547425fb9edfb64f6e5139b9db234cc8e

脚本和证据见 [master-quic.cjs](master-quic.cjs)、[全部样本](../../release/bin/rust-node-poc/quic-stage3-cccf8373/results.json)、[功能验收](../../release/bin/rust-node-poc/quic-stage3-cccf8373/acceptance.json)和[临时环境回收验证](../../release/bin/rust-node-poc/quic-stage3-cccf8373/cleanup-verified.json)。
