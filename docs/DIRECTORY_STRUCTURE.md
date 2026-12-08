# Nyanpass 项目目录结构说明文档

本工程为 **Nyanpass (开源自研复刻版)**。为了保证代码库结构清晰、权责分明、便于长期维护与团队协作，工作区按职责组织了 **Go 后端、独立前端、静态资源、打包发布套件、参考归档和测试工具**。新版控制台源码位于 `frontend/`，发布构建输出到 `public/console/`。

---

## 📁 整体目录树形结构

```text
d:\nyanpass\
├── cmd/                          # [复刻主工程] Go 可执行程序入口 (master, node)
├── internal/                     # [复刻主工程] 核心业务逻辑 (API, 服务, 路由, 鉴权, 模型)
├── pkg/                          # [复刻主工程] 底层网络协议栈 (tls_simple, quic, ws, tunnel, crypto)
├── frontend/                     # [新版控制台] React + TypeScript + Vite 前端工程
│   ├── src/                      #   ├── 页面、路由、组件、API 封装与样式
│   ├── tests/                    #   ├── 浏览器回归、Linux 业务验收与测试编排脚本
│   ├── package.json              #   ├── npm 脚本与依赖定义
│   ├── package-lock.json         #   ├── 锁定的前端依赖版本
│   └── dist/                     #   └── 本地构建输出（Git 忽略，由 build 生成）
├── public/                       # [Web 资源] 旧版入口、探针、静态文件和控制台发布目录
│   ├── index.html                #   ├── 根路径入口及旧版静态页面
│   ├── console/                  #   ├── 新版控制台部署资源（由 frontend/dist 生成）
│   ├── assets/                   #   ├── 公共脚本、样式和字体资源
│   ├── download/                 #   ├── Node 安装脚本、安装包和发布元数据
│   ├── terminal.html             #   ├── 远程终端页面
│   ├── tz.html                   #   ├── 节点探针页面
│   └── tz2.html                  #   └── 紧凑版节点探针页面
├── docs/                         # [复刻主工程] 架构设计、协议说明与全功能验收测试报告
├── config.example.yml            # [复刻主工程] 配置文件模板
├── config.yml                    # [复刻主工程] 本地运行配置
├── go.mod / go.sum               # [复刻主工程] Go 依赖管理
├── README.md                     # [复刻主工程] 项目说明
│
├── release/                      # 【打包与发布交付中心】（编译产物与运维部署套件）
│   ├── bin/                      #   ├── 编译产物目录
│   │   ├── master_linux          #   │   ├── Linux x86_64 主控程序
│   │   ├── node_linux            #   │   ├── Linux x86_64 节点程序
│   │   ├── master.exe            #   │   ├── Windows x86_64 主控程序
│   │   └── node.exe              #   │   └── Windows x86_64 节点程序
│   ├── dist/                     #   ├── 打包发布归档目录
│   │   └── deploy_pkg.tar.gz     #   │   └── 节点离线一键部署安装包
│   ├── docker/                   #   ├── 容器化部署套件 (原 deploy_docker 整合)
│   │   ├── Dockerfile            #   │   ├── 主控镜像构建配置
│   │   ├── docker-compose.yml    #   │   └── 容器编排配置文件
│   │   └── config.yml            #   │   └── 容器内配置模板
│   └── scripts/                  #   └── 自动化构建与打包脚本
│       ├── build_master.js       #       ├── 编译 Linux / Windows 主控程序
│       ├── build_node.js         #       ├── 编译 Linux / Windows 节点程序
│       ├── package_offline.js    #       ├── 打包节点离线分发包
│       └── deploy_remote_master.js#      └── 自动化热更新部署至远程服务器
│
├── upstream_original/            # 【原项目参考归档】（物理隔离，供协议对比与逆向验证）
│   ├── binaries/                 #   ├── 原版二进制程序
│   │   ├── rel_backend           #   │   ├── 原版 Master 主控
│   │   ├── rel_nodeclient        #   │   ├── 原版 Node 节点
│   │   └── node_linux_arm64      #   │   └── 原版 ARM64 节点
│   ├── archives/                 #   ├── 原版原始压缩包归档
│   │   ├── rel_backend.zip       #   │   ├── 原版主控包
│   │   ├── rel_nodeclient.zip    #   │   ├── 原版节点包
│   │   ├── public.zip            #   │   ├── 原版前端包
│   │   └── static.zip            #   │   └── 原版静态资源包
│   ├── geoip/                    #   ├── 原版携带的 IP 归属地库
│   │   ├── qqwry.dat             #   │   └── IPv4 纯真纯文本库
│   │   └── zxipv6wry.db          #   │   └── IPv6 数据库
│   └── tmp_offline/              #   └── 历史离线解包临时目录
│
├── scripts/                      # 【开发维护与测试工具箱】（规范化归档）
│   ├── remote.js                 #   ├── 远程 SSH 执行工具（保持根目录同名兼容代理）
│   ├── tests/                    #   ├── 端到端全量自动化回归测试集
│   │   ├── full_system_suite/    #   │   └── 生产级 18 个 Station 全量端到端回归套件
│   │   └── refactor/             #   │   └── 历史重构与性能基准套件 (HP/RF系列)
│   └── scratch/                  #   └── 临时探测脚本目录 (原 scripts_scratch 归入)
│
└── .gitignore                    # 忽略规则更新 (排除 release/bin, 测试 db 等)
```

