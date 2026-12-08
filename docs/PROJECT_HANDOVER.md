# HyperRelay 项目交接手册

> 更新日期：2026-11-27；仓库：`D:\nyanpass`
> 当前基线：分支 `master`，最近提交 `ebd30d3`（后端、前端和验收工具更新）；前一提交 `be5693f`（测试说明与流量统计复测文档）。

本文供新接手的开发、测试和运维同事快速建立上下文。它不替代代码、配置示例、验收记录和环境运维文档；遇到描述不一致时，以当前代码和本轮验收证据为准。

## 1. 接手前先做的事

1. 获取仓库后检查 `git status`、当前分支和提交号，确认目标发布版本，而不是直接部署 `master` 最新代码。
2. 通读本手册的部署边界和“未完成与已知限制”一节，再阅读目录、测试和验收说明。
3. 申请独立的代码托管、Linux 测试机、数据库、签名密钥和发布权限。不要从代码或聊天记录复制密钥作为长期凭据。
4. 先在隔离 Linux 实例构建和验收；共享测试面板及其数据库不是清库、破坏性测试或验收新功能的隔离环境。
5. 部署前记录 Git SHA、构建产物 SHA-256、数据库备份位置和回退方案；部署后确认运行进程实际使用的版本及静态资源版本。

## 2. 项目简介

HyperRelay 是一套由 Master 控制面和 Node 数据面组成的流量中转系统。Master 提供 Web 控制台、REST API、用户与套餐管理、设备组和转发规则配置、订单与流量账本、节点探针及远程维护控制。Node 连接 Master，接收授权计划并实际监听和转发 TCP/UDP 流量。节点间通过配置的隧道承载复用业务流。

系统包含 Go 后端、新版 React/TypeScript 控制台、旧版静态页面和探针页面、Linux 安装与发布脚本、自动化测试、协议实现及历史测试证据。系统尚未正式上线；本文档涉及的 `192.168.0.194` 和 VM1～VM4 均为测试环境。

## 3. 架构与边界

```mermaid
flowchart LR
    Browser[浏览器 / 新版或旧版控制台] -->|HTTP API / WebSocket| Master[Master 控制面]
    Master --> DB[(SQLite 或配置的数据库)]
    Master <--> |控制信道：心跳、遥测、计划、任务| In[Node 入口]
    Master <--> |控制信道| Out[Node 出口]
    Client[用户流量] --> In
    In -->|TCP/UDP 转发| Tunnel[QUIC / TLS / WebSocket / HTTP 隧道]
    Tunnel --> Out --> Target[最终目标服务]
```

职责边界：

| 部分 | 主要职责 | 主要代码位置 |
| --- | --- | --- |
| Master 启动与配置 | 加载配置、数据库迁移、管理员初始化、后台任务、HTTP/TLS 服务 | `cmd/master/`、`internal/master/config/` |
| Master API 与业务 | 登录鉴权、用户/套餐/订单/设备组/规则/推送/统计接口和业务编排 | `internal/master/api/`、`internal/master/service/`、`internal/master/middleware/` |
| 持久化与数据模型 | GORM 模型、数据库连接和迁移、业务数据 | `internal/master/model/` |
| 控制协议与路由计划 | Master 和 Node 间消息、规则和策略计划的编码与校验 | `pkg/protocol/`、`internal/master/service/plan_*.go`、`internal/node/agent/` |
| Node Agent | Master 长连接、心跳与遥测、计划应用、终端和签名更新任务 | `cmd/node/`、`internal/node/agent/` |
| 网络转发 | TCP/UDP 监听、转发引擎、限速、会话与资源预算、隧道实现 | `pkg/forwarder/`、`pkg/tunnel/`、`pkg/relay/`、`pkg/resource/`、`pkg/pool/` |
| 新版控制台 | React 页面、路由、API 客户端、组件和样式 | `frontend/src/` |
| 静态资源 | 旧版控制台、终端、探针、下载和新版构建输出 | `public/`，新版部署目标为 `public/console/` |
| 验收与运维 | Linux 回归、页面功能验收、部署和性能证据 | `frontend/tests/`、`scripts/tests/`、`release/scripts/`、`docs/` |

