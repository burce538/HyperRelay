const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
const task=process.argv[2]||'B02';
const drop='/opt/nyanpass/review-tests/control_drop.py',fault='/opt/nyanpass/review-tests/b02_db_fault.py';
async function main(){
 let token,user,rule,timer,dbTimer,dropReady=false;const rules=[],results=[];
 async function ready(){const deadline=Date.now()+30000;while(true){try{const s=await request(token,'GET','/admin/devicegroup/10/rule_status');if(s.traffic_version===1&&!s.pending&&rules.every(id=>s.results?.some(r=>r.rule_id===id&&r.state==='running'))){let authorized=true;if(s.security_version>=1){for(const id of [20,30]){const out=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');authorized=authorized&&out.tunnel_status.ready&&out.desired_version===out.applied_version}}if(authorized)return}}catch(e){if(Date.now()>deadline)throw e};if(Date.now()>deadline)throw new Error('Reliable node did not converge');await delay(250)}}
 async function snapshot(){const r=await checked(hosts.master,'python3 -',`import sqlite3,json\nc=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)\npending=[{'stream':s,'sequence':seq,'entries':json.loads(data)} for s,seq,data in c.execute('select stream,sequence,entries from traffic_inboxes where applied=0')]\nprint(json.dumps({'rule':c.execute('select traffic_used from forward_rules where id=?',(${rule.id},)).fetchone()[0],'user':c.execute('select traffic_used from users where id=?',(${user.id},)).fetchone()[0],'pending_bytes':sum(e['Bytes'] for b in pending for e in b['entries'] if e['RuleID']==${rule.id}),'pending_batches':sum(any(e['RuleID']==${rule.id} for e in b['entries']) for b in pending)}))\n`);return JSON.parse(r.stdout)}
 async function spool(){const r=await checked(hosts.ingress,'python3 -',`import pathlib,json\nrows=[]\nfor path in pathlib.Path('/var/lib/nyanpass/state').glob('*/traffic.json'):\n value=json.loads(path.read_text());p=value.get('pending');b=value.get('backlog',{});n=sum(e['bytes'] for e in p['stats'] if e['rule_id']==${rule.id}) if p else 0;n+=b.get(str(${rule.id}),0)\n if n:rows.append({'pending_bytes':n,'sequence':p['sequence'] if p else None,'stream':value['stream']})\nprint(json.dumps(rows))\n`);return JSON.parse(r.stdout)}
 async function echo(bytes){await checked(hosts.client,'python3 -',`import socket\nwith socket.create_connection(('${hosts.ingress}',19181),timeout=5) as c:\n c.settimeout(5);payload=b'b'*${bytes};c.sendall(payload);data=b''\n while len(data)<len(payload):\n  part=c.recv(len(payload)-len(data));assert part;data+=part\n assert data==payload\n`)}
 async function until(predicate,label,seconds=25){const limit=Date.now()+seconds*1000;while(true){const value=await predicate();if(value)return value;if(Date.now()>limit)throw new Error(label);await delay(300)}}
 async function create(port,protocol,target,out=20){const r=await request(token,'POST','/admin/user/'+user.id+'/forward',{name:'review_'+task+'_reliability_'+port,device_group_in:10,device_group_out:out,listen_port:port,target_host:hosts.target,target_port:target,protocol,tunnel_type:'tls_simple'});rules.push(r.id);return r}
 try{
  token=await login();user=await request(token,'PUT','/admin/user',{username:'review_'+task+'_reliability_'+Date.now()});
  for(const file of ['tcp_echo_server.py','udp_echo.py'])await upload(hosts.target,path.join(__dirname,file),'/opt/nyanpass/review-tests/'+file);
  for(const [file,unit] of [['tcp_echo_server.py','tcp'],['udp_echo.py','udp']])await checked(hosts.target,`systemd-run --quiet --collect --unit=nyanpass-review-b02-${unit} --property=RuntimeMaxSec=240 /usr/bin/python3 /opt/nyanpass/review-tests/${file}`);
  await checked(hosts.master,'mkdir -p /opt/nyanpass/review-tests');await upload(hosts.master,path.join(__dirname,'b02_db_fault.py'),fault);await upload(hosts.ingress,path.join(__dirname,'control_drop.py'),drop);dropReady=true;
  rule=await create(19181,'tcp',53533);await ready();
  dbTimer='nyanpass-review-b02-db-'+Date.now();await checked(hosts.master,`systemd-run --quiet --collect --unit=${dbTimer} --on-active=120s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=15 /usr/bin/python3 ${fault} remove ${rule.id}`);
  await checked(hosts.master,`python3 ${fault} add ${rule.id}`);await echo(10003);
  const before=await until(async()=>{const s=await snapshot();return s.rule===0&&s.pending_bytes===20006&&!(await spool()).length&&s},'Durable inbox/ACK did not settle');results.push({name:'durable_before_fault_recovery',...before});
  if(['O01','B03'].includes(task)){
   const diagnostics=await until(async()=>{const s=await request(token,'GET','/admin/devicegroup/10/rule_status');return s.master_traffic?.query_ok&&s.master_traffic.pending_batches>0&&s.master_traffic.apply_errors>0&&s},'Injected apply failure was not visible in diagnostics');
   results.push({name:'diagnostics_observed_apply_failure',master:diagnostics.master_traffic,traffic:diagnostics.diagnostics?.traffic});
  }
  await checked(hosts.master,'docker restart nyanpass-master');await delay(1500);const after=await snapshot();if(after.rule!==0||after.pending_bytes!==20006)throw new Error('Master restart lost or partially charged pending receipt');results.push({name:'master_restart_preserved_receipt',...after});await ready();
  timer='nyanpass-review-b02-unblock-'+Date.now();await checked(hosts.ingress,`systemd-run --quiet --collect --unit=${timer} --on-active=25s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=10 /usr/bin/env NYANPASS_REVIEW_TASK=B02 /usr/bin/python3 ${drop} remove both`);
  await checked(hosts.ingress,`NYANPASS_REVIEW_TASK=B02 python3 ${drop} add both`);await echo(7001);
  const pending=await until(async()=>{const rows=await spool();return rows.find(r=>r.pending_bytes===14002)},'Node did not persist unacknowledged report',10);
  await checked(hosts.ingress,'systemctl restart nyanpass-node');const restored=(await spool()).find(r=>r.stream===pending.stream&&r.sequence===pending.sequence&&r.pending_bytes===14002);if(!restored)throw new Error('Node restart lost pending identity');results.push({name:'node_restart_preserved_pending',pending});
  await checked(hosts.ingress,`NYANPASS_REVIEW_TASK=B02 python3 ${drop} remove both`);await ready();
  await until(async()=>{const s=await snapshot();return s.pending_bytes===34008&&s.rule===0&&s},'Both durable reports were not retained');
  await checked(hosts.master,`python3 ${fault} remove ${rule.id}`);
  const applied=await until(async()=>{const s=await snapshot();return s.rule===34008&&s.user===68016&&s.pending_bytes===0&&s},'Recovery counters were not exact');await delay(7000);const stable=await snapshot();if(stable.rule!==applied.rule||stable.user!==applied.user)throw new Error('Receipt replay charged twice');results.push({name:'database_recovery_exactly_once_for_received_batches',...stable});
  if(['O01','B03'].includes(task)){
   const diagnostics=await until(async()=>{const s=await request(token,'GET','/admin/devicegroup/10/rule_status');return s.master_traffic?.query_ok&&s.master_traffic.pending_batches===0&&s.master_traffic.applied_batches>=2&&s.diagnostics?.traffic.pending_bytes===0&&s.diagnostics.traffic.backlog_bytes===0&&s.diagnostics.traffic.ack_count>0&&s},'Recovered pipeline state was not visible in diagnostics');
   results.push({name:'diagnostics_observed_pipeline_recovery',master:diagnostics.master_traffic,traffic:diagnostics.diagnostics.traffic});
  }
  await request(token,'POST','/admin/user/'+user.id,{traffic_enable:stable.user+10000});
  await create(19182,'udp',53531);await create(19183,'tcp',53533,44);await ready();
  await upload(hosts.client,path.join(__dirname,'quota_client.py'),'/opt/nyanpass/review-tests/quota_client.py');const quota=await checked(hosts.client,'python3 /opt/nyanpass/review-tests/quota_client.py');results.push({name:'quota_closes_existing_tcp_and_udp_including_chain',...JSON.parse(quota.stdout)});
  const status=await request(token,'GET','/admin/devicegroup/10/rule_status');if(!rules.every(id=>status.results.some(r=>r.rule_id===id&&r.state==='paused')))throw new Error('Quota did not pause every rule');
  await delay(7000);save(task+'-after-reliability',{passed:true,results});console.log(JSON.stringify({passed:true,results}));
 }catch(e){save(task+'-after-reliability',{passed:false,error:e.message,results});throw e}
 finally{
  const errors=[];
  if(rule)try{await checked(hosts.master,`python3 ${fault} remove ${rule.id}`)}catch(e){errors.push(e.message)}
  if(dropReady)try{await checked(hosts.ingress,`NYANPASS_REVIEW_TASK=B02 python3 ${drop} remove both`)}catch(e){errors.push(e.message)}
  for(const [host,unit] of [[hosts.ingress,timer],[hosts.master,dbTimer]])if(unit)await exec(host,`systemctl stop ${unit}.timer ${unit}.service >/dev/null 2>&1 || true`);
  if(rules.length)try{await require('./settle_traffic').settleTraffic(rules)}catch(e){errors.push(e.message)}
  for(const id of rules)try{await request(token,'DELETE','/user/forward/'+id)}catch(e){errors.push(e.message)}
  if(user)try{await request(token,'DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push(e.message)}
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push(e.message)}
  for(const unit of ['tcp','udp'])await exec(hosts.target,'systemctl stop nyanpass-review-b02-'+unit);
  save(task+'-reliability-cleanup',{restored:errors.length===0,errors});if(errors.length)throw new Error(errors.join('; '));
 }
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
