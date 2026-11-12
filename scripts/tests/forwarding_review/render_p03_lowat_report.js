const fs=require('fs'),path=require('path'),assert=require('assert/strict');const {root,save}=require('./infra'),{read:resource}=require('./analyze_p01_hosts');
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json')));
const trials=read('P03-lowat-trials-summary'),release=read('P03-lowat-release-package'),unit=read('P03-lowat-final-go-tests'),win=read('P03-lowat-windows-go-tests');
const r=read('P03-tcp-trace-lowat-release-results'),s=read('P03-tcp-trace-lowat-release-summary'),c=read('P03-tcp-trace-lowat-release-cleanup'),a=read('P03-tcp-trace-lowat-release-final-audit'),change=read('P03-lowat-change');
assert(trials.passed&&r.passed&&s.passed&&c.cleaned&&a.passed&&[s,c,a].every(x=>x.base===r.base));assert.equal(r.rows.length,2);
assert(unit.results.length===4&&unit.results.every(x=>x.code===0)&&win.code===0&&release.linux_regression_tests===95);assert(unit.results[0].stdout.includes('--- PASS: TestTCPTransportUnsentThreshold'));
assert.equal(a.audit.original_rules,13);assert(a.audit.actual_hashes.every(x=>x.sha256===(x.host==='192.168.0.194'?release.master_sha256:release.node_sha256)));
for(const suffix of ['payload','halfclose']){const x=read('P03-lowat-after-'+suffix);assert(x.code===0&&JSON.parse(x.stdout).passed&&read('P03-lowat-after-'+suffix+'-cleanup').cleaned)}
const payload=JSON.parse(read('P03-lowat-after-payload').stdout),half=JSON.parse(read('P03-lowat-after-halfclose').stdout),bill=read('P03-lowat-after-billing');
assert.equal(payload.results.reduce((n,x)=>n+x.results.length,0),420);assert.equal(half.results.length,12);assert(bill.passed&&bill.cases.length===8&&bill.user.actual===bill.user.expected&&read('P03-lowat-after-cleanup').removed);
assert(fs.statSync(path.join(d,'P03-tcp-trace-lowat-release-final-audit.json')).mtimeMs>=fs.statSync(path.join(d,'P03-lowat-after-cleanup.json')).mtimeMs);
assert(!fs.readFileSync(path.join(root,'release/bin/node_linux')).includes(Buffer.from('/opt/nyanpass/review-tests/P03-stage-')),'Temporary instrumentation leaked into release');
assert(!fs.readFileSync(path.join(root,'pkg/forwarder/tcp.go'),'utf8').includes('ReviewContext'));
assert.equal(release.package_embedded_node_sha256,release.node_sha256);const baseline=r.rows.find(x=>x.profile==='baseline'),delay=r.rows.find(x=>x.profile==='delay');
for(const row of r.rows){assert(!row.measured.corrupt&&row.measured.bulk.code===0&&row.measured.tcp_results.every(x=>x.passed));assert.equal(row.measured.summary.load.udp_not_echoed,0)}
assert(baseline.measured.bulk.json.end.sum_received.bits_per_second/1e6>1800,'Unexpected low-RTT throughput loss');
const n=x=>Number(x).toFixed(2),mi=x=>n(x/1048576);
const lines=['# P03-4：同槽小请求等待与未发送积压验收','','状态：已完成修改→构建发布原测试环境→验证→记录（2026-10-29）。本项限TLS四槽池、下述负载及网络条件；不承诺任意拥塞下小请求永不超时。QUIC热降MTU恢复仍按用户要求暂缓。','',
'## 根因定位与边界','',
'- 窗口修复版本00bf下，约80ms RTT、大流与小请求并行时仍出现超时。临时Go构建overlay只对自有19182/19183连接记录端口哈希、池/槽、物理连接哈希及同机单调阶段时间；正式转发源码在诊断阶段不改，记录上限2048，独立900秒恢复timer。阶段日志不含业务内容、完整地址或控制凭据；另有自有实验socket端点元数据，正式发布不含这套临时追踪。',
'- 五轮实际连接哈希与iperf源端口核对，每轮948条阶段记录，负载期每槽10个小请求。大流在本批次槽1，槽号本身没有特殊含义。复核基线的4次负载超时均属于同一bulk物理连接；其他槽未失败，直接确认了同槽关联。',
'- 基线首轮同槽响应中位1229.90ms，其他槽约244ms；复核同槽认证挑战读取中位642.43ms、目标ACK读取561.40ms，其他槽均约80～81ms。等待横跨smux开流和多个认证/目标确认往返；匹配的socket未发送积压峰7428240B、Send-Q峰8079840B，已进入TCP有序队列的字节不能被smux控制帧优先级越过。',
'- 临时追踪从入口处理函数开始，未测内核Accept到该函数的调度时间；各段同VM1单调时钟计算，不跨VM时钟相减。探针期限3秒，Node建连预算10秒，二者未改。节点在客户端超时后才完成的连接没有补算为客户端成功。','',
'## 候选对照：全部轮次','',
'顺序为基线→64KiB→256KiB→基线复核→64KiB复核；每轮TLS单TCP bulk，3秒省略/20秒稳态，64B UDP及小TCP探针保持原口径，各方向40ms，原VMXNET3/MTU1500。每配置只有1～2轮，非随机交叉，不用最快值替代范围，不作统计显著性或普遍吞吐倍数结论。','',
'| 顺序/配置 | TCP接收 Mbps | 小TCP成功/总数 | 成功者p99 ms | UDP回显/发送 | 同槽notsent采样峰 B |',
'| --- | ---: | --- | ---: | --- | ---: |'];
for(const [i,x]of trials.rows.entries())lines.push(`| ${i+1} / ${x.threshold?x.threshold/1024+'KiB':'OS原行为'} | ${n(x.receiver_mbps)} | ${x.load.tcp_successes}/${x.load.tcp_requests} | ${n(x.load.tcp_response_ms.p99)} | ${x.load.udp_received}/${x.load.udp_sent} | ${x.max_notsent} |`);
lines.push('', '- 两个基线负载请求合计76/80成功，两次64KiB为80/80；成功者p99各轮范围1646.95～2052.53ms→318.85～354.75ms。分位数只覆盖成功请求，基线另有失败，不能脱离成功/总数阅读。256KiB未显示更好的吞吐/响应平衡，保留原始结果但不采用。',
'- 基线TCP102.58～156.72Mbps，64KiB119.63～126.83Mbps；两组各两轮描述性中心约129.65/123.23Mbps，样本少且范围重叠，不能据此宣称吞吐提高或完全没有成本。选择64KiB依据是同槽等待反复减少，吞吐仍处于已观察工作范围；发布后再核对低RTT吞吐。',
'- 同槽认证挑战/目标ACK读取在64KiB下大多回到约82ms，未发送积压峰降至127424B。TCP_NOTSENT_LOWAT是写入/可写通知阈值，受分段和写入粒度影响，不是严格64KiB队列上限；Send-Q还包含已发未确认数据，不能把它也当成64KiB预算。依据见[Linux内核说明](https://github.com/torvalds/linux/blob/master/Documentation/networking/ip-sysctl.rst)。','',
'## 正式修改与Linux回归','',
'- Linux TCP隧道在拨号socket设置TCP_NOTSENT_LOWAT=64KiB；统一TCP隧道服务对每个已接受TCP连接显式设置。4MiB读写缓冲请求仍在connect/listen前，实际返回各8MiB，保留已修复的约4MiB接收窗口。四槽、smux窗口、UDP五秒、3秒探针期限及全局sysctl均保持。',
'- 真实Linux socket回归在旧版读到拨号/接受两端均为0，按预期失败；初版修改又发现只设置监听socket时已接受socket仍为0，保留失败后补上接受端显式设置。最终新测试检查真实拨号和接受端均为65536，相关Linux回归共95项通过。',
'- 该延迟提示在旧内核/受限环境设置失败时每进程警告一次并保留OS原行为，不中断隧道建立。其他操作系统保持原队列行为；Windows构建及选定TLS测试通过，不据Linux数据宣称Windows收益。',
'- 本次性能验收是TLS场景。HTTP共用拨号设置，TLS/HTTP/WS共用接受端设置；WS客户端拨号路径未加入这个选项，不外推所有承载/双方向的高负载SLA。没有更换smux/QUIC或重构调度。','',
'## 原环境发布后验证','',
'| 条件 | TCP接收 Mbps | 小TCP成功/总数 | 成功者p99 ms | UDP回显/发送 |',
'| --- | ---: | --- | ---: | --- |');
for(const row of r.rows){const x=row.measured.summary.load;lines.push(`| ${row.profile==='delay'?'各方向40ms':'无故障'} | ${n(row.measured.bulk.json.end.sum_received.bits_per_second/1e6)} | ${x.tcp_successes}/${x.tcp_requests} | ${n(x.tcp_response_ms.p99)} | ${x.udp_received}/${x.udp_sent} |`)}
lines.push('', '- 表中每条件一次，使用正式发布二进制及原低率探针，没有临时阶段追踪；所有阶段的小TCP也均成功，收到内容一致。低RTT约2.24Gbps，未观察到此前约2.22Gbps工作点的大幅下降；这是本轮观察，未重跑完整P01全协议表或新版本小时长稳。',
'- 发布后四承载UDP完整内容420包、TCP半关闭12项和双向计费8场景均通过；扣费1084172B与已知字节预期一致，含链式与失败写入。',
'', '| 条件 | 入口RSS采样峰 MiB | 专用出口RSS采样峰 MiB |', '| --- | ---: | ---: |');
for(const row of r.rows)lines.push(`| ${row.profile==='delay'?'各方向40ms':'无故障'} | ${mi(resource(row.folder,'ingress').peak_agent_rss_kib*1024)} | ${mi(resource(row.folder,'egress_fixture').peak_agent_rss_kib*1024)} |`);
lines.push('', '- RSS未触及测试保护线；不把新进程与历史负载后的旧进程RSS直接比较成优化收益。RSS不包含全部内核socket内存，短轮次不能证明长期无泄漏。当前短测CPU进程/cgroup口径相符；P02-C历史CPU总账差异仍保留，不据此推算最大容量。',
`- Node SHA256：${release.node_sha256}；Windows Node：${release.windows_node_sha256}；离线包：${release.package_sha256}，包内Node与发布文件一致。VM2→VM1及原VM3备用Node均更新，Master仍为${release.master_sha256}。`,
'- 首次发布工具误用了原来无返回值的backupNode函数，触发入口/出口回滚后核对发现备用Node仍为新版本；已将备用Node恢复并审计三机统一旧版本，再修正函数返回与提前登记回滚对象，重新发布及核对全部新版本。该失败保留为发布工具问题，没有作为项目转发缺陷或成功验收。',
'- 本机旧Node/离线包在release/bin/review/P03-4/before，三机窗口版回滚点为/opt/nyanpass/review-backups/P03-lowat/node。正常回滚不回滚业务DB。源码变更与旧文件快照见下；旧TLS文件与此前窗口修复独立哈希核对一致。',
'- 所有检查完成后再审计原13规则、二进制/配置/计量状态、五机NIC、路由/qdisc/过滤器及自有规则/身份/进程/timer/token清理，最终通过。原13规则配置保留；诊断换版和正式发布均曾重启入口，未声称切换期间业务无中断。','',
'## 结果、余项与证据','',
'- P03-4在上述条件下闭环：确认同槽及等待阶段，候选比较后选择64KiB，正式修改/发布与正确性、资源和环境回收验收完成。保留TCP有序传输与拥塞的固有限制，不承诺任意链路和任意并发下无超时。',
'- 此前无故障不限速轮的1个UDP未回显原因仍未确定；本轮全部回显不能倒推旧缺口已解释。QUIC热降MTU按用户要求暂缓；CPU历史记账、最大用户/PPS和新版本全协议/小时测试的未覆盖范围保留。',
`- 正式原始：${r.base}；源码快照/窄补丁：${change.base}。临时诊断五批来源逐一见P03-lowat-trials-summary.json，实际上传工具与覆盖源码等价性核对见P03-stage-tool-validation.json（早期清单列了未用legacy客户端，另有实际上传哈希补充，没有改写原清单）。`,
'- 构建/检查：P03-lowat-release-package、P03-lowat-before/final-go-tests、P03-lowat-initial-not-inherited-go-tests、P03-lowat-windows-go-tests、P03-lowat-after-payload/halfclose/billing、P03-tcp-trace-lowat-release-final-audit；发布失败/恢复另存P03-lowat-release-failure和P03-lowat-release-tool-recovery。均在benchmarks/2026-10-27/forwarding-review。','');
const text=lines.join('\n');assert(!/NaN|undefined|Infinity/.test(text));let width=0;for(const line of lines){if(!line.startsWith('|')){width=0;continue}const w=line.split('|').length;if(width)assert.equal(w,width);width=w}
fs.writeFileSync(path.join(root,'docs/P03_SMALL_REQUEST_RESULTS.md'),text);
const proof={accepted:true,scope:'P03-4 Linux TLS self-test conditions only; no universal SLA',node_sha256:release.node_sha256,base:r.base,
 diagnostic_runs:5,linux_tests:95,payload_packets:420,halfclose_cases:12,billing_cases:8,original_rules:13,
 low_rtt_mbps:baseline.measured.bulk.json.end.sum_received.bits_per_second/1e6,delay_mbps:delay.measured.bulk.json.end.sum_received.bits_per_second/1e6,delay_tcp_success:40,delay_tcp_attempts:40,delay_tcp_p99_ms:delay.measured.summary.load.tcp_response_ms.p99,temporary_trace_absent:true};
save('P03-lowat-fix-validation',proof);console.log(JSON.stringify(proof));
