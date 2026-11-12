const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF03'),dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF03',substep:'RF03c1',scope:'resource source map and shared process TCP work admission; pending/fairness/protocol aggregate boundaries remain open',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources});
 const priorFailures=['2026-11-02T10-51-39-742Z-46763c','2026-11-02T10-53-05-802Z-608534'].map(id=>path.join(root,'release/bin/refactor/RF03',id,'windows-resource-agent.log')).filter(p=>fs.existsSync(p));run.write('development-checks',{accepted_as_release_validation:false,logs:priorFailures.map(p=>({raw:run.relative(p),raw_sha256:sha(p)})),failure:'Windows TCP/UDP ephemeral allocation crossed different exclusion/TIME_WAIT ranges; fixture now samples independent bounded candidates and verifies both actual bindings; assertions unchanged'});
 run.local('windows-resource-agent','go',['test','./pkg/resource','./internal/node/agent','./cmd/node','-count=1','-timeout=45s']);
 run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF03|TestTCP|TestUDPSessionClose|TestUDPForwarderConcurrentClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
 run.local('windows-tunnel','go',['test','./pkg/tunnel','-run','^(TestRF03|TestSecurity|TestQUICReceiveBudget|TestQUICDatagramConcurrentCloseAndDelivery)','-count=1','-timeout=45s']);
 const cli=path.join(run.raw,'node-config.exe');run.local('build-cli','go',['build','-o',cli,'./cmd/node']);
 const values=['0','-1','invalid'],rows=[];
 for(const value of values){const r=cp.spawnSync(cli,['-t','fixture','-u','http://127.0.0.1:1','-process-tcp-limit',value],{cwd:run.raw,encoding:'utf8',windowsHide:true,timeout:10000});const raw=path.join(run.raw,'cli-'+rows.length+'.log');fs.writeFileSync(raw,(r.stdout||'')+(r.stderr||''));assert.equal(r.status,1);assert((r.stderr||'').includes('process-tcp-limit must be a positive integer'));rows.push({value,exit_code:r.status,raw:run.relative(raw),raw_sha256:sha(raw)})}
 run.write('cli-validation',{passed:true,binary_sha256:sha(cli),invalid_startup_cases:rows});
 run.write('windows-tests',{passed:true,scope:['complete resource/Agent and CLI compile','affected forwarding/admission/close checks','authorization and related QUIC checks'],full_forwarder_passed:false,known_platform_limits:'Prior Windows clock/ICMP assumptions; complete forwarder package runs on original Linux VM'});
 const tests=await linuxTests(run,['./pkg/resource','./pkg/forwarder','./pkg/tunnel','./internal/node/agent'],'^Test');
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,substep:'RF03c1',whole_task_complete:false,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,invalid_cli_cases:values.length,default_process_tcp_work_limit:16384,performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf03-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF03c1',passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
