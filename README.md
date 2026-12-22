# HyperRelay

[![Release](https://img.shields.io/github/v/release/burce538/HyperRelay?style=flat-square)](https://github.com/burce538/HyperRelay/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=flat-square)](LICENSE)
[![Telegram Group](https://img.shields.io/badge/Telegram-%E4%BA%A4%E6%B5%81%E7%BE%A4-26A5E4?style=flat-square&logo=telegram&logoColor=white)](https://t.me/ourhyperrelay)

**HyperRelay** 是一套完全自主可控的分布式网络流量转发与隧道调度系统，由 **纯 Go 控制面（Master）**、**高性能数据面（Node）** 以及 **React + TypeScript 控制台（Frontend）** 组成，内置去中心化运行能力、多节点链路调度、双向倍率计费、探针监控与运维工具。

### 一键安装 / 原地升级（Linux `amd64` / `arm64`）

```bash
bash <(curl -Ls https://raw.githubusercontent.com/burce538/HyperRelay/main/install.sh)
```

> 安装完成后输入 **`hyperrelay`** 即可呼出交互式管理菜单（查看状态、启停、实时日志、重置密码、数据库备份、节点签名公钥、一键在线升级与卸载）。国内服务器可前置镜像代理：`GH_PROXY=https://gh-proxy.com bash <(curl -Ls ...)`。

---

## 核心特性

### 控制面（Master）
- **零外部商业授权依赖**：内置独立鉴权、配额与配置体系，支持内网、专线、私有云及公网服务器独立部署。
- **双引擎持久层与可选缓存**：基于 **Gin + GORM**，默认内嵌纯 Go SQLite3，支持切换至 MySQL；支持可选 Redis 缓存并在不可用时自动平滑降级。
- **用户与商业闭环**：支持用户与用户组权限/速率/连接数控制、套餐商城、订单管理、卡密兑换、邀请返佣与自动续费。
- **Telegram Bot 与事件通知**：支持 Telegram Bot 绑定、Webhook 回调、收款通知以及节点掉线/恢复主动告警推送。
- **内置在线文档站点**：提供用户手册与管理员运维手册（`/docs/`），覆盖转发规则、单端隧道、链式出口与运维排障。

### 数据面（Node）
- **纯 Go 原生跨平台**：基于 Go 构建，支持 Linux（`amd64` / `arm64`）、Windows 等平台零 CGO 交叉编译。
- **TCP / UDP 转发与多协议隧道**：支持单端直连转发、**N 对 M 多节点设备组（单组最多挂载 32 台物理机，入口并发同步与独立计量汇总，出口按单机权重平滑分流 + 自动故障转移）**、2~16 跳链式出口（Chain Outbound），支持 **QUIC** 与 **TLS + smux**（以及 WebSocket / HTTP 等隧道传输）、多路连接池与端口复用。
- **TLS 入站卸载与共享端口 SNI 分流**：支持按入口设备组配置 `tls_inbound_policy`（禁止/允许/强制）与 Nyanpass 兼容 JSON（`{"tls":[{"sni":"...","alpn":["http/1.1"]}]}`），自动按 SNI 动态签发自签证书（或加载自定义 PEM 证书）完成 TLS 卸载并将明文转发至后端（适配 `soga force_close_ssl=true` / Trojan / VLESS 等），支持多条规则按不同 SNI（精确/通配符/兜底）共享同一公网端口并独立计费。
- **完整 NAT 机器支持**：入口设备组 `port_range` 支持 `公网->本机` 单端口与区间映射（如 `30443->10443,30001-30050->10001-10050`），用户侧展示公网端口、节点自动绑定本机映射端口；NAT 出口节点（含 1:N 多机出口）支持通过 `--public-addr`（`HYPERRELAY_PUBLIC_ADDR`）声明公网隧道地址实现负载均衡与故障切换。
- **真实源 IP 透传与安全隔离**：支持 HAProxy **PROXY Protocol v1/v2**（含 TLS 入站卸载前解析入站 PP 头与出站透传）、目标私网隔离与显式例外控制（`--allow-targets` / `--block-targets`）、连接预算与速率整形。
- **精准双向流量计费**：基于持久化流量账本与复合倍率计费：`计费流量 = 原始流量 × (入口倍率 + 出口倍率)`（直连规则出口倍率为 `0`）。
- **可观测性与远程运维**：基于 `gopsutil` 采集节点硬件与网卡指标，支持 Web 交互式终端（PTY over WebSocket）及 RSA-4096 签名验证的节点 OTA 在线升级。

### 控制台与界面（Frontend）
- **现代 React + TypeScript 控制台**：基于 React 18 + Vite 构建（位于 `frontend/`），提供 `/console/` 新版控制台及独立探针看板 `/tz.html`、`/tz2.html`、远程终端 `/terminal.html`。
- **四套可切换视觉风格**：管理员可在 **系统设置 → 站点与注册 → 界面风格** 中实时切换以下风格（每套均完整支持浅色与深色模式）：
  - **Obsidian**：极简碳灰（默认）
  - **Infra**：工程橙灰（Cloudflare 风格）
  - **Emerald**：翠绿石墨（Supabase 风格）
  - **Swiss**：工业亮灰（Tailscale 风格，默认浅色）

---

## 系统架构

```mermaid
flowchart LR
    Browser["浏览器控制台<br/>/console/ & /docs/ & /tz.html"] -->|HTTP API / WebSocket| Master["Master 控制面"]
    Master --> DB[("SQLite / MySQL")]
    Master -.可选缓存.-> Redis[("Redis")]
    Master <-->|"控制信道 / 心跳 / 遥测 / 终端"| Ingress["Node 入口设备组 (1..N 台)"]
    Master <-->|"控制信道 / 加权授权"| Egress["Node 出口设备组 (1..M 台)"]
    Client["用户流量"] --> Ingress
    Ingress -->|"单端直连 / QUIC / smux 加权多出口隧道"| Egress
    Egress --> Target["目标服务"]
```

---

## 技术栈

| 模块 | 主要技术与依赖 | 说明 |
| :--- | :--- | :--- |
| **Go 版本** | Go `1.26.11` | 见 [go.mod](go.mod) |
| **Web 与 API** | `gin-gonic/gin`、`go-captcha` | RESTful API、登录/注册限流与点选验证码 |
| **数据存储** | `gorm.io/gorm`、`glebarez/sqlite`、`gorm.io/driver/mysql` | 纯 Go 嵌入式 SQLite 或 MySQL |
| **缓存（可选）** | `redis/go-redis/v9` | 未启用或不可用时自动降级为内存模式 |
| **隧道与转发** | `quic-go`、`xtaci/smux`、`gorilla/websocket`、`go-proxyproto` | 多路复用隧道、UDP/TCP 转发与 PROXY Protocol |
| **监控与运维** | `shirou/gopsutil/v3`、`creack/pty`、`maxminddb-golang/v2` | 节点探针指标、远程终端、GeoIP 国家识别 |
| **前端控制台** | React `18.3.1`、TypeScript `5.9.3`、Vite `7.3.8`、`lucide-react` | 见 [frontend/package.json](frontend/package.json) |

---

## 性能基准测试

以下数据在 4 台独立 Debian 12 Linux 虚拟机（每台 `4 vCPU Intel Core i5-14600K @ 3.5GHz`、`4 GiB RAM`、`10 Gbps` 虚拟网卡、`cubic + fq_codel`）实测取得；发包端 → 入口节点 → 出口节点 → 目标端（4 进程 `iperf3`）全链路独立隔离。

> 说明：配置中 `tls` / `smux` 与 `tls_simple` 共用 **TLS 1.3 + SMUX v2**；`quic` 默认 UDP 走 **RFC 9221 Datagram**，`quic_stream` 为 `-quic-udp-mode=stream` 对比组。CPU% 为 `node` 进程总核占用（4 核满载 = 400%）。

### TCP 吞吐性能（单流 `-P 1` vs 8 流 `4×-P 2`）

| 转发模式 / 协议 | TCP 单流吞吐 | 单流 RTT / 重传 | TCP 8 流总吞吐 | 8 流 入口/出口 CPU% | 8 流 入口/出口内存 (RSS) |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `baseline`（裸直连基线） | **7,373.23 Mbps** | 0.37 ms / 5 | **5,384.97 Mbps** | — | — |
| `direct`（单跳直出转发） | **2,709.26 Mbps** | 0.48 ms / 0 | **3,001.13 Mbps** | 224.6% / — | 27.9 / — MiB |
| `http`（双跳明文 + SMUX） | **2,127.31 Mbps** | 0.56 ms / 0 | **2,132.12 Mbps** | 194.0% / 202.3% | 35.1 / 34.7 MiB |
| `ws`（双跳 WebSocket + SMUX） | **1,982.62 Mbps** | 0.55 ms / 0 | **2,138.93 Mbps** | 197.7% / 203.6% | 37.4 / 35.1 MiB |
| `tls_simple`（双跳 TLS 1.3 + SMUX v2） | **1,678.63 Mbps** | 0.56 ms / 2 | **2,208.45 Mbps** | 215.1% / 207.2% | 38.4 / 35.8 MiB |
| `quic`（双跳 QUIC 默认） | **915.50 Mbps** | 0.50 ms / 2 | **1,330.22 Mbps** | 285.1% / 257.0% | 40.3 / 37.9 MiB |
| `quic_stream`（双跳 QUIC 强制流） | **906.85 Mbps** | 0.62 ms / 0 | **1,382.74 Mbps** | 273.6% / 261.4% | 44.4 / 39.1 MiB |

### UDP 转发性能（1200B 载荷：控速稳态 + 极限打满 `-b 0`）

| 转发模式 / 协议 | 单流稳态 150M（实收 / 丢包 / 抖动） | 8 流稳态 400M（实收 / 丢包 / 抖动） | 单流极限实收（kPPS / 抖动） | 8 流极限实收（kPPS / 抖动） | 8 流极限内存 (RSS) |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `baseline`（裸直连基线） | 149.92M / 0.04% / 0.026 ms | 399.94M / 0.00% / 0.055 ms | **290.42 Mbps** (30.3 / 0.028 ms) | **907.89 Mbps** (94.6 / 0.320 ms) | — |
| `direct`（单跳直出转发） | 149.88M / 0.06% / 0.031 ms | 399.85M / 0.00% / 0.102 ms | **257.66 Mbps** (26.9 / 0.020 ms) | **643.28 Mbps** (67.1 / 0.136 ms) | 37.3 / — MiB |
| `tls_simple`（TLS 1.3 + SMUX v2） | 149.79M / 0.12% / 0.031 ms | 397.94M / 0.40% / 0.188 ms | **271.38 Mbps** (28.3 / 0.023 ms) | **539.50 Mbps** (56.5 / 0.311 ms) | 47.8 / 45.8 MiB |
| `quic_stream`（QUIC Stream） | 149.71M / 0.16% / 0.030 ms | 395.68M / 0.77% / 0.168 ms | **255.84 Mbps** (26.7 / 0.058 ms) | **517.59 Mbps** (54.3 / 0.266 ms) | 53.0 / 63.0 MiB |
| `ws`（WebSocket + SMUX） | 149.87M / 0.06% / 0.018 ms | 397.82M / 0.49% / 0.113 ms | **244.54 Mbps** (25.5 / 0.032 ms) | **514.81 Mbps** (53.8 / 0.307 ms) | 47.7 / 53.4 MiB |
| `http`（明文 + SMUX） | 149.61M / 0.23% / 0.031 ms | 396.36M / 0.67% / 0.305 ms | **257.38 Mbps** (26.9 / 0.029 ms) | **490.46 Mbps** (51.4 / 0.267 ms) | 44.3 / 45.5 MiB |
| `quic`（RFC 9221 Datagram） | 149.78M / 0.11% / **0.025 ms** | 379.67M / 4.91% / 0.215 ms | **213.49 Mbps** (22.3 / **0.024 ms**) | **353.51 Mbps** (37.2 / 0.303 ms) | 48.9 / 41.8 MiB |

### 协议选型参考
- **公网通用大带宽转发（默认推荐）**：选择 **`tls_simple`**（TLS 1.3 + SMUX v2），4 核即可输出 **2.21 Gbps TCP / 539.5 Mbps UDP**，双端常驻内存仅 **32–48 MiB**。
- **弱网 / 游戏加速 / 语音 / WireGuard 等实时 UDP 场景**：选择 **`quic`（默认 Datagram）**，单流抖动最低（**0.024–0.025 ms**），在跨公网存在真实丢包时可消除流式封装的队头阻塞。
- **可信私网 / IPLC 专线极速场景**：单跳首选 **`direct`**（TCP 3.00 Gbps / UDP 643.3 Mbps），双跳无二次加密需求可选 **`http`**（单流 TCP 2.13 Gbps）。

---

## 快速开始

### 方式一：Linux 一键安装脚本（推荐，`systemd`）

二进制采用纯 Go 静态编译（`CGO_ENABLED=0`，无 glibc 版本依赖），一键脚本支持以下主流 Linux 发行版（`amd64` / `arm64`），并内置自动依赖补装、Caddy 三级安装兜底（系统源 → Caddy 官方源 → 官方静态二进制）、SHA-256 校验与原地平滑升级：

| 发行版 / 环境 | 支持架构 | 一键脚本 (`install.sh`) | 域名 Caddy / 公网 IP / 自签 HTTPS | 推荐方式 |
| :--- | :--- | :---: | :---: | :--- |
| **Debian 10 / 11 / 12 / 13** | `amd64` / `arm64` | 完整支持 | 完整支持 | 一键脚本 / Docker |
| **Ubuntu 20.04 / 22.04 / 24.04** | `amd64` / `arm64` | 完整支持 | 完整支持（自动补官方 Caddy 源） | 一键脚本 / Docker |
| **CentOS 7 / 8 / 9、Rocky / AlmaLinux / Fedora** | `amd64` / `arm64` | 完整支持 | 完整支持（含静态二进制兜底） | 一键脚本 / Docker |
| **Arch Linux / openSUSE** | `amd64` / `arm64` | 完整支持 | 完整支持 | 一键脚本 / Docker |
| **Alpine Linux / OpenWrt / 无 systemd 容器** | `amd64` / `arm64` | 不适用（无 systemd） | 由前置反代或挂载证书提供 | **Docker Compose** |

首次安装时会在本机生成站长专属 RSA-4096 节点签名私钥并打包 `amd64/arm64` 节点在线/离线安装包；重复执行自动热备数据库并执行平滑原地升级（完整保留配置、数据与节点签名私钥）：

```bash
# 交互式安装（有域名输入域名自动配 Caddy HTTPS；无域名直接回车自动配 IP HTTPS，无需手动折腾证书）
bash <(curl -Ls https://raw.githubusercontent.com/burce538/HyperRelay/main/install.sh)

# 非交互：无域名自动配置 IP HTTPS（优先 Let's Encrypt 正式 IP 证书，80 端口不可用时自动降级 IP 自签）
bash <(curl -Ls https://raw.githubusercontent.com/burce538/HyperRelay/main/install.sh) --yes

# 非交互：绑定域名并通过 Caddy 自动申请/续签 HTTPS 证书
bash <(curl -Ls https://raw.githubusercontent.com/burce538/HyperRelay/main/install.sh) \
  --domain panel.example.com --port 18888 --yes

# 非交互：前置已有 Nginx/1Panel/Cloudflare HTTPS 反代时，仅监听本地 HTTP
bash <(curl -Ls https://raw.githubusercontent.com/burce538/HyperRelay/main/install.sh) \
  --tls-mode http --port 18888 --yes
```

常用管理命令（安装后自动注册 `/usr/local/bin/hyperrelay`）：

```bash
hyperrelay              # 打开交互式管理菜单
hyperrelay status       # 查看服务状态、版本与 API 健康度
hyperrelay cert         # HTTPS 证书管理菜单（查看到期时间 / 绑定域名 / 公网 IP 证书 / IP 自签 / 续签）
hyperrelay update       # 从 GitHub Releases 一键在线平滑升级
hyperrelay reset-pass   # 重置管理员密码（不传参数自动生成强随机密码）
hyperrelay backup       # 在线 WAL 安全备份 SQLite 数据库
hyperrelay pubkey       # 查看节点签名公钥 (/etc/hyperrelay/release-signing.pub)
hyperrelay log          # 查看主控实时日志
```

### 方式二：Docker Compose（`ghcr.io` 多架构镜像）

镜像已内置前端控制台、在线手册与 `amd64/arm64` 节点程序。首次启动会在 `./data/secrets/` 自动生成站长专属 RSA-4096 签名密钥、在 `./data/tls/` 自动生成 IP 自签 HTTPS 证书（无域名也能直接对接公网节点）并初始化管理员密码（可通过 `docker logs hyperrelay-master` 查看初始地址与密码；若容器前已配置 Nginx / Caddy / 1Panel HTTPS 反代，在 `docker-compose.yml` 中设置 `HYPERRELAY_TLS_MODE=http` 即可；已有 `./data/config.yml` 的老实例升级时不会被覆盖）：

```bash
curl -fsSLO https://raw.githubusercontent.com/burce538/HyperRelay/main/docker-compose.yml
docker compose up -d
docker logs -f hyperrelay-master
```

> 转发节点（`node`）建议直接部署在目标宿主机上，在主控面板「设备组管理 → 节点部署」复制一键命令即可（已自动内嵌签名公钥与自签 CA 的 SHA-256 指纹，无需手动传文件）。

### 方式三：从源码构建

#### 1. 环境要求
- **Go**: `1.26+`（按 [go.mod](go.mod)）
- **Node.js**: `^20.19.0 || >=22.12.0`（用于构建 `frontend/` 控制台与在线手册）

### 2. 构建前端控制台
新版控制台产物需部署至 `html-path` 配置目录下的 `console/` 子目录（默认 `./public/console/`）：

```bash
# 安装依赖并构建
npm --prefix frontend ci
npm --prefix frontend run build

# 复制构建产物到 public/console/ (Linux / macOS)
mkdir -p public/console
rm -rf public/console/*
cp -a frontend/dist/. public/console/
```

Windows PowerShell：

```powershell
npm --prefix frontend ci
npm --prefix frontend run build
Remove-Item -Path .\public\console\* -Recurse -Force -ErrorAction SilentlyContinue
Copy-Item -Path .\frontend\dist\* -Destination .\public\console\ -Recurse -Force
```

> 本地开发前端时，可先启动 Master，再执行 `npm --prefix frontend run dev`，Vite 会将 `/api` 请求代理至 `127.0.0.1:18888`。

### 3. （可选）构建在线文档站点 `/docs/`
若需启用面板内置的在线使用手册 `/docs/`，可将 `docs/manual/site/` 复制到 `public/docs/`：

```bash
mkdir -p public/docs
cp -a docs/manual/site/. public/docs/
```

### 4. 编译 Master 与 Node

```bash
# 本机直接编译
go build -o master ./cmd/master
go build -o node ./cmd/node

# 交叉编译 Linux amd64 生产二进制（无 CGO）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o master_linux ./cmd/master
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o node_linux_amd64 ./cmd/node
```

### 5. 初始化配置与管理员账号

```bash
cp config.example.yml config.yml
```

编辑 `config.yml`（关键配置项：`database-path`、`listen`、`html-path`、`trusted-proxies`、`tls-cert`、`tls-key`、`redis`）。首次运行前初始化数据库与管理员账号：

```bash
# Linux / macOS
MIGRATE=1 ADMIN=admin ADMIN_PASS='<强密码>' ./master -config config.yml

# Windows PowerShell
$env:MIGRATE="1"; $env:ADMIN="admin"; $env:ADMIN_PASS="<强密码>"
.\master.exe -config config.yml
```

如需重置已有管理员密码，可执行：

```bash
./master -config config.yml -admin-pass '<新密码>'
```

### 6. 启动 Master 服务

```bash
./master -config config.yml
```

默认服务入口（取决于 `config.yml` 中的 `listen`）：
- **控制台入口**：`http://127.0.0.1:18888/console/`
- **独立探针大屏**：`http://127.0.0.1:18888/tz.html`、`http://127.0.0.1:18888/tz2.html`
- **在线手册**：`http://127.0.0.1:18888/docs/`（部署 `public/docs/` 后可用）

---

## Docker 部署

仓库内置容器构建与编排示例（[Dockerfile](release/docker/Dockerfile)、[docker-compose.yml](release/docker/docker-compose.yml)）。镜像构建阶段会自动编译 `frontend/` 至 `/app/public/console`。

1. 先交叉编译 Linux 二进制到 `release/bin/`：
   ```bash
   mkdir -p release/bin
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o release/bin/master_linux ./cmd/master
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o release/bin/node_linux ./cmd/node
   ```
2. 使用 Docker Compose 启动：
   ```bash
   cd release/docker
   ADMIN=admin ADMIN_PASS='<强密码>' docker compose up -d --build
   ```

> 若配置文件启用了外部 Redis，请确保对应 Redis 实例可访问；未启用时 Master 会自动回退为内存模式。

---

## 节点接入与常用参数

在控制台创建设备组并获取节点 Token 后，在目标服务器运行 `node`：

```bash
# 作为入口节点（Inbound）
./node -t <NodeToken> -u https://<Master域名>

# 作为出口落地节点（Outbound，监听指定隧道端口）
./node -t <NodeToken> -u https://<Master域名> -o -ws-port 28888
```

常用参数与环境变量（完整列表可通过 `./node -h` 或查阅 [cmd/node/main.go](cmd/node/main.go)）：
- `-tunnel-type`：节点间隧道协议，`quic`（默认）或 `smux`
- `-pool-size`：物理隧道连接池槽位数（`1..16`，默认 `4`）
- `-allow-targets` / `-block-targets`：放行或禁止的私网/指定 CIDR 目标（支持 `CIDR` 或 `CIDR@port`）
- `-trust-private-network`：显式允许受信任私网内的明文 HTTP / WS 控制与隧道连接
- **远程维护（按需在节点 systemd 中开启）**：
  - `HYPERRELAY_REMOTE_TERMINAL=1`：允许管理员从节点探针开启 Web 终端
  - `HYPERRELAY_REMOTE_UPDATE=1` 与 `HYPERRELAY_RELEASE_PUBLIC_KEY=/etc/hyperrelay/release-signing.pub`：允许管理员下发经过 RSA-4096 签名的节点在线升级任务

---

## 测试与验证

```bash
# 运行 Go 全量单元测试
go test -count=1 ./cmd/... ./internal/... ./pkg/...

# 前端类型检查与生产构建验证
npm --prefix frontend run typecheck
npm --prefix frontend run build

# 前端关键路径 E2E 回归（Windows / Linux，需本机 Chrome/Chromium）
node frontend/tests/manual_parity_e2e.mjs

# Linux 浏览器集成回归（19 站业务流程）
bash frontend/tests/run-linux.sh
```

更多目录与验收文档请参阅：
- [目录结构说明](docs/DIRECTORY_STRUCTURE.md)
- [项目交接与研发指南](docs/PROJECT_HANDOVER.md)
- [测试说明指南](docs/TESTING_DOCUMENTATION_GUIDE.md)
- [全协议 TCP/UDP 性能测试报告](docs/benchmarks/2026-12-09-tcp-udp-protocol-benchmark.md)
- [控制台文档](frontend/README.md)

---

## 目录结构概览

```text
.
├── cmd/                  # 可执行程序入口（master / node）
├── internal/             # 内部控制面与节点核心实现（API / Service / Model / Router / Agent / GeoIP）
├── pkg/                  # 网络转发引擎、隧道传输、协议定义、连接池与限流诊断
├── frontend/             # React + TypeScript 控制台源码与浏览器回归测试
├── public/               # Web 静态资源、探针页面、安装脚本及 console 构建发布目录
├── docs/                 # 架构设计、使用说明书（docs/manual/）及验收报告
├── release/              # Docker 编排、离线打包与发布脚本
├── third_party/          # 含本地补丁的第三方协议库（smux）
├── config.example.yml    # 主控配置模板
└── go.mod / go.sum       # Go 模块依赖
```

---

## 交流与反馈

- **Telegram 交流群**：[https://t.me/ourhyperrelay](https://t.me/ourhyperrelay)
- **问题反馈 / 功能建议**：[GitHub Issues](https://github.com/burce538/HyperRelay/issues)

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
