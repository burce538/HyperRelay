# 转发观测口径与采集方法（O01）

对应本轮工作区实现，性能结论需同时记录部署二进制 SHA256。指标用于诊断，不参与流量扣费，不保证每次采样与计费数据库处于同一个时刻。

## 开关与读取

节点设置 `NYANPASS_DIAGNOSTICS=1` 后重启既有进程开启；默认关闭。Master 可设置相同环境变量，或在原配置文件加入 `diagnostics: true` 后重启。关闭时节点仍报告版本、开关、进程标识及时间；不采集详细快照，不创建每条业务连接的字节计数包装。原有保护预算、基础 UDP 丢弃计数、TCP 活跃计数及监听启动时的 socket 查询仍工作。不要通过修改开关清空 B02 的计费 journal。

管理员读取 `GET /api/v1/admin/devicegroup/<id>/rule_status`。`diagnostics` 为节点约每 3 秒发送的快照，`diagnostics_received_at_ms` 是 Master 接收时间，`master_traffic` 为Master后台采样的全局计量管线快照，须结合available/query_ok/stale/age/sequence读取。控制断开后快照会变旧，应同时检查节点在线状态、采样时间和接收时间。节点时钟有偏差时不能直接相减两个主机的时间。旧版本无快照，不能将字段缺失当作计数为零。

所有详细数据仅经现有管理员鉴权接口提供，公开节点状态不包含快照。快照不含控制 token、代理 URL/密码、目标地址、客户端地址或私钥。池使用进程内数字 ID，不能输出包含对端地址及身份的共享缓存键。

## RF08a独立采样

RF08a起，主机指标和详细快照由每个Agent唯一后台工作器采集，心跳读取最后完成的不可变frame，不再在发送协程里同步采样。每轮完成后等待3秒，不因重连/慢采样叠加任务。200ms是合作式预算，不能强制中止不可取消系统调用；忙规则/UDP分片/池/journal及回收锁立即跳过，明确输出缺失。采样停止后不发布迟到结果，停止Agent不等待不可取消采样返回。

新增可选`collection`：`available/sequence/age_ms/duration_ms/budget_ms/interval_ms/stale/over_budget/in_flight/in_flight_ms`及`missing/rules_truncated/pools_truncated`。年龄用Node单调时间，超过10秒陈旧；无完成样本时available=false且sampled_at_ms=0。age_ms在Node构建心跳时确定，Master接口仍是上次接收的快照，须同时看在线和接收时间；不能直接减两个主机墙钟。缺失字段的旧版不补0。

规则/池的详情限制在复制引用前执行，至多256规则/128池；退役规则优先，其余为有界样本，不保证固定最小ID集合。`missing`表示相应部分未知或不完整，UDP新增`partial`表示未完整采到分片或待建状态；此时0/total不能当作资源已空。truncate表示已知总量超过展示详情，不能与忙锁缺失混同。关闭诊断立即抑制旧缓存详情，必要主机指标继续；后端不响应取消时最多暂留该Agent唯一工作器，不冒称回收成功。

实现、测试及未完成边界见[RF08a结果](refactor/RF08/SAMPLING_RESULTS.md)。RF08b/c随后完成上述范围，见[RF08最终结果](refactor/RF08/FINAL_RESULTS.md)及[预算/阶段定义](refactor/RF08/BUDGET_AND_STAGE_RESULTS.md)。原字段为近似同时读取，新字段的缺失/陈旧不补0，配额与RSS不能混算。

`boot_id` 区分节点进程；规则 `instance` 区分同进程内重建的转发器；池 `id` 区分物理池生命周期，规则 `pool_id` 关联实际使用的池；同协议可有多个不同出口/代际的池。只有标识不变才能对累计值作差。规则或池销毁后其历史计数不保留，进程级 QUIC、GC 和计量诊断随重启归零。计费状态仍按 B02 持久化。最多报告 256 条规则、128 个池，同时保留 `rules_total/pools_total`，据此识别截断；缺少条目不等于没有流量。

