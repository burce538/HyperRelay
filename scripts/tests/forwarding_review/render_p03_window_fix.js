const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,save}=require('./infra'),{read:resource}=require('./analyze_p01_hosts');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const old=read('P03-tcp-trace-summary'),current=read('P03-tcp-trace-after-summary'),rawOld=read('P03-tcp-trace-results'),rawNew=read('P03-tcp-trace-after-results');
const audit=read('P03-tcp-trace-after-final-audit'),release=read('P03-window-release-package'),regression=read('P03-window-after-go-tests'),change=read('P03-window-change');
assert(old.passed&&current.passed&&audit.passed&&current.base===audit.base&&regression.results.every(x=>x.code===0));
assert.equal(audit.audit.original_rules,13);assert(audit.audit.actual_hashes.every(x=>x.sha256===(x.host==='192.168.0.194'?release.master_sha256:release.node_sha256)));
assert.equal(release.package_embedded_node_sha256,release.node_sha256);assert.notEqual(change.before['release/bin/node_linux'],release.node_sha256);
for(const phase of ['trace','trace-after']){const cleanup=read('P03-tcp-'+phase+'-cleanup');assert(cleanup.cleaned&&cleanup.base===(phase==='trace'?old.base:current.base))}
const payload=read('P03-after-payload'),half=read('P03-after-halfclose'),billing=read('P03-after-billing');
assert(payload.code===0&&JSON.parse(payload.stdout).passed&&read('P03-after-payload-cleanup').cleaned);
assert(half.code===0&&JSON.parse(half.stdout).passed&&read('P03-after-halfclose-cleanup').cleaned&&billing.passed&&read('P03-after-cleanup').removed);
assert.equal(JSON.parse(payload.stdout).results.reduce((n,x)=>n+x.results.length,0),420);
assert.equal(JSON.parse(half.stdout).results.length,12);assert.equal(billing.cases.length,8);
const oldManifest=JSON.parse(fs.readFileSync(path.join(old.base,'manifest.json'))),newManifest=JSON.parse(fs.readFileSync(path.join(current.base,'manifest.json')));
for(const f of ['p02_netem.py','p02_weak_client.py','p03_tcp_snapshot.py'])assert.equal(oldManifest.tools[f],newManifest.tools[f],f+' changed between measurements');
assert(fs.statSync(path.join(dir,'P03-tcp-trace-after-final-audit.json')).mtimeMs>=fs.statSync(path.join(dir,'P03-after-cleanup.json')).mtimeMs,'Final audit predates correctness cleanup');
const n=x=>Number(x).toFixed(2),pct=x=>n(x*100),mb=x=>n(x/1048576),pairs=old.rows.map(a=>({a,b:current.rows.find(x=>x.profile===a.profile),o:rawOld.rows.find(x=>x.profile===a.profile),r:rawNew.rows.find(x=>x.profile===a.profile)}));
assert(pairs.length===2&&pairs.every(x=>x.b));const delayed=pairs.find(x=>x.a.profile==='delay');
assert(delayed.b.receiver_mbps>delayed.a.receiver_mbps*2&&delayed.b.primary.snd_wnd_bytes.min>delayed.a.primary.snd_wnd_bytes.max*4&&delayed.b.primary.rwnd_limited_ms_delta===0,'Window fix not demonstrated');
for(const p of pairs){assert(!p.r.measured.corrupt);assert.deepEqual(p.a.primary.receive_buffer_bytes,p.b.primary.receive_buffer_bytes);assert.deepEqual(p.a.primary.send_buffer_bytes,p.b.primary.send_buffer_bytes)}
const lines=['# P03-2：TCP隧道握手前设置缓冲验收','','状态：本页保留2026-10-29窗口修复检查点的发布、测量和失败；后续同槽等待已完成[独立验收](P03_SMALL_REQUEST_RESULTS.md)。当前P03选定优化已结项，本页4/40失败未改写，QUIC热降MTU仍暂缓。','',
 '## 修改及因果证据','',
 '- TLS/HTTP拨号通过net.Dialer.Control，在connect前设置原有4MiB读写缓冲；统一TCP隧道监听通过net.ListenConfig.Control，在listen前设置，接受连接继承。移除connect/Accept后的重复设置，保留TCP_NODELAY。Linux与Windows各自使用对应socket句柄类型，设置错误向上返回，不静默当作调优成功。',
 '- 请求值未增加，实测内核读写buffer前后均为8MiB；四槽池、smux窗口、UDP五秒策略、协议与全局sysctl保持原值。本项作用于TLS/HTTP客户端及TLS/HTTP/WS共享的TCP监听，未改QUIC路径。Linux性能实测不外推Windows收益。',
 '- 两端相同配置/原VM/精确网络条件、同一客户端及socket采集工具；每条件修改前后各一次。控制器仅增加阶段/版本选择与结果命名，p02_netem、客户端和socket采集脚本保持一致；不是随机交叉或三轮性能统计，不宣称普遍固定倍数，也不替代P01全协议峰值表。',
 '- 修改前主负载连接snd_wnd恒43008B、wscale=11,11；修改后约4MiB、wscale=7,7，延迟轮rwnd_limited累计增量从33960ms降为0。实际RTT仍约80ms，主连接buf仍相同。结合吞吐变化，支持把握手前设置时机确定为本轮窗口受限的修复点，未把TLS加密算力作为根因。',
 '', '## 同条件吞吐及实际窗口','',
 '| 条件 | 前 TCP接收 Mbps | 后 TCP接收 Mbps | 本轮比值 | 前/后 主连接窗口 B | 前/后 窗口受限忙时间 |',
 '| --- | ---: | ---: | ---: | --- | --- |'];