---

## 🏛️ 模块分区详细说明

### 1. [复刻主工程源码区] (Root Core)
存放 100% 独立自研的 Go 源码与前端 Web 资源，无任何闭源或商业授权代码污染：
- [`cmd/`](../cmd): 系统主入口
  - `cmd/master/main.go`: 主控调度服务启动入口（加载配置、初始化 ORM、装载 Gin 路由、启动调度协程）。
  - `cmd/node/main.go`: 边缘中转节点启动入口（连接 WebSocket 信道、上报系统指标、监听并转发中转流量）。
- [`internal/`](../internal): 主控端与节点端的核心业务实现（不公开给外部引用的私有代码）
  - `internal/master/api/`: RESTful 接口控制器（用户鉴权、规则配置、设备组、商店与订单、系统设置、通知推送等）。
  - `internal/master/model/`: 数据库模型定义与自动迁移逻辑。
  - `internal/master/router/`: API 路由群组定义与鉴权中间件。
  - `internal/master/service/`: 核心服务层（节点连接池管理、流量账单计算、自动化配额调度等）。
  - `internal/node/agent/`: 节点 Agent 核心管理，负责与 Master 的实时通信及规则执行。
- [`pkg/`](../pkg): 通用底层网络协议栈与转发引擎
  - `pkg/protocol/`: 节点与主控交互的二进制 / JSON 消息协议规范。
  - `third_party/smux/`: 固定v1.5.57本地补丁及UPSTREAM.md；RF05a1统一正常FIN/清理信号的排空/EOF决定，不吞掉真实中止/传输错误，测试网络运行集中原Linux VM。
  - `pkg/tunnel/`: 多协议隧道、物理池与对端/目标授权（`tls_simple`、`quic`、Datagram及smux）；PROXY Protocol头处理主要在`pkg/forwarder/`。
  - `pkg/forwarder/stream_engine.go`、`packet_engine.go`: TCP/UDP业务引擎；`tcp.go`、`udp.go`保留监听适配，报文引擎回程通过独立接口交给调用方，资源/计费语义保持。
  - `pkg/forwarder/udp_session_table.go`: 每引擎独立32片会话表，标准化源IP/端口/IPv6 zone；引擎生命周期与一次监听绑定构成规则代际/监听命名空间，非全进程客户端表。
  - `pkg/forwarder/listeners.go`: 物理监听所有权、未提交租约与代际分发；兼容端口交接保留socket，运行代负责业务退出。
  - `pkg/lifecycle/`: 有界最终回收队列；调用者保留未完成资源并按水位拒绝新增任务，实际Close返回后才解除占用。
  - `pkg/resource/`: 接入共享租约、组合申请/回滚及进程TCP业务预算；c1默认16,384，启动配置后冻结；已授权出口与入口共享，实际工作退出归还。
  - `pkg/pool/packet.go`: 报文buffer及字节预算的代际凭据；UDP/QUIC队列转移、捕获预算归还及元数据复用，原固定buffer与协议载荷长度规格保留。