### 版本与工具要求

- Go 版本以 `go.mod` 的 `go` 行和当前工具链为准；当前模块声明 Go `1.26.11`。仓库旧版 `README.md` 的“Go 1.22+”不是当前精确版本要求。
- 前端要求见 `frontend/package.json`：Node.js `^20.19.0 || >=22.12.0`，依赖由 `frontend/package-lock.json` 锁定。
- 测试浏览器和 Linux 端到端工具要求见 `docs/TESTING_DOCUMENTATION_GUIDE.md` 和对应测试脚本；完整验收需要 Linux、Chromium/Selenium、真实 Linux Node 或受控夹具。
- Docker 构建的前端阶段使用 Node 22，运行镜像以 Redis Alpine 为基础，但容器入口运行的是 Master，并不启动 Redis 服务；Master 和 Node 是预先构建的 Linux 二进制。若配置启用 Redis，需单独提供 Redis 服务。

## 4. 目录导航

| 路径 | 内容与用途 |
| --- | --- |
| `cmd/master/`、`cmd/node/` | 两个程序入口。Master 参数含 `-config`、`-version`、`-admin-pass`；Node 使用 `-t`、`-u`、`-o`、`-ws-port` 等参数。 |
| `internal/master/` | 只供 Master 内部使用的 API、服务、配置、模型、路由和 GeoIP 能力。 |
| `internal/node/agent/` | Node 控制信道、计划执行、终端会话、远程更新和遥测。 |
| `pkg/` | 可复用的转发、隧道、协议、缓存、诊断和资源控制组件。 |
| `frontend/` | 新版 SPA 源码、依赖锁定文件、构建配置和 Linux 浏览器测试。 |
| `public/` | Master 提供的旧版静态资源、探针、终端及新版面板发布目录。`public/console/` 是构建输出，不直接编辑。 |
| `release/docker/` | Dockerfile、Compose 和容器配置示例。 |
| `release/scripts/` | Master/Node 构建、离线安装包制作、远程发布脚本。 |
| `scripts/tests/full_system_suite/` | 18 个站点级业务回归编排与 Linux 隔离执行入口。 |
| `frontend/tests/` | 新版浏览器回归、19 页功能补验、夹具、专项脚本和结果说明。 |
| `docs/` | 架构、功能基线、测试手册、测试环境、验收与性能记录。 |
| `third_party/` | 有本地补丁的上游代码；查阅其中 `UPSTREAM.md` 和本地变更记录后再升级。 |
| `upstream_original/`、`node-rs/` | 原始参考归档或独立组件；不是常规 Master/Node 构建入口。涉及发布内容前先确认许可和用途。 |

完整目录说明见 [`DIRECTORY_STRUCTURE.md`](DIRECTORY_STRUCTURE.md)。

## 5. 本地开发与构建

### 5.1 Master 和 Node

在仓库根目录执行。Linux amd64 发布二进制示例：

```bash
mkdir -p release/bin
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o release/bin/master_linux ./cmd/master
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o release/bin/node_linux ./cmd/node
```

本机开发构建可以直接执行 `go build ./cmd/master` 或 `go build ./cmd/node`。执行 `./master -version`、`./node -version` 查看程序内部版本标记；发布审计仍应以 Git SHA 和二进制 SHA-256 为准，版本字符串可能没有随提交自动变化。

### 5.2 新版控制台

```bash
npm --prefix frontend ci
npm --prefix frontend run typecheck
npm --prefix frontend run build
mkdir -p public/console
cp -a frontend/dist/. public/console/
```

本地开发：先启动 Master，再运行 `npm --prefix frontend run dev`。Vite 的 `/api` 代理指向 `127.0.0.1:18888`。查看 `frontend/vite.config.js` 和 `frontend/README.md` 获取当前代理及浏览器要求。

`frontend/package.json` 中的 `test:browser` 是浏览器回归入口；隔离 Linux 的完整脚本为：

```bash
bash frontend/tests/run-linux.sh
```

新版控制台是 `frontend/` 的独立工程；Master 的 `html-path` 必须能访问 `console/` 子目录。发布时要一并发布 HTML 和其哈希命名的 JS/CSS 资源，避免入口 HTML 指向不存在的旧资源。

