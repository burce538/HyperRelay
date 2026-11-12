const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {read:hostSummary}=require('./analyze_p01_hosts');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=name=>JSON.parse(fs.readFileSync(path.join(dir,name+'.json')));
const result=read('P02-resource-results'),cleanup=read('P02-resource-cleanup');
assert(result.passed&&cleanup.cleaned&&result.base===cleanup.base);assert.equal(result.runs.length,5);
for(const name of ['P02-A-final-audit','P02-A-final-nic-health','P02-A-final-client-audit']){assert(read(name).passed);assert(fs.statSync(path.join(dir,name+'.json')).mtimeMs>=fs.statSync(path.join(dir,'P02-resource-cleanup.json')).mtimeMs,'Stale final audit: '+name)}
const ownerID=JSON.parse(fs.readFileSync(path.join(result.base,'ownership.json'))).rule_id;
const rows=result.runs.map(r=>{
 const control=JSON.parse(zlib.gunzipSync(fs.readFileSync(path.join(r.folder,'control.json.gz'))));
 const snapshots=control.map(s=>s.diagnostics);
 // The recorded owning rule is the one whose instance matches this run.
 const owner=r.after.diagnostics.rules.find(x=>x.udp&&x.rule_id===ownerID&&x.instance===r.before.diagnostics.rules.find(y=>y.rule_id===ownerID)?.instance);
 assert(owner?.udp);const u=owner.udp;
 const ruleSamples=control.map(s=>s.diagnostics.rules.find(x=>x.rule_id===owner.rule_id)?.udp).filter(Boolean);
 assert(ruleSamples.length);assert(ruleSamples.every(x=>x.queued_buffer_bytes<=32*1024*1024&&x.peak_buffer_bytes<=32*1024*1024&&x.sessions<=1024&&x.pending<=128));
 assert(snapshots.every(d=>d.udp_buffer_bytes<=128*1024*1024&&d.udp_sessions<=4096));
 if(r.mode==='burst'){assert.equal(r.measured.sent,2000);assert(u.queue_drops>0)}
 if(r.mode==='sustained'){assert.equal(r.measured.sent,60000);assert(u.resource_drops>0);assert(r.observed.peak_queued_buffer_bytes>=31*1024*1024)}
 if(r.mode==='sessions'){assert.equal(r.measured.sent,1100);assert.equal(r.measured.received,1024);assert.equal(r.observed.peak_sessions,1024);assert.equal(u.resource_drops,76)}
 const reclaimed=JSON.parse(fs.readFileSync(path.join(result.base,'reclaimed-'+r.rep+'.json'))).diagnostics;
 assert.equal(reclaimed.udp_buffer_bytes,0);assert.equal(reclaimed.udp_sessions,0);
 const hosts=Object.fromEntries(['master','ingress','egress','target','client'].map(role=>[role,hostSummary(r.folder,role)]));
 const peak=field=>Math.max(...snapshots.map(d=>d.process[field]));
 return {mode:r.mode,rep:r.rep,folder:r.folder,measured:r.measured,observed:r.observed,queue_wait_samples:u.queue_wait_samples,queue_wait_ns:u.queue_wait_ns,
  ingress_process:{sampled_peak_heap_bytes:peak('heap_bytes'),sampled_peak_goroutines:peak('goroutines')},hosts,reclaimed:{udp_buffer_bytes:0,udp_sessions:0}};
});
const f=(n,d=2)=>Number.isFinite(n)?n.toFixed(d):'—';
const lines=['# P02-A：资源、缓冲与过载实测','','状态：5秒策略实施前的旧版资源/socket检查点，当时等待期限策略尚未确认。后续修改、发布及验收见[P02五秒策略结果](P02_PACKET_AGE_RESULTS.md)。测试日期2026-10-28，沿用P01运行版本和原五台主机；本检查点仅发布限时测试工具，未改转发二进制。',
 '', '## 条件与结果','', 'TLS/TCP承载UDP，1200B，原VM4→VM1→VM2→VM3。突发/持续条件仅在自有规则设置1000字节/秒、双向共用的策略限速，初始令牌桶最小64KiB；该测试刻意制造慢服务，不是吞吐基准或物理网络限速。客户端固定CPU1。',
 '', '| 条件 | 实发/回显包数 | 观测峰值会话 | 观测峰值排队包 | 规则生命周期buffer峰值 MiB | queue drops | resource drops | 已收到回显RTT p99 ms |',
 '| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |'];
