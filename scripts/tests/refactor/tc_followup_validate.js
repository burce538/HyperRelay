// Focused follow-ups; network test binaries execute only in the original Linux lab.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const step=process.argv[2];assert(['ws-buffer','http-ready','http-reproduce'].includes(step));
 const run=createRun('HP06'),sources=[];
 function walk(d){for(const e of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+e.name;if(e.isDirectory())walk(p);else if(e.name.endsWith('.go')||['go.mod','go.sum'].includes(e.name))sources.push({path:p,sha256:sha(path.join(root,p))})}}
 for(const d of ['cmd/node','cmd/master','internal/node','internal/master','pkg','third_party/smux','third_party/quic-go'])walk(d);
 for(const p of ['go.mod','go.sum'])sources.push({path:p,sha256:sha(path.join(root,p))});
 const substep='TC-followup-'+step;
 run.write('manifest',{task:'HP06',substep,sources,verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:false,windows_test_executables_run:false,windows_checks_passed:step!=='http-reproduce',full_linux_agent_package_passed:false,known_limitations:['Focused regression; no soak or full protocol performance matrix']});
 try{
  const tests=[];
  if(step==='ws-buffer')tests.push(...await linuxTests(run,['./pkg/wsutil'],'^TestFollowupWS'));
  tests.push(...await linuxTests(run,['./pkg/tunnel'],step==='ws-buffer'?'^Test(TC04|PoolCloseCancelsTLSHandshake|ProtocolACKCancellation)':step==='http-reproduce'?'^TestFollowupHTTP':'^Test(FollowupHTTP|Pool|Protocol|Establishment|TC03|TC04|Security|RF05SharedPool)'));
  if(step!=='http-reproduce'){
   if(step==='http-ready')tests.push(...await linuxTests(run,['github.com/xtaci/smux'],'^TestFollowupPrime'));
   run.local('vet','go',['vet','./pkg/wsutil','./pkg/tunnel','github.com/xtaci/smux']);
   run.local('windows-node','go',['build','-o',path.join(run.raw,'node.exe'),'./cmd/node'],{env:{...process.env,GOOS:'windows',GOARCH:'amd64',CGO_ENABLED:'0'}});
  }
  for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256);
  run.write('summary',{passed:true,substep,tests,linux_top_level_tests:tests.reduce((n,t)=>n+t.tests_passed,0),windows_network_executables_run:false});
  fs.writeFileSync(path.join(root,'docs/refactor/HP06/'+step+'-tests-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');
  if(step!=='http-reproduce')fs.writeFileSync(path.join(root,'release/bin/refactor/hp06-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
  run.note({passed:true,step,evidence:run.relative(run.evidence)});
 }catch(e){run.write('failure',{passed:false,step,error:e.message});throw e}
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
