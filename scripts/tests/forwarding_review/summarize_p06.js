const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {number:n,cell,routeNames}=require('./p01_report_format');
const hostSamples=require('./analyze_p01_hosts');
function readHost(row,role){
 try{return hostSamples.read(row.folder,role)}catch(e){
  if(row.measurement_complete!==false||e.message!=='Insufficient samples')throw e;
  const samples=require('zlib').gunzipSync(fs.readFileSync(path.join(row.folder,role+'.ndjson.gz'))).toString().trim().split('\n').map(JSON.parse);assert.equal(samples.length,1);
  return {samples:1,window_seconds:0,cpu:null,partial_guard_observation:true,peak_agent_rss_kib:samples[0].agent_process?.rss_kib??null};
 }
}
const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=k=>JSON.parse(fs.readFileSync(path.join(d,k+'.json')));
const phases=['udp','tcp','admission'].map(phase=>{const r=read('P06-'+phase+'-results'),c=read('P06-'+phase+'-cleanup'),a=read('P06-'+phase+'-final-audit');assert(r.passed&&c.cleaned&&a.passed&&c.base===r.base&&a.base===r.base);return r});
// Preserve observations across more than one controlled resume/reset.
for(const phase of phases){
 const used=new Set(phase.rows.map(r=>r.folder)),history=new Map((phase.superseded_rows||[]).map(r=>[r.folder,r])),visited=new Set();let base=phase.base;
 while(base&&!visited.has(base)){visited.add(base);assert(path.resolve(base).startsWith(path.resolve(root,'docs/benchmarks')+path.sep));const manifest=JSON.parse(fs.readFileSync(path.join(base,'manifest.json')));assert.equal(manifest.phase,phase.phase);const p=path.join(base,'progress.json');if(fs.existsSync(p))for(const r of JSON.parse(fs.readFileSync(p)).rows)if(!used.has(r.folder))history.set(r.folder,r);base=manifest.resume_from;}
 phase.superseded_rows=[...history.values()].filter(r=>!used.has(r.folder));
}
const routes=['direct','tls_simple','http','quic','ws'];
const resources=phases.flatMap(p=>p.rows.map(r=>({phase:p.phase,key:r.spec.key,folder:r.folder,hosts:Object.fromEntries(Object.keys(require('./infra').hosts).map(role=>[role,readHost(r,role)])),node_sampled_peak_rss_mib:Object.fromEntries(['ingress','egress'].map(k=>[k,Math.max(...JSON.parse(require('zlib').gunzipSync(fs.readFileSync(path.join(r.folder,'control.json.gz')))).map(x=>x[k].diagnostics.process.rss_bytes))/1024**2]))})));
const resourceMap=new Map(resources.map(r=>[r.folder,r]));
const p99=v=>v===5000?'>1001（溢出）':n(v,1);
function candidates(rows,field){const groups=new Map();for(const r of rows.filter(r=>r.spec.confirmation)){const value=r.spec[field];if(!groups.has(value))groups.set(value,[]);groups.get(value).push(r)}return [...groups].filter(([v,g])=>g.length>=3&&g.every(r=>r.qualified&&r.measurement_complete!==false)).sort((a,b)=>b[0]-a[0])}
const udp=phases[0],tcp=phases[1],admission=phases[2];
const udpPaths=udp.rows.filter(r=>r.spec.route!=='direct').map(r=>({key:r.spec.key,route:r.spec.route,size:r.cfg.size,folder:r.folder,quic_ingress:Object.fromEntries(['datagram_sent','fallback_sent','receive_drops'].map(k=>[k,r.after.diagnostics.quic[k]-r.before.diagnostics.quic[k]])),rules:r.cfg.ports.flatMap(port=>{const id=r.before.results.find(x=>x.active_port===port)?.rule_id,a=r.before.diagnostics.rules.find(x=>x.rule_id===id)?.udp,b=r.after.diagnostics.rules.find(x=>x.rule_id===id)?.udp;if(!a||!b)return [];return [{id,peak_reserved_buffer_bytes:b.peak_buffer_bytes,deltas:Object.fromEntries(['received_packets','forwarded_packets','return_packets','resource_drops','queue_drops','expired_drops','return_expired_drops'].map(k=>[k,b[k]-a[k]]))}]})}));
const acceptedUDP=[],acceptedTCP=[];
const lines=['# P06 原环境容量边界实测','', '容量分别描述UDP速率、TCP持续连接、UDP会话准入。没有把Gbps除以平均流量换算用户数。所有结果限本轮硬件、二进制、负载及保护预算。',
 '', `Node SHA256：\`${read('P03-lowat-release-package').node_sha256}\`；原VM1～VM4、VMXNET3、MTU1500、四槽auto/预热。Go多goroutine发压使用VM4所有vCPU；VM3为四个SO_REUSEPORT UDP worker及独立TCP连接回显，原iperf3/Nginx不动。每阶段前后审计原版本、13规则、NIC、临时身份/监听/进程。`,
 '', '## UDP速率工作点','', '64个源，64/1400B，双向完整回显；每轮包含64个UDP会话建立，不另行预建UDP会话，物理池需要时用合法TCP回显预热并核对四槽。初始准入/鉴权成本计入该轮，不能称为排除建会话成本的纯稳态最大PPS。先逐级15秒发送，再对边界附近档位各做3次30秒确认，另3秒接收宽限。通过准则：实发≥目标95%、未回显≤0.1%、收到者p99 RTT≤100ms、内容/重复/socket错误为0。下表选三轮均满足的最高已测点，给出三轮中位数 [最低～最高]，不是绝对最大PPS。',
 '', '| 路径 | 包长 B | 已确认目标 PPS | 实际发送 PPS | 有效回显 PPS | 未回显 % | 收到者p99上界 ms | 入口RSS采样峰值 MiB |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |'];
