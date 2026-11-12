const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,sha,createRun,snapshotLab,auditGuards}=require('./support');
const {login,request}=require('../forwarding_review/api');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const read=p=>JSON.parse(fs.readFileSync(path.join(root,p))),nodeRun=read('docs/refactor/RF06/latest.json').run,ns=read(nodeRun+'/summary.json'),compat=read(read('docs/refactor/RF06/compatibility-latest.json').run+'/summary.json'),oldRun=compat.master_release,ms=read(oldRun+'/summary.json'),owned=read(oldRun+'/ownership.json');
 assert(ns.passed&&ns.substep==='RF06c'&&ms.passed&&ms.substep==='RF06b-master');const run=createRun('RF06'),unit='nyanpass-review-rf06-restore-'+crypto.randomBytes(6).toString('hex'),guards=[{role:'master',unit}];let token,restored=false,accepted=false;
 const before=await snapshotLab(),db=before.find(h=>h.role==='master').database;assert.equal(before.find(h=>h.role==='master').sha256,ms.master_sha256);const remote=owned.remote;
 const checked=async cmd=>{const r=await exec(hosts.master,cmd);assert.equal(r.code,0,'Owned Master compatibility switch failed');return r};
 async function ready(version){const until=Date.now()+75000;while(Date.now()<until){let ok=true;for(const id of [10,20,30]){try{const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');if(s.pending||s.applied_version!==s.desired_version||(s.plan_version||0)!==version)ok=false}catch(e){ok=false}}if(ok)return;await delay(500)}throw Error('Previous Master compatibility did not converge')}
 try{
  token=await login();run.write('ownership',{guards,source_master_release:oldRun});
  await checked(`systemd-run --quiet --collect --unit=${unit} --on-active=600s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=120 /usr/bin/python3 ${remote}/switch_master.py ${remote}/master-config.json candidate`);
  const switched=await checked(`python3 ${remote}/switch_master.py ${remote}/master-config.json restore`);run.write('legacy-switch',JSON.parse(switched.stdout));await ready(0);
  for(const mode of ['payload','halfclose','billing']){
   run.local('legacy-master-'+mode,process.execPath,[mode==='billing'?'scripts/tests/forwarding_review/verify_b01.js':'scripts/tests/forwarding_review/verify_udp_payload.js','after','RF06_LEGACY_MASTER',...(mode==='halfclose'?['halfclose']:[])]);
   const p=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/RF06_LEGACY_MASTER-after-'+mode+'.json'),r=JSON.parse(fs.readFileSync(p)),copy=path.join(run.raw,mode+'.json');fs.copyFileSync(p,copy);assert(mode==='billing'?r.passed:r.code===0);run.write(mode,{passed:true,raw:run.relative(copy),raw_sha256:sha(copy)});
  }
  await checked(`python3 ${remote}/switch_master.py ${remote}/master-config.json candidate`);restored=true;await ready(1);
  const after=await snapshotLab(),end=after.find(h=>h.role==='master');assert.equal(end.sha256,ms.master_sha256);for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(end.database[k],db[k]);assert.equal(end.database.review_users+end.database.review_rules,0);for(const h of after){assert.equal(h.boot_id,before.find(x=>x.role===h.role).boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(['ingress','egress','target'].includes(h.role)){assert.equal(h.sha256,ns.node_sha256);assert.equal(h.pid,before.find(x=>x.role===h.role).pid)}}run.write('runtime-audit',{passed:true,hosts:after});accepted=true;
 }finally{
  if(!restored)await checked(`python3 ${remote}/switch_master.py ${remote}/master-config.json candidate`);
  for(const suffix of ['.timer','.service'])await exec(hosts.master,'systemctl stop '+unit+suffix);
  if(token)await request(token,'POST','/auth/logout');run.write('guard-audit',{passed:true,rows:await auditGuards(guards)});run.write('cleanup',{cleaned:true,accepted,database_restored:false});
 }
 run.write('summary',{passed:accepted,substep:'RF06c-legacy-master',whole_task_complete:false,node_release:nodeRun,node_sha256:ns.node_sha256,previous_master_profile:0,previous_master_release:oldRun,returned_master_sha256:ms.master_sha256});fs.writeFileSync(path.join(root,'docs/refactor/RF06/legacy-master-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
