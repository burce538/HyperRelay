// Reconcile existing evidence and read the original ledger. No traffic or deploy.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,sha,createRun,snapshotLab}=require('./support');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
async function main(){
 const task=process.argv[2]||'HP01';assert(['HP01','HP02'].includes(task));
 const count=task==='HP01'?128:249,next=task==='HP01'?'HP02':'HP03';
 const baselineRun=read('docs/refactor/HP00/latest.json').run,baseline=read(baselineRun+'/baseline.json');
 const releaseRun=read('docs/refactor/'+task+'/latest.json').run,release=read(releaseRun+'/summary.json'),versions=read(releaseRun+'/release.json');
 const qualityRun=read('docs/refactor/'+task+'/quality-latest.json').run,quality=read(qualityRun+'/summary.json'),measurement=read(qualityRun+'/measurement.json'),billing=read(qualityRun+'/billing.json');
 assert(release.passed&&release.substep===task&&quality.passed&&quality.release===releaseRun);
 const testsRun=release.tests_run,tests=read(testsRun+'/summary.json'),manifest=read(testsRun+'/manifest.json');
 assert(tests.passed&&tests.linux_top_level_tests===count&&tests.tests_reused===0);
 for(const s of manifest.sources)assert.equal(sha(path.join(root,s.path)),s.sha256,s.path);
 assert.deepEqual(versions.sources,manifest.sources);assert.equal(versions.node_sha256,release.node_sha256);assert.equal(quality.node_sha256,release.node_sha256);
 for(const [p,value]of [['release/bin/node_linux',versions.node_sha256],['release/bin/node.exe',versions.windows_node_sha256],['release/dist/deploy_pkg.tar.gz',versions.package_sha256]])assert.equal(sha(path.join(root,p)),value);
 for(const a of baseline.artifacts.filter(a=>a.path.includes('master')))assert.equal(sha(path.join(root,a.path)),a.sha256);
 assert(versions.embedded_node_matches);
 for(const name of ['guard-audit','active-admission-limits','runtime-audit'])assert(read(releaseRun+'/'+name+'.json').passed);
 const cleanup=read(releaseRun+'/cleanup.json');assert(cleanup.cleaned&&cleanup.accepted&&!cleanup.rollback_performed);
 for(const [name,count]of [['deployed-payload',12],['deployed-halfclose',12],['deployed-billing',8]]){const e=read(releaseRun+'/'+name+'.json');assert(e.passed&&e.cases===count);assert.equal(sha(path.join(root,e.raw_result||e.raw)),e.raw_result_sha256||e.raw_sha256)}
 assert.deepEqual(read(releaseRun+'/deployed-billing.json').user_bytes,{actual:1084172,expected:1084172});
 assert(read(qualityRun+'/cleanup.json').cleaned&&read(qualityRun+'/runtime-audit.json').passed);
 assert.equal(billing.rule,288000008);assert.equal(billing.user,576000016);assert(billing.exact);
 const dependencies=baseline.sources.filter(s=>/(^|\/)(go.mod|go.sum)$/.test(s.path));
 for(const s of dependencies)assert.equal(sha(path.join(root,s.path)),s.sha256,s.path+' pinned dependency changed');
 const run=createRun(task),source=fs.readFileSync(path.join(__dirname,'rf07_ledger_probe.py'),'utf8');
 const outcomes=await Promise.allSettled(['master','ingress','egress','target'].map(async role=>{const r=await exec(hosts[role],'python3 - '+role,source);assert.equal(r.code,0,role+' ledger probe failed');return [role,JSON.parse(r.stdout)]}));
 const ledger=Object.fromEntries(outcomes.map(r=>{if(r.status!=='fulfilled')throw r.reason;return r.value}));
 assert.equal(ledger.master.owner_hash,baseline.ledger.master.owner_hash);
 assert.equal(ledger.master.streams.length,baseline.ledger.master.streams.length);
 for(const role of ['ingress','egress','target']){
  const old=baseline.ledger[role].entries,current=ledger[role].entries;assert.equal(current.length,old.length);
  for(const e of current){const b=old.find(x=>x.group===e.group);assert(b);for(const k of ['namespace_hash','stream_hash','owner_hash','sidecar_sha256'])assert.equal(e[k],b[k]);assert(e.sequence>=b.sequence&&!e.pending&&!e.backlog);const m=ledger.master.streams.find(x=>x.group===e.group&&x.stream_hash===e.stream_hash);assert(m&&m.through===e.sequence)}
 }
 run.write('dependency-audit',{passed:true,baseline:baselineRun,files:dependencies});
 run.write('ledger-audit',{passed:true,baseline:baselineRun,ledger});
 const current=await snapshotLab(),frozen=read(qualityRun+'/runtime-audit.json').hosts;
 for(const h of current){const b=baseline.hosts.find(x=>x.role===h.role),q=frozen.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client'){assert(h.active);assert.equal(h.pid,q.pid);assert.equal(h.sha256,h.role==='master'?versions.master_sha256:versions.node_sha256)}}
 const db=current.find(x=>x.role==='master').database,old=baseline.hosts.find(x=>x.role==='master').database;
 for(const key of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[key],old[key]);assert.equal(db.rules.length,8);assert.equal(db.review_rules+db.review_users+db.pending_inbox,0);
 run.write('acceptance',{passed:true,sources_verified:new Set([...manifest.sources,...dependencies].map(s=>s.path)).size,sources_in_test_manifest:manifest.sources.length,canonical_artifacts_verified:5,embedded_package_verified_during_release:true,tests_reused:0,ledger_continuous:true,hosts:current});
 run.write('summary',{passed:true,task,whole_task_complete:true,whole_plan_complete:false,next,baseline_run:baselineRun,tests_run:testsRun,release_run:releaseRun,quality_run:qualityRun,node_sha256:versions.node_sha256,master_sha256:versions.master_sha256,linux_top_level_tests:count,udp_payload_packets:420,tcp_halfclose_cases:12,exact_billing_cases:8,quality:{sent:quality.sent,received:quality.received,loss:quality.loss,p99_ms:quality.p99_ms,fd_growth:measurement.last.fd-measurement.first.fd,pidfd_growth:measurement.last.pidfd-measurement.first.pidfd,cpu_seconds:quality.cpu_seconds,rule_bytes:billing.rule,user_bytes:billing.user},no_ab_tests:true,no_throughput_improvement_claim:true,windows_test_executables_run:false,race_detector_executed:false,scope:task==='HP01'?'HP01 stable rule billing handles only; not full repository, peak, capacity or soak acceptance':'HP02 known-worker I/O lifetime pins only; not full repository, peak, capacity or soak acceptance',limitations:task==='HP01'?['Producer.Add requires owner quiescence before Release; not a general concurrent-close interface','Existing private CountingConn counters retained','HP02-HP06 and remaining RF10 acceptance not completed']:['Borrowed I/O views require actual worker quiescence before release','Unknown provider/internal I/O and shared QUIC Datagram dispatch retain per-operation protection','HP03-HP06 and remaining RF10 acceptance not completed']});
 fs.writeFileSync(path.join(root,'docs/refactor',task,'final-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),next});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