## RF02a运行实例范围

RF02a开始，规则诊断先复制运行实例引用，再在管理锁外采集底层统计；退役实例在真正关闭前仍保留并计入`rules_total`，不会因从活动索引移出就补成已释放。a阶段没有独立生命周期字段，RF02c新增字段见下文。条目存在不代表规则Running，应结合期望/已应用版本和业务回复判断。完整快照成本仍由RF08继续处理。

## RF02b1控制排队边界

RF02b1不新增观测或ACK线格式字段。Agent规则接收采用单工作器/单待处理快照，合并退役屏障；Master仍按现有期望版本、实际回执和业务探测判断状态。控制消息可被接收不代表规则已应用，`pending`也不能推算剩余等待时间。当前未导出队列版本、水位和跨批次执行阶段指标，完整逐规则协调与生命周期观测继续在RF02后续阶段处理。

## RF02b2准备与跨批次范围

RF02b2已有内部准备索引和跨版本协调，但该历史阶段未新增对外生命周期字段，`rules_total`当时不包含准备任务。RF02c已经扩展为下述口径。后到独立规则可以已经接受业务，而整批回执仍因旧实例未回收保持pending，需结合实际业务验证。新增准备在未回收＋准备达到16时暂缓；它不是活动规则数上限。

## RF02c生命周期与回收范围

匹配版本的Node/Master现已在原环境发布，新增规则`state/state_age_ms`：`preparing/running/paused/stopping/reclaim_pending`。停止满两秒但实际工作未退出时显示`reclaim_pending`，不表示释放成功。准备任务的`instance=0`，状态年龄使用进程内单调时钟。

`rules_total`计入准备任务、运行及退役实例；详情仍至多256项，截断时不能因某状态缺席推断它为零。新增`security_reclaim_pending/outbound_reclaim_pending`为授权连接（含被撤销的在途拨号）及全局出站提供者尚未实际完成的清理数量，非零时输出，不采用规则两秒门限；旧版本字段缺失不能解释为零。

清理积压不会持有规则管理索引锁，也不阻塞计费ACK接收；达到相应水位会限制新资源。规则整批回执仍等相应回收结束。准备监听只接收并拒绝/丢弃业务，提交后才激活转发，准备期流量不记为活动规则业务计费。更多边界及Windows平台限制见[RF02c结果](refactor/RF02/LISTENER_AND_CLOSE_RESULTS.md)。

## 数据含义

RF03a不增加字段：UDP `sessions`仍为当前会话索引大小，`udp_sessions`进程计数则随所有工作共享的真实接入租约归还，可能包含已移出索引但尚未退出的会话。`pending`保留失败/迟到拨号清理期间的占用，正常建立后结束；`sessions_closed`在实际Close、发送和回程读取全部结束后记录。不能把索引为空解释成资源已经清空。该口径已随原三Node发布，Master解析格式不变，见[RF03a结果](refactor/RF03/ADMISSION_LEASE_RESULTS.md)。

当前 x86-64 的入口UDP按缓冲容量加120 B已知表示开销计入活动报文预算，常见小包为2,168 B，大包为67,704 B。QUIC接收按载荷和所有权元数据计入独立预算。入口规则和进程上限为32/128 MiB，QUIC通道和全局上限为4/64 MiB。已出队、尚未消费完的QUIC报文在连接Close后仍可能占预算。RSS还包含其他分配，同一报文可同时占用不同层级的预算。旧版计算口径见 [RF03b结果](refactor/RF03/PACKET_OWNERSHIP_RESULTS.md)。

