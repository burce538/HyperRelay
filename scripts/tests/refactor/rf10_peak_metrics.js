const assert=require('assert/strict');
const packetLengths=[64,1200,1472,2000,60000];
function extendedCases(phase){
 if(phase==='directions')return ['direct','tls_simple','http','quic','ws'].flatMap(route=>['reverse','bidir'].map(direction=>({key:route+'-tcp-'+direction,route,kind:'tcp',parallel:1,direction,clientCPU:1})));
 assert(['packet-calibration','packets'].includes(phase));const route=phase==='packet-calibration'?'direct':'quic';return packetLengths.map(length=>({key:route+'-packet'+length,route,kind:'udp',parallel:1,rate:100000000,length,clientCPU:1}));
}
function iperfArgs(spec,host,port){const args=['iperf3','-c',host,'-p',String(port),'-t','30','-O','3','-P',String(spec.parallel),'-A','1','-J','--get-server-output'];if(spec.kind==='udp')args.push('-u','-b',String(spec.rate),'-l',String(spec.length));if(spec.direction==='reverse')args.push('-R');if(spec.direction==='bidir')args.push('--bidir');return args}
function directionMetrics(raw,spec,stats){
 if(!spec.direction)return stats;assert(spec.kind==='tcp');const e=raw.end;
 if(spec.direction==='reverse'){assert.equal(e.sum_received.sender,false);return {...stats,upstream_receiver_mbps:null,downstream_receiver_mbps:stats.receiver_mbps}}
 assert.equal(spec.direction,'bidir');assert.equal(e.sum_received.sender,true);const rx=e.sum_received_bidir_reverse,tx=e.sum_sent_bidir_reverse;assert(rx&&tx&&rx.sender===false&&Number.isFinite(rx.bits_per_second)&&rx.seconds>=29&&Number.isFinite(tx.bits_per_second),'Missing complete reverse direction in bidirectional result');
 const down=rx.bits_per_second/1e6;return {...stats,upstream_receiver_mbps:stats.receiver_mbps,downstream_receiver_mbps:down,downstream_sender_mbps:tx.bits_per_second/1e6,downstream_receiver_bytes:rx.bytes,downstream_receiver_seconds:rx.seconds,simultaneous_receiver_sum_mbps:stats.receiver_mbps+down};
}
function sampleEvidenceName(key,rep){assert(/^[a-z0-9_-]+$/i.test(key)&&Number.isInteger(rep)&&rep>=1&&rep<=3);return (key+'-r'+rep).toLowerCase().replaceAll('_','-')}
function offeredInput(raw,spec){
 if(spec.kind!=='udp'||!spec.rate)return {fixed_rate:false,valid:null,reason:'saturation observation; no fixed offered-rate claim'};
 const target=spec.rate*spec.parallel/1e6,actual=raw.end?.sum_sent?.bits_per_second/1e6;
 const intervals=(raw.intervals||[]).filter(r=>!r.sum?.omitted);
 const perFlow=(raw.end?.streams||[]).map(r=>r.udp?.bits_per_second);
 // iperf end.udp is receiver-side; sender distribution comes from sender intervals.
 const streams=new Map();for(const row of intervals)for(const s of row.streams||[]){if(s.sender===false)continue;const p=streams.get(s.socket)||{bytes:0,seconds:0};p.bytes+=s.bytes;p.seconds+=s.seconds;streams.set(s.socket,p)}
 const rates=[...streams.values()].map(s=>s.bytes*8/s.seconds/1e6);
 const valid=Number.isFinite(actual)&&actual>=target*.95&&actual<=target*1.05&&rates.length===spec.parallel&&rates.every(r=>Number.isFinite(r)&&r>=spec.rate/1e6*.95&&r<=spec.rate/1e6*1.05);
 return {fixed_rate:true,valid,target_mbps:target,actual_mbps:actual,flow_mbps:rates,steady_interval_mbps:intervals.map(r=>r.sum?.bits_per_second/1e6),reason:valid?null:'actual aggregate or per-flow input outside 95%..105%; no fixed-input capacity claim'};
}
function resources(samples,hz){
 assert(Number.isFinite(hz)&&hz>0);const p=samples.filter(s=>s.agent_process&&!s.agent_process.unavailable);
 if(!p.length)return {available:false};assert(p.every(s=>s.agent_process.pid===p[0].agent_process.pid),'Sampler process changed');
 const first=p[0],last=p.at(-1),seconds=last.monotonic-first.monotonic,cpu=(last.agent_process.ticks-first.agent_process.ticks)/hz;
 assert(seconds>0&&cpu>=0);return {available:true,pid:first.agent_process.pid,sampled_seconds:seconds,cpu_seconds:cpu,cpu_core_percent:cpu/seconds*100,peak_rss_bytes:Math.max(...p.map(s=>s.agent_process.rss_kib))*1024};
}
module.exports={offeredInput,resources,sampleEvidenceName,extendedCases,iperfArgs,directionMetrics};
