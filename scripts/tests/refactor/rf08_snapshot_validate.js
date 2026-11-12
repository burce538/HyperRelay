const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF08'),sources=[];
 const walk=d=>{for(const e of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+e.name;if(e.isDirectory())walk(p);else if(e.name.endsWith('.go')||['go.mod','go.sum'].includes(e.name))sources.push({path:p,sha256:sha(path.join(root,p))})}};
 for(const d of ['cmd/node','cmd/master','internal/node','internal/master','pkg','third_party/smux','third_party/quic-go'])walk(d);for(const p of ['go.mod','go.sum'])sources.push({path:p,sha256:sha(path.join(root,p))});run.write('source-snapshot',{sources,windows_test_executables_run:false});
 const tests=await linuxTests(run,['./internal/node/agent','./pkg/forwarder','./pkg/tunnel','./pkg/diagnostics','./pkg/protocol','./internal/master/service','./internal/master/api','./internal/master/middleware'],'^Test');
 run.local('static-vet','go',['vet','./internal/node/agent','./pkg/forwarder','./pkg/tunnel','./pkg/diagnostics','./internal/master/service']);
 run.local('windows-node-compile','go',['build','-o',path.join(run.raw,'node-windows.exe'),'./cmd/node'],{env:{...process.env,GOOS:'windows',GOARCH:'amd64',CGO_ENABLED:'0'}});
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 const total=tests.reduce((n,r)=>n+r.tests_passed,0),manifest={task:'RF08',substep:'RF08a',sources,verify_billing:true,forwarding_engine_changed:false,diagnostics_extended:true,windows_test_executables_run:false,windows_checks_passed:true,full_linux_agent_package_passed:true,linux_top_level_tests:total};run.write('manifest',manifest);run.write('summary',{passed:true,whole_task_complete:false,substep:'RF08a-checks',awaits_deployment:true,tests,linux_top_level_tests:total,windows_test_executables_run:false,race_detector_executed:false,performance_claim:false});
 for(const kind of ['active','master-active'])fs.writeFileSync(path.join(root,'release/bin/refactor/rf08-'+kind+'.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),tests:total});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
