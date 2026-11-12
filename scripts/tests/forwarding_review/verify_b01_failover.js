const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const drop='/opt/nyanpass/review-tests/control_drop.py';
async function main(){
 let token,user,rule,timer;const stages=[];
 async function sample(stage,source){
  const r=await checked(hosts.client,'python3 -',`import socket,json\nr=[]\nwith socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as c:\n c.settimeout(5);c.connect(('${hosts.ingress}',19181))\n for i in range(3):\n  payload=('${stage}-%03d'%i).encode();c.send(payload);data=c.recv(65535);reply=json.loads(data);r.append({'sent':len(payload),'received':len(data),'source':reply['source'],'payload_ok':reply['echo']==payload.decode()})\nprint(json.dumps(r))\n`);
  const packets=JSON.parse(r.stdout);stages.push({stage,packets});save('B01-failover-progress',{stages});
  if(packets.some(p=>!p.payload_ok||p.source!==source))throw new Error(stage+' did not use expected physical exit');
 }
 try{
  token=await login();user=await request(token,'PUT','/admin/user',{username:'review_B01_failover_'+Date.now()});
  await upload(hosts.target,path.join(__dirname,'udp_route_echo.py'),'/opt/nyanpass/review-tests/udp_route_echo.py');
  await upload(hosts.egress,path.join(__dirname,'control_drop.py'),drop);
  await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-b01-route --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/udp_route_echo.py');
  rule=await request(token,'POST','/admin/user/'+user.id+'/forward',{name:'review_B01_failover',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53534,protocol:'udp',tunnel_type:'tls_simple'});
  await delay(1500);await sample('primary',hosts.egress);
  timer='nyanpass-review-b01-unblock-'+Date.now();
  await checked(hosts.egress,`systemd-run --quiet --collect --unit=${timer} --on-active=55s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=10 /usr/bin/env NYANPASS_REVIEW_TASK=B01 /usr/bin/python3 ${drop} remove both`);
  await checked(hosts.egress,`NYANPASS_REVIEW_TASK=B01 python3 ${drop} add both`);
  console.log('B01 control blackhole armed; waiting for existing failover policy');
  await delay(37000);await sample('fallback',hosts.target);
  await checked(hosts.egress,`NYANPASS_REVIEW_TASK=B01 python3 ${drop} remove both`);
  const until=Date.now()+20000;while(true){try{await request(token,'GET','/admin/devicegroup/20/rule_status');break}catch(e){if(Date.now()>until)throw e;await delay(250)}}
  await delay(2000);await sample('restored',hosts.egress);await delay(11000);
  const r=await checked(hosts.master,'python3 -',`import sqlite3,json\nc=sqlite3.connect('/opt/nyanpass/data/data.db')\nprint(json.dumps({'rule':c.execute('select traffic_used from forward_rules where id=?',(${rule.id},)).fetchone()[0],'user':c.execute('select traffic_used from users where id=?',(${user.id},)).fetchone()[0],'ratios':c.execute('select ratio from device_groups where id in (10,20) order by id').fetchall()}))\n`);
  const actual=JSON.parse(r.stdout);const expected=stages.flatMap(s=>s.packets).reduce((n,p)=>n+p.sent+p.received,0);const billable=Math.floor(expected*actual.ratios.reduce((n,p)=>n+Number(p[0]||1),0));
  const result={passed:actual.rule===expected&&actual.user===billable,stages,actual,expected,expectedBillable:billable,logicalBillingEgress:20};save('B01-after-failover',result);console.log(JSON.stringify({passed:result.passed,expected,actual}));if(!result.passed)throw new Error('Failover duplicated or lost accepted business bytes');
 }finally{
  const errors=[];
  try{await checked(hosts.egress,`NYANPASS_REVIEW_TASK=B01 python3 ${drop} remove both`)}catch(e){errors.push(e.message)}
  if(timer)await exec(hosts.egress,`systemctl stop ${timer}.timer ${timer}.service >/dev/null 2>&1 || true`);
  if(rule)try{await request(token,'DELETE','/user/forward/'+rule.id)}catch(e){errors.push(e.message)}
  if(user)try{await request(token,'DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(token)await request(token,'POST','/auth/logout');await exec(hosts.target,'systemctl stop nyanpass-review-b01-route');
  save('B01-failover-cleanup',{removed:errors.length===0,errors});if(errors.length)throw new Error(errors.join('; '));
 }
}
main().catch(e=>{save('B01-failover-harness-failure-'+Date.now(),{error:e.message});console.error(e.message);process.exitCode=1});
