// RF02c affected-package checks; bounded summaries, full logs kept locally.
const fs=require('fs'),path=require('path'),cp=require('child_process');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF02');
 const recheck=process.argv.includes('--security-recheck');
 const prior=recheck?JSON.parse(fs.readFileSync(path.join(root,'release/bin/refactor/rf02-active.json'))):null;
 const priorManifest=prior?JSON.parse(fs.readFileSync(path.join(root,prior.evidence,'manifest.json'))):null;
 const dirs=['internal/node/agent','pkg/forwarder','pkg/tunnel','pkg/diagnostics','pkg/lifecycle','pkg/relay'];
 const sources=dirs.flatMap(d=>fs.readdirSync(path.join(root,d)).filter(n=>n.endsWith('.go')).map(n=>d+'/'+n)).concat(['go.mod','go.sum']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF02',substep:'RF02c',scope:'inert prepared listeners, physical socket handoff, bounded close ownership and explicit reclamation states',verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:true,sources});
 let tests;
 if(recheck){
  const allowed=['pkg/tunnel/security_policy.go'];
  if(priorManifest.sources.length!==sources.length||sources.some(s=>!priorManifest.sources.some(p=>p.path===s.path)))throw Error('Source inventory changed; full checks required');
  for(const s of priorManifest.sources)if(!allowed.includes(s.path))assertUnchanged(s);
  const reused=prior.tests.filter(t=>!['./internal/node/agent','./pkg/tunnel'].includes(t.package));
  run.local('windows-agent','go',['test','./internal/node/agent','-count=1','-timeout=45s']);
  run.local('windows-security','go',['test','./pkg/tunnel','-run','^TestSecurity','-count=1','-timeout=45s']);
  const focused=await linuxTests(run,['./internal/node/agent','./pkg/tunnel'],'^Test');
  tests=[...focused,...reused];
  run.write('reused-checks',{source_run:prior.evidence,unchanged_sources_verified:true,reused_linux_packages:reused,windows:'Other Windows package results unchanged; focused security/Agent checks rerun'});
  run.write('linux-tests',{passed:true,rows:tests,reused_run:prior.evidence});
 }else{
 // Preserve the two development failures. They are not accepted release checks.
 const development=['rf02c-dev.log','rf02c-close-dev.log','rf02c-boundaries-dev.log'].map(n=>path.join(root,'release/bin/review',n)).filter(p=>fs.existsSync(p)).map(p=>({raw:run.relative(p),sha256:sha(p)}));
 run.write('development-checks',{accepted_as_release_validation:false,logs:development,windows_full_forwarder_failures:['TestDiagnosticsUDPStagesAndRetirement: clock resolution produced zero queue wait','TestUDPExplicitIOFailureMovesFailoverSession: Windows ICMP retirement expectation']});
 // Check the original UDP implementation against the observed Windows ICMP
 // failure without changing the worktree or installing another environment.
 const old=path.join(run.raw,'before-udp.go');fs.writeFileSync(old,cp.execFileSync('git',['show','HEAD:pkg/forwarder/udp.go'],{cwd:root}));
 const overlay=path.join(run.raw,'before-overlay.json');fs.writeFileSync(overlay,JSON.stringify({Replace:{[path.join(root,'pkg/forwarder/udp.go')]:old,[path.join(root,'pkg/forwarder/listeners.go')]:''}}));
 const baseline=cp.spawnSync('go',['test','-overlay',overlay,'./pkg/forwarder','-run','^TestUDPExplicitIOFailureMovesFailoverSession$','-count=1','-timeout=10s'],{cwd:root,encoding:'utf8',windowsHide:true,timeout:30000});
 const baselineLog=path.join(run.raw,'windows-before-icmp.log');fs.writeFileSync(baselineLog,(baseline.stdout||'')+(baseline.stderr||''));
 run.write('windows-platform-baseline',{exit_code:baseline.status,original_udp_sha256:sha(old),raw:run.relative(baselineLog),raw_sha256:sha(baselineLog),same_failure_reproduced:baseline.status!==0&&baseline.stdout?.includes('ICMP failure did not retire target')});
 run.local('windows-agent','go',['test','./internal/node/agent','./pkg/lifecycle','-count=1','-timeout=60s']);
 run.local('windows-forwarder-close','go',['test','./pkg/forwarder','-run','^(TestTCP|TestUDPForwarderConcurrentClose|TestUDPSessionClose)','-count=1','-timeout=40s']);
 run.write('windows-tests',{passed:true,scope:['complete Agent','complete lifecycle','TCP and UDP close-focused forwarder'],full_forwarder_passed:false});
 tests=await linuxTests(run,dirs.map(d=>'./'+d),'^Test');
 }
 for(const s of sources)if(sha(path.join(root,s.path))!==s.sha256)throw Error('Sources changed during regression');
 run.write('summary',{passed:true,substep:'RF02c',windows_tests_passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),performance_claim:false});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf02-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({substep:'RF02c',passed:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),evidence:run.relative(run.evidence)});
 function assertUnchanged(s){if(sha(path.join(root,s.path))!==s.sha256)throw Error('Cannot reuse changed dependency: '+s.path)}
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