### 5.3 本地运行与初始化

复制 `config.example.yml` 到私有配置路径，修改数据库、监听地址、静态资源目录、TLS 和代理信任配置。示例：

```bash
ADMIN=admin ADMIN_PASS='从密钥管理器提供的初始化密码' ./master -config ./config.yml
```

Master 启动时会自动迁移模型并初始化默认数据；只有在数据库为空或指定初始化目的时才设置 `ADMIN`、`ADMIN_PASS`。`MIGRATE=1` 会在数据库初始化和迁移后退出，可用于受控初始化，不要把它当成在线升级命令。已有管理员密码通过 `-admin-pass` 显式重置。不要把密码写进命令历史、脚本、测试报告或 Git。

Node 接入示例：

```bash
./node -t '<设备组 Token>' -u 'https://master.example.invalid'
# 出口节点示例
./node -t '<出口设备组 Token>' -u 'https://master.example.invalid' -o -ws-port 28888
```

Node 的可选参数和资源上限在 `cmd/node/main.go` 中。远程终端、Node 远程更新需在目标 Node 显式启用对应能力；更新还需要发行签名公钥及受信任的 HTTPS 控制连接。详见 [`frontend/README.md`](../frontend/README.md)。不要为了方便在不可信网络上启用明文控制信道；`--trust-private-network` 是显式信任开关，应限于确有保护的私网。

## 6. 配置、数据与安全

### Master 配置

- 以 `config.example.yml` 和 `release/docker/config.example.yml` 为示例。常见项包括 `database-path`、`listen`、`listen-network`、`html-path`、`tls-cert`、`tls-key`、`trusted-proxies`、`allow-origins` 和可选 Redis 配置。
- `trusted-proxies` 只列出自己管理的反向代理；若没有受信任代理，保持空列表，避免伪造转发头改变客户端 IP。
- 容器 Compose 只将 `18888` 发布到宿主机回环地址，预期由同机 HTTPS 反向代理对外提供服务。若改变绑定范围，必须同时检查防火墙、TLS 和管理入口访问控制。
- 配置中数据库连接串、Redis 密码、TLS 私钥、管理员密码、Bot Token 和签名私钥都属于秘密。生产值使用受限权限的外部配置或 Secret 管理，不提交到 Git。

### 数据库与备份

- SQLite 示例路径为 `sqlite3://data.db`；Docker 配置使用容器内 `/app/data/data.db`，数据卷映射到 `release/docker/data/`。
- 备份应与数据库类型和运行状态匹配。SQLite 优先使用 SQLite Online Backup API/`sqlite3 .backup`；如果只能复制文件，先停止写入服务并确认 WAL 检查点完成，再保留必要的数据库文件。不要只复制正在写入的 `.db` 而遗漏 WAL 状态。
- 恢复前先复制现状，记录目标文件、服务和数据库完整性；恢复后运行 `PRAGMA quick_check`，再核对关键表和业务计数。
- 清空/重置数据库只能对已确认的隔离测试库进行。共享测试面板 `192.168.0.194:18888` 的库承载测试数据，不可默认视为空库。

### 凭据处理

`docs/TEST_ENVIRONMENT_INFRASTRUCTURE.md` 是内部拓扑说明，含测试环境敏感登录信息；仓库早期运维脚本也存在历史凭据处理方式。交接时通过安全渠道发放新凭据，并在对外分享或公开仓库前审查该文档及远程脚本、轮换已暴露凭据。不要把该文档的密码复制到本手册或报告。

## 7. Docker 部署与升级

当前 Compose 文件：`release/docker/docker-compose.yml`。Dockerfile 在构建阶段使用 `npm ci` 构建前端，因此需要可用的 npm 镜像/网络；运行镜像使用 `release/bin/master_linux` 和 `release/bin/node_linux`，构建镜像前需先生成这两个文件。

```bash
docker compose -f release/docker/docker-compose.yml build
docker compose -f release/docker/docker-compose.yml up -d
docker compose -f release/docker/docker-compose.yml logs -f hyperrelay
```

