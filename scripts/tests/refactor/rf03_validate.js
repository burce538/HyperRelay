// RF03a: preserve budgets, validate real ownership, then reuse the lab release.
const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF03'),dirs=['internal/node/agent','pkg/forwarder','pkg/resource','pkg/pool','pkg/limiter','pkg/tunnel','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF03',substep:'RF03a',scope:'shared admission lease foundation and actual TCP/UDP work ownership; packet/protocol budget migration remains pending',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources});
 const old=path.join(run.raw,'before-udp.go');fs.writeFileSync(old,cp.execFileSync('git',['show','HEAD:pkg/forwarder/udp.go'],{cwd:root}));
 const overlay=path.join(run.raw,'before-overlay.json');fs.writeFileSync(overlay,JSON.stringify({Replace:{[path.join(root,'pkg/forwarder/udp.go')]:old}}));
 const before=cp.spawnSync('go',['test','-overlay',overlay,'./pkg/forwarder','-run','^TestRF03PendingDialAndLateCloseRetainAdmission$','-count=1','-timeout=15s'],{cwd:root,encoding:'utf8',windowsHide:true,timeout:25000});
 const raw=path.join(run.raw,'before-ownership.log');fs.writeFileSync(raw,(before.stdout||'')+(before.stderr||''));
 const reproduced=before.status!==0&&(before.stdout||'').includes('canceled but unfinished dial returned its admission early');
 run.write('before-counterexample',{reproduced,exit_code:before.status,legacy_udp_overlay:true,original_udp_sha256:sha(old),raw:run.relative(raw),raw_sha256:sha(raw)});assert(reproduced,'Original UDP ownership counterexample not reproduced');
 run.local('windows-agent-resource','go',['test','./internal/node/agent','./pkg/resource','-count=1','-timeout=45s']);
 run.local('windows-forwarder-focused','go',['test','./pkg/forwarder','-run','^(TestRF03|TestTCP|TestUDPForwarderConcurrentClose|TestUDPSessionClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
 run.write('windows-tests',{passed:true,scope:['complete Agent/resource','affected admission and TCP/UDP close checks'],full_forwarder_passed:false,reason:'Known Windows clock/ICMP platform assumptions remain in unmodified tests; complete forwarder package runs on original Linux VM'});
 const tests=await linuxTests(run,['./pkg/resource','./pkg/forwarder','./internal/node/agent'],'^Test');
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during validation');
 run.write('summary',{passed:true,substep:'RF03a',whole_task_complete:false,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,old_counterexample_reproduced:true,performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf03-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF03a',passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
