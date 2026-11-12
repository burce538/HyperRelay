const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {read:hostSummary}=require('./analyze_p01_hosts');
const {number,cell}=require('./p01_report_format');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const result=read('P02-weak-matrix-results'),cleanup=read('P02-weak-matrix-cleanup'),pilot=read('P02-weak-pilot-results');
const direct=read('P02-weak-tcp-control-results'),directCleanup=read('P02-weak-tcp-control-cleanup');
assert(result.passed&&cleanup.cleaned&&result.base===cleanup.base&&pilot.passed);assert.equal(result.rows.length,30);
assert(direct.passed&&directCleanup.cleaned&&direct.base===directCleanup.base&&direct.source_matrix===result.base);assert.equal(direct.rows.length,6);
for(const n of ['P02-weak-final-audit','P02-weak-final-nic-health','P02-weak-final-client-audit','P02-weak-final-network']){assert(read(n).passed);assert(fs.statSync(path.join(dir,n+'.json')).mtimeMs>=Math.max(fs.statSync(path.join(dir,'P02-weak-matrix-cleanup.json')).mtimeMs,fs.statSync(path.join(dir,'P02-weak-tcp-control-cleanup.json')).mtimeMs),'Stale audit '+n)}
const manifest=JSON.parse(fs.readFileSync(path.join(result.base,'manifest.json')));
const profiles={baseline:'无故障IFB基线',delay:'各方向40ms',loss:'各方向1%随机丢失',jitter:'各方向20ms/抖动10ms正态',rate:'各方向合计10Mbps'};
const names={tls_simple:'TLS/TCP',quic:'QUIC'};
const finite=(xs,d=2)=>{const v=xs.filter(Number.isFinite);return cell(v,d)+(v.length&&v.length!==xs.length?` (n=${v.length}/${xs.length})`:'')};
function validateNetwork(n){
 assert(n.ifb.length===1);assert(n.ifb[0].ifalias==='nyanpass-review-P02-netem');
 const src=n.role==='ingress'?'192.168.0.206':'192.168.0.235',dst=n.role==='ingress'?'192.168.0.235':'192.168.0.206',port=n.role==='ingress'?'src_port':'dst_port';
 const details=n.ingress_filters.filter(f=>f.options);assert.equal(details.length,2);
 for(const [i,proto]of ['tcp','udp'].entries()){const f=details.find(x=>x.pref===49190+i);assert(f);assert.deepEqual(f.options.keys,{eth_type:'ipv4',ip_proto:proto,src_ip:src,dst_ip:dst,[port]:29190});assert(f.options.actions.every(a=>a.kind==='mirred'&&a.to_dev==='np_p02_ifb'&&a.mirred_action==='redirect'));}
 const q=n.ifb_qdisc.find(q=>q.kind==='netem'&&q.handle==='2919:');assert(q);return q;
}
const analysis=result.rows.map(r=>{
 const control=JSON.parse(zlib.gunzipSync(fs.readFileSync(path.join(r.folder,'control.json.gz'))));assert(control.length>=2);
 assert(!r.measured.corrupt&&r.recovery.summary.recovery.udp_received>0&&r.recovery.summary.recovery.tcp_successes>0);
 const ports=r.proto==='tls_simple'?[19181,19182,19183]:[19184,19185,19186];
 const selected=r.before.results.filter(x=>ports.includes(x.active_port)&&x.state==='running').map(x=>x.rule_id);assert.equal(selected.length,3);
 const ds=selected.map(id=>r.before.diagnostics.rules.find(d=>d.rule_id===id));assert(ds.every(Boolean)&&new Set(ds.map(d=>d.pool_id)).size===1);
 const pool=r.before.diagnostics.pools.find(p=>p.id===ds[0].pool_id);assert(pool&&pool.references===3&&pool.slots.length===4&&pool.slots.every(s=>s.connected));
 assert(control.every(c=>c.ingress.diagnostics.boot_id===r.before.diagnostics.boot_id&&c.egress.diagnostics.boot_id===r.fixture_before.diagnostics.boot_id&&selected.every(id=>c.ingress.diagnostics.rules.find(x=>x.rule_id===id)?.instance===ds.find(x=>x.rule_id===id).instance)));
 const resources=Object.fromEntries(['master','ingress','egress','egress_fixture','target','client'].map(role=>[role,hostSummary(r.folder,role)]));
 const network=[];
 for(const role of ['ingress','egress']){
  const before=r.network_before.find(n=>n.role===role),after=r.network_after.find(n=>n.role===role),b=validateNetwork(before),a=validateNetwork(after);
  assert(before.profile===r.profile);const opt=b.options;
  assert.equal(opt.rate?.rate||0,r.profile==='rate'?1250000:0);assert.equal(opt['loss-random']?.loss||0,r.profile==='loss'?.01:0);
  assert.equal(opt.delay?.delay||0,r.profile==='delay'?.04:r.profile==='jitter'?.02:0);assert.equal(opt.delay?.jitter||0,r.profile==='jitter'?.01:0);
  assert.deepEqual(after.root_qdisc,before.root_qdisc);assert(a.bytes>=b.bytes&&a.packets>=b.packets&&a.drops>=b.drops);
  const samples=[before,...control.map(c=>c.networks.find(n=>n.role===role)),after];
  const qs=samples.map(n=>({time:n.monotonic,q:validateNetwork(n)}));
  const rates=qs.slice(1).map((s,i)=>{const prev=qs[i],dt=s.time-prev.time;return dt>0&&s.q.bytes>=prev.q.bytes?(s.q.bytes-prev.q.bytes)*8/dt/1e6:null}).filter(Number.isFinite);
  network.push({role,matched_bytes:a.bytes-b.bytes,matched_skb:a.packets-b.packets,netem_dropped_skb:a.drops-b.drops,
   sampled_peak_backlog_bytes:Math.max(...qs.map(s=>s.q.backlog)),sampled_peak_qlen:Math.max(...qs.map(s=>s.q.qlen)),
   peak_interval_mbps:rates.length?Math.max(...rates):null,configured_options:b.options});
 }
 assert(network.every(n=>n.matched_skb>0));
 const end=r.measured.bulk?.json?.end,group=r.measured.summary;
 return {proto:r.proto,profile:r.profile,rep:r.rep,folder:r.folder,reused_from:r.reused_from||null,bulk_code:r.measured.bulk?.code,
  bulk_error:r.measured.bulk?.error||null,receiver_mbps:Number.isFinite(end?.sum_received?.bits_per_second)?end.sum_received.bits_per_second/1e6:null,
  sender_mbps:Number.isFinite(end?.sum_sent?.bits_per_second)?end.sum_sent.bits_per_second/1e6:null,retransmits:end?.sum_sent?.retransmits??null,
  phases:group,canary_max_ms:r.canary.max_ms,recovery_verified_within_ms:r.recovery_verified_within_ms,
  recovery_first_udp_from_probe_start_ms:Math.min(...r.recovery.udp_received.map(x=>x.received_seconds*1000)),resources,network,
  paths:{before:r.before.diagnostics.quic,after:r.after.diagnostics.quic,fixture_before:r.fixture_before.diagnostics.quic,fixture_after:r.fixture_after.diagnostics.quic}};
});
const groups=[];
for(const proto of manifest.protocols)for(const profile of manifest.profiles){const rows=analysis.filter(r=>r.proto===proto&&r.profile===profile);assert.equal(rows.length,3);assert.deepEqual(rows.map(r=>r.rep).sort(),[1,2,3]);groups.push({proto,profile,rows})}
const lines=['# P02-B.1 物理隧道弱网实测','','状态：本小项的隔离预检、30轮测量、恢复及清理已完成。MTU/PMTU属于P02-B.2，小时级连续长稳属于P02-C，均未由本报告代替。测量完成不表示所有业务请求达到SLA。',
 '', '## 条件与口径','', '- 继续使用原Master、VM1～VM4、VMXNET3及P02-A五秒版本。原VM2上运行同一Node二进制的限时专用29190端口，使用独立测试身份；原常驻Node保留。与P01原出口进程配置不同，不能直接把本表当作新P01容量表。',
 '- 只有VM1/VM2对端IP与专用TCP/UDP端口29190的接收流量被flower→IFB→netem处理；原root mq/fq_codel、SSH、控制链路和原隧道端口保留。无故障基线同样经过IFB。12秒实际自动回滚pilot通过，每轮有120秒独立清理timer。',
 '- TLS/TCP与QUIC各5条件、每条件3轮，固定协议/条件顺序，未随机化交叉。每轮8秒无bulk（前2秒省略）、23秒单TCP业务不限速负载（3秒省略、20秒稳态）、12秒接收宽限。64B UDP目标100PPS及每0.5秒一次TCP新连接小请求持续到bulk结束；客户端与iperf均固定CPU1。',
 '- “负载”是单TCP业务竞争，不保证全部CPU/链路都饱和；表中同时保留实际TCP收发吞吐、实际探针数及netem队列。池4不等于单业务流被拆成4条物理连接，实际每槽指标在原始快照中保留。',
 '- 表格为每轮指标的中位[最低～最高]，n=3；RTT/响应列是三次各自分位数的统计，不是将全部报文混合后重新算分位数。逐次配对值见附带JSON；各列中位不代表同一次同时取得。',
 '- UDP“未回显”是该发送cohort在观察结束前未收到有效回显，包含网络/应用丢弃及超出宽限的未完成报文；不等于纯链路丢包。收到者RTT分位数不覆盖未收到报文。TCP小请求deadline=3秒，成功者p99必须与成功/总数一起读，不能解释成全部请求的99%保证。',
 '- 时延为双方向各40ms，即约增加80ms往返；抖动为各方向20ms基值、10ms抖动参数、正态分布，不是严格±10ms边界。1%随机丢失、10Mbps均分别施加于两个方向，带宽为每方向整个专用池合计。netem针对skb，受offload/内核计时影响，配置比例不能直接当作应用丢失比例。',
 '', '## 空闲与竞争负载下的UDP探针','', '| 承载 | 条件 | TCP负载接收 Mbps | 空闲UDP p50 ms | 空闲UDP p95 ms | 空闲UDP p99 ms | 负载UDP p50 ms | 负载UDP p95 ms | 负载UDP p99 ms | 负载未回显 % |',
 '| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |'];