Compose 通过 `HYPERRELAY_CONFIG` 指定配置文件、通过 `ADMIN`/`ADMIN_PASS` 设置首次初始化管理员，端口默认只映射到 `127.0.0.1:18888`。数据卷在 Compose 项目目录的 `data/`。首次上线前确认 config 文件路径、监听范围、持久化卷、TLS 终止位置和备份策略。

升级前：

1. 记录当前 Git SHA、镜像 digest、Master/Node SHA-256、静态资源文件名和数据库完整性。
2. 备份数据库、Master 配置、签名公钥/证书引用、当前镜像和旧二进制；确认回滚镜像及数据迁移兼容性。
3. 在隔离实例构建并验收完全相同的 Git SHA。不要把“本地源码通过”视为远程部署已验证。
4. 升级 Master 前确认模型迁移和新旧 Node 控制协议的兼容性；按需要分批更新 Node。远程 Node 更新必须验证发行签名、SHA-256 和新进程回连结果。
5. 发布后检查健康接口、登录、静态资源加载、在线节点、控制计划、流量记账和日志；保留发布记录与回退依据。

恢复版本时同时匹配 Master、前端资源和 Node 兼容版本。仅回滚二进制不能自动回滚数据库迁移；需要根据迁移兼容性单独决定是否恢复备份。

## 8. 测试与验收流程

测试权威导航是 [`TESTING_DOCUMENTATION_GUIDE.md`](TESTING_DOCUMENTATION_GUIDE.md)。关键资料：

| 文档 | 作用 |
| --- | --- |
| [`LEGACY_FRONTEND_FUNCTIONAL_SPEC.md`](LEGACY_FRONTEND_FUNCTIONAL_SPEC.md) | 19 个菜单页面的功能字段、操作和上下游关系基线。 |
| [`LEGACY_FRONTEND_TEST_COVERAGE.md`](LEGACY_FRONTEND_TEST_COVERAGE.md) | 功能编号到自动化脚本、测试函数和前置夹具的映射。 |
| [`LEGACY_FRONTEND_ACCEPTANCE.md`](LEGACY_FRONTEND_ACCEPTANCE.md) | 逐功能验收条件、逐项结果、修复复测和发布记录。 |
| [`NEW_FRONTEND_FUNCTION_PARITY_AUDIT.md`](NEW_FRONTEND_FUNCTION_PARITY_AUDIT.md) | 新版前端与旧功能基线的差异审查。 |
| [`frontend/tests/RESULTS.md`](../frontend/tests/RESULTS.md) | 新版页面及功能测试历史摘要。 |

必须区分两套数量：旧功能基线定义 **19 个菜单页面**；`scripts/tests/full_system_suite/` 的 **18 个 Station** 是自动化业务场站。Station 数量不等于页面数，也不等于逐项验收数。

### Linux 常用测试入口

```bash
# 审核 19 页与测试脚本覆盖映射（静态结构检查，不执行业务）
python3 frontend/tests/legacy_suite.py audit

# 18 个隔离 Master/SQLite 站点的业务回归
bash scripts/tests/full_system_suite/run-linux.sh

# 新版浏览器回归，脚本创建临时 Master/SQLite 并清理
bash frontend/tests/run-linux.sh

# 有专项夹具时，按测试指南执行完整编排
node scripts/tests/full_system_suite/run_all_stations.js --legacy \
  --fixtures /opt/hyperrelay/test-fixtures.json \
  --output /opt/hyperrelay/results/run-$(date +%Y%m%d-%H%M%S)
```

完整编排需要每次指定不存在的新输出目录和已标记隔离的测试夹具。失败、跳过、缺少证据或未完成项目都不能记为通过。真实 ePay 收单和真实 Telegram 外部投递沿用此前明确的第三方豁免；受控收银台、签名回调、受控 Bot、Master 写库及内部收件逻辑仍需依照对应手册验收。

页面级测试涉及写数据、创建订单、改系统设置或控制真实 Node；不要在生产数据上运行。所有清库、端口冲突、Node 断线、签名安装、流量耗尽、续费换套餐等用例必须使用隔离 Linux 环境。测试结束后核对账本和数据库、服务进程、端口、临时密钥与测试数据清理状态。

