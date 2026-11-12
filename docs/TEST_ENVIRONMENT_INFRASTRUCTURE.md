# 内网测试环境服务器与节点拓扑基础设施文档

本文档详细记录了 **Nyanpass (开源自研复刻版)** 完整内网测试验证环境的物理/虚拟机器列表、登录凭据、各节点承担职能、系统服务配置、网络端口与核心测试链路拓扑。

---

## 🌐 1. 网络架构与数据流拓扑

测试环境采用典型的分布式中转与隧道调度拓扑，由 1 台主控宿主机与 4 台专业职能虚拟机组成，涵盖 **终端客户发压端 -> 入口中转节点 -> 隧道中继 -> 出口落地节点 -> 目标后端服务** 全链路：

```mermaid
flowchart LR
    subgraph Client ["发压客户端机 (VM4)"]
        VM4["192.168.0.247<br/>iperf3 / wrk / curl"]
    end

    subgraph Master ["主控中枢 (Master Host)"]
        M194["192.168.0.194<br/>Docker: nyanpass-master<br/>Web: 18888 | DB: data.db"]
    end

    subgraph Ingress ["入口中转机 (VM1)"]
        VM1["192.168.0.235<br/>nyanpass-node (Inbound)<br/>Token: <NYANPASS_REVIEW_NODE_TOKEN_1><br/>监听: 19001-19030"]
    end

    subgraph Egress ["出口落地机 (VM2)"]
        VM2["192.168.0.206<br/>nyanpass-node (Outbound)<br/>Token: <NYANPASS_REVIEW_NODE_TOKEN_2><br/>监听: 28888 隧道端口"]
    end

    subgraph Target ["目标服务端 (VM3)"]
        VM3["192.168.0.107<br/>iperf3: 5201 (吞吐基准)<br/>Nginx: 80/8080/8081/8082"]
    end

    %% 控制面信道
    VM1 -.->|"WS 控制信道<br/>:18888"| M194
    VM2 -.->|"WS 控制信道<br/>:18888"| M194

    %% 数据面转发链路
    VM4 ==>|"① 发起业务流量<br/>(TCP/UDP)"| VM1
    VM1 ==>|"② 跨主机加密隧道<br/>(QUIC / TLS_Simple / WS / HTTP)"| VM2
    VM2 ==>|"③ 落地直连转发"| VM3
    VM1 -.->|"单端直接转发"| VM3
```

---

## 🖥️ 2. 机器清单与凭据详情 (Server Inventory)

| 主机标识 | 局域网 IP | 承担职能 | 系统版本 / 内核 | 硬件规格 (CPU / 内存) | SSH 端口 | SSH 用户 | SSH 登录密码 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **Master Host** | `192.168.0.194` | **主控调度中心** / Web 管理后台 / 探针看板 / 数据持久化 | Debian GNU/Linux 13 (trixie)<br/>`6.12.43+deb13-amd64` | Intel i3-7100 @ 3.90GHz (2 核)<br/>3.8 GiB RAM | `22` | `root` | `<NYANPASS_MASTER_SSH_PASSWORD>` |
| **VM1** | `192.168.0.235` | **入口中转节点** (Inbound Node) | Debian GNU/Linux 12 (bookworm)<br/>`6.1.0-34-amd64` | Intel i5-14600K 虚拟化 (4 核)<br/>3.8 GiB RAM | `22` | `root` | `<NYANPASS_REVIEW_SSH_PASSWORD>` |
| **VM2** | `192.168.0.206` | **出口落地节点** (Outbound Node) | Debian GNU/Linux 12 (bookworm)<br/>`6.1.0-34-amd64` | Intel i5-14600K 虚拟化 (4 核)<br/>3.8 GiB RAM | `22` | `root` | `<NYANPASS_REVIEW_SSH_PASSWORD>` |
| **VM3** | `192.168.0.107` | **目标后端服务机** (Target Echo / Web / iperf3) | Debian GNU/Linux 12 (bookworm)<br/>`6.1.0-34-amd64` | Intel i5-14600K 虚拟化 (4 核)<br/>3.8 GiB RAM | `22` | `root` | `<NYANPASS_REVIEW_SSH_PASSWORD>` |
| **VM4** | `192.168.0.247` | **发压客户端机** (Benchmark Client / Tester) | Debian GNU/Linux 12 (bookworm)<br/>`6.1.0-34-amd64` | Intel i5-14600K 虚拟化 (4 核)<br/>3.8 GiB RAM | `22` | `root` | `<NYANPASS_REVIEW_SSH_PASSWORD>` |

---

## ⚙️ 3. 各机器职能与运行服务配置

### 3.1 Master Host (`192.168.0.194`)
- **职能定义**：中央控制面、系统配置、用户与账单体系、节点调度。
- **服务载体**：Docker 容器（容器名：`nyanpass-master`）。
- **工作目录**：`/opt/nyanpass`（数据目录映射挂载：`/opt/nyanpass/data` -> 容器内 `/app/data`）。
- **数据库路径**：`/opt/nyanpass/data/data.db` (SQLite3)。
- **核心端口**：
  - `18888/tcp`: Web SPA 管理控制台、RESTful API、WebSocket 节点连接信道。
  - `22/tcp`: 系统 SSH 远程维护端口。