- `internal/master/service/plan_snapshot.go` / `plan_compile.go`：有界一致配置快照、请求所有索引和内部路径计划；`tunnel_security.go`从同一快照编译授权，`node_manager.go`短锁登记当前连接状态；`plan_schedule.go`有界按组调度。`model/plan_admission.go`事务写入准入及链式派生提交，`pkg/protocol/plan.go`封装协商计划/摘要/限额，Node `plan_control.go`校验当前连接计划。
- `internal/node/agent/traffic_storage.go` / `traffic_space_{unix,windows}.go`：journal健康采样与原子准入快照；`traffic_journal.go`保持旧文件格式及可靠批次语义，失败/同步不确定可重试。
- [`frontend/`](../frontend): 新版管理控制台的独立前端工程，与 Go 后端分目录维护。
  - `src/`: React 页面和路由、用户及管理模块、节点页面、通用表单/列表组件、API 客户端和主题样式。
  - `tests/`: 浏览器回归、逐页业务脚本、Linux 测试编排器和验收结果；使用方式见 [`TESTING_DOCUMENTATION_GUIDE.md`](TESTING_DOCUMENTATION_GUIDE.md)。
  - `package.json` / `package-lock.json`: npm 构建、类型检查、浏览器回归命令及依赖锁定。
  - `npm --prefix frontend run dev`: 启动前端开发服务器；开发 API 请求代理到 `127.0.0.1:18888`。
  - `npm --prefix frontend run build`: 执行 TypeScript 检查并生成 `frontend/dist/`。
  - `frontend/dist/` 与 `frontend/node_modules/` 是本地生成目录，已由 `.gitignore` 排除。
- [`public/`](../public): Master 服务的 Web 静态资源目录。
  - `index.html` 与 `assets/`: 根路径及旧版前端静态资产。
  - `console/`: 新版控制台发布资源，由 `frontend/dist/` 构建并复制到该目录；不作为前端源码编辑位置。
  - `tz.html` / `tz2.html`: 两种节点探针视图；管理和操作接口仍按 S01 鉴权规则执行。
  - `terminal.html`: Web 远程终端页面。
  - `download/`: Node 安装脚本、签名安装包和更新元数据。
