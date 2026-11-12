# DAE 组件深度剖析与无感替换实施方案

> **文档版本**: 1.0  
> **更新日期**: 2026-11-01  
> **状态**: 审阅就绪 (Review Ready)  
> **适用范围**: Nyanpass 边缘转发节点 (`internal/node/agent`, `pkg/forwarder`)

---

## 目录
1. [执行摘要与核心结论](#1-执行摘要与核心结论)
2. [DAE 在当前系统中的全景技术审计](#2-dae-在当前系统中的全景技术审计)
   - 2.1 误区澄清：内核态 eBPF vs 用户态拨号器
   - 2.2 6 大具体集成点剖析
   - 2.3 零涉及核心模块界定
   - 2.4 技术债务与现状隐患
3. [替换技术路线选型对比](#3-替换技术路线选型对比)
   - 方案 A: 纯原生轻量模块化实现 (推荐)
   - 方案 B: 现代化集成出站内核 (如 sing-box)
   - 综合评估矩阵
4. [目标架构设计 (Target Architecture)](#4-目标架构设计-target-architecture)
   - 4.1 统一抽象与向下兼容接口
   - 4.2 模块分解图
   - 4.3 核心设计规范 (防护机制继承)
5. [分步实施操作指南 (Step-by-Step Implementation)](#5-分步实施操作指南-step-by-step-implementation)
   - 阶段 1: Direct 与基础清理
   - 阶段 2: 原生 SOCKS5 出站驱动重写
   - 阶段 3: 原生 Shadowsocks / Trojan 出站驱动重写
   - 阶段 4: TUIC 决策与分流策略
   - 阶段 5: 依赖清理与编译瘦身 (`go mod tidy`)
6. [质量保证与验证矩阵](#6-质量保证与验证矩阵)
7. [预期收益总结](#7-预期收益总结)

---

## 1. 执行摘要与核心结论

1. **真实定位界定**：  
   `github.com/daeuniverse/outbound` 在本系统中**完全没有使用任何 eBPF、XDP 或 Linux 内核加速特性**。它仅被当作普通的**“用户态多协议出站客户端库”**使用。
2. **影响范围极其局限**：  
   在整个系统中，仅有 `pkg/forwarder/outbound.go` 与 `pkg/forwarder/proxy_context.go` 两个文件引入了 `daeuniverse`。系统 95% 以上的核心链路（Master 服务、双节点间加密隧道、动态限速、计费统计、系统探针、网络诊断等）**均与 DAE 毫无关系**。
3. **部分功能早已自主接管**：  
   - 直连模式 (`direct`) 已经走系统标准库 `net.Dialer`；
   - HTTP 代理出站 (`http`/`https`) 早已由项目自研的 `pkg/forwarder/http_proxy.go` 完全接管（解决了 DAE 延迟首包握手的缺陷）。
   - **当前真正依赖 DAE 的仅剩下 SOCKS5、Shadowsocks、Trojan 和 TUIC 四种出站协议的客户端握手**。
4. **替换门槛低、收益巨大**：  
   由于 `pkg/forwarder` 对外暴露的 `OutboundDialer` 接口高度抽象，内部替换不会波及任何上层业务逻辑（`Agent`、`PortManager` 零改动）。替换后可剔除 `quic-go` 历史 fork 分支及 20+ 个陈旧加密库，**节点可执行文件体积预计缩减 8~12MB**，彻底消除依赖供应链风险。

---

## 2. DAE 在当前系统中的全景技术审计

### 2.1 误区澄清：内核态 eBPF vs 用户态拨号器

* **社区认知中的 `dae`**：是一个基于 Linux eBPF 的高性能透明代理网关，利用内核旁路和 XDP 实现极其高效的分流。
* **本项目实际引入的 `daeuniverse/outbound`**：是该社区拆分出的独立纯 Go 用户态客户端库，作用是根据 URI（如 `ss://...` 或 `trojan://...`）解析并拨通远端代理服务。
* **二进制符号审查证据**：  
  对 `node_linux_amd64` 进行符号反编译及段审查，发现虽然含有 1,253 个 `daeuniverse/` 符号，但 **XDP / eBPF / BPF 系统调用符号数量为 0**。所有连接依然是标准的 Linux 用户态套接字（`net.Dial` / `epoll`）。

### 2.2 6 大具体集成点剖析

通过源码与二进制调用链追踪，系统与 DAE 的集成点完全清晰：

```
[PortManager / Agent] (业务层)
          │
          ▼
   pkg/forwarder/outbound.go
          │
  ┌───────┴────────────────────────────────────────────┐
  │ 协议判断 (OutboundFamily)                          │
  ├───────────────────┬────────────────────────────────┤
  │ direct 模式:      │ Go 标准 net.Dialer             │ (未用 DAE)
  │ http/https 模式:  │ http_proxy.go (dialHTTPProxy)  │ (未用 DAE)
  ├───────────────────┴────────────────────────────────┤
  │ socks5 / ss / trojan / tuic 模式:                   │
  │   └── NewNetproxyDialerFromLink                    │ (★ 集成点 1: 协议解析驱动)
  │         ├── transport: ws/grpc/simpleobfs/mux      │ (★ 集成点 2: 传输层混淆)
  │         └── FakeNetConn / UDP Associate            │ (★ 集成点 3: UDP 转发适配)
  │   └── softwindDirect.InitDirectDialers("")         │ (★ 集成点 4: 出站基础直连绑定)
  │   └── guardedProxyBase / proxyAttempt              │ (★ 集成点 5: 连接超时生命周期看门狗)
  │   └── daeuniverse/quic-go (BBR)                    │ (★ 集成点 6: TUIC 传输引擎)
  └────────────────────────────────────────────────────┘
```

1. **集成点 1：出站多协议拨号器生成 (`dialer.NewNetproxyDialerFromLink`)**  
   位置：`pkg/forwarder/outbound.go:162`  
   输入 URI 字符串，内部根据 Scheme 创建对应协议的客户端拨号对象。
2. **集成点 2：传输层及混淆支持**  
   `daeuniverse/outbound` 内部注册了 WebSocket、gRPC、HTTP/2、simple-obfs 等传输层实现，用于特定代理协议的外层伪装。
3. **集成点 3：UDP 协议代理中继适配**  
   使用 `netproxy.(*FakeNetConn)` 将非流式的 UDP 代理会话（如 SOCKS5 UDP Associate / Shadowsocks UDP）封装为统一的连接接口。
4. **集成点 4：直连拨号器的底层绑定**  
   位置：`pkg/forwarder/outbound.go:61`  
   在 `init()` 中调用 `softwindDirect.InitDirectDialers("")`，生成 `defaultOutboundManager.directDialer`，作为二级代理的外层底层 Dial 工具。
5. **集成点 5：连接上下文看门狗与 Socket 防泄漏**  
   位置：`pkg/forwarder/proxy_context.go:21-54`  
   通过 `guardedProxyBase` 拦截握手过程中的 Socket，利用 `proxyAttempt` 在拨号 Context 超时或取消时强制关闭底层 Socket，防止挂起连接泄漏。
6. **集成点 6：TUIC 的定制 QUIC 引擎**  
   依赖 `github.com/daeuniverse/quic-go` 维护的魔改版，内置 BBR 拥塞控制用于驱动 TUIC 协议。

### 2.3 零涉及核心模块界定

必须明确的是，以下全部核心功能**完全没有使用 DAE**：
* **Master 管理中心**：完全无 DAE 依赖。
* **双节点加密骨干隧道 (`pkg/tunnel`)**：节点间使用的 TLS, WebSocket, HTTP+smux, 以及自研的 QUIC Datagram 均运行在独立、健壮的传输栈上。
* **限速器与计费监控 (`pkg/limiter`, `CountingConn`)**：直接在 `net.Conn` 层进行无锁令牌桶限速，无 DAE 交互。
* **系统探针与 Looking Glass**：硬件指标采集（CPU/内存/连接数）和网络探测（ping/traceroute/iperf3）与 DAE 零关联。

### 2.4 技术债务与现状隐患

引入 `daeuniverse/outbound` 带来了显著的技术负担：
1. **庞大的冗余依赖链**：拉入了包括 `dgryski/go-camellia`、`dgryski/go-idea`、`dgryski/go-rc2`、`refraction-networking/utls`、`awnumar/memguard` 等 20+ 个极少用到的密码学库与分叉包。
2. **分叉包版本锚定问题**：依赖了特定 commit 的 `daeuniverse/quic-go`，与 Go 官方生态或标准 `quic-go/quic-go` 冲突，难以平滑升级 Go 工具链及利用官方 QUIC 的最新性能补丁。
3. **维护活跃度偏低**：该库并非社区标准化出站中间件，长期维护存在不确定性。

---

## 3. 替换技术路线选型对比

针对替换 `daeuniverse/outbound`，存在两种主流技术路线：

| 评估维度 | 方案 A：轻量纯原生模块自研 (Native Minimal) | 方案 B：现代化成熟核心库 (如 sing-box outbound) | 现状 (DAE) |
| :--- | :--- | :--- | :--- |
| **外部依赖** | **0 额外大包** (标准库 + 官方 x/net) | 引入 `github.com/sagernet/sing-box` 部分包 | 冗余 20+ 个历史遗留包与 fork |
| **二进制增量** | **约 0 MB** (甚至净减少 8~12MB) | 约 +4~6 MB | 臃肿 (+10MB 左右) |
| **维护自主权** | **100% 自主掌控**，无供应链外部风险 | 依赖 sing-box 社区版本迭代 | 依赖已基本停滞的 fork |
| **代码量与复杂度** | 约 400~600 行高质量 Go 核心代码 | 需适配 sing-box 复杂的 context 与配置 | 依赖黑盒 |
| **支持的协议** | 精准覆盖主流：SOCKS5 / SS / Trojan / HTTP | 覆盖全协议（含 VLESS, Hysteria2 等） | 覆盖 5 种旧格式 |
| **推荐指数** | ★★★★★ (最符合 Nyanpass 极致轻量定位) | ★★★★☆ (适合未来需要扩展更多复杂协议) | 淘汰 |

> **决策建议**：采用 **方案 A（轻量纯原生模块）**。  
> 原因：Nyanpass 核心是一个高性能中转与隧道系统，出站代理（Outbound Proxy）通常用于落地节点访问特定外网目标，常用的协议 99% 是 SOCKS5、Shadowsocks (AEAD) 和 Trojan。自主编写原生拨号器不仅代码极为精简，更能确保 100% 掌握连接生命周期与排障能力。

---

## 4. 目标架构设计 (Target Architecture)

### 4.1 统一抽象与向下兼容接口

保持 `pkg/forwarder` 对外的接口契约 **100% 保持不变**，上层业务无感知：

```go
package forwarder

import (
    "context"
    "net"
)

type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type OutboundDialer struct {
    Dial  DialFunc
    Close func() error
}

func NewOutboundDialer(kind, link string) (*OutboundDialer, error)
func OutboundSupportsNetwork(kind, link, network string) bool
func OutboundFamily(kind, link string) (string, error)
```

### 4.2 模块分解图

替换后，`pkg/forwarder` 内部模块结构清晰分层：

```
pkg/forwarder/
├── outbound.go           # 统一门面与协议路由器 (OutboundFamily / NewOutboundDialer)
├── outbound_test.go      # 契约测试与回归测试
├── http_proxy.go         # HTTP/HTTPS CONNECT 拨号器 (已完成，保留优化)
├── proxy_context.go      # 统一 Socket 泄漏拦截与 Context 寿命看门狗
└── dialer/               # 独立、轻量的出站协议实现
    ├── direct/           # 原生直连拨号 (支持 Linux SO_MARK / SO_BINDTODEVICE)
    ├── socks5/           # 原生 SOCKS5 客户端 (支持 NoAuth/UserPass, TCP CONNECT, UDP Associate)
    ├── shadowsocks/      # 纯原生 Shadowsocks AEAD 包装器 (AES-128-GCM, AES-256-GCM, Chacha20-Poly1305)
    └── trojan/           # 原生 Trojan 协议包装器 (标准 TLS + SHA224 握手首包)
```

### 4.3 核心设计规范 (防护机制完全继承)

在重写协议拨号器时，必须完整继承现有的四项优秀可靠性设计：

1. **积极握手与缓冲读取 (Eager Handshake)**：  
   `Dial` 返回前必须完成协议层认证握手（如 SOCKS5 握手、HTTP CONNECT、Trojan 首包发送）。不得在第一次 `Write` 时才延迟握手，确保错误直接在 `Dial` 阶段暴露。
2. **Socket 泄漏防御 (Timeout & Cancel Protection)**：  
   利用 `context.AfterFunc` 监控上下文。如果用户在握手完成前 Cancel 了 Context 或超时，立即关闭正在进行中的原生 Socket。
3. **敏感凭据脱敏 (Credential Scrubbing)**：  
   所有拨号返回的 `error` 必须经过净化，绝不将 URL 中的用户名、密码或预共享密钥泄露至日志或上层错误信息中。
4. **半关闭能力保持 (Half-Close)**：  
   连接封装结构体实现 `CloseWrite() error`，保障 TCP FIN 报文的正确单向传递。

---

## 5. 分步实施操作指南 (Step-by-Step Implementation)

### 阶段 1: Direct 与基础清理

1. **废弃 `softwindDirect`**：  
   移除 `outbound.go` 中对 `softwindDirect.InitDirectDialers("")` 的调用。
2. **实现平台级 Direct Dialer (`pkg/forwarder/dialer/direct`)**：
   - 使用 Go 标准 `net.Dialer`。
   - 在 Linux 平台上通过 `Control` 函数支持 `SO_MARK` 与 `SO_BINDTODEVICE`（通过 `golang.org/x/sys/unix` 原生调用，无第三方大包依赖）。

### 阶段 2: 原生 SOCKS5 出站驱动重写

1. **目标**：取代 `daeuniverse/outbound/protocol/socks5`。
2. **实现要素**：
   - 支持 SOCKS5 用户名/密码认证（RFC 1929）与免密认证（RFC 1928）。
   - **TCP CONNECT**：标准握手流程，支持 IPv4 / Domain / IPv6 目标地址编码。
   - **UDP Associate**：在 `network == "udp"` 时，发起 UDP Associate 请求，获取 SOCKS5 代理中继地址，返回带有 SOCKS5 UDP 头部的 `net.Conn`（实现 `FakeNetConn`）。
   - 代码规模：约 150 行标准 Go 代码即可完整覆盖。

### 阶段 3: 原生 Shadowsocks 与 Trojan 出站驱动重写

1. **Shadowsocks 实现**：
   - 依赖轻量成熟的 `golang.org/x/crypto/chacha20poly1305` 与 Go 自带的 `crypto/aes` / `crypto/cipher`。
   - 仅支持安全的现代化 AEAD 算法（`AEAD_AES_128_GCM`、`AEAD_AES_256_GCM`、`AEAD_CHACHA20_POLY1305`）。
   - 握手逻辑：生成客户端 Salt，派生子密钥，对目标地址（SOCKS5 格式地址）及首个数据块进行加密传输。
2. **Trojan 实现**：
   - Trojan 协议结构极其纯粹：`crypto/tls.Dial` 建立安全连接 -> 发送 56 字节的 `Hex(SHA224(password))` -> CRLF -> SOCKS5 目标地址请求 -> CRLF。
   - 代码量仅需约 80 行，且天然享有 Go 标准库 TLS 1.3 的最高性能与安全性。

### 阶段 4: TUIC 决策与分流策略

* **现状分析**：TUIC 协议在实际部署中占比极低，且当前拉入了私有维护的 `daeuniverse/quic-go`。
* **处置策略**：
  - **选项 1 (强烈推荐)**：在转发节点中将 TUIC 标记为废弃（Deprecated）。如用户确实需要高性能 UDP 代理，引导使用项目自带的原生 QUIC 隧道。
  - **选项 2**：若必须保留，迁移至标准 `github.com/quic-go/quic-go` 上的精简版 TUIC v5 客户端实现。

### 阶段 5: 依赖清理与编译瘦身

1. **移除导入**：从 `pkg/forwarder/outbound.go` 和 `pkg/forwarder/proxy_context.go` 中删除全部 `daeuniverse/` 导入。
2. **清理 go.mod**：
   ```bash
   go mod tidy
   ```
   以下依赖将被彻底自动移除：
   - `github.com/daeuniverse/outbound`
   - `github.com/daeuniverse/quic-go`
   - `github.com/dgryski/go-camellia`
   - `github.com/dgryski/go-idea`
   - `github.com/dgryski/go-rc2`
   - `github.com/mzz2017/disk-bloom`
   - `github.com/refraction-networking/utls`
   - `github.com/awnumar/memguard`
3. **重新编译验证体积**：
   ```bash
   go build -ldflags="-s -w" -o ./bin/nyanpass-node ./cmd/node
   ```

---

## 6. 质量保证与验证矩阵

在替换过程中，必须通过以下四层严密的测试矩阵，确保 100% 平滑过渡：

```
┌─────────────────────────────────────────────────────────────┐
│ 1. 单元与契约测试 (pkg/forwarder/outbound_test.go)          │
│    - TestOutboundCONNECTEagerBufferedAndIndependentLifetime │
│    - TestOutboundHandshakesRespectCancellation              │
│    - TestOutboundHTTPSVerifiesCertificate                   │
│    - TestOutboundInvalidAndUnsupportedNeverExposeCredentials│
├─────────────────────────────────────────────────────────────┤
│ 2. Agent 策略同步测试 (outbound_policy_test.go)             │
│    - 验证动态下发直连、HTTP、SOCKS5 策略时的原子热切换       │
│    - 验证坏配置下发时的 Fail-Closed 机制与资源回收          │
├─────────────────────────────────────────────────────────────┤
│ 3. 端到端协议穿透测试 (End-to-End Test)                     │
│    - 本地启动轻量级 mock 服务 (SOCKS5/SS/Trojan Server)     │
│    - 模拟客户端经由 Node Agent 转发流量并验证数据一致性     │
├─────────────────────────────────────────────────────────────┤
│ 4. 长时间并发与 Socket 防泄漏测试 (Leak Detection)          │
│    - 并发发起 10,000 次连接，其中 50% 故意设置极短 Timeout  │
│    - 检查 lsof / netstat，确认无 CLOSE_WAIT / 僵尸套接字    │
└─────────────────────────────────────────────────────────────┘
```

---

## 7. 预期收益总结

1. **架构纯粹性**：彻底解开对第三方庞大代理仓库的隐式耦合，所有网络行为透明可见。
2. **二进制极致瘦身**：剔除数十个间接废弃依赖，编译产物预计减少 **8 ~ 12 MB**，对嵌入式或小内存 VPS 节点极大友好。
3. **Go 工具链与标准库升级无阻碍**：摆脱 `quic-go` fork 版本的版本锁定限制，未来可自由无缝升级至最新 Go 运行时与官方 QUIC 协议库。
4. **零业务破坏**：保持统一对外抽象，整个 Master 与 Node 控制转发网络不受任何影响。
