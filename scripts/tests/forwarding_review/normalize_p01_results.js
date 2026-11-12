// Derived reporting only: never rewrite collected result.json/client output.
const fs=require('fs'),path=require('path');
function deriveRow(row){
 const stats={...row.stats};
 if(row.spec.kind!=='udp')return {stats,source:'client JSON; TCP',notes:[]};
 const raw=JSON.parse(fs.readFileSync(path.join(row.folder,'client.stdout.json')));
 const pattern=/^\[\s*(SUM|\d+)\]\s+([\d.]+)-([\d.]+)\s+sec\s+.*?\s+([\d.]+)\s+ms\s+(-?\d+)\/(\d+)\s+\(([-+\d.eE]+)%\)\s+receiver\s*$/;
 const parsed=(raw.server_output_text||'').split(/\r?\n/).flatMap(line=>{
  const m=line.match(pattern);if(!m)return [];
  return [{id:m[1],start:Number(m[2]),end:Number(m[3]),jitter_ms:Number(m[4]),lost:Number(m[5]),expected:Number(m[6]),printed_loss_percent:Number(m[7]),line}];
 });
 const flows=parsed.filter(r=>r.id!=='SUM'),sums=parsed.filter(r=>r.id==='SUM');
 if(flows.length!==row.spec.parallel||new Set(flows.map(r=>r.id)).size!==flows.length||sums.length>(row.spec.parallel===1?0:1))throw Error('Missing/ambiguous server UDP final rows: '+row.folder);
 const sum=row.spec.parallel===1?flows[0]:sums[0];if(!sum)throw Error('Missing server UDP aggregate');
 if([...flows,sum].some(r=>r.start!==0||r.end-r.start<29||r.lost<0||r.expected<r.lost))throw Error('Invalid server UDP counters/window: '+row.folder);
 const total=flows.reduce((n,r)=>n+r.expected,0),lost=flows.reduce((n,r)=>n+r.lost,0);
 if(total!==sum.expected||lost!==sum.lost)throw Error('Server aggregate differs from per-flow counters: '+row.folder);
 const received=total-lost,clientRaw=raw.end.sum_received,notes=[];
 const serverLoss=total?lost*100/total:null;
 if(!total)notes.push('No receiver expected-packet population; loss percentage unavailable, not zero');
 if(Math.abs(clientRaw.lost_percent-serverLoss)>1e-6)notes.push('Client JSON UDP loss differs from server final omitted-adjusted counters; both preserved');
 const byteDifference=clientRaw.bytes-received*row.spec.length;
 if(byteDifference!==0)notes.push('Client receiver-byte snapshot differs from server final packet counts by '+byteDifference+' bytes');
 // Preserve exact JSON throughput; use receiver-owned final loss, with text precision explicit.
 Object.assign(stats,{packets:total,lost_packets:lost,lost_percent:serverLoss,
  weighted_flow_jitter_ms:received?flows.reduce((n,r)=>n+r.jitter_ms*(r.expected-r.lost),0)/received:undefined,
  server_final_jitter_ms:sum.jitter_ms,server_final_received_packets:received,
  server_text_jitter_resolution_ms:0.001,client_json_lost_percent:clientRaw.lost_percent,
  client_json_lost_packets:clientRaw.lost_packets,client_json_packets:clientRaw.packets,
  client_json_weighted_flow_jitter_ms:row.stats.weighted_flow_jitter_ms,
  receiver_snapshot_byte_difference:byteDifference});
 return {stats,source:'Exact throughput from client JSON; loss/counts and weighted jitter from original server final receiver text',notes,server_flows:flows,server_sum:sum};
}
function derivePhase(result){
 const progress=JSON.parse(fs.readFileSync(path.join(result.base,'progress.json')));
 const rows=progress.rows.map(r=>{
  if(!r.valid)throw Error('Invalid row in accepted phase');
  const collected=JSON.parse(fs.readFileSync(path.join(r.folder,'result.json')));
  return {key:r.spec.key,rep:r.rep,folder:r.folder,collected_stats:collected.stats,...deriveRow(collected)};
 });
 const summary=result.summary.map(r=>{const group=rows.filter(x=>x.key===r.spec.key);if(group.length!==5)throw Error('Incomplete group '+r.spec.key);return {...r,all:group.map(x=>x.stats)}});
 return {result:{...result,summary},derivation:{base:result.base,rows}};
}
module.exports={deriveRow,derivePhase};
