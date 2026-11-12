const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const result=read('P02-soak-results'),audit=read('P02-soak-final-audit');
assert(result.passed&&audit.passed&&result.base===audit.base);
function cpu(lines){return Object.fromEntries(lines.map(line=>{const [name,...xs]=line.trim().split(/\s+/);return[name,xs.map(Number)]}));}
function difference(a,b){return b.map((x,i)=>x-a[i]);}
function busy(d){return d[0]+d[1]+d[2]+d[5]+d[6];}
function accounting(rows,hz,proc){
 const a=rows[0],b=rows.at(-1),ca=cpu(a.cpu),cb=cpu(b.cpu),delta=difference(ca.cpu,cb.cpu);
 const coreDelta=Object.keys(cb).filter(k=>k!=='cpu').map(k=>difference(ca[k],cb[k]));
 const sum=Array.from({length:delta.length},(_,i)=>coreDelta.reduce((s,d)=>s+d[i],0));
 const pt=proc(b)-proc(a),ht=busy(delta),seconds=typeof a.monotonic==='number'?b.monotonic-a.monotonic:(b.before_ns-a.before_ns)/1e9;
 const monotonic=rows.every((r,i)=>!i||difference(cpu(rows[i-1].cpu).cpu,cpu(r.cpu).cpu).slice(0,8).every(x=>x>=0));
 return {window_seconds:seconds,process_tick_delta:pt,process_cpu_seconds:pt/hz,host_busy_tick_delta:ht,host_busy_cpu_seconds:ht/hz,
  per_core_busy_seconds:coreDelta.map(x=>busy(x)/hz),aggregate_minus_core_ticks:delta.map((x,i)=>x-sum[i]),
  process_not_exceeding_host_busy:pt<=ht+2,host_first_eight_counters_monotonic:monotonic};
}
async function main(){
 const tcks=read('P02-soak-clock-ticks'),offline=[];
 for(const role of ['master','ingress','egress','egress_fixture']){
  const rows=zlib.gunzipSync(fs.readFileSync(path.join(result.base,role+'.ndjson.gz'))).toString().trim().split('\n').map(JSON.parse);
  const hz=tcks.find(x=>x.status==='fulfilled'&&x.value.role===(role==='egress_fixture'?'egress':role)).value.clk_tck;
  const segments=[];for(const r of rows){if(r.agent_process?.unavailable||!r.agent_process)continue;let s=segments.at(-1);if(!s||s[0].agent_process.pid!==r.agent_process.pid){s=[];segments.push(s)}s.push(r)}
  for(const s of segments)offline.push({role,pid:s[0].agent_process.pid,...accounting(s,hz,x=>x.agent_process.ticks)});
 }
 save('P03-cpu-offline',{passed:true,source:result.base,segments:offline,scope:'Counter parsing and raw consistency; no CPU capacity inference'});
 const source=fs.readFileSync(path.join(__dirname,'p03_cpu_snapshot.py'),'utf8');
 const live=await Promise.allSettled(['ingress','egress'].map(async role=>{
  const r=await exec(hosts[role],'python3 -',source);assert.equal(r.code,0,r.stderr);const data=JSON.parse(r.stdout);
  assert(data.rows.length===21&&data.rows.every(x=>x.process.pid===data.rows[0].process.pid&&x.process.starttime===data.rows[0].process.starttime));
  save('P03-cpu-paired-'+role,data);
  const first=data.rows[0],last=data.rows.at(-1),cg=(last.cgroup_cpu.usage_usec-first.cgroup_cpu.usage_usec)/1e6;
  const sched=r=>r.threads.reduce((s,t)=>s+t.schedstat[0],0)/1e9;
  return{role,pid:first.process.pid,clk_tck:data.clk_tck,cpu_count:data.cpu_count,cpu_max:data.cpu_max,
   max_collection_span_ms:Math.max(...data.rows.map(x=>(x.after_ns-x.before_ns)/1e6)),
   ...accounting(data.rows,data.clk_tck,x=>x.process.utime+x.process.stime),cgroup_cpu_seconds:cg,
   live_thread_schedstat_delta_seconds:sched(last)-sched(first),thread_ids_unchanged:JSON.stringify(first.threads.map(x=>x.tid).sort())===JSON.stringify(last.threads.map(x=>x.tid).sort())};
 }));
 const proof={collected:live.every(x=>x.status==='fulfilled'),source:result.base,offline,live:live.map(x=>x.status==='fulfilled'?{status:x.status,...x.value}:{status:x.status,error:x.reason.message}),
  interpretation:'Historical discrepancy retained. Simultaneous process, per-thread scheduler, cgroup and host counters identify safe metrics; no diagnosed historical cause or CPU headroom claim.'};
 save('P03-cpu-review',proof);console.log(JSON.stringify(proof));assert(proof.collected,'Paired collection incomplete');
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
