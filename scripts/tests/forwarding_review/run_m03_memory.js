const fs=require('fs'),path=require('path'),crypto=require('crypto'),zlib=require('zlib'),assert=require('assert/strict');
const {spawn}=require('child_process');
const {root,hosts,exec,upload,download,save}=require('./infra'),{checked}=require('./deploy');
const {login,request}=require('./api'),{audit}=require('./audit_review'),{settleTraffic}=require('./settle_traffic');
const nic=require('./nic_health'),sleep=ms=>new Promise(r=>setTimeout(r,ms));
const hash=f=>crypto.createHash('sha256').update(fs.readFileSync(f)).digest('hex');
async function main(){
 const label=process.argv[3]||'after';assert(['before','after'].includes(label));const phase=process.argv[2]||'pilot';assert(['pilot','tls_simple','http','quic','ws'].includes(phase));
 const pilot=phase==='pilot',route=pilot?'tls_simple':phase,cycles=pilot?2:3,flows=pilot?64:route==='quic'?400:4096,hold=pilot?5:60,natural=pilot?10:60,cool=pilot?20:240;
 const stamp=Date.now(),date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
 const base=path.join(root,'docs/benchmarks',date,'M03',label+'-'+phase+'-'+stamp),remote='/opt/nyanpass/review-tests/M03/'+label+'-'+phase+'-'+stamp,prefix='M03-memory-'+label+'-'+phase;
 fs.mkdirSync(base,{recursive:true});const write=(n,v)=>fs.writeFileSync(path.join(base,n+'.json'),JSON.stringify(v,null,2));
 const units=new Map(),samplers=[],rows=[],events=[];let activeClientDir,token,user,rule,paused=true,stop=false,win,initial,otherInitial,nicBefore,lastNic=0,lastPrint=0,phaseStart=Date.now(),guarded=false,completed=false;
 const targetUnit='nyanpass-review-m03-t-'+stamp,nonce=crypto.randomBytes(16).toString('hex');
 const cfg={phase,route,cycles,flows,hold_seconds:hold,natural_idle_seconds:natural,paused_observe_seconds:cool,ramp_per_second:200,node_rss_guard_bytes:1024**3,start_next_rss_max_bytes:900*1024**2,host_memavailable_min_kib:512*1024};
 const ownership=()=>write('ownership',{base,remote,user_id:user?.id,rule_id:rule?.id,units:[...units.values()]});
 const call=(m,p,b)=>request(token,m,p,b),status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 process.on('SIGINT',()=>{stop=true});process.on('SIGTERM',()=>{stop=true});
 const cancelled=()=>stop||fs.existsSync(path.join(base,'CANCEL'));
 async function until(fn,message,seconds=45){const end=Date.now()+seconds*1000;while(true){assert(!cancelled(),'M03 cancelled');const r=await fn();if(r)return r;if(Date.now()>end)throw Error(message);await sleep(300)}}
 const fresh=(after=0)=>until(async()=>{const s=await status(10);return s.diagnostics?.enabled&&s.diagnostics.sampled_at_ms>after&&!s.pending&&s.desired_version===s.applied_version&&s},'M03 fresh ingress unavailable');
 async function start(host,unit,seconds,cmd,props=''){units.set(host+'|'+unit,{host,unit});ownership();await checked(host,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=${seconds} --property=LimitNOFILE=32768 ${props} ${cmd}`)}
 async function stopUnit(host,unit){const r=await exec(host,'systemctl stop '+unit);if(r.code){const q=await checked(host,'systemctl show '+unit+' -p LoadState -p ActiveState');assert(q.stdout.includes('LoadState=not-found')&&q.stdout.includes('ActiveState=inactive'),'Owned M03 unit did not stop')}units.delete(host+'|'+unit)}
 async function mark(stage,cycle,extra={}){const r=await checked(hosts.client,'python3 -',`import time,json\nprint(json.dumps({'monotonic':time.monotonic(),'time_ms':int(time.time()*1000)}))\n`);const e={stage,cycle,...extra,client_clock:JSON.parse(r.stdout),controller_time_ms:Date.now()};events.push(e);write('events',events);console.log(JSON.stringify({phase,stage,cycle,...extra}));return e}
 async function pause(){if(!rule)return;if(!paused){await call('POST','/user/forward/'+rule.id,{paused:true});paused=true}await until(async()=>{const s=await fresh();return s.results?.some(x=>x.rule_id===rule.id&&x.state==='paused')&&!s.diagnostics.udp_sessions&&!s.diagnostics.udp_buffer_bytes&&s.diagnostics.rules.filter(x=>x.rule_id===rule.id).every(x=>!x.tcp_connections)},'Owned M03 rule not released');await settleTraffic([rule.id])}
 async function latest(role){const r=await checked(hosts[role],'python3 -',`import pathlib\np=pathlib.Path('${remote}/memory-${role}.ndjson.gz.latest.json');print(p.read_text() if p.exists() else 'null')\n`);return JSON.parse(r.stdout)}
 async function sample(stage,cycle,enforceGuard=true){
  assert(!cancelled(),'M03 cancelled');const [ingress,egress,mi,mo]=await Promise.all([status(10),status(20),latest('ingress'),latest('egress')]);
  assert(mi&&mo&&!mi.error_type&&!mo.error_type,'Memory sampler unavailable');
  assert(ingress.diagnostics?.boot_id===initial.diagnostics.boot_id&&egress.diagnostics?.boot_id===otherInitial.diagnostics.boot_id,'Original Node restarted during memory group');
  let client=null;if(stage==='load'&&activeClientDir){const q=await checked(hosts.client,'python3 -',`import pathlib\np=pathlib.Path('${activeClientDir}/progress.json');print(p.read_text() if p.exists() else 'null')\n`);client=JSON.parse(q.stdout)}const row={stage,cycle,controller_time_ms:Date.now(),ingress,egress,client,memory:{ingress:mi,egress:mo}};fs.appendFileSync(path.join(base,'control.ndjson.gz'),zlib.gzipSync(JSON.stringify(row)+'\n',{level:1}));
  for(const m of [mi,mo]){assert(m.host_memory_kib.MemAvailable>=cfg.host_memavailable_min_kib,'Host memory availability safety guard reached');if(enforceGuard&&m.status_kib.VmRSS*1024>=cfg.node_rss_guard_bytes){const e=Error('Node RSS safety guard reached');e.guard=true;throw e}}
  assert(!ingress.diagnostics.udp_sessions&&!ingress.diagnostics.udp_buffer_bytes,'Unexpected UDP resources in TCP-only M03');
  if(Date.now()-lastNic>=60000){const current=await nic.capture();assert(!nic.changes(nicBefore,current).length,'NIC changed during M03');fs.appendFileSync(path.join(base,'nic-history.ndjson'),JSON.stringify({stage,cycle,health:current})+'\n');lastNic=Date.now()}
  save(prefix+'-progress',{base,phase,stage,cycle,elapsed_seconds:(Date.now()-phaseStart)/1000,rss_mib:{ingress:mi.status_kib.VmRSS/1024,egress:mo.status_kib.VmRSS/1024},completed_cycles:rows.length,rows});
  if(Date.now()-lastPrint>=45000){console.log(JSON.stringify({phase,stage,cycle,rss_mib:{ingress:mi.status_kib.VmRSS/1024,egress:mo.status_kib.VmRSS/1024},heap_mib:{ingress:ingress.diagnostics.process.heap_bytes/1024**2,egress:egress.diagnostics.process.heap_bytes/1024**2},fd:{ingress:mi.fd_count,egress:mo.fd_count}}));lastPrint=Date.now()}
  return row;
 }
 async function observe(stage,cycle,seconds,enforceGuard=true){await mark(stage+'_start',cycle,{seconds});const end=Date.now()+seconds*1000;let last;while(Date.now()<end){try{last=await sample(stage,cycle,enforceGuard&&!guarded)}catch(e){if(!e.guard||stage==='baseline_paused')throw e;guarded=true;await mark('rss_guard_during_observation',cycle,{stage});last=await sample(stage,cycle,false)}await sleep(Math.min(2000,Math.max(0,end-Date.now())))}await mark(stage+'_end',cycle);return last}
 async function warm(){
  const before=await fresh();await call('POST','/user/forward/'+rule.id,{paused:false});paused=false;
  await until(async()=>{const s=await fresh(before.diagnostics.sampled_at_ms);return s.results?.some(x=>x.rule_id===rule.id&&x.state==='running')&&s},'M03 rule not running');
  await checked(hosts.client,'python3 -',`import socket,concurrent.futures\np=bytes.fromhex('${nonce}')+bytes(48)\ndef run(i):\n with socket.create_connection(('${hosts.ingress}',19181),timeout=5) as c:\n  c.settimeout(5);c.sendall(p);b=bytearray()\n  while len(b)<len(p):\n   q=c.recv(len(p)-len(b));assert q;b.extend(q)\n  assert bytes(b)==p\nwith concurrent.futures.ThreadPoolExecutor(max_workers=4) as ex:list(ex.map(run,range(4)))\n`);
  const ready=await until(async()=>{const s=await fresh();const r=s.diagnostics.rules.find(x=>x.rule_id===rule.id);return r&&s.diagnostics.pools.some(p=>p.id===r.pool_id&&p.slots.length===4&&p.slots.every(x=>x.connected))&&s},'M03 four-slot warmup incomplete');return ready;
 }
 try{
  const before=await audit('M03'),release=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review',label==='before'?'M02-final-release-package.json':'M03-release-package.json')));assert(before.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?release.master_sha256:release.node_sha256)));
  if(!pilot){const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),p=JSON.parse(fs.readFileSync(path.join(d,'M03-memory-'+label+'-pilot-validation.json')));assert(p.passed,'M03 pilot not validated');assert.equal(p.generator_sha256,hash(path.join(root,'release/bin/review/P06/capacity_probe_linux')))}
  nicBefore=await nic.capture();assert(!nic.changes(nicBefore,nicBefore).length);write('nic-before',nicBefore);
  const pre=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{const r=await checked(host,'python3 -',`import subprocess,shutil,json\ns=subprocess.check_output(['ss','-H','-lntu','( sport = :53531 or sport = :19181 )'],text=True).strip();assert not s\nprint(json.dumps({'role':'${role}','free_disk_bytes':shutil.disk_usage('/opt/nyanpass').free}))\n`);const v=JSON.parse(r.stdout);assert(v.free_disk_bytes>1024**3);return v}));for(const r of pre)if(r.status!=='fulfilled')throw r.reason;
  write('manifest',{base,config:cfg,before,pre:pre.map(r=>r.value),generator_sha256:hash(path.join(root,'release/bin/review/P06/capacity_probe_linux')),tools_sha256:Object.fromEntries(['run_m03_memory.js','m01_memory_sampler.py','perf_sampler.py'].map(f=>[f,hash(path.join(__dirname,f))])),nic_profile:nic.profile(nicBefore)});
  const uploads=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{await checked(host,'mkdir -p '+remote);await upload(host,path.join(__dirname,'perf_sampler.py'),remote+'/perf_sampler.py');if(['ingress','egress'].includes(role))await upload(host,path.join(__dirname,'m01_memory_sampler.py'),remote+'/m01_memory_sampler.py');if(['target','client'].includes(role)){await upload(host,path.join(root,'release/bin/review/P06/capacity_probe_linux'),remote+'/capacity_probe');await checked(host,'chmod 700 '+remote+'/capacity_probe')}}));for(const r of uploads)if(r.status!=='fulfilled')throw r.reason;
  write('server-config',{role:'server',ports:[53531,53531],nonce,seconds:2700});await upload(hosts.target,path.join(base,'server-config.json'),remote+'/server-config.json');await start(hosts.target,targetUnit,2720,`${remote}/capacity_probe ${remote}/server-config.json`,'--property=MemoryMax=805306368');
  await until(async()=>{const r=await checked(hosts.target,"ss -H -lntu '( sport = :53531 )'");return r.stdout.includes('tcp')&&r.stdout.includes('udp')},'M03 target not listening');
  token=await login();user=await call('PUT','/admin/user',{username:'review_M03_'+stamp});await call('POST','/admin/user/'+user.id,{traffic_enable:0,connection_limit:0,ip_limit:0,speed_limit:0});ownership();
  rule=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_M03_'+route,device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53531,protocol:'tcp',tunnel_type:route});paused=Boolean(rule.paused);ownership();await pause();
  initial=await fresh();otherInitial=await status(20);assert([initial,otherInitial].every(s=>s.diagnostics.rules.every(r=>!r.tcp_connections)),'Active original traffic prevents memory test');
  for(const [role,host]of Object.entries(hosts)){const unit='nyanpass-review-m03-s-'+stamp+'-'+role,file=remote+'/'+role+'.ndjson.gz';await start(host,unit,2720,`/usr/bin/python3 ${remote}/perf_sampler.py ${file} 2700 ${role} - 10`);samplers.push({role,host,unit,file,name:role+'.ndjson.gz'})}
  for(const role of ['ingress','egress']){const unit='nyanpass-review-m03-m-'+stamp+'-'+role,file=remote+'/memory-'+role+'.ndjson.gz';await start(hosts[role],unit,2720,`/usr/bin/python3 ${remote}/m01_memory_sampler.py ${file} 2700 ${role}`);samplers.push({role,host:hosts[role],unit,file,name:'memory-'+role+'.ndjson.gz'})}
  win=spawn('powershell.exe',['-NoProfile','-ExecutionPolicy','Bypass','-File',path.join(__dirname,'p02_windows_sampler.ps1'),'-Output',path.join(base,'windows.ndjson'),'-Seconds','2700'],{windowsHide:true,stdio:'ignore'});win.on('error',e=>write('windows-sampler-error',{error:e.message}));
  await until(async()=>await latest('ingress')&&await latest('egress'),'Memory sampler did not start');
  await observe('baseline_paused',0,pilot?10:60);
  for(let cycle=1;cycle<=cycles;cycle++){
   const before=await warm(),outBefore=await status(20);const clientCfg={role:'client',kind:'tcp',host:hosts.ingress,ports:[19181],nonce,flows,pps:100,size:64,seconds:hold,ramp_per_second:200};write('cycle-'+cycle+'-config',clientCfg);activeClientDir=remote+'/cycle-'+cycle;await checked(hosts.client,'mkdir -p '+activeClientDir);await upload(hosts.client,path.join(base,'cycle-'+cycle+'-config.json'),activeClientDir+'/config.json');
   const unit='nyanpass-review-m03-c-'+stamp+'-'+cycle;units.set(hosts.client+'|'+unit,{host:hosts.client,unit});ownership();const loadStart=await mark('load_start',cycle);let result,error,finished=false;
   const runtime=Math.ceil(flows/200)+hold+25;
   const running=exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=${runtime} --property=LimitNOFILE=32768 --property=MemoryMax=805306368 ${remote}/capacity_probe ${activeClientDir}/config.json`).then(r=>{result=r;finished=true},e=>{error=e;finished=true});
   try{while(!finished){await sample('load',cycle);await sleep(1000)}}catch(e){error=e;await stopUnit(hosts.client,unit)}await running;await stopUnit(hosts.client,unit);
   if(error&&!error.guard)throw error;let measured;
   if(error?.guard){guarded=true;const r=await checked(hosts.client,'cat '+activeClientDir+'/progress.json');measured={...JSON.parse(r.stdout),partial:true};}
   else{assert.equal(result.code,0,result.stderr);measured=JSON.parse(result.stdout);assert.equal(measured.config.nonce,nonce);assert(!measured.corrupt&&!measured.duplicate,'M03 content error');}
   write('cycle-'+cycle+'-stdout',measured);fs.writeFileSync(path.join(base,'cycle-'+cycle+'-stderr.txt'),result?.stderr||'');
   const loadEnd=await mark('load_end',cycle,{guarded:Boolean(error?.guard)});
   const qualified=!error&&measured.opened===flows&&measured.hold_min_active===flows&&measured.hold_samples>=hold-3&&!measured.socket_errors&&measured.rtt_ms.p99_upper<=100;
   const row={cycle,before,outBefore,load_start:loadStart,load_end:loadEnd,qualified,measurement_complete:!error,stopped_by_guard:error?.message||null,measured};rows.push(row);write('progress',{base,phase,rows});
   await observe('natural_idle',cycle,natural,!guarded);await mark('pause_requested',cycle);await pause();await mark('pause_completed',cycle);
   const after=await observe('paused_recovery',cycle,cool,!guarded);row.recovery_end=after;row.observation_guard=guarded&&!error;row.below_next_start_margin=[after.memory.ingress,after.memory.egress].every(m=>m.status_kib.VmRSS*1024<cfg.start_next_rss_max_bytes);write('progress',{base,phase,rows});
   if(guarded||!row.below_next_start_margin||!qualified){await mark('group_stopped',cycle,{guarded,qualified,below_next_start_margin:row.below_next_start_margin});break}
  }
  const afterNic=await nic.capture();assert(!nic.changes(nicBefore,afterNic).length);write('nic-after',afterNic);
  const result={passed:true,measurements_complete:rows.length===cycles&&rows.every(r=>r.measurement_complete),all_workloads_qualified:rows.length===cycles&&rows.every(r=>r.qualified),base,phase,config:cfg,rows,guarded,events,node_boots:{ingress:initial.diagnostics.boot_id,egress:otherInitial.diagnostics.boot_id},scope:'Repeated same-process cycles per protocol, fresh baseline between groups; not a leak diagnosis.'};write('results',result);save(prefix+'-results',result);completed=true;
 }catch(e){write('failure',{error:e.message,completed_cycles:rows.length});save(prefix+'-results',{passed:false,base,phase,error:e.message,rows});throw e}
 finally{
  const errors=[];if(token&&rule)try{await pause()}catch(e){errors.push(e.message)}
  for(const s of samplers)try{await stopUnit(s.host,s.unit);await download(s.host,s.file,path.join(base,s.name))}catch(e){errors.push(e.message)}
  for(const {host,unit}of [...units.values()])try{await stopUnit(host,unit)}catch(e){errors.push(e.message)}
  if(rule)try{await call('DELETE','/user/forward/'+rule.id)}catch(e){errors.push(e.message)}if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  if(win){fs.writeFileSync(path.join(base,'windows.ndjson.stop'),'stop');for(let i=0;i<12&&win.exitCode===null;i++)await sleep(500);if(win.exitCode===null)win.kill()}
  const cleanup={cleaned:!errors.length,base,phase,errors,measurement_finished:completed};write('cleanup',cleanup);save(prefix+'-cleanup',cleanup);assert(!errors.length,errors.join('; '));
 }
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