RF03c1新增进程TCP业务槽，默认16,384，通过`-process-tcp-limit`或`NYANPASS_PROCESS_TCP_LIMIT`设置正整数，启动后冻结；入口转发/授权出口共用，包含仍在拨号或Close后尚未退出的I/O。上限不是实测容量、全部socket数量或内存预留。当前来源通过启动日志和每30秒至多一条的`budget=process_tcp`拒绝日志提供；没有增加管理员诊断字段，不能从既有规则TCP计数直接推算整个进程的槽位占用。完整范围及缺口见[预算清单](refactor/RF03/RESOURCE_BUDGET_MAP.md)。

| 阶段 | 字段与解释 |
| --- | --- |
| UDP 应用入口 | `received_packets/bytes` 为监听 socket 已读出的数据报；包含空报文，不包含尚未读到的内核/网络丢包。 |
| UDP 应用上行 | `forwarded_packets/bytes` 为目标连接完整成功 Write 的业务数据；并非远端确认送达。 |
| UDP 应用回程 | `return_packets/bytes` 为监听 socket 完整成功 WriteToUDP 的回程；与上行分别计数。 |
| UDP 拒绝/错误 | `policy_drops` 为准入拒绝；`resource_drops` 为会话、并发拨号或字节预算不足；`queue_drops` 为入队失败（包括关闭竞争）；`dial/read/write_errors` 为相应调用错误事件。拨号失败可能包含关闭时取消，不将错误次数直接等同于丢包数。 |
| UDP 时效策略（P02新增） | `packet_max_wait_ms=5000`；`expired_drops` 为上行报文在建连/应用队列或用户与规则限速等待中已过期，或预计无法在剩余期限取得令牌；`return_expired_drops` 为从目标读取报文后回程限速等待的同类丢弃。两者均不关闭健康会话、不标记目标失败，也不计未转发字节。缺少字段的旧版本不能补0。 |
| 开始写入前等待（P02新增） | `forward_wait_max_ns` 是本节点入口到开始目标Write前的最大观测等待，`return_wait_max_ns` 是读取目标报文到开始回写客户端前的最大观测等待；仅诊断开启时收集，排除过期丢弃，不含Write自身/封装重传/网络/下一跳，也不是RTT。年龄使用本机单调时钟，不需要跨主机时钟同步。 |
| UDP 会话 | `sessions` 包括正在拨号的占位，`pending` 是其子集；`sessions_created/closed`、`closed_idle/dial/read/write/shutdown` 记录实例建立/关闭及首先选定的关闭原因。 |
| UDP 队列 | `queued_packets` 是采样时各发送队列长度之和。`queued_buffer_bytes` 是队列、发送途中和已计预算的暂存缓冲的总字节。高水位可能同时包含两种容量的报文，队列包数以包计数为准。用户流量由独立的业务计量记录。 |
| 等待抽样 | 约每 64 个入口报文记录一次入队到出队时间，含首次拨号等待；`queue_wait_samples/ns/max_ns` 为样本数、总和及最大值，不包含出队之后的限速与 socket 写等待，不是精确分位数。未取到样本时不能推断零等待。 |
| 全进程 UDP 预算 | `udp_buffer_bytes/peak_bytes` 与 `udp_sessions` 为该节点所有应用转发器共享预算和会话租约，包含链式中继，不包括全部协议库/内核内存。 |
| socket | `socket.available/read_bytes/write_bytes` 为实际 getsockopt 值；Linux 值包含内核记账倍数。`read_set_failed/write_set_failed` 报告请求 16 MiB 失败与否；请求成功也可能被内核上限裁剪。其他平台标记 unavailable。 |
| TCP | `tcp_connections` 是该规则尚未退出的已接受客户端连接数，包含等待准入/拨号阶段；不是主机全部 TCP socket 数。 |
| 池槽位 | `state=connected/closed/empty/busy`；快照遇到槽位锁被占用立即报 busy，不等拨号。`dials/dial_errors` 是物理拨号次数/失败，后续成功拨号表示重建；`opens/open_errors/timeouts` 是逻辑流成功建立、开流/认证/目标 ACK 失败和相应超时事件；一次请求可有多次尝试。成功回退后字节归实际槽位。 |
| SMUX 版本 | `slots[].smux_version` 为已连接槽位实际使用的版本。Go Node 的物理槽建连日志也记录 `smux_version`。旧 Master 可能省略新增字段，未连接槽位和 QUIC 省略此字段。 |
| 池字节 | `read_bytes/write_bytes` 是逻辑连接业务载荷，不含授权、目标头、UDP 长度帧、TLS/QUIC/WS 封装；TCP 的可选业务 PROXY 头处于此层上方，可能计入。部分写入按实际返回 n 计数；每条业务流只使用选中的槽位，不会自动拆成四条。 |
| QUIC Datagram | `datagram_sent/bytes` 是 SendDatagram 成功提交，不代表对端收到；`datagram_received` 是本机协议循环读取到合法通道头的数据报，可能随后遇到未知通道/本地队列丢弃。 |
| QUIC 回退 | `fallback_sent/bytes` 是 Datagram 伴随可靠流完整写入的报文，`fallback_received` 是伴随流读出完整帧；`fallback_size` 仅标识锁定 quic-go 版本返回 DatagramTooLargeError，`fallback_other` 为其他发送错误，不武断归因为拥塞。`fallback_errors` 是流写入失败。 |
| QUIC 通道与队列 | `channel_init_failures` 是原生通道建立失败，`stream_only_channels` 是最终使用传统 UDP Stream 的通道数（其业务字节仍在池中统计）；`receive_drops` 是客户端回程接收队列/预算不足；`unknown_channels` 是无法找到通道的报文；`target_write_errors` 为服务端目标写入错误。传统 Stream 数据不计入伴随流回退报文数。 |
| QUIC 包长 | `datagram_sizes/fallback_sizes` 为成功发送报文的四个包长桶：0～255、256～1200、1201～2000、2001～65535 字节，不含通道头。 |
| 进程 | goroutine、Go heap、累计分配、GC 次数/总暂停、进程 RSS、累计用户态+内核态 CPU 秒。RSS/CPU 有独立 available 标志。heap、RSS 与主机内存占用含义不同；ReadMemStats 本身存在采样成本。 |
| 节点计量 | pending/backlog 字节、待确认序号、当前进程内 pending_age_ms、发送尝试、确认次数、最近一次确认延迟、检查点与 ACK 持久化错误。pending 年龄在进程恢复时从恢复点计算，不能当作最初发包时间；最近一次延迟不是完整分布。 |
| Master 计量 | receive_errors 包括接收/校验/持久接收失败；applied_batches 为已提交的持久批次，apply_errors 为聚合事务/读取失败；pending_batches/oldest_ms 是数据库待应用情况。只有 query_ok=true 才能使用查询值。现有 desired/reported/applied 版本与结果继续保留。 |

