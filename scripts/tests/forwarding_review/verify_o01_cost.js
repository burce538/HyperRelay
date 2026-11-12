const path = require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {configure}=require('./configure_o01_lab');
const {settleTraffic}=require('./settle_traffic');
const delay=ms=>new Promise(r=>setTimeout(r,ms));

async function cpu(){
 const r=await checked(hosts.ingress,'python3 -',`import subprocess,pathlib,os,json,time,hashlib
pid=subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True).strip()
fields=pathlib.Path('/proc/'+pid+'/stat').read_text().rsplit(')',1)[1].split()
print(json.dumps({'pid':pid,'ticks':int(fields[11])+int(fields[12]),'hz':os.sysconf('SC_CLK_TCK'),'time':time.monotonic(),'sha256':hashlib.sha256(open('/proc/'+pid+'/exe','rb').read()).hexdigest()}))
`);return JSON.parse(r.stdout);
}
async function main(){
 let token,user,rule,mode=true;const runs=[];
 const status=()=>request(token,'GET','/admin/devicegroup/10/rule_status');
 async function ready(enabled,oldBoot){
  const end=Date.now()+45000;
  while(true){
   try{const s=await status();if(!s.pending&&s.desired_version===s.applied_version&&s.results.some(r=>r.rule_id===rule.id&&r.state==='running')&&s.diagnostics?.enabled===enabled&&s.diagnostics.boot_id!==oldBoot)return s;}
   catch(e){if(!e.message.includes('404 节点未连接'))throw e}
   if(Date.now()>end)throw Error('Diagnostics switch/reconnect did not converge');await delay(250);
  }
 }
 try{
  token=await login();user=await request(token,'PUT','/admin/user',{username:'review_O01_cost_'+Date.now()});
  await upload(hosts.target,path.join(__dirname,'billing_fixture.py'),'/opt/nyanpass/review-tests/O01/billing_fixture.py');
  await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-o01-cost-target --property=RuntimeMaxSec=300 /usr/bin/python3 /opt/nyanpass/review-tests/O01/billing_fixture.py');
  await upload(hosts.client,path.join(__dirname,'diagnostic_load.py'),'/opt/nyanpass/review-tests/diagnostic_load.py');
  rule=await request(token,'POST','/admin/user/'+user.id+'/forward',{name:'review_O01_cost',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53531,protocol:'udp',tunnel_type:'tls_simple'});
  await ready(true);
  for(const [index,enabled]of [false,true,true,false,false,true].entries()){
   const old=(await status()).diagnostics.boot_id;
   await configure(enabled,'ingress');mode=enabled;
   await checked(hosts.ingress,'systemctl restart nyanpass-node');
   const state=await ready(enabled,old);
   await checked(hosts.client,'python3 -',`import socket
with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as c:
 c.settimeout(5);c.connect(('${hosts.ingress}',19181));c.send(b'warm');assert c.recv(100)==b'warm'
`);await delay(2000);
   const before=await cpu();
   const result=await checked(hosts.client,`python3 /opt/nyanpass/review-tests/diagnostic_load.py ${hosts.ingress} 19181`);
   const after=await cpu(),load=JSON.parse(result.stdout);
   if(before.pid!==after.pid||before.sha256!==after.sha256)throw Error('Process changed during comparison');
   const cpuSeconds=(after.ticks-before.ticks)/before.hz;
   const run={index,enabled,boot_id:state.diagnostics.boot_id,binary:after.sha256,load,cpu_seconds:cpuSeconds,cpu_window_seconds:after.time-before.time,cpu_us_per_sent_packet:cpuSeconds*1e6/load.sent};
   await settleTraffic([rule.id]);
   const observed=await status();
   run.diagnostics={enabled:observed.diagnostics.enabled,process:observed.diagnostics.process,udp:observed.diagnostics.rules?.find(r=>r.rule_id===rule.id)?.udp,traffic:observed.diagnostics.traffic};
   if(enabled&&!(run.diagnostics.udp?.queue_wait_samples>0))throw Error('Real queue wait samples not reported');
   if(!enabled&&observed.diagnostics.rules?.length)throw Error('Disabled diagnostics retained detailed rules');
   runs.push(run);save('O01-runtime-cost-progress',{runs});console.log(JSON.stringify({index,enabled,load,cpu_seconds:cpuSeconds,cpu_us_per_sent_packet:run.cpu_us_per_sent_packet,queue_wait_samples:run.diagnostics.udp?.queue_wait_samples}));
  }
  if(new Set(runs.map(r=>r.binary)).size!==1)throw Error('Comparison used different binaries');
  const summary=[false,true].map(enabled=>{const group=runs.filter(r=>r.enabled===enabled);const median=values=>values.sort((a,b)=>a-b)[Math.floor(values.length/2)];return {enabled,median_cpu_us_per_sent_packet:median(group.map(r=>r.cpu_us_per_sent_packet)),median_rtt_p99_ms:median(group.map(r=>r.load.rtt_ms.p99)),received:group.reduce((n,r)=>n+r.load.received,0),sent:group.reduce((n,r)=>n+r.load.sent,0)}});
  save('O01-runtime-cost',{passed:true,scope:'TLS UDP 5000pps/1200B/8s; three runs each; target fixed enabled; ingress only toggled; no peak claim',runs,summary});console.log(JSON.stringify({summary}));
 }catch(e){save('O01-runtime-cost',{passed:false,error:e.message,runs});throw e}
 finally{
  const errors=[];
  if(rule)try{await settleTraffic([rule.id]);await request(token,'DELETE','/user/forward/'+rule.id)}catch(e){errors.push(e.message)}
  if(user)try{await request(token,'DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push(e.message)}
  await exec(hosts.target,'systemctl stop nyanpass-review-o01-cost-target');
  if(!mode)try{await configure(true,'ingress');await checked(hosts.ingress,'systemctl restart nyanpass-node')}catch(e){errors.push(e.message)}
  save('O01-cost-cleanup',{cleaned:errors.length===0,errors,diagnostics_requested:true});if(errors.length)throw Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
