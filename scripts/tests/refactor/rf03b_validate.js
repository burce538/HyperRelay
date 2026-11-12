// RF03b affected packages and a short same-binary helper benchmark in the lab.
const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,sha,createRun,linuxTests}=require('./support');
const median=a=>{const x=[...a].sort((a,b)=>a-b);return x[Math.floor(x.length/2)]};
async function main(){
 const run=createRun('RF03'),dirs=['internal/node/agent','pkg/forwarder','pkg/pool','pkg/tunnel','pkg/resource','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF03',substep:'RF03b',scope:'captured packet ownership, generation-safe recycling, metadata-inclusive byte reservations; full budget mapping remains RF03c',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,budget_charge_changed:true,sources});
 run.local('windows-pool-agent','go',['test','./pkg/pool','./internal/node/agent','-count=1','-timeout=60s']);
 run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF03|TestTCP|TestUDPSessionClose|TestUDPForwarderConcurrentClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
 run.local('windows-tunnel','go',['test','./pkg/tunnel','-run','^(TestRF03QUIC|TestQUICReceiveBudget|TestQUICDatagramConcurrentCloseAndDelivery|TestSecurity)','-count=1','-timeout=45s']);
 run.write('windows-tests',{passed:true,scope:['complete pool/Agent','affected forwarder admission/packet/close tests','QUIC ownership/budget/concurrent close and authorization'],full_forwarder_passed:false,known_platform_limits:'Prior Windows full forwarder clock/ICMP assumptions remain; full package executes on original Linux VM'});
 const tests=await linuxTests(run,['./pkg/pool','./pkg/forwarder','./pkg/tunnel','./internal/node/agent'],'^Test');
 const remote='/opt/nyanpass/review-tests/RF03/'+run.id,unit='nyanpass-review-rf03-bench-'+crypto.randomBytes(5).toString('hex');
 let result;try{result=await exec(hosts.ingress,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=90 ${remote}/_pkg_pool.test -test.run '^$' -test.bench '^BenchmarkRF03Packet$' -test.benchmem -test.benchtime=200ms -test.count=3 -test.timeout=75s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
 const raw=path.join(run.raw,'packet-benchmark.json');fs.writeFileSync(raw,JSON.stringify(result,null,2)+'\n');assert.equal(result.code,0,'Packet helper benchmark failed');
 const rows=[...(result.stdout||'').matchAll(/^(Benchmark\S+)\s+\d+\s+([\d.]+)\s+ns\/op.*?\s+(\d+)\s+B\/op\s+(\d+)\s+allocs\/op/gm)].map(m=>({name:m[1],ns_op:Number(m[2]),bytes_op:Number(m[3]),allocs_op:Number(m[4])}));assert.equal(rows.length,36,'Expected twelve short helper cases, three observations each');
 const cases=[...new Set(rows.map(r=>r.name))].map(name=>{const a=rows.filter(r=>r.name===name);return {name,median_ns_op:median(a.map(r=>r.ns_op)),median_bytes_op:median(a.map(r=>r.bytes_op)),median_allocs_op:median(a.map(r=>r.allocs_op))}});
 for(const r of cases){if(r.name.includes('udp_ticket'))assert.equal(r.median_allocs_op,0,'UDP ticket added steady-state per-packet heap allocations');if(r.name.includes('quic_ticket')){const old=cases.find(x=>x.name===r.name.replace('quic_ticket','quic_legacy'));assert(old&&r.median_allocs_op<=old.median_allocs_op,'QUIC ticket added steady-state payload allocations')}}
 const poolLog=JSON.parse(fs.readFileSync(path.join(run.raw,'_pkg_pool.test.json'))).stdout,meta=poolLog.match(/packet_metadata_bytes=(\d+) pooled_packet_bytes=(\d+)/);assert(meta);
 run.write('packet-benchmark',{passed:true,scope:'isolated helpers in one candidate binary, not end-to-end or whole-version peak performance',raw:run.relative(raw),raw_sha256:sha(raw),observations:rows,cases,packet_metadata_bytes:Number(meta[1]),pooled_packet_bytes:Number(meta[2]),udp_ticket_steady_state_allocations:0,quic_ticket_displayed_allocs_not_increased:true,allocation_reporting_note:"allocs/op is the integer displayed by benchmem; rare metadata pool misses and allocation bytes are reported separately"});
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,substep:'RF03b',whole_task_complete:false,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,packet_helper_cases:cases.length,performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf03-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF03b',passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),packet_helper_cases:cases.length,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
