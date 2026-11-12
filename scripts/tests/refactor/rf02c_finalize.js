const fs=require('fs'),path=require('path'),assert=require('assert/strict'),cp=require('child_process');
const {root,sha,snapshotLab,auditGuards}=require('./support');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
async function main(){
 const node=read('docs/refactor/RF02/latest.json').run,master=read('docs/refactor/RF02/master-latest.json').run;
 const n=read(node+'/summary.json'),m=read(master+'/summary.json');assert(n.passed&&n.substep==='RF02c'&&m.passed);
 const nr=read(node+'/release.json'),mr=read(master+'/release.json'),tests=[n.tests_run,m.tests_run];
 for(const p of tests)for(const s of read(p+'/manifest.json').sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Tested source changed');
 const before=read(node+'/runtime-audit.json').hosts,after=await snapshotLab();
 for(const h of after){const b=before.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);assert.equal(h.pid,b.pid);assert.equal(h.sha256,b.sha256);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);assert(h.journal_watermarks.every(j=>!j.pending_bytes&&!j.backlog_bytes))}
 const db=after.find(h=>h.role==='master').database,baseline=before.find(h=>h.role==='master').database;for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[k],baseline[k]);assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);
 assert.equal(after.find(h=>h.role==='master').sha256,m.master_sha256);for(const h of after.filter(h=>['ingress','egress','target'].includes(h.role)))assert.equal(h.sha256,n.node_sha256);
 for(const [p,expected]of [['release/bin/node_linux',n.node_sha256],['release/bin/master_linux',m.master_sha256],['release/bin/node.exe',nr.windows_node_sha256],['release/bin/master.exe',mr.windows_master_sha256],['release/dist/deploy_pkg.tar.gz',nr.package_sha256]])assert.equal(sha(path.join(root,p)),expected);
 const guards=[...read(node+'/ownership.json').guards,...read(master+'/ownership.json').guards],audit=await auditGuards(guards);assert.equal(guards.length,4);
 assert(read(node+'/cleanup.json').cleaned&&read(master+'/cleanup.json').cleaned);assert(read('docs/benchmarks/2026-10-27/forwarding-review/RF02-after-cleanup.json').removed);
 const payloadFile=read(node+'/deployed-payload.json').raw_result,payload=JSON.parse(read(payloadFile).stdout);assert(payload.passed);const packets=payload.results.reduce((sum,r)=>sum+r.results.length,0);assert.equal(packets,420);
 const toolchain={};for(const component of ['node','master']){const output=cp.execFileSync('go',['version','-m',path.join(root,'release/bin/'+component+'_linux')],{cwd:root,encoding:'utf8'});toolchain[component]=output.split(/\r?\n/).filter(l=>/go1\.|CGO_ENABLED|GOARCH|GOOS|vcs/.test(l)).map(l=>l.trim())}
 const final={passed:true,task:'RF02',whole_task_complete:true,substep:'RF02c',completed_at:new Date().toISOString(),node_sha256:n.node_sha256,master_sha256:m.master_sha256,node_release:node,master_release:master,tests,linux_top_level_tests:tests.reduce((sum,p)=>sum+read(p+'/summary.json').linux_top_level_tests,0),udp_packets:packets,tcp_halfclose_cases:read(node+'/deployed-halfclose.json').cases,billing_cases:read(node+'/deployed-billing.json').cases,master_billing_cases:read(master+'/deployed-billing.json').cases,original_rules:db.rules.length,diagnostic_states_visible:read(master+'/diagnostic-states.json').passed,cleanup_passed:true,restore_guards:audit,performance_claim:false,race_detector_executed:false,next:'RF03'};
 fs.writeFileSync(path.join(root,node,'final-audit.json'),JSON.stringify({passed:true,hosts:after,guards:audit,toolchain},null,2)+'\n');
 fs.writeFileSync(path.join(root,'docs/refactor/RF02/completion.json'),JSON.stringify(final,null,2)+'\n');
 console.log(JSON.stringify({RF02_complete:true,node_sha256:n.node_sha256,master_sha256:m.master_sha256,linux_top_level_tests:final.linux_top_level_tests,original_rules:db.rules.length,cleanup_passed:true}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
