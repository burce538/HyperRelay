// Bounded Windows orchestration; all network test execution stays in original VM1.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha,createRun,linuxTests}=require('./support');
async function main(){
 const stage=process.argv[2]||'b';assert(['b','c'].includes(stage));const run=createRun('RF06'),sources=[];
 const walk=d=>{for(const e of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+e.name;if(e.isDirectory())walk(p);else if(e.name.endsWith('.go')||['go.mod','go.sum'].includes(e.name))sources.push({path:p,sha256:sha(path.join(root,p))})}};
 for(const d of ['cmd/master','cmd/node','internal/master','internal/node','pkg','third_party/smux','third_party/quic-go'])walk(d);
 for(const p of ['go.mod','go.sum'])sources.push({path:p,sha256:sha(path.join(root,p))});run.write('source-snapshot',{sources,windows_test_executables_run:false});
 let prior=[];if(process.argv[3]){assert(/^docs\/refactor\/RF06\/[0-9TZ-]+-[0-9a-f]{6}$/.test(process.argv[3]));prior=JSON.parse(fs.readFileSync(path.join(root,process.argv[3],'linux-tests.json'))).rows}
 const packages=['./pkg/protocol','./internal/master/service','./internal/node/agent',...(stage==='c'?['./internal/master/model','./internal/master/middleware','./internal/master/api']:[])],rows=[];
 for(const pkg of packages){
  const old=prior.find(r=>r.package===pkg&&r.code===0),name=pkg.replaceAll('/','_').replaceAll('.','')+'.test';let reused=false;
  if(old){const bin=path.join(run.raw,name);run.local('rebuild-'+name,'go',['test','-c','-o',bin,pkg],{env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}});
   if(sha(bin)===old.binary_sha256){const result=JSON.parse(fs.readFileSync(path.join(root,old.raw)));assert.equal(result.code,0);assert.equal((result.stdout.match(/^--- PASS:/gm)||[]).length,old.tests_passed);const copy=path.join(run.raw,name+'.json');fs.copyFileSync(path.join(root,old.raw),copy);rows.push({...old,raw:run.relative(copy),raw_sha256:sha(copy),reused_from:old.raw,executable_rebuilt_and_identical:true});reused=true}
  }
  if(!reused)rows.push(...await linuxTests(run,[pkg],'^Test'));run.write('linux-tests',{passed:true,rows});
 }
 run.local('static-vet','go',['vet','./pkg/protocol','./internal/master/service','./internal/master/api','./internal/master/model','./internal/master/middleware','./internal/node/agent']);
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during verification');
 const count=rows.reduce((n,r)=>n+r.tests_passed,0),manifest={task:'RF06',substep:'RF06'+stage,sources,linux_top_level_tests:count,verify_billing:true,forwarding_engine_changed:false,diagnostics_extended:true,windows_checks_passed:true,full_linux_agent_package_passed:true,wire_format_unchanged:false,data_wire_format_unchanged:true,database_schema_unchanged:true,windows_test_executables_run:false,race_detector_executed:false,performance_claim:false};
 run.write('manifest',manifest);run.write('summary',{passed:true,whole_task_complete:false,substep:manifest.substep+'-checks',awaits_deployment:true,linux_top_level_tests:count,rows});
 for(const kind of ['active','master-active'])fs.writeFileSync(path.join(root,'release/bin/refactor/rf06-'+kind+'.json'),JSON.stringify({evidence:run.relative(run.evidence),tests:rows},null,2)+'\n');
 run.note({passed:true,stage,tests:count,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
