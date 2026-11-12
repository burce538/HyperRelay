const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');

// Read-only checks of the recorded pause tail; no forced GC or new traffic.
module.exports=function resourceChecks(r){
 const rows=zlib.gunzipSync(fs.readFileSync(path.join(r.base,'control.ndjson.gz'))).toString().trim().split('\n').map(JSON.parse);
 const start=r.events.find(x=>x.name==='resource'&&x.phase==='paused_start');
 const end=r.events.find(x=>x.name==='resource'&&x.phase==='paused_end');
 assert(start&&end&&end.time_ms-start.time_ms>=239000,'Missing declared paused observation');
 const tail=rows.filter(x=>x.time_ms>=start.time_ms+120000&&x.time_ms<=end.time_ms);
 assert(tail.length>=20&&tail.at(-1).time_ms>=end.time_ms-10000,'Paused observation tail incomplete');
 const ids=new Set(JSON.parse(fs.readFileSync(path.join(r.base,'ownership.json'))).rules.map(x=>x.id));
 const finalBoot=tail.at(-1).ingress.diagnostics.boot_id;
 const ownedPools=new Set(rows.filter(x=>x.time_ms<start.time_ms&&x.ingress?.diagnostics?.boot_id===finalBoot).flatMap(x=>(x.ingress.diagnostics.rules||[]).filter(y=>ids.has(y.rule_id)&&y.pool_id).map(y=>y.pool_id)));
 assert.equal(ownedPools.size,4,'Final process did not observe four owned protocol pools');
 const result=[];
 for(const role of ['ingress','egress']){
  const ds=tail.map(x=>{const d=x[role]?.diagnostics;assert(d?.enabled&&Math.abs(x.time_ms-d.sampled_at_ms)<8000,'Stale paused diagnostics');return d});
  assert(ds.every(d=>d.boot_id===ds[0].boot_id),'Unexpected process change during pause tail');
  assert(ds.every(d=>!d.udp_sessions&&!d.udp_buffer_bytes&&!d.quic.receive_buffer_bytes),'UDP resources remained after pause');
  assert(ds.every(d=>(d.rules||[]).filter(x=>ids.has(x.rule_id)).every(x=>!x.tcp_connections)),'Owned TCP connections remained after pause');
  assert(ds.every(d=>!d.traffic.pending_bytes&&!d.traffic.backlog_bytes&&!d.traffic.checkpoint_errors&&!d.traffic.ack_persist_errors),'Traffic pipeline not drained');
  if(role==='ingress')assert(ds.every(d=>(d.pools||[]).every(x=>!ownedPools.has(x.id))),'Owned protocol pool remained after pause');
  const range=k=>({min:Math.min(...ds.map(d=>d.process[k])),max:Math.max(...ds.map(d=>d.process[k])),last:ds.at(-1).process[k]});
  result.push({role,samples:ds.length,boot_id:ds[0].boot_id,udp_sessions:0,udp_buffer_bytes:0,owned_tcp_connections:0,pending_bytes:0,backlog_bytes:0,owned_pools_released:role==='ingress'?ownedPools.size:null,goroutines:range('goroutines'),heap_bytes:range('heap_bytes'),rss_bytes:range('rss_bytes')});
 }
 const ledger=fs.readFileSync(path.join(r.base,'ledger.ndjson'),'utf8').trim().split('\n').map(JSON.parse);
 let user=0;const rules={};
 for(const x of ledger){assert(x.ledger.user_bytes>=user,'User accounting went backwards');user=x.ledger.user_bytes;for(const [id,n]of Object.entries(x.ledger.rule_bytes)){assert(n>=(rules[id]||0),'Rule accounting went backwards');rules[id]=n}}
 return {passed:true,paused_tail_seconds:(tail.at(-1).time_ms-tail[0].time_ms)/1000,roles:result,ledger_monotonic_samples:ledger.length};
};