- [`docs/`](): 项目设计文档、协议对比分析、测试环境基建与自动化测试报告
  - [`docs/DIRECTORY_STRUCTURE.md`](DIRECTORY_STRUCTURE.md): 本工程目录树形结构与分区职责说明。
  - [`docs/FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md`](FORWARDING_ARCHITECTURE_AND_CODE_LOGIC.md): 流量转发系统架构、依赖插件与核心代码逻辑深度解析。
  - [`docs/TEST_ENVIRONMENT_INFRASTRUCTURE.md`](TEST_ENVIRONMENT_INFRASTRUCTURE.md): 内网测试环境 VPS/虚拟机清单、SSH凭据与链路拓扑文档。
  - [`docs/TESTING_DOCUMENTATION_GUIDE.md`](TESTING_DOCUMENTATION_GUIDE.md): 功能说明、测试脚本和验收手册的用途、路径、Linux 使用命令及结果判读。
  - [`docs/PROJECT_HANDOVER.md`](PROJECT_HANDOVER.md): 项目接手、模块边界、构建、测试、部署升级、安全和已知限制的交接手册。
  - [`docs/LEGACY_FRONTEND_FUNCTIONAL_SPEC.md`](LEGACY_FRONTEND_FUNCTIONAL_SPEC.md)、[`docs/LEGACY_FRONTEND_TEST_COVERAGE.md`](LEGACY_FRONTEND_TEST_COVERAGE.md)、[`docs/LEGACY_FRONTEND_ACCEPTANCE.md`](LEGACY_FRONTEND_ACCEPTANCE.md): 旧功能基线、脚本覆盖映射和逐项验收步骤/状态。
  - [TCP/UDP历史测量](udp_vs_tcp_tunnel_performance_analysis.md)、[Datagram历史分析校正](udp_quic_datagram_and_async_performance_analysis.md)：保留旧数值和阶段范围，不作为当前性能上限。
  - [推进路线](FORWARDING_REVIEW_AND_IMPROVEMENT_ROADMAP.md)、[执行日志](FORWARDING_REVIEW_EXECUTION_LOG.md)：逐项修改、原环境发布、验证和记录。
  - [P01全协议表](P01_BENCHMARK_RESULTS.md)、[P02长稳](P02_SOAK_RESULTS.md)、[P03同槽优化](P03_SMALL_REQUEST_RESULTS.md)：按各自版本/条件读取，最新Node未补作旧版本全量验收。
  - [文档校正记录](FORWARDING_DOCUMENTATION_CORRECTIONS.md)：当前解释、历史原文/哈希与仍未覆盖的边界。
  - [M02/M03内存优化路径](M02_M03_MEMORY_OPTIMIZATION_PATH.md)、[M02诊断验收](M02_PIDFD_RESULTS.md)、[M03 TCP缓冲验收](M03_TCP_BUFFER_RESULTS.md)：专项版本、测试和历史证据分开记录。
  - [L08恢复推进路径](P07_RECOVERY_FOLLOWUP_PATH.md)、[L08修复验收及待核验项](L08_QUIC_CLOSE_RECOVERY_RESULTS.md)：QUIC发送队列取消、跨协议关闭等待、组合故障验收及尚未结案的四流性能对照。
  - [高性能、高可靠重构方案](FORWARDING_HIGH_PERFORMANCE_RELIABILITY_REFACTOR_PLAN.md)：目标架构、组件契约、资源与计费边界、RF00～RF10迁移与回滚；[执行摘要](refactor/EXECUTION_LOG.md)记录已完成的RF00～RF03及后续进度。[RF04进度](refactor/RF04/PROGRESS.md)中a StreamEngine/b PacketEngine/c会话分片均完成组件阶段验收，见[最终结果](refactor/RF04/FINAL_RESULTS.md)；RF05a1/a2/b/c/d已完成309项检查和原Node/Master发布，见[RF05结案](refactor/RF05/FINAL_RESULTS.md)；RF06a/b/c已完成计划/版本回执/配置准入，109项Linux、原环境旧新组合及换路/删除通过，见[RF06结案](refactor/RF06/FINAL_RESULTS.md)；RF07a/b/c已完成计量存储健康、历史索引、归属/目录迁移与旧版接管，211项最终候选Linux及原环境旧新组合通过，见[RF07结案](refactor/RF07/FINAL_RESULTS.md)；RF08a/b/c独立快照、预算/阶段及成本验收完成，最终322项Linux和原环境24秒六轮对照通过，见[RF08结案](refactor/RF08/FINAL_RESULTS.md)，RF09完成一个UDP重复取时优化，324项及原环境六轮对照、三Node发布通过，见[RF09结案](refactor/RF09/FINAL_RESULTS.md)。RF10a发布冻结与相邻版本回滚完成，见[结果](refactor/RF10/RELEASE_COMPATIBILITY_RESULTS.md)；RF10b已记录12直连校准＋36基础观测，见[性能表](refactor/RF10/PEAK_RESULTS.md)；已补30方向＋27包长样本，见[扩展表](refactor/RF10/PEAK_EXTENDED_RESULTS.md)；1Gbps/64B100Mbps输入受限、其他池档位未测，完整峰值/容量/长稳及退役审阅保持后续门限。
  - [高性能、高可靠优化方案](FORWARDING_HIGH_PERFORMANCE_RELIABILITY_OPTIMIZATION_PLAN.md)：HP00～HP06热路径纠偏，稳定计费句柄、工作者生命周期、有界缓冲/预算块复用、必要同步与阶段验收；HP00冻结及[HP01稳定计费句柄](refactor/HP01/RESULTS.md)已完成128项原Linux、原三Node发布及定量UDP/精确计费审计；[HP02工作者I/O拥有期](refactor/HP02/RESULTS.md)已完成249项原Linux、原三Node发布及当前版本定量UDP/计费审计；[HP03缓冲复用](refactor/HP03/RESULTS.md)已完成306项原Linux与Node/Master发布，[HP04a/b](refactor/HP04/B_RESULTS.md)已完成局部信用及分类收敛，353项原Linux与Node/Master发布审计通过；[HP05](refactor/HP05/RESULTS.md)已完成受控分发屏障和有界拒绝日志，下一项HP06最终验收，不安排旧版A/B。
  - [RF03最终验收](refactor/RF03/FINAL_RESULTS.md)、[预算映射](refactor/RF03/RESOURCE_BUDGET_MAP.md)、[完整内存分类与后续门限](refactor/RF03/MEMORY_ACCOUNTING_AND_HANDOFF.md)：a/b/c1～c6逐项发布、211项/原生循环、真实工作持有及明确未实现的跨阶段责任。

---

### 2. 【打包与发布交付中心】(`release/`)
将所有跨平台编译产物、自动化打包脚本与生产部署套件统一汇聚于此，避免根目录混乱：
- [`release/bin/`](../release/bin): 存放预编译的可执行文件产物：
  - `master_linux` (Linux amd64) / `master.exe` (Windows amd64)
  - `node_linux` (Linux amd64) / `node.exe` (Windows amd64)
- [`release/dist/`](../release/dist): 生产打包分发归档包：
  - `deploy_pkg.tar.gz`: 节点一键离线部署压缩包（内置节点程序与自启动维护脚本）。
- [`release/docker/`](../release/docker): 原 `deploy_docker` 完整迁移至此（保留所有 Git 变更历史）：
  - `Dockerfile`: 多阶段/轻量级 Docker 镜像构建配方。
  - `docker-compose.yml`: 一键式编排模板，方便开箱即用。
  - `config.yml`: 容器环境内运行的标准配置文件模板。
