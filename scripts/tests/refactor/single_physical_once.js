// One physical tunnel: current and RF00 Node each get one existing-lab round.
// The ingress-only numeric override and every binary are restored afterwards.
const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,sha,createRun,snapshotLab,auditGuards}=require('./support');
const {login,request}=require('../forwarding_review/api'),nic=require('../forwarding_review/nic_health');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p))),delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const referenceRun=read('docs/refactor/HP06/latest.json').run,reference=read(referenceRun+'/summary.json'),release=read(referenceRun+'/release.json');assert(reference.passed&&reference.substep==='UB06');
 const old=read(read('docs/refactor/RF00/latest.json').run+'/baseline.json').artifacts.node_linux;
 const run=createRun('HP06'),before=await snapshotLab(),network=await nic.capture(),base=before.find(h=>h.role==='master').database;
 const artifacts=['release/bin/node_linux','release/bin/node.exe','release/bin/master_linux','release/bin/master.exe','release/dist/deploy_pkg.tar.gz'].map(p=>({path:p,sha256:sha(path.join(root,p))}));
 assert.equal(base.rules.length,8);assert.equal(base.review_users+base.review_rules+base.pending_inbox,0);
 for(const h of before){assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client')assert(h.active&&h.sha256===(h.role==='master'?release.master_sha256:reference.node_sha256))}
 for(const s of release.sources)assert.equal(sha(path.join(root,s.path)),s.sha256);
 run.write('manifest',{purpose:'single-physical-connection',reference_release:referenceRun,current_sha256:reference.node_sha256,old_sha256:old,master_sha256:release.master_sha256,physical_pool_size:1,original_pool_size:4,versions:['current','RF00'],udp_flows:[1,4],one_round_each:true,original:before,network,artifacts,sources:release.sources,global_ingress_pool_option_temporarily_changed:true});
 const remote='/opt/nyanpass/review-tests/HP06/'+run.id,unit='nyanpass-review-hp06-restore-'+crypto.randomBytes(6).toString('hex'),guard={role:'ingress',unit};
 let token,prepared=false,changed=false,restored=false,currentRun,oldRun,oldWrapper;const probe=fs.readFileSync(path.join(__dirname,'rf07_ledger_probe.py'),'utf8');
 const checked=async(role,cmd,input)=>{const r=await exec(hosts[role],cmd,input);if(r.code!==0){fs.writeFileSync(path.join(run.raw,'failure-'+role+'.json'),JSON.stringify(r,null,2));throw Error(role+' single physical command failed')};return r};
 async function ready(pool){const end=Date.now()+75000;while(Date.now()<end){let good=true;for(const id of [10,20,30]){try{const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');if(s.pending||s.plan_phase!=='applied'||s.desired_version!==s.applied_version||!s.diagnostics?.enabled)good=false;if(id===10&&pool){const p=s.diagnostics?.pools||[];if(!p.length||!p.every(p=>p.slots.length===pool&&p.warmup_finished&&p.slots.every(s=>s.connected)))good=false}}catch(e){good=false}}if(good)return;await delay(500)}throw Error('Single physical group/pool readiness failed')}
 async function ledger(){const outcomes=await Promise.allSettled(['master','ingress','egress','target'].map(async role=>[role,JSON.parse((await checked(role,'python3 - '+role,probe)).stdout)]));return Object.fromEntries(outcomes.map(r=>{if(r.status!=='fulfilled')throw r.reason;return r.value}))}
 function continuity(a,b){assert.equal(a.master.owner_hash,b.master.owner_hash);assert.deepEqual(a.master.streams.map(s=>[s.group,s.stream_hash]),b.master.streams.map(s=>[s.group,s.stream_hash]));for(const role of ['ingress','egress','target']){assert.equal(a[role].entries.length,b[role].entries.length);for(const p of a[role].entries){const q=b[role].entries.find(x=>x.namespace_hash===p.namespace_hash);assert(q);for(const k of ['group','stream_hash','owner_hash','sidecar_sha256'])assert.equal(q[k],p[k]);assert(q.sequence>=p.sequence&&!q.pending&&!q.backlog);assert(b.master.streams.some(s=>s.group===q.group&&s.stream_hash===q.stream_hash&&s.through===q.sequence))}}}
 const initial=await ledger();continuity(initial,initial);run.write('ledger-before',{passed:true,rows:initial});
 try{
  token=await login();await ready(4);
  await checked('ingress',`mkdir -p ${remote} && chmod 700 ${remote}`);await upload(hosts.ingress,path.join(__dirname,'switch_pool_size.py'),remote+'/switch_pool.py');
  const cfg={service:'nyanpass-node',destination:'/opt/nyanpass/node',current_sha256:reference.node_sha256,old_sha256:old};
  await checked('ingress','python3 -',`import pathlib,json\np=pathlib.Path('${remote}/pool-config.json');p.write_text(json.dumps(json.loads(${JSON.stringify(JSON.stringify(cfg))})));p.chmod(0o600)\n`);
  const pre=await checked('ingress',`python3 ${remote}/switch_pool.py ${remote}/pool-config.json prepare`);run.write('pool-before',JSON.parse(pre.stdout));prepared=true;
  run.write('ownership',{remote,guards:[guard],current_run:currentRun,old_run:oldRun});
  await checked('ingress',`systemd-run --quiet --collect --unit=${unit} --on-active=3600s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=90 /usr/bin/python3 ${remote}/switch_pool.py ${remote}/pool-config.json restore`);
  changed=true;const config=await checked('ingress',`python3 ${remote}/switch_pool.py ${remote}/pool-config.json candidate`);run.write('pool-one',JSON.parse(config.stdout));await ready(1);run.note({pool_size:1,version:'current',ready:true});
  const env={...process.env,UB_CURRENT_RELEASE:referenceRun,HP06_POOL_SIZE:'1'};
  run.local('current-pool1-udp-round',process.execPath,['scripts/tests/refactor/rf10_peak.js','current','tls_simple','udp-batch','1'],{env,timeout:1100000});
  currentRun=read('docs/refactor/HP06/peak-current-pool1-latest.json').run;const current=read(currentRun+'/summary.json');assert(current.passed&&!current.pre_refactor&&current.pool_size===1&&current.samples===10&&current.node_sha256===reference.node_sha256);run.write('current-result',{passed:true,run:currentRun});run.note({version:'current',pool_size:1,samples:10,passed:true});
  run.local('old-pool1-udp-round',process.execPath,['scripts/tests/refactor/pre_refactor_once.js'],{env,timeout:1500000});
  oldWrapper=read('docs/refactor/HP06/pre-refactor-once-pool1-latest.json').run;const legacy=read(oldWrapper+'/summary.json');oldRun=legacy.performance_run;const oldResult=read(oldRun+'/summary.json');assert(legacy.passed&&legacy.pool_size===1&&oldResult.passed&&oldResult.pre_refactor&&oldResult.pool_size===1&&oldResult.samples===10&&oldResult.node_sha256===old);run.write('old-result',{passed:true,wrapper:oldWrapper,run:oldRun});run.note({version:'RF00',pool_size:1,samples:10,passed:true});
 }catch(e){run.write('failure',{passed:false,error:e.message,current_run:currentRun,old_run:oldRun});throw e}
 finally{
  const errors=[];
  if(changed)try{const r=await checked('ingress',`python3 ${remote}/switch_pool.py ${remote}/pool-config.json restore`);run.write('pool-restored',JSON.parse(r.stdout));await ready(4);restored=true;run.note({restored_current:true,pool_size:4})}catch(e){errors.push('pool/current restore failed')}
  if(!changed&&prepared)restored=true;
  if(restored){await exec(hosts.ingress,'systemctl stop '+unit+'.timer');await exec(hosts.ingress,'systemctl stop '+unit+'.service');try{run.write('guard-audit',{passed:true,rows:await auditGuards([guard])})}catch(e){errors.push(e.message)}}
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push('logout failed')}
  run.write('cleanup',{cleaned:!errors.length,restored_original_pool4:restored,errors,database_restored:false,journal_restored:false});if(errors.length)throw Error(errors.join('; '));
 }
 assert(restored&&currentRun&&oldRun);const after=await snapshotLab(),db=after.find(h=>h.role==='master').database;for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[k],base[k]);assert.equal(db.rules.length,8);assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);
 for(const h of after){const b=before.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client'){assert(h.active&&h.sha256===(h.role==='master'?release.master_sha256:reference.node_sha256));if(h.role==='master')assert.equal(h.pid,b.pid)}}
 assert.equal(nic.changes(network,await nic.capture()).length,0);for(const a of [...artifacts,...release.sources])assert.equal(sha(path.join(root,a.path)),a.sha256);const end=await ledger();continuity(initial,end);run.write('ledger-after',{passed:true,rows:end});run.write('runtime-audit',{passed:true,hosts:after,original_rules:8,current_nodes_restored:true,original_pool4_restored:true,master_unchanged:true,config_nic_schema_artifacts_unchanged:true});
 run.write('summary',{passed:true,substep:'single-physical-once',current_run:currentRun,old_run:oldRun,old_wrapper:oldWrapper,current_sha256:reference.node_sha256,old_sha256:old,master_sha256:release.master_sha256,physical_pool_size:1,udp_flow_counts:[1,4],samples:20,repetitions:1,original_pool_size_restored:4,original_rules:8,performance_targets_accepted:false,long_soak_paused:true});
 fs.writeFileSync(path.join(root,'docs/refactor/HP06/single-physical-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),samples:20,restored_pool_size:4});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
