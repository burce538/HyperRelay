const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,save}=require('./infra');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const r=JSON.parse(fs.readFileSync(path.join(dir,'P02-soak-results.json')));
const ticks=JSON.parse(fs.readFileSync(path.join(dir,'P02-soak-clock-ticks.json'))).find(x=>x.status==='fulfilled'&&x.value.role==='ingress')?.value;
const nic=JSON.parse(fs.readFileSync(path.join(r.base,'nic-before.json'))).find(x=>x.role==='ingress');
assert(ticks&&ticks.boot_id===nic.boot_id);
const a=zlib.gunzipSync(fs.readFileSync(path.join(r.base,'ingress.ndjson.gz'))).toString().trim().split('\n').map(JSON.parse),first=a[0],last=a.at(-1);
assert(first.agent_process.pid===last.agent_process.pid);
const cpu=x=>x.cpu[0].trim().split(/\s+/).slice(1).map(Number),ca=cpu(first),cb=cpu(last),d=cb.map((x,i)=>x-ca[i]);
const processTicks=last.agent_process.ticks-first.agent_process.ticks,busyTicks=d[0]+d[1]+d[2]+d[5]+d[6];
const proof={evidence_validated:true,base:r.base,role:'ingress',pid:first.agent_process.pid,boot_id:ticks.boot_id,clk_tck:ticks.clk_tck,cpu_count:ticks.cpu_count,
 window_seconds:last.monotonic-first.monotonic,process_tick_delta:processTicks,host_busy_tick_delta:busyTicks,host_total_tick_delta:d.slice(0,8).reduce((a,b)=>a+b,0),
 process_cpu_seconds:processTicks/ticks.clk_tck,host_busy_cpu_seconds:busyTicks/ticks.clk_tck,accounting_consistent:processTicks<=busyTicks,
 interpretation:'Raw counters disagree in this run; no diagnosed cause and no CPU-headroom or maximum-capacity inference.'};
save('P02-soak-cpu-accounting-note',proof);console.log(JSON.stringify(proof));