for(const r of rows)lines.push(`| ${{burst:'1秒突发',sustained:'30秒四源持续过载',sessions:'1100源准入'}[r.mode]} / ${r.rep} | ${r.measured.sent}/${r.measured.received} | ${r.observed.peak_sessions} | ${r.observed.peak_queued_packets} | ${f(r.observed.peak_rule_lifetime_buffer_bytes/1048576,4)} | ${r.observed.queue_drops} | ${r.observed.resource_drops} | ${f(r.measured.rtt_ms.p99)} |`);
lines.push('', '- 短突发三轮全部达到队列丢弃；持续过载触及32MiB预算附近后按资源预算丢弃，单次用量包括正在处理及入队中的buffer，并不只等于排队包数。没有通过扩大队列掩盖过载。',
 '- 解除自有规则限速后，1100个独立源端口实际接纳1024个，收到1024份正确回显，另外76次资源拒绝；会话保持期间观察到1024活跃会话。每源只发一包，这是单规则准入/存活验证，不能证明1024个高PPS会话或1024名用户同时满载可用。',
 '- 所有已收到回显均通过长度/内容校验；未回显包含应用丢弃和观察窗结束时尚未完成的报文，不能把not_echoed统一写成链路丢失。突发观察宽限5秒、持续宽限10秒；RTT分位数只统计收到者，不覆盖未收到报文。',
 '- 每轮暂停后均实际回收至UDP逻辑buffer=0、session=0，结算后才进入下一轮。Go运行时可能保留已释放对象的RSS，逻辑释放不等于立刻归还全部物理内存。',
 '', '## 实际socket与资源采样','', `监听socket SO_RCVBUF/SO_SNDBUF实测均${result.socket.read_bytes}/${result.socket.write_bytes}字节；两个设置调用均无错误。请求各16MiB，读取值各32MiB，按Linux内核socket缓冲返回口径解释；它独立于Go规则32MiB/进程128MiB的buffer预算，不应相加声称总内存只有128MiB。`,
 '', '| 条件 | 入口RSS采样峰值 MiB | 入口heap采样峰值 MiB | 入口goroutine采样峰值 | 入口内核RcvbufErrors增量 | 目标RcvbufErrors增量 |',
 '| --- | ---: | ---: | ---: | ---: | ---: |');
for(const r of rows)lines.push(`| ${r.mode}/${r.rep} | ${f(r.hosts.ingress.peak_agent_rss_kib/1024)} | ${f(r.ingress_process.sampled_peak_heap_bytes/1048576)} | ${r.ingress_process.sampled_peak_goroutines} | ${r.hosts.ingress.udp_receive_buffer_errors} | ${r.hosts.target.udp_receive_buffer_errors} |`);
lines.push('', '主机约1秒、Node诊断约3秒采样；峰值可能漏掉短尖峰，资源窗口含准备/收尾，不能直接按固定30秒计算每包成本。进程指标包含原规则，单规则buffer生命周期峰值比瞬时采样更完整。进程128MiB预算及4096会话上限本轮仅核对代码、验证采样未突破，没有制造足够多规则/会话去触及这两个进程上限。',
 '', '## 等待时间：已确认的边界','', '持续限速条件下，已收到报文RTT p99约35.25秒，排队、正反向共享限速及回显等待均包含在RTT内，不能把它全部归为入口排队。代码没有独立的UDP报文排队过期策略；建连10秒和会话空闲GC不能限制持续活跃源的旧报文等待。',
 '', '本轮过载条件的queue_wait_max计数为0，不能据此声称队列无等待：当前仅每64个入站包抽样，在观察窗内被发送器处理的报文可能没有抽样标记。收到回显的实测RTT与该指标分别保留，0不能补成真实最大时延。后续需按确认的默认时效策略处理过期包，并核对限速等待、已开始发送和协议分帧失败时的清理边界。',
 '', '## 证据与清理','', `- 本次批次：${result.base}`,
 '- 每轮client.stdout.json、control.json.gz、五主机NDJSON、nic-after.json、result.json及暂停回收快照均保留。',
 '- 统一摘要：benchmarks/2026-10-27/forwarding-review/P02-resource-analysis.json；首两次测试工具错误及清理记录单独归档，未纳入这5组结果。',
 '- 最终audit、NIC、VM4残余进程核查另存本阶段检查点；自有用户/规则/fixture/采样单元清理结果为P02-resource-cleanup.json。',
 '- [执行方案](P02_VALIDATION_PROTOCOL.md) · [推进记录](FORWARDING_REVIEW_EXECUTION_LOG.md)','');
save('P02-resource-analysis',{passed:true,scope:'resource/socket subchecks only; waiting deadline unresolved',base:result.base,rows});
fs.writeFileSync(path.join(root,'docs/P02_RESOURCE_RESULTS.md'),lines.join('\n'));
console.log(JSON.stringify({passed:true,runs:rows.length,report:'docs/P02_RESOURCE_RESULTS.md',waiting_deadline_accepted:false}));
