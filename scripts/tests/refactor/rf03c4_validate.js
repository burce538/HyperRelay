const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF03'),dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum','third_party/quic-go/server.go']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF03',substep:'RF03c4',scope:'shared inbound TCP/QUIC transport owners and process/per-connection establishment admission, real Close and retained UDP workers; remaining outbound physical/active channel/memory boundaries stay open',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources});
 run.write('development-checks',{accepted_as_release_validation:false,note:'Initial directed Windows fixture attempted dialing the wildcard QUIC bind address, which Windows rejects before server admission; fixture now dials explicit loopback while preserving admission assertions. Directed resource/tunnel checks then passed.'});
 run.local('windows-resource-agent','go',['test','./pkg/resource','./internal/node/agent','./cmd/node','-count=1','-timeout=45s']);
 run.local('windows-tunnel','go',['test','./pkg/tunnel','-run','^(TestRF03|TestSecurity|TestAllFourProtocols|TestProtocolsSurviveEstablishmentTimeout|TestQUICReceiveBudget|TestQUICDatagramConcurrentCloseAndDelivery)','-count=1','-timeout=60s']);
 const cli=path.join(run.raw,'node-config.exe');run.local('build-cli','go',['build','-o',cli,'./cmd/node']);
 const rows=[];
 function cliCase(label,args,env,expected){
  const r=cp.spawnSync(cli,['-t','fixture','-u','http://127.0.0.1:1',...args],{cwd:run.raw,encoding:'utf8',windowsHide:true,timeout:10000,env:{...process.env,NYANPASS_INBOUND_TRANSPORT_LIMIT:'1024',NYANPASS_INBOUND_AUTH_LIMIT:'1024',...env}});
  const raw=path.join(run.raw,'cli-'+rows.length+'.log');fs.writeFileSync(raw,(r.stdout||'')+(r.stderr||''));assert.equal(r.status,1,label);assert((r.stderr||'').includes(expected),label);rows.push({label,exit_code:r.status,raw:run.relative(raw),raw_sha256:sha(raw)});
 }
 for(const [flag,env]of [['inbound-transport-limit','NYANPASS_INBOUND_TRANSPORT_LIMIT'],['inbound-auth-limit','NYANPASS_INBOUND_AUTH_LIMIT']]){
  for(const value of ['0','-1','invalid','9223372036854775808',''])cliCase(flag+'='+value,['-'+flag,value],{},flag+' must be a positive integer');
  cliCase(env+' invalid',[],{[env]:'0'},flag+' must be a positive integer');
  cliCase(flag+' overrides environment',['-'+flag,'3','-pool-size','0'],{[env]:'invalid'},'pool-size must be an integer from 1 to 16');
 }
 run.write('cli-validation',{passed:true,binary_sha256:sha(cli),cases:rows});
 run.write('windows-tests',{passed:true,scope:['complete resource/Agent and CLI compile','inbound admission, authorization, all four transports and establishment lifetime; retained UDP workers and QUIC constructor error'],full_forwarder_passed:false,known_platform_limits:'Prior Windows forwarder clock/ICMP assumptions unchanged; no affected forwarder production source in this step'});
 const tests=await linuxTests(run,['./pkg/resource','./pkg/tunnel','./internal/node/agent'],'^Test');
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,substep:'RF03c4',whole_task_complete:false,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,cli_cases:rows.length,default_inbound_limits:{transport_owners:1024,authorizing:1024,authorizing_per_connection:128},performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf03-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF03c4',passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
