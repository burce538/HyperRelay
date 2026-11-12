const fs=require('fs'),path=require('path'),zlib=require('zlib');
const {root,save}=require('./infra');
const hosts=require('./analyze_p01_hosts');
const {deriveRow}=require('./normalize_p01_results');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=name=>JSON.parse(fs.readFileSync(path.join(dir,name+'.json')));
const delta=(a,b,key)=>Number.isFinite(a?.[key])&&Number.isFinite(b?.[key])?b[key]-a[key]:null;
const counters=(a,b)=>Object.fromEntries(Object.keys(b||{}).filter(k=>typeof b[k]==='number'&&!k.endsWith('_bytes')&&!k.includes('peak')).map(k=>[k,delta(a,b,k)]));
function range(xs){xs=xs.filter(Number.isFinite).sort((a,b)=>a-b);return xs.length?{min:xs[0],median:xs[Math.floor(xs.length/2)],max:xs.at(-1)}:null}
function node(row,key){
 const before=(key==='ingress'?row.before:row.outBefore).diagnostics,after=(key==='ingress'?row.after:row.outAfter).diagnostics;
 if(before.boot_id!==after.boot_id)throw Error('Process changed in accepted row');
 const samples=JSON.parse(zlib.gunzipSync(fs.readFileSync(path.join(row.folder,'control.json.gz'))));
 const processes=samples.flatMap(x=>x[key]?.diagnostics?.boot_id===before.boot_id?[x[key].diagnostics.process]:[]);
 const seconds=(after.sampled_at_ms-before.sampled_at_ms)/1000;
 return {window_seconds:seconds,cpu_cores_average:seconds>0?delta(before.process,after.process,'cpu_seconds')/seconds:null,
  allocated_bytes:delta(before.process,after.process,'total_alloc_bytes'),gc_count:delta(before.process,after.process,'gc_count'),gc_pause_ns:delta(before.process,after.process,'gc_pause_ns'),
  sampled_heap_peak_bytes:Math.max(before.process.heap_bytes,after.process.heap_bytes,...processes.map(p=>p.heap_bytes)),
  sampled_goroutine_peak:Math.max(before.process.goroutines,after.process.goroutines,...processes.map(p=>p.goroutines)),
  quic_deltas:Object.fromEntries(['datagram_sent','datagram_received','fallback_sent','fallback_received','fallback_size','fallback_other','fallback_errors','stream_only_channels','receive_drops','target_write_errors'].map(k=>[k,delta(before.quic,after.quic,k)])),
  quic_size_deltas:Object.fromEntries(['datagram_sizes','fallback_sizes'].map(k=>[k,after.quic[k]?.map((v,i)=>Number.isFinite(before.quic[k]?.[i])?v-before.quic[k][i]:null)]))};
}
function summarizeRow(row){
 const roles=Object.fromEntries(['master','ingress','egress','target','client'].map(role=>[role,hosts.read(row.folder,role)]));
 const port=Number(row.command[row.command.indexOf('-p')+1]);
 const id=row.spec.route==='direct'?null:row.before.results.find(r=>r.active_port===port)?.rule_id;
 const before=row.before.diagnostics.rules.find(r=>r.rule_id===id),after=row.after.diagnostics.rules.find(r=>r.rule_id===id);
 if(id!==null&&(!before||!after||before.instance!==after.instance))throw Error('Selected rule not stable');
 const pool=before?.pool_id?row.before.diagnostics.pools.find(p=>p.id===before.pool_id):null;
 const afterPool=pool?row.after.diagnostics.pools.find(p=>p.id===pool.id):null;
 return {spec:row.spec,rep:row.rep,folder:row.folder,stats:deriveRow(row).stats,collected_stats:row.stats,hosts:roles,
  nodes:{ingress:node(row,'ingress'),egress:node(row,'egress')},
  rule:id===null?null:{id,instance:before.instance,udp:before.udp&&after.udp?{
   deltas:counters(before.udp,after.udp),received_bytes:delta(before.udp,after.udp,'received_bytes'),forwarded_bytes:delta(before.udp,after.udp,'forwarded_bytes'),return_bytes:delta(before.udp,after.udp,'return_bytes'),
   final_queued_packets:after.udp.queued_packets,final_queued_buffer_bytes:after.udp.queued_buffer_bytes,
   instance_peak_buffer_bytes:after.udp.peak_buffer_bytes,queue_wait_sample_mean_ms:delta(before.udp,after.udp,'queue_wait_samples')>0?delta(before.udp,after.udp,'queue_wait_ns')/delta(before.udp,after.udp,'queue_wait_samples')/1e6:null,
   instance_queue_wait_max_ms:after.udp.queue_wait_max_ns/1e6,socket:after.udp.socket}:null},
  pool:pool&&afterPool?{id:pool.id,slots:pool.slots.map((s,i)=>({slot:s.slot,opens:delta(s,afterPool.slots[i],'opens'),read_bytes:delta(s,afterPool.slots[i],'read_bytes'),write_bytes:delta(s,afterPool.slots[i],'write_bytes'),open_errors:delta(s,afterPool.slots[i],'open_errors'),timeouts:delta(s,afterPool.slots[i],'timeouts')}))}:null};
}
function main(){
 const phases=['core','modes'].map(phase=>({phase,result:read('P01-'+phase+'-results')}));
 for(const {phase,result}of phases)if(!result.passed)throw Error(phase+' is incomplete');
 const rows=phases.flatMap(({phase,result})=>{
  const progress=JSON.parse(fs.readFileSync(path.join(result.base,'progress.json')));
  return progress.rows.map(r=>{
   if(!r.valid)throw Error('Invalid row in completed phase');
   return {phase,...summarizeRow(JSON.parse(fs.readFileSync(path.join(r.folder,'result.json'))))};
  });
 });
 const conditions=[...new Set(rows.map(r=>r.spec.key))].map(key=>{
  const group=rows.filter(r=>r.spec.key===key);if(group.length!==5)throw Error('Incomplete group '+key);
  return {key,repetitions:group.length,receiver_mbps:range(group.map(r=>r.stats.receiver_mbps)),sender_mbps:range(group.map(r=>r.stats.sender_mbps)),
   ingress_cpu_cores:range(group.map(r=>r.nodes.ingress.cpu_cores_average)),egress_cpu_cores:range(group.map(r=>r.nodes.egress.cpu_cores_average)),
   ingress_sampled_rss_mib:range(group.map(r=>Number.isFinite(r.hosts.ingress.peak_agent_rss_kib)?r.hosts.ingress.peak_agent_rss_kib/1024:null)),egress_sampled_rss_mib:range(group.map(r=>Number.isFinite(r.hosts.egress.peak_agent_rss_kib)?r.hosts.egress.peak_agent_rss_kib/1024:null)),
   ingress_queue_drops:range(group.map(r=>r.rule?.udp?.deltas.queue_drops)),ingress_queue_wait_sample_mean_ms:range(group.map(r=>r.rule?.udp?.queue_wait_sample_mean_ms)),
   client_udp_send_buffer_errors:range(group.map(r=>r.hosts.client.udp_send_buffer_errors)),target_udp_receive_buffer_errors:range(group.map(r=>r.hosts.target.udp_receive_buffer_errors)),
   ingress_quic_datagrams_sent:range(group.map(r=>r.nodes.ingress.quic_deltas.datagram_sent)),ingress_quic_fallbacks_sent:range(group.map(r=>r.nodes.ingress.quic_deltas.fallback_sent))};
 });
 save('P01-resources',{passed:true,scope:'Whole sampler windows; process diagnostics sampled about every 3s. Node-wide/pool metrics can include original rules. UDP rule counters are selected by active port and stable instance. Peaks/max wait are lifetime of this instance, including preparatory activity; queue wait mean uses counter deltas. No profiling-derived exclusive bottleneck claim.',conditions,rows});
 const n=v=>v?`${v.median.toFixed(2)} (${v.min.toFixed(2)}–${v.max.toFixed(2)})`:'—';
 const lines=['# P01 资源与路径计数','',
  '每格为5次的中位数（最低–最高）。CPU为该Node诊断采样窗口内消耗的平均核数，1.0约等于占用一核，不是整机百分比；RSS是每秒采样捕获的峰值，不是连续峰值。测量窗口含省略/收尾，不能直接除以30秒有效负载计算每包开销。',
  '', '| 条件 | 实际发送 Mbps | 入口平均核数 | 出口平均核数 | 入口RSS MiB | 出口RSS MiB |', '| --- | --- | --- | --- | --- | --- |'];
 for(const r of conditions)lines.push(`| ${r.key} | ${n(r.sender_mbps)} | ${n(r.ingress_cpu_cores)} | ${n(r.egress_cpu_cores)} | ${n(r.ingress_sampled_rss_mib)} | ${n(r.egress_sampled_rss_mib)} |`);
 lines.push('','原始P01-resources.json保留每次每核CPU/softirq、内核错误、指定规则UDP队列/错误、每槽字节与开流、QUIC实际提交/回退、GC与goroutine。规则按实际监听端口找到ID并检查instance；进程/共享池计数仍可能含原有规则流量，不能视为隔离进程的严格开销。',
  '', '队列峰值和最大等待是该实例生命周期的值，可能包含准备活动；平均队列等待使用前后计数差。节点约3秒采样可能漏掉短暂尖峰。详细计数用于支持/收窄解释，不单凭吞吐、某核满载或相关性宣称唯一瓶颈。',
  '', '[统一结果](P01_BENCHMARK_RESULTS.md) · [固定发压CPU的依据](P01_PRODUCER_CPU_PLACEMENT.md)','');
 fs.writeFileSync(path.join(root,'docs/P01_RESOURCE_AND_PATH_RESULTS.md'),lines.join('\n'));
 console.log(JSON.stringify({conditions:conditions.length,runs:rows.length}));
}
if(require.main===module)main();
module.exports={summarizeRow};
