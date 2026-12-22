# 第 3 章：节点部署、探针运维与远程终端升级

本章深入讲解节点二进制程序的部署方式、签名公钥安全模型、全量 CLI 参数、探针调度与权重、远程终端和在线升级。

---

## 1. 节点安装部署与签名公钥机制

### 1.1 签名公钥前置步骤（必看）

HyperRelay 节点安装脚本与在线升级强制校验 **RSA/ECDSA SHA-256 签名**，且安装脚本**故意不会自动从主控下载公钥**（防止中间人篡改二进制与签名）。

- 面板服务器上的公钥文件位于：`/etc/hyperrelay/release-signing.pub`（以及发布目录下 `/opt/hyperrelay/public/download/release-signing.pub`）。
- 在任何新 Linux 节点上部署前，请先将该公钥安装到目标节点的 `/etc/hyperrelay/release-signing.pub`（或通过环境变量 `HYPERRELAY_RELEASE_PUBLIC_KEY` 指定其他路径）：

```bash
mkdir -p /etc/hyperrelay
curl -fLSs 'https://你的面板域名:18888/download/release-signing.pub' -o /etc/hyperrelay/release-signing.pub
```

> 若面板仍使用未受信任的自签名证书，可给 `curl` 加 `-k`（或在节点系统导入面板证书）；推荐直接使用域名并签发 Let's Encrypt 证书。

### 1.2 在线安装、海外线路与离线安装

在面板 **设备组管理** 点目标设备行的 **部署（🚀）**，弹窗读取 `/download/hyperrelay_config.json` 后会生成对应命令：

- **在线安装**（支持 `Linux x86_64` 与 `Linux aarch64`）：
  ```bash
  bash <(curl -fLSs 'https://面板地址/download/hyperrelay-install.sh') rel_nodeclient [-o] -t '<Token>' -u 'https://面板地址' [--allow-targets '<目标白名单>']
  ```
  脚本会自动完成：架构识别 → 下载二进制与 `.sig` → `openssl` 验签 → 安装至 `/opt/hyperrelay/node` → 交互/参数调优内核 TCP 队列与拥塞控制（`-m 1` Cubic+fq_codel，`-m 2` BBR+fq）→ 注册并启动 `hyperrelay-node.service`。
- **离线安装**：先在部署弹窗下载对应架构的 `.tar.gz` 上传并重命名为 `offline.tar.gz`，再执行面板给出的 `tar -xzf ... && bash "$work_dir/offline.sh" ...` 命令（同样支持 `--allow-targets` 与公钥验签）。

### 1.3 自动 `--allow-targets` 与网络安全策略

节点代理内置三层防 SSRF 目标策略（见 `pkg/forwarder/destination.go#L67-L134`）：

1. **永远拒绝（不可覆盖）**：回环（`127.0.0.1/::1`）、链路本地（`169.254.x.x`）、`0.0.0.0/8`、`100.64.0.0/10` 等非公网保留段，以及**主控面板自身的解析 IP**。
2. **本机网卡 IP（`Local`）**：默认拒绝所有连向节点自身公网/内网网卡的流量（防自回环攻击）；**只有在启动参数 `--allow-targets` 中带有明确端口后缀（如 `198.51.100.20/32@1445`）时才放行该精确端口**。
3. **私有内网 IP（RFC 1918）**：默认拒绝；可通过 `--allow-targets '10.0.0.0/8'` 或 `'192.168.1.5/32@3306'` 放行。

**面板自动计算规则**（`internal/master/service/allow_targets.go`）：
- 面板在生成部署命令时，会自动扫描指向该设备组（含直出规则、作为备出口接管的规则、以及作为链式出口最后一跳的规则）的目标地址，生成去重排序的 `IP/32@port`（IPv6 为 `IP/128@port`）并附加 `--allow-targets '...'`。
- 私有 IP 目标仅在该规则由**管理员创建**或属于**单端隧道所有者本人**时才会写入，防止普通用户通过共享出口试探站长内网。
- 如果你**先装完节点、后新建同机目标规则**，回面板再点一次 **部署** 重跑安装命令即可刷新 `systemd` 服务参数。

---

## 2. 节点二进制全量 CLI 参数与环境变量

主程序版本 `nc20260412-open`（源码 `cmd/node/main.go`）：