## 9. 当前 Linux 测试环境

环境拓扑与服务说明见 [`TEST_ENVIRONMENT_INFRASTRUCTURE.md`](TEST_ENVIRONMENT_INFRASTRUCTURE.md)。当前记录的测试路径为：

| 地址 | 角色 | 说明 |
| --- | --- | --- |
| `192.168.0.194:18888` | Master 测试面板 | Docker 容器；SQLite 数据持久化。共享测试服务，不是隔离测试库。 |
| `192.168.0.235`（VM1） | 入口 Node | 用户连接进入，再按计划单端转发或送入隧道。 |
| `192.168.0.206`（VM2） | 出口 Node | 接收隧道业务流并访问目标。 |
| `192.168.0.107`（VM3） | 目标/回显服务 | HTTP、iperf3 和受控回显测试目标。 |
| `192.168.0.247`（VM4） | Linux 浏览器/发压端 | Chromium、业务验收与网络压测客户端。 |

网络与角色仅在获准的内部测试环境使用。实际账号、SSH 凭据和服务密钥必须通过公司批准的安全渠道取得。

**2026-11-27 VM1 磁盘状态记录：**根分区从接近满盘清理到约 31% 使用率、约 13 GiB 可用。清理范围是 `/opt/nyanpass/review-tests/` 内 614 个可重建的 Go 测试二进制和 `node.next` 构建文件，共释放约 12.1 GiB；测试日志、JSON/trace 证据、正式 Node 和 `/opt/nyanpass/review-backups/` 均保留。清理前 `nyanpass-node` 服务已停止，本次没有更改服务状态。交接同事应先核实服务和磁盘实时状态，不要把这条快照当作当前实时值。

## 10. 当前测试、发布与性能结论的边界

- `LEGACY_FRONTEND_ACCEPTANCE.md` 记录了 2026-11-27 清库后全量复验和 194 测试实例发布结果。该记录是那一轮具体构建的证据，不自动证明后续任意提交都通过。
- 性能矩阵见 [`LINUX_TRANSPORT_PERFORMANCE_2026-11-25.md`](LINUX_TRANSPORT_PERFORMANCE_2026-11-25.md)。它记录当时构建、虚拟机拓扑和采样口径，不是当前 `ebd30d3` 的性能承诺或生产容量保证。比较不同版本需保持相同节点、网卡、目标速率、流数、协议、持续时间和 CPU 口径。
- 高性能重构主计划中 RF10 峰值/容量/故障长稳和退役审阅仍有明确未完成项；其他性能计划也保留若干暂缓项。详细状态见 [`FORWARDING_HIGH_PERFORMANCE_RELIABILITY_REFACTOR_PLAN.md`](FORWARDING_HIGH_PERFORMANCE_RELIABILITY_REFACTOR_PLAN.md)、RF10 进度表和各阶段结果。不要将已通过的阶段项外推为完整峰值、容量或长期稳定性验收。
- 真实 ePay 商户收单、真实 Telegram 外部投递按约定豁免。要将这些标记为实测，需要单独配置专用沙箱/测试账号并生成新的证据。
- 部署到共享测试面板的记录与最新 Git 提交不一定同 SHA。每次发布都需重新比对本机提交、发布二进制和远程运行文件的 SHA-256。
- 远程终端以 Node 服务系统账号运行；要启用需在目标 Node 显式配置能力并检查权限。远程更新依赖签名密钥、下载文件和回连确认。生产启用前需由负责运维的同事审查权限、密钥轮换、审计留存、失败回滚和更新窗口。

## 11. 流量统计与账务排查

计量链路横跨 Node 转发、Node 持久化 journal/批次同步、Master 接收与汇总、用户账本和管理概览。核对时至少区分：

1. Node 实际上/下行字节和规则计数；
2. Master 接收的原始入口/出口流量及倍率；
3. 用户计费流量、套餐额度和有效期；
4. 管理概览中的今日/昨日汇总、用户排行和节点实测排行。