for(const g of groups){const q=(phase,p)=>finite(g.rows.map(r=>r.phases[phase].udp_rtt_ms['p'+p]));lines.push(`| ${names[g.proto]} | ${profiles[g.profile]} | ${finite(g.rows.map(r=>r.receiver_mbps))} | ${q('idle',50)} | ${q('idle',95)} | ${q('idle',99)} | ${q('load',50)} | ${q('load',95)} | ${q('load',99)} | ${finite(g.rows.map(r=>r.phases.load.udp_sent?r.phases.load.udp_not_echoed*100/r.phases.load.udp_sent:null),4)} |`)}
lines.push('', '## TCP小请求：成功率与成功者尾部响应','', '| 承载 | 条件 | 空闲3秒内成功/总数（三轮合计） | 空闲成功者p99 ms | 负载3秒内成功/总数（三轮合计） | 负载成功者p99 ms |',
 '| --- | --- | ---: | ---: | ---: | ---: |');
for(const g of groups){const n=p=>g.rows.reduce((s,r)=>s+r.phases[p].tcp_successes,0)+'/'+g.rows.reduce((s,r)=>s+r.phases[p].tcp_requests,0);lines.push(`| ${names[g.proto]} | ${profiles[g.profile]} | ${n('idle')} | ${finite(g.rows.map(r=>r.phases.idle.tcp_response_ms.p99))} | ${n('load')} | ${finite(g.rows.map(r=>r.phases.load.tcp_response_ms.p99))} |`)}
lines.push('', 'TCP请求包含客户端连接到入口、逻辑开流/授权/目标连接和完整64B回显；不是单向网络时延。每轮空闲样本约12个、负载约40个，p99采用排序向下取位，低样本不足以给生产尾延迟保证。超时和连接/读取错误均保留在逐次tcp_results中；未用提高超时来删除失败。',
 '', '## 注入是否生效：两端IFB与独立canary','', '| 承载 | 条件 | 上行netem丢弃skb | 上行采样峰值队列skb | 上行最大相邻采样区间 Mbps | 未匹配canary最大 RTT ms |',
 '| --- | --- | ---: | ---: | ---: | ---: |');
