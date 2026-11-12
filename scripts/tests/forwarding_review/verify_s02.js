const path=require('path'),fs=require('fs'),cp=require('child_process');
const {root,hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {settleTraffic}=require('./settle_traffic');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 let token,user;const rules=[],results=[];
 const call=(method,route,body)=>request(token,method,route,body);
 const status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 async function ready(state='running',expectedCount){
  const until=Date.now()+30000;
  while(true){
   try{const s=await status(10),out=await status(20);if(s.security_version===1&&!s.pending&&s.desired_version===s.applied_version&&out.tunnel_status.ready&&out.desired_version===out.applied_version&&(expectedCount===undefined||out.tunnel_status.grant_count===expectedCount)&&rules.every(r=>s.results.some(x=>x.rule_id===r.id&&x.state===state)))return out}catch(e){if(Date.now()>until)throw e}
   if(Date.now()>until)throw new Error('Security policy/rule state did not converge');await delay(200);
  }
 }
 async function positive(selected=rules){
  const r=await checked(hosts.client,'python3 -',`import socket,json\ncases=json.loads(${JSON.stringify(JSON.stringify(selected))});results=[]\nfor item in cases:\n if item['kind']=='tcp':c=socket.create_connection(('${hosts.ingress}',item['port']),timeout=5)\n else:c=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);c.connect(('${hosts.ingress}',item['port']))\n with c:\n  c.settimeout(5);payload=b'S02-positive';c.sendall(payload);data=c.recv(64);assert data==payload;results.append({'port':item['port'],'kind':item['kind'],'correct':True})\nprint(json.dumps(results))\n`);return JSON.parse(r.stdout)
 }
 async function eventCount(){const r=await checked(hosts.target,"python3 -c 'import pathlib;print(len(pathlib.Path(\"/opt/nyanpass/review-tests/S02/target-events.jsonl\").read_text().splitlines()))'");return Number(r.stdout)}
 async function negative(peer,label){
  const before=await eventCount();const samples=rules.map(r=>({protocol:r.tunnel,address:hosts.egress+':28888',peer,scope:r.id,host:hosts.target,port:r.kind==='tcp'?53533:53531,udp:r.kind==='udp'}));
  const probe=await checked(hosts.client,'/opt/nyanpass/review-tests/S02/s02-probe',JSON.stringify(samples));const checks=JSON.parse(probe.stdout);await delay(250);const after=await eventCount();
  results.push({name:label,checks,targetConnectionsBefore:before,targetConnectionsAfter:after});save('S02-progress',{results});if(checks.some(c=>c.accepted)||before!==after)throw new Error(label+' reached a target without authorization');
 }
 try{
  token=await login();
  const runtime=[];for(const id of [10,20,30]){const s=await status(id);if(s.security_version!==1)throw new Error('Existing documented node not upgraded');runtime.push({id,security_version:s.security_version})}
  user=await call('PUT','/admin/user',{username:'review_S02_'+Date.now()});
  for(const host of [hosts.target,hosts.client])await checked(host,'mkdir -p /opt/nyanpass/review-tests/S02');
  await upload(hosts.target,path.join(__dirname,'s02_target_fixture.py'),'/opt/nyanpass/review-tests/S02/s02_target_fixture.py');
  await checked(hosts.target,"python3 -c 'open(\"/opt/nyanpass/review-tests/S02/target-events.jsonl\",\"w\").close()'");
  await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-s02-target --property=RuntimeMaxSec=240 /usr/bin/python3 /opt/nyanpass/review-tests/S02/s02_target_fixture.py');
  const binary=path.join(root,'release/bin/review/S02/s02-probe');fs.mkdirSync(path.dirname(binary),{recursive:true});cp.execFileSync('go',['build','-o',binary,path.join(__dirname,'s02_probe.go')],{cwd:root,env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'},stdio:'inherit'});await upload(hosts.client,binary,'/opt/nyanpass/review-tests/S02/s02-probe');await checked(hosts.client,'chmod +x /opt/nyanpass/review-tests/S02/s02-probe');
  for(const [index,tunnel] of ['tls_simple','http','ws','quic'].entries())for(const [offset,kind] of ['tcp','udp'].entries()){
   const port=19181+index*2+offset;const rule=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_S02_'+tunnel+'_'+kind,device_group_in:10,device_group_out:20,listen_port:port,target_host:hosts.target,target_port:kind==='tcp'?53533:53531,protocol:kind,tunnel_type:tunnel});rules.push({id:rule.id,port,kind,tunnel});
  }
  const initial=await ready();const originalPeer=initial.tunnel_public_key;const count=initial.tunnel_status.grant_count;
  results.push({name:'authorized_existing_ingress',checks:await positive(),runtime});await negative(originalPeer,'unknown_private_key_rejected_for_four_protocols_tcp_udp');
  await checked(hosts.egress,'systemctl restart nyanpass-node');
  const deadline=Date.now()+30000;let rotated;
  while(true){try{rotated=await ready();if(rotated.tunnel_public_key!==originalPeer)break}catch(e){if(Date.now()>deadline)throw e};if(Date.now()>deadline)throw new Error('Exit identity did not rotate');await delay(200)}
  await negative(originalPeer,'old_exit_key_rejected_after_rotation');results.push({name:'authorized_ingress_after_exit_rotation',checks:await positive()});
  await upload(hosts.client,path.join(__dirname,'s02_hold_client.py'),'/opt/nyanpass/review-tests/S02/s02_hold_client.py');
  const holding=exec(hosts.client,'python3 /opt/nyanpass/review-tests/S02/s02_hold_client.py');await delay(1200);await call('POST','/user/forward/'+rules[0].id,{paused:true});
  const held=await holding;const hold=JSON.parse(held.stdout);if(held.code!==0||!hold.passed)throw new Error('Paused rule did not close existing authorized flow');
  const until=Date.now()+15000;while(true){const s=await status(20),input=await status(10);if(s.tunnel_status.grant_count===count-1&&input.results.some(r=>r.rule_id===rules[0].id&&r.state==='paused'))break;if(Date.now()>until)throw new Error('Rule grant revocation not acknowledged');await delay(200)}
  results.push({name:'pause_revokes_one_grant_and_closes_live_flow',...hold});await call('POST','/user/forward/'+rules[0].id,{paused:false});await ready();await positive([rules[0]]);
  await call('POST','/admin/user/'+user.id,{expire:Math.floor(Date.now()/1000)-1});await ready('paused',count-rules.length);results.push({name:'expired_user_revokes_all_eight_grants',passed:true});
  await settleTraffic(rules.map(r=>r.id));save('S02-after-security',{passed:true,results});console.log(JSON.stringify({passed:true,checks:results.length}));
 }catch(e){save('S02-after-security',{passed:false,error:e.message,results});throw e}
 finally{
  const errors=[];for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  await exec(hosts.target,'systemctl stop nyanpass-review-s02-target');save('S02-security-cleanup',{restored:errors.length===0,errors});if(errors.length)throw new Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