快照是多个原子/受锁字段的近似同时采样。活跃流量下不同阶段短时不相等是正常现象；停止发送、等待队列和计量结算后再做精确对账。指标本身不做逐包日志，也不输出原始载荷。

P02的5秒策略是开始新Write前的过期检查，并非硬实时回收或端到端送达保证：排在阻塞Write或拨号后的旧buffer在出队处理时释放，拨号/已开始的Write继续遵守各自生命周期与取消机制；不在UDP可靠流长度帧已开始写入后丢弃帧余部。两方向、本地各节点分别计时，不能把5秒写成全链路RTT上限。原有`queue_wait_*`仅为出队前抽样，可能包含最终被丢弃的过期报文，应与新字段分别解读。

## 主机证据与成本对照

`node scripts/tests/forwarding_review/capture_hosts.js O01 <阶段>` 只在文档定义的 Master/VM1～VM4 读取现有环境，记录 `/proc/stat` 每核时间、softnet、SNMP UDP 错误/TCP 重传、网卡收发丢弃、内存、实际 socket 信息、MTU、缓冲上限及可用的 offload 信息。保留原始累计值及时间，再按同一主机两次快照作差。读取失败以 null/unavailable/非零返回码表示，不能填零冒充采集。脚本不安装依赖，不读取进程参数、环境或凭据配置。

