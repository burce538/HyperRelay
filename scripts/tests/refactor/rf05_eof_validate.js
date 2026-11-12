const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,sha,createRun,linuxTests}=require('./support');
async function nativeTests(run,filter,expectedSuccess){
 const binary=path.join(run.raw,'smux.test'),remote='/opt/nyanpass/review-tests/RF05/'+run.id,unit='nyanpass-review-rf05-smux-'+crypto.randomBytes(5).toString('hex');
 run.local('build-linux-smux','go',['test','-c','-o',binary,'github.com/xtaci/smux'],{env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}});
 assert.equal((await exec(hosts.ingress,'mkdir -p '+remote)).code,0);await upload(hosts.ingress,binary,remote+'/smux.test');
 let result;try{result=await exec(hosts.ingress,`chmod +x ${remote}/smux.test && systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=120 ${remote}/smux.test -test.v -test.run '${filter}' -test.count=1 -test.timeout=100s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
 const raw=path.join(run.raw,'smux-result.json');fs.writeFileSync(raw,JSON.stringify(result,null,2)+'\n');
 const row={passed:result.code===0,code:result.code,tests_passed:(result.stdout.match(/^--- PASS:/gm)||[]).length,tests_failed:(result.stdout.match(/^--- FAIL:/gm)||[]).length,raw:run.relative(raw),raw_sha256:sha(raw),binary_sha256:sha(binary)};
 run.write('smux-tests',row);run.note(row);assert.equal(row.passed,expectedSuccess,'Native smux outcome differs from expectation');return row;
}
async function main(){
 const mode=process.argv[2];assert(['baseline','final'].includes(mode));const run=createRun('RF05');
 if(mode==='baseline'){
  run.write('manifest',{task:'RF05',substep:'RF05a1-baseline',scope:'Controlled simultaneous FIN/cleanup reader wake on unchanged smux production source',smux_stream_sha256:sha(path.join(root,'third_party/smux/stream.go')),windows_test_executables_run:false});
  const row=await nativeTests(run,'^TestRF05',false);assert(row.tests_failed>=1);
  run.write('summary',{baseline_failure_reproduced:true,component:'smux graceful FIN/cleanup wake',gate_passed:false,windows_test_executables_run:false});
  fs.writeFileSync(path.join(root,'release/bin/refactor/rf05-eof-baseline.json'),JSON.stringify({evidence:run.relative(run.evidence)},null,2)+'\n');
  run.note({baseline_failure_reproduced:true,evidence:run.relative(run.evidence)});return;
 }
 const baseline=JSON.parse(fs.readFileSync(path.join(root,'release/bin/refactor/rf05-eof-baseline.json')));
 assert(JSON.parse(fs.readFileSync(path.join(root,baseline.evidence,'summary.json'))).baseline_failure_reproduced);
 const dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics','third_party/smux'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum','third_party/quic-go/server.go']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 const previous=JSON.parse(fs.readFileSync(path.join(root,'docs/refactor/RF04/2026-11-03T00-53-54-881Z-899d67/summary.json')));
 const remaining=previous.known_limitations.filter(k=>k.issue.includes('QUIC'));assert.equal(remaining.length,1);
 const resolved=previous.known_limitations.filter(k=>k.issue.includes('TLS')).map(k=>({...k,gate_passed:true,baseline_failure:baseline.evidence,validation:run.relative(run.evidence)}));assert.equal(resolved.length,1);
 run.write('manifest',{task:'RF05',substep:'RF05a1',scope:'smux graceful FIN/cleanup reader wake; preserve payload, bare abort/protocol/socket/deadline errors and shared physical session; QUIC physical-exit gate remains pending',verify_billing:true,forwarding_engine_changed:false,diagnostics_extended:false,sources,known_limitations:remaining,resolved_gates:resolved,full_linux_agent_package_passed:false,linux_separately_failed_existing_gates:1,windows_test_executables_run:false,windows_checks_passed:true});
 run.local('windows-compile-tunnel','go',['test','-c','-o',path.join(run.raw,'tunnel-compile.exe'),'./pkg/tunnel']);
 run.local('windows-static-vet','go',['vet','./pkg/tunnel','./pkg/forwarder','./pkg/relay','github.com/xtaci/smux']);
 run.write('windows-checks',{passed:true,test_executables_run:false,network_tests_run:false,scope:['cross-compilation prepares Linux executables','Windows tunnel test binary compile only','static go vet for affected packages/local smux']});
 const native=await nativeTests(run,'^(TestRF05|TestHalfClose|TestStreamWaitRead|TestWriteTo|TestReadDeadline$|TestWriteDeadline$|TestReadStreamAfterSessionClose$|TestWriteAfterClose$|TestWriteStreamAfterConnectionClose$|TestConcurrentClose$|TestStreamDoubleClose$|TestOpenStreamContext|TestCanceledQueuedWrite)',true);
 const names=fs.readdirSync(path.join(root,'internal/node/agent')).filter(n=>n.endsWith('_test.go')).flatMap(n=>[...fs.readFileSync(path.join(root,'internal/node/agent',n),'utf8').matchAll(/^func (Test\w+)\(/gm)].map(m=>m[1]));
 const selected=names.filter(n=>n!=='TestRF03FinalNativeAndBudgetCycles');assert.equal(selected.length,43);
 const tests=[];
 for(const pkg of ['./pkg/tunnel','./pkg/forwarder','./pkg/relay','./internal/node/agent'])tests.push(...await linuxTests(run,[pkg],pkg==='./internal/node/agent'?'^('+selected.join('|')+')$':'^Test'));
 run.write('linux-tests',{passed:true,rows:tests,native_smux:native,full_agent_package_passed:false,remaining_known_limitations:remaining});
 const remote='/opt/nyanpass/review-tests/RF05/'+run.id,unit='nyanpass-review-rf05-eof-repeat-'+crypto.randomBytes(5).toString('hex');let repeat;
 try{repeat=await exec(hosts.ingress,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=90 ${remote}/_pkg_tunnel.test -test.v -test.run '^(TestTunnelTCPResponseAfterEOF|TestRF05TLSCleanEOFCyclesKeepSharedPhysicalSession)$' -test.count=10 -test.timeout=80s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
 const raw=path.join(run.raw,'eof-repeat.json');fs.writeFileSync(raw,JSON.stringify(repeat,null,2)+'\n');const passed=(repeat.stdout.match(/^--- PASS:/gm)||[]).length;
 run.write('eof-repeat',{passed:repeat.code===0,code:repeat.code,top_level_tests_passed:passed,invocations_each:10,original_four_protocol_halfclose_cases:40,tls_cycles:1000,response_bytes_per_cycle:65536,healthy_sibling_and_same_physical_session_required:true,raw:run.relative(raw),raw_sha256:sha(raw)});assert.equal(repeat.code,0);assert.equal(passed,20);
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,task:'RF05',substep:'RF05a1',whole_task_complete:false,awaits_deployed_verification:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),native_smux_tests:native.tests_passed,repeated_top_level_tests:passed,tls_cycles:1000,windows_test_executables_run:false,windows_checks_passed:true,known_limitations:remaining,resolved_gates:resolved,performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf05-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF05a1',passed:true,evidence:run.relative(run.evidence),linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),native_smux_tests:native.tests_passed,repeated_top_level_tests:passed});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
