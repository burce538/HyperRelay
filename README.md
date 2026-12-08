# HyperRelay

**HyperRelay** 是一套完全自主可控的分布式网络流量转发与隧道调度系统，由 **纯 Go 控制面（Master）**、**高性能数据面（Node）** 以及 **React + TypeScript 控制台（Frontend）** 组成，内置去中心化运行能力、多节点链路调度、双向倍率计费、探针监控与运维工具。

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
- **TCP / UDP 转发与多协议隧道**：支持单端直连转发、入口-出口中转、2~16 跳链式出口（Chain Outbound），支持 **QUIC** 与 **TLS + smux**（以及 WebSocket / HTTP 等隧道传输）、多路连接池与端口复用。
- **真实源 IP 透传与安全隔离**：支持 HAProxy **PROXY Protocol v1/v2**、目标私网隔离与显式例外控制（`--allow-targets` / `--block-targets`）、连接预算与速率整形。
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
    Master <-->|"控制信道 / 心跳 / 遥测 / 终端"| Ingress["Node 入口节点"]
    Master <-->|"控制信道"| Egress["Node 出口节点"]
    Client["用户流量"] --> Ingress
    Ingress -->|"单端直连 / QUIC / smux 加密隧道"| Egress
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

## 快速开始（从源码构建）

### 1. 环境要求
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

# Linux 浏览器集成回归（18 站业务流程）
bash frontend/tests/run-linux.sh
```

更多目录与验收文档请参阅：
- [目录结构说明](docs/DIRECTORY_STRUCTURE.md)
- [项目交接与研发指南](docs/PROJECT_HANDOVER.md)
- [测试说明指南](docs/TESTING_DOCUMENTATION_GUIDE.md)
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

## 安全与开源提示

1. **生产配置隔离**：请勿将包含实际密钥的 `config.yml`、SQLite 数据库文件（`*.db`）或个人运维脚本提交至公开仓库。
2. **反向代理与 HTTPS**：生产环境建议使用 Caddy / Nginx 终止 HTTPS 并将 `trusted-proxies` 仅配置为可信反代 IP，避免伪造来源头。
3. **测试工具说明**：`scripts/` 下部分历史联调与压测脚本默认读取环境变量（如 `NYANPASS_MASTER_SSH_PASSWORD`、`NYANPASS_REVIEW_SSH_PASSWORD` 等）以连接用户自行搭建的测试环境。
4. **开源协议**：请在正式对外发布前在仓库根目录补充并声明你选择的开源许可证文件（`LICENSE`）。