for(const route of routes)for(const size of [64,1400]){const all=udp.rows.filter(r=>r.spec.route===route&&r.spec.size===size),best=candidates(all,'pps')[0];assert(all.length,'Missing UDP path');if(!best){lines.push(`| ${routeNames[route]} | ${size} | 无三轮确认点 | — | — | — | — | — |`);continue}const [pps,g]=best;acceptedUDP.push({route,size,target_pps:pps,rows:g.map(r=>r.folder),lower_bound_only:!all.some(r=>r.spec.pps>pps)});lines.push(`| ${routeNames[route]} | ${size} | ${pps}${!all.some(r=>r.spec.pps>pps)?'（下限）':''} | ${cell(g.map(r=>r.measured.actual_send_pps),0)} | ${cell(g.map(r=>r.measured.received/r.cfg.seconds),0)} | ${cell(g.map(r=>r.loss_percent),4)} | ${cell(g.map(r=>r.measured.rtt_ms.p99_upper),1)} | ${cell(g.map(r=>resourceMap.get(r.folder).node_sampled_peak_rss_mib.ingress))} |`)}
lines.push('','### QUIC实际提交通道','','| 包长 B | 入口Datagram提交 | 入口Stream回退提交 | 本轮观测 |','| --- | ---: | ---: | --- |');
 for(const size of [64,1400]){const g=udpPaths.filter(r=>r.route==='quic'&&r.size===size),d=g.reduce((n,r)=>n+r.quic_ingress.datagram_sent,0),f=g.reduce((n,r)=>n+r.quic_ingress.fallback_sent,0);lines.push(`| ${size} | ${d} | ${f} | ${d&&!f?'原生Datagram':f&&!d?'伴随Stream回退':d&&f?'混合':'无提交证据'} |`)}
 lines.push('','计数汇总所测探测/确认窗口，仅表示入口提交，不等于端到端送达；本轮64B/1400B均为原生Datagram，不以历史大包回退解释本轮差异。默认auto实际选择受已学习的路径能力影响，其他包长/MTU条件未在本项补测。');
 lines.push('', '未回显是发送成功但未在接收宽限前收到有效回显，包含两方向、应用排队/丢弃和端点限制，不等于单段网卡丢包。收到者RTT不覆盖缺失包。直连与隧道在不同阶段串行运行、未随机交叉，宿主负载未严格隔离。未达到目标输入的轮次如实列为不满足条件，不归因于转发节点。',
 '', 'QUIC使用auto模式，64B与1400B的实际承载计数保存在P06-udp-path-counters.json。Datagram提交不等于送达；大包的伴随Stream回退也不能写成原生Datagram吞吐。物理池与协议进程计数可能包含原规则活动，不与30秒业务计数强行逐包相减。',
 '', '## TCP持续连接工作点','', '每连接每秒64B完整回显，200连接/秒建连，建连后保持20秒；候选工作点重复3次30秒。全部连接必须建立并在保持阶段存活，无socket/内容错误，成功者p99 RTT≤100ms。这是小消息持续连接容量，不是每条连接同时跑满带宽。',
 '', '| 路径 | 已确认连接数 | 三轮保持期最低存活 | 成功者p99上界 ms | 入口RSS采样峰值 MiB | 出口RSS采样峰值 MiB |',
 '| --- | ---: | ---: | ---: | ---: | ---: |');
