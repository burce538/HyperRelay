const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {number:n}=require('./p01_report_format');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=k=>JSON.parse(fs.readFileSync(path.join(dir,k+'.json')));
const s=read('P04-soak-summary'),r=read('P04-soak-results'),c=read('P04-soak-cleanup'),a=read('P04-soak-final-audit'),v=read('P04-soak-artifact-validation');
assert(s.passed&&r.passed&&r.business_checks_passed&&c.cleaned&&a.passed&&v.passed&&[r,c,a,v].every(x=>x.base===s.base));
const names={tls_simple:'TLS/TCP',http:'HTTP（裸TCP+smux）',quic:'QUIC',ws:'WS'};
const roles={master:'Master',ingress:'VM1入口Node',egress:'VM2原Node',egress_fixture:'VM2专用Node',target:'VM3目标',client:'VM4发压'};
const time=ms=>new Intl.DateTimeFormat('sv-SE',{timeZone:'Asia/Shanghai',dateStyle:'short',timeStyle:'medium'}).format(ms);
const steadyFailures=s.udp.reduce((sum,u)=>sum+s.phases[u.name].steady.udp_not_echoed+s.phases[u.name].steady.tcp_errors,0);
const steadyUDPMissing=s.udp.reduce((sum,u)=>sum+s.phases[u.name].steady.udp_not_echoed,0),steadyTCPFailures=steadyFailures-steadyUDPMissing;
const steadyUDPLocalErrors=s.udp.reduce((sum,u)=>sum+s.phases[u.name].steady.udp_send_errors+s.phases[u.name].steady.udp_recv_errors,0);
const zeroTargetMet=steadyFailures===0&&steadyUDPLocalErrors===0;
const incidentFile=path.join(dir,'P04-first-soak-target-buffer-incident.json');
const incident=fs.existsSync(incidentFile)?JSON.parse(fs.readFileSync(incidentFile)):null;
const relativeLink=f=>path.relative(path.join(root,'docs'),f).split(path.sep).join('/');
const targetBuffers=r.target.udp_sockets||{};
if(incident)for(const [file,sha]of Object.entries(incident.files_sha256))assert.equal(require('crypto').createHash('sha256').update(fs.readFileSync(path.join(incident.archive,file))).digest('hex'),sha,'Archived first run changed: '+file);
if(r.config.target_udp_receive_buffer_bytes)for(const port of [53531,53534])assert(targetBuffers[port].actual_receive_bytes>=r.config.target_udp_receive_buffer_bytes);
const lines=['# P04 新版本3660秒连续长稳结果','',`状态：完整测量、原始对账和清理完成；稳定区间UDP未回显${steadyUDPMissing}、TCP请求失败${steadyTCPFailures}，零稳定缺失目标${zeroTargetMet?'达到':'未达到'}。测量完成不等于全部业务目标通过。`,
 '',`Node SHA256：\`${read('P03-lowat-release-package').node_sha256}\`。原Master及VM1～VM4，VMXNET3、MTU1500。105秒预演独立验收，不累加正式时长。`,
 '', `正式发送${s.duration_seconds}秒，另12秒接收宽限；128个UDP源（四协议各32×10PPS、1200B）和16条持续TCP流（各64KiB/秒）同时运行。四槽auto/预热，VM4固定CPU1。专用出口使用原VM2上的同一Node二进制和自有身份/29190端口；原常驻Node、13条规则、iperf3和Nginx保留。`,
 '', `发送窗口：${time(s.start_wall_ms)} 至 ${time(s.end_send_wall_ms)}（Asia/Shanghai）；收到有效新消息的逐流跨度由VM4自身单调时间核对，不以多轮累计代替连续运行。`,
 '', '## 业务结果','','UDP未回显包含计划事件，收到者分位数不含缺失包；TCP失败包含更新与重启。稳定区间排除启动60秒和事件窗口，窗口由VM4同机单调时间划定。',
 '', '| 协议 | UDP发送/有效回显 | UDP未回显 | 收到者p99/最大RTT ms | 稳定区间UDP未回显 | TCP尝试/成功 | TCP失败 | 成功者p99/最大 ms | 稳定区间TCP失败 |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |'];
for(const u of s.udp){const t=s.tcp.find(t=>t.name===u.name),p=s.phases[u.name].steady;lines.push(`| ${names[u.name]} | ${u.sent}/${u.received} | ${u.not_echoed} | ${n(u.rtt.p99,3)}/${n(u.rtt.max,3)} | ${p.udp_not_echoed} | ${t.attempts}/${t.success} | ${t.errors} | ${n(t.rtt.p99,3)}/${n(t.rtt.max,3)} | ${p.tcp_errors} |`)}
lines.push('',`稳定区间UDP本地发送/接收错误合计${steadyUDPLocalErrors}；发送失败不会计入成功发送的分母，因此单独列出并纳入稳定区间验收。全程各协议错误与重复如下，事件阶段的错误不自动写成稳定缺口。`,'',
 '| 协议 | UDP本地发送错误 | UDP本地接收错误 | UDP内容错误 | UDP重复 | UDP回显RTT>2s | TCP内容错误 |','| --- | ---: | ---: | ---: | ---: | ---: | ---: |');