- **Web 管理控制台凭据**：
  - 访问地址：`http://192.168.0.194:18888`
  - 超级管理员用户名：`admin`
  - 超级管理员密码：`<NYANPASS_REVIEW_ADMIN_PASSWORD>`
- **公共探针看板**：
  - 免登录实时系统探针：`http://192.168.0.194:18888/tz.html`
  - 现代化探针大屏：`http://192.168.0.194:18888/tz2.html`
  - Looking Glass 测速与路由追踪：`http://192.168.0.194:18888/#/looking_glass`

---

### 3.2 VM1 - 入口中转节点 (`192.168.0.235`)
- **职能定义**：中转前端入口，负责接收来自客户端发起的高并发 TCP/UDP 连接，完成流限速、IP 计数和并发限制，并通过多协议隧道分发至出口节点。
- **系统服务**：`systemd` 服务 `nyanpass-node.service`
  ```ini
  [Unit]
  Description=Nyanpass Node Agent
  After=network.target

  [Service]
  Type=simple
  LimitNOFILE=1048576
  LimitNPROC=512000
  ExecStart=/opt/nyanpass/node -t <NYANPASS_REVIEW_NODE_TOKEN_1> -u http://192.168.0.194:18888
  Restart=always
  RestartSec=5
  StandardOutput=append:/opt/nyanpass/node.log
  StandardError=append:/opt/nyanpass/node.log

  [Install]
  WantedBy=multi-user.target
  ```
- **设备组归属**：设备组 ID `10`（名称：`VM1-入口中转节点`，类型：`in`）。
- **对接 Token**：`<NYANPASS_REVIEW_NODE_TOKEN_1>`。
- **当前业务监听端口范围**：`19001` ~ `19030`（根据主控下发的转发规则动态打开与回收）。

---

### 3.3 VM2 - 出口落地节点 (`192.168.0.206`)
- **职能定义**：中转后端落地，负责监听多路复用隧道长连接（QUIC / TLS_Simple / WS / HTTP），接收来自入口节点的内层数据流，解封装后代理访问最终目标。
- **系统服务**：`systemd` 服务 `nyanpass-node.service`
  ```ini
  [Unit]
  Description=Nyanpass Outbound Node Agent
  After=network.target

  [Service]
  Type=simple
  LimitNOFILE=1048576
  LimitNPROC=512000
  ExecStart=/usr/local/bin/nyanpass-node -t <NYANPASS_REVIEW_NODE_TOKEN_2> -u http://192.168.0.194:18888 -o -ws-port 28888
  Restart=always
  RestartSec=5

  [Install]
  WantedBy=multi-user.target
  ```
- **设备组归属**：设备组 ID `20`（名称：`VM2-出口落地节点`，类型：`out`）。
- **对接 Token**：`<NYANPASS_REVIEW_NODE_TOKEN_2>`。
- **隧道监听端口**：`28888/tcp`（多路复用隧道接收端口）。

---

### 3.4 VM3 - 目标后端服务机 (`192.168.0.107`)
- **职能定义**：模拟生产环境的目标应用集群，提供基准性能压测服务端与各类 HTTP/TCP/UDP 服务。
- **常驻测试服务**：
  1. **iperf3 Server**（网络吞吐与丢包压测）：
     - 启动命令：`iperf3 -s -D`
     - 监听端口：`5201/tcp`, `5201/udp`
  2. **Nginx Web Server**（Web 负载、轮询与 PROXY Protocol 真实 IP 校验）：
     - 端口 `80` / `8080`：基准 HTTP 响应与长连接保持。
     - 端口 `8081` / `8082`：配置为多后端轮询容灾服务（Failover / Round-Robin）。
- **备用配置**：同时在 Master 注册为备用容灾落地组（Group ID `30`，Token: `<NYANPASS_REVIEW_BACKUP_TOKEN>`）。

---

### 3.5 VM4 - 发压客户端机 (`192.168.0.247`)
- **职能定义**：模拟公网外部终端用户，与服务器完全隔离，执行自动化端到端压测脚本与吞吐验证。
- **常用压测命令集**：
  - **TCP 吞吐压测**：
    ```bash
    iperf3 -c 192.168.0.235 -p 19002 -t 10 -P 4
    ```
  - **UDP 丢包与吞吐压测**：
    ```bash
    iperf3 -u -c 192.168.0.235 -p 19002 -b 300M -t 10
    ```
  - **高并发 HTTP 压力浸润**：
    ```bash
    wrk -t 4 -c 500 -d 20s http://192.168.0.235:19005/
    ```
  - **弱网仿真注入 (通过 TC 模拟丢包/延迟)**：
    ```bash
    # 模拟 1% 丢包
    tc qdisc add dev eth0 root netem loss 1%
    # 清理弱网规则
    tc qdisc del dev eth0 root
    ```

