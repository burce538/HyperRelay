const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict');
const {root,hosts,exec,sha,createRun}=require('./support'),nic=require('../forwarding_review/nic_health'),{login,request}=require('../forwarding_review/api');
async function main(){
 const run=createRun('RF00'),probe=fs.readFileSync(path.join(__dirname,'baseline_probe.py'),'utf8');let token;
 const readHosts=async()=>{const settled=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{const r=await exec(host,'python3 - '+role,probe);if(r.code!==0)throw Error(role+' read-only probe failed');return {host,...JSON.parse(r.stdout)}}));return settled.map((r,i)=>{if(r.status!=='fulfilled')throw Error(Object.keys(hosts)[i]+' unavailable; baseline incomplete');return r.value})};
 try{
  const commit=cp.execFileSync('git',['rev-parse','HEAD'],{cwd:root,encoding:'utf8'}).trim();
  const baseline=await readHosts(),network=await nic.capture();assert.equal(nic.changes(network,network).length,0);
  const artifacts=Object.fromEntries(['master_linux','master.exe','node_linux','node.exe'].map(n=>[n,sha(path.join(root,'release/bin',n))]));
  for(const h of baseline){assert(!h.running_review_units.length&&!h.review_firewall_tables.length,'Unexpected active test resources');if(h.role!=='client')assert(h.active&&h.sha256===artifacts[h.role==='master'?'master_linux':'node_linux'],'Running binary differs from local release')}
  const db=baseline.find(x=>x.role==='master').database;assert.equal(db.review_users+db.review_rules,0);assert.equal(db.pending_inbox,0);
  token=await login();const statuses=[];
  for(const id of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');statuses.push({group:id,desired:s.desired_version,applied:s.applied_version,pending:s.pending,diagnostics_enabled:s.diagnostics?.enabled,boot_id:s.diagnostics?.boot_id,udp_sessions:s.diagnostics?.udp_sessions,udp_buffer_bytes:s.diagnostics?.udp_buffer_bytes});assert(!s.pending&&s.desired_version===s.applied_version,'Rules not converged')}
  const contracts=[['stream-half-close','pkg/relay/stream_content_test.go'],['udp-content','pkg/forwarder/udp_payload_test.go'],['udp-age','pkg/forwarder/udp_packet_age_test.go'],['accounting','pkg/forwarder/billing_test.go'],['tunnel-cancellation','pkg/tunnel/datagram_send_cancel_test.go'],['shared-isolation','pkg/tunnel/shared_manager_test.go'],['authorization','pkg/tunnel/security_test.go'],['durable-ledger','internal/node/agent/traffic_journal_test.go']].map(([contract,p])=>{assert(fs.existsSync(path.join(root,p)));return {contract,path:p,sha256:sha(path.join(root,p)),test_names:[...fs.readFileSync(path.join(root,p),'utf8').matchAll(/^func (Test\w+)\(/gm)].map(m=>m[1])}});
  run.local('helper-tests',process.execPath,['--test',path.join(__dirname,'support.test.js')]);
  const after=await readHosts(),networkAfter=await nic.capture();assert.equal(nic.changes(network,networkAfter).length,0);
  for(const prev of baseline){const next=after.find(x=>x.role===prev.role);assert.equal(next.boot_id,prev.boot_id);assert.equal(next.sha256,prev.sha256);assert.equal(next.pid,prev.pid);assert(!next.running_review_units.length&&!next.review_firewall_tables.length)}
  const end=after.find(x=>x.role==='master').database;assert.equal(end.rules_hash,db.rules_hash);assert.equal(end.groups_hash,db.groups_hash);assert.equal(end.schema_hash,db.schema_hash);assert.equal(end.review_users+end.review_rules+end.pending_inbox,0);
  const source=cp.execFileSync('git',['ls-files','-z','--','cmd','internal','pkg','third_party','go.mod','go.sum'],{cwd:root,encoding:'utf8'}).split('\0').filter(Boolean).map(p=>({path:p,sha256:sha(path.join(root,p))}));
  run.write('baseline',{task:'RF00',checkpoint_commit:commit,run_id:run.id,read_only:true,artifacts,hosts:baseline,statuses,nic_profile:nic.profile(network),source,contracts,historical_evidence:[{path:'docs/L08_QUIC_CLOSE_RECOVERY_RESULTS.md',status:'recovery accepted; UDP4 performance unresolved',rerun:false},{path:'docs/M03_TCP_BUFFER_RESULTS.md',status:'historical scoped validation',rerun:false}],performance_baseline:{established:false,reason:'Original offered-input calibration unresolved; no peak claim or rerun'},deferred:['QUIC hot-MTU recovery','historical CPU-account discrepancy','old isolated UDP missing packet']});
  run.write('summary',{passed:true,task:'RF00',run_id:run.id,checkpoint_commit:commit,original_rules:db.rules.length,source_files:source.length,contracts:contracts.length,new_helper_tests:3,environment_unchanged:true,performance_baseline_established:false,next:'RF01',raw_directory:run.relative(run.raw)});
  fs.writeFileSync(path.join(root,'docs/refactor/RF00/latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');
  run.note({task:'RF00',passed:true,original_rules:db.rules.length,contracts:contracts.length,summary:run.relative(path.join(run.evidence,'summary.json'))});
 }catch(e){run.write('failure',{task:'RF00',passed:false,error:e.message});throw e}
 finally{if(token)await request(token,'POST','/auth/logout')}
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