`verify_o01.js` 使用四协议受控 UDP 包长、EOF 后大响应、可预期字节和队列过载检查阶段区分及清理。`verify_o01_cost.js` 只切换原 VM1 的诊断环境变量并重启原服务，用同一二进制在 TLS UDP 1200B、5000pps、8 秒条件下各运行三次，保存全部结果、进程 CPU 时间和 RTT 分位数。VM2 的开关固定开启。该对照是历史O01工具，使用逐包建线程回显，RF08已实测其在5000PPS下发生夹具接收缓冲丢包，不再用其结果充当当前成本验收。当前原环境工具为`rf08_cost.js 24`，使用已直连标定的原selector回显、固定最终程序及双CPU口径；详细结果和未过门限记录见[RF08c](refactor/RF08/COST_AND_FINAL_ACCEPTANCE.md)。不是峰值、弱网或正式长稳结论。

Linux 另运行五次 250ms 的 `BenchmarkDiagnosticsUDPQueue` 和 `BenchmarkDiagnosticsPayload` 开关对照，分别测真实入队/归还路径和逻辑字节包装开销。内存基准没有真实网络等待，不能把 ns/op 直接换算成生产最大 PPS；也不覆盖全部心跳采样成本，按逻辑连接创建字节包装时的一次分配亦不在每包读写循环分配数字中。

## 原有 SystemMetrics 与公开兼容字段

`pkg/probe.CollectMetrics` 通过 gopsutil 采集主机 CPU、内存、开机时间与接口累计字节，速率由两次总量之差计算；首次或采集失败时字段可能为零，现有结构未携带每字段有效性标志。这些是主机指标，不能当作单个 Agent 的消耗。

公开兼容状态中的磁盘、swap、load、进程数、OS/架构/CPU 名称、地理位置和部分版本信息仍包含硬编码兼容值，不是压测证据；`net_in_transfer/net_out_transfer` 使用设备组业务计量，不是主机接口原始收发总量。原先写死的 `tcp_conn_count=12/udp_conn_count=4` 已改为 null，并列入 `metrics_unavailable`。实际转发连接数使用上述管理员快照，主机 socket 数使用外部采样。没有本轮采样的值，不用于容量或瓶颈结论。

## 测试环境配置与回滚

现有三个 systemd 服务使用自有 `60-review-diagnostics.conf`，Master 使用原 `/app/config.yml` 中的 `diagnostics: true`。通过 `configure_o01_lab.js` 配置，变更前文件保存在各机 `/opt/nyanpass/review-backups/O01/`，权限受限，不进入仓库。它们为后续 P01/P02 测量保留。

回滚实现时使用同目录的原 Master/节点二进制；原配置文件和自有 drop-in 按备份还原，再 daemon-reload/重启原服务。不要删除 S02 可信内网 drop-in、B02 状态目录、原业务规则、数据库或其他 Docker/netfilter 资源。节点重启会更换 S02 身份，须等待出口授权和规则回执恢复再验业务。

## RF09活动时间及性能边界

RF09在PacketEngine入口已有queuedAt的基础上复用UDP活动时间，已观察到较晚活动/墙钟回拨时重新取时；不更改五秒过期策略，不承诺并发活动更新时间严格单调。诊断开关两组均开启的原环境TLS UDP固定工作点对照中，CPU耗时中位393.181→387.610微秒/请求，p99中位2.204→2.149ms；组件队列约49%耗时下降不能当作整机吞吐收益。六轮48秒、5000PPS/1200B全部返回，完整口径见[RF09报告](refactor/RF09/TIMESTAMP_REUSE_RESULTS.md)。原RF08开关成本结果保留其原版本与范围。