- [`release/scripts/`](../release/scripts): 自动化工程构建与打包工具：
  - `build_master.js`: 一键交叉编译 Linux 和 Windows 主控二进制。
  - `build_node.js`: 一键交叉编译 Linux 和 Windows 节点二进制。
  - `package_offline.js`: 自动化打包生成节点离线部署压缩包。
  - `deploy_remote_master.js`: 远程一键热更新部署与容器服务重启工具。

---

### 3. 【原项目参考归档】(`upstream_original/`)
存放历史原版闭源资产，与自研复刻代码进行严格物理隔离，仅作为逆向协议分析与兼容性核对依据：
- [`upstream_original/binaries/`](../upstream_original/binaries): 原版主控与节点二进制（`rel_backend`、`rel_nodeclient`、`node_linux_arm64`）。
- [`upstream_original/archives/`](../upstream_original/archives): 原版原始 Zip 压缩归档包（`rel_backend.zip`、`rel_nodeclient.zip`、`public.zip` 等）。
- [`upstream_original/geoip/`](../upstream_original/geoip): 原始附带的离线 IP 地理位置数据库（`qqwry.dat`、`zxipv6wry.db`）。
- [`upstream_original/tmp_offline/`](../upstream_original/tmp_offline): 离线解包临时分析目录。

---

### 4. 【开发维护与测试工具箱】(`scripts/`)
集中收录日常开发、远程运维、单项功能探针及自动化端到端验收测试用例：
- [`scripts/remote.js`](../scripts/remote.js): 基于 SSH2 的远程命令执行与 SFTP 文件同步工具库。
  - *(注：项目根目录保留了同名透明代理文件 `remote.js`，保证兼容所有现有相对路径调用)*。
- [`scripts/tests/`](../scripts/tests):
  - `full_system_suite/`: 工业级全系统 18 个 Station 端到端回归测试套件（含冷备重置、5用户全业务、真实流量压测及 18 站台无死角巡检）。
  - `refactor/` / `forwarding_review/`: 历史重构验证与吞吐性能测量基准工具箱。
- [`scripts/scratch/`](../scripts/scratch): 临时调试、接口探针与特定边界条件验证脚本目录（原 `scripts_scratch` 归纳至此，已被 `.gitignore` 规则屏蔽以防干扰主干分支）。

---

## 🚀 常用构建与运维命令速查

### 1. 跨平台编译构建
```bash
# 编译 Master 主控端 (自动输出 Linux 与 Windows 二进制到 release/bin/)
node release/scripts/build_master.js

# 编译 Node 边缘节点端 (自动输出 Linux 与 Windows 二进制到 release/bin/)
node release/scripts/build_node.js
```

### 2. 打包离线部署套件
```bash
# 自动生成 release/dist/deploy_pkg.tar.gz
node release/scripts/package_offline.js --web
```

### 3. 运行端到端自动化回归测试
```bash
# 运行生产环境全系统 18 个 Station 完整生命周期回归测试 (含真实网络流量穿透与全量数据审计)
node scripts/tests/full_system_suite/clean_slate_production_lifecycle_regression.js

# 逐站运行 18 个 Station 的分步自动化流水线
node scripts/tests/full_system_suite/run_all_stations.js
```

### 4. 生产 Docker 容器化部署
```bash
node release/scripts/build_master.js
node release/scripts/build_node.js
cd release/docker
docker compose up -d --build
```

镜像从 `release/bin/` 读取 Linux 二进制，从项目根目录的 `public/` 打包前端和本地静态依赖，配置仍读取 `release/docker/config.yml`。


RF05新增边界：`pkg/tunnel/native_memory.go`接入共享预算与固定状态预留，`pool_channel.go`持有逻辑工作，`establishment_error.go`区分建立阶段；`pkg/forwarder/provider_owner.go`保护provider原始连接并加入两向关闭。`third_party/quic-go/nativebudget/`为本地双fork共用的额度组件，smux按根模块replace构建；更新上游时核对两份patch说明。执行/发布脚本为`scripts/tests/refactor/rf05_native_validate.js`、`release_node.js RF05`、`rf05_master_release.js`和`rf05_finalize.js`。网络测试继续在原Linux环境，Windows只构建/静态/编排。

- [当前UDP 350M热点诊断](refactor/HP06/UDP350_DIAGNOSIS.md)：原二进制实际输入、20秒CPU/锁、独立时钟/RDTSC与VMware只读证据；输入受限及历史归因边界单列，不更改生产转发实现。

- [UDP批处理与取时优化方案](UDP_DATA_PATH_BATCHING_OPTIMIZATION_PLAN.md)：UB00～UB06依次处理队列先预留、内部单调取时、Linux批读/原生批写、流承载合帧与条件性QUIC复核；保留五秒、计费和资源语义，目前仅方案。
