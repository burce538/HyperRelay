const fs=require('fs'),path=require('path'),zlib=require('zlib'),readline=require('readline'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {number,median}=require('./p01_report_format');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const result=read('P04-soak-results'),cleanup=read('P04-soak-cleanup'),audit=read('P04-soak-final-audit');
assert(result.passed&&cleanup.cleaned&&audit.passed&&[cleanup,audit].every(x=>x.base===result.base));
const base=result.base,cfg=result.config,duration=result.duration_seconds,client=result.client;
assert(duration>=3600&&client.execution_passed&&!client.cancelled&&!client.clock_discontinuities.length);
assert.deepEqual(client,JSON.parse(fs.readFileSync(path.join(base,'result.json'))));
const meta=JSON.parse(fs.readFileSync(path.join(base,'client-metadata.json')));
assert.deepEqual(meta.config,cfg);assert(meta.udp_record_bytes===28&&meta.start_monotonic_ns===client.start_monotonic_ns);
const names=cfg.protocols.map(p=>p.name),labels={tls_simple:'TLS/TCP',http:'HTTP（裸TCP+smux）',quic:'QUIC',ws:'WS'};
const events=fs.readFileSync(path.join(base,'events.jsonl'),'utf8').trim().split('\n').map(JSON.parse);
assert.deepEqual(events,result.events);
const offset=ns=>(ns-client.start_monotonic_ns)/1e9;
const starts=Object.fromEntries(events.filter(e=>e.phase==='requested').map(e=>[e.name,offset(e.monotonic_ns)]));
assert(Object.keys(starts).length===3&&starts.udp_update<starts.tcp_update&&starts.tcp_update<starts.fault);
function phase(t){
 if(t>=starts.fault-3&&t<starts.fault+60)return 'fault';
 if(t>=starts.tcp_update-3&&t<Math.min(starts.tcp_update+30,starts.fault-3))return 'tcp_update';
 if(t>=starts.udp_update-3&&t<Math.min(starts.udp_update+30,starts.tcp_update-3))return 'udp_update';
 return t<Math.min(60,starts.udp_update-3)?'startup':'steady';
}
const phaseNames={startup:'启动',steady:'稳定区间',udp_update:'UDP目标更新窗口',tcp_update:'TCP目标更新窗口',fault:'出口重启及恢复窗口'};
class Bag{
 constructor(){this.blocks=[];this.length=0}
 push(v){const j=this.length%65536;if(!j)this.blocks.push(new Float64Array(65536));this.blocks.at(-1)[j]=v;this.length++}
 quantiles(){if(!this.length)return {n:0,p50:null,p95:null,p99:null,max:null};const out=new Float64Array(this.length);for(let i=0;i<this.blocks.length;i++)out.set(this.blocks[i].subarray(0,Math.min(65536,this.length-i*65536)),i*65536);out.sort();const q=p=>out[Math.floor((out.length-1)*p)];return {n:out.length,p50:q(.5),p95:q(.95),p99:q(.99),max:out.at(-1)}}
}
const phaseStats=Object.fromEntries(names.map(n=>[n,Object.fromEntries(Object.keys(phaseNames).map(p=>[p,{udp_sent:0,udp_received:0,udp_late:0,udp_send_errors:0,udp_recv_errors:0,tcp_attempts:0,tcp_success:0,tcp_errors:0,udp_rtt:new Bag(),tcp_rtt:new Bag()}]))]));
async function* jsonLines(file){const lines=readline.createInterface({input:fs.createReadStream(file).pipe(zlib.createGunzip()),crlfDelay:Infinity});for await(const line of lines)if(line.trim())yield JSON.parse(line)}
const quantiles=a=>{if(!a.length)return {p50:null,p95:null,p99:null,max:null};const b=[...a].sort((a,b)=>a-b);const q=p=>b[Math.floor((b.length-1)*p)];return {p50:q(.5),p95:q(.95),p99:q(.99),max:b.at(-1)}};
const nsPerSeq=Math.ceil(duration*cfg.udp_pps)+16;
const sendTimes=new Float64Array(cfg.udp_total_sources*nsPerSeq),receivedBits=new Uint8Array(Math.ceil(cfg.udp_total_sources*nsPerSeq/8));
const faultUpper=offset(events.find(e=>e.name==='fault'&&e.phase==='command_completed').monotonic_ns);
const udpFlows=Array.from({length:cfg.udp_total_sources},(_,id)=>({id,name:names[Math.floor(id/cfg.udp_sources_per_protocol)],sent:0,received:0,first_send:null,last_send:null,last_reply:null,last_send_reply:null,max_gap:0,highest:-1,out_of_order:0,first_fresh_after_fault:null}));
const udp=names.map(n=>({name:n,sent:0,received:0,late:0,send_errors:0,recv_errors:0,corrupt:0,duplicate:0,rtt:new Bag()}));
async function decodeUDP(){
 let carry=Buffer.alloc(0),records=0;
 for await(const chunk of fs.createReadStream(path.join(base,'udp-events.bin.gz')).pipe(zlib.createGunzip())){
  const data=carry.length?Buffer.concat([carry,chunk]):chunk,limit=data.length-data.length%28;
  for(let i=0;i<limit;i+=28){
   records++;const type=data[i],pi=data[i+1],fid=data.readUInt16LE(i+2),seq=data.readUInt32LE(i+4),now=Number(data.readBigUInt64LE(i+8)),sent=Number(data.readBigUInt64LE(i+16)),detail=data.readUInt32LE(i+24);
   assert(pi<names.length&&fid<cfg.udp_total_sources&&pi===Math.floor(fid/cfg.udp_sources_per_protocol));
   const s=udp[pi],f=udpFlows[fid],t=offset(sent||now),p=phaseStats[s.name][phase(t)];
   if(type===1){assert(seq<nsPerSeq&&detail===cfg.udp_size&&t>=0&&t<duration+.01);const key=fid*nsPerSeq+seq;assert(sendTimes[key]===0);sendTimes[key]=sent;s.sent++;f.sent++;p.udp_sent++;f.first_send??=t;f.last_send=t;}
   else if(type===2){
    assert(seq<nsPerSeq&&detail===cfg.udp_size&&now>=sent);const key=fid*nsPerSeq+seq;assert(sendTimes[key]===sent,'Reply lacks matching send');const byte=key>>3,bit=1<<(key&7);assert(!(receivedBits[byte]&bit),'Unique reply duplicated');receivedBits[byte]|=bit;
    const rtt=(now-sent)/1e6,reply=offset(now);s.received++;f.received++;p.udp_received++;s.rtt.push(rtt);p.udp_rtt.push(rtt);if(rtt>2000){s.late++;p.udp_late++}
    if(seq<f.highest)f.out_of_order++;f.highest=Math.max(f.highest,seq);if(f.last_reply!==null)f.max_gap=Math.max(f.max_gap,reply-f.last_reply);f.last_reply=reply;f.last_send_reply=Math.max(f.last_send_reply||0,t);if(t>=faultUpper&&f.first_fresh_after_fault===null)f.first_fresh_after_fault=reply;
   }else if(type===3){s.send_errors++;p.udp_send_errors++}else if(type===4){s.recv_errors++;p.udp_recv_errors++}else if(type===5)s.corrupt++;else if(type===6)s.duplicate++;else throw Error('Unknown UDP event '+type);
  }
  carry=data.subarray(limit);
 }
 assert(carry.length===0);
 for(const s of udp){const original=client.udp[s.name];for(const k of ['sent','received','late','send_errors','recv_errors','corrupt','duplicate'])assert.equal(s[k],original[k],s.name+' UDP '+k);s.rtt=s.rtt.quantiles();s.not_echoed=s.sent-s.received;s.sent_pps=s.sent/duration;s.receive_mbps=s.received*cfg.udp_size*8/duration/1e6;}
 for(const f of udpFlows){const original=client.udp_flows.find(x=>x.id===f.id);assert(f.last_send-f.first_send>=3600);assert(f.first_fresh_after_fault!==null);for(const k of ['sent','received','out_of_order']){if(k!=='out_of_order')assert.equal(f[k],original[k])}assert(Math.abs(f.max_gap-original.max_gap)<1e-6);assert(f.last_send_reply>=duration-10)}
 return records;
}
const tcp=Object.fromEntries(names.map(n=>[n,{name:n,attempts:0,success:0,errors:0,fresh:0,bytes_written:0,bytes_received:0,error_types:{},rtt:new Bag()}]));
const tcpFlows=Array.from({length:cfg.tcp_total_streams},(_,i)=>({id:cfg.udp_total_sources+i,name:names[Math.floor(i/cfg.tcp_streams_per_protocol)],attempts:0,success:0,last_reply:null,max_gap:0,first_success_send:null,last_success_send:null,first_fresh_after_fault:null}));
async function decodeTCP(){
 let count=0;
 for await(const r of jsonLines(path.join(base,'tcp-events.jsonl.gz'))){count++;const s=tcp[r.proto],f=tcpFlows[r.flow-cfg.udp_total_sources];assert(s&&f&&f.name===r.proto&&r.end_ns>=r.start_ns);const t=offset(r.start_ns),p=phaseStats[r.proto][phase(t)];assert(t>=0&&t<duration+.01);s.attempts++;f.attempts++;p.tcp_attempts++;s.bytes_written+=r.bytes_written;s.bytes_received+=r.bytes_received;if(r.fresh)s.fresh++;
  if(r.success){assert(r.bytes_written===cfg.tcp_size&&r.bytes_received===cfg.tcp_size);s.success++;f.success++;p.tcp_success++;const reply=offset(r.end_ns),rtt=(r.end_ns-r.start_ns)/1e6;s.rtt.push(rtt);p.tcp_rtt.push(rtt);if(f.last_reply!==null)f.max_gap=Math.max(f.max_gap,reply-f.last_reply);f.last_reply=reply;f.first_success_send??=t;f.last_success_send=t;if(t>=faultUpper&&f.first_fresh_after_fault===null)f.first_fresh_after_fault=reply;}
  else{s.errors++;p.tcp_errors++;const key=(r.error||'unknown').split(':')[0];s.error_types[key]=(s.error_types[key]||0)+1;}
 }
 for(const s of Object.values(tcp)){const original=client.tcp[s.name];for(const k of ['attempts','success','errors','bytes_written','bytes_received'])assert.equal(s[k],original[k],s.name+' TCP '+k);assert.equal(s.fresh,original.fresh_connections);s.rtt=s.rtt.quantiles();s.success_mbps=s.success*cfg.tcp_size*8/duration/1e6;}
 for(const f of tcpFlows){const original=client.tcp_flows.find(x=>x.id===f.id);assert.equal(f.success,original.success);assert(f.last_success_send-f.first_success_send>=3600&&f.last_success_send>=duration-10&&f.first_fresh_after_fault!==null);// Client flow summary takes its timestamp just before final event bookkeeping.
  assert(Math.abs(f.max_gap-original.max_gap)<.0001)}
 return count;
}
function lineCPU(lines){return Object.fromEntries(lines.map(l=>{const [k,...v]=l.trim().split(/\s+/);return [k,v.map(Number)]}))}
function slope(rows,key){if(rows.length<2)return null;const origin=rows[0].t,ts=rows.map(x=>(x.t-origin)/60),vs=rows.map(x=>x[key]);const mt=ts.reduce((a,b)=>a+b,0)/ts.length,mv=vs.reduce((a,b)=>a+b,0)/vs.length;let num=0,den=0;for(let i=0;i<ts.length;i++){num+=(ts[i]-mt)*(vs[i]-mv);den+=(ts[i]-mt)**2}return den?num/den:null}
async function linuxResource(role){
 let first,last,prior,count=0,gap=0,unavailable=0;const processes=new Map();
 for await(const r of jsonLines(path.join(base,role+'.ndjson.gz'))){first??=r;last=r;count++;if(prior)gap=Math.max(gap,r.monotonic-prior.monotonic);prior=r;const a=r.agent_process;if(a?.unavailable)unavailable++;if(a&&!a.unavailable){if(!processes.has(a.pid))processes.set(a.pid,[]);processes.get(a.pid).push({t:r.monotonic,rss:a.rss_kib/1024})}}
 assert(count>3600&&last.monotonic-first.monotonic>=3600);const ca=lineCPU(first.cpu),cb=lineCPU(last.cpu),cpu={};
 for(const k of Object.keys(cb)){if(!ca[k])continue;const d=cb[k].slice(0,8).map((v,i)=>v-ca[k][i]),total=d.reduce((a,b)=>a+b,0);assert(total>0);cpu[k]={user_pct:(d[0]+d[1])*100/total,kernel_pct:(d[2]+d[5]+d[6])*100/total,softirq_pct:d[6]*100/total,steal_pct:d[7]*100/total};}
 const segments=[...processes].map(([pid,rows])=>{const begin=rows[0].t,end=rows.at(-1).t;return {pid,window_seconds:end-begin,samples:rows.length,peak_rss_mib:Math.max(...rows.map(x=>x.rss)),first_300s_median_mib:median(rows.filter(x=>x.t<begin+300).map(x=>x.rss)),last_300s_median_mib:median(rows.filter(x=>x.t>end-300).map(x=>x.rss)),last_600s_rss_slope_mib_per_min:slope(rows.filter(x=>x.t>end-600),'rss')}});
 const delta=(table,key)=>typeof first.snmp?.[table]?.[key]==='number'&&typeof last.snmp?.[table]?.[key]==='number'?last.snmp[table][key]-first.snmp[table][key]:null;
 return {role,samples:count,window_seconds:last.monotonic-first.monotonic,max_sample_gap_seconds:gap,unavailable_process_samples:unavailable,cpu,process_segments:segments,udp_in_errors:delta('Udp','InErrors'),udp_rcvbuf_errors:delta('Udp','RcvbufErrors'),udp_sndbuf_errors:delta('Udp','SndbufErrors'),tcp_retransmits:delta('Tcp','RetransSegs')};
}
async function controls(){
 let count=0,previous,maxGap=0,maxBuffers=0,maxSessions=0,maxTCP=0;const ids=new Set(JSON.parse(fs.readFileSync(path.join(base,'ownership.json'))).rules.map(r=>r.id)),boots={ingress:new Set(),fixture:new Set()},series={ingress:[],fixture:[]},instances={};
 for await(const r of jsonLines(path.join(base,'control.ndjson.gz'))){count++;const t=r.client.elapsed_seconds;if(previous!==undefined)maxGap=Math.max(maxGap,t-previous);previous=t;const a=r.ingress.diagnostics,b=r.egress?.diagnostics;boots.ingress.add(a.boot_id);if(b)boots.fixture.add(b.boot_id);assert(a.udp_buffer_bytes<=128*1024**2);maxBuffers=Math.max(maxBuffers,a.udp_buffer_bytes);const own=a.rules.filter(x=>ids.has(x.rule_id));maxSessions=Math.max(maxSessions,own.reduce((s,x)=>s+(x.udp?.sessions||0),0));maxTCP=Math.max(maxTCP,own.reduce((s,x)=>s+x.tcp_connections,0));for(const x of own){if(x.udp)assert(x.udp.queued_buffer_bytes<=32*1024**2);(instances[x.rule_id]??=new Set()).add(x.instance)}
  for(const [key,d]of [['ingress',a],['fixture',b]])if(d){const p=d.process;series[key].push({t,boot:d.boot_id,rss:p.rss_available?p.rss_bytes/1024**2:null,heap:p.heap_bytes/1024**2,goroutines:p.goroutines,alloc:p.total_alloc_bytes,gc:p.gc_count,cpu:p.cpu_seconds})}
 }
 assert(boots.ingress.size===1&&boots.fixture.size===2&&maxSessions>=128&&maxTCP>=16);
 const summaries={};for(const [key,rows]of Object.entries(series)){summaries[key]=[...new Set(rows.map(x=>x.boot))].map(boot=>{const a=rows.filter(x=>x.boot===boot),first=a[0],last=a.at(-1),late=a.filter(x=>x.t>last.t-600);return {boot,first_elapsed:first.t,last_elapsed:last.t,peak_rss_mib:Math.max(...a.map(x=>x.rss).filter(Number.isFinite)),peak_heap_mib:Math.max(...a.map(x=>x.heap)),peak_goroutines:Math.max(...a.map(x=>x.goroutines)),steady_first_300s_heap_mib:median(a.filter(x=>x.t>Math.max(60,first.t)&&x.t<Math.max(60,first.t)+300).map(x=>x.heap)),last_300s_heap_mib:median(a.filter(x=>x.t>last.t-300).map(x=>x.heap)),last_600s_heap_slope_mib_per_min:slope(late,'heap'),last_600s_goroutine_min:Math.min(...late.map(x=>x.goroutines)),last_600s_goroutine_max:Math.max(...late.map(x=>x.goroutines)),cpu_seconds_observed:last.cpu-first.cpu,gc_delta:last.gc-first.gc,total_alloc_delta_bytes:last.alloc-first.alloc}})}
 return {frames:count,max_sample_gap_seconds:maxGap,peak_live_udp_buffer_bytes:maxBuffers,peak_own_udp_sessions:maxSessions,peak_own_tcp_connections:maxTCP,instances:Object.fromEntries(Object.entries(instances).map(([k,v])=>[k,[...v]])),process:summaries};
}
async function continuity(){let count=0,first,last,previous,gap=0;for await(const r of jsonLines(path.join(base,'intervals.jsonl.gz'))){first??=r;last=r;count++;if(previous)gap=Math.max(gap,r.elapsed_seconds-previous.elapsed_seconds);previous=r;assert(!r.clock_discontinuities.length)}assert(last.elapsed_seconds-first.elapsed_seconds>=3600&&gap<2);const windows=fs.readFileSync(path.join(base,'windows.ndjson'),'utf8').trim().split('\n').map(JSON.parse);const wg=windows.slice(1).map((r,i)=>(r.time_ms-windows[i].time_ms)/1000);return {client_samples:count,client_window_seconds:last.elapsed_seconds-first.elapsed_seconds,client_max_gap_seconds:gap,client_scheduler_stall_max_seconds:client.scheduler_stall_max_seconds,windows_samples:windows.length,windows_window_seconds:(windows.at(-1).time_ms-windows[0].time_ms)/1000,windows_max_gap_seconds:Math.max(...wg),windows_errors:windows.filter(x=>x.error).length,windows_cpu_median_pct:median(windows.map(x=>x.cpu_busy_pct).filter(Number.isFinite)),windows_cpu_peak_pct:Math.max(...windows.map(x=>x.cpu_busy_pct).filter(Number.isFinite)),windows_min_free_mib:Math.min(...windows.map(x=>x.free_physical_kib/1024).filter(Number.isFinite))}}
async function main(){
 const raw_udp_records=await decodeUDP(),raw_tcp_records=await decodeTCP(),resources=[];
 const missing=[],missing_phases={};
 for(let flow=0;flow<cfg.udp_total_sources;flow++)for(let seq=0;seq<nsPerSeq;seq++){
  const key=flow*nsPerSeq+seq,sent=sendTimes[key];if(!sent||(receivedBits[key>>3]&(1<<(key&7))))continue;
  const elapsed=offset(sent),name=names[Math.floor(flow/cfg.udp_sources_per_protocol)],window=phase(elapsed);
  missing.push({name,flow,seq,send_elapsed_seconds:elapsed,phase:window});missing_phases[window]=(missing_phases[window]||0)+1;
 }
 assert.equal(missing.length,udp.reduce((n,u)=>n+u.not_echoed,0));missing.sort((a,b)=>a.send_elapsed_seconds-b.send_elapsed_seconds||a.flow-b.flow);
 save('P04-soak-missing-udp',{base,source:'Paired source send timestamps and unique receive bitmap after the configured receive grace; no attribution by endpoint-clock subtraction.',total:missing.length,phase_counts:missing_phases,rows:missing});
 for(const role of ['master','ingress','egress','egress_fixture','target','client'])resources.push(await linuxResource(role));
 const control=await controls(),time=await continuity();
 for(const ps of Object.values(phaseStats))for(const p of Object.values(ps)){p.udp_not_echoed=p.udp_sent-p.udp_received;assert(p.udp_not_echoed>=0);p.udp_rtt=p.udp_rtt.quantiles();p.tcp_rtt=p.tcp_rtt.quantiles()}
 const target=result.target.stats,endpoint_counts=[];for(const n of names){const u=Object.entries(target).filter(([k,v])=>v.kind==='udp'&&k.endsWith(':'+n)).reduce((s,[k,v])=>s+v.packets,0),t=Object.entries(target).filter(([k,v])=>v.kind==='tcp'&&k.endsWith(':'+n)).reduce((s,[k,v])=>s+v.packets,0);assert(u>=client.udp[n].received,'A unique UDP echo must have a target receive');assert(t>=client.tcp[n].success&&t<=client.tcp[n].attempts,'TCP endpoint counters outside attempt/success bounds');endpoint_counts.push({name:n,udp_sent:client.udp[n].sent,udp_target_received:u,udp_client_received:client.udp[n].received,udp_before_target_gap:client.udp[n].sent-u,udp_target_to_reply_gap:u-client.udp[n].received,tcp_attempts:client.tcp[n].attempts,tcp_target_received:t,tcp_client_success:client.tcp[n].success,tcp_target_not_confirmed_by_client:t-client.tcp[n].success})}
 const recovery=names.map(n=>{const u=udpFlows.filter(x=>x.name===n),t=tcpFlows.filter(x=>x.name===n),bounds=flows=>{const latest=Math.max(...flows.map(x=>x.first_fresh_after_fault));return {first_new_reply_all_flows_elapsed:latest,seconds_after_command_completed:latest-faultUpper,seconds_after_request:latest-starts.fault}};return {name:n,udp_max_reply_gap_seconds:Math.max(...u.map(x=>x.max_gap)),tcp_max_reply_gap_seconds:Math.max(...t.map(x=>x.max_gap)),udp_all_flow_recovery:bounds(u),tcp_all_flow_recovery:bounds(t)}});
 const summary={passed:true,base,duration_seconds:duration,start_wall_ms:client.start_wall_ms,end_send_wall_ms:client.start_wall_ms+duration*1000,raw_udp_records,raw_tcp_records,udp,tcp:Object.values(tcp),phases:phaseStats,recovery,continuity:time,resources,control,events:events.map(e=>({...e,elapsed_seconds:offset(e.monotonic_ns)})),target_checks:{endpoint_counts,per_protocol_udp_matches_client:endpoint_counts.every(x=>x.udp_target_received===x.udp_client_received),per_protocol_tcp_matches_client:endpoint_counts.every(x=>x.tcp_target_received===x.tcp_client_success),scope:'Target counters record received requests before echo submission; differences from valid client replies are outcomes, not forced-equality integrity requirements.',udp_old_to_new_target_gap_seconds:target['53534:tls_simple'].first_monotonic-target['53531:tls_simple'].last_monotonic,tcp_old_to_new_target_gap_seconds:target['53535:quic'].first_monotonic-target['53533:quic'].last_monotonic},limits:{full_load:false,max_users_measured:false,mtu_hot_change:'deferred by explicit user request',actual_udp_sources:128,actual_tcp_streams:16}};
 save('P04-soak-summary',summary);console.log(JSON.stringify({passed:true,raw_udp_records,raw_tcp_records,udp:udp.map(x=>({name:x.name,sent:x.sent,received:x.received,p99:x.rtt.p99,steady_not_echoed:phaseStats[x.name].steady.udp_not_echoed})),tcp:Object.values(tcp).map(x=>({name:x.name,success:x.success,errors:x.errors,steady_errors:phaseStats[x.name].steady.tcp_errors})),recovery,resource:resources.map(x=>({role:x.role,window:x.window_seconds,segments:x.process_segments})),continuity:time,go:control.process}));
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