for(const route of routes){const all=tcp.rows.filter(r=>r.spec.route===route),best=candidates(all,'flows')[0];assert(all.length,'Missing TCP path');if(!best){lines.push(`| ${routeNames[route]} | 无三轮确认点 | — | — | — | — |`);continue}const [flows,g]=best;acceptedTCP.push({route,connections:flows,rows:g.map(r=>r.folder),lower_bound_only:!all.some(r=>r.spec.flows>flows&&r.measurement_complete!==false)});const rss=k=>cell(g.map(r=>resourceMap.get(r.folder).node_sampled_peak_rss_mib[k]));lines.push(`| ${routeNames[route]} | ${flows}${!all.some(r=>r.spec.flows>flows&&r.measurement_complete!==false)?'（下限）':''} | ${cell(g.map(r=>r.measured.hold_min_active),0)} | ${cell(g.map(r=>r.measured.rtt_ms.p99_upper),1)} | ${rss('ingress')} | ${rss('egress')} |`)}
lines.push('', 'TCP原始工具JSON的actual_send_pps以保持时长作分母、累计消息含建连阶段，该字段不作为TCP速率，本表不展示它；连接存活/错误和保持期RTT独立核对。原Node RSS达到1GiB即停止当前负载，原VM不以OOM寻找绝对极限。触发保护的轮次是删失观测，不是完整业务失败率样本，不用部分计数冒充完成测量；释放自有规则后等待RSS回落再继续。RSS包含共享原规则及运行时驻留内存，串行测试的保护触发也受此前回收状态影响，不能把触发时连接数认作协议硬上限；更高档仅有保护删失时，已确认点明确记为下限。Go发压/目标夹具各限768MiB、32768FD。',
 '', '## UDP会话准入','', '| 测试 | 次数 | 独立源数 | 收到过有效回显的源数 | 收到者p99上界 ms | 暂停后回收 |','| --- | ---: | ---: | ---: | ---: | --- |');
for(const route of routes.filter(r=>r!=='direct')){const g=admission.rows.filter(r=>r.spec.route===route&&!r.spec.global);const expected=route==='quic'?400:1024;assert(g.length===3&&g.every(r=>r.measured.opened===expected));lines.push(`| ${routeNames[route]}单规则 | 3 | 1100 | ${cell(g.map(r=>r.measured.opened),0)} | ${cell(g.map(r=>r.measured.rtt_ms.p99_upper),1)} | 通过 |`)}
const global=admission.rows.filter(r=>r.spec.global);assert(global.length===3&&global.every(r=>r.measured.opened===4096));lines.push(`| TLS五规则/同入口进程 | 3 | 4200 | ${cell(global.map(r=>r.measured.opened),0)} | ${cell(global.map(r=>r.measured.rtt_ms.p99_upper),1)} | 通过 |`);
lines.push('', '1024/4096是入口UDP转发器的每规则/进程配置预算；TLS/HTTP/WS本轮确认单规则1024。QUIC未覆盖quic-go v0.64.1默认每物理连接100个并发双向流，四槽共享池先受400限制，TCP/UDP逻辑通道共同消耗它；因此QUIC低于1024预算，不把预算当作已建立保证。已用400/401 TCP边界和1100源UDP低速接入核对。准入计数与低延迟工作点是两项判定：本轮4096源组收到者p99为158～855ms，含建会话及端点开销，不满足此前100ms的速率工作点准则。低速建会话不代表4096会话同时满速/长期低延迟，也不等于4096个真实账户；qualified字段在准入轮次仅沿用速率判定，不代替单独准入断言。',
 '', '## 全部负载点与失败/保护记录','', '| 阶段/条件 | 目标PPS或连接数 | 是否完整测量 | 是否满足工作点准则 | 实际UDP发送PPS | 发送/有效回显 | socket错误 | 收到者p99（桶上界/溢出）ms | 停止原因 |',
 '| --- | ---: | --- | --- | ---: | ---: | ---: | ---: | --- |');
