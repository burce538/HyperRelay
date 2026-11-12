const fs=require('fs'),path=require('path');
const {root,hosts,exec,sha,createRun,linuxTests}=require('./support');
async function main(){
 const run=createRun('RF02'),files=[];
 function walk(d){for(const n of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+n.name;if(n.isDirectory())walk(p);else if(n.name.endsWith('.go'))files.push(p)}}
 for(const d of ['cmd/master','internal/master','pkg/diagnostics'])walk(d);
 const sources=files.concat(['go.mod','go.sum']).map(p=>({path:p,sha256:sha(path.join(root,p))}));
 run.write('manifest',{task:'RF02',substep:'RF02c-master',scope:'Master typed diagnostics codec must preserve additive rule/reclamation fields',sources});
 const tools=await exec(hosts.ingress,'python3 -',"import shutil,json\nprint(json.dumps({x:shutil.which(x) for x in ['go','gcc']}))\n");
 run.write('race-toolchain',{code:tools.code,tools:tools.code===0?JSON.parse(tools.stdout):null,race_detector_executed:false});
 run.local('windows-master-service','go',['test','./internal/master/service','./internal/master/middleware','-count=1','-timeout=60s']);
 const tests=await linuxTests(run,['./internal/master/service','./internal/master/middleware'],'^Test');
 for(const s of sources)if(sha(path.join(root,s.path))!==s.sha256)throw Error('Master source changed during checks');
 run.write('summary',{passed:true,windows_tests_passed:true,tests,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0)});
 fs.writeFileSync(path.join(root,'release/bin/refactor/rf02-master-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');
 run.note({master_codec_checks:true,linux_top_level_tests:tests.reduce((n,r)=>n+r.tests_passed,0),evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
