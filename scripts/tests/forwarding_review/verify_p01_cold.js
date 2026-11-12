const {hosts,exec,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {configure,restore}=require('./configure_p01');
const {settleTraffic}=require('./settle_traffic');
const nicHealth=require('./nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 let token,user,touched=false,previousBoot;const rules=[],runs=[];
 save('P01-cold-progress',{runs:[]});
 const call=(method,route,body)=>request(token,method,route,body);
 const status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 async function ready(rule,prewarm){
  const end=Date.now()+45000;
  while(true){
   try{
    const s=await status(10),out=await status(20),r=(s.diagnostics?.rules||[]).find(r=>r.rule_id===rule.id),p=(s.diagnostics?.pools||[]).find(p=>p.id===r?.pool_id);
    if(s.diagnostics?.boot_id!==previousBoot&&!s.pending&&s.desired_version>0&&s.desired_version===s.applied_version&&(s.results||[]).some(r=>r.rule_id===rule.id&&r.state==='running')&&out.desired_version===out.applied_version&&out.tunnel_status.ready&&p?.slots.length===4&&p.prewarm===prewarm&&(!prewarm||p.warmup_finished&&p.slots.every(s=>s.connected)))return {ingress:s,egress:out,pool:p};
   }catch(e){if(!e.message.includes('404 节点未连接'))throw e}
   if(Date.now()>end)throw Error('Cold/warm precondition did not converge');await delay(200);
  }
 }
 try{
  const nicBaseline=await nicHealth.capture();const initialIssues=nicHealth.changes(nicBaseline,nicBaseline);if(initialIssues.length)throw Error(initialIssues.join('; '));
  token=await login();user=await call('PUT','/admin/user',{username:'review_P01_cold_'+Date.now()});
  await call('POST','/admin/user/'+user.id,{traffic_enable:0,speed_limit:0,connection_limit:0,ip_limit:0});
  for(const [i,protocol]of ['tls_simple','http','quic','ws'].entries()){
   const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_P01_cold_'+protocol,device_group_in:10,device_group_out:20,listen_port:19181+i,target_host:hosts.target,target_port:8081,protocol:'tcp',tunnel_type:protocol});rules.push({id:r.id,port:19181+i,protocol});
  }
  for(const rule of rules)for(const prewarm of [false,true]){
   for(let rep=1;rep<=5;rep++){
    if(!prewarm||rep===1){await settleTraffic(rules.map(r=>r.id));previousBoot=(await status(10)).diagnostics?.boot_id;touched=true;await configure(4,'auto',prewarm)}
    const before=await ready(rule,prewarm);
    if(!prewarm&&before.pool.slots.some(s=>s.dials!==0||s.connected))throw Error('Cold pool was used before request');
    const nicBefore=await nicHealth.capture();const startIssues=nicHealth.changes(nicBaseline,nicBefore);if(startIssues.length)throw Error(startIssues.join('; '));
    const result=await checked(hosts.client,'taskset -c 1 python3 -',`import socket,time,json,hashlib
start=time.monotonic()
with socket.create_connection(('${hosts.ingress}',${rule.port}),timeout=5) as c:
 connected=time.monotonic();c.settimeout(5);c.sendall(b'GET / HTTP/1.0\\r\\nHost: test\\r\\nConnection: close\\r\\n\\r\\n')
 first=c.recv(65536);first_at=time.monotonic();data=first
 while True:
  part=c.recv(65536)
  if not part:break
  data+=part
  assert len(data)<1048576
 assert data.startswith(b'HTTP/')
print(json.dumps({'connect_ms':(connected-start)*1000,'first_byte_ms':(first_at-start)*1000,'total_ms':(time.monotonic()-start)*1000,'bytes':len(data),'status':data.split(b'\\r\\n')[0].decode('ascii'),'sha256':hashlib.sha256(data).hexdigest()}))
`);
    const measured=JSON.parse(result.stdout);const nicAfter=await nicHealth.capture(),nicIssues=nicHealth.changes(nicBefore,nicAfter);runs.push({protocol:rule.protocol,prewarm,rep,before,measured,nicBefore,nicAfter,nicIssues});save('P01-cold-progress',{runs});if(nicIssues.length)throw Error(nicIssues.join('; '));if(!/^HTTP\/1\.[01] 2\d\d\b/.test(measured.status))throw Error('Unexpected target HTTP status: '+measured.status);
    console.log(JSON.stringify({protocol:rule.protocol,prewarm,rep,...measured}));
   }
  }
  const median=values=>[...values].sort((a,b)=>a-b)[Math.floor(values.length/2)];
  const summary=rules.flatMap(r=>[false,true].map(prewarm=>{const group=runs.filter(x=>x.protocol===r.protocol&&x.prewarm===prewarm);return {protocol:r.protocol,prewarm,repetitions:group.length,first_byte_ms:group.map(x=>x.measured.first_byte_ms),median_first_byte_ms:median(group.map(x=>x.measured.first_byte_ms))}}));
  save('P01-cold-results',{passed:true,client_cpu:1,nic_health_guard:1,nic_health_profile:nicHealth.profile(nicBaseline),scope:'HTTP first response on existing VM3:8081; five new-process cold samples per protocol, five physical-pool-warm samples; no steady throughput claim',runs,summary});
 }catch(e){save('P01-cold-results',{passed:false,error:e.message,runs});throw e}
 finally{
  const errors=[];
  if(rules.length)try{await settleTraffic(rules.map(r=>r.id))}catch(e){errors.push(e.message)}
  for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(touched)try{await restore()}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  save('P01-cold-cleanup',{cleaned:errors.length===0,errors});if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
