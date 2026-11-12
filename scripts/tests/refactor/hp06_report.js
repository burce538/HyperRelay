// Read-only reduction of HP06 evidence and compressed control samples.
const fs=require('fs'),path=require('path'),zlib=require('zlib'),readline=require('readline');
const {root,sha}=require('./support');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
async function main(){
 const base='docs/refactor/HP06',loads=[];
 for(const id of fs.readdirSync(path.join(root,base)).sort()){
  const dir=base+'/'+id;if(!fs.existsSync(path.join(root,dir,'summary.json')))continue;
  const s=read(dir+'/summary.json');if(!s.passed||!['capacity','fault','soak'].includes(s.mode))continue;
  const raw='release/bin/refactor/HP06/'+id,metrics=s.metrics;
  const control=readline.createInterface({input:fs.createReadStream(path.join(root,raw,'control.ndjson.gz')).pipe(zlib.createGunzip()),crlfDelay:Infinity});
  const resources={};let samples=0;
  for await(const line of control){if(!line)continue;const sample=JSON.parse(line);samples++;
   for(let i=0;i<sample.states.length;i++){const d=sample.states[i].diagnostics,p=d.process,role=i?'egress':'ingress';
    const row={elapsed_seconds:sample.client.elapsed_seconds,boot_id:d.boot_id,rss_bytes:p.rss_bytes,heap_bytes:p.heap_bytes,goroutines:p.goroutines,cpu_seconds:p.cpu_seconds,native_charged_bytes:d.native_memory.charged_bytes,udp_buffer_bytes:d.udp_buffer_bytes,udp_sessions:d.udp_sessions};
    const r=resources[role]??={first:row,last:row,peak:{},cpu_segments:[]};
    for(const k of ['rss_bytes','heap_bytes','goroutines','native_charged_bytes','udp_buffer_bytes','udp_sessions'])r.peak[k]=Math.max(r.peak[k]||0,row[k]);
    let seg=r.cpu_segments.at(-1);if(!seg||seg.boot_id!==row.boot_id){seg={boot_id:row.boot_id,first:row,last:row};r.cpu_segments.push(seg)}seg.last=row;r.last=row;
   }
  }
  for(const r of Object.values(resources)){r.cpu_seconds_observed=r.cpu_segments.reduce((n,x)=>n+Math.max(0,x.last.cpu_seconds-x.first.cpu_seconds),0);r.cpu_sampled_seconds=r.cpu_segments.reduce((n,x)=>n+x.last.elapsed_seconds-x.first.elapsed_seconds,0);r.cpu_core_percent=r.cpu_sampled_seconds>0?r.cpu_seconds_observed/r.cpu_sampled_seconds*100:null}
  const c=read(dir+'/client-result.json');const record={evidence:dir,mode:s.mode,duration_seconds:s.duration_seconds,udp_sources:s.udp_sources,tcp_streams:s.tcp_streams,metrics,all_window_udp_received:Object.values(c.udp).reduce((n,x)=>n+x.received,0),all_window_tcp_success:Object.values(c.tcp).reduce((n,x)=>n+x.success,0),controller_samples:samples,resources,resource_audit:fs.existsSync(path.join(root,dir,'resource-audit.json'))?dir+'/resource-audit.json':null,raw_files:['udp-events.bin.gz','tcp-events.jsonl.gz','intervals.jsonl.gz','control.ndjson.gz'].map(name=>({path:raw+'/'+name,sha256:sha(path.join(root,raw,name))})),per_flow_input:s.mode==='fault'?null:{udp_min_fraction:Math.min(...c.udp_flows.map(x=>x.sent/(s.duration_seconds*10))),udp_max_fraction:Math.max(...c.udp_flows.map(x=>x.sent/(s.duration_seconds*10))),tcp_min_success_fraction:Math.min(...c.tcp_flows.map(x=>x.success/s.duration_seconds)),tcp_max_success_fraction:Math.max(...c.tcp_flows.map(x=>x.success/s.duration_seconds))}};
  loads.push(record);
 }
 fs.writeFileSync(path.join(root,base,'LOAD_MEASUREMENTS.json'),JSON.stringify({loads,scope:'current candidate only; CPU one core=100%; RSS is sampled process RSS, not a hard budget; stable fault windows separated; raw hashes recorded at report time'},null,2)+'\n');
 const fmt=(n,d=2)=>Number.isFinite(n)?n.toFixed(d):'—',labels={tls_simple:'TLS/TCP',http:'HTTP（裸TCP+smux）',quic:'QUIC',ws:'WebSocket'};
 const pointer=path.join(root,base,'peak-final-latest.json');if(fs.existsSync(pointer)){
  const peakRun=read(base+'/peak-final-latest.json').run,peak=read(peakRun+'/measurements.json').rows,get=(route,condition)=>peak.find(r=>r.route===route&&r.condition===condition);
  let text='# HP06 当前版本性能表\n\n固定HP05 Node及HP04b Master，原VMXNET3/MTU1500、四条物理连接池、iperf3 3.12、VM4 CPU1。每条件仅一次，省略3秒后测30秒；Mbps为十进制，四流为合计。只代表本工作点，不是统计峰值或旧新版对比。数据见['+peakRun.split('/').at(-1)+']('+peakRun.split('/').at(-1)+'/measurements.json)。\n\n';
  text+='| 协议 | TCP单流接收 Mbps | TCP四流接收 Mbps | UDP单流不限速：发送 / 接收 Mbps | UDP丢失 % | jitter ms | UDP单流100M接收 Mbps | 100M丢失 % |\n| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n';
  for(const route of Object.keys(labels)){const a=get(route,'tcp1'),b=get(route,'tcp4'),u=get(route,'udp1'),q=get(route,'udp100');text+='| '+[labels[route],fmt(a?.stats.receiver_mbps),fmt(b?.stats.receiver_mbps),fmt(u?.stats.sender_mbps)+' / '+fmt(u?.stats.receiver_mbps),fmt(u?.stats.lost_percent,4),fmt(u?.stats.weighted_flow_jitter_ms,3),fmt(q?.stats.receiver_mbps),fmt(q?.stats.lost_percent,4)].join(' | ')+' |\n'}
  text+='\nUDP为1400B应用报文，单个业务源不逐包跨物理连接轮转。不限速成绩含明显过载丢失，不能当作低丢失带宽；jitter不是RTT。100M输入先通过原端点直连校准，每个正式条件的实际输入门限单独保留。QUIC auto允许原生DATAGRAM或Stream回退；本次两项QUIC均无新增Stream回退，见[实际承载计数](QUIC_TRANSPORT.json)。这不是强制原生数据报配置。\n\n';
  text+='| 协议/条件 | 入口CPU %一核 | 出口CPU %一核 | 入口最高RSS MiB | 出口最高RSS MiB | 入口队列满丢弃 |\n| --- | ---: | ---: | ---: | ---: | ---: |\n';
  for(const route of Object.keys(labels))for(const condition of ['tcp1','tcp4','udp1','udp100']){const r=get(route,condition);if(!r)continue;const a=r.resources.find(x=>x.role==='ingress'),b=r.resources.find(x=>x.role==='egress');text+='| '+[labels[route]+' '+condition,fmt(a?.cpu_core_percent,1),fmt(b?.cpu_core_percent,1),fmt(a?.peak_rss_bytes/1024**2,1),fmt(b?.peak_rss_bytes/1024**2,1),r.ingress_udp_delta?.queue_drops??'—'].join(' | ')+' |\n'}
  text+='\nCPU一核100%，按Node进程Linux ticks/HZ计算，覆盖约整轮采样（含省略/尾段），并非30秒稳态精确对齐。RSS为采样峰值；队列计数为轮前后快照差，包含省略/尾段，不与服务端稳态包数逐包对齐。原四流1Gbps、64B100Mbps输入受限及其他池大小继续未验收，反向/双向与其他包长历史数据未重新认证到此版本。\n';fs.writeFileSync(path.join(root,base,'PEAK_RESULTS.md'),text);
 }
 let text='# HP06 负载分档记录\n\n四协议同时工作，每个UDP源10PPS/1200B，每条TCP流64KiB/s往返。输入有效和质量通过分别判定；故障窗口按预声明范围排除稳定期质量，但原始丢失保留。明细见[LOAD_MEASUREMENTS.json](LOAD_MEASUREMENTS.json)。\n\n| 项目 | 秒 | UDP源 / TCP流 | UDP实际发送 / 全窗收到 | 稳定期UDP遗漏 | 稳定期TCP失败 | P99最大 ms | 输入有效 | 稳定质量 | 最高RSS入口/出口 MiB |\n| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- | --- | ---: |\n';
 for(const r of loads){const m=r.metrics;text+='| ['+r.mode+']('+r.evidence.split('/').at(-1)+'/summary.json) | '+[r.duration_seconds,r.udp_sources+' / '+r.tcp_streams,m.actual_sent+' / '+r.all_window_udp_received,m.protocols.reduce((n,x)=>n+x.udp_missing,0),m.protocols.reduce((n,x)=>n+x.tcp_failed,0),fmt(Math.max(...m.protocols.map(x=>x.udp_p99_upper_ms??Infinity)),3),m.input_valid?'是':'否',m.quality_passed?'通过':'未通过',fmt(r.resources.ingress.peak.rss_bytes/1024**2,1)+' / '+fmt(r.resources.egress.peak.rss_bytes/1024**2,1)].join(' | ')+' |\n'}
 text+='\n发送调度遗漏、名义发送机会差、逐流输入、全部故障恢复、CPU、堆/原生存储/UDP预算和首尾/峰值见明细。未发送机会差不是已发送包丢失。容量仅为指定报文与速率下的已验证点，不能推断绝对最大连接数或多日SLA。首个75秒点无独立post-load工作额度审计，其后各点必须记录资源回收；每点均记录原8规则、配置、进程、NIC、journal排空和清理。\n';fs.writeFileSync(path.join(root,base,'LOAD_RESULTS.md'),text);
 console.log(JSON.stringify({load_points:loads.map(r=>({mode:r.mode,udp:r.udp_sources,tcp:r.tcp_streams,quality:r.metrics.quality_passed,input:r.metrics.input_valid,rss_peak_mib:Object.values(r.resources).map(x=>Math.round(x.peak.rss_bytes/1024**2)),resource_audit:!!r.resource_audit}))}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