最近的单链路统计复测记录在 [`acceptance/2026-11-27-traffic-statistics-retest.md`](acceptance/2026-11-27-traffic-statistics-retest.md)：受控 TCP 实际计量预期 4,112 字节，Node、规则、设备组、用户日统计和概览 API 的增量相符。早先截图的概览为零与没有当日流量回执有关。该结论仅适用于该次环境和样本；新增计费或聚合改动仍需按隔离环境重新核账。

## 12. 日常协作与交付纪律

- 新需求先更新功能基线、API/数据流影响和验收编号，再改实现。复杂业务不把 UI 显示成功当作保存成功；验证请求、服务端校验、数据库读回和上下游实际效果。
- 跨 Master/Node 的消息结构更新，检查兼容行为、旧 Node 处理方式和版本协商；变更维护或更新协议时覆盖下发、拒绝、超时、断线、回连和回滚路径。
- 网络热路径改动需检查所有权、关闭等待、资源预算和账本归还；保留有限队列与明确背压，不能用静默丢包或吞错误换性能。
- 前端字段应复查列表、筛选、排序、分页、空状态、保存/取消、重新读取以及管理员与普通用户权限差异。
- 任何实际测试失败都保留原始失败证据，定位后修复并复测；不要覆盖失败日志或把跳过项合并进通过统计。
- 一个提交聚焦清晰目标。提交前检查 `git diff --check`、敏感信息、生成产物和 `git status`；发布记录写明 SHA、构建哈希、数据库备份和回滚位置。
- `buildcheck/`、`frontend/dist/`、`public/console/` 等构建输出受 `.gitignore` 管理。按发布需要构建，不把临时可执行文件或测试数据库误提交。

## 13. 下一位负责人的接手清单

| 检查项 | 接手动作 |
| --- | --- |
| 仓库 | 确认远端仓库、私有权限、`master` 分支及最新提交；确认工作区干净。 |
| 凭据 | 通过安全渠道取得并轮换内部 SSH、管理员、数据库、Telegram、支付和发行签名凭据；审查仓库内历史明文。 |
| 构建 | 在干净 Linux 环境确认 Go/Node 版本，构建 Master、Node 和控制台，保存版本和 SHA-256。 |
| 部署 | 明确这是测试环境；备份数据库和配置，核对实际服务、挂载卷、监听端口和正在运行的哈希。 |
| 验收 | 阅读测试指南，准备隔离夹具；跑结构覆盖审计、18 Station、前端浏览器和对应专项，再按 19 页手册逐项签收。 |
| 账务 | 选择隔离用户和套餐做真实流量、额度耗尽、续费/换套餐；核对 Node、Master、用户账本和管理统计。 |
| 更新 | 对 Node 更新准备签名版本、失败包、升级与回滚节点；确认功能开关、系统账号权限和回连状态。 |
| 结案 | 更新验收手册和结果目录，记录失败/豁免/未覆盖项，不把历史测试结果改写成当前版本结果。 |

## 14. 首要参考资料

- 项目目录：[`DIRECTORY_STRUCTURE.md`](DIRECTORY_STRUCTURE.md)
- 功能、脚本与验收导航：[`TESTING_DOCUMENTATION_GUIDE.md`](TESTING_DOCUMENTATION_GUIDE.md)
- Linux 环境拓扑：[`TEST_ENVIRONMENT_INFRASTRUCTURE.md`](TEST_ENVIRONMENT_INFRASTRUCTURE.md)
- 19 页功能基线：[`LEGACY_FRONTEND_FUNCTIONAL_SPEC.md`](LEGACY_FRONTEND_FUNCTIONAL_SPEC.md)
- 测试覆盖矩阵：[`LEGACY_FRONTEND_TEST_COVERAGE.md`](LEGACY_FRONTEND_TEST_COVERAGE.md)
- 验收与发布历史：[`LEGACY_FRONTEND_ACCEPTANCE.md`](LEGACY_FRONTEND_ACCEPTANCE.md)
- 新版前端：[`../frontend/README.md`](../frontend/README.md)
- 传输性能历史：[`LINUX_TRANSPORT_PERFORMANCE_2026-11-25.md`](LINUX_TRANSPORT_PERFORMANCE_2026-11-25.md)
- 转发架构与代码流：[`FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md`](FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md)
