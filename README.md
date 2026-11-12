# Nyanpass 开源全功能自研复刻版 (Open-Nyanpass)

一套高性能、去中心化商业授权、100% 独立可控的分布式网络流量中转与隧道调度管理系统。

---

## 🌟 系统核心特性

* **100% 独立自主**：彻底去除第三方云端在线授权暗门，内网、专线、私有云或全球服务器均可离线永久稳定运行。
* **双端纯 Go 原生实现**：主控端与节点端均基于纯 Go（Go 1.22+）构建，零外部 CGO 依赖，单文件绿色部署。
* **现代化控制面 (Master)**：
  * 基于 **Gin + GORM**，原生搭载嵌入式纯 Go SQLite3，支持无缝切换至生产级 MySQL / PostgreSQL。
  * 完美复刻原版全部 18 张核心业务数据表与 72 个 RESTful API 规范。
  * 具备用户权限管理、单向流量复合计费（`入口*入口倍率 + 出口*出口倍率`）、卡密兑换核销与订单流。
* **高性能数据面 (Node)**：
  * 原生 TCP 与高并发 UDP 端口转发，基于字节级的实时流量精确计费。
  * 集成 **smux** 多路复用加密隧道，大幅消除跨网络重复握手开销。
  * 支持 **HAProxy PROXY Protocol v1/v2** 报头注入与透传，穿透多层中转保留客户端物理真实 IP。
  * 内置基于 `gopsutil` 的硬件探针，实时采集 CPU、内存及网络上下行吞吐速率。
* **原生无缝兼容 UI**：
  * 直接集成原版 React 18 + Ant Design 5 构建的管理控制台（`index.html`）。
  * 独立提供体积仅约 90KB 的免登录轻量级服务器探针大屏（`tz.html` / `tz2.html`）。

---

## 🛠️ 技术栈总览

| 维度 | 技术组件 / 框架 | 说明 |
| :--- | :--- | :--- |
| **编程语言** | Go (Golang) 1.22+ | 高性能并发网络处理，跨平台交叉编译 |
| **主控 Web 核心** | `gin-gonic/gin` | 高性能 RESTful API 与中间件链 |
| **持久层 ORM** | `gorm.io/gorm` + `glebarez/sqlite` | 纯 Go 嵌入式 SQLite，支持 MySQL/PG |
| **节点控制信道** | `gorilla/websocket` | 双向事件推送、心跳保活与毫秒级指令同步 |
| **多路复用隧道** | `xtaci/smux` | 单个底层长连接承载并发 Stream，抗弱网抖动 |
| **真实 IP 保持** | PROXY Protocol v1/v2 | 注入客户端源 IP 报头，适配 Nginx/Trojan |
| **系统指标监控** | `shirou/gopsutil` | 采集系统负载，驱动独立探针监控大屏 |
| **限流器** | `golang.org/x/time/rate` | 令牌桶带宽速率整形与并发计数器 |
| **前端资产** | React 18 + Antd 5 + Vite | 现代化企业级 SPA 控制台 |

---

## 🚀 快速上手与运行指南

### 1. 编译构建
```bash
# 构建主控与节点程序
go build -o master.exe ./cmd/master
go build -o node.exe ./cmd/node
```

### 2. 初始化数据库与管理员密码
首次运行时用 ADMIN 设置管理员账号，并通过 ADMIN_PASS 或 -admin-pass 设置初始密码。Docker Compose 从环境或本地 .env 读取 ADMIN_PASS。
```bash
# Windows PowerShell
$env:MIGRATE="1"
$env:ADMIN="admin"
$env:ADMIN_PASS="<初始密码>"
.\master.exe

# Linux / macOS
MIGRATE=1 ADMIN=admin ADMIN_PASS='<初始密码>' ./master
```

已有账号的密码可通过 `-admin-pass <新密码>` 主动重置。日志只记录创建或重置结果。

### 3. 启动主控面板
```bash
# Windows
.\master.exe

# Linux
./master
```
* **控制台入口**：浏览器访问 `http://127.0.0.1:18888/`，输入管理员账号密码即可登录。
* **独立探针看板**：访问 `http://127.0.0.1:18888/tz.html` 实时查看节点状态。

### 4. 接入转发节点
在管理后台添加或获取设备组的对接 Token，随后在节点服务器上运行：
```bash
# 作为入口中转节点
./node -t <Token> -u http://127.0.0.1:18888

# 作为出口落地节点 (监听指定隧道端口)
./node -t <Token> -u http://127.0.0.1:18888 -o -ws-port 28888
```
节点端将自动通过 WebSocket 与主控握手上线，并开始实时上报硬件监控指标与同步转发规则。

---

## 📁 目录结构

详细完整的项目工程目录结构与各分区职责说明请参阅 [docs/DIRECTORY_STRUCTURE.md](file:///d:/nyanpass/docs/DIRECTORY_STRUCTURE.md)。

```text
d:\nyanpass\
├── cmd/                          # [复刻主工程] Go 可执行程序入口 (master, node)
├── internal/                     # [复刻主工程] 核心业务逻辑 (API, 服务, 路由, 鉴权, 模型)
├── pkg/                          # [复刻主工程] 底层网络协议栈 (tls_simple, quic, ws, tunnel, crypto)
├── public/                       # [复刻主工程] Web 前端 SPA 与实时探针页面
├── docs/                         # [复刻主工程] 架构设计、协议说明与目录规范文档
├── release/                      # 【打包与发布交付中心】(bin/, dist/, docker/, scripts/)
├── upstream_original/            # 【原项目参考归档】(binaries/, archives/, geoip/)
├── scripts/                      # 【开发维护与测试工具箱】(remote.js, tests/, scratch/)
├── config.example.yml            # 配置文件模板
├── config.yml                    # 本地运行配置
├── go.mod / go.sum               # Go 依赖管理
└── README.md                     # 项目说明文档
```
