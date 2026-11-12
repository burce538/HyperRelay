// Temporarily run the original RF00 Node artifact, measure one UDP round,
// then restore current binaries. Never roll back database/journal contents.
const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,sha,createRun,snapshotLab,auditGuards}=require('./support');
const {login,request}=require('../forwarding_review/api');
const nic=require('../forwarding_review/nic_health');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p))),delay=ms=>new Promise(r=>setTimeout(r,ms));
async function main(){
 const poolSize=Number(process.env.HP06_POOL_SIZE||4);assert([1,4].includes(poolSize));
 const referenceRun=read('docs/refactor/HP06/latest.json').run,reference=read(referenceRun+'/summary.json'),release=read(referenceRun+'/release.json');
 assert(reference.passed&&reference.substep==='UB06');
 const rf00=read(read('docs/refactor/RF00/latest.json').run+'/baseline.json');
 const binary='release/bin/refactor/RF01/2026-11-02T03-20-05-514Z-f7c689/before/node_linux';
 assert.equal(sha(path.join(root,binary)),rf00.artifacts.node_linux);
 const run=createRun('HP06'),before=await snapshotLab(),network=await nic.capture();
 const base=before.find(x=>x.role==='master').database,current=reference.node_sha256,old=rf00.artifacts.node_linux;
 const artifacts=['release/bin/node_linux','release/bin/node.exe','release/bin/master_linux','release/bin/master.exe','release/dist/deploy_pkg.tar.gz'].map(p=>({path:p,sha256:sha(path.join(root,p))}));
 for(const s of release.sources)assert.equal(sha(path.join(root,s.path)),s.sha256);
 assert.equal(base.rules.length,8);assert.equal(base.review_users+base.review_rules+base.pending_inbox,0);
 for(const h of before){assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client')assert(h.active&&h.sha256===(h.role==='master'?release.master_sha256:current))}
 const build=run.local('old-build-information','go',['version','-m',path.join(root,binary)]).split(/\r?\n/).filter(l=>/go1\.|GOARCH|GOOS|vcs.revision|vcs.modified/.test(l));
 run.write('manifest',{purpose:'user-authorized-pre-refactor-once',pool_size:poolSize,reference_release:referenceRun,current_sha256:current,node_sha256:old,rf00_checkpoint:rf00.checkpoint_commit,binary,build_information:build,master_fixed_sha256:release.master_sha256,artifacts,sources:release.sources,original:before,network,repeat_current_performance:false,restore_current_after_test:true,restore_database_or_journal:false,windows_network_tests:false});
 run.write('legacy-version',{purpose:'user-authorized-pre-refactor-once',reference_release:referenceRun,node_sha256:old,current_sha256:current,binary,rf00_checkpoint:rf00.checkpoint_commit,master_fixed_sha256:release.master_sha256});
 const remote='/opt/nyanpass/review-tests/HP06/'+run.id,backup='/opt/nyanpass/review-backups/HP06/'+run.id;
 const stages=[],guards=[],touched=new Set();let token,measured=false,restored=false,performanceRun;
 const checked=async(role,cmd,input)=>{const r=await exec(hosts[role],cmd,input);if(r.code!==0){fs.writeFileSync(path.join(run.raw,'failure-'+role+'.json'),JSON.stringify(r,null,2));throw Error(role+' pre-refactor command failed')};return r};
 const probe=fs.readFileSync(path.join(__dirname,'rf07_ledger_probe.py'),'utf8');
 async function ledger(){const outcomes=await Promise.allSettled(['master','ingress','egress','target'].map(async role=>[role,JSON.parse((await checked(role,'python3 - '+role,probe)).stdout)]));return Object.fromEntries(outcomes.map(r=>{if(r.status!=='fulfilled')throw r.reason;return r.value}))}
 function continuity(a,b){assert.equal(a.master.owner_hash,b.master.owner_hash);assert.deepEqual(a.master.streams.map(s=>[s.group,s.stream_hash]),b.master.streams.map(s=>[s.group,s.stream_hash]));for(const role of ['ingress','egress','target']){assert.equal(a[role].entries.length,b[role].entries.length);for(const p of a[role].entries){const q=b[role].entries.find(x=>x.namespace_hash===p.namespace_hash);assert(q);for(const k of ['group','stream_hash','owner_hash','sidecar_sha256'])assert.equal(q[k],p[k]);assert(q.sequence>=p.sequence&&!q.pending&&!q.backlog);assert(b.master.streams.some(s=>s.group===q.group&&s.stream_hash===q.stream_hash&&s.through===q.sequence))}}}
 async function settled(){for(let i=0;i<30;i++){const l=await ledger();if(['ingress','egress','target'].every(role=>l[role].entries.every(e=>!e.pending&&!e.backlog&&l.master.streams.some(s=>s.group===e.group&&s.stream_hash===e.stream_hash&&s.through===e.sequence))))return l;await delay(500)}throw Error('Ledger did not settle')}
 async function ready(){const end=Date.now()+75000;while(Date.now()<end){let good=true;for(const id of [10,20,30]){try{const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');if(s.pending||s.plan_phase!=='applied'||s.desired_version!==s.applied_version||!s.diagnostics?.enabled)good=false}catch(e){good=false}}if(good)return;await delay(500)}throw Error('Original groups failed to converge')}
 const initial=await settled();run.write('ledger-before',{passed:true,rows:initial});
 function ownership(){run.write('ownership',{stages,guards,touched:[...touched],performance_run:performanceRun})}
 try{
  token=await login();await ready();
  for(const [role,destination,service]of [['egress','/usr/local/bin/nyanpass-node','nyanpass-node'],['ingress','/opt/nyanpass/node','nyanpass-node'],['target','/usr/local/bin/nyanpass-node','nyanpass-backup']]){
   // Only report a boolean; never print argv, environment, or credentials.
   const compat=await checked(role,'python3 - '+service,`import json,pathlib,subprocess,sys\npid=subprocess.check_output(['systemctl','show',sys.argv[1],'-p','MainPID','--value'],text=True).strip()\nargs=(pathlib.Path('/proc')/pid/'cmdline').read_bytes().split(b'\\0')[1:]\nallowed={'t','u','ws-port','tunnel-type','o','version','state-dir','trust-private-network','pool-size','quic-udp-mode','no-prewarm'}\nunknown=[v for v in args if v.startswith(b'-') and v.decode().split('=')[0].lstrip('-') not in allowed]\nassert not unknown\nprint(json.dumps({'legacy_cli_compatible':True}))\n`);assert(JSON.parse(compat.stdout).legacy_cli_compatible);
   await checked(role,`mkdir -p ${remote} ${backup} && chmod 700 ${remote} ${backup}`);
   await upload(hosts[role],path.join(root,binary),remote+'/node.next');await upload(hosts[role],path.join(__dirname,'switch_node.py'),remote+'/switch.py');
   const cfg={task:'HP06',role,destination,service,backup:backup+'/node',before_sha256:current,candidate_sha256:old};
   await checked(role,'python3 -',`import pathlib,hashlib,shutil,json\np=pathlib.Path('${destination}');assert not p.is_symlink();assert hashlib.sha256(p.read_bytes()).hexdigest()=='${current}'\nb=pathlib.Path('${backup}/node');assert not b.exists();shutil.copyfile(p,b);b.chmod(0o700)\np=pathlib.Path('${remote}/config.json');p.write_text(json.dumps(json.loads(${JSON.stringify(JSON.stringify(cfg))})));p.chmod(0o600)\n`);
   stages.push({role,destination,service,remote,backup});const unit='nyanpass-review-hp06-restore-'+crypto.randomBytes(6).toString('hex');guards.push({role,unit});ownership();
   await checked(role,`systemd-run --quiet --collect --unit=${unit} --on-active=1800s --timer-property=AccuracySec=1s --property=RuntimeMaxSec=90 /usr/bin/python3 ${remote}/switch.py ${remote}/config.json restore`);
  }
  for(const s of stages){touched.add(s.role);ownership();await checked(s.role,`python3 ${remote}/switch.py ${remote}/config.json candidate`);await ready();run.note({phase:'pre-refactor',deployed:s.role,sha256:old})}
  const l=await settled();continuity(initial,l);run.write('old-ready-ledger',{passed:true,rows:l});
  for(const mode of ['payload','billing']){
   run.local('old-'+mode,process.execPath,['scripts/tests/forwarding_review/'+(mode==='billing'?'verify_b01.js':'verify_udp_payload.js'),'after','RF00_ONCE',...(mode==='payload'?['fail-fast']:[])]);
   const file='docs/benchmarks/2026-10-27/forwarding-review/RF00_ONCE-after-'+mode+'.json',raw=read(file),report=mode==='billing'?raw:JSON.parse(raw.stdout);assert(report.passed);
   const copied=path.join(run.raw,'old-'+mode+'.json');fs.copyFileSync(path.join(root,file),copied);run.write('old-'+mode,{passed:true,raw:run.relative(copied),raw_sha256:sha(copied),cases:mode==='billing'?report.cases.length:report.results.length,user:report.user});run.note({phase:'pre-refactor',check:mode,passed:true});
  }
  run.local('one-udp-round',process.execPath,['scripts/tests/refactor/rf10_peak.js','current','tls_simple','udp-batch','1'],{timeout:1100000,env:{...process.env,UB_CURRENT_RELEASE:referenceRun,PRE_REFACTOR_MANIFEST:run.relative(path.join(run.evidence,'legacy-version.json'))}});
  performanceRun=read('docs/refactor/HP06/peak-pre-refactor'+(poolSize===1?'-pool1':'')+'-latest.json').run;ownership();const p=read(performanceRun+'/summary.json');assert(p.passed&&read(performanceRun+'/manifest.json').pre_refactor&&p.node_sha256===old&&p.samples===10&&p.repetitions===1);
  const end=await settled();continuity(initial,end);run.write('old-after-ledger',{passed:true,rows:end});measured=true;
 }catch(e){run.write('failure',{passed:false,error:e.message});throw e}
 finally{
  const errors=[];
  for(const s of stages.filter(s=>touched.has(s.role))){try{await checked(s.role,`python3 ${remote}/switch.py ${remote}/config.json restore`);run.note({phase:'restore-current',role:s.role,sha256:current})}catch(e){errors.push(s.role+' restore failed')}}
  if(token&&!errors.length)try{await ready();const after=await snapshotLab(),db=after.find(h=>h.role==='master').database;for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[k],base[k]);assert.equal(db.rules.length,8);assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);
   for(const h of after){const b=before.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);if(h.role!=='client'){assert(h.active&&h.sha256===(h.role==='master'?release.master_sha256:current));if(h.role==='master')assert.equal(h.pid,b.pid)}assert(!h.review_firewall_tables.length);assert(!h.running_review_units.some(u=>!guards.some(g=>u.includes(g.unit))));assert(h.journal_watermarks.every(j=>!j.pending_bytes&&!j.backlog_bytes))}
   assert.equal(nic.changes(network,await nic.capture()).length,0);for(const a of artifacts)assert.equal(sha(path.join(root,a.path)),a.sha256);for(const s of release.sources)assert.equal(sha(path.join(root,s.path)),s.sha256);const l=await settled();continuity(initial,l);run.write('restored-ledger',{passed:true,rows:l});run.write('runtime-audit',{passed:true,hosts:after,original_rules:8,master_unchanged:true,current_nodes_restored:true,canonical_artifacts_unchanged:true,config_schema_nic_unchanged:true});restored=true;
  }catch(e){errors.push('restored runtime audit failed: '+e.message)}
  if(restored||!touched.size){for(const g of guards)for(const suffix of ['.timer','.service'])await exec(hosts[g.role],'systemctl stop '+g.unit+suffix);try{run.write('guard-audit',{passed:true,rows:await auditGuards(guards)})}catch(e){errors.push(e.message)}}
  if(token)try{await request(token,'POST','/auth/logout')}catch(e){errors.push('logout failed')}
  run.write('cleanup',{cleaned:!errors.length,restored_current:restored,timers_left_for_failed_restore:!!errors.length,errors,database_restored:false,journal_restored:false});if(errors.length)throw Error(errors.join('; '));
 }
 assert(measured&&restored);run.write('summary',{passed:true,task:'HP06',substep:'RF00-pre-refactor-once',node_sha256:old,rf00_checkpoint:rf00.checkpoint_commit,master_sha256:release.master_sha256,master_fixed:true,current_node_restored_sha256:current,performance_run:performanceRun,reference_release:referenceRun,samples:10,repetitions:1,pool_size:poolSize,original_rules:8,ledger_continuous:true,canonical_artifacts_unchanged:true,full_pre_refactor_master_tested:false,scope:'RF00 frozen pre-refactor forwarding Node; current Master fixed, legacy negotiation; restore current after one round'});
 fs.writeFileSync(path.join(root,'docs/refactor/HP06/pre-refactor-once'+(poolSize===1?'-pool1':'')+'-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),restored_current:true});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
