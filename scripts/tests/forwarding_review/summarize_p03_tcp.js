const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,save}=require('./infra');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
const mode=process.argv[2]||'trace';assert(['trace','trace-after','trace-lowat-release'].includes(mode));const prefix='P03-tcp-'+mode;
const r=read(prefix+'-results'),cleanup=read(prefix+'-cleanup'),audit=read(prefix+'-final-audit');
assert(r.passed&&cleanup.cleaned&&audit.passed&&[cleanup,audit].every(x=>x.base===r.base));assert.equal(r.rows.length,2);
function sockets(text){
 const result=[];for(const line of text.split('\n')){
  const h=line.match(/^(\d+)\s+(\d+)\s+(\S+)\s+(\S+)\s+(.*)$/);
  if(h){const ino=h[5].match(/\bino:(\d+)/);assert(ino);result.push({recv_q:Number(h[1]),send_q:Number(h[2]),local:h[3],peer:h[4],inode:ino[1],info:''});}
  else if(line.trim()){assert(result.length);result.at(-1).info+=' '+line.trim()}
 }
 for(const s of result){
  const n=key=>{const m=s.info.match(new RegExp('(?:^|[ ,])'+key+':([0-9.]+)'));return m?Number(m[1]):null};
  Object.assign(s,{bytes_sent:n('bytes_sent')||0,bytes_acked:n('bytes_acked')||0,snd_wnd:n('snd_wnd'),rtt_ms:n('rtt'),busy_ms:n('busy'),rwnd_limited_ms:n('rwnd_limited'),cwnd:n('cwnd'),mss:n('mss'),retransmits:Number(s.info.match(/\bretrans:\d+\/(\d+)/)?.[1]||0),
   receive_buffer:Number(s.info.match(/\brb(\d+)/)?.[1]||0),send_buffer:Number(s.info.match(/\btb(\d+)/)?.[1]||0),wscale:s.info.match(/\bwscale:([0-9,]+)/)?.[1]||null});
 }return result;
}
const range=xs=>{const a=xs.filter(Number.isFinite);return a.length?{min:Math.min(...a),max:Math.max(...a)}:null};
const rows=r.rows.map(row=>{
 const control=JSON.parse(zlib.gunzipSync(fs.readFileSync(path.join(row.folder,'control.json.gz'))));assert(control.length>=6&&control.every(x=>x.sockets.length===4));
 const histories=new Map();for(const c of control){const s=c.sockets.find(x=>x.role==='ingress');for(const x of sockets(s.tcp_sockets).filter(x=>x.peer.endsWith(':29190'))){const h=histories.get(x.inode)||[];h.push({...x,monotonic:s.monotonic});histories.set(x.inode,h)}}
 const streams=[...histories.values()].filter(h=>h.length>=2).map(h=>({samples:h,acked_delta:h.at(-1).bytes_acked-h[0].bytes_acked})).sort((a,b)=>b.acked_delta-a.acked_delta);assert.equal(streams.length,4);
 const primary=streams[0],h=primary.samples,active=mode==='trace-lowat-release'?h.filter((x,i)=>i&&x.bytes_acked-h[i-1].bytes_acked>65536):h.filter(x=>x.send_q>65536);assert(active.length>=3);const first=h[0],last=h.at(-1),rwnd=last.rwnd_limited_ms-first.rwnd_limited_ms,busy=last.busy_ms-first.busy_ms;
 const cpu=['ingress','egress'].map(role=>{const a=control[0].sockets.find(x=>x.role===role),b=control.at(-1).sockets.find(x=>x.role===role);assert(a.process.pid===b.process.pid&&a.process.starttime===b.process.starttime&&a.clk_tck===b.clk_tck);const parse=x=>x.cpu[0].trim().split(/\s+/).slice(1).map(Number),da=parse(a),d=parse(b).map((x,i)=>x-da[i]);return{role,window_seconds:b.monotonic-a.monotonic,process_cpu_seconds:(b.process.utime+b.process.stime-a.process.utime-a.process.stime)/a.clk_tck,cgroup_cpu_seconds:(b.cgroup_cpu.usage_usec-a.cgroup_cpu.usage_usec)/1e6,host_busy_seconds:(d[0]+d[1]+d[2]+d[5]+d[6])/a.clk_tck,max_collection_seconds:Math.max(...control.map(x=>x.sockets.find(s=>s.role===role).collection_seconds))}});
 assert(cpu.every(x=>Math.abs(x.process_cpu_seconds-x.cgroup_cpu_seconds)<.1&&x.process_cpu_seconds<=x.host_busy_seconds+.1));
 const fails=row.measured.tcp_results.filter(x=>!x.passed),loadFails=fails.filter(x=>x.phase==='load');
 const pool=row.before.diagnostics.pools.find(x=>x.references===3),after=row.after.diagnostics.pools.find(x=>x.id===pool.id);assert(pool&&after&&after.slots.length===4);
 const slotDeltas=pool.slots.map(s=>{const b=after.slots.find(x=>x.slot===s.slot);return{slot:s.slot,write_bytes:b.write_bytes-s.write_bytes,read_bytes:b.read_bytes-s.read_bytes,opens:b.opens-s.opens,timeouts:b.timeouts-s.timeouts}});
 return{profile:row.profile,folder:row.folder,receiver_mbps:row.measured.bulk.json.end.sum_received.bits_per_second/1e6,load:row.measured.summary.load,
  tcp_failed_requests:fails,load_failed_sequences:loadFails.map(x=>x.seq),load_failure_every_four:loadFails.length>1&&loadFails.slice(1).every((x,i)=>x.seq-loadFails[i].seq===4),
  primary:{inode:first.inode,local:first.local,peer:first.peer,sampled_acked_delta:primary.acked_delta,samples:h.length,active_samples:active.length,snd_wnd_bytes:range(active.map(x=>x.snd_wnd)),rtt_ms:range(active.map(x=>x.rtt_ms)),receive_buffer_bytes:range(active.map(x=>x.receive_buffer)),send_buffer_bytes:range(active.map(x=>x.send_buffer)),send_q_bytes:range(active.map(x=>x.send_q)),cwnd_bytes:range(active.map(x=>x.cwnd*x.mss)),rwnd_limited_ms_delta:rwnd,busy_ms_delta:busy,rwnd_limited_fraction:busy>0?rwnd/busy:null,wscale:[...new Set(h.map(x=>x.wscale))]},
  cpu,slot_deltas:slotDeltas,scope:'One diagnostic run, sampler overhead included; not a three-run optimization comparison'};
});
save(prefix+'-summary',{passed:true,base:r.base,rows,cpu_historical_discrepancy_resolved:false,
 interpretation:mode==='trace'?'Active tunnel is receive-window limited; post-connect/accept socket tuning is a candidate mechanism, to confirm by controlled timing comparison. Every-fourth small-request failure correlates with four-slot scheduling, not direct per-request slot proof.':'Pre-SYN buffer configuration removes the observed window constraint in this paired run. Some small requests still time out; no claim of eliminating all shared-transport queueing or historical CPU inconsistency.'});
console.log(JSON.stringify({passed:true,rows:rows.map(x=>({profile:x.profile,receiver_mbps:x.receiver_mbps,primary:x.primary,load_failed_sequences:x.load_failed_sequences,cpu:x.cpu}))}));
