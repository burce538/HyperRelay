const fs=require('fs'),path=require('path'),zlib=require('zlib');
const {root,hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {settleTraffic}=require('./settle_traffic');
const nic=require('./nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const phase=process.argv[2]||'baseline';if(!['baseline','after-age'].includes(phase))throw Error('Expected baseline|after-age');
 const afterAge=phase==='after-age',prefix='P02-resource'+(afterAge?'-age-after':'');
 const saveBatch=(name,data)=>save(prefix+'-'+name,data);
 const date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
 const base=path.join(root,'docs/benchmarks',date,'P02','resources-'+phase+'-'+Date.now());fs.mkdirSync(base,{recursive:true});
 const write=(name,data)=>fs.writeFileSync(path.join(base,name+'.json'),JSON.stringify(data,null,2));
 let token,user,rule,stop=false;const units=new Map(),runs=[];
 process.on('SIGINT',()=>{stop=true});process.on('SIGTERM',()=>{stop=true});
 const call=(method,route,body)=>request(token,method,route,body);
 const status=()=>call('GET','/admin/devicegroup/10/rule_status');
 async function until(fn,label,seconds=45){const end=Date.now()+seconds*1000;while(true){const v=await fn();if(v)return v;if(Date.now()>end)throw Error(label);await delay(250)}}
 async function fresh(after=0){return until(async()=>{const s=await status();return s.diagnostics?.enabled&&s.diagnostics.sampled_at_ms>=after&&!s.pending&&s.applied_version===s.desired_version&&s},'Fresh converged diagnostics not available')}
 async function pause(){await call('POST','/user/forward/'+rule.id,{paused:true});await until(async()=>{const s=await fresh();return s.results?.some(r=>r.rule_id===rule.id&&r.state==='paused')&&s.diagnostics.udp_buffer_bytes===0&&s.diagnostics.udp_sessions===0},'Pause did not reclaim UDP resources');await settleTraffic([rule.id])}
 async function stopUnit(host,unit){const r=await exec(host,'systemctl stop '+unit);if(r.code!==0){const state=await checked(host,'systemctl show '+unit+' -p LoadState -p ActiveState');if(!state.stdout.includes('LoadState=not-found')||!state.stdout.includes('ActiveState=inactive'))throw Error('Cannot stop owned unit '+unit+': '+r.stderr)}units.delete(host+'|'+unit)}
 async function startUnit(host,unit,seconds,command){units.set(host+'|'+unit,{host,unit});write('ownership',{user_id:user?.id,rule_id:rule?.id,units:[...units.values()]});await checked(host,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=${seconds} ${command}`)}
 saveBatch('progress',{base,phase,runs});
 try{
  const baseline=await nic.capture();write('nic-before',baseline);const issues=nic.changes(baseline,baseline);if(issues.length)throw Error(issues.join('; '));
  if(afterAge){const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),release=JSON.parse(fs.readFileSync(path.join(dir,'P02-age-release-package.json'))),deployment=JSON.parse(fs.readFileSync(path.join(dir,'P02-age-deployment-audit.json')));if(!release.passed||!deployment.passed||deployment.actual_hashes.some(r=>r.sha256!==(r.host===hosts.master?release.master_sha256:release.node_sha256)))throw Error('Actual deployment does not match packet-age release');write('manifest',{phase,time:new Date().toISOString(),release,deployment,nic_profile:nic.profile(baseline),client_cpu:1});}
  token=await login();user=await call('PUT','/admin/user',{username:'review_P02_resources_'+Date.now()});await call('POST','/admin/user/'+user.id,{traffic_enable:0});
  rule=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P02_resources',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53531,protocol:'udp',tunnel_type:'tls_simple',speed_limit:1000});
  write('ownership',{user_id:user.id,rule_id:rule.id,units:[]});
  const uploaded=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{await checked(host,'mkdir -p /opt/nyanpass/review-tests/P02');await upload(host,path.join(__dirname,'perf_sampler.py'),'/opt/nyanpass/review-tests/P02/perf_sampler.py')}));for(const r of uploaded)if(r.status!=='fulfilled')throw r.reason;
  await upload(hosts.target,path.join(__dirname,'udp_echo.py'),'/opt/nyanpass/review-tests/P02/udp_echo.py');
  await upload(hosts.client,path.join(__dirname,'p02_resource_load.py'),'/opt/nyanpass/review-tests/P02/p02_resource_load.py');
  await startUnit(hosts.target,'nyanpass-review-p02-resource-target',600,'/usr/bin/python3 /opt/nyanpass/review-tests/P02/udp_echo.py 590');
  await fresh(Date.now());await pause();
  for(const [index,mode]of ['burst','burst','burst','sustained','sessions'].entries()){
   if(stop||fs.existsSync(path.join(base,'CANCEL')))throw Error('P02 resource run cancelled');
   if(mode==='sessions')await call('POST','/user/forward/'+rule.id,{speed_limit:0});
   const activatedAt=Date.now();await call('POST','/user/forward/'+rule.id,{paused:false});
   const before=await until(async()=>{const s=await fresh(activatedAt);return s.results?.some(r=>r.rule_id===rule.id&&r.state==='running')&&s.diagnostics.rules.some(r=>r.rule_id===rule.id&&r.udp)&&s},'Resource rule not running');
   const folder=path.join(base,String(index+1)+'-'+mode);fs.mkdirSync(folder,{recursive:true});
   const key=Date.now(),duration=mode==='sustained'?55:mode==='sessions'?30:20;
   const samplers=await Promise.all(Object.entries(hosts).map(async([role,host])=>{const unit='nyanpass-review-p02-r-'+key+'-'+role,remote='/opt/nyanpass/review-tests/P02/resource-'+key+'-'+role+'.jsonl';await startUnit(host,unit,duration+5,`/usr/bin/python3 /opt/nyanpass/review-tests/P02/perf_sampler.py ${remote} ${duration} ${role}`);return {role,host,unit,remote}}));
   const unit='nyanpass-review-p02-rc-'+key;units.set(hosts.client+'|'+unit,{host:hosts.client,unit});write('ownership',{user_id:user.id,rule_id:rule.id,units:[...units.values()]});
   const control=[],boot=before.diagnostics.boot_id,instance=before.diagnostics.rules.find(r=>r.rule_id===rule.id).instance;
   let finished=false,result;
   const running=exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=${duration} --property=LimitNOFILE=8192 --property=MemoryMax=268435456 /usr/bin/taskset -c 1 /usr/bin/python3 /opt/nyanpass/review-tests/P02/p02_resource_load.py ${hosts.ingress} 19181 ${mode}`).then(r=>{result=r;finished=true},e=>{result={code:null,stdout:'',stderr:e.message};finished=true});
   let observationError;
   try{while(!finished){const s=await status();control.push(s);const d=s.diagnostics,u=d?.rules.find(r=>r.rule_id===rule.id);
    if(!d||d.boot_id!==boot||u?.instance!==instance)throw Error('Node or rule changed during resource sample');
    if(u.udp.queued_buffer_bytes>32*1024*1024||d.udp_buffer_bytes>128*1024*1024||u.udp.sessions>1024||d.udp_sessions>4096||u.udp.pending>128||u.udp.queued_packets>u.udp.sessions*128)throw Error('UDP hard resource budget exceeded');
    if(d.process.rss_available&&d.process.rss_bytes>1024*1024*1024)throw Error('P02 process RSS guard exceeded 1GiB');
    if(stop||fs.existsSync(path.join(base,'CANCEL')))throw Error('P02 resource run cancelled');await delay(1000);
   }}catch(e){observationError=e;await stopUnit(hosts.client,unit)}
   await running;
   fs.writeFileSync(path.join(folder,'client.stdout.json'),result.stdout);fs.writeFileSync(path.join(folder,'client.stderr.txt'),result.stderr||'');
   fs.writeFileSync(path.join(folder,'control.json.gz'),zlib.gzipSync(JSON.stringify(control)));
   for(const s of samplers){await stopUnit(s.host,s.unit);const raw=await checked(s.host,'cat '+s.remote);fs.writeFileSync(path.join(folder,s.role+'.ndjson.gz'),zlib.gzipSync(raw.stdout))}
   await stopUnit(hosts.client,unit);if(observationError)throw observationError;if(result.code!==0)throw Error('P02 load failed: '+result.stderr);
   const measured=JSON.parse(result.stdout),after=await fresh(Date.now());
   const snapshots=control.map(s=>s.diagnostics.rules.find(r=>r.rule_id===rule.id)?.udp).filter(Boolean),last=after.diagnostics.rules.find(r=>r.rule_id===rule.id).udp;
   const peak=field=>Math.max(...snapshots.map(u=>u[field]),last[field]);
   if(measured.corrupt||measured.sent===0||!last.socket.available||last.socket.read_set_failed||last.socket.write_set_failed)throw Error('Content or socket buffer setup failed');
   if(mode==='burst'&&(measured.sent!==2000||last.queue_drops===0))throw Error('Burst did not exercise the queue bound');
   if(mode==='sustained'&&(measured.sent!==60000||last.resource_drops===0||peak('queued_buffer_bytes')<31*1024*1024))throw Error('Sustained load did not exercise the byte budget');
   if(mode==='sessions'&&(measured.sent!==1100||measured.received!==1024||peak('sessions')!==1024||last.resource_drops!==76))throw Error('Session admission boundary was not verified');
   if(afterAge){
    if(last.packet_max_wait_ms!==5000||last.forward_wait_max_ns>5000e6||last.return_wait_max_ns>5000e6)throw Error('Packet waiting budget not applied before writes');
    if(mode!=='sessions'&&!(last.expired_drops+last.return_expired_drops>0))throw Error('Overload did not exercise packet expiry');
    if(mode==='sessions'&&(last.expired_drops||last.return_expired_drops))throw Error('Normal session admission unexpectedly expired packets');
   }
   const nicAfter=await nic.capture();fs.writeFileSync(path.join(folder,'nic-after.json'),JSON.stringify(nicAfter,null,2));const changes=nic.changes(baseline,nicAfter);if(changes.length)throw Error(changes.join('; '));
   const row={mode,rep:index+1,folder,before,after,measured,observed:{peak_sessions:peak('sessions'),peak_pending:peak('pending'),peak_queued_packets:peak('queued_packets'),peak_queued_buffer_bytes:peak('queued_buffer_bytes'),peak_rule_lifetime_buffer_bytes:last.peak_buffer_bytes,queue_drops:last.queue_drops,resource_drops:last.resource_drops,queue_wait_max_ms:last.queue_wait_max_ns/1e6,socket:last.socket,...(afterAge?{expired_drops:last.expired_drops,return_expired_drops:last.return_expired_drops,forward_wait_max_ms:last.forward_wait_max_ns/1e6,return_wait_max_ms:last.return_wait_max_ns/1e6}:{} )}};
   fs.writeFileSync(path.join(folder,'result.json'),JSON.stringify(row,null,2));runs.push(row);saveBatch('progress',{base,phase,runs});console.log(JSON.stringify({mode,...row.observed,sent:measured.sent,received:measured.received}));
   await pause();write('reclaimed-'+(index+1),await fresh(Date.now()));
  }
  const baselineSocket=runs[0].observed.socket;
  const result={passed:true,phase,scope:afterAge?'P02-A packet age/resource/socket measurements':'P02-A resource/socket measurements; waiting deadline acceptance remains separate',waiting_deadline_accepted:afterAge,base,nic_health_profile:nic.profile(baseline),socket:baselineSocket,runs};write('results',result);saveBatch('results',result);
 }catch(e){const failure={passed:false,phase,base,error:e.message,runs};write('failure',failure);saveBatch('results',failure);throw e}
 finally{
  const errors=[];
  for(const {host,unit}of [...units.values()])try{await stopUnit(host,unit)}catch(e){errors.push(e.message)}
  if(rule)try{await pause();await call('DELETE','/user/forward/'+rule.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  const cleanup={cleaned:errors.length===0,base,errors};write('cleanup',cleanup);saveBatch('cleanup',cleanup);if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
