// One current-candidate workpoint in the original lab. No binary swaps or A/B.
const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,sha,createRun,snapshotLab}=require('./support');
const {login,request}=require('../forwarding_review/api');
const {settleTraffic}=require('../forwarding_review/settle_traffic');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p))),delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const task=process.argv[2]||'HP01';assert(/^HP\d{2}$/.test(task));
 const release=read('docs/refactor/'+task+'/latest.json').run,accepted=read(release+'/summary.json');assert(accepted.passed);
 const run=createRun(task),before=await snapshotLab(),remote='/opt/nyanpass/review-tests/'+task+'/'+run.id;
 const unit='nyanpass-review-'+task.toLowerCase()+'-load-'+crypto.randomBytes(5).toString('hex');
 const checked=async(role,command,input)=>{const r=await exec(hosts[role],command,input);if(r.code!==0){fs.writeFileSync(path.join(run.raw,'failure-'+role+'.json'),JSON.stringify(r));throw Error(role+' quality command failed')}return r};
 for(const h of before.filter(x=>['ingress','egress','target'].includes(x.role)))assert(h.active&&h.sha256===accepted.node_sha256);
 assert.equal(before.find(x=>x.role==='master').database.review_rules+before.find(x=>x.role==='master').database.review_users,0);
 run.write('criteria',{current_candidate_only:true,no_ab_tests:true,rate_pps:5000,payload_bytes:1200,duration_seconds:24,sent:120000,sender_rate_tolerance:.05,loss_max:.001,p99_ms_max:100,fd_growth_max:4,pidfd_growth_max:2,cpu_crosscheck_seconds:.03,scope:'one TLS UDP workpoint; not a peak, capacity or soak test'});
 let token,user,rule,result;
 async function ready(){const end=Date.now()+60000;while(Date.now()<end){const s=await request(token,'GET','/admin/devicegroup/10/rule_status');if(!s.pending&&s.plan_phase==='applied'&&s.desired_version===s.applied_version&&s.results.some(r=>r.rule_id===rule.id&&r.state==='running'))return;await delay(500)}throw Error('Quality rule did not converge')}
 const capture=async()=>JSON.parse((await checked('ingress','python3 -',fs.readFileSync(path.join(__dirname,'rf08_process_probe.py'),'utf8'))).stdout);
 try{
  token=await login();user=await request(token,'PUT','/admin/user',{username:'review_'+task+'_quality_'+run.id});
  run.write('ownership',{remote,target_unit:unit,user_id:user.id});
  for(const role of ['target','client'])await checked(role,'mkdir -p '+remote);
  await upload(hosts.target,path.join(root,'scripts/tests/forwarding_review/udp_echo.py'),remote+'/udp_echo.py');
  await checked('target',`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=90 /usr/bin/python3 ${remote}/udp_echo.py 85`);
  let source=fs.readFileSync(path.join(root,'scripts/tests/forwarding_review/diagnostic_load.py'),'utf8');
  assert(source.includes('rate, duration = 5000, 8')&&source.includes('result = dict(offered_pps=rate,'));
  source=source.replace('rate, duration = 5000, 8','rate, duration = 5000, 24').replace('result = dict(offered_pps=rate,','result = dict(send_span_seconds=max(sent_at.values())-start, offered_pps=rate,');
  const loadFile=path.join(run.raw,'load.py');fs.writeFileSync(loadFile,source);await upload(hosts.client,loadFile,remote+'/load.py');
  run.write('load-source',{raw:run.relative(loadFile),sha256:sha(loadFile),fixture_sha256:sha(path.join(root,'scripts/tests/forwarding_review/udp_echo.py'))});
  rule=await request(token,'POST','/admin/user/'+user.id+'/forward',{name:'review_'+task+'_quality',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53531,protocol:'udp',tunnel_type:'tls_simple'});
  run.write('ownership',{remote,target_unit:unit,user_id:user.id,rule_id:rule.id});await ready();
  await checked('client','python3 -',`import socket\nwith socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as c:\n c.settimeout(5);c.connect(('${hosts.ingress}',19181));c.send(b'warm');assert c.recv(100)==b'warm'\n`);
  await delay(2000);const first=await capture(),raw=await checked('client',`systemd-run --quiet --wait --pipe --collect --unit=${unit}-client --property=RuntimeMaxSec=60 /usr/bin/python3 ${remote}/load.py ${hosts.ingress} 19181`),last=await capture(),load=JSON.parse(raw.stdout);
  result={load,first,last,loss:1-load.received/load.sent,cpu_seconds:(last.service_cpu_us-first.service_cpu_us)/1e6,proc_cpu_seconds:(last.ticks-first.ticks)/first.hz};
  run.write('measurement',result);
  assert(first.pid===last.pid&&first.sha256===accepted.node_sha256&&last.sha256===accepted.node_sha256);
  assert(load.sent===120000&&load.corrupt===0&&load.duplicates===0);assert(Math.abs(load.sent/load.send_span_seconds/5000-1)<=.05);
  assert(result.loss<=.001&&load.rtt_ms.p99<=100);assert(last.fd-first.fd<=4&&last.pidfd-first.pidfd<=2);
  assert(Math.abs(result.cpu_seconds-result.proc_cpu_seconds)<=.03);
  await settleTraffic([rule.id]);
  const stats=JSON.parse((await checked('master','python3 -',`import sqlite3,json\nc=sqlite3.connect('file:/opt/nyanpass/data/data.db?mode=ro',uri=True,timeout=10);print(json.dumps({'rule':c.execute('select traffic_used from forward_rules where id=?',(${rule.id},)).fetchone()[0],'user':c.execute('select traffic_used from users where id=?',(${user.id},)).fetchone()[0],'ratios':c.execute('select id,ratio from device_groups where id in (10,20) order by id').fetchall()}))\n`)).stdout);
  const min=2*load.received*1200+8,max=2*load.sent*1200+8,ratio=stats.ratios.reduce((n,r)=>n+Number(r[1]),0);
  run.write('billing',{...stats,min,max,exact:min===max});assert(stats.rule>=min&&stats.rule<=max&&stats.user===Math.floor(stats.rule*ratio));
 }catch(e){run.write('failure',{passed:false,error:e.message});throw e}
 finally{
  const errors=[];
  if(rule)try{await settleTraffic([rule.id]);await request(token,'DELETE','/user/forward/'+rule.id)}catch(e){errors.push('Rule cleanup failed')}
  if(user)try{await request(token,'DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push('User cleanup failed')}
  for(const [role,name]of [['target',unit],['client',unit+'-client']]){const r=await exec(hosts[role],'systemctl stop '+name);if(r.code!==0&&!/not loaded|not found|does not exist/i.test(r.stderr||''))errors.push(role+' fixture stop failed')}
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push('Logout failed')}
  run.write('cleanup',{cleaned:errors.length===0,errors,database_restored:false,journal_restored:false});if(errors.length)throw Error(errors.join('; '));
 }
 const after=await snapshotLab(),base=before.find(h=>h.role==='master'),db=after.find(h=>h.role==='master').database;
 for(const key of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[key],base.database[key]);assert.equal(db.rules.length,8);assert.equal(db.review_rules+db.review_users+db.pending_inbox,0);
 for(const h of after){const b=before.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client'){assert(h.active);assert.equal(h.sha256,b.sha256);assert.equal(h.pid,b.pid)}}
 run.write('runtime-audit',{passed:true,hosts:after,original_rules:8,no_service_restarts:true});
 run.write('summary',{passed:true,task:task+'-quality',release,no_ab_tests:true,no_performance_improvement_claim:true,node_sha256:accepted.node_sha256,sent:result.load.sent,received:result.load.received,loss:result.loss,p99_ms:result.load.rtt_ms.p99,cpu_seconds:result.cpu_seconds,scope:'one 24-second TLS UDP workpoint only'});
 fs.writeFileSync(path.join(root,'docs/refactor',task,'quality-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),sent:result.load.sent,received:result.load.received,p99_ms:result.load.rtt_ms.p99});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
