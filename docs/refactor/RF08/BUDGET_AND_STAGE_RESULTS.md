# RF08b：预算、残留工作、阶段耗时及Master快照

2026-11-03完成修改、原Linux检查、原Node/Master发布和验收。[b汇总](2026-11-03T13-35-01-497Z-840ea2/summary.json)为substep_complete=true、whole_task_complete=false；c成本及最终验收随后进行。

## 字段口径

| 数据 | 含义 |
| --- | --- |
| resources.work | TCP业务、授权UDP、规则监听、provider物理资源的实际持有/峰值/上限/拒绝累计；不等于全部socket或实测容量 |
| resources.pending | 进程/规则/peer建立额度与各自拒绝，当前规则/peer索引数量；不输出索引键 |
| resources.inbound | 物理所有者、正在授权及峰值，进程/单物理授权门限和拒绝来源 |
| resources.outbound | 配置槽预留/峰值/上限、peer限额/索引数、全局/peer拒绝；冷槽与尚未退出的工作保持占用 |
| buffers | UDP应用缓冲128MiB、入口会话4096、QUIC应用接收64MiB的持有/峰值/上限/拒绝；与native_memory及RSS分别读，不能相加 |
| rule.udp | 索引会话与owned_sessions分开，规则会话/待建/队列/缓冲门限、共享用户缓冲持有/峰值/拒绝；用户上限默认64MiB，规则32MiB/1024会话/128队列 |
| rule.policy | 规则与共享用户的连接/IP/字节速率配置、当前连接/峰值/拒绝、IP统计是否可读和是否追踪、计量guard及上级策略拒绝；不输出IP或用户标签 |
| lifecycle/control | 活动/准备/退役实例、活动/退役池，8构建/8关闭/16未回收门限；待处理槽至多1，当前/接收/排队版本。unknown用available标记 |
| timings | 固定阶段标签的完成数、累计/最大/最近纳秒和在途数；不做逐包事件或无限历史 |

预算读取使用源锁和计数锁的TryLock，不调用会冻结启动配置的Process getter，不改变准入或归还。ByteBudget增加拒绝累计；连接/IP额度增加峰值/拒绝及不含身份的观测，guard/parent拒绝在各真实策略对象累计。IP额度未启用时tracked=false，不能把used=0解释为无人连接。规则/用户、进程及协议预算可能重叠，不能作为物理内存总账。

单provider内部物理门限64、QUIC单应用通道4MiB/128槽，以及RF05原生流控/存储的静态边界仍按[预算清单](../RF03/RESOURCE_BUDGET_MAP.md)和RF05报告解释；默认不展开每peer/每provider私有标识的标签。process/provider总量、退役数和原生预算/实际heap/RSS分别可见，不冒充完整协议或provider实际RSS。新增计数器使ByteBudget从24B变为32B、RulePolicy从48B变为64B，池新增两个40B阶段计时器；其他对象/缓存仍按实际分配另计。

## 耗时范围

Node：control_queue为接收计划进入邮箱到取出；rule_build包括该构建及必要回退；rule_close直到真实关闭完成；reconcile包含协调等待；plan_complete为该Node邮箱接收到可完成回执的本地时间；control_auth覆盖控制连接鉴权/归属及其前置应用；outbound_prepare、checkpoint、ack_persist各按自身函数范围。池physical_dial覆盖实际拨号，logical_open覆盖目标/逻辑开流。耗时可能嵌套，不能求和当端到端RTT或CPU时间。

Master：plan_lock_wait、plan_snapshot、plan_compile、plan_encode、plan_enqueue、traffic_receive、traffic_apply区分等待/编译/编码/入队与持久接收/应用。enqueue结束只说明入队，不代表网络发送或Node生效。所有累计值按各自boot/instance/pool身份解读，未做跨主机墙钟相减。未完成关闭会保留active，不因取消或超时补成结束。

Master诊断改为显式启动的单后台工作器，3秒完成后间隔、200ms SQL context预算，接口只读不可变快照。available/query_ok/stale/age/sequence/boot/duration_ns/in_flight说明有效性；忙时取消的SQL不填0冒充成功。磁盘字段只读最近一次真实计费准入保护缓存，不主动调用探测，也不等待计费保护锁；storage_sample_available/storage_age_ms/storage_stale区分未知/陈旧，storage_admission_allowed为最近保护决定，下一批真实接收仍按原逻辑探测。

Node详情编码限1MiB，超限折半裁去可丢弃规则/池详情，保留total和截断标记，不裁账单。Master在管理锁外验证形状、固定标签与字节上限；旧版缺少新增字段仍接受。

## 证据

[最终321项检查](2026-11-03T13-27-42-919Z-d13e75/summary.json)：Agent67、forwarder79、tunnel88、diagnostics5、protocol3、Master service45、API1、middleware4、resource20、pool8、limiter1。首轮320全包已执行；发现诊断复用计费磁盘探测的风险后，增加“持有计费保护锁时采样仍完成且绝不探测”的检查。最终11包重新构建，9包二进制SHA完全相同后复用其原Linux结果，2变化包重新执行，不称321项最终一次全新执行。预算不冻结配置/拒绝保留/端点不泄露、慢关闭仍可见、40轮工作器回收、持有DB连接时API缓存读取/SQL取消、超大详情裁剪/非法标签拒绝均通过。

[Node发布](2026-11-03T13-28-08-197Z-35514e/summary.json)：`8c4826bb008b26cef6aa8488190c141d1d5352a6c17e27434e2ccd29efd18c3a`；[Master发布](2026-11-03T13-31-09-312Z-1ecda1/summary.json)：`f61695f4213b21dfb3e0495ad1cd46fda6215e4d48211ba5017a004b1d5b53c2`。各420 UDP内容/12 TCP半关闭/8计费通过，实际/预期各1,084,172B。b验收确认实际保护数值、阶段累计、Master缓存有效样本和匿名/公开接口边界；原8规则/组/schema/十项额度/VMXNET3/MTU1500/boot及账本归属保持，计量结清，测试资源/全部已登记恢复timer清理，备份保留，无数据库/journal回灌。

初次只读b验收遇到主控忙时query_ok=false，单次读取断言失败，记录保留于13-33-46-666Z-ada32b。修正为在原18秒门限内等待有效快照后通过，没有把未知值改为0、扩大预算或改变生产查询。13-29-07微基准发生在b发布期，保留为开发样本，不作为最终c成本验收；c在b记录后重新执行。

Windows仅构建/静态/SSH/API编排，无Windows网络测试exe、race detector或新工具链。b完成不代表c成本或整个RF08完成，不作吞吐提速/峰值/容量/长稳结论；原三暂缓与L08四流未决保持。
