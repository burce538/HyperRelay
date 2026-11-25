# Rust 入口和出口迁移计划

目标是在现有 Go Master 下，将转发规则的入口和出口逐步切到 Rust。Rust 已支持 TCP 与 UDP 业务经 QUIC 隧道转发。先保留 Go 和 Rust 的互通能力，分别测量换入口、换出口和两端都换的效果，再决定扩大到哪些承载。

## 已实现的第一条路径

```text
客户端 TCP → ingress 的 TCP 监听 → QUIC 双向流 → egress 按授权拨号 → TCP 目标
```

两个角色共用一个可执行文件，可以分别启动在两台机器上。入口预热四条独立的物理 QUIC 连接，再报告就绪。每条 TCP 连接或 UDP 关联占一条双向 QUIC 流。每个槽位最多同时处理 100 条流，入口和出口各自的活动转发任务上限为 400。入口轮询健康槽位，断线槽位由后台任务退避重连，发起鉴权后的业务按原流结束，新流继续走其他健康槽位或在建立超时内等待恢复。独立运行的两个角色各接受一条静态 IP 目标规则，使用独立实验密钥和固定 scope。

| 文件 | 职责 |
| --- | --- |
| [src/main.rs](src/main.rs) | 实验密钥、静态入出口与受管 QUIC 子进程的命令和启动参数 |
| [src/endpoint.rs](src/endpoint.rs) | Quinn 端点、TLS 1.3、ALPN、出口证书的 Ed25519 公钥固定、自签名及有效期校验 |
| [src/session_pool.rs](src/session_pool.rs) | 四槽预热、健康槽轮询、每代连接的流额度和后台重连 |
| [src/auth.rs](src/auth.rs) | 两端实现 Go v2 挑战签名，逐流验证入口身份、scope、目标和请求模式 |
| [src/forwarding.rs](src/forwarding.rs) | 入口接入、出口拨号、建立超时、成功或失败 ACK、双向复制和 TCP 半关闭 |
| [src/udp.rs](src/udp.rs) | UDP 入口关联、DATAGRAM、流式回退、队列额度与会话回收 |
| [src/identity.rs](src/identity.rs) | 创建实验密钥、读取 PKCS#8、使用 Go 格式的无填充 Base64 公钥 |
| [Go/Rust 互通测试](../pkg/tunnel/rust_interop_test.go) | 启动真实 Rust 进程，与现有 Go QUIC 隧道库或另一 Rust 进程交换数据 |

