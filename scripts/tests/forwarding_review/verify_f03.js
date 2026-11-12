const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const {settleTraffic}=require('./settle_traffic');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const phase=process.argv[2]||'after';
if(!['before','after'].includes(phase))throw new Error('Expected before|after');
async function ruleStatus(call,id){
 try{return await call('GET','/admin/devicegroup/'+id+'/rule_status')}
 catch(e){if(e.message.includes('404 节点未连接'))return null;throw e}
}
async function main(){
 let token,user;const groups=[],cases=[];
 const call=(method,route,body)=>request(token,method,route,body);
 try{
  token=await login();user=await call('PUT','/admin/user',{username:'review_F03_'+phase+'_'+Date.now()});
  for(const hops of [[20],[20,30]])groups.push(await call('PUT','/admin/devicegroup',{name:'review_F03_'+hops.length+'_'+Date.now(),type:'chain',ratio:'1',config:JSON.stringify({chain:hops.map(gid=>({gid,mux:true}))})}));
  await checked(hosts.target,'mkdir -p /opt/nyanpass/review-tests/F03');await upload(hosts.target,path.join(__dirname,'f03_targets.py'),'/opt/nyanpass/review-tests/F03/f03_targets.py');
  await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-f03-targets --property=RuntimeMaxSec=240 /usr/bin/python3 /opt/nyanpass/review-tests/F03/f03_targets.py');
  for(const [index,item] of [{name:'one_hop_tcp',kind:'tcp',group:groups[0],ports:[53533]},{name:'one_hop_udp',kind:'udp',group:groups[0],ports:[53531]},{name:'chain_tcp_round',kind:'tcp',group:groups[1],ports:[53533,53535]},{name:'chain_udp_round',kind:'udp',group:groups[1],ports:[53531,53536]}].entries()){
   const port=19181+index;const rule=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_F03_'+item.name,device_group_in:10,device_group_out:item.group.id,listen_port:port,protocol:item.kind,dest:item.ports.map(p=>hosts.target+':'+p),dest_policy:'round',tunnel_type:'tls_simple'});
   cases.push({name:item.name,kind:item.kind,id:rule.id,port,multiple:item.ports.length>1});
  }
  const until=Date.now()+45000;while(true){const statuses=[];for(const id of [10,20,30])statuses.push(await ruleStatus(call,id));if(statuses.every(s=>s&&!s.pending&&s.desired_version===s.applied_version)&&cases.every(c=>statuses[0].results.some(r=>r.rule_id===c.id&&r.state==='running')))break;if(Date.now()>until)throw new Error('Chain rules/authorization did not converge');await delay(200)}
  const remote=await checked(hosts.client,'python3 -',`import socket,json\ncases=json.loads(${JSON.stringify(JSON.stringify(cases))});results=[]\nfor item in cases:\n labels=[];errors=[];forwarded=0\n for i in range(6):\n  payload=('F03-%s-%d'%(item['name'],i)).encode();received=b''\n  try:\n   if item['kind']=='tcp':c=socket.create_connection(('${hosts.ingress}',item['port']),timeout=2)\n   else:c=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);c.connect(('${hosts.ingress}',item['port']))\n   with c:\n    c.settimeout(2);c.sendall(payload)\n    if item['kind']=='tcp':\n     c.shutdown(socket.SHUT_WR)\n     while True:\n      chunk=c.recv(65536)\n      if not chunk:break\n      received+=chunk\n    else:received=c.recv(65535)\n   if received[1:]!=payload or received[:1] not in [b'A',b'B']:raise RuntimeError('payload mismatch')\n   labels.append(received[:1].decode());forwarded+=len(payload)+len(received)\n  except (OSError,RuntimeError) as e:errors.append(type(e).__name__)\n results.append({'id':item['id'],'name':item['name'],'labels':labels,'errors':errors,'business_bytes':forwarded})\nprint(json.dumps(results))\n`);
  const reports=JSON.parse(remote.stdout);await settleTraffic(cases.map(c=>c.id));
  const counters=await checked(hosts.master,'python3 -',`import sqlite3,json\nc=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)\nprint(json.dumps({'rules':c.execute('select id,traffic_used from forward_rules where uid=?',(${user.id},)).fetchall(),'user':c.execute('select traffic_used from users where id=?',(${user.id},)).fetchone()[0]}))\n`);
  const stored=JSON.parse(counters.stdout),usage=new Map(stored.rules);const expectedRaw=reports.reduce((n,r)=>n+r.business_bytes,0);
  const functional=reports.every((r,index)=>r.errors.length===0&&r.labels.length===6&&(!cases[index].multiple||r.labels.filter(x=>x==='A').length===3&&r.labels.filter(x=>x==='B').length===3));
  const billing=reports.every(r=>usage.get(r.id)===r.business_bytes)&&stored.user===expectedRaw*2;
  const result={phase,passed:functional&&billing,functional,billing,reports,stored,expectedRaw,expectedUser:expectedRaw*2};save('F03-'+phase+'-chain',result);console.log(JSON.stringify(result));
  if(phase==='after'&&!result.passed)throw new Error('Chain routing/selection/accounting failed');
 }finally{
  const errors=[];
  for(const item of cases)try{await call('DELETE','/user/forward/'+item.id)}catch(e){errors.push(e.message)}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  for(const group of groups)try{await call('DELETE','/admin/devicegroup',{ids:[group.id]})}catch(e){errors.push(e.message)}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push(e.message)}
  await exec(hosts.target,'systemctl stop nyanpass-review-f03-targets');save('F03-'+phase+'-chain-cleanup',{cleaned:errors.length===0,errors});if(errors.length)throw new Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