for(const g of groups){const ns=g.rows.map(r=>r.network.find(n=>n.role==='egress'));lines.push(`| ${names[g.proto]} | ${profiles[g.profile]} | ${finite(ns.map(n=>n.netem_dropped_skb),0)} | ${finite(ns.map(n=>n.sampled_peak_qlen),0)} | ${finite(ns.map(n=>n.peak_interval_mbps))} | ${number(Math.max(...g.rows.map(r=>r.canary_max_ms)),4)} |`)}
lines.push('', '“上行”在VM2接收侧计数；每2秒附近的采样间隔用同主机单调时间计算，不跨主机相减。qdisc参数replace可能保留累计计数，因此使用同次before/after差值。TCP重传可使qdisc丢弃数远大于应用未回显数；队列单位skb不等于UDP业务报文。峰值采样可能漏掉短尖峰，最大区间速率不是严格瞬时线速。',
 '', '## 资源与恢复','', '| 承载 | 条件 | 入口RSS采样峰值 MiB | 专用出口RSS采样峰值 MiB | 新探针首个UDP回复距其启动 ms | 控制端验证已恢复的保守耗时上界 ms |',
 '| --- | --- | ---: | ---: | ---: | ---: |');
for(const g of groups)lines.push(`| ${names[g.proto]} | ${profiles[g.profile]} | ${finite(g.rows.map(r=>Number.isFinite(r.resources.ingress.peak_agent_rss_kib)?r.resources.ingress.peak_agent_rss_kib/1024:null))} | ${finite(g.rows.map(r=>Number.isFinite(r.resources.egress_fixture.peak_agent_rss_kib)?r.resources.egress_fixture.peak_agent_rss_kib/1024:null))} | ${finite(g.rows.map(r=>r.recovery_first_udp_from_probe_start_ms),4)} | ${number(Math.max(...g.rows.map(r=>r.recovery_verified_within_ms)),0)} |`);
lines.push('', '恢复使用移除故障后新建的探针及新nonce，旧包不算恢复证据。首回复偏移从新探针启动计时；控制端上界包括移除两端故障、SSH启动、完整5秒恢复窗口和结果返回，不能把它写成故障清除瞬间的精确恢复时延。每轮UDP与TCP均取得新的成功回显。资源覆盖空闲、负载和收尾，原VM2常驻Node另有独立采样，未与专用出口重复合计。短测资源不代替长稳趋势。',
 '', '## 逐次配对吞吐与探针样本','', '| 承载/条件/次数 | TCP实际发送 Mbps | TCP实际接收 Mbps | TCP进程返回码 | 空闲UDP发/收 | 负载UDP发/收 |',
 '| --- | ---: | ---: | ---: | ---: | ---: |');