| 参数 / 子命令 | 环境变量兜底 | 默认值 | 说明 |
|---|---|---|---|
| `-t <Token>` | — | 必填 | 设备组鉴权令牌 |
| `-u <MasterURL>` | — | 必填 | 主控地址（`https://`；`http://` 需同时开启 `--trust-private-network` 且仅限内网） |
| `-o` | — | `false` | 启用出口模式（启动本地 `QUIC/UDP` 与 `TLS/TCP` 隧道服务端） |
| `-ws-port <Port>` | — | `0` | 出口隧道本机监听端口。若 `<=0` 且设了 `--state-dir` 直接用 `28888`；未设 `--state-dir` 时先尝试从主控拉取 `connect_host` 中的端口，失败兜底 `28888` |
| `--public-addr <Addr>` | `HYPERRELAY_PUBLIC_ADDR` | `""` | 出口节点对外宣告的公网/NAT 隧道地址（格式 `host:port` 或 `:port`，如 `nat-out.example.com:45678` 或 `:45678`），支持单机及 1:N 多台 NAT 出口机共用同一设备组 |
| `-tunnel-type` | — | `"quic"` | 兼容启动标签（实际通道类型由主控规则下发控制） |
| `--allow-targets` | `HYPERRELAY_ALLOW_TARGETS` | `""` | 允许的私有或本机网卡目标例外，逗号分隔 `CIDR` 或 `CIDR@port` |
| `--block-targets` | `HYPERRELAY_BLOCK_TARGETS` | `""` | 额外强制拦截的目标网段（优先级高于 `--allow-targets`），逗号分隔 CIDR |
| `--trust-private-network` | `HYPERRELAY_TRUST_PRIVATE_NETWORK=1` | `false` | 允许纯内网测试环境使用 `http://` 控制端与 `http`/`ws` 明文隧道 |
| `--state-dir` | `HYPERRELAY_STATE_DIR` | OS 应用状态目录 | 持久化流量账本绝对路径；Linux root 默认自动分面板和设备组 ID 存于 `/var/lib/hyperrelay/state` |
| `--pool-size` | `HYPERRELAY_TUNNEL_POOL_SIZE` | `4` | 入口到同一出口的底层复用隧道连接池槽位数（`1..16`） |
| `--tls-smux-v2` | `HYPERRELAY_TLS_SMUX_V2` | `true` (`"1"`) | 启用 TLS SMUX v2 协议协商 |
| `--quic-udp-mode` | `HYPERRELAY_QUIC_UDP_MODE` | `"auto"` | QUIC UDP 承载模式：`auto` 或 `stream` |
| `--rust-quic-binary` | `NYANPASS_RUST_QUIC_BINARY` | `""` | Linux 下可选挂接的 Rust QUIC Worker 路径 |
| `--no-prewarm` | `HYPERRELAY_NO_PREWARM=1` | `false` | 关闭连接池预热 |
| 并发与缓存准入限制 | `HYPERRELAY_PROCESS_TCP_LIMIT` 等 | `16384` / `1024` / `128` / `64 MiB` 等 | 涵盖 `process-tcp-limit`、`process-pending-limit`、`peer-pending-limit`、`user-udp-buffer-bytes`、`inbound-transport-limit`、`inbound-auth-limit`、`authorized-udp-limit`、`outbound-slot-limit`、`peer-outbound-slot-limit`、`listener-limit` |
| `traffic-migrate` 子命令 | — | — | `node traffic-migrate -from <旧目录> -to <新目录>`：迁移停机节点本地流量账本 |

**仅通过环境变量开启的高级运维能力**（无 CLI 参数，见 `cmd/node/main.go#L159-L161`）：
- `HYPERRELAY_REMOTE_TERMINAL=1`：允许管理员从控制台打开该节点远程终端（要求 Linux + HTTPS 控制连接；反代模式下需在主控 `config.yml` 配置 `trusted-proxies`）。
- `HYPERRELAY_REMOTE_UPDATE=1`：允许管理员从控制台远程推送节点二进制热更新（一键在线/离线安装脚本默认已写入开启，仍强制 RSA-4096 验签；设为 `0` 可关闭）。
- `HYPERRELAY_RELEASE_PUBLIC_KEY`：自定义签名公钥路径（默认 `/etc/hyperrelay/release-signing.pub`）。

---

## 3. 节点探针、权重调度、远程终端与在线升级

![管理员节点探针页面](../assets/screenshots/admin-nodes-probe.png)

### 3.1 节点探针（`#/nodes`）全量指标与运维动作

