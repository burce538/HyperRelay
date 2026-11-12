// Read-only reconciliation of the completed first run. Never rerun traffic to
// repair an orchestration-summary field. Preserve the failed parent evidence.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,sha,createRun,snapshotLab,auditGuards}=require('./support');
const {login,request}=require('../forwarding_review/api'),nic=require('../forwarding_review/nic_health');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
async function main(){
 const originalRun=process.argv[2],performanceRun=process.argv[3];for(const p of [originalRun,performanceRun])assert(/^docs\/refactor\/HP06\/[0-9TZ-]+-[0-9a-f]{6}$/.test(p));
 const manifest=read(originalRun+'/manifest.json'),failure=read(originalRun+'/failure.json'),cleanup=read(originalRun+'/cleanup.json');
 assert(manifest.purpose==='user-authorized-pre-refactor-once'&&failure.error.includes('p.pre_refactor'));
 assert(cleanup.cleaned&&cleanup.restored_current&&!cleanup.errors.length);
 for(const p of ['runtime-audit','guard-audit','restored-ledger'])assert(read(originalRun+'/'+p+'.json').passed);
 const perf=read(performanceRun+'/summary.json'),pm=read(performanceRun+'/manifest.json'),rows=read(performanceRun+'/progress.json').rows;
 assert(perf.passed&&perf.samples===10&&perf.repetitions===1&&rows.length===10&&pm.pre_refactor);
 assert.equal(pm.legacy_manifest,originalRun+'/legacy-version.json');assert.equal(perf.node_sha256,manifest.node_sha256);assert.equal(perf.master_sha256,manifest.master_fixed_sha256);
 assert(perf.scope.startsWith('One authorized pre-refactor Node UDP round'));
 assert(read(performanceRun+'/cleanup.json').cleaned&&read(performanceRun+'/runtime-audit.json').passed);
 for(const r of rows)assert.equal(sha(path.join(root,r.folder,'client.stdout.json')),r.raw_sha256);
 for(const a of [...manifest.artifacts,...manifest.sources])assert.equal(sha(path.join(root,a.path)),a.sha256);
 const run=createRun('HP06');run.write('manifest',{substep:'RF00-pre-refactor-reconcile',original_run:originalRun,performance_run:performanceRun,measurement_repeated:false,reason:'Parent expected summary.pre_refactor; first driver stored the flag in its manifest only. Scope, running SHA and ten raw samples already identify the legacy version.'});
 const current=await snapshotLab(),frozen=read(originalRun+'/runtime-audit.json').hosts,base=manifest.original.find(h=>h.role==='master').database;
 for(const h of current){const b=frozen.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client'){assert(h.active&&h.sha256===(h.role==='master'?manifest.master_fixed_sha256:manifest.current_sha256));assert.equal(h.pid,b.pid)}assert(h.journal_watermarks.every(j=>!j.pending_bytes&&!j.backlog_bytes))}
 const db=current.find(h=>h.role==='master').database;for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[k],base[k]);assert.equal(db.rules.length,8);assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);assert.equal(nic.changes(manifest.network,await nic.capture()).length,0);
 const probe=fs.readFileSync(path.join(__dirname,'rf07_ledger_probe.py'),'utf8'),outcomes=await Promise.allSettled(['master','ingress','egress','target'].map(async role=>{const r=await exec(hosts[role],'python3 - '+role,probe);assert.equal(r.code,0);return [role,JSON.parse(r.stdout)]}));
 const ledger=Object.fromEntries(outcomes.map(r=>{if(r.status!=='fulfilled')throw r.reason;return r.value})),initial=read(originalRun+'/ledger-before.json').rows;
 assert.equal(ledger.master.owner_hash,initial.master.owner_hash);assert.deepEqual(ledger.master.streams.map(s=>[s.group,s.stream_hash]),initial.master.streams.map(s=>[s.group,s.stream_hash]));
 for(const role of ['ingress','egress','target']){assert.equal(ledger[role].entries.length,initial[role].entries.length);for(const e of ledger[role].entries){const b=initial[role].entries.find(x=>x.namespace_hash===e.namespace_hash);assert(b);for(const k of ['group','stream_hash','owner_hash','sidecar_sha256'])assert.equal(e[k],b[k]);assert(e.sequence>=b.sequence&&!e.pending&&!e.backlog);assert(ledger.master.streams.some(s=>s.group===e.group&&s.stream_hash===e.stream_hash&&s.through===e.sequence))}}
 const token=await login(),resourceRows=[];try{for(const group of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+group+'/rule_status'),d=s.diagnostics;assert(d?.enabled&&!s.pending);for(const k of ['udp_buffer_bytes','udp_sessions','quic_receive_bytes'])assert.equal(d.buffers[k].used,0);for(const k of ['tcp_work','authorized_udp','provider_physical'])assert.equal(d.resources.work[k].used,0);for(const k of ['used','rule_entries','peer_entries'])assert.equal(d.resources.pending[k],0);resourceRows.push({group,resources:d.resources,buffers:d.buffers})}}finally{await request(token,'POST','/auth/logout')}
 for(const name of ['payload','billing']){const p=read(originalRun+'/old-'+name+'.json');assert(p.passed);assert.equal(sha(path.join(root,p.raw)),p.raw_sha256);run.write('old-'+name,p)}
 run.write('runtime-audit',{passed:true,hosts:current,original_rules:8,current_nodes_restored:true,master_unchanged:true,canonical_artifacts_unchanged:true,config_schema_nic_unchanged:true});run.write('restored-ledger',{passed:true,rows:ledger});run.write('resource-audit',{passed:true,rows:resourceRows});run.write('guard-audit',{passed:true,rows:await auditGuards(read(originalRun+'/ownership.json').guards)});
 run.write('cleanup',{cleaned:true,restored_current:true,database_restored:false,journal_restored:false,errors:[]});
 run.write('summary',{passed:true,task:'HP06',substep:'RF00-pre-refactor-once-reconciled',original_run:originalRun,orchestration_failure_preserved:true,reason:'Only absent summary legacy marker; manifest, hashes, scope and raw results validate the completed first measurement',node_sha256:manifest.node_sha256,rf00_checkpoint:manifest.rf00_checkpoint,master_sha256:manifest.master_fixed_sha256,master_fixed:true,current_node_restored_sha256:manifest.current_sha256,performance_run:performanceRun,reference_release:manifest.reference_release,samples:10,repetitions:1,performance_repeated:false,original_rules:8,ledger_continuous:true,full_pre_refactor_master_tested:false});
 fs.writeFileSync(path.join(root,'docs/refactor/HP06/pre-refactor-once-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),current_restored:true,performance_repeated:false});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
