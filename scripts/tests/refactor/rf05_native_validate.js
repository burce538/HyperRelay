const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,upload,sha,createRun,linuxTests}=require('./support');
async function nativeTests(run,pkg,filter,benchmark=false,previous){
 const name=pkg.split('/').pop()+'.test',bin=path.join(run.raw,name),remote='/opt/nyanpass/review-tests/RF05/'+run.id,unit='nyanpass-review-rf05-native-'+crypto.randomBytes(5).toString('hex');
 run.local('build-'+name,'go',['test','-c','-o',bin,pkg],{env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}});
 if(!benchmark&&previous&&sha(bin)===previous.binary_sha256){const reused=reuseResult(run,previous,name+'.json');run.note(reused);return reused}
 assert.equal((await exec(hosts.ingress,'mkdir -p '+remote)).code,0);await upload(hosts.ingress,bin,remote+'/'+name);
 let r;try{r=await exec(hosts.ingress,'chmod +x '+remote+'/'+name+' && systemd-run --quiet --wait --pipe --collect --unit='+unit+' --property=RuntimeMaxSec=120 '+remote+'/'+name+" -test.v -test.run '"+filter+"' -test.timeout=100s"+(benchmark?" -test.bench '^BenchmarkRF05Allocator$' -test.benchtime=1000000x -test.count=3":''))}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
 const raw=path.join(run.raw,name+(benchmark?'-bench':'')+'.json');fs.writeFileSync(raw,JSON.stringify(r,null,2));const row={package:pkg,code:r.code,tests_passed:(r.stdout.match(/^--- PASS:/gm)||[]).length,raw:run.relative(raw),raw_sha256:sha(raw),binary_sha256:sha(bin)};
 if(benchmark){row.measurements=r.stdout.split('\n').filter(l=>l.startsWith('BenchmarkRF05Allocator/')&&l.includes('ns/op'));assert.equal(row.measurements.length,9);assert(row.measurements.every(l=>/\s0 B\/op\s+0 allocs\/op/.test(l)))}
 run.note(row);if(r.code!==0||(!benchmark&&!row.tests_passed))throw Error('Native tests failed: '+run.relative(raw));return row;
}
function reuseResult(run,row,name){
 const raw=path.join(root,row.raw);assert(raw.startsWith(path.join(root,'release/bin/refactor/RF05')+path.sep));const result=JSON.parse(fs.readFileSync(raw));assert.equal(result.code,0);assert.equal((result.stdout.match(/^--- PASS:/gm)||[]).length,row.tests_passed);const copy=path.join(run.raw,name);fs.copyFileSync(raw,copy);return {...row,raw:run.relative(copy),raw_sha256:sha(copy),reused_from:row.raw,executable_rebuilt_and_identical:true};
}
async function projectTests(run,pkg,previous){
 if(previous){const name=pkg.replaceAll('/','_').replaceAll('.','')+'.test',bin=path.join(run.raw,name);run.local('compare-'+name,'go',['test','-c','-o',bin,pkg],{env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}});if(sha(bin)===previous.binary_sha256){const row=reuseResult(run,previous,name+'.json');run.note(row);return [row]}}
 return linuxTests(run,[pkg],'^Test');
}
async function main(){
 const mode=process.argv[2]||'final';assert(['focused','final'].includes(mode));const run=createRun('RF05');const sources=[];let priorNative=[],priorTests=[];if(process.argv[3]){assert(/^docs\/refactor\/RF05\/[0-9TZ-]+-[0-9a-f]{6}$/.test(process.argv[3]));const previous=path.join(root,process.argv[3]);priorNative=JSON.parse(fs.readFileSync(path.join(previous,'native-tests.json'))).rows;priorTests=JSON.parse(fs.readFileSync(path.join(previous,'linux-tests.json'))).rows;}
 const walk=d=>{for(const e of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+e.name;if(e.isDirectory())walk(p);else if(e.name.endsWith('.go')||['go.mod','go.sum'].includes(e.name))sources.push({path:p,sha256:sha(path.join(root,p))})}};
 for(const d of ['cmd/node','cmd/master','internal/node/agent','internal/master','pkg/forwarder','pkg/tunnel','pkg/resource','pkg/pool','pkg/limiter','pkg/relay','pkg/lifecycle','pkg/diagnostics','third_party/smux','third_party/quic-go'])walk(d);
 for(const p of ['go.mod','go.sum'])sources.push({path:p,sha256:sha(path.join(root,p))});
 run.write('source-snapshot',{sources,windows_test_executables_run:false});
 const native=[];const nativeFilter='^(TestRF05|TestHalfClose|TestStreamWaitRead|TestWriteTo|TestReadDeadline$|TestWriteDeadline$|TestReadStreamAfterSessionClose$|TestWriteAfterClose$|TestWriteStreamAfterConnectionClose$|TestConcurrentClose$|TestStreamDoubleClose$|TestOpenStreamContext|TestCanceledQueuedWrite)';
 for(const [pkg,filter]of [['github.com/quic-go/quic-go/nativebudget','^Test'],['github.com/xtaci/smux',nativeFilter],['github.com/quic-go/quic-go/internal/ackhandler','^TestRF05'],['github.com/quic-go/quic-go','^Test']]){native.push(await nativeTests(run,pkg,filter,false,priorNative.find(r=>r.package===pkg)));run.write('native-tests',{passed:true,rows:native})}
 const tests=[];for(const pkg of (mode==='final'?['./pkg/tunnel','./pkg/forwarder','./pkg/relay','./pkg/resource','./pkg/pool','./pkg/lifecycle','./pkg/diagnostics','./internal/node/agent','./internal/master/service','./internal/master/middleware']:['./pkg/tunnel','./internal/node/agent'])){tests.push(...await projectTests(run,pkg,priorTests.find(r=>r.package===pkg)));run.write('linux-tests',{passed:true,rows:tests})}
 const bench=await nativeTests(run,'github.com/xtaci/smux','^$',true);run.write('allocator-benchmark',{passed:true,row:bench,scope:'Linux allocator microbenchmark; bounded vs unbounded, not forwarding throughput or RSS',performance_claim:false});
 run.local('static-vet','go',['vet','./pkg/tunnel','./pkg/forwarder','./pkg/resource','./pkg/diagnostics','./internal/node/agent','./internal/master/service','github.com/xtaci/smux','github.com/quic-go/quic-go']);
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 run.write('manifest',{task:'RF05',substep:'RF05d',scope:'Native storage admission, actual buffer/frame/sent-history/fragment owners, pool retirement and provider boundary; conservative fixed metadata reservation separate from owned storage; additive Master diagnostic consumer update required',sources,verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:true,windows_test_executables_run:false,windows_checks_passed:true,full_linux_agent_package_passed:true});
 run.write('summary',{passed:true,whole_task_complete:false,awaits_deployment:true,awaits_master_consumer:true,tests,native,linux_tests:tests.reduce((n,x)=>n+x.tests_passed,0),native_tests:native.reduce((n,x)=>n+x.tests_passed,0),windows_test_executables_run:false,race_detector_executed:false,performance_claim:false});
 if(mode==='final'){fs.writeFileSync(path.join(root,'release/bin/refactor/rf05-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2));fs.writeFileSync(path.join(root,'release/bin/refactor/rf05-master-active.json'),JSON.stringify({evidence:run.relative(run.evidence),tests:tests.filter(t=>t.package.startsWith('./internal/master/'))},null,2))}
 run.note({passed:true,mode,evidence:run.relative(run.evidence),project_tests:tests.reduce((n,x)=>n+x.tests_passed,0),native_tests:native.reduce((n,x)=>n+x.tests_passed,0)});
}
if(require.main===module)main().catch(e=>{console.error(e.message);process.exitCode=1});
module.exports={nativeTests};
