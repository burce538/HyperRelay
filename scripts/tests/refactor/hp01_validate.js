const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('HP01'),sources=[];
 function walk(d){for(const e of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+e.name;if(e.isDirectory())walk(p);else if(e.name.endsWith('.go')||['go.mod','go.sum'].includes(e.name))sources.push({path:p,sha256:sha(path.join(root,p))})}}
 for(const d of ['cmd/node','cmd/master','internal/node','internal/master','pkg','third_party/smux','third_party/quic-go'])walk(d);for(const p of ['go.mod','go.sum'])sources.push({path:p,sha256:sha(path.join(root,p))});run.write('source-snapshot',{sources});
 const tests=[];for(const [pkg,filter]of [['./pkg/meter','^Test'],['./internal/node/agent','^Test'],['./internal/master/service','^Test'],['./pkg/forwarder','^TestBilling'],['./pkg/relay','^Test']])tests.push(...await linuxTests(run,[pkg],filter));
 run.local('static-vet','go',['vet','./pkg/meter','./internal/node/agent','./internal/master/service','./pkg/forwarder','./pkg/relay']);
 for(const kind of ['node','master'])run.local('windows-'+kind+'-compile','go',['build','-o',path.join(run.raw,kind+'-windows.exe'),'./cmd/'+kind],{env:{...process.env,GOOS:'windows',GOARCH:'amd64',CGO_ENABLED:'0'}});
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256);const total=tests.reduce((n,t)=>n+t.tests_passed,0);
 const manifest={task:'HP01',substep:'HP01',sources,verify_billing:true,forwarding_engine_changed:false,diagnostics_extended:false,windows_test_executables_run:false,windows_checks_passed:true,linux_top_level_tests:total,full_linux_agent_package_passed:true,no_ab_tests:true};run.write('manifest',manifest);run.write('summary',{passed:true,task:'HP01',awaits_deployment:true,whole_plan_complete:false,tests,linux_top_level_tests:total,tests_reused:0,windows_test_executables_run:false,race_detector_executed:false,scope:'meter, full Agent and Master service; forwarder billing and relay contracts; not the whole repository'});
 fs.writeFileSync(path.join(root,'release/bin/refactor/hp01-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),linux_tests:total});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