for(const u of s.udp)lines.push(`| ${names[u.name]} | ${u.send_errors} | ${u.recv_errors} | ${u.corrupt} | ${u.duplicate} | ${u.late} | ${r.client.tcp[u.name].corrupt} |`);
const errorWindows=[];
for(const [name,phases]of Object.entries(s.phases))for(const [window,p]of Object.entries(phases))if(p.udp_send_errors||p.udp_recv_errors)errorWindows.push(`${names[name]}的${window}窗口：发送${p.udp_send_errors}、接收${p.udp_recv_errors}`);
lines.push('',errorWindows.length?'本地UDP错误发生窗口（源端单调时间）：'+errorWindows.join('；')+'。':'各窗口本地UDP发送/接收错误均为0。',
 '', 'TCP的64KiB/秒为目标节奏：每流串行请求，单次3秒超时，超时会占用并跳过计划时隙；因此按实际尝试数计算失败率，未发出的时隙不补成成功请求。');
lines.push('',...s.tcp.map(t=>`${names[t.name]}：实际尝试${t.attempts}，调度跳过${r.client.tcp_flows.filter(f=>f.name===t.name).reduce((n,f)=>n+f.schedule_skips,0)}。`));
lines.push('','### 两端计数对照','','目标计数为收到完整有效消息时记录，先于回显提交；不强行令目标收到数等于客户端有效回复数。差值仅划分到达目标前/目标收到后到有效回复的范围，不能据此定位单一机器或函数。','',
 '| 协议 | 源UDP发送 | 目标UDP收到 | 源有效UDP回显 | 目标前差值 | 目标收到至回复差值 | TCP尝试/目标收到/源成功 |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: |');
for(const x of s.target_checks.endpoint_counts)lines.push(`| ${names[x.name]} | ${x.udp_sent} | ${x.udp_target_received} | ${x.udp_client_received} | ${x.udp_before_target_gap} | ${x.udp_target_to_reply_gap} | ${x.tcp_attempts}/${x.tcp_target_received}/${x.tcp_client_success} |`);
if(Object.keys(targetBuffers).length){
 lines.push('','### 测试接收端缓冲','','仅对原VM3本轮拥有的回显socket设置SO_RCVBUF，不修改全局sysctl或转发程序。Linux读回值含内核加倍的记账开销，按实际读回值记录，不将请求值当实际值。','',
  '| 目标UDP端口 | 请求接收缓冲 bytes | 实际读回 bytes |','| --- | ---: | ---: |');
 for(const [port,b]of Object.entries(targetBuffers))lines.push(`| ${port} | ${b.requested_receive_bytes} | ${b.actual_receive_bytes} |`);
 const targetResource=s.resources.find(x=>x.role==='target');
 lines.push('',`本轮VM3整机UDP接收缓冲错误增量为${targetResource.udp_rcvbuf_errors}，发送缓冲错误增量为${targetResource.udp_sndbuf_errors}；整机计数包含该主机全部socket，不能仅凭0或非0认定某条转发路径的交付。`);
}
if(incident&&s.base!==incident.original_base){
 lines.push('','### 首轮结果与复测条件','','首轮完整3660秒长稳的稳定区间UDP未回显90包，TCP失败0。目标VM3专用53531回显socket的接收缓冲实际为212,992字节，socket丢弃累计90，整机Udp.RcvbufErrors也增加90；两次递增27和63与源端两批稳定缺口数量一致。这些计数将首轮缺口定位到测试回显端接收缓冲丢弃，不据此判定转发框架丢包。',
  '',`首轮原始数据、报告及派生文件均保留，SHA256清单见[首轮缓冲事件记录](${relativeLink(incidentFile)})，完整[首轮报告](${relativeLink(path.join(incident.archive,'P04_SOAK_RESULTS.md'))})。本次仅为专用回显socket请求4MiB接收缓冲，重新完成105秒预演和本报告连续长稳；生产Node/Master版本及全局网络参数未变。两次运行独立统计，不合并时长或择取分段。`);
}
lines.push('','## 事件与恢复','','1200秒更新TLS UDP目标，1800秒更新QUIC TCP目标，2400秒仅SIGKILL本轮专用出口；systemd配置RestartSec=8秒，实际自动重启一次。既有TCP会失败并重建，未承诺故障无损。',
 '', '| 协议 | UDP更新窗口未回显/TCP失败 | TCP更新窗口未回显/TCP失败 | 重启窗口未回显/TCP失败 | 全部UDP流新回复恢复 s | 全部TCP流新回复恢复 s |',
 '| --- | ---: | ---: | ---: | ---: | ---: |');
