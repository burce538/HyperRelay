const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF04'),baseline=JSON.parse(fs.readFileSync(path.join(root,'release/bin/refactor/rf04b-baseline.json')));
 const plan=JSON.parse(fs.readFileSync(path.join(root,baseline.evidence,'benchmark-plan.json')));
 const knownFile='docs/refactor/RF04/2026-11-02T13-59-06-448Z-752924/known-quic-exit.json';
 const known=JSON.parse(fs.readFileSync(path.join(root,knownFile)));
 assert(known.baseline_failures>0&&known.candidate_failures>0&&known.gate_passed===false&&known.owner_stage==='RF05-POOL');
 const tlsFile='docs/refactor/RF04/2026-11-02T14-07-14-372Z-a8549c/known-tls-eof.json',tls=JSON.parse(fs.readFileSync(path.join(root,tlsFile)));
 assert(tls.binary_identical_to_prior_pass&&tls.gate_passed===false);
 const knownLimitations=[{issue:known.issue,gate_passed:false,evidence:knownFile,owner_stage:'RF05-POOL'},{issue:tls.issue,gate_passed:false,evidence:tlsFile,owner_stage:'RF05'}];
 const dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum','third_party/quic-go/server.go']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF04',substep:'RF04b',scope:'PacketEngine component: borrowed datagram/address copy, immutable return path, gated synchronous enqueue and actual local reclamation; unchanged TTL/policy/queue/billing. Full native exit/EOF gates remain RF05.',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources,benchmark_plan:baseline.evidence+'/benchmark-plan.json',known_limitations:knownLimitations,full_linux_agent_package_passed:false,linux_separately_failed_existing_gates:2});
 run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF04|TestRF03|TestTCP|TestUDPSession|TestUDPForwarderConcurrentClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
 run.local('windows-contracts','go',['test','./internal/node/agent','./pkg/resource','./pkg/relay','./pkg/pool','./pkg/lifecycle','-count=1','-timeout=60s']);
 run.write('windows-tests',{passed:true,scope:['new engines and related TCP/UDP admission/ownership/close','complete Agent/resource/relay/pool/lifecycle'],full_forwarder_passed:false,known_platform_limits:'Complete affected forwarder executes on original Linux VM; existing Windows clock/ICMP limitations unchanged'});
 const listed=run.local('agent-test-inventory','go',['test','./internal/node/agent','-list','^Test']).split(/\r?\n/).filter(n=>/^Test\w+$/.test(n));
 assert(listed.includes(known.failed_test));const agentTests=listed.filter(n=>n!==known.failed_test);assert.equal(agentTests.length,43);
 const tests=[];
 for(const pkg of ['./pkg/forwarder','./internal/node/agent'])tests.push(...await linuxTests(run,[pkg],pkg==='./internal/node/agent'?'^('+agentTests.join('|')+')$':'^Test'));
 run.write('linux-tests',{passed:true,rows:tests,full_agent_package_passed:false,separately_failed_test:known.failed_test,known_failure:knownFile});
 run.write('native-cycles',{passed:false,known_baseline_failure:true,evidence:knownFile,owner_stage:'RF05-POOL',timeout_unchanged:true,scope:'Previously attempted in complete Agent package and twice standalone, with unmodified RF04a baseline control; not counted as passed in this run'});
 run.write('native-transport-followup',{passed:false,evidence:tlsFile,owner_stage:'RF05',unchanged_binary:true,directed_rechecks_passed:true,full_package_passed:false});
 const forwarderRaw=tests.find(t=>t.package==='./pkg/forwarder').raw,forwarder=JSON.parse(fs.readFileSync(path.join(root,forwarderRaw)));
 const layout=forwarder.stdout.match(/RF03_FORWARDER_LAYOUT (\{[^\r\n]*\})/);assert(layout);
 run.write('engine-layout',{passed:true,raw:forwarderRaw,raw_sha256:sha(path.join(root,forwarderRaw)),...JSON.parse(layout[1]),full_process_rss_guarantee:false});
 const oldBinary=path.join(root,plan.baseline_binary),remote='/opt/nyanpass/review-tests/RF04/'+run.id;
 await upload(hosts.ingress,oldBinary,remote+'/baseline-forwarder.test');
 const chmod=await exec(hosts.ingress,'chmod +x '+remote+'/baseline-forwarder.test');assert.equal(chmod.code,0);
 const observations=[];
 for(const [index,version]of plan.order.entries()){
  const binary=version==='A'?'baseline-forwarder.test':'_pkg_forwarder.test',unit='nyanpass-review-rf04-queue-'+crypto.randomBytes(5).toString('hex');
  let result;try{result=await exec(hosts.ingress,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=30 ${remote}/${binary} -test.run '^$' -test.bench '^BenchmarkDiagnosticsUDPQueue$' -test.benchmem -test.benchtime=${plan.benchtime} -test.cpu=1 -test.count=1 -test.timeout=20s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
  const raw=path.join(run.raw,'queue-bench-'+index+'-'+version+'.json');fs.writeFileSync(raw,JSON.stringify(result,null,2)+'\n');assert.equal(result.code,0,'Queue benchmark failed');
  const rows=[...result.stdout.matchAll(/^BenchmarkDiagnosticsUDPQueue\/(off|on)(?:-\d+)?\s+\d+\s+([\d.]+)\s+ns\/op.*?\s+(\d+)\s+B\/op\s+(\d+)\s+allocs\/op/gm)].map(m=>({version,mode:m[1],ns_op:Number(m[2]),bytes_op:Number(m[3]),allocs_op:Number(m[4]),raw:run.relative(raw),raw_sha256:sha(raw)}));assert.equal(rows.length,2);observations.push(...rows);
 }
 const median=values=>[...values].sort((a,b)=>a-b)[1],comparisons=[];
 for(const mode of ['off','on']){
  const a=observations.filter(r=>r.version==='A'&&r.mode===mode),b=observations.filter(r=>r.version==='B'&&r.mode===mode);assert.equal(a.length,3);assert.equal(b.length,3);
  const ratio=median(b.map(r=>r.ns_op))/median(a.map(r=>r.ns_op));
  const passed=ratio<=plan.max_median_ns_ratio&&Math.max(...b.map(r=>r.allocs_op))<=Math.max(...a.map(r=>r.allocs_op))+plan.max_additional_allocs_op&&Math.max(...b.map(r=>r.bytes_op))<=Math.max(...a.map(r=>r.bytes_op))+plan.max_additional_bytes_op;
  comparisons.push({mode,a_median_ns:median(a.map(r=>r.ns_op)),b_median_ns:median(b.map(r=>r.ns_op)),median_ratio:ratio,passed});
 }
 run.write('queue-benchmark',{passed:comparisons.every(r=>r.passed),plan:baseline.evidence+'/benchmark-plan.json',baseline_binary_sha256:sha(oldBinary),candidate_binary_sha256:tests.find(t=>t.package==='./pkg/forwarder').binary_sha256,comparisons,observations,whole_chain_performance_claim:false,scope:'One CPU Go setting, original VM1; production-equivalent borrowed input/copy/enqueue/dequeue helper. Excludes network I/O, concurrent contention, session creation and payload delivery'});
 assert(comparisons.every(r=>r.passed),'Queue helper exceeded predeclared overhead/allocation gate');
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,acceptance_scope:'RF04b packet component; separately failed existing RF05 native physical exit and clean EOF gates remain failed',substep:'RF04b',whole_task_complete:false,awaits_deployed_verification:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),linux_separately_failed_existing_gates:2,full_linux_agent_package_passed:false,known_limitations:knownLimitations,windows_tests_passed:true,new_packet_engine_tests:7,queue_helper_gate_passed:true,performance_claim:false,race_detector_executed:false,remaining:['RF04c sharded UDP session index preserving rule/listener generation isolation','RF05-POOL remote QUIC owner five-second exit gate (baseline-controlled failure)','RF05 native TLS complete payload with intermittent closed-pipe instead of clean EOF']});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf04-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF04b',passed:true,evidence:run.relative(run.evidence),queue:comparisons});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
