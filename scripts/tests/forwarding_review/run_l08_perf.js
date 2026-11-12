const fs=require('fs'),path=require('path'),zlib=require('zlib'),crypto=require('crypto'),cp=require('child_process');
const {root,hosts,exec,upload,save,takeConnectionEvents}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {configure,restore}=require('./configure_l08_perf');
const {settleTraffic}=require('./settle_traffic');
const {capture}=require('./capture_hosts');
const nicHealth=require('./nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const label=process.argv[2]||'before';if(!['before','after'].includes(label))throw Error('Expected before|after');const phase='core';
if(!['core','modes','affinity'].includes(phase))throw Error('Expected core|modes|affinity');
const paths=['direct','single','tls_simple','http','quic','ws'];
const defaults={size:4,mode:'auto',prewarm:true};
const core=paths.flatMap(route=>[
 {key:route+'-tcp1',route,kind:'tcp',parallel:1},
 {key:route+'-tcp4',route,kind:'tcp',parallel:4},
 {key:route+'-udp1-unlimited',route,kind:'udp',parallel:1,rate:0,length:1400},
 {key:route+'-udp4-1G',route,kind:'udp',parallel:4,rate:250000000,length:1400},
]);
const modes=[
 ...[1,2,8].map(size=>({key:'quic-pool'+size+'-udp4',route:'quic',kind:'udp',parallel:4,rate:250000000,length:1400,options:{...defaults,size}})),
 ...[1,4].map(parallel=>({key:'quic-stream-udp'+parallel,route:'quic',kind:'udp',parallel,rate:parallel===1?0:250000000,length:1400,options:{...defaults,mode:'stream'}})),
 ...['tls_simple','quic'].flatMap(route=>[
  ...['reverse','bidir'].map(direction=>({key:route+'-tcp-'+direction,route,kind:'tcp',parallel:1,direction})),
  ...[100000000,300000000].map(rate=>({key:route+'-udp1-'+rate,route,kind:'udp',parallel:1,rate,length:1400})),
 ]),
 ...[64,1200,1472,2000,60000].map(length=>({key:'quic-packet'+length,route:'quic',kind:'udp',parallel:1,rate:100000000,length})),
];
const affinity=[0,1,2,3].map(clientCPU=>({key:'direct-udp4-cpu'+clientCPU,route:'direct',kind:'udp',parallel:4,rate:250000000,length:1400,clientCPU}));
const cases=core.filter(x=>x.route==='quic'&&x.kind==='udp').map(x=>({...x,clientCPU:1}));
const median=xs=>{const a=[...xs].sort((a,b)=>a-b);return a[Math.floor(a.length/2)]};
function parse(j){
 const end=j.end,rx=end?.sum_received,tx=end?.sum_sent;
 if(!rx||!tx||!Number.isFinite(rx.bits_per_second)||rx.seconds<29)throw Error('Missing receiver steady-state result');
 const flows=(end.streams||[]).flatMap(s=>s.udp?[s.udp]:[]);
 const weights=flows.map(s=>Math.max(0,s.packets-s.lost_packets));const weight=weights.reduce((n,x)=>n+x,0);
 return {receiver_mbps:rx.bits_per_second/1e6,sender_mbps:tx.bits_per_second/1e6,receiver_seconds:rx.seconds,
  reverse_receiver_mbps:end.sum_received_bidir_reverse?.bits_per_second/1e6,
  packets:rx.packets,lost_packets:rx.lost_packets,lost_percent:rx.lost_percent,jitter_ms_raw:rx.jitter_ms,
  weighted_flow_jitter_ms:weight?flows.reduce((n,s,i)=>n+s.jitter_ms*weights[i],0)/weight:undefined,
  retransmits:tx.retransmits,cpu:end.cpu_utilization_percent};
}

async function main(){
 const batch=phase+'-'+Date.now();
 const date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
 const base=path.join(root,'docs/benchmarks',date,'L08',batch);fs.mkdirSync(base,{recursive:true});
 const write=(name,data)=>fs.writeFileSync(path.join(base,name+'.json'),JSON.stringify(data,null,2)+'\n');
 const cancelled=()=>stop||fs.existsSync(path.join(base,'CANCEL'));
 let token,user,originalConfig,options,stop=false;
 const rules=[],ruleByPath=new Map(),activeUnits=new Map();const rows=[];
 const reusedCases=new Set();
 let resumeFrom;
 let resumeManifest;
 if(process.argv[3]){
  resumeFrom=fs.realpathSync(process.argv[3]);
  const allowed=fs.realpathSync(path.join(root,'docs/benchmarks'))+path.sep;
  if(!resumeFrom.startsWith(allowed))throw Error('Resume source is outside benchmark evidence');
  const previous=JSON.parse(fs.readFileSync(path.join(resumeFrom,'progress.json')));
  const manifest=JSON.parse(fs.readFileSync(path.join(resumeFrom,'manifest.json')));
  resumeManifest=manifest;
  if(manifest.nic_health_guard!==1)throw Error('Resume source predates per-run NIC health guard; retain old data and start a separate matrix');
  if(manifest.phase!==phase)throw Error('Resume phase differs');
  for(const [name,hash]of Object.entries(manifest.binaries))if(crypto.createHash('sha256').update(fs.readFileSync(path.join(root,'release/bin',name))).digest('hex')!==hash)throw Error('Resume binary differs: '+name);
  for(const spec of cases){
   const group=previous.rows.filter(r=>r.valid&&r.spec.key===spec.key&&JSON.stringify(r.spec)===JSON.stringify(spec));
   if(group.length===5&&new Set(group.map(r=>r.rep)).size===5){
    for(const row of group)rows.push({...JSON.parse(fs.readFileSync(path.join(row.folder,'result.json'))),reused_from:resumeFrom});
    reusedCases.add(spec.key);
   }
  }
 }
 process.on('SIGINT',()=>{stop=true});process.on('SIGTERM',()=>{stop=true});
 const call=(method,route,body)=>request(token,method,route,body);
 const status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 async function until(fn,label,seconds=50){const end=Date.now()+seconds*1000;while(true){try{const value=await fn();if(value)return value}catch(e){if(!e.message.includes('404 节点未连接'))throw e}if(Date.now()>end)throw Error(label);await delay(250)}}
 async function ready(active){
  return until(async()=>{const s=await status(10);return s.diagnostics?.enabled&&!s.pending&&s.desired_version>0&&s.desired_version===s.applied_version&&(!active||(s.results||[]).some(r=>r.rule_id===active.id&&r.state==='running'))&&s},'Ingress did not converge');
 }
 async function warm(rule){
  if(!rule)return ready();
  return until(async()=>{const s=await ready(rule),r=s.diagnostics.rules.find(r=>r.rule_id===rule.id),p=s.diagnostics.pools.find(p=>p.id===r?.pool_id);
   if(!r?.udp||s.diagnostics.sampled_at_ms<rule.resumedAt)return false;
   if(rule.route==='single')return s;
   return p&&p.slots.length===options.size&&p.prewarm===options.prewarm&&p.udp_mode===(rule.route==='quic'?options.mode:'stream')&&(!options.prewarm||p.warmup_finished&&p.slots.every(s=>s.connected))&&s;
  },'Physical pool did not reach requested configuration');
 }
 async function pauseAll(){for(const r of rules)if(!r.paused){await call('POST','/user/forward/'+r.id,{paused:true});r.paused=true}await ready()}
 async function sampleRole(role,key){
  const unit='nyanpass-review-p05-s-'+key+'-'+role;
  const remote='/opt/nyanpass/review-tests/L08/'+key+'-'+role+'.jsonl';
  activeUnits.set(hosts[role]+'|'+unit,{host:hosts[role],unit});
  await checked(hosts[role],`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=45 /usr/bin/python3 /opt/nyanpass/review-tests/L08/perf_sampler.py ${remote} 40 ${role}`);
  return {role,host:hosts[role],unit,remote};
 }
 async function stopUnit(host,unit){await exec(host,'systemctl stop '+unit);activeUnits.delete(host+'|'+unit)}
 try{
  const audit=await require('./audit_review').audit('L08');
  const release=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/'+(label==='before'?'M03-release-package':'L08-release-package')+'.json')));
  for(const {host,sha256}of audit.actual_hashes)if(sha256!==(host===hosts.master?release.master_sha256:release.node_sha256))throw Error('Frozen release differs: '+host);
  write('release-preflight',{audit,release});
  const nicBaseline=await nicHealth.capture();write('nic-baseline',nicBaseline);
  const initialIssues=nicHealth.changes(nicBaseline,nicBaseline);if(initialIssues.length)throw Error(initialIssues.join('; '));
  const nicProfile=nicHealth.profile(nicBaseline);
  if(resumeManifest&&JSON.stringify(resumeManifest.nic_health_profile)!==JSON.stringify(nicProfile))throw Error('Resume NIC/kernel profile differs');
  write('manifest',{batch,phase,cases,repetitions:3,steady_seconds:30,omit_seconds:3,resume_from:resumeFrom,reused_cases:[...reusedCases],
   nic_health_guard:1,nic_health_profile:nicProfile,
   base_commit:cp.execFileSync('git',['rev-parse','HEAD'],{cwd:root,encoding:'utf8'}).trim(),
   workspace:cp.execFileSync('git',['status','--porcelain'],{cwd:root,encoding:'utf8'}).trim().split(/\r?\n/),
   go:cp.execFileSync('go',['version'],{encoding:'utf8'}).trim(),
   binaries:Object.fromEntries(['master_linux','node_linux'].map(name=>[name,crypto.createHash('sha256').update(fs.readFileSync(path.join(root,'release/bin',name))).digest('hex')]))});
  write('progress',{batch,phase,total:cases.length*3,completed:rows.length,rows:rows.map(({spec,rep,stats,valid,quality,folder})=>({spec,rep,stats,valid,quality,folder}))});
  save('L08-perf-'+label+'-progress',{batch,completed:rows.length,total:cases.length*3,reused_cases:[...reusedCases],base});
  token=await login();user=await call('PUT','/admin/user',{username:'review_L08_'+batch});
  const ownership={batch,user_id:user.id,username:'review_L08_'+batch,rules:[]};write('ownership',ownership);
  await call('POST','/admin/user/'+user.id,{traffic_enable:0,speed_limit:0,connection_limit:0,ip_limit:0});
  const groups=await call('GET','/admin/devicegroup');originalConfig=groups.find(g=>g.id===10).config;
  if(JSON.stringify(JSON.parse(originalConfig||'{}'))!=='{}')throw Error('Expected original group10 empty configuration before benchmark');
  ownership.original_group10_config={};write('ownership',ownership);
  await call('POST','/admin/devicegroup/10',{config:JSON.stringify({...JSON.parse(originalConfig||'{}'),direct_policy:1})});
  for(const [i,route]of paths.filter(p=>p!=='direct').entries()){
   const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_L08_'+route,device_group_in:10,device_group_out:route==='single'?0:20,listen_port:19181+i,protocol:'all',target_host:hosts.target,target_port:5201,tunnel_type:route==='single'?'direct':route,paused:true});
   const item={id:r.id,route,port:19181+i,paused:Boolean(r.paused)};rules.push(item);ruleByPath.set(route,item);
   ownership.rules.push({id:item.id,route:item.route,port:item.port});write('ownership',ownership);
  }
  const uploaded=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{await checked(host,'mkdir -p /opt/nyanpass/review-tests/L08');await upload(host,path.join(__dirname,'perf_sampler.py'),'/opt/nyanpass/review-tests/L08/perf_sampler.py')}));for(const r of uploaded)if(r.status!=='fulfilled')throw r.reason;
  await capture('L08',phase+'-before');
  for(const [caseIndex,spec]of cases.entries()){
   if(reusedCases.has(spec.key))continue;
   if(cancelled())throw Error('Benchmark interrupted');
   await pauseAll();
   const desired=spec.options||defaults;
   if(JSON.stringify(options)!==JSON.stringify(desired)){await settleTraffic(rules.map(r=>r.id));options=desired;await configure(desired.size,desired.mode,desired.prewarm);await ready()}
   const active=ruleByPath.get(spec.route);
   for(let rep=1;rep<=3;rep++){
    if(cancelled())throw Error('Benchmark interrupted');
    if(active){active.resumedAt=(await ready()).diagnostics.sampled_at_ms+1;await call('POST','/user/forward/'+active.id,{paused:false});active.paused=false}
    const key=Date.now()+'-'+caseIndex+'-'+rep;
    const folder=path.join(base,spec.key,'r'+rep);fs.mkdirSync(folder,{recursive:true});
    if(active&&active.route!=='single'&&options.prewarm){
     await ready(active);
     const unit='nyanpass-review-p05-w-'+key;activeUnits.set(hosts.client+'|'+unit,{host:hosts.client,unit});
     const args=['iperf3','-c',hosts.ingress,'-p',String(active.port),'-t','1','-P',String(options.size),'-A',String(spec.clientCPU??1),'-J','--get-server-output','--connect-timeout','5000'];
     const warmup=await exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=15 ${args.join(' ')}`);await stopUnit(hosts.client,unit);
     fs.writeFileSync(path.join(folder,'warmup.stdout.json'),warmup.stdout);fs.writeFileSync(path.join(folder,'warmup.stderr.txt'),warmup.stderr||'');
     const parsed=JSON.parse(warmup.stdout);if(warmup.code!==0||parsed.error)throw Error('Measured prewarming failed: '+(parsed.error||warmup.stderr));
     active.resumedAt=(await ready(active)).diagnostics.sampled_at_ms+1;
    }
    const before=await warm(active),outBefore=await status(20);
    const nicBefore=await nicHealth.capture();fs.writeFileSync(path.join(folder,'nic-before.json'),JSON.stringify(nicBefore,null,2));
    const nicStartIssues=nicHealth.changes(nicBaseline,nicBefore);if(nicStartIssues.length)throw Error(nicStartIssues.join('; '));
    const started=Date.now(),control=[];let observing=true;
    const samples=await Promise.all(Object.keys(hosts).map(role=>sampleRole(role,key)));
    const clientUnit='nyanpass-review-p05-c-'+key;activeUnits.set(hosts.client+'|'+clientUnit,{host:hosts.client,unit:clientUnit});
    write('active',{case:spec.key,rep,clientUnit,samples,base});
    const watch=(async()=>{while(observing){if(cancelled())try{await stopUnit(hosts.client,clientUnit)}catch(e){control.push({time_ms:Date.now(),cancel_stop_error:e.message})}try{control.push({time_ms:Date.now(),ingress:await status(10),egress:await status(20)})}catch(e){control.push({time_ms:Date.now(),error:e.message})}if(observing)await delay(3000)}})();
    const host=spec.route==='direct'?hosts.target:hosts.ingress,port=spec.route==='direct'?5201:active.port;
    const args=['iperf3','-c',host,'-p',String(port),'-t','30','-O','3','-P',String(spec.parallel),'-J','--get-server-output'];
    if(spec.clientCPU!==undefined)args.push('-A',String(spec.clientCPU));
    if(spec.kind==='udp')args.push('-u','-b',String(spec.rate),'-l',String(spec.length));
    if(spec.direction==='reverse')args.push('-R');if(spec.direction==='bidir')args.push('--bidir');
    let result;
    try{result=await exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${clientUnit} --property=RuntimeMaxSec=45 ${args.join(' ')}`)}
    finally{observing=false;await watch;for(const sample of samples)await stopUnit(sample.host,sample.unit);await stopUnit(hosts.client,clientUnit)}
    fs.writeFileSync(path.join(folder,'client.stdout.json'),result.stdout);fs.writeFileSync(path.join(folder,'client.stderr.txt'),result.stderr||'');
    const captured=await Promise.allSettled(samples.map(async sample=>{const r=await checked(sample.host,'cat '+sample.remote);fs.writeFileSync(path.join(folder,sample.role+'.ndjson.gz'),zlib.gzipSync(r.stdout));return sample.role}));for(const r of captured)if(r.status!=='fulfilled')throw r.reason;
    const ended=Date.now();
    const endNodeSample=(await ready(active)).diagnostics.sampled_at_ms;
    const after=await until(async()=>{const s=await ready(active);return s.diagnostics.sampled_at_ms>endNodeSample&&s},'Post-run diagnostics stale'),outAfter=await status(20);
    const beforeRule=before.diagnostics.rules.find(r=>r.rule_id===active?.id),afterRule=after.diagnostics.rules.find(r=>r.rule_id===active?.id);
    const quality=[];
    const nicAfter=await nicHealth.capture();fs.writeFileSync(path.join(folder,'nic-after.json'),JSON.stringify(nicAfter,null,2));
    quality.push(...nicHealth.changes(nicBefore,nicAfter));
    if(before.diagnostics.boot_id!==after.diagnostics.boot_id||outBefore.diagnostics.boot_id!==outAfter.diagnostics.boot_id)quality.push('process restarted during run');
    if(active&&(beforeRule?.instance!==afterRule?.instance||beforeRule?.pool_id!==afterRule?.pool_id))quality.push('rule or route changed during run');
    const raw=JSON.parse(result.stdout);if(result.code!==0||raw.error)quality.push(raw.error||'iperf exit '+result.code);
    const stats=quality.length?null:parse(raw);
    fs.writeFileSync(path.join(folder,'control.json.gz'),zlib.gzipSync(JSON.stringify(control)));
    const row={spec,rep,started_at:new Date(started).toISOString(),command:args,host:hosts.client,
     valid:quality.length===0,quality,stats,folder,before,after,outBefore,outAfter,nic_health_files:['nic-before.json','nic-after.json'],control_file:'control.json.gz',ssh_events:takeConnectionEvents()};
    fs.writeFileSync(path.join(folder,'result.json'),JSON.stringify(row,null,2)+'\n');rows.push(row);
    write('progress',{batch,phase,total:cases.length*3,completed:rows.length,rows:rows.map(({spec,rep,stats,valid,quality,folder})=>({spec,rep,stats,valid,quality,folder}))});
    save('L08-perf-'+label+'-progress',{batch,completed:rows.length,total:cases.length*3,last:spec.key,rep,stats,base});
    console.log(JSON.stringify({phase,completed:rows.length,total:cases.length*3,case:spec.key,rep,valid:row.valid,...stats}));
    if(!row.valid)throw Error('Invalid benchmark run: '+quality.join('; '));
    if(active){await call('POST','/user/forward/'+active.id,{paused:true});active.paused=true;await ready();await settleTraffic([active.id])}
   }
  }
  const summary=cases.map(spec=>{const group=rows.filter(r=>r.spec.key===spec.key&&r.valid);const mbps=group.map(r=>r.stats.receiver_mbps);return {spec,repetitions:group.length,receiver_mbps:{median:median(mbps),min:Math.min(...mbps),max:Math.max(...mbps)},all:group.map(r=>r.stats)}});
  write('summary',{passed:true,batch,summary});save('L08-perf-'+label+'-results',{passed:true,batch,base,summary});await capture('L08',phase+'-after');
 }catch(e){write('failure',{error:e.message,completed:rows.length,ssh_events:takeConnectionEvents()});save('L08-perf-'+label+'-results',{passed:false,batch,base,error:e.message,completed:rows.length});throw e}
 finally{
  const errors=[];
  const stopped=await Promise.allSettled([...activeUnits.values()].map(async({host,unit})=>{try{await stopUnit(host,unit)}catch(e){throw Error(host+' '+unit+': '+e.message)}}));
  for(const result of stopped)if(result.status!=='fulfilled')errors.push(result.reason.message);
  if(token)try{await pauseAll();await settleTraffic(rules.map(r=>r.id))}catch(e){errors.push(e.message)}
  for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(originalConfig!==undefined)try{await call('POST','/admin/devicegroup/10',{config:originalConfig})}catch(e){errors.push(e.message)}
  if(options)try{await restore()}catch(e){errors.push(e.message)}
  if(token)try{await ready();await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  write('cleanup',{cleaned:errors.length===0,errors});save('L08-perf-'+label+'-cleanup',{cleaned:errors.length===0,errors,batch});if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