- **管理员视角指标**：展示在线状态、地区/IP 作用域（`public`/`private`）、CPU %、内存占用、磁盘、实时入站/出站速度、TCP/UDP 连接数、最后心跳时间；同一设备组挂载多台物理机时，探针会自动将每台物理机展开为独立行/卡片（句柄为 `node-<gid>-<instanceID>`，保留设备组筛选与整组流量汇总）。点 **详情** 可看公网 IPv4/IPv6、主机名、**节点权重**、运行时长、启动时间、最近规则同步时间、系统/架构/版本、CPU 型号、Swap、1/5/15 分钟平均负载、进程数与累计吞吐。
- **管理员快捷操作**：
  - **权重（`0–10` 整数，`站点出口` 与 `单端隧道` 均可按单机独立调整）**：修改并保存后**立即触发全量路由重算下发**。权重 `1–10` 控制同组多台出口的平滑加权流量比例（TCP 流与 UDP 包通道各自独立按比例分流）；**将某台出口权重设为 `0` 仅人工摘除/排空这一台物理机**，只有同组**全部**出口离线或权重为 `0` 时才会切入 `fallback_group`（无备用组则相关规则暂停并报 `egress disabled by weight`）。
  - **断开 / 删除离线**：按单机句柄精准踢掉指定物理机连接，或一键清理离线节点——多机设备组中仅踢掉其中一台且仍有其他机器在线时，**不会隐藏设备组**；仅当设备组已无任何在线节点且无规则引用（单端隧道或 `uid > 0`）时清理离线才会删除该设备组，否则将其 `hide_status` 设为 `1`。
  - **更新 / 更新全部可升级节点**：按单机实例向选中节点（单批最多 16 台，支持同组多机并行更新）下发二进制更新指令，节点核验 SHA256 与签名公钥后备份原文件 `.previous`、替换执行文件并由 systemd 自动重启（3 分钟超时判定，需节点开启 `HYPERRELAY_REMOTE_UPDATE=1`）。
  - **终端（`#/terminal/:handle`）**：需节点满足 `Admin` + `HTTPS 控制连接` + `Linux` + `HYPERRELAY_REMOTE_TERMINAL=1`；每次打开生成 **30 秒**一次性的 `/terminal.html` 终端票据，支持同设备组下多台物理机各自独立并发开终端（单台物理机同一时间限 1 个活跃会话），单次会话最长 **30 分钟**，且服务端每 5 秒复核一次管理员会话有效性。

---

## 4. 节点常见部署与转发故障速查

| 现象 / 报错 | 根本原因 | 解决办法 |
|---|---|---|
| `curl: (60) SSL certificate problem` | 面板仍是自签名证书且未绑域名 | 配置面板域名+Let's Encrypt 证书（推荐），或安装命令中把 `curl -fLSs` 改为 `curl -kfLSs` |
| `请先从可信发布渠道安装独立取得的节点签名公钥` | 节点上缺少 `/etc/hyperrelay/release-signing.pub` | 按第 1.1 节命令先把新面板公钥复制到节点 `/etc/hyperrelay/release-signing.pub` |
| `Verification failure / RSA_padding_check...` | 节点上的公钥是**旧面板**残留的，与新面板私钥不匹配 | 从当前新面板重新下载覆盖 `/etc/hyperrelay/release-signing.pub` |
| `鉴权失败: 计量身份确认失败` / `在线物理节点数已达上限 (32)` | 该设备组累计绑定过的物理机流记录已达单组 **32 个**上限（如频繁重装且未清理旧流），或磁盘只读/空间不足触发存储保护 | 在面板设备组点一次 **重置令牌**（自动回收历史无待入账批次的空闲流槽位）并用新令牌重跑；同时检查主控磁盘可用空间 |
| 两台服务器执行同一条安装命令后互相顶掉上线 | 两台机器由同一份磁盘镜像克隆，复用了相同的 `/var/lib/hyperrelay/state` 本地账本 `TrafficStream` ID | 在其中一台克隆机停止服务、删除 `/var/lib/hyperrelay/state` 目录后重启 `hyperrelay-node`，系统会自动生成全新独立流 ID |
| 规则状态 `已启用` 但实际转发不通，拨测报 `destination denied by node network policy` | 规则目标地址指向了节点**自身网卡 IP**（如同机部署 Shadowsocks）但未在出口加 `--allow-targets` | 到面板点开对应节点 **部署**，复制新自动生成带 `--allow-targets 'IP/32@端口'` 的命令重新执行 |
| 节点日志显示 `context deadline exceeded` 或 `TLS Tunnel` 超时 | 面板 `18888/TCP` 或出口 `28888/TCP+UDP` 被服务器防火墙 / 安全组拦截 | 检查云厂商安全组、`ufw`/`iptables` 放行对应端口，并核对 `connect_host` 是否填错成入口或 `127.0.0.1` |
