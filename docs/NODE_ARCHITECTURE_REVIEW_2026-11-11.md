# HyperRelay Node 代码结构评估

2026 年 11 月 11 日 · `codex/high-performance-reliability-refactor` · HEAD `c3c2386`，以当前工作区源码为准

## 结论

**Node 有局部重构的必要。优先整理控制会话和规则运行态，顶层目录划分可以继续沿用。** 目前 Node 与 Master、转发与隧道之间的边界清楚。维护成本主要来自 `Agent` 内部职责集中，以及规则状态由多个组件共同读写。建议在现有 `internal/node/agent` 包内先收拢这两处职责，分两次交付。启动参数整理可随相关改动顺手完成。

本次只评估结构、内聚和耦合。审查依据为当前源码、Windows 与 Linux amd64 的 `go list -deps ./cmd/node` 导入图，以及现有回归用例的覆盖范围。未运行回归、压测或部署。

## 现有模块边界

| 模块 | 结构判断 |
| --- | --- |
| `cmd/node` → `internal/node/agent` → `pkg` | 进程入口、节点执行、共用基础能力的依赖方向清楚。Node 的传递依赖没有进入 `internal/master`，与 Master 通过 `pkg/protocol` 交换消息。 [Node 入口](../cmd/node/main.go#L138) · [控制协议](../pkg/protocol/message.go) |
| `pkg/forwarder`、`pkg/tunnel`、`pkg/resource` | TCP 流和 UDP 报文分别由引擎处理。物理监听通过租约交接，隧道区分物理会话、逻辑流和报文通道。这些边界对应实际资源所有权，适合保留。共享连接池和进程级资源预算符合现有单进程 Node 的用法。 [流引擎](../pkg/forwarder/stream_engine.go#L30) · [报文引擎](../pkg/forwarder/packet_engine.go#L140) · [监听租约](../pkg/forwarder/listeners.go#L40) · [隧道契约](../pkg/tunnel/transport_contract.go#L14) · [进程预算](../pkg/resource/tcp_budget.go#L102) |
| 节点计量和观测 | `pkg/meter` 维护流量计数，`trafficJournal` 负责落盘、待发批次和确认，`observationSampler` 独立采样并发布快照。节点检查点随进程运行，心跳和流量上报随 WebSocket 会话运行，生命周期划分合理。迁移子命令直接复用账本实现，现阶段可以留在现有包内。 [计数器](../pkg/meter/counters.go#L13) · [本地账本](../internal/node/agent/traffic_journal.go#L177) · [观测采样](../internal/node/agent/observation.go#L28) · [迁移入口](../cmd/node/traffic_migration.go#L10) |

## 优先级 1 · 收拢控制会话

`connectAndRun` 约 290 行，处理地址转换和拨号、鉴权及版本协商、账本归属校验、出口策略、隧道服务启动、心跳、流量上报、计划接收和拨测。新增一条控制消息，读者需要同时理解连接存活、读写截止时间以及几条业务路径。现有 `planControlSession` 已按连接保存计划序列和摘要，具备清楚的生命周期，可以直接复用。 [控制会话](../internal/node/agent/agent.go#L190) · [心跳和上报](../internal/node/agent/agent.go#L340) · [消息分派](../internal/node/agent/agent.go#L387) · [计划会话](../internal/node/agent/plan_control.go#L10)

建议让 `connectAndRun` 只呈现一次连接的执行顺序。将鉴权协商、会话上报和消息处理放入同包内的小方法，消息按流量回执、规则同步、拨测分派。继续用普通 `switch`，并将异步回复绑定到收到消息的连接。 `Agent` 负责进程启停、重连、检查点和出口服务的生命周期。验收重点是旧连接无法向新连接写入，重连能续报未确认流量，以及计划的 `prepared / rejected / applied / failed` 回执及策略生效顺序与当前一致。 [连接写入约束](../internal/node/agent/agent.go#L180) · [最终规则回执](../internal/node/agent/rule_control.go#L184) · [连接回归](../internal/node/agent/control_lifecycle_test.go#L13) · [账本回归](../internal/node/agent/traffic_journal_test.go#L11)

## 优先级 2 · 统一规则状态所有权

`PortManager` 持有运行、准备、退役和链式中继索引。`ruleControl.submit` 持有自己的锁，再读取 `PortManager` 的运行和准备状态。异步 `ruleControl.commit` 和同步调用走到的 `ruleReconciler.handleBuilt`，分别执行登记运行规则、更新中继索引、激活监听。修改发布或清理逻辑时，需要同时核对两条入口和锁顺序。与此同时，`buildStagedRule` 同时校验配置、选择直连或隧道或代理、绑定流量计数并准备 TCP/UDP 监听。新增路由类型时，需要在同一方法中跟踪多种资源的申请与失败清理。 [接收快照](../internal/node/agent/rule_control.go#L57) · [异步发布](../internal/node/agent/rule_control.go#L145) · [同步发布](../internal/node/agent/rule_coordinator.go#L357) · [运行实例构造](../internal/node/agent/port_manager.go#L76)

建议由 `PortManager` 统一封装规则登记、监听激活和退役状态读写，两个入口共用发布动作。`ruleControl` 继续负责最新计划和撤销屏障，`ruleReconciler` 继续协调有界构建与回收。异步发布仍需在同一临界区内完成最新计划检查与实际提交。随后可在同包内把规则构造理成配置校验、拨号选择、监听准备三个步骤，沿用现有拨号类型、计量句柄和监听租约。验收重点是规则暂停或删除后的旧代隔离、同端口换代、构建失败回滚、配额释放和单次计费。 [退役入口](../internal/node/agent/port_manager.go#L335) · [撤销屏障回归](../internal/node/agent/rule_control_test.go#L138) · [同端口换代回归](../internal/node/agent/rule_listener_test.go#L102) · [资源隔离回归](../internal/node/agent/rule_isolation_test.go#L110) · [计费回归](../internal/node/agent/billing_test.go#L12)

## 随改动处理 · 启动配置

`main` 在同一函数中解析参数、校验并初始化多组进程预算、构造 Agent 和处理退出信号。配置项继续增加时，可以在 `cmd/node` 内将参数解析和进程预算装配整理为两个步骤，让入口只体现启动顺序，保持现有 flag、环境变量和默认值。源码中 `smuxServer` 无调用，`closeChan` 仅初始化和关闭。`-tunnel-type` 写入 `NodeConfig.TunnelType` 后未被运行路径读取，实际协议由规则与现有隧道启动逻辑决定。可清理内部残留，命令行兼容性单独处理。 [启动参数和预算](../cmd/node/main.go#L26) · [Agent 字段](../internal/node/agent/agent.go#L28) · [隧道启动](../internal/node/agent/agent.go#L535) · [规则选路](../internal/node/agent/port_manager.go#L158)

建议第一步只做控制会话整理，通过现有 Linux 控制和计量回归后，再调整规则发布与构造。第二步复用现有 Linux 规则回归和真实 TCP/UDP 换代用例。结构整理的完成标准是新增控制消息时改动落在对应处理入口，调整规则运行态时只改动一处发布逻辑。
