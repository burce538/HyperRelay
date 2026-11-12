// Stream the existing Linux fixture logs; do not retain millions of events.
const fs=require('fs'),path=require('path'),zlib=require('zlib'),readline=require('readline');
module.exports=async function(folder,client,events){
 const names=Object.keys(client.udp),windows=events.filter(e=>e.phase==='requested').map(e=>({name:e.name,start:e.monotonic_ns,complete:events.find(x=>x.name===e.name&&x.phase==='command_completed')?.monotonic_ns,first:new Map()}));
 if(windows.some(w=>!w.complete))throw Error('Incomplete fault markers');
 const excluded=t=>windows.some(w=>t>=w.start-1e9&&t<=w.complete+15e9),rows=Object.fromEntries(names.map(n=>[n,{udp_sent:0,udp_received:0,tcp_requests:0,tcp_failed:0,hist:new Map()}]));
 function recovery(fid,sent,now){for(const w of windows)if(sent>=w.complete&&!w.first.has(fid))w.first.set(fid,now)}
 let tail=Buffer.alloc(0);
 for await(const chunk of fs.createReadStream(path.join(folder,'udp-events.bin.gz')).pipe(zlib.createGunzip())){
  const b=Buffer.concat([tail,chunk]);let offset=0;
  for(;offset+28<=b.length;offset+=28){const kind=b.readUInt8(offset),proto=b.readUInt8(offset+1),fid=b.readUInt16LE(offset+2),now=Number(b.readBigUInt64LE(offset+8)),sent=Number(b.readBigUInt64LE(offset+16)),row=rows[names[proto]];
   if(!row)throw Error('Unknown fixture protocol');
   if(kind===2)recovery(fid,sent,now);
   if(excluded(sent))continue;
   if(kind===1)row.udp_sent++;
   if(kind===2){row.udp_received++;const us=Math.min(100001,Math.ceil((now-sent)/1000));row.hist.set(us,(row.hist.get(us)||0)+1)}
  }tail=b.subarray(offset);
 }if(tail.length)throw Error('Truncated UDP event record');
 const lines=readline.createInterface({input:fs.createReadStream(path.join(folder,'tcp-events.jsonl.gz')).pipe(zlib.createGunzip()),crlfDelay:Infinity});
 for await(const line of lines){if(!line)continue;const r=JSON.parse(line);if(r.success)recovery(r.flow,r.start_ns,r.end_ns);if(!excluded(r.start_ns)){rows[r.proto].tcp_requests++;if(!r.success)rows[r.proto].tcp_failed++}}
 const protocols=Object.entries(rows).map(([name,r])=>{let count=0,p99=null;for(const [us,n]of [...r.hist].sort((a,b)=>a[0]-b[0])){count+=n;if(count>=Math.ceil(r.udp_received*.99)){p99=us===100001?null:us/1000;break}}return {name,udp_sent:r.udp_sent,udp_received:r.udp_received,udp_missing:r.udp_sent-r.udp_received,udp_p99_upper_ms:p99,tcp_requests:r.tcp_requests,tcp_failed:r.tcp_failed}});
 const totalFlows=client.udp_flows.length+client.tcp_flows.length,recoveries=windows.map(w=>{const latest=w.first.size?Math.max(...w.first.values()):null;return {name:w.name,flows_recovered:w.first.size,expected_flows:totalFlows,after_command_seconds:latest==null?null:(latest-w.complete)/1e9,after_request_seconds:latest==null?null:(latest-w.start)/1e9,passed:w.first.size===totalFlows&&latest-w.complete<=5e9&&latest-w.start<=15e9}});
 const corrupt=[...Object.values(client.udp),...Object.values(client.tcp)].reduce((n,r)=>n+r.corrupt,0),scheduleSkips=[...client.udp_flows,...client.tcp_flows].reduce((n,r)=>n+r.schedule_skips,0),duration=client.planned_send_seconds,actualSent=Object.values(client.udp).reduce((n,r)=>n+r.sent,0),expectedSent=client.udp_flows.length*duration*10,inputFraction=actualSent/expectedSent;
 const start=client.start_monotonic_ns,end=start+duration*1e9,merged=[];for(const w of windows.map(w=>[Math.max(start,w.start-1e9),Math.min(end,w.complete+15e9)]).filter(w=>w[1]>w[0]).sort((a,b)=>a[0]-b[0])){const last=merged.at(-1);if(last&&w[0]<=last[1])last[1]=Math.max(last[1],w[1]);else merged.push(w)}
 const stableSeconds=duration-merged.reduce((n,w)=>n+(w[1]-w[0])/1e9,0),udpStableFraction=protocols.reduce((n,r)=>n+r.udp_sent,0)/(client.udp_flows.length*stableSeconds*10),tcpStableFraction=protocols.reduce((n,r)=>n+r.tcp_requests,0)/(client.tcp_flows.length*stableSeconds);
 const quality=protocols.every(r=>r.udp_sent>0&&r.udp_missing===0&&r.udp_p99_upper_ms!=null&&r.udp_p99_upper_ms<=100&&r.tcp_requests>0&&r.tcp_failed===0)&&corrupt===0;
 return {quality_passed:quality,recovery_passed:recoveries.every(r=>r.passed),input_valid:udpStableFraction>=.95&&udpStableFraction<=1.05&&tcpStableFraction>=.95&&tcpStableFraction<=1.05&&client.execution_passed,stable_seconds:stableSeconds,stable_udp_input_fraction:udpStableFraction,stable_tcp_request_fraction:tcpStableFraction,recovery_evaluated:windows.length>0,actual_sent:actualSent,expected_sent:expectedSent,nominal_send_opportunity_gap:expectedSent-actualSent,input_fraction:inputFraction,schedule_skips:scheduleSkips,corrupt,protocols,recoveries,excluded_fault_windows:windows.map(w=>({name:w.name,send_start_ns:w.start-1e9,send_end_ns:w.complete+15e9})),rtt_quantization:'ceil to 1 microsecond; >100ms p99 is null, not zero',scope:'stable quality uses send timestamps outside declared fault windows; all raw events retained'};
};
