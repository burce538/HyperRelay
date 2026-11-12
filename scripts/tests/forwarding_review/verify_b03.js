const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {settleTraffic}=require('./settle_traffic');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 let token,user,rule,echoRun;const units=[],checks=[];
 const call=(method,route,body)=>request(token,method,route,body);
 async function until(fn,label,seconds=35){const end=Date.now()+seconds*1000;while(true){try{const v=await fn();if(v)return v}catch(e){if(!e.message.includes('404 节点未连接'))throw e}if(Date.now()>end)throw Error(label);await delay(200)}}
 async function ready(){return until(async()=>{const s=await call('GET','/admin/devicegroup/10/rule_status'),o=await call('GET','/admin/devicegroup/20/rule_status');return !s.pending&&s.desired_version===s.applied_version&&s.results?.some(r=>r.rule_id===rule.id&&r.state==='running')&&o.tunnel_status.ready&&o.desired_version===o.applied_version&&s.master_traffic?.db_driver==='sqlite'&&s.master_traffic.db_max_open===1&&s},'Serialized master did not converge')}
 async function lock(duration,count){
  const key=Date.now(),unit='nyanpass-review-b03-lock-'+key,marker='/opt/nyanpass/review-tests/B03/lock-'+key+'.json';units.push({host:hosts.master,unit});
  await checked(hosts.master,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=15 /usr/bin/python3 /opt/nyanpass/review-tests/B03/b03_db_lock.py ${user.id} ${duration} ${count} ${marker}`);
  await until(async()=>{const r=await exec(hosts.master,'python3 -',`import pathlib,json
p=pathlib.Path('${marker}');print(p.read_text() if p.exists() else '{}')
`);return r.code===0&&JSON.parse(r.stdout).state==='locked'},'External test lock did not start',8);
  return {marker,unit};
 }
 async function released(lock){await until(async()=>{const r=await checked(hosts.master,'python3 -',`import pathlib,json
p=pathlib.Path('${lock.marker}');print(p.read_text() if p.exists() else '{}')
`);return JSON.parse(r.stdout).state==='released'},'Test lock did not release',15)}
 try{
  token=await login();user=await call('PUT','/admin/user',{username:'review_B03_'+Date.now()});
  for(const host of [hosts.master,hosts.target])await checked(host,'mkdir -p /opt/nyanpass/review-tests/B03');
  await upload(hosts.master,path.join(__dirname,'b03_db_lock.py'),'/opt/nyanpass/review-tests/B03/b03_db_lock.py');
  await upload(hosts.target,path.join(__dirname,'tcp_echo_server.py'),'/opt/nyanpass/review-tests/B03/tcp_echo_server.py');
  const target='nyanpass-review-b03-target';units.push({host:hosts.target,unit:target});await checked(hosts.target,`systemd-run --quiet --collect --unit=${target} --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/B03/tcp_echo_server.py`);
  rule=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_B03_echo',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53533,protocol:'tcp',tunnel_type:'tls_simple'});
  const before=await ready();
  echoRun=checked(hosts.client,'python3 -',`import concurrent.futures,socket,time,json
def worker(i):
 total=0;rounds=0;data=bytes([i])*10003;end=time.monotonic()+30
 with socket.create_connection(('${hosts.ingress}',19181),timeout=5) as c:
  c.settimeout(4)
  while time.monotonic()<end:
   c.sendall(data);got=b''
   while len(got)<len(data):
    part=c.recv(len(data)-len(got));assert part;got+=part
   assert got==data;total+=len(data)+len(got);rounds+=1;time.sleep(.02)
 return {'worker':i,'bytes':total,'rounds':rounds}
with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:rows=list(pool.map(worker,range(3)))
print(json.dumps({'workers':rows,'business_bytes':sum(r['bytes'] for r in rows)}))
`).then(result=>({result}),error=>({error}));
  const short=await lock(.15,8);let reads=0;const failures=[];
  const readers=await Promise.allSettled(Array.from({length:6},async()=>{const end=Date.now()+10000;while(Date.now()<end){try{const s=await call('GET','/admin/devicegroup/10/rule_status');if(!s.master_traffic?.query_ok)failures.push('diagnostic query unavailable');reads++}catch(e){failures.push(e.message)}await delay(40)}}));
  for(const r of readers)if(r.status!=='fulfilled')throw r.reason;await released(short);
  if(failures.length)throw Error('Concurrent short-lock reads failed: '+failures.slice(0,3).join('; '));
  checks.push({name:'concurrent_auth_and_short_locks',reads,failures:0});
  const long=await lock(6.5,1),started=Date.now();
  const response=await fetch('http://'+hosts.master+':18888/api/v1/admin/devicegroup/10/rule_status',{headers:{Authorization:token},signal:AbortSignal.timeout(15000)});const body=await response.json();
  if(![0,503].includes(body.code)||body.logout||body.code===503&&response.headers.get('retry-after')!=='1')throw Error('Long lock invalidated authentication');
  checks.push({name:'bounded_external_lock_preserves_session',code:body.code,http_status:response.status,elapsed_ms:Date.now()-started,retry_after:response.headers.get('retry-after')});
  await released(long);await ready();
  const echoed=await echoRun;if(echoed.error)throw echoed.error;const payload=JSON.parse(echoed.result.stdout);
  await settleTraffic([rule.id]);
  const stored=await checked(hosts.master,'python3 -',`import sqlite3,json
c=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)
print(json.dumps({'rule':c.execute('select traffic_used from forward_rules where id=?',(${rule.id},)).fetchone()[0],'user':c.execute('select traffic_used from users where id=?',(${user.id},)).fetchone()[0]}))
`);const usage=JSON.parse(stored.stdout);
  if(usage.rule!==payload.business_bytes||usage.user!==payload.business_bytes*2)throw Error('Concurrent accounting lost or duplicated bytes');
  const after=await ready();if(after.master_traffic.db_wait_count<=before.master_traffic.db_wait_count)throw Error('Pool queue was not exercised');
  checks.push({name:'live_echo_and_exact_accounting',...payload,...usage});
  save('B03-after-storage',{passed:true,checks,before,after});console.log(JSON.stringify({passed:true,checks,db_wait_count:after.master_traffic.db_wait_count}));
 }catch(e){save('B03-after-storage',{passed:false,error:e.message,checks});throw e}
 finally{
  const errors=[];
  for(const {host,unit}of units)if(host===hosts.master)await exec(host,'systemctl stop '+unit);
  if(echoRun)await echoRun;
  if(rule)try{await settleTraffic([rule.id]);await call('DELETE','/user/forward/'+rule.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  for(const {host,unit}of units)await exec(host,'systemctl stop '+unit);
  save('B03-storage-cleanup',{cleaned:errors.length===0,errors});if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
