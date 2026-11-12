const fs=require('fs'),path=require('path'),zlib=require('zlib');
const {root,hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {configure,restore}=require('./configure_p01');
const {settleTraffic}=require('./settle_traffic');
const {capture}=require('./capture_hosts');
const nicHealth=require('./nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 let token,user,rule,touched=false,stop=false;const runs=[],units=new Map();
 process.on('SIGINT',()=>{stop=true});process.on('SIGTERM',()=>{stop=true});
 const date=new Intl.DateTimeFormat('en-CA',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
 const base=path.join(root,'docs/benchmarks',date,'P01','mixed-'+Date.now());fs.mkdirSync(base,{recursive:true});
 save('P01-mixed-progress',{base,runs:[]});
 const call=(method,route,body)=>request(token,method,route,body);
 const status=()=>call('GET','/admin/devicegroup/10/rule_status');
 async function until(fn,label){const end=Date.now()+45000;while(true){try{const r=await fn();if(r)return r}catch(e){if(!e.message.includes('404 节点未连接'))throw e}if(Date.now()>end)throw Error(label);await delay(250)}}
 async function ready(after=0){return until(async()=>{const s=await status(),r=(s.diagnostics?.rules||[]).find(r=>r.rule_id===rule.id),p=(s.diagnostics?.pools||[]).find(p=>p.id===r?.pool_id);return s.diagnostics?.enabled&&!s.pending&&s.desired_version===s.applied_version&&(s.results||[]).some(r=>r.rule_id===rule.id&&r.state==='running')&&s.diagnostics.sampled_at_ms>=after&&p?.slots.length===4&&p.udp_mode==='auto'&&p.prewarm&&p.slots.every(s=>s.connected)&&s},'Mixed profile not ready')}
 async function stopUnit(host,unit){await exec(host,'systemctl stop '+unit);units.delete(host+'|'+unit)}
 try{
  const nicBaseline=await nicHealth.capture();fs.writeFileSync(path.join(base,'nic-baseline.json'),JSON.stringify(nicBaseline,null,2));
  const initialIssues=nicHealth.changes(nicBaseline,nicBaseline);if(initialIssues.length)throw Error(initialIssues.join('; '));
  token=await login();user=await call('PUT','/admin/user',{username:'review_P01_mixed_'+Date.now()});
  await call('POST','/admin/user/'+user.id,{traffic_enable:0});
  rule=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P01_mixed',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53531,protocol:'udp',tunnel_type:'quic'});
  touched=true;await configure(4,'auto',true);
  const uploaded=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{await checked(host,'mkdir -p /opt/nyanpass/review-tests/P01');await upload(host,path.join(__dirname,'perf_sampler.py'),'/opt/nyanpass/review-tests/P01/perf_sampler.py')}));for(const r of uploaded)if(r.status!=='fulfilled')throw r.reason;
  await upload(hosts.target,path.join(__dirname,'udp_echo.py'),'/opt/nyanpass/review-tests/P01/udp_echo.py');
  await upload(hosts.client,path.join(__dirname,'p01_mixed_load.py'),'/opt/nyanpass/review-tests/P01/p01_mixed_load.py');
  const target='nyanpass-review-p01-mixed-target';units.set(hosts.target+'|'+target,{host:hosts.target,unit:target});
  await checked(hosts.target,`systemd-run --quiet --collect --unit=${target} --property=RuntimeMaxSec=600 /usr/bin/python3 /opt/nyanpass/review-tests/P01/udp_echo.py 590`);
  await ready();await capture('P01','mixed-before');
  for(let rep=1;rep<=5;rep++){
   if(stop||fs.existsSync(path.join(base,'CANCEL')))throw Error('Mixed profile interrupted');
   await call('POST','/user/forward/'+rule.id,{paused:false});const before=await ready(Date.now());
   const folder=path.join(base,'r'+rep);fs.mkdirSync(folder,{recursive:true});
   const nicBefore=await nicHealth.capture();fs.writeFileSync(path.join(folder,'nic-before.json'),JSON.stringify(nicBefore,null,2));
   const nicStartIssues=nicHealth.changes(nicBaseline,nicBefore);if(nicStartIssues.length)throw Error(nicStartIssues.join('; '));
   await checked(hosts.target,'systemctl is-active '+target);
   const key=Date.now()+'-'+rep;
   const samples=await Promise.all(Object.entries(hosts).map(async([role,host])=>{
    const unit='nyanpass-review-p01-m-'+key+'-'+role,remote='/opt/nyanpass/review-tests/P01/mixed-'+key+'-'+role+'.jsonl';
    units.set(host+'|'+unit,{host,unit});await checked(host,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=45 /usr/bin/python3 /opt/nyanpass/review-tests/P01/perf_sampler.py ${remote} 40 ${role}`);return {role,host,unit,remote};
   }));
   const unit='nyanpass-review-p01-mc-'+key;units.set(hosts.client+'|'+unit,{host:hosts.client,unit});
   const result=await exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=45 /usr/bin/taskset -c 1 /usr/bin/python3 /opt/nyanpass/review-tests/P01/p01_mixed_load.py ${hosts.ingress} 19181`);
   for(const s of samples)await stopUnit(s.host,s.unit);await stopUnit(hosts.client,unit);
   fs.writeFileSync(path.join(folder,'client.stdout.json'),result.stdout);fs.writeFileSync(path.join(folder,'client.stderr.txt'),result.stderr||'');
   await checked(hosts.target,'systemctl is-active '+target);
   const captured=await Promise.allSettled(samples.map(async s=>{const r=await checked(s.host,'cat '+s.remote);fs.writeFileSync(path.join(folder,s.role+'.ndjson.gz'),zlib.gzipSync(r.stdout))}));for(const r of captured)if(r.status!=='fulfilled')throw r.reason;
   if(result.code!==0)throw Error(result.stderr||'Mixed client failed');const measured=JSON.parse(result.stdout);
   const nicAfter=await nicHealth.capture();fs.writeFileSync(path.join(folder,'nic-after.json'),JSON.stringify(nicAfter,null,2));
   const nicIssues=nicHealth.changes(nicBefore,nicAfter);if(nicIssues.length)throw Error(nicIssues.join('; '));
   await settleTraffic([rule.id]);const after=await ready(Date.now());
   const b=before.diagnostics,q=after.diagnostics.quic;
   if(after.diagnostics.boot_id!==b.boot_id||q.datagram_sent<=b.quic.datagram_sent||q.fallback_sent<=b.quic.fallback_sent||measured.corrupt)throw Error('Mixed profile did not exercise both paths correctly');
   const row={rep,before,after,measured,folder};fs.writeFileSync(path.join(folder,'result.json'),JSON.stringify(row,null,2));runs.push(row);
   save('P01-mixed-progress',{base,runs});console.log(JSON.stringify({rep,...measured}));
   await call('POST','/user/forward/'+rule.id,{paused:true});await settleTraffic([rule.id]);
  }
  save('P01-mixed-results',{passed:true,client_cpu:1,nic_health_guard:1,nic_health_profile:nicHealth.profile(nicBaseline),base,runs});await capture('P01','mixed-after');
 }catch(e){save('P01-mixed-results',{passed:false,error:e.message,base,runs});throw e}
 finally{
  const errors=[];
  const stopped=await Promise.allSettled([...units.values()].map(async({host,unit})=>{try{await stopUnit(host,unit)}catch(e){throw Error(host+' '+unit+': '+e.message)}}));
  for(const result of stopped)if(result.status!=='fulfilled')errors.push(result.reason.message);
  if(rule)try{await settleTraffic([rule.id]);await call('DELETE','/user/forward/'+rule.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(touched)try{await restore()}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  save('P01-mixed-cleanup',{cleaned:errors.length===0,errors});if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