for(const u of s.udp){const p=s.phases[u.name],x=s.recovery.find(x=>x.name===u.name),e=k=>p[k].udp_not_echoed+'/'+p[k].tcp_errors,b=v=>n(v.seconds_after_command_completed,3)+'～'+n(v.seconds_after_request,3);lines.push(`| ${names[u.name]} | ${e('udp_update')} | ${e('tcp_update')} | ${e('fault')} | ${b(x.udp_all_flow_recovery)} | ${b(x.tcp_all_flow_recovery)} |`)}
lines.push('','恢复上下界来自VM4请求/命令完成标记到最后一个流的新发送消息有效回复，包含发包周期和握手。排除故障前旧消息；未用人工重建进程补成自动恢复。',
 '', '## 资源与连续性','','| 角色 | 进程段时长 s | RSS采样峰值 MiB | 首300秒RSS中位 | 末300秒RSS中位 | 末600秒RSS拟合 MiB/min |',
 '| --- | ---: | ---: | ---: | ---: | ---: |');
for(const x of s.resources)for(const p of x.process_segments)lines.push(`| ${roles[x.role]||x.role} | ${n(p.window_seconds,1)} | ${n(p.peak_rss_mib)} | ${n(p.first_300s_median_mib)} | ${n(p.last_300s_median_mib)} | ${n(p.last_600s_rss_slope_mib_per_min,4)} |`);
lines.push('',`VM4逐秒进度最大间隔${n(s.continuity.client_max_gap_seconds,3)}秒、调度最大迟到${n(s.continuity.client_scheduler_stall_max_seconds*1000,3)}ms，无检测到的时钟跳变。Windows宿主采样${s.continuity.windows_samples}份、窗口${n(s.continuity.windows_window_seconds,1)}秒。逐包UDP原始记录${s.raw_udp_records}条、TCP请求记录${s.raw_tcp_records}条；汇总计数与原始文件逐项一致。`,
 '', '专用出口按两个进程段分别统计；重启后的RSS下降不能作为消除泄漏的证据。采样峰值可能漏掉尖峰。历史CPU记账差异仍暂缓，本报告不据此推算CPU余量；新原始计数独立保留。',
 '', '原VM2常驻Node本轮未承载专用测试流量，不能与专用Node互换RSS。VM3/VM4保留整机计数，未单独采集Python进程RSS，表格不以0补齐缺失项。',
 '', '## 结论范围','',
 `- 在本报告负载、时长和计划事件下，稳定区间UDP未回显${steadyUDPMissing}、TCP失败${steadyTCPFailures}；零稳定缺失目标${zeroTargetMet?'达到':'未达到，保留未定位现象，不据此认定代码缺陷或直接归因网络'}。逐流恢复、内容、资源预算、连续性和最终环境清理均完成核对。内存走势只覆盖本轮观测时段，不外推任意负载/任意时长无泄漏。`,
 '- 本轮沿用旧P02-C的固定持续负载，不是满峰值运行一小时。P05峰值、P06容量边界和本项长稳是不同测试条件，不合并成一个未实测的承诺；P06观察到的高并发RSS回收现象也未由本轮覆盖或解释。',
 '- QUIC运行中降低MTU后的恢复、历史CPU差异、旧UDP单包缺口继续暂缓。',
 '', `原始目录：\`${s.base}\`。汇总及审计：\`benchmarks/2026-10-27/forwarding-review/P04-soak-*.json\`。`,
 '', '[补测路径](P04_P05_P06_VALIDATION_PATH.md) · [旧版长稳](P02_SOAK_RESULTS.md)','');
const file=path.join(root,'docs/P04_SOAK_RESULTS.md'),text=lines.join('\n');assert(!/NaN|undefined|Infinity/.test(text));fs.writeFileSync(file,text);
save('P04-soak-report-validation',{passed:true,measurement_complete:true,acceptance_passed:zeroTargetMet,zero_stable_failures_target_met:zeroTargetMet,base:s.base,steady_failures:steadyFailures+steadyUDPLocalErrors,steady_udp_missing:steadyUDPMissing,steady_tcp_errors:steadyTCPFailures,steady_udp_local_errors:steadyUDPLocalErrors,udp_records:s.raw_udp_records,tcp_records:s.raw_tcp_records,target_udp_socket_buffers:targetBuffers,first_run_archive_verified:!!incident,report:file});console.log(JSON.stringify({passed:true,measurement_complete:true,acceptance_passed:zeroTargetMet,report:file}));
// Prevent an older serial controller from marking the original zero-loss target passed.
if(!zeroTargetMet)process.exitCode=2;
