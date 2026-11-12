const fs=require('fs'),path=require('path'),zlib=require('zlib');
function cpu(rows){
 const parse=lines=>Object.fromEntries(lines.map(line=>{const [key,...data]=line.trim().split(/\s+/);return [key,data.map(Number)]}));
 const a=parse(rows[0].cpu),b=parse(rows[rows.length-1].cpu),result={};
 for(const [key,last]of Object.entries(b)){
  if(!a[key])continue;
  // guest counters are already included in user/nice; do not double count.
  const d=last.slice(0,8).map((v,i)=>v-a[key][i]),total=d.reduce((n,x)=>n+x,0);
  if(total>0)result[key]={user_pct:(d[0]+d[1])*100/total,kernel_pct:(d[2]+d[5])*100/total,softirq_pct:d[6]*100/total,steal_pct:d[7]*100/total,idle_pct:d[3]*100/total};
 }
 return result;
}
function read(folder,role){
 const file=path.join(folder,role+'.ndjson.gz');
 const rows=zlib.gunzipSync(fs.readFileSync(file)).toString('utf8').trim().split('\n').map(JSON.parse);
 if(rows.length<2)throw Error('Insufficient samples');
 const first=rows[0],last=rows[rows.length-1],delta=(table,key)=>typeof first.snmp?.[table]?.[key]==='number'&&typeof last.snmp?.[table]?.[key]==='number'?last.snmp[table][key]-first.snmp[table][key]:null;
 const rss=rows.flatMap(r=>r.agent_process&&!r.agent_process.unavailable?[r.agent_process.rss_kib]:[]).filter(Number.isFinite);
 return {samples:rows.length,window_seconds:last.monotonic-first.monotonic,cpu:cpu(rows),
  udp_receive_errors:delta('Udp','InErrors'),udp_receive_buffer_errors:delta('Udp','RcvbufErrors'),udp_send_buffer_errors:delta('Udp','SndbufErrors'),ip_reassembly_failures:delta('Ip','ReasmFails'),tcp_retransmits:delta('Tcp','RetransSegs'),
  peak_agent_rss_kib:rss.length?Math.max(...rss):null};
}
module.exports={read};
if(require.main===module){const folder=process.argv[2];for(const role of ['master','ingress','egress','target','client'])console.log(JSON.stringify({role,...read(folder,role)}))}