for(const {a,b}of pairs)lines.push(`| ${a.profile==='delay'?'各方向40ms':'无故障'} | ${n(a.receiver_mbps)} | ${n(b.receiver_mbps)} | ${n(b.receiver_mbps/a.receiver_mbps)}× | ${a.primary.snd_wnd_bytes.min} / ${b.primary.snd_wnd_bytes.min}～${b.primary.snd_wnd_bytes.max} | ${pct(a.primary.rwnd_limited_fraction)}% / ${pct(b.primary.rwnd_limited_fraction)}% |`);
lines.push('', 'TCP接收速率来自VM3 iperf结果，单流、3秒省略/20秒稳态；这是经VM4→VM1→专用VM2→VM3的业务TCP。主承载连接按持续inode与ACK字节增量识别，窗口受限之比来自整个观测段累计差，含排空，未冒充精确20秒稳态占比。','',
 '## 请求成功率、尾延迟与剩余问题','',
 '| 条件 | 前/后 小TCP成功/尝试 | 前/后 成功者p99 ms | 前/后 UDP回显/发送 | 前/后 业务TCP发送侧重传 |',
 '| --- | --- | --- | --- | --- |');
for(const {a,b,o,r}of pairs)lines.push(`| ${a.profile==='delay'?'各方向40ms':'无故障'} | ${a.load.tcp_successes}/${a.load.tcp_requests} / ${b.load.tcp_successes}/${b.load.tcp_requests} | ${n(a.load.tcp_response_ms.p99)} / ${n(b.load.tcp_response_ms.p99)} | ${a.load.udp_received}/${a.load.udp_sent} / ${b.load.udp_received}/${b.load.udp_sent} | ${o.measured.bulk.json.end.sum_sent.retransmits} / ${r.measured.bulk.json.end.sum_sent.retransmits} |`);
lines.push('', '- 延迟轮负载期仍4次超时，序号24/28/32/36；另有1次负载预热期失败，未并入40个稳态请求。修改前负载期10次失败且延续至bulk末段。成功者p99变大，需结合更多原先失败的请求变成较慢成功一起阅读，不能声称尾延迟全面改善。',
 '- 四槽中同槽大流的内核发送队列仍可积压约5.67～7.97MB，TCP拥塞窗口/在途有序字节和应用帧调度仍可能影响小请求。不能把本项写成已消除TCP队头阻塞；下一项先定位小请求在哪个阶段/槽等待，再选择是否限制未发送积压或调整调度，避免先重构协议。',
 '- 修改后无故障轮1个UDP未回显保留；入口观测到的2729个报文均已转发且收到回程，无队列/过期/资源丢弃或读写错误，四VM UDP内核错误无增量。尚无逐包抓取证据确认该缺口位置/原因，不归为内容损坏，也不改成零丢包。延迟轮1872/1872回显，收到者内容均一致。',
 '- 表中重传来自VM4业务TCP发送端，不等于TLS物理socket的重传；完整三段socket元数据保留。单轮重传变化不作为独立网络质量或回归因果结论。',
 '', '## 正确性、资源与发布','',
 `- 原VM1 Linux相关回归${release.linux_regression_tests}项通过，覆盖tunnel、forwarder、agent及limiter；Linux/Windows节点构建通过，Windows本机选定TLS相关测试通过。没有运行race或Windows原环境性能测试。`,
 '- 发布后四承载UDP完整内容420包、TCP半关闭12项、双向计费8个已知字节场景全部通过；用户实际扣减1084172B与预期相同，含链式和失败写入。限本项检查，未重跑全P01或小时C，不把旧版本长稳补为新版本验证。',
 '', '| 条件 | 前/后 入口RSS采样峰 MiB | 前/后 专用出口RSS采样峰 MiB |', '| --- | --- | --- |');
