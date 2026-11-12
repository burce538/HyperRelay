const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF04');
 const dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum','third_party/quic-go/server.go']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF04',substep:'RF04a',scope:'StreamEngine extraction, listener adapter, synchronous admission/close join, unchanged policy/half-close/bidirectional payload accounting',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources});
 run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF04|TestTCP|TestRF03TCP|TestRF03PendingSharedTCPUDP)','-count=1','-timeout=45s']);
 run.local('windows-contracts','go',['test','./internal/node/agent','./pkg/resource','./pkg/relay','./pkg/pool','./pkg/lifecycle','-count=1','-timeout=60s']);
 run.write('windows-tests',{passed:true,scope:['focused forwarder TCP/new engine/shared admission','complete Agent/resource/relay/pool/lifecycle'],full_forwarder_passed:false,known_platform_limits:'Full affected forwarder executes on original Linux VM; existing Windows clock/ICMP limitations unchanged'});
 const tests=await linuxTests(run,['./pkg/forwarder','./internal/node/agent','./pkg/tunnel','./pkg/resource','./pkg/relay','./pkg/pool','./pkg/lifecycle'],'^Test');
 const cyclesRaw=tests.find(t=>t.package==='./internal/node/agent').raw;
 const cyclesResult=JSON.parse(fs.readFileSync(path.join(root,cyclesRaw)));
 const cycleMatch=cyclesResult.stdout.match(/RF03_FINAL_CYCLES (\{[^\r\n]*\})/);assert(cycleMatch,'Missing native cycle regression');
 const cycles=JSON.parse(cycleMatch[1]);
 for(const field of ['budgets_before','budgets_after'])for(const value of Object.values(cycles[field]))assert.equal(value,0);
 run.write('native-cycles',{passed:true,raw:cyclesRaw,raw_sha256:sha(path.join(root,cyclesRaw)),standalone_process:false,...cycles});
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,substep:'RF04a',whole_task_complete:false,awaits_deployed_verification:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,new_engine_tests:5,performance_claim:false,race_detector_executed:false,remaining:['RF04b PacketEngine extraction preserving complete datagrams and five-second queue expiry','RF04c sharded UDP session index preserving rule/listener generation isolation']});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf04-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF04a',passed:true,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
