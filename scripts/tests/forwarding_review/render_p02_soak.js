const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root}=require('./infra');
const {number}=require('./p01_report_format');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const s=read('P02-soak-summary'),r=read('P02-soak-results'),c=read('P02-soak-cleanup'),a=read('P02-soak-final-audit');
const cpuNote=read('P02-soak-cpu-accounting-note');assert(cpuNote.evidence_validated&&cpuNote.base===s.base);
assert(s.passed&&r.passed&&c.cleaned&&a.passed&&[r,c,a].every(x=>x.base===s.base));
const labels={tls_simple:'TLS/TCP',http:'HTTP（裸TCP+smux）',quic:'QUIC',ws:'WS'};
const roleLabels={master:'Master',ingress:'VM1入口Node',egress:'VM2原常驻Node',egress_fixture:'VM2专用测试Node',target:'VM3目标主机',client:'VM4发压主机'};
const date=ms=>new Intl.DateTimeFormat('sv-SE',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',fractionalSecondDigits:3}).format(ms).replace(',','.');
const n=number,pct=(v,total)=>n(v*100/total,4);
const lines=['# P02-C 固定MTU一小时连续运行结果','','整理日期：2026-10-29（Asia/Shanghai）。本项真实连续发送3660秒，另有12秒接收宽限；105秒短预检不累加。原环境清理及后续审计通过。QUIC热降MTU问题按用户要求暂缓，原失败证据保留，未被本项改写为通过。',
 '', '## 结论与适用范围','',
 '- 四种承载同时运行，128个UDP源、16条持续TCP业务连接。除计划变更/故障窗口外，原始记录中稳定区间UDP未回显为0、TCP请求失败为0；所有收到内容校验一致，所有流末段均收到新发送消息的有效回显。',
 '- 主动停止专用出口后按8秒RestartSec自动启动。全部UDP流恢复新回显的时间界限约8.60～9.33秒，全部TCP流约8.97～10.19秒，包含业务发包周期与握手；原有TCP业务连接有真实失败并重新连接，没有承诺故障无损。',
 '- 本轮入口及测试出口RSS、GC堆和goroutine未出现持续累积，采样未突破既有buffer预算。专用出口因计划故障分为两个进程段，分别约40分钟/21分钟；不能把重启后的RSS下降当作消除了泄漏。',
 '- 本项是固定中等负载的可用工作点，UDP每承载320PPS、TCP每承载4个64KiB消息/秒，表格速率由该负载决定。未寻找最大PPS、满载小时级吞吐或最大用户数，不按带宽除平均业务速率推算用户容量。CPU两种记账存在差异，不能用本报告推断CPU余量。',
 '', '## 运行条件与证据','',
 `- 正式发送：${date(s.start_wall_ms)} 至 ${date(s.end_send_wall_ms)}；观察至 ${date(s.start_wall_ms+r.client.elapsed_seconds*1000)}。连续性由VM4单调时间及逐条序列核对，所有UDP源、TCP流的实际发送/成功跨度均超过3600秒。`,
 '- 沿用原Master、VM1～VM4、VMXNET3和P02-A五秒版本。VM1→原VM2上的专用限时Node→原VM3目标；同一Node二进制、自有测试身份/规则/29190端口。原VM2常驻Node和13条原规则保留。与原共享出口进程的运行配置有区别，不直接替代P01峰值表。',
 '- 四承载均为物理池4、auto、预热；客户端固定CPU1。每承载32个独立UDP socket，每源10PPS、1200B；另有4条TCP持续连接，每条目标每秒一个64KiB完整回显。UDP2秒内收到与迟到分开，TCP一次连接/写入/完整回显合计期限3秒。UDP源/逻辑会话不等于独立账户或实际用户数，本轮使用一个无配额的自有账户。',
 '- MTU固定1500，无netem、虚拟MTU接口或全网卡限速。正式测试前网线插拔曾中断桥接；用户确认原因，连通和审计恢复后才独立启动正式计时，未将外部断网或短预检累加。',
 `- 原始批次：${s.base}；运行版本和工具SHA256见manifest.json。UDP原始${s.raw_udp_records}条、TCP逐次${s.raw_tcp_records}条，全部解码并与客户端计数核对；每承载目标端收到数也与客户端有效回显数相同。`,
 '', '## UDP：全时段包含计划故障','',
 '| 承载 | 实发PPS | 发送/有效回显 | 未回显 %（含事件） | 收到者p50 ms | p95 ms | p99 ms | 稳定区间未回显 |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |'];
for(const u of s.udp)lines.push(`| ${labels[u.name]} | ${n(u.sent_pps)} | ${u.sent}/${u.received} | ${pct(u.not_echoed,u.sent)} | ${n(u.rtt.p50,3)} | ${n(u.rtt.p95,3)} | ${n(u.rtt.p99,3)} | ${s.phases[u.name].steady.udp_not_echoed} |`);
lines.push('', '全部有效回显均在2秒内；迟到、重复、乱序、外来和内容损坏均为0。全时段未回显不等于正常网络持续丢包率，也不等于仅链路丢失；此次未回显均位于计划出口故障窗口。收到者分位不覆盖未收到的包，低p99不能抵消故障中断。UDP序号、发送/接收时间和errno以28B记录保存，元数据见client-metadata.json。',
 '', '## TCP：持续业务消息与真实失败','',
 '| 承载 | 尝试/成功 | 失败（含事件） | 成功回显 Mbps | 成功者p50 ms | p95 ms | p99 ms | 新建业务连接数（含初次） | 稳定区间失败 |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |');
for(const t of s.tcp)lines.push(`| ${labels[t.name]} | ${t.attempts}/${t.success} | ${t.errors} | ${n(t.success_mbps,4)} | ${n(t.rtt.p50,3)} | ${n(t.rtt.p95,3)} | ${n(t.rtt.p99,3)} | ${t.fresh} | ${s.phases[t.name].steady.tcp_errors} |`);
lines.push('', '成功回显速率=成功消息数×65536B×8÷3660秒，单方向有效负载；本表不是不限速TCP吞吐测试。API写入成功字节、收到字节和完整回显消息在JSON中分别保留，不用写入缓冲成功冒充对端交付。每次请求的错误类别与时间见tcp-events.jsonl.gz，成功者分位不包含失败请求。',
 '', '## 计划事件与故障影响','',
 '| 事件 | 计划秒 | VM4请求标记秒 | 命令完成标记秒 | 观察证据 |',
 '| --- | ---: | ---: | ---: | --- |');
for(const name of ['udp_update','tcp_update','fault']){const req=s.events.find(e=>e.name===name&&e.phase==='requested'),end=s.events.find(e=>e.name===name&&e.phase==='command_completed');const text=name==='udp_update'?'TLS UDP：53531→53534':name==='tcp_update'?'QUIC TCP：53533→53535':'仅专用出口主进程SIGKILL，自动重启一次';lines.push(`| ${text} | ${req.scheduled_seconds} | ${n(req.elapsed_seconds,3)} | ${n(end.elapsed_seconds,3)} | ${name==='fault'?'boot变化一次，NRestarts=1':'目标新端口实际收到对应承载消息'} |`)}
lines.push('', `目标端旧端口末消息到新端口首消息的同机间隔：TLS UDP ${n(s.target_checks.udp_old_to_new_target_gap_seconds,3)}秒、QUIC TCP ${n(s.target_checks.tcp_old_to_new_target_gap_seconds,3)}秒，包含发包周期，不能当作准确的配置应用时延。控制命令前后标记来自VM4自身时钟，未将不同VM时钟相减计算恢复。`,
 '', '| 承载 | UDP更新窗口 UDP未回显 / TCP失败 | TCP更新窗口 UDP未回显 / TCP失败 | 出口故障窗口 UDP未回显 / TCP失败 |',
 '| --- | ---: | ---: | ---: |');
for(const u of s.udp){const p=s.phases[u.name],v=k=>p[k].udp_not_echoed+' / '+p[k].tcp_errors;lines.push(`| ${labels[u.name]} | ${v('udp_update')} | ${v('tcp_update')} | ${v('fault')} |`)}
lines.push('', '窗口按请求标记前3秒起算，以覆盖已在途的3秒请求；规则更新至标记后30秒，出口故障至标记后60秒。其余60秒启动期之外为稳定区间；稳定区间各承载约111.07万UDP和13884个TCP请求，均无未回显/请求失败。TLS另有14次UDP接收侧errno记录，均在故障窗口，未算成内容损坏或额外发送；QUIC目标变更时4条既有TCP业务连接各出现一次失败，之后重建恢复。',
 '', '| 承载 | 最大连续UDP有效回复间隔 s | 最大TCP成功回复间隔 s | 全部UDP流新回显恢复界限 s | 全部TCP流新回显恢复界限 s |',
 '| --- | ---: | ---: | ---: | ---: |');
for(const x of s.recovery){const bounds=v=>`${n(v.seconds_after_command_completed,3)}～${n(v.seconds_after_request,3)}`;lines.push(`| ${labels[x.name]} | ${n(x.udp_max_reply_gap_seconds,3)} | ${n(x.tcp_max_reply_gap_seconds,3)} | ${bounds(x.udp_all_flow_recovery)} | ${bounds(x.tcp_all_flow_recovery)} |`)}
lines.push('', '恢复界限取该承载全部32个UDP源/4条TCP流中最晚一个的新发送消息有效回复。实际kill发生在VM4请求和完成标记之间，因而给出上下界；最大回复间隔包含正常业务周期，不直接等于服务停机时长。恢复检查排除故障前发送的旧包，未通过暂停规则或人工重启补成自动恢复。',
 '', '## 资源、连续性与回收','',
 '| 采样对象 | 进程段 / 采样时长 s | RSS采样峰值 MiB | 首300秒RSS中位 MiB | 末300秒RSS中位 MiB | 末600秒RSS拟合 MiB/min |',
 '| --- | --- | ---: | ---: | ---: | ---: |');
for(const x of s.resources)for(const [i,p]of x.process_segments.entries())lines.push(`| ${roleLabels[x.role]} | ${i+1} / ${n(p.window_seconds,1)} | ${n(p.peak_rss_mib,2)} | ${n(p.first_300s_median_mib,2)} | ${n(p.last_300s_median_mib,2)} | ${n(p.last_600s_rss_slope_mib_per_min,4)} |`);
lines.push('', '- 原VM2常驻Node未承载本轮专用测试流量；与专用测试Node为不同进程，不能互换RSS。主机CPU/内核计数在这两行采自同一VM，不能重复相加。VM3/VM4保留整机采样，本次未单独采集其Python进程RSS。',
 `- 入口Go堆稳态首300秒中位${n(s.control.process.ingress[0].steady_first_300s_heap_mib)}MiB、末300秒${n(s.control.process.ingress[0].last_300s_heap_mib)}MiB，采样峰值${n(s.control.process.ingress[0].peak_heap_mib)}MiB；末600秒goroutine在${s.control.process.ingress[0].last_600s_goroutine_min}～${s.control.process.ingress[0].last_600s_goroutine_max}之间。累计分配约${n(s.control.process.ingress[0].total_alloc_delta_bytes/1024**3)}GiB是GC期间的累计量，不能当成在用内存或泄漏量。`,
 `- 实测自有UDP会话峰值${s.control.peak_own_udp_sessions}、TCP连接峰值${s.control.peak_own_tcp_connections}；全入口存活UDP buffer采样峰值${s.control.peak_live_udp_buffer_bytes}B，低于进程128MiB预算，各规则采样不超32MiB。采样可能漏掉短尖峰，不能替代代码预算或声称已触及全部上限。`,
 `- Linux每个角色都有至少3600秒原始计数；专用出口计划重启期间缺样不填0。VM4每秒进度最大间隔${n(s.continuity.client_max_gap_seconds,3)}秒，发送调度最大迟到${n(s.continuity.client_scheduler_stall_max_seconds*1000,3)}ms，无墙钟/单调时间跳变。控制快照共${s.control.frames}份、最大间隔${n(s.control.max_sample_gap_seconds,3)}秒；它含SSH/API采集和事件执行开销，不能当作每5秒严格实时监控。`,
 `- Windows宿主${s.continuity.windows_samples}份采样覆盖${n(s.continuity.windows_window_seconds,1)}秒，最大间隔${n(s.continuity.windows_max_gap_seconds,3)}秒；CPU中位${n(s.continuity.windows_cpu_median_pct,1)}%、采样峰值${n(s.continuity.windows_cpu_peak_pct,1)}%，最低可用物理内存${n(s.continuity.windows_min_free_mib/1024,2)}GiB。包含VM和其他宿主活动，不能全归因于项目。`,
 '- 原13规则、运行哈希、MTU/路由/qdisc、五机NIC和自有资源清理审计通过；原有业务DB未回滚。清理返回成功记录于2026-10-28，最终复核于2026-10-29；运行期另有逐分钟NIC健康记录。',
 '', '## CPU记账限制','',
 `原始CPU计数保留，但进程CPU时间与整机CPU总账出现不一致：入口进程同PID在Linux采样中增加${cpuNote.process_tick_delta} tick，SC_CLK_TCK实测${cpuNote.clk_tck}，约${n(cpuNote.process_cpu_seconds,2)} CPU秒；同区间/proc/stat用户+内核忙tick为${cpuNote.host_busy_tick_delta}，约${n(cpuNote.host_busy_cpu_seconds,2)} CPU秒。两者尚未完成一致性解释，不能将整机采样比率当作可靠CPU余量，也不据此声称CPU优化收益或最大容量。此限制不改变独立核对的业务字节、成功/失败、时间序列和RSS结果，留待P03采样口径复核。证据见P02-soak-cpu-accounting-note.json、P02-soak-clock-ticks.json和原始ingress.ndjson.gz。`,
 '', '## 验收与下一项','',
 '- P02-C在上述固定负载/计划事件范围内完成：真实一小时连续发压、内容校验、目标更新、单次出口自动重启、每流恢复、资源趋势及回收均有原始证据。现有证据未显示持续内存累积；不把一次小时测试外推为任意负载/任意时长无泄漏。',
 '- P02-A的1024会话接纳/76拒绝是准入边界，C的128 UDP源/16 TCP连接是持续工作点；两者不能合并推算“支持多少用户”或4096进程会话上限已经满载验证。',
 '- QUIC热降MTU恢复仍按用户要求暂缓。下一流程P03先复核采样口径并根据已有证据决定是否优化，保留B.1高RTT吞吐/小请求失败线索；不为追求修改而预设必须重构或调整默认值。',
 `- 汇总：docs/benchmarks/2026-10-27/forwarding-review/P02-soak-summary.json；原始数据见上述正式批次，预检与失败另存，未挑选最佳轮次替代整小时。`, '');
fs.writeFileSync(path.join(root,'docs/P02_SOAK_RESULTS.md'),lines.join('\n'));
console.log(JSON.stringify({passed:true,report:'docs/P02_SOAK_RESULTS.md'}));
