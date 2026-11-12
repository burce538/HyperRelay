const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const step=process.argv[2],full=step==='full';assert(full||/^TC0[1-7]$/.test(step));
 const run=createRun('HP06'),sources=[];
 function walk(d){for(const e of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+e.name;if(e.isDirectory())walk(p);else if(e.name.endsWith('.go')||['go.mod','go.sum'].includes(e.name))sources.push({path:p,sha256:sha(path.join(root,p))})}}
 for(const d of ['cmd/node','cmd/master','internal/node','internal/master','pkg','third_party/smux','third_party/quic-go'])walk(d);
 for(const p of ['go.mod','go.sum'])sources.push({path:p,sha256:sha(path.join(root,p))});
 run.write('manifest',{task:'HP06',substep:full?'TC-final':step,sources,verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,windows_test_executables_run:false,windows_checks_passed:full,full_linux_agent_package_passed:full,known_limitations:['One final TCP/UDP round; no soak, MTU recovery or external-tool retest','Protocol throughput observations do not establish a statistical speedup']});
 const pkgs=full?['github.com/xtaci/smux','./pkg/resource','./pkg/pool','./pkg/relay','./pkg/tunnel','./pkg/forwarder','./internal/node/agent','./internal/master/service']:step==='TC01'?['./pkg/forwarder']:step==='TC03'?['github.com/xtaci/smux','./pkg/tunnel']:step==='TC05'?['./pkg/relay','./pkg/tunnel','./pkg/forwarder']:step==='TC06'?['github.com/quic-go/quic-go','./pkg/tunnel']:['./pkg/tunnel'];
 const filter=full?'^Test':step==='TC01'?'^Test(TC01|BillingTCP|TCPForwarder|RF04StreamEngine|SharedUserBandwidth)':step==='TC03'?'^Test(TC03|RF05|TCPHalf|AllProtocol|UB04|Smux|Managed|Shared|Pool|CanceledQueued|HalfClose)':step==='TC05'?'^Test(TC05|BillingTCP|TCPForwarder|RF04StreamEngine|HP02|Streams|Relay|Stream)':step==='TC06'?'^Test(TC06|QUICDatagram|QUICReceive|RF05QUIC)': '^Test'+step;
 try{
  let tests=[],reuseRows=[];
  if(full&&process.env.TC_REUSE_TEST_RUN){const prior=process.env.TC_REUSE_TEST_RUN;assert(/^docs\/refactor\/HP06\/[0-9TZ-]+-[0-9a-f]{6}$/.test(prior));const s=JSON.parse(fs.readFileSync(path.join(root,prior,'summary.json')));assert(s.passed);reuseRows=s.tests.map(r=>({...r,...r.reused_completed_tests?{partial_reconciliation:prior+'/partial-test-reconciliation.json'}:{}}))}
  for(const pkg of pkgs){
   let selected=filter,partial=null;
   if(full&&pkg==='github.com/xtaci/smux'&&process.env.TC_SMUX_PARTIAL_RUN){
    const prior=process.env.TC_SMUX_PARTIAL_RUN;assert(/^docs\/refactor\/HP06\/[0-9TZ-]+-[0-9a-f]{6}$/.test(prior));
    const m=JSON.parse(fs.readFileSync(path.join(root,prior,'manifest.json')));
    for(const s of m.sources)assert.equal(sha(path.join(root,s.path)),s.sha256);
    const r=JSON.parse(fs.readFileSync(path.join(root,prior,'linux-tests.json'))).rows.find(x=>x.package===pkg);
    assert(r.code!==0);const raw=JSON.parse(fs.readFileSync(path.join(root,r.raw)));assert(/test timed out/.test(raw.stderr)&&!/^--- FAIL:/m.test(raw.stdout));
    const completed=[...raw.stdout.matchAll(/^--- PASS: (\w+)/gm)].map(x=>x[1]);assert.equal(completed.length,r.tests_passed);
    const all=fs.readdirSync(path.join(root,'third_party/smux')).filter(x=>x.endsWith('_test.go')).flatMap(f=>[...fs.readFileSync(path.join(root,'third_party/smux',f),'utf8').matchAll(/^func (Test\w+)\(t \*testing.T\)/gm)].map(x=>x[1]));
    const remaining=all.filter(n=>!completed.includes(n));assert(remaining.length);selected='^('+remaining.join('|')+')$';partial={prior,raw:r.raw,raw_sha256:sha(path.join(root,r.raw)),binary_sha256:r.binary_sha256,completed,remaining};
   }
   const rows=await linuxTests(run,[pkg],selected,{reuseRows});
   if(partial){assert.equal(rows[0].binary_sha256,partial.binary_sha256);assert.equal(rows[0].tests_passed,partial.remaining.length);rows[0].newly_run_tests=rows[0].tests_passed;rows[0].reused_completed_tests=partial.completed.length;rows[0].tests_passed+=partial.completed.length;run.write('partial-test-reconciliation',{passed:true,...partial})}
   tests.push(...rows);run.write('linux-tests',{passed:true,rows:tests});
  }
  if(full){run.local('vet','go',['vet',...pkgs]);for(const kind of ['node','master'])run.local('windows-'+kind,'go',['build','-o',path.join(run.raw,kind+'.exe'),'./cmd/'+kind],{env:{...process.env,GOOS:'windows',GOARCH:'amd64',CGO_ENABLED:'0'}})}
  for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256);
  run.write('summary',{passed:true,substep:step,tests,linux_top_level_tests:tests.reduce((n,t)=>n+t.tests_passed,0),reused_unchanged_binary_tests:tests.filter(t=>t.reused).reduce((n,t)=>n+t.tests_passed,0),windows_network_executables_run:false});
  fs.writeFileSync(path.join(root,'docs/refactor/HP06/tc-'+step.toLowerCase()+'-tests-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');
  if(full)fs.writeFileSync(path.join(root,'release/bin/refactor/hp06-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
  run.note({passed:true,step,evidence:run.relative(run.evidence)});
 }catch(e){run.write('failure',{passed:false,step,error:e.message});throw e}
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