---

## 🔀 4. 预置核心转发测试链路 (Active Forwarding Rules)

| 规则 ID | 监听端口 (VM1) | 隧道协议 | 入口组 -> 出口组 | 目标终点 (VM3) | 验证重点 / 性能特性 |
| :---: | :---: | :---: | :---: | :---: | :--- |
| **#101** | `19001` | 单端直连 | VM1(In) -> 直连 | `192.168.0.107:5201` | 单端端口转发吞吐性能基准 |
| **#102** | `19002` | **QUIC 隧道** | VM1(In) -> VM2(Out) | `192.168.0.107:5201` | 基于 UDP Datagram 与 Stream 的全链路高性能隧道 |
| **#103** | `19003` | QUIC 隧道 | VM1(In) -> VM2(Out) | `192.168.0.107:5201` | 令牌桶带宽限速：**50 Mbps** 精确整形 |
| **#104** | `19004` | QUIC 隧道 | VM1(In) -> VM2(Out) | `192.168.0.107:5201` | 令牌桶带宽限速：**200 Mbps** 精确整形 |
| **#105** | `19005` | QUIC 隧道 | VM1(In) -> VM2(Out) | `192.168.0.107:8080` | 高并发 HTTP 浸润压测与连接复用 |
| **#106** | `19006` | QUIC 隧道 | VM1(In) -> VM2(Out) | `192.168.0.107:8080` | 最大并发连接数硬限制：**100 连接** |
| **#107** | `19007` | QUIC 隧道 | VM1(In) -> VM2(Out) | `192.168.0.107:8080` | 单用户独立来源 IP 数量硬限制：**2 个 IP** |
| **#108** | `19008` | QUIC 隧道 | VM1(In) -> VM2(Out) | `8081` / `8082` | 双后端服务负载均衡与故障轮询（Failover） |
| **#109** | `19009` | **TLS_Simple** | VM1(In) -> VM2(Out) | `192.168.0.107:5201` | 轻量化 TLS 传输层双向加密隧道 |
| **#110** | `19010` | **HTTP 隧道** | VM1(In) -> VM2(Out) | `192.168.0.107:5201` | 基于 HTTP/1.1 Upgrade 的明文隧道 |
| **#111** | `19011` | 单端双协议 | VM1(In) -> 直连 | `192.168.0.107:5201` | TCP 与 UDP 分段锁高并发无死锁吞吐验证 |
| **#112** | `19012` | **WS 隧道** | VM1(In) -> VM2(Out) | `192.168.0.107:5201` | WebSocket 二进制流多路复用隧道 |
| **#122** | `19030` | 多跳链式 | VM1 -> VM2 -> VM3 | `192.168.0.107:8081` | 复杂跨多节点链式逐跳转发 |

---

## 🛠️ 5. 运维常用脚本与快速连接工具

1. **远程主机免密/脚本化执行**：
   - 根目录下 [`scripts/remote.js`](file:///d:/nyanpass/scripts/remote.js) 封装了 SSH2 连接池，可通过 Node 直接向 `192.168.0.194` 执行 Shell。
   - `scripts/scratch/vm_helper.js` 封装了对各子 VM (`192.168.0.235`, `206`, `107`, `247`) 的便捷执行函数 `execVM(ip, cmd)`。

2. **节点状态巡检**：
   ```bash
   node -e "require('./scripts/scratch/check_nodes_status.js')"
   ```

3. **全链路回归验收**：
   ```bash
   node scripts/tests/verify_all_modules.js
   ```


## 2026-10-28 P01虚拟网卡变更记录

用户批准后，在原四台VM内将E1000逐台切换为VMXNET3，顺序VM4→VM2→VM1→VM3；未新建环境。按MAC保留原IP、ens32、MTU1500与连接网络，CPU/内存/磁盘、内核、项目二进制及iperf3 3.12保持。自有/etc/systemd/network/10-review-p01-labnic.link固定原网卡名。

宿主VMX备份位于各原VM目录的review-backups/P01-vmxnet3-时间戳，客户机网络备份位于/opt/nyanpass/review-backups/P01-vmxnet3/时间戳，权限受限。VM3原/usr/bin/iperf3 -s -D在重启后按原参数恢复。迁移与逐台验收、备份对应关系、回滚及限制见[P01网卡停滞记录](P01_E1000_TX_HANG_INCIDENT.md)。

VM4重启前e1000反复TX hang是测试环境事件，不能当作已定位的隧道瓶颈。旧E1000结果保持历史档案，新性能矩阵需在统一VMXNET3条件下重做并逐次检查NIC事件。短验收通过不替代P02小时级长稳。

## 测试环境凭据

凭据位置以 `<环境变量名>` 标记。运行旧版实验室脚本前，在本地副本填写测试环境值，或使用脚本支持的环境变量。
