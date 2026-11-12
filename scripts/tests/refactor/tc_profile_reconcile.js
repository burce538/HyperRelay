// Read-only reconciliation of completed CPU profiles; failed throughput stays failed.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha,createRun,snapshotLab}=require('./support'),nic=require('../forwarding_review/nic_health');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
async function main(){
 const parent='docs/refactor/HP06/2026-11-05T00-18-22-187Z-ec315e',child='docs/refactor/HP06/2026-11-05T00-18-34-316Z-c7d52a';
 const m=read(parent+'/manifest.json'),build=read(m.build_run+'/build.json'),profiles=read(child+'/profiles.json');
 assert(read(parent+'/cleanup.json').cleaned&&read(parent+'/guard-audit.json').passed&&read(child+'/cleanup.json').cleaned);
 assert(read(child+'/failure.json').completed===0&&read(child+'/failure.json').error.includes('7 !== 5'));
 assert(profiles.passed&&profiles.rows.length===2&&build.purpose==='tc-quic-tcp');
 for(const p of profiles.rows){assert(p.passed&&p.seconds===10);for(const f of p.files)assert.equal(sha(path.join(root,f.path)),f.sha256)}
 for(const s of m.sources)assert.equal(sha(path.join(root,s.path)),s.sha256);
 const after=await snapshotLab(),base=m.before.find(x=>x.role==='master').database,db=after.find(x=>x.role==='master').database;
 for(const k of ['rules_hash','groups_hash','schema_hash'])assert.equal(db[k],base[k]);assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);
 for(const h of after){const old=m.before.find(x=>x.role===h.role);assert.equal(h.boot_id,old.boot_id);assert(!h.running_review_units.length&&!h.review_firewall_tables.length);if(h.role!=='client'){assert(h.active);assert.equal(h.sha256,h.role==='master'?m.before.find(x=>x.role==='master').sha256:m.node_sha256);if(!['ingress','egress'].includes(h.role))assert.equal(h.pid,old.pid)}assert(h.journal_watermarks.every(x=>!x.pending_bytes&&!x.backlog_bytes))}
 assert.equal(nic.changes(m.network,await nic.capture()).length,0);
 const a=read(child+'/active.json'),raw=read(a.folder+'/client.stdout.json');assert(!raw.error);
 const run=createRun('HP06');run.write('runtime-audit',{passed:true,hosts:after,original_rules:8,nic_unchanged:true,production_restored:true});
 run.write('measurements',{rows:[{route:'quic',profiles,raw_file:a.folder+'/client.stdout.json',raw_sha256:sha(path.join(root,a.folder,'client.stdout.json')),throughput_accepted:false,reason:'pre/post cached rule instance changed 5 to7; not a stable-generation throughput result'}]});
 run.write('summary',{passed:true,diagnostic_only:true,parent,child,build_run:m.build_run,profile_seconds:10,samples:1,throughput_accepted:false,production_restored:true,scope:'Verify completed CPU attribution files and original-lab restoration only; original performance failure retained'});
 fs.writeFileSync(path.join(root,'docs/refactor/HP06/tc-quic-profile-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),production_restored:true,throughput_accepted:false});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
