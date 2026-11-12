const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,upload,sha,createRun,snapshotLab,auditGuards}=require('./support');
const {login,request}=require('../forwarding_review/api'),nic=require('../forwarding_review/nic_health');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p))),delay=ms=>new Promise(r=>setTimeout(r,ms));

async function main(){
 const referenceRun=read('docs/refactor/RF09/latest.json').run,reference=read(referenceRun+'/summary.json');
 assert(reference.passed&&reference.whole_task_complete);
 const nodeRelease=read(reference.node_release+'/release.json'),tests=read(reference.tests_run+'/summary.json'),manifest=read(reference.tests_run+'/manifest.json');
 const priorMasterRun=read(read('docs/refactor/RF08/latest.json').run+'/summary.json').master_release;
 const masterRelease=read(priorMasterRun+'/release.json'),masterRemote=read(priorMasterRun+'/ownership.json').remote;
 assert(/^\/opt\/nyanpass\/review-tests\/RF08\/[0-9TZ-]+-[0-9a-f]{6}$/.test(masterRemote));
 for(const s of manifest.sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Frozen Go source changed');
 assert(tests.passed&&tests.linux_top_level_tests===324);
 const current=reference.node_sha256,previous=nodeRelease.before_node_sha256,previousFile=path.join(root,nodeRelease.rollback_local,'node_linux');
 assert.equal(sha(previousFile),previous);assert.equal(sha(path.join(root,'release/bin/node_linux')),current);
 assert.equal(sha(path.join(root,'release/bin/master_linux')),reference.master_sha256);
 const run=createRun('RF10'),before=await snapshotLab(),network=await nic.capture(),guards=[],staged=[];
 const base=before.find(x=>x.role==='master').database;
 assert.equal(base.rules.length,8);assert.equal(base.review_users+base.review_rules+base.pending_inbox,0);
 for(const h of before){assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client'){assert(h.active);assert.equal(h.sha256,h.role==='master'?reference.master_sha256:current)}}
 run.write('freeze',{reference_run:referenceRun,node_release:reference.node_release,master_release:priorMasterRun,tests_run:reference.tests_run,linux_top_level_tests:324,tests_reexecuted:false,sources:manifest.sources,artifacts:['release/bin/node_linux','release/bin/node.exe','release/bin/master_linux','release/bin/master.exe','release/dist/deploy_pkg.tar.gz'].map(p=>({path:p,sha256:sha(path.join(root,p))})),versions:{node_current:current,node_previous:previous,master_current:reference.master_sha256,master_previous:masterRelease.before_master_sha256},hosts:before,network});
 const remote='/opt/nyanpass/review-tests/RF10/'+run.id,backup='/opt/nyanpass/review-backups/RF10/'+run.id;
 let token,accepted=false,masterSwitched=false;const touched=new Set();
 const checked=async(role,cmd,input)=>{const r=await exec(hosts[role],cmd,input);if(r.code!==0){const p=path.join(run.raw,'failure-'+role+'.json');fs.writeFileSync(p,JSON.stringify(r,null,2));run.write('remote-failure',{role,raw:run.relative(p),sha256:sha(p)});throw Error(role+' compatibility command failed')}return r};
 async function ready(){const end=Date.now()+75000;while(Date.now()<end){try{if(!token)token=await login();for(const id of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');assert(!s.pending&&s.desired_version===s.applied_version&&s.plan_phase==='applied'&&s.diagnostics?.traffic.storage.admission_allowed)}return}catch(e){await delay(500)}}throw Error('Compatibility recovery timeout')}
 async function ledger(){const result={},probe=fs.readFileSync(path.join(__dirname,'rf07_ledger_probe.py'),'utf8');for(const role of ['master','ingress','egress','target'])result[role]=JSON.parse((await checked(role,'python3 - '+role,probe)).stdout);return result}
 async function settled(){for(let i=0;i<30;i++){const l=await ledger();if(['ingress','egress','target'].every(role=>l[role].entries.every(e=>!e.pending&&!e.backlog&&l.master.streams.some(s=>s.group===e.group&&s.stream_hash===e.stream_hash&&s.through===e.sequence))))return l;await delay(500)}throw Error('Compatibility ledger not settled')}
 function continuity(a,b){assert.equal(a.master.owner_hash,b.master.owner_hash);assert.deepEqual(a.master.streams.map(s=>[s.group,s.stream_hash]),b.master.streams.map(s=>[s.group,s.stream_hash]));for(const role of ['ingress','egress','target']){assert.equal(a[role].entries.length,b[role].entries.length);for(const p of a[role].entries){const q=b[role].entries.find(x=>x.namespace_hash===p.namespace_hash);assert(q);for(const k of ['group','stream_hash','owner_hash','sidecar_sha256'])assert.equal(q[k],p[k]);assert(q.sequence>=p.sequence)}}}
 const initial=await settled();run.write('ledger-before',{passed:true,rows:initial});
 async function fixture(phase,modes=['payload','halfclose','billing']){for(const mode of modes){run.local(phase+'-'+mode,process.execPath,['scripts/tests/forwarding_review/'+(mode==='billing'?'verify_b01.js':'verify_udp_payload.js'),'after','RF10',...(mode==='halfclose'?['halfclose']:[])]);const p='docs/benchmarks/2026-10-27/forwarding-review/RF10-after-'+mode+'.json',r=read(p),report=mode==='billing'?r:JSON.parse(r.stdout);assert(report.passed);if(mode==='billing')assert(report.cases.length===8&&report.user.actual===1084172&&report.user.expected===1084172);else if(mode==='payload')assert(report.results.reduce((n,x)=>n+x.results.length,0)===420);else assert.equal(report.results.length,12);const raw=path.join(run.raw,phase+'-'+mode+'.json');fs.copyFileSync(path.join(root,p),raw);run.write(phase+'-'+mode,{passed:true,cases:mode==='billing'?8:report.results.length,user_bytes:report.user,raw:run.relative(raw),raw_sha256:sha(raw)});run.note({phase,check:mode,passed:true})}const end=await settled();continuity(initial,end);run.write(phase+'-ledger',{passed:true,rows:end})}
 async function node(role,old){const stage=staged.find(x=>x.role===role);touched.add(role);await checked(role,`python3 ${stage.remote}/switch.py ${stage.remote}/config.json ${old?'candidate':'restore'}`);await ready();const live=(await snapshotLab()).find(h=>h.role===role);assert.equal(live.sha256,old?previous:current)}
 async function master(old){masterSwitched=true;await checked('master',`python3 ${masterRemote}/switch_master.py ${masterRemote}/master-config.json ${old?'restore':'candidate'}`);await ready();assert.equal((await snapshotLab()).find(h=>h.role==='master').sha256,old?masterRelease.before_master_sha256:reference.master_sha256)}
 try{
  await ready();
  for(const [role,destination,service]of [['egress','/usr/local/bin/nyanpass-node','nyanpass-node'],['ingress','/opt/nyanpass/node','nyanpass-node'],['target','/usr/local/bin/nyanpass-node','nyanpass-backup']]){
   await checked(role,`mkdir -p ${remote} ${backup} && chmod 700 ${remote} ${backup}`);
   await upload(hosts[role],previousFile,remote+'/node.next');await upload(hosts[role],path.join(__dirname,'switch_node.py'),remote+'/switch.py');
   const config={task:'RF10',role,destination,service,backup:backup+'/node',before_sha256:current,candidate_sha256:previous};
   await checked(role,'python3 -',`import pathlib,hashlib,shutil,json\np=pathlib.Path('${destination}');assert hashlib.sha256(p.read_bytes()).hexdigest()=='${current}'\nb=pathlib.Path('${backup}/node');assert not b.exists();shutil.copyfile(p,b);b.chmod(0o700)\np=pathlib.Path('${remote}/config.json');p.write_text(json.dumps(json.loads(${JSON.stringify(JSON.stringify(config))})));p.chmod(0o600)\n`);
   staged.push({role,remote,backup});const unit='nyanpass-review-rf10-restore-'+crypto.randomBytes(6).toString('hex');guards.push({role,unit});run.write('ownership',{staged,guards,master_switch_root:masterRemote});
   await checked(role,`systemd-run --quiet --collect --unit=${unit} --on-active=1200s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=90 /usr/bin/python3 ${remote}/switch.py ${remote}/config.json restore`);
  }
  const masterUnit='nyanpass-review-rf10-restore-'+crypto.randomBytes(6).toString('hex');guards.push({role:'master',unit:masterUnit});run.write('ownership',{staged,guards,master_switch_root:masterRemote});
  await checked('master',`systemd-run --quiet --collect --unit=${masterUnit} --on-active=1200s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=120 /usr/bin/python3 ${masterRemote}/switch_master.py ${masterRemote}/master-config.json candidate`);
  await node('egress',true);await fixture('current-in-previous-out');
  await node('egress',false);await node('ingress',true);await fixture('previous-in-current-out');
  await node('egress',true);await node('target',true);await fixture('all-previous-node');
  for(const role of ['egress','ingress','target'])await node(role,false);
  await master(true);await fixture('previous-master-current-node');
  await master(false);await fixture('current-return',['billing']);
  const after=await snapshotLab(),db=after.find(h=>h.role==='master').database;
  for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[k],base[k]);assert.equal(db.rules.length,8);assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);
  for(const h of after){assert.equal(h.boot_id,before.find(x=>x.role===h.role).boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);assert(h.journal_watermarks.every(j=>!j.pending_bytes&&!j.backlog_bytes));if(h.role!=='client'){assert(h.active);assert.equal(h.sha256,h.role==='master'?reference.master_sha256:current)}}
  assert.equal(nic.changes(network,await nic.capture()).length,0);run.write('runtime-audit',{passed:true,hosts:after,original_rules:8,config_schema_nic_unchanged:true,database_restored:false,journal_restored:false});accepted=true;
 }catch(e){run.write('failure',{passed:false,error:e.message});throw e}
 finally{
  const errors=[];
  if(!accepted){for(const role of [...touched])try{const s=staged.find(x=>x.role===role);await checked(role,`python3 ${s.remote}/switch.py ${s.remote}/config.json restore`)}catch(e){errors.push(role+' current restore failed')}if(masterSwitched)try{await checked('master',`python3 ${masterRemote}/switch_master.py ${masterRemote}/master-config.json candidate`)}catch(e){errors.push('master current restore failed')}}
  for(const {role,unit}of guards)if(!errors.some(e=>e.startsWith(role)))for(const suffix of ['.timer','.service'])await exec(hosts[role],'systemctl stop '+unit+suffix);
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push('logout failed')}
  try{run.write('guard-audit',{passed:true,rows:await auditGuards(guards)})}catch(e){errors.push(e.message)}
  run.write('cleanup',{cleaned:!errors.length,accepted,errors,database_restored:false,journal_restored:false});if(errors.length)throw Error(errors.join('; '));
 }
 run.write('summary',{passed:true,task:'RF10',substep:'RF10a',substep_complete:true,whole_task_complete:false,reference_run:referenceRun,node_sha256:current,master_sha256:reference.master_sha256,previous_node_sha256:previous,previous_master_sha256:masterRelease.before_master_sha256,compatibility_combinations:4,udp_payload_packets:1680,tcp_halfclose_cases:48,billing_cases:40,original_rules:8,sequence_owner_continuity:true,windows_test_executables_run:false,tests_reexecuted:false,performance_claim:false,remaining:['RF10b peak','RF10c capacity','RF10d workload/fault/soak','RF10e release and retirement review']});
 fs.writeFileSync(path.join(root,'docs/refactor/RF10/latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,substep:'RF10a',whole_task_complete:false,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
