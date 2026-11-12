const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF03'),dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF03',substep:'RF03c2',scope:'shared process/rule business pending and selected route/authenticated-peer pending; retain slots through actual failed/late disposal; fairness/physical/unauthorized budgets remain open',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources});
 run.local('windows-resource-agent','go',['test','./pkg/resource','./internal/node/agent','./cmd/node','-count=1','-timeout=45s']);
 run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF03|TestTCP|TestUDPSessionClose|TestUDPForwarderConcurrentClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
 run.local('windows-tunnel','go',['test','./pkg/tunnel','-run','^(TestRF03|TestSecurity|TestQUICReceiveBudget|TestQUICDatagramConcurrentCloseAndDelivery)','-count=1','-timeout=45s']);
 const cli=path.join(run.raw,'node-config.exe');run.local('build-cli','go',['build','-o',cli,'./cmd/node']);
 const rows=[];
 function cliCase(label,args,env,expected){
  const r=cp.spawnSync(cli,['-t','fixture','-u','http://127.0.0.1:1',...args],{cwd:run.raw,encoding:'utf8',windowsHide:true,timeout:10000,env:{...process.env,NYANPASS_PROCESS_PENDING_LIMIT:'1024',NYANPASS_PEER_PENDING_LIMIT:'128',...env}});
  const raw=path.join(run.raw,'cli-'+rows.length+'.log');fs.writeFileSync(raw,(r.stdout||'')+(r.stderr||''));assert.equal(r.status,1,label);assert((r.stderr||'').includes(expected),label);rows.push({label,exit_code:r.status,raw:run.relative(raw),raw_sha256:sha(raw)});
 }
 for(const [flag,env]of [['process-pending-limit','NYANPASS_PROCESS_PENDING_LIMIT'],['peer-pending-limit','NYANPASS_PEER_PENDING_LIMIT']]){
  for(const value of ['0','-1','invalid'])cliCase(flag+'='+value,['-'+flag,value],{},flag+' must be a positive integer');
  cliCase(env+' invalid',[],{[env]:'0'},flag+' must be a positive integer');
  cliCase(flag+' overrides invalid environment',['-'+flag,'3','-pool-size','0'],{[env]:'invalid'},'pool-size must be an integer from 1 to 16');
 }
 run.write('cli-validation',{passed:true,binary_sha256:sha(cli),cases:rows});
 run.write('windows-tests',{passed:true,scope:['complete resource/Agent and CLI compile','affected forwarding/admission/close checks','authorization and related QUIC checks'],full_forwarder_passed:false,known_platform_limits:'Prior Windows clock/ICMP assumptions; complete forwarder package runs on original Linux VM'});
 const tests=await linuxTests(run,['./pkg/resource','./pkg/forwarder','./pkg/tunnel','./internal/node/agent'],'^Test');
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,substep:'RF03c2',whole_task_complete:false,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,cli_cases:rows.length,default_pending_limits:{process:1024,peer:128,rule:128},performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf03-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF03c2',passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
