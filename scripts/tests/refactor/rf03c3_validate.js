const fs=require('fs'),path=require('path'),cp=require('child_process'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,sha,createRun,linuxTests}=require('./support');
const median=a=>{const x=[...a].sort((a,b)=>a-b);return x[Math.floor(x.length/2)]};
async function main(){
 const run=createRun('RF03'),dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF03',substep:'RF03c3',scope:'shared per-user ingress UDP application packet bytes with stable captured budgets and actual Write/queue reclamation; remaining protocol/physical budgets and mapping stay open',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources});
 const prior=path.join(root,'release/bin/refactor/RF03/2026-11-02T11-53-05-049Z-d21fe8/windows-pool-agent.log');
 if(fs.existsSync(prior))run.write('development-checks',{accepted_as_release_validation:false,failure:'Existing partial-start rollback fixture selected a UDP ephemeral port unavailable to TCP on Windows; now verifies both actual bindings before holding only UDP; rollback assertion retained',raw:run.relative(prior),raw_sha256:sha(prior)});
 run.local('windows-pool-agent','go',['test','./pkg/pool','./internal/node/agent','./cmd/node','-count=1','-timeout=45s']);
 run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF03|TestTCP|TestUDPSessionClose|TestUDPForwarderConcurrentClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
 const cli=path.join(run.raw,'node-config.exe');run.local('build-cli','go',['build','-o',cli,'./cmd/node']);
 const rows=[];
 function cliCase(label,args,env,expected){
  const r=cp.spawnSync(cli,['-t','fixture','-u','http://127.0.0.1:1',...args],{cwd:run.raw,encoding:'utf8',windowsHide:true,timeout:10000,env:{...process.env,NYANPASS_USER_UDP_BUFFER_BYTES:'67108864',...env}});
  const raw=path.join(run.raw,'cli-'+rows.length+'.log');fs.writeFileSync(raw,(r.stdout||'')+(r.stderr||''));assert.equal(r.status,1,label);assert((r.stderr||'').includes(expected),label);rows.push({label,exit_code:r.status,raw:run.relative(raw),raw_sha256:sha(raw)});
 }
 for(const value of ['0','-1','invalid','9223372036854775808',''])cliCase('invalid bytes='+value,['-user-udp-buffer-bytes',value],{},'user-udp-buffer-bytes must be a positive integer');
 cliCase('invalid environment',[],{NYANPASS_USER_UDP_BUFFER_BYTES:'0'},'user-udp-buffer-bytes must be a positive integer');
 cliCase('flag overrides invalid environment',['-user-udp-buffer-bytes','123456','-pool-size','0'],{NYANPASS_USER_UDP_BUFFER_BYTES:'invalid'},'pool-size must be an integer from 1 to 16');
 run.write('cli-validation',{passed:true,binary_sha256:sha(cli),cases:rows});
 run.write('windows-tests',{passed:true,scope:['complete pool/Agent and CLI compile','affected forwarding/admission/packet ownership/close checks'],full_forwarder_passed:false,known_platform_limits:'Prior Windows clock/ICMP assumptions; complete forwarder package runs on original Linux VM'});
 const tests=await linuxTests(run,['./pkg/pool','./pkg/forwarder','./internal/node/agent'],'^Test');
 const remote='/opt/nyanpass/review-tests/RF03/'+run.id,unit='nyanpass-review-rf03-bench-'+crypto.randomBytes(5).toString('hex');
 let result;try{result=await exec(hosts.ingress,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=45 ${remote}/_pkg_forwarder.test -test.run '^$' -test.bench '^BenchmarkRF03UserUDPBuffer$' -test.benchmem -test.benchtime=200ms -test.count=3 -test.timeout=30s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
 const raw=path.join(run.raw,'user-buffer-benchmark.json');fs.writeFileSync(raw,JSON.stringify(result,null,2)+'\n');assert.equal(result.code,0,'User byte helper benchmark failed');
 const observations=[...(result.stdout||'').matchAll(/^(Benchmark\S+)\s+\d+\s+([\d.]+)\s+ns\/op.*?\s+(\d+)\s+B\/op\s+(\d+)\s+allocs\/op/gm)].map(m=>({name:m[1],ns_op:Number(m[2]),bytes_op:Number(m[3]),allocs_op:Number(m[4])}));assert.equal(observations.length,6);
 const cases=[...new Set(observations.map(r=>r.name))].map(name=>{const a=observations.filter(r=>r.name===name);return {name,median_ns_op:median(a.map(r=>r.ns_op)),median_bytes_op:median(a.map(r=>r.bytes_op)),median_allocs_op:median(a.map(r=>r.allocs_op))}});
 for(const r of cases)assert.equal(r.median_allocs_op,0,'User byte budget introduced steady-state per-packet allocation');
 run.write('user-buffer-benchmark',{passed:true,scope:'same-binary 1400-byte packet borrow/release helper, 2 vs 3 budgets; one byte touched, no forwarding/payload copy; not an end-to-end performance comparison',raw:run.relative(raw),raw_sha256:sha(raw),observations,cases,steady_state_displayed_allocs:0});
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,substep:'RF03c3',whole_task_complete:false,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,cli_cases:rows.length,default_user_udp_buffer_bytes:67108864,helper_cases:cases.length,performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf03-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF03c3',passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),helper_cases:cases.length,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
