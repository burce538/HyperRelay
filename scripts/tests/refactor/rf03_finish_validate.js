const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict');
const {root,hosts,exec,sha,createRun,linuxTests}=require('./support');
const crypto=require('crypto');
async function main(){
 const phase=process.argv[2];assert(['RF03c5a','RF03c5b','RF03c6'].includes(phase));
 const run=createRun('RF03'),dirs=['cmd/node','internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics'];
 const native=phase==='RF03c6'?['third_party/smux/mux.go','third_party/smux/session.go','third_party/smux/stream.go','third_party/smux/alloc.go','third_party/quic-go/interface.go','third_party/quic-go/internal/protocol/params.go','third_party/quic-go/datagram_queue.go','third_party/quic-go/frame_sorter.go']:[];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum','third_party/quic-go/server.go',...native]).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF03',substep:phase==='RF03c6'?'RF03':phase,final_phase:phase,scope:phase==='RF03c5a'?'shared authorized UDP work and actual I/O reclamation':phase==='RF03c5b'?'bounded outbound pool slot reservations across process and endpoints':'RF03 forwarding listener protection, final regression, memory mapping and multi-resource recycling; explicit RF05/RF07/RF08 handoff gates',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,sources});
 run.local('windows-resource-agent','go',['test','./pkg/resource','./internal/node/agent','./cmd/node','-count=1','-timeout=45s']);
 run.local('windows-tunnel','go',['test','./pkg/tunnel','-run','^(TestRF03|TestSecurity|TestAllFourProtocols|TestProtocolsSurviveEstablishmentTimeout|TestQUICReceiveBudget|TestQUICDatagramConcurrentCloseAndDelivery)','-count=1','-timeout=60s']);
 if(phase==='RF03c6'){
  run.local('windows-forwarder','go',['test','./pkg/forwarder','-run','^(TestRF03|TestTCP|TestUDPSessionClose|TestUDPForwarderConcurrentClose|TestUDPAdmission|TestUDPQueue|TestUDPResource)','-count=1','-timeout=45s']);
  run.local('windows-ownership','go',['test','./pkg/pool','./pkg/relay','./pkg/lifecycle','-count=1','-timeout=45s']);
 }
 const cli=path.join(run.raw,'node-config.exe');run.local('build-cli','go',['build','-o',cli,'./cmd/node']);
 const rows=[];
 function cliCase(label,args,env,expected){
  const r=cp.spawnSync(cli,['-t','fixture','-u','http://127.0.0.1:1',...args],{cwd:run.raw,encoding:'utf8',windowsHide:true,timeout:10000,env:{...process.env,NYANPASS_PROCESS_TCP_LIMIT:'16384',NYANPASS_PROCESS_PENDING_LIMIT:'1024',NYANPASS_PEER_PENDING_LIMIT:'128',NYANPASS_USER_UDP_BUFFER_BYTES:'67108864',NYANPASS_LISTENER_LIMIT:'1024',NYANPASS_INBOUND_TRANSPORT_LIMIT:'1024',NYANPASS_INBOUND_AUTH_LIMIT:'1024',NYANPASS_AUTHORIZED_UDP_LIMIT:'4096',NYANPASS_OUTBOUND_SLOT_LIMIT:'1024',NYANPASS_PEER_OUTBOUND_SLOT_LIMIT:'64',...env}});
  const raw=path.join(run.raw,'cli-'+rows.length+'.log');fs.writeFileSync(raw,(r.stdout||'')+(r.stderr||''));assert.equal(r.status,1,label);assert((r.stderr||'').includes(expected),label);rows.push({label,exit_code:r.status,raw:run.relative(raw),raw_sha256:sha(raw)});
 }
 const flags=phase==='RF03c5a'?[['authorized-udp-limit','NYANPASS_AUTHORIZED_UDP_LIMIT']]:phase==='RF03c5b'?[['outbound-slot-limit','NYANPASS_OUTBOUND_SLOT_LIMIT'],['peer-outbound-slot-limit','NYANPASS_PEER_OUTBOUND_SLOT_LIMIT']]:[['process-tcp-limit','NYANPASS_PROCESS_TCP_LIMIT'],['process-pending-limit','NYANPASS_PROCESS_PENDING_LIMIT'],['peer-pending-limit','NYANPASS_PEER_PENDING_LIMIT'],['user-udp-buffer-bytes','NYANPASS_USER_UDP_BUFFER_BYTES'],['inbound-transport-limit','NYANPASS_INBOUND_TRANSPORT_LIMIT'],['inbound-auth-limit','NYANPASS_INBOUND_AUTH_LIMIT'],['authorized-udp-limit','NYANPASS_AUTHORIZED_UDP_LIMIT'],['outbound-slot-limit','NYANPASS_OUTBOUND_SLOT_LIMIT'],['peer-outbound-slot-limit','NYANPASS_PEER_OUTBOUND_SLOT_LIMIT'],['listener-limit','NYANPASS_LISTENER_LIMIT']];
 for(const [flag,env]of flags){
  for(const value of ['0','-1','invalid','9223372036854775808',''])cliCase(flag+'='+value,['-'+flag,value],{},flag+' must be a positive integer');
  cliCase(env+' invalid',[],{[env]:'0'},flag+' must be a positive integer');
  cliCase(flag+' overrides environment',['-'+flag,'3','-pool-size','0'],{[env]:'invalid'},'pool-size must be an integer from 1 to 16');
 }
 run.write('cli-validation',{passed:true,binary_sha256:sha(cli),cases:rows});
 run.write('windows-tests',{passed:true,scope:['complete resource/Agent and CLI compile','affected authorization/pool/admission/close contracts and four protocol establishment lifetime',...(phase==='RF03c6'?['affected forwarder listener/admission/packet/close checks','complete pool/relay/lifecycle']:[])],full_forwarder_passed:false,known_platform_limits:'Existing Windows forwarder clock/ICMP limits unchanged; complete affected forwarder package executes on original Linux VM'});
 const packages=phase==='RF03c6'?['./pkg/resource','./pkg/forwarder','./pkg/tunnel','./internal/node/agent','./pkg/pool','./pkg/relay','./pkg/lifecycle','./pkg/limiter','./pkg/diagnostics']:['./pkg/resource','./pkg/tunnel','./internal/node/agent'];
 const tests=await linuxTests(run,packages,'^Test');
 if(phase==='RF03c6'){
  const remote='/opt/nyanpass/review-tests/RF03/'+run.id,unit='nyanpass-review-rf03-cycles-'+crypto.randomBytes(5).toString('hex');
  let result;try{result=await exec(hosts.ingress,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=90 ${remote}/_internal_node_agent.test -test.v -test.run '^TestRF03FinalNativeAndBudgetCycles$' -test.count=1 -test.timeout=60s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
  const raw=path.join(run.raw,'final-native-cycles.json');fs.writeFileSync(raw,JSON.stringify(result,null,2)+'\n');assert.equal(result.code,0,'Standalone native/budget cycles failed');
  const m=result.stdout.match(/RF03_FINAL_CYCLES (\{[^\r\n]*\})/);assert(m);const cycles=JSON.parse(m[1]);for(const field of ['budgets_before','budgets_after'])for(const v of Object.values(cycles[field]))assert.equal(v,0,'Isolated cycle resource baseline not zero');
  run.write('final-native-cycles',{passed:true,raw:run.relative(raw),raw_sha256:sha(raw),...cycles});
  const layouts={};for(const [pkg,tag]of [['./pkg/forwarder','RF03_FORWARDER_LAYOUT'],['./pkg/tunnel','RF03_TUNNEL_LAYOUT']]){const r=JSON.parse(fs.readFileSync(path.join(root,tests.find(t=>t.package===pkg).raw)));const m=r.stdout.match(new RegExp(tag+' (\\{[^\\r\\n]*\\})'));assert(m);layouts[tag]=JSON.parse(m[1])}
  run.write('memory-map',{passed:true,layouts,native_source_hashes:sources.filter(s=>native.includes(s.path)),flow_window_is_rss_budget:false,full_process_rss_guarantee:false,handoff_gates:['RF05 native allocation/metadata accounting and provider boundaries','RF06 plan/configuration scale','RF07 disk admission and index lifecycle','RF08 full budget observability','RF10 peak/capacity/long-soak evidence']});
 }
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('summary',{passed:true,substep:phase,whole_task_complete:false,awaits_deployed_verification:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),windows_tests_passed:true,cli_cases:rows.length,default_authorized_udp_limit:4096,default_outbound_slots:1024,default_endpoint_slots:64,default_forwarding_listeners:1024,performance_claim:false,race_detector_executed:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf03-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:phase,passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