for(const r of analysis)lines.push(`| ${names[r.proto]} / ${profiles[r.profile]} / ${r.rep} | ${number(r.sender_mbps)} | ${number(r.receiver_mbps)} | ${r.bulk_code} | ${r.phases.idle.udp_sent}/${r.phases.idle.udp_received} | ${r.phases.load.udp_sent}/${r.phases.load.udp_received} |`);
lines.push('', '实际UDP探针速率可由上述发送数÷空闲6秒/稳态负载20秒得到；目标100PPS受固定单核与Python调度影响，未发出的报文不算丢失。iperf返回错误或缺少接收值时显示—及有效n，不补0。未经等负载/随机化和调用栈采样，不将协议排序或某个实现函数写成已证实的唯一原因。 TCP表保留iperf3各端报告的字节/区间速率：省略期、转发缓存和结束排空可使两端计数窗口包含不同批次的数据，部分抖动条件接收速率高于同窗口发送速率；这不是字节守恒对账，也不能据此声称数据放大。该短测平均值不代表全程稳定速率，逐秒原始interval也保留了长时间零发送与突发。');
lines.push('', '## 直接TCP对照：先排除模拟器/内核因素','', '固定时延条件的TLS吞吐下降较大，因此在隧道矩阵清理完毕后，原VM1→VM2同一29190端口另跑直接TCP对照；VM2使用限时iperf3服务，原VM3:5201服务不动。仍固定客户端CPU1，双方socket请求4MiB，与外层TCP的请求值对应，基线/双方向各40ms分别3次。实际socket、每2秒ss -tinm和netem计数完整保存；未修改全机TCP参数。',
 '', '| 直接TCP条件 | 实际发送 Mbps | 接收 Mbps | TCP重传次数 |','| --- | ---: | ---: | ---: |');
