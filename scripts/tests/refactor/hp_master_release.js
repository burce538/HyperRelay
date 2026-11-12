const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,sha,createRun,snapshotLab,auditGuards}=require('./support');
const {login,request}=require('../forwarding_review/api'),nic=require('../forwarding_review/nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const task=process.argv[2];assert(/^HP\d{2}$/.test(task));
 const run=createRun(task),active=JSON.parse(fs.readFileSync(path.join(root,'release/bin/refactor/'+task.toLowerCase()+'-active.json'))),manifest=JSON.parse(fs.readFileSync(path.join(root,active.evidence,'manifest.json')));
 for(const s of manifest.sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed after Master checks');
 const currentRun=JSON.parse(fs.readFileSync(path.join(root,'docs/refactor/'+task+'/latest.json'))).run,currentSummary=JSON.parse(fs.readFileSync(path.join(root,currentRun,'summary.json'))),nodeRun=currentSummary.node_release||currentRun,nodeSummary=JSON.parse(fs.readFileSync(path.join(root,nodeRun,'summary.json')));
 const pageRepair=manifest.substep==='page-business-repair',authRepair=manifest.substep==='page-auth-repair',profileRepair=manifest.substep==='page-profile-repair',forwardRepair=manifest.substep==='page-forward-repair';
 assert(nodeSummary.passed&&(authRepair||profileRepair?currentSummary.passed&&currentSummary.node_sha256===nodeSummary.node_sha256:nodeSummary.substep===manifest.substep));
 const pages=authRepair||profileRepair||forwardRepair?['index.html','assets/index-DkqF5UhK.js']:['index.html','terminal.html','tz.html','tz2.html','assets/tz2-Bq8IiKgL.js'];
 const before=await snapshotLab(),network=await nic.capture(),base=before.find(h=>h.role==='master'),db=base.database;
 assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);for(const h of before.filter(h=>['ingress','egress','target'].includes(h.role)))assert(h.active&&h.sha256===nodeSummary.node_sha256);
 const remote='/opt/nyanpass/review-tests/'+task+'/'+run.id,backup='/opt/nyanpass/review-backups/'+task+'/'+run.id,localBackup=path.join(run.raw,'before');fs.mkdirSync(localBackup);
 for(const n of ['master_linux','master.exe'])fs.copyFileSync(path.join(root,'release/bin',n),path.join(localBackup,n));
 const unit='nyanpass-review-'+task.toLowerCase()+'-restore-'+crypto.randomBytes(6).toString('hex'),guards=[{role:'master',unit}];let staged=false,accepted=false,token,candidate;
 const checked=async(cmd,input)=>{const r=await exec(hosts.master,cmd,input);if(r.code!==0)throw Error('Master switch command failed');return r};
 async function schema(){
  const r=await checked('python3 -',`import sqlite3,json
c=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)
print(json.dumps({'objects':c.execute("select type,name,sql from sqlite_master where name!='orders' and name not like 'sqlite_%' order by type,name").fetchall(),'orders':c.execute('pragma table_info(orders)').fetchall()}))`);
  return JSON.parse(r.stdout);
 }
 async function ready(){const end=Date.now()+75000;while(Date.now()<end){try{if(!token)token=await login();const states=[];for(const id of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');if(s.pending||s.desired_version!==s.applied_version||!s.diagnostics?.enabled||s.plan_version!==1||s.plan_phase!=='applied'||s.prepared_version!==s.desired_version||!s.diagnostics.traffic.storage?.admission_allowed)throw Error('not converged');for(const r of s.diagnostics.rules||[]){assert(['running','paused','preparing','stopping','reclaim_pending'].includes(r.state));states.push({group:id,rule_id:r.rule_id,instance:r.instance,state:r.state})}}if(!states.length)throw Error('No live diagnostic rule entries');const native=[];for(const id of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');const d=s.diagnostics;assert.equal(d.native_memory?.limit_bytes,512*1024*1024);assert.equal(Object.keys(d.native_storage||{}).length,10);assert(Object.values(d.native_storage).every(n=>Number.isSafeInteger(n)&&n>=0));for(const p of d.pools||[])assert.equal(p.native_memory.limit_bytes,256*1024*1024);native.push({group:id,memory:d.native_memory,storage:d.native_storage,pools:(d.pools||[]).map(p=>({id:p.id,protocol:p.protocol,native_memory:p.native_memory,closing_slots:p.slots.filter(s=>s.state==='closing').length}))})}run.write('native-diagnostics',{passed:true,rows:native});return states}catch(e){await delay(500)}}throw Error('Master diagnostic states did not converge')}
 try{
  const originalSchema=pageRepair?await schema():null;
  run.local('build-master',process.execPath,['release/scripts/build_master.js']);candidate=sha(path.join(root,'release/bin/master_linux'));
  run.write('release',{before_master_sha256:base.sha256,master_sha256:candidate,windows_master_sha256:sha(path.join(root,'release/bin/master.exe')),node_sha256:nodeSummary.node_sha256,node_release:nodeRun,tests_run:active.evidence,sources:manifest.sources,backup,rollback_local:run.relative(localBackup)});
  await checked(`mkdir -p ${remote} ${backup} && chmod 700 ${remote} ${backup} && docker cp nyanpass-master:/app/master ${backup}/master && chmod 700 ${backup}/master`);
  await checked('python3 -',`import sqlite3,pathlib,hashlib,json\nb=pathlib.Path('${backup}/master');assert hashlib.sha256(b.read_bytes()).hexdigest()=='${base.sha256}'\ns=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10);d=sqlite3.connect('${backup}/data.db');s.backup(d);d.close();s.close();pathlib.Path('${backup}/data.db').chmod(0o600)\np=pathlib.Path('${remote}/master-config.json');p.write_text(json.dumps({'task':'${task}','before_sha256':'${base.sha256}','candidate_sha256':'${candidate}'}));p.chmod(0o600)\n`);
  if(pageRepair||authRepair||profileRepair||forwardRepair){
   const archive=path.join(run.raw,'public.tar');
   run.local('pack-public','tar',['-cf',archive,'-C',path.join(root,'public'),...pages,...(pageRepair?['assets/vendor']:[])]);
   await checked([`mkdir -p ${backup}/assets`,...pages.map(p=>`docker cp nyanpass-master:/app/public/${p} ${backup}/${p}`)].join(' && '));
   await upload(hosts.master,archive,remote+'/public.tar');
   await checked('python3 -',`import pathlib,json\np=pathlib.Path('${remote}/master-config.json');c=json.loads(p.read_text());c['public_sha256']='${sha(archive)}';c['public_files']=${JSON.stringify(pages)};p.write_text(json.dumps(c))`);
   run.write('public-release',{files:pages.map(p=>({path:p,sha256:sha(path.join(root,'public',p))})),archive_sha256:sha(archive)});
  }
  await upload(hosts.master,path.join(root,'release/bin/master_linux'),remote+'/master.next');await checked(`chmod 700 ${remote}/master.next`);await upload(hosts.master,path.join(__dirname,'switch_master_hp.py'),remote+'/switch_master.py');staged=true;
  run.write('ownership',{remote,backup,guards});await checked(`systemd-run --quiet --collect --unit=${unit} --on-active=1200s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=120 /usr/bin/python3 ${remote}/switch_master.py ${remote}/master-config.json restore`);
  const switched=await checked(`python3 ${remote}/switch_master.py ${remote}/master-config.json candidate`);run.write('switch',JSON.parse(switched.stdout));run.note({master_published:true,sha256:candidate});
  if(pageRepair){
   const updated=await schema(),known=new Set(originalSchema.orders.map(c=>c[1]));
   assert.deepEqual(updated.objects,originalSchema.objects);
   assert.deepEqual(updated.orders.filter(c=>known.has(c[1])),originalSchema.orders);
   const added=updated.orders.filter(c=>!known.has(c[1]));
   const binding=['payment_gateway','payment_p_id','payment_amount'];
   assert.deepEqual(added.map(c=>c[1]),binding.filter(n=>!known.has(n)));
   const bound=updated.orders.filter(c=>binding.includes(c[1]));
   assert.deepEqual(bound.map(c=>c[1]),binding);
   assert(bound.every(c=>c[2]==='TEXT'&&c[3]===1&&["''",'""'].includes(c[4])&&c[5]===0));
   run.write('schema-migration',{passed:true,added_order_columns:added.map(c=>c[1]),verified_binding_columns:binding});
  }
  const states=await ready();run.write('diagnostic-states',{passed:true,states});
  const health=[];for(const id of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');health.push({group:id,...s.diagnostics.traffic.storage})}run.write('traffic-storage-health',{passed:true,rows:health});
  const plans=[];for(const id of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');plans.push({group:id,plan_version:s.plan_version,phase:s.plan_phase,prepared:s.prepared_version,desired:s.desired_version,applied:s.applied_version})}run.write('plan-protocol-status',{passed:true,rows:plans});
  for(const mode of ['payload','halfclose']){
   run.local('deployed-'+mode,process.execPath,['scripts/tests/forwarding_review/verify_udp_payload.js','after',task,...(mode==='halfclose'?['halfclose']:[]),'fail-fast']);
   const raw=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/'+task+'-after-'+mode+'.json'),result=JSON.parse(fs.readFileSync(raw)),report=JSON.parse(result.stdout);assert.equal(result.code,0);assert(report.passed);const copy=path.join(run.raw,'deployed-'+mode+'.json');fs.copyFileSync(raw,copy);run.write('deployed-'+mode,{passed:true,cases:report.results.length,raw:run.relative(copy),raw_sha256:sha(copy)});
  }
  run.local('deployed-billing' ,process.execPath,['scripts/tests/forwarding_review/verify_b01.js','after',task]);const billing=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/'+task+'-after-billing.json'),b=JSON.parse(fs.readFileSync(billing));assert(b.passed);const copy=path.join(run.raw,'deployed-billing.json');fs.copyFileSync(billing,copy);run.write('deployed-billing',{passed:true,cases:b.cases.length,user_bytes:b.user,raw:run.relative(copy),raw_sha256:sha(copy)});
  if(authRepair){
   for(const [name,args] of [
    ['auth-forms',['--forms-only']],
    ['auth-captcha',['--solve-captcha','--focus=验证码弹窗,验证码点数']],
   ]){
    const output=run.local(name,process.execPath,['scripts/tests/verify_page_auth.js',...args]);
    const summary=JSON.parse(output.trim().split(/\r?\n/).at(-1));
    assert(summary.cleanup&&!summary.failed.length&&!summary.pending.length&&summary.passed>0);
    run.write(name,summary);
   }
  }
  if(profileRepair){
   const output=run.local('profile-controls',process.execPath,['scripts/tests/verify_page_profile.js','--focus=续费,Telegram,改密,划转'],{timeout:300000});
   const summary=JSON.parse(output.trim().split(/\r?\n/).at(-1));
   assert(summary.cleaned&&!summary.failed.length&&summary.passed===10);
   run.write('profile-controls',summary);
  }
  if(forwardRepair){
   const output=run.local('forward-controls',process.execPath,['scripts/tests/verify_page_forward_controls.js'],{timeout:360000});
   const summary=JSON.parse(output.trim().split(/\r?\n/).at(-1));
   assert(summary.cleaned&&!summary.failed.length&&summary.passed===15);
   run.write('forward-controls',summary);
  }
  await ready();let after;
  for(let i=0;i<20;i++){after=await snapshotLab();const m=after.find(h=>h.role==='master');if(!m.database.pending_inbox&&after.every(h=>h.journal_watermarks.every(j=>!j.pending_bytes&&!j.backlog_bytes)))break;if(i===19)throw Error('Accounting did not settle after Master restart');await delay(1000)}
  const end=after.find(h=>h.role==='master');assert(end.active&&end.sha256===candidate);for(const key of ['rules_hash','groups_hash',...(!pageRepair?['schema_hash']:[])])assert.equal(end.database[key],db[key]);assert.equal(end.database.review_users+end.database.review_rules+end.database.pending_inbox,0);
  for(const prev of before){const h=after.find(h=>h.role===prev.role);assert.equal(h.boot_id,prev.boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(prev.role!=='master'){assert.equal(h.sha256,prev.sha256);assert.equal(h.pid,prev.pid)}}
  assert.equal(nic.changes(network,await nic.capture()).length,0);run.write('runtime-audit',{passed:true,hosts:after,original_rules:db.rules.length,rule_definitions_unchanged:true,schema_unchanged:end.database.schema_hash===db.schema_hash,node_processes_unchanged:true,nic_unchanged:true});accepted=true;
 }catch(e){run.write('failure',{passed:false,error:e.message});throw e}
 finally{
  const errors=[];if(!accepted){if(staged)try{await checked(`python3 ${remote}/switch_master.py ${remote}/master-config.json restore`)}catch(e){errors.push('Master rollback failed')}for(const n of ['master_linux','master.exe'])fs.copyFileSync(path.join(localBackup,n),path.join(root,'release/bin',n))}
  if(!errors.length)for(const suffix of ['.timer','.service'])await exec(hosts.master,'systemctl stop '+unit+suffix);
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push('logout failed')}
  try{run.write('guard-audit',{passed:true,rows:await auditGuards(guards)})}catch(e){errors.push(e.message)}
  run.write('cleanup',{cleaned:!errors.length,accepted,rollback_performed:!accepted,database_restored:false,errors});if(errors.length)throw Error(errors.join('; '));
 }
 run.write('summary',{passed:accepted,substep:manifest.substep+'-master',master_sha256:candidate,node_sha256:nodeSummary.node_sha256,tests_run:active.evidence,node_release:nodeRun,original_rules:db.rules.length,diagnostic_states_visible:true,native_budget_fields_visible:true,stage_complete:true,wire_format_unchanged:false,node_processes_unchanged:true,linux_top_level_tests:manifest.linux_top_level_tests,whole_task_complete:false,performance_claim:false});
 fs.writeFileSync(path.join(root,'docs/refactor/'+task+'/latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,master_diagnostic_states_visible:true,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
