const fs=require('fs'),path=require('path'),zlib=require('zlib'),crypto=require('crypto');
const {root,hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {settleTraffic}=require('./settle_traffic');
const {audit}=require('./audit_review');
const nic=require('./nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const mode=process.argv[2]||'pilot';if(!['pilot','matrix','trace','trace-after','trace-stages','trace-stages-lowat','trace-stages-lowat256','trace-stages-repeat','trace-stages-lowat-repeat','trace-lowat-release'].includes(mode))throw Error('Unexpected mode');
 const trace=mode.startsWith('trace'),output=trace?'M03-fairness':'M03-weak';
 const stages=mode.startsWith('trace-stages'),profiles=stages?['delay']:trace?['baseline','delay']:['baseline','delay','loss','jitter','rate'],protocols=trace?['tls_simple']:['tls_simple','quic'],repetitions=trace?1:3;
 const resumeFrom=process.argv[3],reused=new Set();
 if(trace&&resumeFrom)throw Error('Trace does not reuse measurement rows');
 if(resumeFrom&&!path.resolve(resumeFrom).toLowerCase().startsWith(path.join(root,'docs/benchmarks').toLowerCase()+path.sep))throw Error('Resume outside benchmark directory');
 const date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
 const batch='weak-'+mode+'-'+Date.now(),base=path.join(root,'docs/benchmarks',date,'M03',batch),remote='/opt/nyanpass/review-tests/P02/'+batch;
 fs.mkdirSync(base,{recursive:true});const write=(n,x)=>fs.writeFileSync(path.join(base,n+'.json'),JSON.stringify(x,null,2));
 const stageSession=stages?require('./p03_stage_session').session(mode.includes('lowat256')?'lowat256':mode.includes('lowat')?'lowat':'baseline',write):null;
 let token,user,group,stop=false;const rules=[],units=new Map(),guards=[],networkRoles=new Set(),rows=[];
 process.on('SIGINT',()=>{stop=true});process.on('SIGTERM',()=>{stop=true});
 const call=(method,route,body)=>request(token,method,route,body),status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 const remember=()=>write('ownership',{group_id:group?.id,user_id:user?.id,rule_ids:rules.map(r=>r.id),units:[...units.values()],guards,network_roles:[...networkRoles],remote});
 async function until(fn,label,seconds=60){const end=Date.now()+seconds*1000;while(true){try{const v=await fn();if(v)return v}catch(e){if(!e.message.includes('404 节点未连接'))throw e}if(Date.now()>end)throw Error(label);await delay(250)}}
 async function stopUnit(host,unit){const r=await exec(host,'systemctl stop '+unit);if(r.code!==0){const s=await checked(host,'systemctl show '+unit+' -p LoadState -p ActiveState');if(!s.stdout.includes('LoadState=not-found')||!s.stdout.includes('ActiveState=inactive'))throw Error('Owned unit stop failed: '+unit)}units.delete(host+'|'+unit)}
 async function startUnit(host,unit,seconds,cmd){units.set(host+'|'+unit,{host,unit});remember();await checked(host,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=${seconds} ${cmd}`)}
 const network=(role,action)=>checked(hosts[role],`python3 ${remote}/p02_netem.py ${action}`).then(r=>JSON.parse(r.stdout));
 async function guard(role,seconds){const unit='nyanpass-review-p02-ng-'+batch.split('-').pop()+'-'+role;
  guards.push({host:hosts[role],unit,role});remember();await checked(hosts[role],`systemd-run --quiet --collect --unit=${unit} --on-active=${seconds}s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=30 /usr/bin/python3 ${remote}/p02_netem.py cleanup`);return unit;
 }
 async function clearNetwork(){const errors=[];for(const role of [...networkRoles])try{await network(role,'cleanup');networkRoles.delete(role)}catch(e){errors.push(e.message)}if(errors.length)throw Error(errors.join('; '))}
 async function profile(name){for(const g of guards)await checked(g.host,'systemctl restart '+g.unit+'.timer');const a=await Promise.allSettled(['ingress','egress'].map(async role=>({role,...await network(role,'profile '+name)})));for(const r of a)if(r.status!=='fulfilled')throw r.reason;return a.map(r=>r.value)}
 async function fresh(id,after=0){return until(async()=>{const s=await status(id);return s.diagnostics?.enabled&&s.diagnostics.sampled_at_ms>after&&!s.pending&&s.applied_version===s.desired_version&&s},'Fresh rule/diagnostic state unavailable')}
 async function pauseAll(){for(const r of rules)await call('POST','/user/forward/'+r.id,{paused:true});await until(async()=>{const s=await fresh(10);return rules.every(r=>s.results?.some(x=>x.rule_id===r.id&&x.state==='paused'))&&s.diagnostics.udp_buffer_bytes===0&&s.diagnostics.udp_sessions===0},'Owned weak rules did not release UDP resources');await settleTraffic(rules.map(r=>r.id))}
 async function activate(proto,folder){const at=(await fresh(10)).diagnostics.sampled_at_ms;for(const r of rules.filter(x=>x.proto===proto))await call('POST','/user/forward/'+r.id,{paused:false});await until(async()=>{const s=await fresh(10,at);return rules.filter(x=>x.proto===proto).every(r=>s.results?.some(x=>x.rule_id===r.id&&x.state==='running'))},'Weak test rules not running');
  const bulk=rules.find(r=>r.proto===proto&&r.kind==='bulk');const warm=await exec(hosts.client,`timeout 15s iperf3 -c ${hosts.ingress} -p ${bulk.port} -t 1 -P 4 -A 1 -J`);if(folder){fs.writeFileSync(path.join(folder,'warmup.json'),warm.stdout);fs.writeFileSync(path.join(folder,'warmup.stderr.txt'),warm.stderr||'')}if(warm.code!==0)throw Error('Physical prewarm failed (code '+warm.code+'); raw output retained');
  return until(async()=>{const s=await fresh(10,at),r=s.diagnostics.rules.find(r=>r.rule_id===bulk.id),p=s.diagnostics.pools.find(p=>p.id===r?.pool_id);return p?.slots.length===4&&p.references===3&&p.slots.every(x=>x.connected)&&rules.filter(x=>x.proto===proto).every(r=>{const d=s.diagnostics.rules.find(x=>x.rule_id===r.id);return d?.pool_id===p.id&&(r.kind!=='udp'||!!d.udp)})&&s},'Dedicated physical pool not warm');
 }
 async function canary(){const r=await checked(hosts.ingress,'python3 -',`import socket,time,json\na=[]\nwith socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as s:\n s.connect(('${hosts.egress}',29191));s.settimeout(1)\n for i in range(20):\n  p=('canary-'+str(i)).encode();t=time.monotonic();s.send(p);assert s.recv(1024)==p;a.append((time.monotonic()-t)*1000);time.sleep(.02)\nprint(json.dumps({'packets':len(a),'rtt_ms':a,'max_ms':max(a)}))\n`);return JSON.parse(r.stdout)}
 async function client(proto,kind,key){const r=rules.filter(r=>r.proto===proto),udp=r.find(r=>r.kind==='udp').port,bulk=r.find(r=>r.kind==='bulk').port,tcp=r.find(r=>r.kind==='tcp').port;
  const unit='nyanpass-review-p02-wc-'+key;units.set(hosts.client+'|'+unit,{host:hosts.client,unit});remember();
  const result=await exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=60 --property=MemoryMax=268435456 /usr/bin/taskset -c 1 /usr/bin/python3 ${remote}/${stages?'p03_stage_client.py':'p02_weak_client.py'} ${hosts.ingress} ${udp} ${bulk} ${tcp} ${kind}`);
  await stopUnit(hosts.client,unit);return result;
 }
 save(output+'-'+mode+'-progress',{base,rows});
 try{
  const pre=await audit('M03');write('before-audit',pre);const baseline=await nic.capture();write('nic-before',baseline);if(nic.changes(baseline,baseline).length)throw Error('NIC baseline unavailable');
  if(trace){const before=await require('./p03_network_state').capture(baseline,remote);if(before.some(x=>x.listeners||x.timers||x.running_units||x.private_config_exists||x.netem_state_exists||x.iperf_pids))throw Error('Trace resources not initially empty');write('network-before',before)}
  const releaseName=mode==='trace-lowat-release'?'M03-release-package.json':(mode==='trace-after'||stages)?'P03-window-release-package.json':'P02-age-release-package.json';
  const release=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review',releaseName)));if(pre.actual_hashes.some(r=>r.sha256!==(r.host===hosts.master?release.master_sha256:release.node_sha256)))throw Error('Deployment differs from selected release');
  if(resumeFrom){
   const m=JSON.parse(fs.readFileSync(path.join(resumeFrom,'manifest.json'))),f=JSON.parse(fs.readFileSync(path.join(resumeFrom,'fixture.json'))),c=JSON.parse(fs.readFileSync(path.join(resumeFrom,'cleanup.json')));
   if(!c.cleaned||f.sha256!==release.node_sha256||JSON.stringify(m.binaries)!==JSON.stringify(pre.actual_hashes)||JSON.stringify(m.nic_profile)!==JSON.stringify(nic.profile(baseline)))throw Error('Resume version/NIC/cleanup differs');
   const candidates=fs.readdirSync(resumeFrom,{withFileTypes:true}).filter(f=>f.isDirectory()&&fs.existsSync(path.join(resumeFrom,f.name,'result.json'))).map(f=>JSON.parse(fs.readFileSync(path.join(resumeFrom,f.name,'result.json'))));
   for(const proto of ['tls_simple','quic'])for(const name of ['baseline','delay','loss','jitter','rate']){
    const rr=candidates.filter(r=>r.proto===proto&&r.profile===name);if(rr.length!==3||new Set(rr.map(r=>r.rep)).size!==3)continue;
    for(const r of rr){if(r.measured.client_cpu!==1||r.measured.probe_bytes!==64||r.measured.probe_target_pps!==100||r.measured.timing.idle_seconds!==8||r.measured.timing.iperf_total_seconds!==23||r.measured.timing.receive_drain_seconds!==12||r.measured.corrupt)throw Error('Resume workload differs');
     for(const n of [...r.network_before,...r.network_after]){const o=n.ifb_qdisc[0].options;if(o.limit!==4096||(o.rate?.rate||0)!==(name==='rate'?1250000:0)||(o['loss-random']?.loss||0)!==(name==='loss'?.01:0)||(o.delay?.delay||0)!==(name==='delay'?.04:name==='jitter'?.02:0)||(o.delay?.jitter||0)!==(name==='jitter'?.01:0))throw Error('Resume netem parameters differ');}
     const ports=proto==='tls_simple'?[19181,19182,19183]:[19184,19185,19186],ids=r.before.results.filter(x=>ports.includes(x.active_port)&&x.state==='running').map(x=>x.rule_id),diag=ids.map(id=>r.before.diagnostics.rules.find(x=>x.rule_id===id));if(ids.length!==3||new Set(diag.map(d=>d.pool_id)).size!==1||r.before.diagnostics.pools.find(p=>p.id===diag[0].pool_id)?.references!==3)throw Error('Resume did not have all selected rules ready');
     const health=JSON.parse(fs.readFileSync(path.join(r.folder,'nic-after.json'))),oldHealth=JSON.parse(fs.readFileSync(path.join(resumeFrom,'nic-before.json')));if(nic.changes(oldHealth,health).length||nic.changes(health,baseline).length)throw Error('Resume NIC health changed');
     if(!r.recovery.summary.recovery.udp_received||!r.recovery.summary.recovery.tcp_successes)throw Error('Resume did not recover');
    }
    for(const r of rr)rows.push({...r,reused_from:resumeFrom});reused.add(proto+'|'+name);
   }
  }
  write('manifest',{mode,batch,binaries:pre.actual_hashes,client_cpu:1,profiles,protocols,repetitions:mode==='pilot'?1:repetitions,nic_profile:nic.profile(baseline),resumed_from:resumeFrom||null,reused_conditions:[...reused],scope:trace?'M03 published TCP buffer candidate baseline/delay regression; no hot MTU change':'Dedicated original VM2 process/port; MTU belongs to subsequent P02-B.2',tools:Object.fromEntries(['verify_m03_fairness.js','p02_netem.py',stages?'p03_stage_client.py':'p02_weak_client.py',...(trace?['p03_tcp_snapshot.py']:[])].map(f=>[f,crypto.createHash('sha256').update(fs.readFileSync(path.join(__dirname,f))).digest('hex')]))});save(output+'-'+mode+'-progress',{base,rows});
  const uploaded=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{await checked(host,'mkdir -p '+remote);const files=['perf_sampler.py',...(trace&&role!=='master'?['p03_tcp_snapshot.py']:[]),...(role==='client'?[stages?'p03_stage_client.py':'p02_weak_client.py']:[]),...(['ingress','egress'].includes(role)?['p02_netem.py']:[]),...(['target','egress'].includes(role)?['p02_weak_targets.py']:[]),...(role==='egress'?['p02_fixture_node.py']:[])];for(const f of files)await upload(host,path.join(__dirname,f),remote+'/'+f);await checked(host,'python3 -',`import ast,pathlib\nfor f in pathlib.Path('${remote}').glob('*.py'):ast.parse(f.read_text())\n`)}));for(const r of uploaded)if(r.status!=='fulfilled')throw r.reason;
  token=await login();group=await call('PUT','/admin/devicegroup',{name:'review_P02_weak_'+Date.now(),type:'out',connect_host:hosts.egress+':29190',config:'{"protocol":"quic"}'});remember();
  await checked(hosts.egress,'python3 -c "import sys,json,pathlib,os; x=json.load(sys.stdin);p=pathlib.Path(x[\'path\']);p.parent.chmod(0o700);p.write_text(json.dumps({\'token\':x[\'token\']}));p.chmod(0o600)"',JSON.stringify({path:remote+'/node-private.json',token:group.token}));
  await startUnit(hosts.egress,'nyanpass-review-p02-wn-'+batch.split('-').pop(),3300,`--property=MemoryMax=536870912 /usr/bin/python3 ${remote}/p02_fixture_node.py ${remote}/node-private.json`);
  const out=await until(async()=>{const s=await status(group.id);return s.tunnel_status?.ready&&s.diagnostics?.enabled&&!s.pending&&s},'Dedicated tunnel Node not ready');
  const nodeUnit='nyanpass-review-p02-wn-'+batch.split('-').pop(),pid=(await checked(hosts.egress,'systemctl show '+nodeUnit+' -p MainPID --value')).stdout.trim();
  const actual=(await checked(hosts.egress,'sha256sum /proc/'+pid+'/exe')).stdout.trim().split(/\s+/)[0];if(actual!==release.node_sha256)throw Error('Fixture does not run accepted Node binary');write('fixture',{group_id:group.id,pid:Number(pid),sha256:actual,unit:nodeUnit});
  await startUnit(hosts.target,'nyanpass-review-p02-wt-'+batch.split('-').pop(),3300,`/usr/bin/python3 ${remote}/p02_weak_targets.py target 3290`);
  await startUnit(hosts.egress,'nyanpass-review-p02-wcan-'+batch.split('-').pop(),3300,`/usr/bin/python3 ${remote}/p02_weak_targets.py canary 3290`);
  user=await call('PUT','/admin/user',{username:'review_P02_weak_'+Date.now()});await call('POST','/admin/user/'+user.id,{traffic_enable:0});remember();
  for(const [i,proto]of ['tls_simple','quic'].entries())for(const [j,kind,target]of [[0,'udp',53531],[1,'bulk',5201],[2,'tcp',53533]]){const port=19181+i*3+j,r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P02_weak_'+proto+'_'+kind,device_group_in:10,device_group_out:group.id,listen_port:port,target_host:hosts.target,target_port:target,protocol:kind==='udp'?'udp':'tcp',tunnel_type:proto});rules.push({id:r.id,port,proto,kind});remember()}
  await pauseAll();
  if(stages){const boot=(await fresh(10)).diagnostics.boot_id;await stageSession.activate();await until(async()=>{const s=await status(10);return s.diagnostics?.boot_id!==boot&&s.diagnostics?.enabled&&!s.pending&&s.applied_version===s.desired_version&&s},'Instrumented ingress not ready')}
  if(mode==='pilot'){
   const b=await activate('tls_simple');write('pilot-before',b);
   write('canary-baseline',await canary());
   for(const role of ['ingress','egress']){await guard(role,12);networkRoles.add(role);remember();write('setup-'+role,await network(role,'setup '+role));write('delay-'+role,await network(role,'profile delay'))}
   const c=await canary();write('canary-impaired',c);
   const probe=await checked(hosts.client,'python3 -',`import socket,json,time\na=[]\nwith socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as s:\n s.connect(('${hosts.ingress}',19181));s.settimeout(2)\n for i in range(10):\n  p=('pilot-'+str(i)).encode();t=time.monotonic();s.send(p);assert s.recv(1024)==p;a.append((time.monotonic()-t)*1000)\nprint(json.dumps({'packets':len(a),'rtt_ms':a,'median_ms':sorted(a)[len(a)//2]}))\n`);const q=JSON.parse(probe.stdout);write('pilot-probe',q);if(q.median_ms<60||c.max_ms>20)throw Error('Isolation pilot did not separate tunnel and canary');
   await delay(13000);
   for(const role of ['ingress','egress']){const r=await network(role,'snapshot');write('timer-restored-'+role,r);if(r.ifb.length||r.ingress_filters.some(f=>[49190,49191].includes(f.pref)))throw Error('Automatic rollback did not remove impairment');networkRoles.delete(role)}
   const r=await client('tls_simple','recovery',Date.now());write('pilot-recovery',r);if(r.code!==0)throw Error('Pilot did not recover after automatic rollback');
   save('P02-weak-pilot-results',{passed:true,base,scope:'Exact-filter isolation and actual automatic rollback only',tunnel_rtt_ms:q,canary:c});
  }else{
   const pilot=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/P02-weak-pilot-results.json')));if(!pilot.passed)throw Error('Isolation pilot not accepted');
   for(const role of ['ingress','egress']){await guard(role,120);networkRoles.add(role);remember();write('setup-'+role,await network(role,'setup '+role))}
   write('rate-reset-check',await profile('rate'));write('baseline-reset-check',await profile('baseline'));
   for(const proto of protocols)for(const name of profiles)for(let rep=1;rep<=repetitions;rep++){
    if(reused.has(proto+'|'+name))continue;
    if(stop||fs.existsSync(path.join(base,'CANCEL')))throw Error('Weak matrix cancelled');
    const folder=path.join(base,proto+'-'+name+'-r'+rep);fs.mkdirSync(folder,{recursive:true});await profile('baseline');await pauseAll();const before=await activate(proto,folder),fixtureBefore=await fresh(group.id);fs.writeFileSync(path.join(folder,'before.json'),JSON.stringify({before,fixtureBefore},null,2));const appliedAt=Date.now(),networkBefore=await profile(name),canaryBefore=await canary();
    if(canaryBefore.max_ms>20)throw Error('Unmatched canary latency exceeded isolation guard');
    const key=Date.now(),samplers=[];
    for(const [role,host,processID]of [...Object.entries(hosts).map(([role,host])=>[role,host,null]),['egress_fixture',hosts.egress,pid]]){const unit='nyanpass-review-p02-ws-'+key+'-'+role,remoteFile=remote+'/'+key+'-'+role+'.jsonl';await startUnit(host,unit,65,`/usr/bin/python3 ${remote}/perf_sampler.py ${remoteFile} 60 ${role}${processID?' '+processID:''}`);samplers.push({role,host,unit,remoteFile})}
    const control=[];let done=false,clientResult;
    const running=client(proto,'measure',key).then(r=>{clientResult=r;done=true},e=>{clientResult={code:null,stdout:'',stderr:e.message};done=true});
    let monitorError;
    try{while(!done){const ingress=await status(10),egress=await status(group.id),networks=await Promise.all(['ingress','egress'].map(async role=>({role,...await network(role,'snapshot')})));
     const sockets=trace?await Promise.all(['ingress','egress','client','target'].map(async role=>{const processID=role==='egress'?pid:role==='ingress'?(await checked(hosts.ingress,'systemctl show nyanpass-node -p MainPID --value')).stdout.trim():'';const r=await checked(hosts[role],`python3 ${remote}/p03_tcp_snapshot.py ${role} ${processID}`);return JSON.parse(r.stdout)})):undefined;
     control.push({at:Date.now(),ingress,egress,networks,sockets});
     if(ingress.diagnostics?.boot_id!==before.diagnostics.boot_id||egress.diagnostics?.boot_id!==fixtureBefore.diagnostics.boot_id)throw Error('Node process changed during weak profile');
     for(const r of rules.filter(r=>r.proto===proto))if(ingress.diagnostics.rules.find(x=>x.rule_id===r.id)?.instance!==before.diagnostics.rules.find(x=>x.rule_id===r.id)?.instance)throw Error('Rule instance changed during weak profile: '+r.id+' expected='+before.diagnostics.rules.find(x=>x.rule_id===r.id)?.instance+' observed='+ingress.diagnostics.rules.find(x=>x.rule_id===r.id)?.instance);
     if(ingress.diagnostics.udp_buffer_bytes>128*1024*1024||ingress.diagnostics.process.rss_bytes>1024*1024*1024||egress.diagnostics.process.rss_bytes>512*1024*1024)throw Error('Resource safety guard exceeded');
     if(stop||fs.existsSync(path.join(base,'CANCEL')))throw Error('Weak matrix cancelled');await delay(2000);
    }}catch(e){monitorError=e;for(const {host,unit}of [...units.values()].filter(x=>x.unit.startsWith('nyanpass-review-p02-wc-')))await stopUnit(host,unit)}
    await running;fs.writeFileSync(path.join(folder,'client.stdout.json'),clientResult.stdout);fs.writeFileSync(path.join(folder,'client.stderr.txt'),clientResult.stderr||'');fs.writeFileSync(path.join(folder,'control.json.gz'),zlib.gzipSync(JSON.stringify(control)));
    for(const s of samplers){await stopUnit(s.host,s.unit);const raw=await checked(s.host,'cat '+s.remoteFile);fs.writeFileSync(path.join(folder,s.role+'.ndjson.gz'),zlib.gzipSync(raw.stdout))}
    if(monitorError)throw monitorError;if(clientResult.code!==0)throw Error('Weak probe content failure: '+clientResult.stderr);const measured=JSON.parse(clientResult.stdout);
    const networkAfter=await Promise.all(['ingress','egress'].map(async role=>({role,...await network(role,'snapshot')}))),after=await fresh(10,control.at(-1).ingress.diagnostics.sampled_at_ms),fixtureAfter=await fresh(group.id,control.at(-1).egress.diagnostics.sampled_at_ms);
    const removedAt=Date.now();await profile('baseline');const rr=await client(proto,'recovery',Date.now()),recoveryVerifiedWithin=Date.now()-removedAt;fs.writeFileSync(path.join(folder,'recovery.json'),rr.stdout);if(rr.code!==0)throw Error('No fresh recovery after impairment removed');const recovery=JSON.parse(rr.stdout);
    const nicAfter=await nic.capture();fs.writeFileSync(path.join(folder,'nic-after.json'),JSON.stringify(nicAfter,null,2));const issues=nic.changes(baseline,nicAfter);if(issues.length)throw Error(issues.join('; '));
    if(stages)write('stage-record-count',{count:await stageSession.collect(folder),folder});
    const row={proto,profile:name,rep,folder,applied_at_ms:appliedAt,removed_at_ms:removedAt,recovery_verified_within_ms:recoveryVerifiedWithin,before,after,fixture_before:fixtureBefore,fixture_after:fixtureAfter,network_before:networkBefore,network_after:networkAfter,canary:canaryBefore,measured,recovery};write('latest-row',row);fs.writeFileSync(path.join(folder,'result.json'),JSON.stringify(row,null,2));rows.push(row);save(trace?output+'-'+mode+'-progress':'P02-weak-matrix-progress',{base,rows});console.log(JSON.stringify({proto,profile:name,rep,udp_idle:measured.summary.idle,udp_load:measured.summary.load,bulk_code:measured.bulk?.code,recovery_first_udp_ms:Math.min(...recovery.udp_received.map(x=>x.received_seconds*1000))}));
    await pauseAll();
   }
   save(trace?output+'-'+mode+'-results':'P02-weak-matrix-results',{passed:true,base,scope:trace?'M03 published TCP buffer candidate regression, one run per condition':'P02-B.1 only; MTU pending',rows});
  }
 }catch(e){write('failure',{error:e.message,rows:rows.length});save(output+'-'+mode+'-results',{passed:false,error:e.message,base,rows});throw e}
 finally{
  const errors=[];try{await clearNetwork()}catch(e){errors.push(e.message)}
  for(const {host,unit}of [...units.values()].filter(x=>x.unit.startsWith('nyanpass-review-p02-wc-')||x.unit.startsWith('nyanpass-review-p02-ws-')))try{await stopUnit(host,unit)}catch(e){errors.push(e.message)}
  if(token&&rules.length)try{await pauseAll()}catch(e){errors.push(e.message)}
  for(const {host,unit}of [...units.values()])try{await stopUnit(host,unit)}catch(e){errors.push(e.message)}
  for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(group)try{await call('DELETE','/admin/devicegroup',{ids:[group.id]})}catch(e){errors.push(e.message)}
  for(const g of guards)try{await stopUnit(g.host,g.unit+'.timer');await stopUnit(g.host,g.unit+'.service')}catch(e){errors.push(e.message)}
  if(group)try{await checked(hosts.egress,`python3 -c "import pathlib;p=pathlib.Path('${remote}/node-private.json');p.unlink(missing_ok=True)"`)}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  if(stageSession)try{await stageSession.restore()}catch(e){errors.push(e.message)}
  const c={cleaned:!errors.length,base,errors};write('cleanup',c);save(output+'-'+mode+'-cleanup',c);if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