for(const profile of ['baseline','delay']){const rr=direct.rows.filter(r=>r.profile===profile);assert.equal(rr.length,3);lines.push(`| ${profiles[profile]} | ${finite(rr.map(r=>r.sender_mbps))} | ${finite(rr.map(r=>r.receiver_mbps))} | ${finite(rr.map(r=>r.retransmits),0)} |`)}
lines.push('', '这个对照用于检查同一物理注入路径能否承载更高的TCP吞吐，不是TLS代码开销的严格差值：它少了VM4→入口与出口→VM3两段和应用探针，且4MiB选项在建连前配置；隧道代码在已有socket上设置缓冲。若差异明显，只能把排查范围收窄到窗口/复用/握手/转发路径，不能不经采样就认定某个函数是唯一原因。');
lines.push('', '## 从实测继续收窄问题','');
for(const proto of manifest.protocols){const g=groups.find(g=>g.proto===proto&&g.profile==='delay'),ok=g.rows.reduce((s,r)=>s+r.phases.load.tcp_successes,0),total=g.rows.reduce((s,r)=>s+r.phases.load.tcp_requests,0);lines.push(`- ${names[proto]}双方向各40ms：TCP负载接收${finite(g.rows.map(r=>r.receiver_mbps))}Mbps，负载期小TCP请求3秒内完成${ok}/${total}。空闲UDP p50为${finite(g.rows.map(r=>r.phases.idle.udp_rtt_ms.p50))}ms，新TCP完整回显p50为${finite(g.rows.map(r=>r.phases.idle.tcp_response_ms.p50))}ms；物理预热不能被描述为每条业务逻辑流零握手。`)}
lines.push('- 接收吞吐、收到者尾延迟与业务成功率是三个不同指标；较快的收到者p99不能抵消未回显/超时。先结合逐次失败序列、每槽流量、qdisc和直接TCP对照，再决定是否需要对窗口、复用公平性或逻辑开流阶段采样。',
 '- 本轮没有据此调整默认池大小、关闭认证或修改传输协议。P03只在有更明确证据后选择优化，并保持同条件前后对照；P02-B.2和长稳仍需独立验收。');
lines.push('', '## 证据、限制及下一项','', `- 原始正式批次：${result.base}`,`- 直接TCP对照：${direct.base}`,`- 自动回滚pilot：${pilot.base}；原始10次隧道RTT中位${number(pilot.tunnel_rtt_ms.median_ms,4)}ms，独立canary最大${number(pilot.canary.max_ms,4)}ms。`,
 '- 各轮保留warmup、before、client、recovery、control gzip、六角色Linux采样、NIC、qdisc及完整result。P02-weak-summary.json保留30次配对摘要与每台资源/路径计数。',
 '- 首次自动回滚因tc概要/明细所有权识别失败，首次矩阵因准备快照未完全就绪而中止；它们的失败/恢复及未齐组数据保留，未纳入正式3次组。准备条件保留严格实例守卫，以同进程采样时间递增和三规则同池就绪确认，不以跨主机时钟比较证明就绪。',
 `- 后一批在带宽组清除故障时发现同种qdisc replace会保留省略的rate参数，造成下一次预热超时。修正为只在自有IFB上删除/新建netem，并逐次校验实际参数；rate→baseline检查确认无残留。正式结果续用${analysis.filter(r=>r.reused_from).length}次完整组数据，来源见manifest/逐次folder；仅同二进制/NIC/CPU/负载、两端实参完全一致、3次齐全且恢复/清理通过者续用。未齐的带宽首轮不续用，3次全重测。此问题属于测试工具，行为可核对[Linux6.1 netem_change](https://raw.githubusercontent.com/torvalds/linux/v6.1/net/sched/sch_netem.c)。`,
 '- 最终P02-weak-final-audit/NIC/client/network均在清理后通过，原13条规则和已发布运行哈希保持；自有测试用户、规则、出口身份、Node fixture、echo、采样、IFB/filter/clsact和timer清理，远端私密token文件删除。',
 '- 只测TLS/QUIC两个家族、64B探针及单TCP竞争流；HTTP/WS、其他包长和UDP大流竞争均没有由本轮推断。Windows宿主未全程采样，物理资源仍共享，固定顺序和三次样本有适用边界。',
 '- [P02-B.2 MTU/PMTU与P02-C长稳继续按路径执行](P02_VALIDATION_PROTOCOL.md)；本轮累计时长不算连续3600秒业务验收。',
 '- netem与接收侧放置的限制见[iproute2手册](https://man7.org/linux/man-pages/man8/tc-netem.8.html)，匹配语义见[flower手册](https://man7.org/linux/man-pages/man8/tc-flower.8.html)。','');
save('P02-weak-summary',{passed:true,scope:'P02-B.1 only; B.2 MTU and C soak pending',base:result.base,manifest,rows:analysis,direct_tcp_control:direct});
fs.writeFileSync(path.join(root,'docs/P02_WEAK_NETWORK_RESULTS.md'),lines.join('\n'));
console.log(JSON.stringify({passed:true,runs:analysis.length,report:'docs/P02_WEAK_NETWORK_RESULTS.md'}));