for(const p of phases)for(const r of p.rows)lines.push(`| ${p.phase}/${r.spec.key} | ${r.spec.kind==='udp'?r.cfg.pps:r.cfg.flows} | ${r.measurement_complete===false?'部分':'是'} | ${p.phase==='admission'?'准入单独验收':r.qualified?'是':'否'} | ${r.spec.kind==='udp'?n(r.measured.actual_send_pps,0):'—'} | ${r.measured.sent}/${r.measured.received} | ${r.measured.socket_errors} | ${p99(r.measured.rtt_ms.p99_upper)} | ${r.stopped_by_guard||'—'} |`);
lines.push('', 'RTT直方图为1ms桶上界，最大值另外存原始浮点，超过1001ms合并到尾部溢出桶，原JSON标记5000不视为可靠延迟上界。主机资源按1秒采样，Node控制快照另含API/SSH耗时，保护检查并非严格每秒或硬RSS上限，峰值可能超调；五机整体CPU/内核计数、规则/池/Go数据和每轮配对原值保留在JSON，不据此解释旧CPU差异。所有失败和保护轮次均保留，不以最高吞吐的一轮替换范围。',
 '', '## 原始证据与范围','', ...phases.map(p=>`- ${p.phase}：\`${p.base}\``),
 '- 汇总、逐轮资源及最终审计：`benchmarks/2026-10-27/forwarding-review/P06-*.json`。预演与失败批次独立保留。',
 '- P05为单向iperf吞吐，本项为回显速率/持续连接/准入；三者不可直接互换。P04另验新版3660秒连续长稳。',
 '- MTU恢复、历史CPU差异、旧UDP单包缺口继续暂缓。本项不将旧问题写成已解决。',
 '', '[补测路径与判定标准](P04_P05_P06_VALIDATION_PATH.md) · [新版峰值表](P05_BENCHMARK_RESULTS.md)','');
const superseded=phases.flatMap(p=>(p.superseded_rows||[]).map(r=>({phase:p.phase,...r})));
 if(superseded.length){lines.push('','## 保留的先前基线观测（不参与工作点选择）','','WS曾在沿用前序负载的进程中触发RSS保护，连接已清零、Go堆约16～17MiB但RSS约1.2GiB，300秒内未降到继续阈值；原因未归因；WS独立新基线的8192保护轮随后在300秒内回到阈值并完成4096确认，不能将不同基线混为同一回收结论。只读smaps快照中匿名透明大页占驻留内存的大部分，LazyFree/Swap为0，此信息尚不足以归因。经原规则/结算审计后，同一二进制逐台重启入口/出口Node，RSS约27MiB；重启后补测QUIC边界并重测WS，旧进程的WS点不参与工作点选择，旧点如下。QUIC原1024档等先前点也保留，不用新400/401结果删除它们。该RSS现象不能仅凭小堆认定全部内存已回收，也不能仅凭RSS认定堆对象泄漏。','', 'TCP的opened只表示发压端到入口的connect成功，隧道后续建立可能失败；不能把它当作目标持续连接数，另列保持阶段最低存活。保护中断且尚未进入保持阶段时不填0冒充测量。','', '| 原条件 | 发压端connect成功数 | 保持期最低存活 | 原判定 | 来源 |','| --- | ---: | ---: | --- | --- |');for(const r of superseded)lines.push(`| ${r.spec.key} | ${r.measured.opened} | ${r.measured.hold_samples?r.measured.hold_min_active:'—'} | ${r.stopped_by_guard|| (r.qualified?'满足当轮准则':'不满足')} | ${r.folder} |`);}
 const report=path.join(root,'docs/P06_CAPACITY_RESULTS.md'),text=lines.join('\n');assert(!/NaN|undefined|Infinity/.test(text));fs.writeFileSync(report,text);
save('P06-superseded-observations',{passed:true,rows:superseded,scope:'Retained prior observations, excluded from working-point selection after explicit fresh-baseline/refined-boundary testing.'});save('P06-udp-path-counters',{passed:true,rows:udpPaths,scope:'Selected stable-rule deltas and lifetime reserved-buffer peak; Node-wide QUIC deltas may include original rules and do not establish end-to-end packet attribution.'});save('P06-resources',{passed:true,rows:resources});save('P06-summary',{passed:true,report,bases:phases.map(p=>({phase:p.phase,base:p.base})),udp:acceptedUDP,tcp:acceptedTCP,admission_runs:admission.rows.length,selected_rows:phases.reduce((n,p)=>n+p.rows.length,0),superseded_rows:superseded.length,all_rows:phases.reduce((n,p)=>n+p.rows.length,0)+superseded.length});console.log(JSON.stringify({passed:true,report,udp_points:acceptedUDP.length,tcp_points:acceptedTCP.length}));
