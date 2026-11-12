const fs=require('fs'),path=require('path'),zlib=require('zlib'),crypto=require('crypto'),assert=require('assert/strict');
const {spawn}=require('child_process');
const {root,hosts,exec,upload,download,save,takeConnectionEvents}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {settleTraffic}=require('./settle_traffic');
const {audit}=require('./audit_review');
const nic=require('./nic_health');
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const mode=process.argv[2]||'pilot';assert(['pilot','full'].includes(mode));
 const duration=mode==='full'?3660:105,plan=mode==='full'?{udp_update:1200,tcp_update:1800,fault:2400}:{udp_update:15,tcp_update:25,fault:40};
 const stamp=Date.now(),date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
 const batch='soak-'+mode+'-'+stamp,base=path.join(root,'docs/benchmarks',date,'P04',batch),remote='/opt/nyanpass/review-tests/P02/'+batch;
 fs.mkdirSync(base,{recursive:true});const prefix='P04-soak'+(mode==='pilot'?'-pilot':'');
 const write=(n,v)=>fs.writeFileSync(path.join(base,n+'.json'),JSON.stringify(v,null,2));
 const controlFile=path.join(base,'control.ndjson.gz');
 let token,user,group,winSampler,stopRequested=false,baseline,config,completed=false,clientResult;
 const units=new Map(),guards=[],rules=[],samplers=[],events=[],boots=new Set();
 const nodeUnit='nyanpass-review-p02-sn-'+stamp,clientUnit='nyanpass-review-p02-sc-'+stamp;
 const call=(method,route,body)=>request(token,method,route,body);
 const ownership=()=>write('ownership',{mode,remote,group_id:group?.id,user_id:user?.id,rules,units:[...units.values()],guards,samplers,node_unit:nodeUnit,client_unit:clientUnit});
 const status=async id=>{try{return await call('GET','/admin/devicegroup/'+id+'/rule_status')}catch(e){if(e.message.includes('404 节点未连接'))return null;throw e}};
 async function until(fn,message,seconds=60){const end=Date.now()+seconds*1000;while(true){const x=await fn();if(x)return x;if(Date.now()>end)throw Error(message);await sleep(300)}}
 const fresh=(id,after=0)=>until(async()=>{const s=await status(id);return s?.diagnostics?.enabled&&s.diagnostics.sampled_at_ms>after&&!s.pending&&s.desired_version===s.applied_version&&s},'No fresh soak state');
 async function stopUnit(host,unit){const r=await exec(host,'systemctl stop '+unit);if(r.code){const q=await checked(host,'systemctl show '+unit+' -p LoadState -p ActiveState');if(!q.stdout.includes('LoadState=not-found')||!q.stdout.includes('ActiveState=inactive'))throw Error('Could not stop owned unit '+unit)}units.delete(host+'|'+unit)}
 async function start(host,unit,seconds,command,properties=''){units.set(host+'|'+unit,{host,unit});ownership();await checked(host,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=${seconds} ${properties} ${command}`)}
 async function pause(){for(const r of rules)await call('POST','/user/forward/'+r.id,{paused:true});await until(async()=>{const s=await fresh(10);return rules.every(r=>s.results?.some(x=>x.rule_id===r.id&&x.state==='paused'))&&s.diagnostics.udp_buffer_bytes===0&&s.diagnostics.udp_sessions===0},'Soak rule resources did not release');await settleTraffic(rules.map(r=>r.id))}
 async function mark(name,phase,extra={}){const r=await checked(hosts.client,'python3 -',`import json,pathlib,time\nx=json.loads(${JSON.stringify(JSON.stringify({name,phase,...extra}))});x.update(monotonic_ns=time.monotonic_ns(),time_ms=int(time.time()*1000))\np=pathlib.Path('${remote}/events.jsonl')\nwith p.open('a') as f:f.write(json.dumps(x)+chr(10))\nprint(json.dumps(x))\n`);const x=JSON.parse(r.stdout);events.push(x);write('events',events);return x}
 async function artifactJson(host,name){const r=await checked(host,'python3 -',`import pathlib,json\np=pathlib.Path('${remote}/${name}.json');print(p.read_text() if p.exists() else 'null')\n`);return JSON.parse(r.stdout)}
 function appendControl(v){fs.appendFileSync(controlFile,zlib.gzipSync(JSON.stringify(v)+'\n',{level:1}))}
 process.on('SIGINT',()=>{stopRequested=true});process.on('SIGTERM',()=>{stopRequested=true});
 const release=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/P03-lowat-release-package.json')));
 const summaries=[];
 try{
  const before=await audit('P04');write('before-audit',before);assert(before.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?release.master_sha256:release.node_sha256)));
  baseline=await nic.capture();write('nic-before',baseline);assert(!nic.changes(baseline,baseline).length);
  const pre=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{const dev=baseline.find(r=>r.role===role).interfaces[0].name;const r=await checked(host,'python3 -',`import pathlib,json,shutil,subprocess\nr=lambda a:subprocess.check_output(a,text=True)\nprint(json.dumps({'role':'${role}','disk_free':shutil.disk_usage('/opt/nyanpass').free,'boot_id':pathlib.Path('/proc/sys/kernel/random/boot_id').read_text().strip(),'ip_rules':r(['ip','-4','-j','rule','show']),'qdisc':r(['tc','-j','qdisc','show','dev','${dev}']),'ingress_filters':r(['tc','-j','filter','show','dev','${dev}','ingress']),'test_listeners':r(['ss','-H','-lntu','( sport = :29190 or sport = :53531 or sport = :53534 or sport = :53533 or sport = :53535 )']).strip()}))\n`);const x=JSON.parse(r.stdout);assert(x.disk_free>1024**3&&!x.test_listeners);if(['ingress','egress'].includes(role)){assert(!JSON.parse(x.ip_rules).some(r=>[31910,31911].includes(r.priority)));assert(!JSON.parse(x.ingress_filters).length);assert(!JSON.parse(x.qdisc).some(q=>['clsact','ingress'].includes(q.kind)))}return x}));for(const x of pre)if(x.status!=='fulfilled')throw x.reason;write('network-before',pre.map(x=>x.value));
  config={host:hosts.ingress,nonce:crypto.randomBytes(16).toString('hex'),duration_seconds:duration,drain_seconds:12,udp_sources_per_protocol:32,udp_total_sources:128,udp_pps:10,udp_size:1200,target_udp_receive_buffer_bytes:4*1024*1024,tcp_streams_per_protocol:4,tcp_total_streams:16,tcp_size:65536,tcp_interval_seconds:1,protocols:['tls_simple','http','quic','ws'].map((name,i)=>({name,udp_port:19181+i*2,tcp_port:19182+i*2}))};
  if(mode==='full'){const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),p=JSON.parse(fs.readFileSync(path.join(d,'P04-soak-pilot-results.json'))),c=JSON.parse(fs.readFileSync(path.join(d,'P04-soak-pilot-cleanup.json'))),a=JSON.parse(fs.readFileSync(path.join(d,'P04-soak-pilot-final-audit.json'))),v=JSON.parse(fs.readFileSync(path.join(d,'P04-soak-pilot-artifact-validation.json')));assert(p.passed&&p.business_checks_passed&&c.cleaned&&a.passed&&v.passed&&[c,a,v].every(x=>x.base===p.base));assert.deepEqual(p.binaries,before.actual_hashes);assert(p.config.udp_total_sources===128&&p.config.tcp_total_streams===16&&p.config.udp_pps===10&&p.config.udp_size===1200&&p.config.target_udp_receive_buffer_bytes===config.target_udp_receive_buffer_bytes)}
  const tools=Object.fromEntries(['verify_p04_soak.js','p02_soak_client.py','p04_soak_target.py','perf_sampler.py','p02_fixture_node.py','p02_windows_sampler.ps1'].map(f=>[f,crypto.createHash('sha256').update(fs.readFileSync(path.join(__dirname,f))).digest('hex')]));
  write('config',config);write('manifest',{mode,duration_seconds:duration,plan,config,binaries:before.actual_hashes,tool_sha256:tools,nic_profile:nic.profile(baseline),scope:'Original VMs, fixed MTU1500, four transports concurrently; known hot-MTU issue deferred by user'});
  const uploaded=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{await checked(host,'mkdir -p '+remote);const files=['perf_sampler.py',...(role==='egress'?['p02_fixture_node.py']:[]),...(role==='target'?['p04_soak_target.py']:[]),...(role==='client'?['p02_soak_client.py']:[])];for(const f of files)await upload(host,path.join(__dirname,f),remote+'/'+f);if(['target','client'].includes(role))await upload(host,path.join(base,'config.json'),remote+'/config.json');await checked(host,'python3 -',`import ast,pathlib\nfor p in pathlib.Path('${remote}').glob('*.py'):ast.parse(p.read_text())\n`)}));for(const x of uploaded)if(x.status!=='fulfilled')throw x.reason;
  token=await login();group=await call('PUT','/admin/devicegroup',{name:'review_P04_soak_'+stamp,type:'out',connect_host:hosts.egress+':29190',config:'{"protocol":"quic"}'});ownership();
  await checked(hosts.egress,'python3 -c "import sys,json,pathlib;x=json.load(sys.stdin);p=pathlib.Path(x[\'path\']);p.parent.chmod(0o700);p.write_text(json.dumps({\'token\':x[\'token\']}));p.chmod(0o600)"',JSON.stringify({path:remote+'/node-private.json',token:group.token}));
  await start(hosts.egress,nodeUnit,4500,`/usr/bin/python3 ${remote}/p02_fixture_node.py ${remote}/node-private.json`,'--property=MemoryMax=536870912 --property=Restart=on-failure --property=RestartSec=8s');
  const guard='nyanpass-review-p02-sg-'+stamp;guards.push({host:hosts.egress,unit:guard});ownership();await checked(hosts.egress,`systemd-run --quiet --collect --unit=${guard} --on-active=4500s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=30 /usr/bin/systemctl stop ${nodeUnit}`);
  const ready=await until(async()=>{const s=await status(group.id);return s?.diagnostics?.enabled&&s.tunnel_status?.ready&&!s.pending&&s},'Dedicated soak Node did not start');boots.add(ready.diagnostics.boot_id);
  const pid=(await checked(hosts.egress,'systemctl show '+nodeUnit+' -p MainPID --value')).stdout.trim();assert.equal((await checked(hosts.egress,'sha256sum /proc/'+pid+'/exe')).stdout.split(/\s+/)[0],release.node_sha256);write('fixture',{pid:Number(pid),sha256:release.node_sha256,boot_id:ready.diagnostics.boot_id,unit:nodeUnit});
  await start(hosts.target,'nyanpass-review-p02-st-'+stamp,duration+600,`/usr/bin/python3 ${remote}/p04_soak_target.py ${remote}/config.json`);
  const targetReady=await until(async()=>{const t=await artifactJson(hosts.target,'target-progress');return t?.udp_sockets&&[53531,53534].every(p=>t.udp_sockets[String(p)]?.actual_receive_bytes>=config.target_udp_receive_buffer_bytes)&&t},'Target UDP socket buffer not verified');write('target-socket-ready',targetReady.udp_sockets);
  user=await call('PUT','/admin/user',{username:'review_P04_soak_'+stamp});await call('POST','/admin/user/'+user.id,{traffic_enable:0});ownership();
  for(const p of config.protocols)for(const kind of ['udp','tcp']){const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P04_soak_'+p.name+'_'+kind,device_group_in:10,device_group_out:group.id,listen_port:p[kind+'_port'],target_host:hosts.target,target_port:kind==='udp'?53531:53533,protocol:kind,tunnel_type:p.name});rules.push({id:r.id,proto:p.name,kind,port:p[kind+'_port']});ownership()}
  await until(async()=>{const s=await fresh(10);return rules.every(r=>s.results?.some(x=>x.rule_id===r.id&&x.state==='running'))},'Soak rules not running');
  for(const p of config.protocols)await checked(hosts.client,'python3 -',`import socket,concurrent.futures\ndef probe(i):\n p=(b'soak-warmup'+bytes([i]))*6000;p=p[:65536]\n with socket.create_connection(('${hosts.ingress}',${p.tcp_port}),timeout=5) as s:\n  s.settimeout(5);s.sendall(p);b=bytearray()\n  while len(b)<len(p):\n   q=s.recv(len(p)-len(b));assert q;b.extend(q)\n  assert b==p\nwith concurrent.futures.ThreadPoolExecutor(max_workers=4) as e:list(e.map(probe,range(4)))\n`);
  const initial=await until(async()=>{const s=await fresh(10);return config.protocols.every(p=>{const ids=rules.filter(r=>r.proto===p.name).map(r=>r.id),ds=ids.map(id=>s.diagnostics.rules.find(r=>r.rule_id===id)),pool=s.diagnostics.pools.find(p=>p.id===ds[0]?.pool_id);return ds.every(d=>d?.pool_id===pool?.id)&&pool?.references===2&&pool.slots.length===4&&pool.slots.every(s=>s.connected)})&&s},'Soak four-slot pools not ready');write('ready',initial);
  const winFile=path.join(base,'windows.ndjson');winSampler=spawn('powershell.exe',['-NoProfile','-ExecutionPolicy','Bypass','-File',path.join(__dirname,'p02_windows_sampler.ps1'),'-Output',winFile,'-Seconds',String(duration+600)],{windowsHide:true,stdio:'ignore'});winSampler.on('error',e=>write('windows-sampler-error',{error:e.message}));
  for(const [role,host,selector]of [...Object.entries(hosts).map(([r,h])=>[r,h,'-']),['egress_fixture',hosts.egress,'unit:'+nodeUnit]]){const unit='nyanpass-review-p02-ss-'+stamp+'-'+role,file=remote+'/'+role+'.ndjson.gz';samplers.push({role,host,unit,file});ownership();await start(host,unit,duration+500,`/usr/bin/python3 ${remote}/perf_sampler.py ${file} ${duration+450} ${role} ${selector} 10`)}
  await start(hosts.client,clientUnit,duration+120,`/usr/bin/taskset -c 1 /usr/bin/python3 ${remote}/p02_soak_client.py ${remote}/config.json`,'--property=MemoryMax=536870912');
  let lastMinute=-1,lastNic=-Infinity,lastFixtureSample=ready.diagnostics.sampled_at_ms,faultDone=false;
  const actions=new Set();const watchdog=Date.now()+(duration+180)*1000;
  while(true){
   if(stopRequested||fs.existsSync(path.join(base,'CANCEL'))){await checked(hosts.client,`touch ${remote}/CANCEL`);throw Error('Soak cancelled')}
   if(Date.now()>watchdog)throw Error('Soak controller watchdog exceeded');
   const p=await artifactJson(hosts.client,'progress');if(!p){await sleep(500);continue}
   const activeElapsed=Math.min(p.elapsed_seconds,duration);
   const transition=Object.entries(plan).some(([action,scheduled])=>{const e=events.find(e=>e.name===action&&e.phase==='requested');const t=e?(e.monotonic_ns-p.start_monotonic_ns)/1e9:scheduled;return activeElapsed>=t-3&&activeElapsed<=t+(action==='fault'?60:30)});
   if(activeElapsed>=60&&!transition)assert([...p.udp_flows,...p.tcp_flows].every(f=>f.last_send_reply!==null&&f.last_send_reply>=activeElapsed-10),'A flow stayed silent outside the planned transition windows');
   const ingress=await status(10),egress=await status(group.id),target=await artifactJson(hosts.target,'target-progress');
   assert(ingress?.diagnostics?.boot_id===initial.diagnostics.boot_id,'Ingress process changed');
   assert(ingress.diagnostics.udp_buffer_bytes<=128*1024*1024&&ingress.diagnostics.process.rss_bytes<1024**3,'Ingress resource safety limit exceeded');
   if(egress?.diagnostics){boots.add(egress.diagnostics.boot_id);lastFixtureSample=egress.diagnostics.sampled_at_ms;assert(egress.diagnostics.process.rss_bytes<=512*1024**2);if(boots.size>2||boots.size>1&&!faultDone)throw Error('Unexpected dedicated Node restart')}
   if(p.clock_discontinuities.length||p.scheduler_stall_max_seconds>2)throw Error('Client continuity interrupted; raw evidence retained');
   if(Object.values(p.udp).some(x=>x.corrupt)||Object.values(p.tcp).some(x=>x.corrupt))throw Error('Soak content mismatch');
   const frame={controller_time_ms:Date.now(),client:p,ingress,egress,target,connection_events:takeConnectionEvents()};appendControl(frame);
   if(p.elapsed_seconds-lastNic>=60){const health=await nic.capture();const changes=nic.changes(baseline,health);fs.appendFileSync(path.join(base,'nic-history.ndjson'),JSON.stringify({elapsed:p.elapsed_seconds,health,changes})+'\n');assert(!changes.length,changes.join('; '));lastNic=p.elapsed_seconds}
   for(const [action,at]of Object.entries(plan))if(p.elapsed_seconds>=at&&!actions.has(action)){
    actions.add(action);await mark(action,'requested',{scheduled_seconds:at});
    if(action==='fault'){
     faultDone=true;const current=(await checked(hosts.egress,'systemctl show '+nodeUnit+' -p MainPID --value')).stdout.trim();assert(Number(current)>1);assert.equal((await checked(hosts.egress,'sha256sum /proc/'+current+'/exe')).stdout.split(/\s+/)[0],release.node_sha256);
     await checked(hosts.egress,'systemctl kill --kill-whom=main --signal=SIGKILL '+nodeUnit);
    }else{const rule=rules.find(r=>r.proto===(action==='udp_update'?'tls_simple':'quic')&&r.kind===(action==='udp_update'?'udp':'tcp'));const port=action==='udp_update'?53534:53535;await call('POST','/user/forward/'+rule.id,{dest:[hosts.target+':'+port],target_host:hosts.target,target_port:port});await mark(action,'submitted',{rule_id:rule.id,target_port:port});await fresh(10,ingress.diagnostics.sampled_at_ms)}
    await mark(action,'command_completed');
   }
   const minute=Math.floor(p.elapsed_seconds/60);if(minute!==lastMinute){console.log(JSON.stringify({mode,elapsed_seconds:Math.round(p.elapsed_seconds),udp_sent:Object.values(p.udp).reduce((s,x)=>s+x.sent,0),udp_received:Object.values(p.udp).reduce((s,x)=>s+x.received,0),tcp_success:Object.values(p.tcp).reduce((s,x)=>s+x.success,0),ingress_rss_mib:Math.round(ingress.diagnostics.process.rss_bytes/1024**2),fixture_boots:boots.size}));lastMinute=minute}
   save(prefix+'-progress',{base,elapsed_seconds:p.elapsed_seconds,planned_seconds:duration,events,client:p});
   const result=await artifactJson(hosts.client,'result');if(result?.done){clientResult=result;break}
   await sleep(mode==='pilot'?2000:5000);
  }
  assert(clientResult.execution_passed&&clientResult.elapsed_seconds>=duration);assert(actions.size===3&&boots.size===2);
  for(const f of [...clientResult.udp_flows,...clientResult.tcp_flows])assert(f.last_reply>=duration-10&&f.last_send_reply>=duration-10,'A flow did not recover near the end');
  const target=await artifactJson(hosts.target,'target-progress');assert(target.stats['53534:tls_simple']?.packets>0&&target.stats['53535:quic']?.packets>0,'Updated target endpoints not observed');
  const unitStatus=(await checked(hosts.egress,'systemctl show '+nodeUnit+' -p NRestarts -p MainPID')).stdout;assert(unitStatus.includes('NRestarts=1'),'Unexpected restart count');
  const finalPID=unitStatus.match(/MainPID=(\d+)/)?.[1];assert(Number(finalPID)>1);assert.equal((await checked(hosts.egress,'sha256sum /proc/'+finalPID+'/exe')).stdout.split(/\s+/)[0],release.node_sha256);
  const out=await fresh(group.id,lastFixtureSample);write('final-fixture',out);write('target-final',target);write('client-result',clientResult);write('node-unit-final',{output:unitStatus});
  for(const s of samplers)await stopUnit(s.host,s.unit);
  await stopUnit(hosts.client,clientUnit);await stopUnit(hosts.target,'nyanpass-review-p02-st-'+stamp);
  const jobs=[...samplers.map(s=>({host:s.host,remote:s.file,local:path.join(base,s.role+'.ndjson.gz')})),...['udp-events.bin.gz','tcp-events.jsonl.gz','intervals.jsonl.gz','client-metadata.json','events.jsonl','result.json'].map(f=>({host:hosts.client,remote:remote+'/'+f,local:path.join(base,f)})),{host:hosts.target,remote:remote+'/target-intervals.jsonl.gz',local:path.join(base,'target-intervals.jsonl.gz')}];
  for(let i=0;i<jobs.length;i+=3){const got=await Promise.allSettled(jobs.slice(i,i+3).map(j=>download(j.host,j.remote,j.local)));for(const r of got)if(r.status!=='fulfilled')throw r.reason}
  const result={passed:true,business_checks_passed:true,base,mode,duration_seconds:duration,config,binaries:before.actual_hashes,events,client:clientResult,fixture_boots:[...boots],target,scope:'Controlled moderate continuous workload; not maximum capacity; MTU unchanged1500'};save(prefix+'-results',result);write('results',result);completed=true;
 }catch(e){write('failure',{error:e.message});save(prefix+'-results',{passed:false,error:e.message,base,mode,config,events,client:clientResult});throw e}
 finally{
  const errors=[];
  if(units.has(hosts.client+'|'+clientUnit))try{await stopUnit(hosts.client,clientUnit)}catch(e){errors.push(e.message)}
  if(token&&rules.length)try{await pause()}catch(e){errors.push(e.message)}
  for(const {host,unit}of [...units.values()])try{await stopUnit(host,unit)}catch(e){errors.push(e.message)}
  if(!completed&&config){
   const partial=[...samplers.map(s=>({host:s.host,file:s.file,name:'partial-'+s.role+'.ndjson.gz'})),...['udp-events.bin.gz','tcp-events.jsonl.gz','intervals.jsonl.gz','client-metadata.json','events.jsonl','result.json'].map(n=>({host:hosts.client,file:remote+'/'+n,name:'partial-'+n})),{host:hosts.target,file:remote+'/target-progress.json',name:'partial-target-progress.json'},{host:hosts.target,file:remote+'/target-intervals.jsonl.gz',name:'partial-target-intervals.jsonl.gz'}];
   const notes=[];for(const j of partial)try{await download(j.host,j.file,path.join(base,j.name));notes.push({file:j.name,saved:true})}catch(e){notes.push({file:j.name,saved:false,error:e.message})}write('partial-artifacts',notes);
  }
  for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(group)try{await call('DELETE','/admin/devicegroup',{ids:[group.id]})}catch(e){errors.push(e.message)}
  for(const g of guards)for(const suffix of ['.timer','.service'])try{await stopUnit(g.host,g.unit+suffix)}catch(e){errors.push(e.message)}
  if(group)try{await checked(hosts.egress,`python3 -c "import pathlib;pathlib.Path('${remote}/node-private.json').unlink(missing_ok=True)"`)}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  if(winSampler){fs.writeFileSync(path.join(base,'windows.ndjson.stop'),'stop');for(let i=0;i<15&&winSampler.exitCode===null;i++)await sleep(500);if(winSampler.exitCode===null)winSampler.kill()}
  const cleanup={cleaned:!errors.length,base,errors,measurement_complete:completed};write('cleanup',cleanup);save(prefix+'-cleanup',cleanup);if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
