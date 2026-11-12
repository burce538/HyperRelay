const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const phase=process.argv[2]||'after';
const task=process.argv[3]||'B01';
async function main(){
 let token,user,stage='setup';const rules=[],cases=[
  {mode:'upload',protocol:'tcp',target:53541,size:100003,expected:100003},
  {mode:'download',protocol:'tcp',target:53542,size:0,expected:131071},
  {mode:'echo',protocol:'tcp',target:53533,size:70001,expected:140002},
  {mode:'echo',protocol:'udp',target:53531,size:1400,packets:5,expected:14000},
  {mode:'upload',protocol:'udp',target:53543,size:4000,expected:4000},
  {mode:'reply',protocol:'udp',target:53544,size:1,expected:13008},
  {mode:'echo',protocol:'tcp',target:53533,size:70001,expected:140002,out:44},
  {mode:'failed',protocol:'tcp',target:53549,size:32000,expected:0},
 ];
 try{
  token=await login();user=await request(token,'PUT','/admin/user',{username:'review_'+task+'_billing_'+Date.now()});
  await upload(hosts.target,path.join(__dirname,'billing_fixture.py'),'/opt/nyanpass/review-tests/billing_fixture.py');
  await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-b01-fixture --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/billing_fixture.py');
  for(const [index,item] of cases.entries()){
   item.port=19181+index;
   const rule=await request(token,'POST','/admin/user/'+user.id+'/forward',{name:'review_'+task+'_billing_'+item.protocol+'_'+item.mode+'_'+item.port,device_group_in:10,device_group_out:item.out||20,listen_port:item.port,target_host:hosts.target,target_port:item.target,protocol:item.protocol,tunnel_type:'tls_simple'});
   item.id=rule.id;rules.push(rule.id);
  }
  const until=Date.now()+20000;while(true){const s=await request(token,'GET','/admin/devicegroup/10/rule_status');if(!s.pending&&rules.every(id=>s.results?.some(r=>r.rule_id===id&&r.state==='running')))break;if(Date.now()>until)throw new Error('Billing rules not ready');await delay(200)}
  stage='payload';
  const probe=await checked(hosts.client,'python3 -',`import socket,json,time\ncases=json.loads(${JSON.stringify(JSON.stringify(cases))})\nresults=[]\nfor item in cases:\n data=b'x'*item['size']; got=b''\n try:\n  if item['protocol']=='tcp':\n   with socket.create_connection(('${hosts.ingress}',item['port']),timeout=5) as c:\n    c.settimeout(8)\n    if data:c.sendall(data)\n    c.shutdown(socket.SHUT_WR)\n    while True:\n     part=c.recv(65536)\n     if not part:break\n     got+=part\n  else:\n   with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as c:\n    c.settimeout(5);c.connect(('${hosts.ingress}',item['port']))\n    for _ in range(item.get('packets',1)):\n     c.send(data)\n     if item['mode']!='upload':got+=c.recv(65535)\n  expected=(data*item.get('packets',1) if item['mode']=='echo' else (b'd'*131071 if item['mode']=='download' else (b'r'*13007 if item['mode']=='reply' else b'')))\n  if item['mode']!='failed' and got!=expected:raise RuntimeError('payload mismatch')\n except OSError:\n  if item['mode']!='failed':raise\n results.append({'rule_id':item['id'],'received':len(got),'mode':item['mode'],'protocol':item['protocol']})\nprint(json.dumps(results))\n`);
  stage='settlement';
  const runtime=await request(token,'GET','/admin/devicegroup/10/rule_status');if(runtime.traffic_version>=1)await require('./settle_traffic').settleTraffic(rules);else await delay(11000);
  stage='database-read';
  const stored=await checked(hosts.master,'python3 -',`import sqlite3,json\nc=sqlite3.connect('/opt/nyanpass/data/data.db')\nprint(json.dumps({'rules':c.execute('select id,traffic_used from forward_rules where uid=?',(${user.id},)).fetchall(),'user':c.execute('select traffic_used from users where id=?',(${user.id},)).fetchone()[0],'ratios':c.execute('select id,ratio from device_groups where id in (10,20,44)').fetchall()}))\n`);
  const data=JSON.parse(stored.stdout);const actual=new Map(data.rules);const ratios=new Map(data.ratios.map(([id,value])=>[id,Number(value||1)]));
  const comparisons=cases.map(item=>({...item,actual:actual.get(item.id),passed:actual.get(item.id)===item.expected}));
  const expectedUser=cases.reduce((sum,item)=>sum+Math.floor(item.expected*(ratios.get(10)+ratios.get(item.out||20))),0);
  const result={phase,passed:comparisons.every(c=>c.passed)&&data.user===expectedUser,cases:comparisons,user:{actual:data.user,expected:expectedUser},probe:JSON.parse(probe.stdout),ratios:data.ratios};save(task+'-'+phase+'-billing',result);console.log(JSON.stringify({phase,passed:result.passed,cases:comparisons.map(c=>({mode:c.mode,protocol:c.protocol,out:c.out||20,actual:c.actual,expected:c.expected})),user:result.user}));
  if(phase==='after'&&!result.passed)throw new Error('Billing counters mismatch');
 }catch(error){save(task+'-billing-failure',{phase,stage,error:error.message});throw error;}finally{
  const errors=[];for(const id of rules)try{await request(token,'DELETE','/user/forward/'+id)}catch(e){errors.push(e.message)}
  if(user)try{await request(token,'DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(token)await request(token,'POST','/auth/logout');await exec(hosts.target,'systemctl stop nyanpass-review-b01-fixture');
  save(task+'-'+phase+'-cleanup',{removed:errors.length===0,errors});if(errors.length)throw new Error(errors.join('; '));
 }
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
