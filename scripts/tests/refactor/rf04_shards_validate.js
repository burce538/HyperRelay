const fs=require('fs'),path=require('path'),assert=require('assert/strict'),crypto=require('crypto');
const {root,hosts,exec,upload,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF04'),baseline=JSON.parse(fs.readFileSync(path.join(root,'release/bin/refactor/rf04c-baseline.json'))),plan=JSON.parse(fs.readFileSync(path.join(root,baseline.evidence,'benchmark-plan.json')));
 const prior=JSON.parse(fs.readFileSync(path.join(root,'docs/refactor/RF04/2026-11-02T14-12-38-143Z-fbaa1f/summary.json'))),known=prior.known_limitations;
 assert.equal(known.length,2);assert(known.every(k=>k.gate_passed===false));
 const previousSources=JSON.parse(fs.readFileSync(path.join(root,'docs/refactor/RF04/2026-11-02T14-12-38-143Z-fbaa1f/release.json'))).sources;
 const preserved=previousSources.filter(s=>!s.path.startsWith('pkg/forwarder/'));
 for(const s of preserved)assert.equal(sha(path.join(root,s.path)),s.sha256,'Carried RF05 evidence needs review: '+s.path);
 run.write('carried-gates',{passed:false,known_limitations:known,retested:false,non_forwarder_source_hashes_unchanged:true,source_count:preserved.length,trigger_frequency_comparison_performed:false});
 const dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum','third_party/quic-go/server.go']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF04',substep:'RF04',final_phase:'RF04c',scope:'RF04 stage component acceptance: StreamEngine/PacketEngine, 32 per-engine session shards, single placeholder, rule-wide limits, immutable listener identity and late-generation isolation; RF05 native exit/EOF gates not passed',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources,known_limitations:known,full_linux_agent_package_passed:false,linux_separately_failed_existing_gates:2,benchmark_plan:baseline.evidence+'/benchmark-plan.json'});
 const names=run.local('agent-test-inventory','go',['test','./internal/node/agent','-list','^Test']).split(/\r?\n/).filter(n=>/^Test\w+$/.test(n));assert(names.includes('TestRF03FinalNativeAndBudgetCycles'));
 const selected=names.filter(n=>n!=='TestRF03FinalNativeAndBudgetCycles');assert.equal(selected.length,43);const agentFilter='^('+selected.join('|')+')$';
 run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF04|TestRF03|TestTCP|TestUDPSession|TestUDPForwarderConcurrentClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
 run.local('windows-agent','go',['test','./internal/node/agent','-run',agentFilter,'-count=1','-timeout=45s']);
 run.local('windows-ownership','go',['test','./pkg/resource','./pkg/pool','./pkg/relay','./pkg/lifecycle','-count=1','-timeout=45s']);
 run.write('windows-tests',{passed:true,scope:['affected forwarder','43 Agent tests excluding separately failed RF05 remote-physical-exit test','resource/pool/relay/lifecycle'],full_agent_package_passed:false,full_forwarder_passed:false,known_platform_limits:'Complete forwarder runs on original Linux VM; previous Windows clock/ICMP limits and RF05 native gate limitations retained'});
 const tests=[...await linuxTests(run,['./pkg/forwarder'],'^Test'),...await linuxTests(run,['./internal/node/agent'],agentFilter)];
 run.write('linux-tests',{passed:true,rows:tests,full_agent_package_passed:false,known_limitations_carried_not_retested:known});
 const fwdRaw=tests[0].raw,result=JSON.parse(fs.readFileSync(path.join(root,fwdRaw))),layout=result.stdout.match(/RF03_FORWARDER_LAYOUT (\{[^\r\n]*\})/),shard=result.stdout.match(/RF04_SHARD_LAYOUT table=(\d+) shard=(\d+) key=(\d+) engine=(\d+) shards=(\d+)/);assert(layout&&shard);
 run.write('engine-layout',{passed:true,raw:fwdRaw,raw_sha256:sha(path.join(root,fwdRaw)),...JSON.parse(layout[1]),session_table_bytes:Number(shard[1]),session_shard_bytes:Number(shard[2]),client_key_bytes:Number(shard[3]),engine_bytes:Number(shard[4]),shards:Number(shard[5]),full_process_rss_guarantee:false});
 const oldBinary=path.join(root,plan.baseline_binary);assert.equal(sha(oldBinary),plan.baseline_binary_sha256);
 const remote='/opt/nyanpass/review-tests/RF04/'+run.id;await upload(hosts.ingress,oldBinary,remote+'/baseline-forwarder.test');assert.equal((await exec(hosts.ingress,'chmod +x '+remote+'/baseline-forwarder.test')).code,0);
 const observations=[];
 for(const[index,version]of plan.order.entries()){
  const binary=version==='A'?'baseline-forwarder.test':'_pkg_forwarder.test',unit='nyanpass-review-rf04-shards-'+crypto.randomBytes(5).toString('hex');let r;
  try{r=await exec(hosts.ingress,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=60 ${remote}/${binary} -test.run '^$' -test.bench '^(BenchmarkDiagnosticsUDPQueue|BenchmarkRF04SessionLookup)$' -test.benchmem -test.benchtime=${plan.benchtime} -test.cpu=1,4 -test.count=1 -test.timeout=50s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
  const raw=path.join(run.raw,'benchmark-'+index+'-'+version+'.json');fs.writeFileSync(raw,JSON.stringify(r,null,2)+'\n');assert.equal(r.code,0);
  const rows=[...r.stdout.matchAll(/^(Benchmark(?:DiagnosticsUDPQueue|RF04SessionLookup)\/(?:off|on|one-source|many-sources))(?:-(\d+))?\s+\d+\s+([\d.]+)\s+ns\/op.*?\s+(\d+)\s+B\/op\s+(\d+)\s+allocs\/op/gm)].map(m=>({version,name:m[1],cpu:Number(m[2]||1),ns_op:Number(m[3]),bytes_op:Number(m[4]),allocs_op:Number(m[5]),raw:run.relative(raw),raw_sha256:sha(raw)}));assert.equal(rows.length,8);observations.push(...rows);
 }
 const median=a=>[...a].sort((a,b)=>a-b)[1],comparisons=[];
 for(const key of [...new Set(observations.map(r=>r.name+'@'+r.cpu))]){
  const a=observations.filter(r=>r.version==='A'&&r.name+'@'+r.cpu===key),b=observations.filter(r=>r.version==='B'&&r.name+'@'+r.cpu===key);assert.equal(a.length,3);assert.equal(b.length,3);
  const am=median(a.map(r=>r.ns_op)),bm=median(b.map(r=>r.ns_op));let costGate=true,gate='record only (single-source parallel contention)';
  if(a[0].name.includes('Diagnostics')){costGate=bm/am<=plan.max_queue_median_ratio;gate='queue ratio <= '+plan.max_queue_median_ratio}
  else if(a[0].cpu===1){costGate=bm-am<=plan.max_single_cpu_lookup_added_ns;gate='single CPU added ns <= '+plan.max_single_cpu_lookup_added_ns}
  else if(a[0].name.endsWith('many-sources')){costGate=bm/am<=plan.max_parallel_many_source_median_ratio;gate='parallel many-source ratio <= '+plan.max_parallel_many_source_median_ratio}
  const allocationGate=Math.max(...b.map(r=>r.bytes_op))<=Math.max(...a.map(r=>r.bytes_op))+plan.max_additional_bytes_op&&Math.max(...b.map(r=>r.allocs_op))<=Math.max(...a.map(r=>r.allocs_op))+plan.max_additional_allocs_op;
  comparisons.push({case:key,a_median_ns:am,b_median_ns:bm,median_ratio:bm/am,added_ns:bm-am,gate,passed:costGate&&allocationGate});
 }
 run.write('benchmarks',{passed:comparisons.every(r=>r.passed),plan:baseline.evidence+'/benchmark-plan.json',baseline_binary_sha256:sha(oldBinary),candidate_binary_sha256:tests[0].binary_sha256,comparisons,observations,whole_chain_performance_claim:false,scope:'Original VM1 bounded helper measurements; no claim for network throughput, end-to-end latency, peak, capacity or long-soak'});
 assert(comparisons.every(r=>r.passed),'Declared helper cost/allocation gate not met');
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during validation');
 run.write('summary',{passed:true,task:'RF04',final_phase:'RF04c',stage_component_checks_passed:true,whole_task_complete:false,awaits_deployed_verification:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),new_shard_tests:8,windows_tests_passed:true,known_limitations:known,full_linux_agent_package_passed:false,known_native_gates_retested:false,performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf04-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({phase:'RF04c',passed:true,evidence:run.relative(run.evidence),comparisons});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
