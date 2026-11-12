const fs=require('fs'),path=require('path'),crypto=require('crypto'),zlib=require('zlib'),assert=require('assert/strict');
const {root,hosts,upload,download,save,exec}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {audit}=require('./audit_review');
const {settleTraffic}=require('./settle_traffic');
const nic=require('./nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const phase=process.argv[2]||'pilot';assert(['pilot','udp','tcp','admission'].includes(phase));
 const stamp=Date.now(),date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
 const base=path.join(root,'docs/benchmarks',date,'P06',phase+'-'+stamp),remote='/opt/nyanpass/review-tests/P06/'+phase+'-'+stamp;
 fs.mkdirSync(base,{recursive:true});const write=(n,v)=>fs.writeFileSync(path.join(base,n+'.json'),JSON.stringify(v,null,2));
 const rows=[],rules=[],units=new Map();let token,user,stop=false,baseline;
 let resumeBase,resumeManifest,resumeRows=[],priorRows=[];const freshRoute=process.argv[4]?.replace(/^--fresh-route=/,'');if(freshRoute)assert(['direct','tls_simple','http','quic','ws'].includes(freshRoute));
 if(process.argv[3]){resumeBase=fs.realpathSync(process.argv[3]);assert(resumeBase.startsWith(fs.realpathSync(path.join(root,'docs/benchmarks'))+path.sep),'Resume outside evidence');resumeManifest=JSON.parse(fs.readFileSync(path.join(resumeBase,'manifest.json')));assert.equal(resumeManifest.phase,phase);priorRows=JSON.parse(fs.readFileSync(path.join(resumeBase,'progress.json'))).rows;resumeRows=priorRows.filter(r=>r.spec.route!==freshRoute);}
 const prefix='P06-'+phase,nonce=crypto.randomBytes(16).toString('hex'),targetUnit='nyanpass-review-p06-t-'+stamp;
 const call=(m,p,b)=>request(token,m,p,b),status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 process.on('SIGINT',()=>{stop=true});process.on('SIGTERM',()=>{stop=true});
 const cancelled=()=>stop||fs.existsSync(path.join(base,'CANCEL'));
 async function until(fn,message,seconds=45){const end=Date.now()+seconds*1000;while(true){const r=await fn();if(r)return r;if(Date.now()>end)throw Error(message);await delay(300)}}
 const fresh=(after=0)=>until(async()=>{const s=await status(10);return s.diagnostics?.enabled&&s.diagnostics.sampled_at_ms>after&&!s.pending&&s.applied_version===s.desired_version&&s},'Fresh ingress state unavailable');
 const own=()=>write('ownership',{base,remote,user_id:user?.id,rules,units:[...units.values()]});
 async function start(host,unit,seconds,cmd,extra=''){units.set(host+'|'+unit,{host,unit});own();await checked(host,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=${seconds} --property=LimitNOFILE=32768 ${extra} ${cmd}`)}
 async function stopUnit(host,unit){const r=await exec(host,'systemctl stop '+unit);if(r.code){const q=await checked(host,'systemctl show '+unit+' -p LoadState -p ActiveState');assert(q.stdout.includes('LoadState=not-found')&&q.stdout.includes('ActiveState=inactive'),'Owned unit did not stop')}units.delete(host+'|'+unit)}
 async function pause(){for(const r of rules)if(!r.paused){await call('POST','/user/forward/'+r.id,{paused:true});r.paused=true}await until(async()=>{const s=await fresh();return !s.diagnostics.udp_sessions&&!s.diagnostics.udp_buffer_bytes&&rules.every(r=>s.results?.some(x=>x.rule_id===r.id&&x.state==='paused'))},'Resources not reclaimed');if(rules.length)await settleTraffic(rules.map(r=>r.id))}
 async function fixtureState(){const r=await checked(hosts.target,'python3 -',`import subprocess,pathlib,json,hashlib
u='${targetUnit}'
a=subprocess.check_output(['systemctl','is-active',u],text=True).strip();assert a=='active'
pid=int(subprocess.check_output(['systemctl','show',u,'-p','MainPID','--value'],text=True));assert pid>1
p=pathlib.Path('/proc')/str(pid);s=dict(x.split(':',1) for x in (p/'status').read_text().splitlines());print(json.dumps({'pid':pid,'sha256':hashlib.sha256((p/'exe').read_bytes()).hexdigest(),'rss_kib':int(s.get('VmRSS','0 kB').split()[0])}))
`);const x=JSON.parse(r.stdout);assert.equal(x.sha256,crypto.createHash('sha256').update(fs.readFileSync(path.join(root,'release/bin/review/P06/capacity_probe_linux'))).digest('hex'),'Target fixture binary differs');return x;}
 async function test(spec){
  assert(!cancelled(),'Capacity cancelled');
  const reused=resumeRows.find(r=>r.spec.key===spec.key);
  if(reused){assert.deepEqual(reused.spec,spec,'Resume condition differs');rows.push({...reused,reused_from:resumeBase});write('progress',{phase,rows});save(prefix+'-progress',{base,phase,completed:rows.length,last:spec.key,reused:true});console.log(JSON.stringify({phase,completed:rows.length,key:spec.key,reused:true,qualified:reused.qualified}));return reused;}
  await pause();
  const key=String(rows.length+1).padStart(3,'0')+'-'+spec.key,folder=path.join(base,key),rdir=remote+'/'+key;fs.mkdirSync(folder,{recursive:true});
  const active=spec.route==='direct'?[]:rules.filter(r=>spec.global?r.global:r.route===spec.route&&!r.global);
  const previous=await fresh();for(const r of active){await call('POST','/user/forward/'+r.id,{paused:false});r.paused=false}
  const readyState=await until(async()=>{const s=await fresh(previous.diagnostics.sampled_at_ms);return active.every(r=>s.results?.some(x=>x.rule_id===r.id&&x.state==='running')&&s.diagnostics.rules.some(x=>x.rule_id===r.id&&x.udp))&&s},'Capacity rule not running');
  const connected=s=>active.every(r=>s.diagnostics.rules.some(x=>x.rule_id===r.id&&s.diagnostics.pools.some(p=>p.id===x.pool_id&&p.slots.length===4&&p.slots.every(slot=>slot.connected))));
  if(!connected(readyState)){
   fs.writeFileSync(path.join(folder,'pool-before-warmup.json'),JSON.stringify(readyState,null,2));
   const warmer=spec.global?rules.find(r=>r.route==='tls_simple'&&!r.global):active[0];assert(warmer);
   if(warmer.paused){await call('POST','/user/forward/'+warmer.id,{paused:false});warmer.paused=false;await until(async()=>{const s=await fresh();return s.results.some(r=>r.rule_id===warmer.id&&r.state==='running')},'Warmup TCP rule not running')}
   const warm=await checked(hosts.client,'python3 -',`import socket,concurrent.futures,json
p=bytes.fromhex('${nonce}')+bytes(48)
def probe(i):
 with socket.create_connection(('${hosts.ingress}',${warmer.port}),timeout=5) as c:
  c.settimeout(5);c.sendall(p);b=bytearray()
  while len(b)<len(p):
   q=c.recv(len(p)-len(b));assert q;b.extend(q)
  assert bytes(b)==p
with concurrent.futures.ThreadPoolExecutor(max_workers=4) as e:list(e.map(probe,range(4)))
print(json.dumps({'valid_tcp_echo_warmups':4}))
`);fs.writeFileSync(path.join(folder,'warmup.json'),warm.stdout);
   if(spec.global){await call('POST','/user/forward/'+warmer.id,{paused:true});warmer.paused=true;}
  }
  const before=await until(async()=>{const s=await fresh(readyState.diagnostics.sampled_at_ms);return connected(s)&&s},'Capacity four-slot warmup did not converge');
  const fixtureBefore=await fixtureState();
  const outBefore=await status(20),nicBefore=await nic.capture();assert(!nic.changes(baseline,nicBefore).length,'NIC changed');
  const cfg={role:'client',kind:spec.kind,host:spec.route==='direct'?hosts.target:hosts.ingress,ports:spec.route==='direct'?[53531]:active.map(r=>r.port),nonce,flows:spec.flows,pps:spec.pps||100,size:spec.size||64,seconds:spec.seconds||20,ramp_per_second:200};write(key+'-config',cfg);
  await checked(hosts.client,'mkdir -p '+rdir);await upload(hosts.client,path.join(base,key+'-config.json'),rdir+'/config.json');
  const seconds=Math.ceil(cfg.flows/cfg.ramp_per_second)+cfg.seconds+25,clientUnit='nyanpass-review-p06-c-'+stamp+'-'+rows.length;
  const samplers=[];for(const [role,host]of Object.entries(hosts)){const unit='nyanpass-review-p06-s-'+stamp+'-'+rows.length+'-'+role,file=rdir+'/'+role+'.ndjson.gz';await checked(host,'mkdir -p '+rdir);await start(host,unit,seconds+5,`/usr/bin/python3 ${remote}/perf_sampler.py ${file} ${seconds} ${role} - 10`);samplers.push({role,host,unit,file})}
  const control=[];let finished=false,result,error;
  units.set(hosts.client+'|'+clientUnit,{host:hosts.client,unit:clientUnit});own();
  const running=exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${clientUnit} --property=RuntimeMaxSec=${seconds} --property=LimitNOFILE=32768 --property=MemoryMax=805306368 ${remote}/capacity_probe ${rdir}/config.json`).then(r=>{result=r;finished=true},e=>{error=e;finished=true});
  try{while(!finished){assert(!cancelled(),'Capacity cancelled');const ingress=await status(10),egress=await status(20);control.push({time_ms:Date.now(),ingress,egress});assert(ingress.diagnostics.boot_id===before.diagnostics.boot_id&&egress.diagnostics.boot_id===outBefore.diagnostics.boot_id,'Original Node restarted');for(const s of [ingress,egress])assert(s.diagnostics.process.rss_bytes<1024**3,'Node RSS safety guard reached');assert(ingress.diagnostics.udp_sessions<=4096&&ingress.diagnostics.udp_buffer_bytes<=128*1024**2,'Global UDP budget exceeded');await delay(1000)}}catch(e){error=e;await stopUnit(hosts.client,clientUnit)}
  await running;fs.writeFileSync(path.join(folder,'stdout.json'),result?.stdout||'');fs.writeFileSync(path.join(folder,'stderr.txt'),result?.stderr||'');fs.writeFileSync(path.join(folder,'control.json.gz'),zlib.gzipSync(JSON.stringify(control)));
  for(const s of samplers){await stopUnit(s.host,s.unit);await download(s.host,s.file,path.join(folder,s.role+'.ndjson.gz'))}await stopUnit(hosts.client,clientUnit);
  const guardStopped=error?.message==='Node RSS safety guard reached';
  if(error&&!guardStopped)throw error;let measured;
  if(guardStopped){const partial=await checked(hosts.client,'cat '+rdir+'/progress.json');fs.writeFileSync(path.join(folder,'partial-progress.json'),partial.stdout);measured={...JSON.parse(partial.stdout),config:cfg,actual_send_pps:null,partial:true,stopped_by_guard:error.message,rtt_ms:{p99_upper:null}};}
  else{assert.equal(result.code,0,result.stderr);measured=JSON.parse(result.stdout);assert.equal(measured.config.nonce,nonce);const expected=cfg.seconds+(cfg.kind==='udp'?3:cfg.flows/cfg.ramp_per_second),upper=cfg.seconds+(cfg.kind==='udp'?Math.max(3,cfg.flows/cfg.pps):cfg.flows/cfg.ramp_per_second);assert(measured.elapsed_seconds>=expected-.1&&measured.elapsed_seconds<=upper+3,'Client continuity/duration outside measurement window');assert(!measured.corrupt&&!measured.duplicate,'Content mismatch/duplicate');}
  const endSample=(await fresh()).diagnostics.sampled_at_ms,after=await fresh(endSample),outAfter=await status(20),nicAfter=await nic.capture();assert(!nic.changes(nicBefore,nicAfter).length,'NIC health changed');
  const fixtureAfter=await fixtureState();assert.equal(fixtureBefore.pid,fixtureAfter.pid,'Target fixture changed during measurement');
  const loss=measured.sent?(measured.sent-measured.received)*100/measured.sent:null;
  const qualified=!guardStopped&&(spec.kind==='udp'?measured.actual_send_pps>=cfg.pps*.95&&loss!==null&&loss<=.1&&!measured.socket_errors&&measured.rtt_ms.p99_upper!==null&&measured.rtt_ms.p99_upper<=100:measured.opened===cfg.flows&&measured.hold_samples>=cfg.seconds-3&&measured.hold_min_active===cfg.flows&&!measured.socket_errors&&measured.rtt_ms.p99_upper!==null&&measured.rtt_ms.p99_upper<=100);
  const row={spec,cfg,folder,measured,fixtureBefore,fixtureAfter,measurement_complete:!guardStopped,stopped_by_guard:guardStopped?error.message:null,loss_percent:loss,qualified,before,after,outBefore,outAfter,nicBefore,nicAfter};write(key+'-result',row);rows.push(row);save(prefix+'-progress',{base,phase,completed:rows.length,last:spec.key,qualified,measured});write('progress',{phase,rows});console.log(JSON.stringify({phase,completed:rows.length,key:spec.key,qualified,sent:measured.sent,received:measured.received,pps:measured.actual_send_pps,opened:measured.opened,loss_percent:loss,p99_ms:measured.rtt_ms.p99_upper}));await pause();if(guardStopped){console.log(JSON.stringify({phase,state:'cooldown_after_memory_guard',key:spec.key}));await until(async()=>{const a=await fresh(),b=await status(20);return [a,b].every(x=>x.diagnostics.process.rss_bytes<900*1024**2)},'Original Node did not cool below RSS safety margin',300);}return row;
 }
 try{
  const before=await audit('P06'),release=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/P03-lowat-release-package.json')));assert(before.actual_hashes.every(x=>x.sha256===(x.host===hosts.master?release.master_sha256:release.node_sha256)));
  if(phase!=='pilot'){const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,'P06-pilot-'+n+'.json'))),p=read('results'),c=read('cleanup'),a=read('final-audit'),m=JSON.parse(fs.readFileSync(path.join(p.base,'manifest.json')));assert(p.passed&&p.rows.length===6&&p.rows.every(r=>r.qualified)&&c.cleaned&&a.passed&&c.base===p.base&&a.base===p.base,'Current pilot incomplete');assert.deepEqual(m.before.actual_hashes,before.actual_hashes);assert.equal(m.generator_sha256,crypto.createHash('sha256').update(fs.readFileSync(path.join(root,'release/bin/review/P06/capacity_probe_linux'))).digest('hex'),'Pilot generator differs')}
  baseline=await nic.capture();assert(!nic.changes(baseline,baseline).length);if(resumeManifest){assert.deepEqual(resumeManifest.before.actual_hashes,before.actual_hashes);assert.equal(resumeManifest.generator_sha256,crypto.createHash('sha256').update(fs.readFileSync(path.join(root,'release/bin/review/P06/capacity_probe_linux'))).digest('hex'));assert.deepEqual(resumeManifest.nic_profile,nic.profile(baseline));for(const row of resumeRows)assert(!nic.changes(row.nicBefore,baseline).length,'Resume NIC/boot differs');}write('manifest',{phase,resume_from:resumeBase,fresh_route:freshRoute,prior_observations:priorRows.map(r=>({key:r.spec.key,folder:r.folder,qualified:r.qualified,measurement_complete:r.measurement_complete})),release,before,nic_profile:nic.profile(baseline),generator_sha256:crypto.createHash('sha256').update(fs.readFileSync(path.join(root,'release/bin/review/P06/capacity_probe_linux'))).digest('hex'),criteria:{udp_loss_percent_max:.1,p99_rtt_ms_max:100,actual_offered_fraction_min:.95,tcp_all_connections_hold:true,node_rss_guard_bytes:1024**3},scope:'Bounded laboratory echo workload, original VMs; capacity is conditional, not universal user count'});
  const uploaded=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{await checked(host,'mkdir -p '+remote);await upload(host,path.join(__dirname,'perf_sampler.py'),remote+'/perf_sampler.py');if(['target','client'].includes(role)){await upload(host,path.join(root,'release/bin/review/P06/capacity_probe_linux'),remote+'/capacity_probe');await checked(host,'chmod 700 '+remote+'/capacity_probe')}}));for(const r of uploaded)if(r.status!=='fulfilled')throw r.reason;
  const server={role:'server',ports:[53531,53531],nonce,seconds:7200};write('server-config',server);await upload(hosts.target,path.join(base,'server-config.json'),remote+'/config.json');
  await start(hosts.target,targetUnit,7220,`${remote}/capacity_probe ${remote}/config.json`,'--property=MemoryMax=805306368');
  await until(async()=>{const r=await checked(hosts.target,`ss -H -lnut '( sport = :53531 )'`);return r.stdout.includes('tcp')&&r.stdout.includes('udp')},'Capacity target not listening');
  token=await login();user=await call('PUT','/admin/user',{username:'review_P06_'+stamp});await call('POST','/admin/user/'+user.id,{traffic_enable:0,connection_limit:0,ip_limit:0,speed_limit:0});own();
  for(const [i,route]of ['tls_simple','http','quic','ws'].entries()){const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P06_'+route,device_group_in:10,device_group_out:20,listen_port:19181+i,target_host:hosts.target,target_port:53531,protocol:'all',tunnel_type:route,paused:true});rules.push({id:r.id,route,port:19181+i,paused:Boolean(r.paused)});own()}
  await pause();
  const routes=['direct','tls_simple','http','quic','ws'];
  if(phase==='pilot'){for(const route of ['direct','tls_simple','quic']){const u=await test({key:route+'-udp-pilot',route,kind:'udp',flows:16,pps:1000,size:64,seconds:5});assert(u.qualified);const t=await test({key:route+'-tcp-pilot',route,kind:'tcp',flows:16,seconds:5});assert(t.qualified)}}
  if(phase==='udp')for(const route of routes)for(const size of [64,1400]){let firstFail;const candidates=[];for(const pps of [10000,25000,50000,100000,200000]){const row=await test({key:route+'-udp-'+size+'-'+pps,route,kind:'udp',flows:64,pps,size,seconds:15});if(row.qualified)candidates.push(row);else{firstFail=row;break}}
   for(const row of candidates.reverse()){const confirmed=[];for(let rep=1;rep<=3;rep++)confirmed.push(await test({...row.spec,key:row.spec.key+'-confirm-pass-'+rep,seconds:30,confirmation:'pass',rep}));if(confirmed.every(r=>r.qualified))break;}
   if(firstFail)for(let rep=1;rep<=3;rep++)await test({...firstFail.spec,key:firstFail.spec.key+'-confirm-fail-'+rep,seconds:30,confirmation:'fail',rep});
  }
  if(phase==='tcp')for(const route of routes){let firstFail;const candidates=[];for(const flows of (route==='quic'?[64,256,400,401,1024]:[64,256,1024,2048,4096,8192])){const row=await test({key:route+'-tcp-'+flows,route,kind:'tcp',flows,seconds:20});if(row.qualified)candidates.push(row);else{firstFail=row;break}}
   for(const row of candidates.reverse()){const confirmed=[];for(let rep=1;rep<=3;rep++)confirmed.push(await test({...row.spec,key:row.spec.key+'-confirm-pass-'+rep,seconds:30,confirmation:'pass',rep}));if(confirmed.every(r=>r.qualified))break;}
   if(firstFail&&!firstFail.stopped_by_guard)await test({...firstFail.spec,key:firstFail.spec.key+'-confirm-fail',seconds:30,confirmation:'fail'});
  }
  if(phase==='admission'){
   for(const route of routes.filter(r=>r!=='direct'))for(let rep=1;rep<=3;rep++){const row=await test({key:route+'-1100-sources-'+rep,route,kind:'udp',flows:1100,pps:100,size:64,seconds:20});const expected=route==='quic'?400:1024;assert.equal(row.measured.opened,expected,'Established session/transport boundary changed');if(route!=='quic')assert(Math.max(...row.after.diagnostics.rules.filter(r=>r.rule_id===rules.find(x=>x.route===route).id).map(r=>r.udp.sessions))===1024)}
   for(let i=0;i<5;i++){const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P06_global_'+i,device_group_in:10,device_group_out:20,listen_port:19185+i,target_host:hosts.target,target_port:53531,protocol:'udp',tunnel_type:'tls_simple',paused:true});rules.push({id:r.id,route:'tls_simple',global:true,port:19185+i,paused:Boolean(r.paused)});own()}
   for(let rep=1;rep<=3;rep++){const row=await test({key:'global-4200-sources-'+rep,route:'tls_simple',global:true,kind:'udp',flows:4200,pps:300,size:64,seconds:20});assert.equal(row.measured.opened,4096,'Global admission boundary changed');assert.equal(row.after.diagnostics.udp_sessions,4096)}
  }
  const usedFolders=new Set(rows.map(r=>r.folder)),superseded_rows=priorRows.filter(r=>!usedFolders.has(r.folder));
  save(prefix+'-results',{passed:true,phase,base,rows,superseded_rows,scope:'Measured boundary/lower bound only under declared echo load and resource guards'});write('results',{passed:true,phase,base,rows,superseded_rows});
 }catch(e){write('failure',{error:e.message,completed:rows.length});save(prefix+'-results',{passed:false,phase,base,error:e.message,completed:rows.length});throw e}
 finally{const errors=[];if(token)try{await pause()}catch(e){errors.push(e.message)}for(const {host,unit}of [...units.values()])try{await stopUnit(host,unit)}catch(e){errors.push(e.message)}for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}write('cleanup',{cleaned:!errors.length,base,errors});save(prefix+'-cleanup',{cleaned:!errors.length,base,errors});assert(!errors.length,errors.join('; '))}
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
