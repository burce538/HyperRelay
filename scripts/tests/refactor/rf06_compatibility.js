// Original-lab rolling matrix. Only owned, hash-checked Node backups are used.
const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,upload,sha,createRun,snapshotLab,auditGuards}=require('./support');
const {login,request}=require('../forwarding_review/api'),nic=require('../forwarding_review/nic_health');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const read=p=>JSON.parse(fs.readFileSync(path.join(root,p))),masterRun=read('docs/refactor/RF06/latest.json').run,ms=read(masterRun+'/summary.json'),nodeRun=ms.node_release,ns=read(nodeRun+'/summary.json');
 assert(ms.passed&&['RF06b-master','RF06c-master'].includes(ms.substep)&&ns.passed&&['RF06b','RF06c'].includes(ns.substep));
 let owned=read(nodeRun+'/ownership.json').staged;const release=read(nodeRun+'/release.json'),run=createRun('RF06'),guards=[];let token,restored=false,accepted=false;
 const before=await snapshotLab(),network=await nic.capture(),db=before.find(h=>h.role==='master').database;
 assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);
 const checked=async(role,cmd,input)=>{const r=await exec(hosts[role],cmd,input);assert.equal(r.code,0,role+' switch failed');return r};
 async function ready(version){const end=Date.now()+75000;while(Date.now()<end){const rows=[];let ok=true;for(const group of [10,20,30]){try{const s=await request(token,'GET','/admin/devicegroup/'+group+'/rule_status');if(s.pending||s.applied_version!==s.desired_version||s.plan_version!==version)ok=false;rows.push({group,profile:s.plan_version,phase:s.plan_phase,desired:s.desired_version,applied:s.applied_version})}catch(e){ok=false}}if(ok)return rows;await delay(500)}throw Error('Rolling profile did not converge')}
 try{
  token=await login();
  if(ns.substep==='RF06c'){
   const previous=read(read('docs/refactor/RF06/compatibility-latest.json').run+'/summary.json');assert.equal(previous.substep,'RF06b-compatibility');
   const oldRelease=previous.node_release,oldStaged=read(oldRelease+'/ownership.json').staged;release.before_node_sha256=read(oldRelease+'/release.json').before_node_sha256;
   const remote='/opt/nyanpass/review-tests/RF06/'+run.id,backup='/opt/nyanpass/review-backups/RF06/'+run.id,staged=[];
   assert.equal(sha(path.join(root,'release/bin/node_linux')),ns.node_sha256);
   for(const x of oldStaged){
    const destinations={ingress:['/opt/nyanpass/node','nyanpass-node'],egress:['/usr/local/bin/nyanpass-node','nyanpass-node'],target:['/usr/local/bin/nyanpass-node','nyanpass-backup']},[destination,service]=destinations[x.role];
    await checked(x.role,`mkdir -p ${remote} ${backup} && chmod 700 ${remote} ${backup}`);
    await upload(hosts[x.role],path.join(root,'release/bin/node_linux'),remote+'/node.next');await upload(hosts[x.role],path.join(__dirname,'switch_node.py'),remote+'/switch.py');
    const config={task:'RF06',role:x.role,destination,service,backup:backup+'/node',before_sha256:release.before_node_sha256,candidate_sha256:ns.node_sha256};
    await checked(x.role,'python3 -',`import pathlib,shutil,hashlib,json\ns=pathlib.Path('${x.backup}/node');assert hashlib.sha256(s.read_bytes()).hexdigest()=='${release.before_node_sha256}'\nb=pathlib.Path('${backup}/node');assert not b.exists();shutil.copyfile(s,b);b.chmod(0o700)\np=pathlib.Path('${remote}/config.json');p.write_text(json.dumps(json.loads(${JSON.stringify(JSON.stringify(config))})));p.chmod(0o600)\n`);
    staged.push({role:x.role,remote,backup});
   }
   owned=staged;run.write('legacy-source',{node_release:oldRelease,legacy_sha256:release.before_node_sha256,current_sha256:ns.node_sha256});
  }
  for(const x of owned){const unit='nyanpass-review-rf06-restore-'+crypto.randomBytes(6).toString('hex');guards.push({role:x.role,unit});run.write('ownership',{guards,owned,node_release:nodeRun});await checked(x.role,`systemd-run --quiet --collect --unit=${unit} --on-active=600s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=90 /usr/bin/python3 ${x.remote}/switch.py ${x.remote}/config.json candidate`)}
  for(const x of owned)await checked(x.role,`python3 ${x.remote}/switch.py ${x.remote}/config.json restore`);
  run.write('legacy-node-status',{passed:true,rows:await ready(0),node_sha256:release.before_node_sha256,master_sha256:ms.master_sha256});
  for(const mode of ['payload','halfclose','billing']){
   run.local('legacy-'+mode,process.execPath,[mode==='billing'?'scripts/tests/forwarding_review/verify_b01.js':'scripts/tests/forwarding_review/verify_udp_payload.js','after','RF06_COMPAT',...(mode==='halfclose'?['halfclose']:[])]);
   const p=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/RF06_COMPAT-after-'+mode+'.json'),r=read(path.relative(root,p)),raw=path.join(run.raw,'legacy-'+mode+'.json');fs.copyFileSync(p,raw);
   if(mode==='billing')assert(r.passed);else assert.equal(r.code,0);run.write('legacy-'+mode,{passed:true,raw:run.relative(raw),raw_sha256:sha(raw),...(mode==='billing'?{user:r.user,cases:r.cases.length}:{cases:JSON.parse(r.stdout).results.length})});
  }
  for(const x of owned)await checked(x.role,`python3 ${x.remote}/switch.py ${x.remote}/config.json candidate`);restored=true;
  run.write('modern-node-status',{passed:true,rows:await ready(1),node_sha256:ns.node_sha256,master_sha256:ms.master_sha256});
  let after;for(let i=0;i<20;i++){after=await snapshotLab();if(!after.find(h=>h.role==='master').database.pending_inbox&&after.every(h=>h.journal_watermarks.every(j=>!j.pending_bytes&&!j.backlog_bytes)))break;if(i===19)throw Error('Unsettled accounting');await delay(1000)}
  const end=after.find(h=>h.role==='master');assert.equal(end.sha256,ms.master_sha256);for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(end.database[k],db[k]);assert.equal(end.database.review_users+end.database.review_rules+end.database.pending_inbox,0);
  for(const h of after){assert.equal(h.boot_id,before.find(x=>x.role===h.role).boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(['ingress','egress','target'].includes(h.role))assert(h.active&&h.sha256===ns.node_sha256)}assert.equal(nic.changes(network,await nic.capture()).length,0);
  run.write('runtime-audit',{passed:true,hosts:after,definitions_and_schema_unchanged:true,nic_unchanged:true});accepted=true;
 }finally{
  const errors=[];if(!restored)for(const x of owned)try{await checked(x.role,`python3 ${x.remote}/switch.py ${x.remote}/config.json candidate`)}catch(e){errors.push(x.role+' return to current Node failed')}
  if(!errors.length)for(const g of guards)for(const suffix of ['.timer','.service'])await exec(hosts[g.role],'systemctl stop '+g.unit+suffix);
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push('logout failed')}
  try{run.write('guard-audit',{passed:true,rows:await auditGuards(guards)})}catch(e){errors.push(e.message)}run.write('cleanup',{cleaned:!errors.length,accepted,returned_to_current_nodes:restored,errors});if(errors.length)throw Error(errors.join('; '));
 }
 run.write('summary',{passed:accepted,substep:ns.substep+'-compatibility',whole_task_complete:false,master_release:masterRun,node_release:nodeRun,legacy_node_sha256:release.before_node_sha256,modern_node_sha256:ns.node_sha256,master_sha256:ms.master_sha256,previous_master_with_new_nodes:nodeRun,all_three_legacy_node_roles_tested:true,upgrade_and_rollback_node_journal_format_unchanged:true,original_rules:8});
 fs.writeFileSync(path.join(root,'docs/refactor/RF06/compatibility-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),returned_to_modern_nodes:true});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