应用层字节顺序和签名域取自 [Go 建流协议](../pkg/tunnel/security_exchange.go)。出口只在签名和授权目标匹配后拨号，拨通才向入口发送成功 ACK。两端都要处理 TCP 写半关闭，以便目标在读到 EOF 后仍能返回完整响应。传输库使用 [Quinn](https://docs.rs/quinn/) 和 [Tokio 双向复制](https://docs.rs/tokio/latest/tokio/io/fn.copy_bidirectional.html)。

## 构建和复现

在 Linux 上从仓库根目录执行。Rust 依赖版本由 Cargo.lock 固定，互通测试使用 go.mod 指定的 Go 工具链。

```sh
cargo test --locked --manifest-path node-rs/Cargo.toml
cargo build --release --locked --manifest-path node-rs/Cargo.toml
export NYANPASS_RUST_NODE="$PWD/node-rs/target/release/nyanpass-node-rs"
go test -tags rustinterop ./pkg/tunnel -run '^TestRustQUIC(UDP)?Interop$' -count=3 -v
```

使用自定义 Cargo 构建目录时，把环境变量指向该目录下的 Linux release 可执行文件。测试会生成临时身份、选择空闲端口和启动 TCP 目标。四种组合各在四槽池上连续跑八条业务流，目标收到完整请求和 EOF 后才回送大于 256 KiB 的响应。Go 入口用例还会检查错误 scope 和目标收到授权拒绝。Rust 单元测试将四槽流额度用满，确认拒绝和额度释放，再主动关闭四条物理连接，验证槽位按新一代连接恢复。Master 下发规则和计费回执属于后续整机验收。

手动试跑示例。先在本机启动已有 TCP 服务，例如用 `iperf3 -s -B 127.0.0.1 -p 5201`。在 Linux shell 执行以下命令，最后一行在入口运行期间从另一终端执行：

```sh
bin="$PWD/node-rs/target/release/nyanpass-node-rs"
keys=$(mktemp -d)
in_pub=$("$bin" keygen "$keys/in.pk8")
out_pub=$("$bin" keygen "$keys/out.pk8")
"$bin" egress 127.0.0.1:4443 127.0.0.1:5201 7 "$keys/out.pk8" "$in_pub" &
exit_pid=$!
"$bin" ingress 127.0.0.1:5202 127.0.0.1:4443 127.0.0.1:5201 7 "$keys/in.pk8" "$out_pub"
# 另一终端
iperf3 -c 127.0.0.1 -p 5202 -P 4 -t 20 -O 3
```

等出口打印 `ready` 后启动入口。结束后在第一终端用 Ctrl+C 停止入口，再执行 `kill "$exit_pid"` 停止本轮出口。跨机器测试时，入口配置出口可达的 UDP 地址，两端的目标参数都填出口机器可达的同一个业务目标。私钥分别保存在各自节点，只交换公钥。以上本地命令用于检查连通性。

UDP 试跑时将目标换为 UDP 服务，出口命令改为 `egress-udp`，入口命令改为 `ingress-udp` 并在公钥后加 `auto` 或 `stream`。使用 `NYANPASS_BENCH_UDP_MODE=auto` 启用 Linux UDP 回显压测，用 `stream` 校验强制分帧模式。

### 性能对照开关

| 环境变量 | 可选值 | 作用 |
| --- | --- | --- |
| `NYANPASS_QUIC_SEND_WINDOW_MIB` | `8`、`16`、`32`，默认 `32` | 每条物理 QUIC 连接发送窗口 |
| `NYANPASS_TCP_COPY` | `buffered`（默认）、`buffered-32k`、`chunks`、`send-chunks` | `buffered-32k` 把 TCP 到 QUIC 的读块上限从 8 KiB 提到 32 KiB。`chunks` 在 QUIC 到 TCP 方向用有序块和向量写。`send-chunks` 把 TCP 的 32 KiB 以内读入块直接交给 Quinn |
| `NYANPASS_UDP_RX_BATCH` | `1`（默认）、`8`、`16` | Linux 入口业务 UDP socket 接收批上限。每个槽位保留完整 UDP 容量 |
| `NYANPASS_QUIC_STATS` | `1` | 按物理连接输出 RTT、拥塞窗口、丢包、收发与流控计数 |

可用 `NYANPASS_BENCH_VARIANTS=w32,w16,w8,chunks` 交错运行 TCP 候选，或将候选设为 `batch1,batch8,batch16` 并启用 UDP 模式。高 RTT 测试用 [隔离网络命名空间脚本](bench/rtt-window.sh)，形变只施加在临时 veth 上。测试结论和原始数据见 [三项 A/B 报告](bench/TUNING_2026-11-19.md)。

发送侧可用 `NYANPASS_BENCH_VARIANTS=w32,buffer32k,sendchunks` 对照，`NYANPASS_BENCH_QUIC_TRACE=1` 需要 Linux 的 perf tracepoints。对照结果见 [TCP 单流发送侧分析](bench/SENDER_AB_2026-11-19.md)。

## 接入 Go Master

在 Linux 的 Go Node 上设置参数 **-rust-quic-binary /absolute/path/to/nyanpass-node-rs**，或设置 **NYANPASS_RUST_QUIC_BINARY** 为同一路径。入口和出口可分别选择 QUIC 后端。启动时 Go Node 创建私有 Unix socket 并启动 Rust 子进程。Rust 负责 Quinn 端点、物理连接、双向 QUIC 流和 DATAGRAM。Go Agent 继续负责 Master 注册与规则应用、出口授权和目标拨号、用户与规则限速、流量 journal 与回执、诊断。子进程退出时 Agent 按正常停机流程落盘。默认使用 Go QUIC。

受管路径见 [Go 传输适配器](../pkg/tunnel/rust_quic.go)、[Rust 传输子进程](src/agent_bridge.rs) 和 [Linux 互通测试](../pkg/tunnel/rust_agent_bridge_test.go)。任一端启用 Rust 后，其他承载仍由该端的 Go Agent 提供。

从仓库根目录构建 Linux 二进制并启动现有 Linux 实验室的 Master 验收和短测。脚本在现有 HTTPS Master 上创建临时用户、节点组和规则，结束时回收。参数是每种后端的重复次数，传 **0** 可只验收功能。产物位于 **release/bin/rust-node-poc/quic-stage3-*/**。

~~~sh
mkdir -p release/bin/rust-node-poc
CGO_ENABLED=0 go build -trimpath -o release/bin/rust-node-poc/node-master-stage3-linux ./cmd/node
cargo build --release --locked --manifest-path node-rs/Cargo.toml
cp node-rs/target/release/nyanpass-node-rs release/bin/rust-node-poc/nyanpass-node-rs-master-stage3-linux-amd64
node node-rs/bench/master-quic.cjs 3
~~~

真实规则的验收和性能对照见 [Go Master 接入与 QUIC 短测](bench/MASTER_QUIC_2026-11-19.md)。

## 交付顺序

| 阶段 | 双端实现及交付物 | 进入下一阶段的条件 |
| --- | --- | --- |
| 0 · 固定 Go 基线 | 在现有 Linux 拓扑保存 Go 二进制、提交与工作区差异摘要、机器配置、QUIC 参数和同窗采样脚本。历史结果用来选工况，当天重跑 Go/Go。 | 连续三轮能复现主工况，接收端字节和双端 CPU、RSS 都能对齐同一窗口。 |
| 1 · 四槽 QUIC/TCP | 本目录的入口监听、出口拨号、开流鉴权、半关闭、四槽预热、代际重连、流额度和建流超时。Rust 的 16/32 MiB 接收窗口与 Go 的初始值一致，Go 可动态扩大至 64/128 MiB，Quinn 使用固定窗口。 | 四格互通、断线和满槽回归通过后，执行静态配置的首轮 TCP 性能和资源对照。运行中的身份换代随动态规则阶段交付。 |
| 2 · QUIC/UDP | 两端实现模式 1 的长度分帧和模式 2 的控制流、会话内 channel ID、原生 DATAGRAM、MTU 超限流回退、有界排队和超时。 | Linux 互通覆盖自动与强制分帧模式。短测观察 PPS、RTT、CPU、RSS 和承载计数。[阶段二与 Realm 源码分析](bench/UDP_STAGE2_2026-11-19.md) |
| 3 · 接 Go Master | 入口和出口可为 Master 下发的 QUIC 规则启用 Rust 后端。复用 Go Agent 的规则、授权撤销、限速、账本、可靠回执和诊断。 | 用真实 Master 下发同一规则，验收暂停和出口撤销、限速、正常重启后账本恢复，再对照 QUIC 性能。 |
| 4 · 生产验收 | 按实际负载验证资源预算、混合规则、连接密度、重启恢复及异常场景。 | 通过长稳、限速公平性、故障恢复和回切测试。 |
| 5 · 分批替换 | 先挑可单独回切的一条测试规则，再按承载和流量占比逐组扩大。每批保留 Go 路径，记录代码版本、规则代次与流量回执。 | 在目标负载通过下面的收益门槛及长稳测试。切回演练验证新流交给 Go、旧流排空、待确认账本归原实例结算。 |

受管版本的数据流经过 Go Agent 和 Rust 子进程，性能测试计入两者的 CPU 和 RSS。实现细节可对照 [连接池](../pkg/tunnel/pool.go)、[出口授权](../pkg/tunnel/security_policy.go)、[规则运行态](../internal/node/agent/rule_runtime.go) 和 [流量账本](../internal/node/agent/traffic_journal.go)。

## 如何判定是否值得继续

使用同一套 VM4 发压 → VM1 入口 → VM2 出口 → VM3 目标。固定 CPU 配额、MTU、密码套件、物理池槽数、流控窗口和业务语义，交错运行 Go/Go、Rust/Go、Go/Rust、Rust/Rust。记录两种实现的拥塞控制、批处理、网卡卸载及实际协商值。无法配平的差异写进结果。静态实验规则用两端都启用同等功能的 Go 夹具做初筛；生产迁移的判断使用已接入真实计费和限速的构建。

| 工况 | 建议输入 | 记录指标 |
| --- | --- | --- |
| TCP 吞吐 | 正向、反向各 1/4 流。预热后测 30 秒，每格至少 5 轮，与 Go/Go 交错。另做固定有效吞吐的对照。 | 接收端 Gbps；分别取入口、出口 CPU 核秒，再除以接收端有效 GiB；并发小请求的 p99 RTT。 |
| UDP 转发 | 64 B 与 1400 B，固定实际 PPS，从低到高阶梯加压。双向回显与单向接收分开记录。 | 有效 PPS、丢包、p99 RTT、CPU 核秒/百万个有效包，标记发送端未打足及原生/回退比例。 |
| 内存与连接密度 | 取空载、100、400 连接，再在流数上限和资源预算统一的独立配置下测试 1,000、4,096 连接。每连接每秒回显 64 B，保持 60 秒，断开后再观测 240 秒。 | 两端独立记录空载/稳态/峰值/回落 RSS，稳态 RSS 增量除以新增连接数；同步记录 FD、内核 socket 内存和丢弃。 |
| 故障与长稳 | 在目标负载下反复断开物理会话、重启一端、撤销规则，再执行持续混合负载。 | 恢复时间、活跃流/FD 是否回落、资源是否持续增长、重复或遗漏的计量字节。 |

建议的继续投入条件：**相同有效吞吐下双端合计 CPU 核秒/GiB 下降至少 20%，或相同连接数下受内存限制节点的稳态 RSS 下降至少 25%**，并且实际业务要求的吞吐、p99 和丢包均达标。百分比是首轮项目决策建议，可用机型价格和容量目标调整。报告每轮原始值、中位数和范围，收益要大于同日 Go 基线波动。如果只有一端持续受益，可单独投放该角色，继续保留另一端的互通能力。

性能基线及历史条件见 [Linux 全链路复测](../docs/LINUX_TRANSPORT_PERFORMANCE_2026-11-12.md) 和 [长连接内存测试](../docs/M03_TCP_BUFFER_RESULTS.md)。

### 执行现有 Linux 测试环境的短测

首批四槽对照已完成，见 [Linux 短测结果](bench/RESULTS_2026-11-19.md)。

[测试脚本](bench/tcp-matrix.js)在 VM1 与 VM2 启动独立入口和出口，在 VM3 启动本轮目标进程，由 VM4 发压。按四种 Go/Rust 组合测正反向 1/4 流，默认每工况三轮、有效窗口 8 秒。内存模式使用固定 320 条连接和每秒 64 B 回显，默认两轮记录空载、满载和断连后的 RSS。可用 `NYANPASS_BENCH_ROUNDS` 指定重复次数。两种模式都输出逐样本 JSON 和 Linux socket 缓冲快照，并用带时限的临时 systemd 单元回收本轮进程。测试使用 [Go 隧道夹具](../pkg/tunnel/rust_bench_role_test.go) 和 Rust 静态入口、出口，生产规则的功能和性能另做验收。

从仓库根目录编译 Linux Rust release 与 Go 夹具，再通过仓库现有远程测试环境运行。以下命令适用于 Linux shell。

```sh
cargo build --release --locked --manifest-path node-rs/Cargo.toml
mkdir -p release/bin/rust-node-poc
CGO_ENABLED=0 go test -c -trimpath -tags rustinterop -o release/bin/rust-node-poc/go-quic-bench ./pkg/tunnel
node node-rs/bench/tcp-matrix.js node-rs/target/release/nyanpass-node-rs release/bin/rust-node-poc/go-quic-bench release/bin/rust-node-poc/tcp-matrix.json
NYANPASS_BENCH_MEMORY=1 node node-rs/bench/tcp-matrix.js node-rs/target/release/nyanpass-node-rs release/bin/rust-node-poc/go-quic-bench release/bin/rust-node-poc/memory-matrix.json
```
