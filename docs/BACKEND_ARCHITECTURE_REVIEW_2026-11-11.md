# HyperRelay 后端代码结构复审

2026 年 11 月 11 日 · 分支 `codex/high-performance-reliability-refactor` · 基线 `c3c2386`

本次按当前工作区评估 Master、Node 和共用网络库的模块划分、依赖方向、接口与函数写法。依据为源码和实际 Go 导入图。

## 总体判断

**顶层结构合理，现阶段最值得改的是 Master 中少数职责混杂的服务和长函数。** 当前已把进程、HTTP 入口、业务服务和转发引擎分开。`router / api / service / model` 足以支撑现有单实例结构。局部可读性问题主要来自同一用例分散在多处，以及函数同时承担校验、存储和控制下发。

| 范围 | 判断 | 依据 |
| --- | --- | --- |
| `cmd/master`、`cmd/node`、`internal/master`、`internal/node` | 划分合理 | Master 管理配置、业务与控制下发，Node 执行转发，两者通过共用协议交互。进程与控制、执行职责对得上。 [Master 入口](../cmd/master/main.go#L19) · [Node 入口](../cmd/node/main.go#L16) · [协议消息](../pkg/protocol/message.go#L34) |
| Master 的 `router / api / service / model` | 分层有效，业务边界偏弱 | Handler 主要处理请求和响应。服务包同时容纳账户、通知、订单、支付、规则、节点控制和流量。目录体现了技术分层，业务模块的公共能力、私有实现及依赖关系仍需明确。 [路由装配](../internal/master/router/router.go#L19) · [账户接口](../internal/master/service/user_service.go#L86) · [节点管理器](../internal/master/service/node_manager.go#L64) |
| Master 控制与 Node Agent | 已有局部高内聚组件，控制入口职责偏多 | Master 已有计划快照、编译和调度，Node 已有规则协调器和计量账本。与此同时，Master 的 `NodeManager` 和 Node 的 `connectAndRun` 仍汇集多种独立变化的职责。 [计划编译](../internal/master/service/plan_compile.go#L25) · [节点连接处理](../internal/master/service/node_manager.go#L88) · [Agent 会话](../internal/node/agent/agent.go#L190) · [规则协调器](../internal/node/agent/rule_coordinator.go#L90) · [本地账本](../internal/node/agent/traffic_journal.go#L31) |
| `pkg/forwarder`、`pkg/tunnel` | 边界相对清晰 | TCP 流和 UDP 报文分别有引擎，监听通过租约管理，隧道定义流、报文和物理会话契约。这些拆分与实际资源及调用方式对应，适合作为既有基础保留。 [TCP 引擎](../pkg/forwarder/stream_engine.go#L18) · [UDP 引擎](../pkg/forwarder/packet_engine.go#L123) · [监听租约](../pkg/forwarder/listeners.go#L40) · [隧道契约](../pkg/tunnel/transport_contract.go#L14) |

## 影响内聚和耦合的四个设计问题

### 1. 服务名称按业务拆开了，业务能力仍然交叉

`UserService` 同时负责登录、会话、后台用户管理、通知委托、统计和返利委托。`ForwardRuleService` 把规则 CRUD、批量操作、文件夹、诊断和孤儿规则清理暴露在同一个接口。先在现有包内收拢职责。通知和返利的调用可以直接交给已有服务，普通规则写入和批量写入复用语义相同的校验，诊断保持明确入口。有一组代码形成稳定的独立职责时，再考虑单独成包。 [账户接口](../internal/master/service/user_service.go#L86) · [返利委托](../internal/master/service/user_service.go#L673) · [规则接口](../internal/master/service/forward_rule_service.go#L201)

### 2. 服务依赖藏在全局变量和反向导入里

多处 handler 从 `Default*Service` 取实现，服务内部从 `model.DB` 取库，规则服务又直接取 `GlobalNodeManager` 做下发。单实例共用一个数据库连接池是合理的。优先把跨模块操作集中到语义明确的入口，让读者从规则写入的代码就能看到何时持久化、何时通知下发。业务层引用 HTTP middleware 来做密码和 Token 操作，这个依赖方向可以用一次小改动理顺，将共用凭据操作放到独立工具中。显式传依赖可以用于确实难读、难测的服务，直接传具体类型即可。 [用户服务](../internal/master/service/user_service.go#L112) · [规则下发](../internal/master/service/forward_rule_service.go#L356) · [数据库全局变量](../internal/master/model/db.go#L14) · [中间件凭据工具](../internal/master/middleware/auth.go#L23)

### 3. 接口和数据类型穿透了层级

订单的 `SettleDeposit` 和订阅的后台操作把 `*gorm.DB` 放入服务接口，调用者需要理解存储细节。转发请求先绑定为结构体，再转成 `map[string]interface{}`，通过字符串键合并成内部配置。增加字段时要同步多个转换点。优先让调用方通过业务参数调用订单操作，并让规则请求在入口完成兼容格式的转换，后续沿用明确的配置类型。简单 CRUD 可继续在服务内部直接使用 GORM。 [订单接口](../internal/master/service/order_service.go#L58) · [订阅接口](../internal/master/service/subscription_service.go#L28) · [规则请求转换](../internal/master/service/forward_rule_service.go#L127) · [规则配置合并](../internal/master/service/forward_rule_service.go#L323)

### 4. 长函数主要是编排、策略和外部操作混在一起

`CreateRule` 在一个方法里做权限、配额、端口、配置转换、持久化和通知下发。Master 的 `HandleWebSocketConnection` 同时完成接入、会话登记、消息分发和部分业务处理；`NodeManager` 还维护探针状态与拨测。Node 的会话循环也同时编排握手、心跳、计量回执和规则应用。建议用例方法保留有意义的操作顺序，把纯校验与配置构造、存储操作、会话状态和协议分派放到各自拥有数据的组件。判断拆分是否有效的标准是能否独立理解、修改和测试某一职责。已有的计划编译就是较好的范例，它显式接收快照、节点信息和时间。 [规则创建](../internal/master/service/forward_rule_service.go#L268) · [Master 消息处理](../internal/master/service/node_manager.go#L241) · [状态投影](../internal/master/service/node_manager.go#L588) · [Node 消息分派](../internal/node/agent/agent.go#L403) · [计划编译签名](../internal/master/service/plan_compile.go#L25)

## 优先调整的地方

1. **先整理规则创建和批量创建。** 共用实际语义相同的校验和配置转换，让入口方法按顺序呈现校验、保存、下发。
2. **收窄职责明显交叉的接口。** 账户负责账户和会话，通知和返利走已有入口。后台与用户侧可先通过文件和方法组织，沿用现有包结构。
3. **按需整理会话长函数。** 修改控制消息时，将消息分派与连接管理理顺，复用已有的计划编译、规则协调器和账本组件。

验收以当前单实例为准。从路由能快速找到负责的业务方法，从该方法能看清读写和下发顺序。修改一条业务规则时，能定位到一处定义，并通过已有相关测试。