for(const {a,b,o,r}of pairs)lines.push(`| ${a.profile==='delay'?'各方向40ms':'无故障'} | ${n(resource(o.folder,'ingress').peak_agent_rss_kib/1024)} / ${n(resource(r.folder,'ingress').peak_agent_rss_kib/1024)} | ${n(resource(o.folder,'egress_fixture').peak_agent_rss_kib/1024)} / ${n(resource(r.folder,'egress_fixture').peak_agent_rss_kib/1024)} |`);
lines.push('', '- 修改后入口为新进程，修改前已有历史负载；RSS下降不能当成内存优化收益。两个专用出口均为新启动的测试进程，本轮约29→33MiB；采样未越既有512MiB测试进程保护线。RSS不含全部内核socket内存，窗口变大允许更多字节在途，不声称零资源代价或长期无泄漏。',
 '- 前后本轮进程CPU与cgroup配对相符、低于整机忙时间；无故障吞吐增加时累计CPU也增加。只保留累计值，不据此承诺CPU余量。C历史CPU记账不一致仍未解释。',
 `- Node SHA256：${release.node_sha256}；离线包：${release.package_sha256}，包内Node哈希与运行文件一致。VM2→VM1及原VM3备用Node均更新；Master仍为${release.master_sha256}，未重复部署。`,
 '- 三机回滚点为/opt/nyanpass/review-backups/P03/node；本机旧Node与旧离线包在release/bin/review/P03/before。正常回滚仅恢复Node/发布包，不回滚业务DB，也不撤回其他既有工作区改动。',
 '- 正式测试及正确性检查结束后再次审计原13规则、发布哈希、配置/计量收敛、五机NIC、路由/qdisc/过滤器；所有自有规则/身份/进程/timer/token已清理。',
 '', '## 证据与下一项','',
 `- 修改前批次：${old.base}；修改后批次：${current.base}。完整原始及失败均保留，不挑最好值。`,
 `- 修改前源码快照及本次窄范围补丁：${change.base}；仅对会话缓冲时机作修改，不把工作区此前差异合入本项说明。`,
 '- 汇总及验证：P03-tcp-trace-summary、P03-tcp-trace-after-summary、P03-window-release-package、P03-window-after-go-tests、P03-after-payload/halfclose/billing、P03-tcp-trace-after-final-audit。均位于benchmarks/2026-10-27/forwarding-review。',
 '- 本检查点之后已按P03-4完成同槽/等待阶段定位、64KiB候选对照和原环境发布验收，见[P03-4结果](P03_SMALL_REQUEST_RESULTS.md)。本页历史数据/失败保留，不补为新版本全量或小时验收。','');
const report=lines.join('\n');assert(!/NaN|undefined|Infinity/.test(report));let columns=0;for(const line of lines){if(!line.startsWith('|')){columns=0;continue}const n=line.split('|').length;if(columns)assert.equal(n,columns);columns=n}
fs.writeFileSync(path.join(root,'docs/P03_TCP_WINDOW_FIX_RESULTS.md'),report);
const proof={accepted:true,scope:'Receive-window timing fix only; remaining small-request and UDP observations retained',all_business_requests_passed:false,before:old.base,after:current.base,
 node_sha256:release.node_sha256,delay_receiver_mbps_before:delayed.a.receiver_mbps,delay_receiver_mbps_after:delayed.b.receiver_mbps,
 delay_tcp_before:delayed.a.load.tcp_successes,delay_tcp_after:delayed.b.load.tcp_successes,delay_tcp_attempts:delayed.b.load.tcp_requests,
 linux_tests:release.linux_regression_tests,payload_packets:420,halfclose_cases:12,billing_cases:8,original_rules:audit.audit.original_rules};
save('P03-window-fix-validation',proof);console.log(JSON.stringify(proof));
