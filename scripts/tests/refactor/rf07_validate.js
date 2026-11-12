const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,upload,sha,createRun,linuxTests}=require('./support');
async function main(){
 const stage=process.argv[2]||'b';assert(['b','c'].includes(stage));const run=createRun('RF07'),sources=[];
 const walk=d=>{for(const e of fs.readdirSync(path.join(root,d),{withFileTypes:true})){const p=d+'/'+e.name;if(e.isDirectory())walk(p);else if(e.name.endsWith('.go')||['go.mod','go.sum'].includes(e.name))sources.push({path:p,sha256:sha(path.join(root,p))})}};
 for(const d of ['cmd/node','cmd/master','internal/node','internal/master','pkg','third_party/smux','third_party/quic-go'])walk(d);for(const p of ['go.mod','go.sum'])sources.push({path:p,sha256:sha(path.join(root,p))});run.write('source-snapshot',{sources,windows_test_executables_run:false});
 const tests=await linuxTests(run,['./pkg/meter','./pkg/protocol','./internal/node/agent','./pkg/forwarder','./pkg/diagnostics','./internal/master/service','./internal/master/model','./internal/master/middleware','./internal/master/api',...(stage==='c'?['./cmd/node']:[])],'^Test');
 const binary=path.join(run.raw,'_internal_node_agent.test'),remote='/opt/nyanpass/review-tests/RF07/'+run.id,mount=remote+'/storage-fixture',unit='nyanpass-review-rf07-disk-'+crypto.randomBytes(5).toString('hex');let mounted=false;
 const checked=async(cmd,input)=>{const r=await exec(hosts.ingress,cmd,input);assert.equal(r.code,0,'Owned disk fixture command failed');return r};
 try{
  await checked('python3 -',`import pathlib,subprocess\np=pathlib.Path('${mount}');assert p.resolve()==p and p.parent==pathlib.Path('${remote}') and str(p).startswith('/opt/nyanpass/review-tests/RF07/')\np.mkdir(mode=0o700)\nsubprocess.run(['mount','-t','tmpfs','-o','size=16m,mode=0700,nosuid,nodev','tmpfs',str(p)],check=True,timeout=10)\n`);mounted=true;run.write('ownership',{mount,unit,role:'ingress'});
  const r=await checked(`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=90 --setenv=NYANPASS_RF07_ENOSPC_FIXTURE=${mount} ${remote}/_internal_node_agent.test -test.v -test.run '^TestRF07ActualENOSPC' -test.timeout=60s`);const raw=path.join(run.raw,'real-enospc.json');fs.writeFileSync(raw,JSON.stringify(r,null,2));assert.equal((r.stdout.match(/^--- PASS:/gm)||[]).length,1);run.write('real-enospc',{passed:true,tests:1,raw:run.relative(raw),raw_sha256:sha(raw),binary_sha256:sha(binary),actual_filesystem:'owned 16 MiB tmpfs on original VM1',separate_space_probe_stub:true});
 }finally{
  await exec(hosts.ingress,'systemctl stop '+unit);let clean=true;if(mounted){const r=await exec(hosts.ingress,'umount '+mount);clean=r.code===0}run.write('fixture-cleanup',{cleaned:clean,mount,temporary_test_filesystem_unmounted:mounted&&clean});assert(clean,'Unable to unmount owned disk fixture');
 }
 if(stage==='c'){
  const legacy=JSON.parse(fs.readFileSync(path.join(root,'release/bin/refactor/rf07-legacy-reader.json')));
  assert(/^\/opt\/nyanpass\/review-tests\/RF07\/[0-9TZ-]+-[0-9a-f]{6}\/legacy-reader.test$/.test(legacy.remote_binary));
  const fingerprint=await checked('sha256sum '+legacy.remote_binary);assert.equal(fingerprint.stdout.split(/\s+/)[0],legacy.binary_sha256);
  const oldUnit='nyanpass-review-rf07-legacy-'+crypto.randomBytes(5).toString('hex');let r;
  try{r=await checked(`systemd-run --quiet --wait --pipe --collect --unit=${oldUnit} --property=RuntimeMaxSec=90 --setenv=NYANPASS_RF07_LEGACY_READER=${legacy.remote_binary} ${remote}/_internal_node_agent.test -test.v -test.run '^TestRF07PreviousJournalImplementationTakesOverPending$' -test.timeout=60s`)}finally{await exec(hosts.ingress,'systemctl stop '+oldUnit)}
  const raw=path.join(run.raw,'previous-journal-takeover.json');fs.writeFileSync(raw,JSON.stringify(r,null,2));assert.equal((r.stdout.match(/^--- PASS:/gm)||[]).length,1);
  run.write('previous-journal-takeover',{passed:true,tests:1,raw:run.relative(raw),raw_sha256:sha(raw),current_reader_sha256:sha(binary),previous_reader:legacy,scope:'exact previous release journal component, pending ACK/backlog continuation and fenced-source rejection'});
 }
 run.local('static-vet','go',['vet','./cmd/node','./internal/node/agent','./internal/master/service','./pkg/forwarder','./pkg/diagnostics','./pkg/meter','./pkg/storage']);
 run.local('windows-node-compile','go',['build','-o',path.join(run.raw,'node-windows.exe'),'./cmd/node'],{env:{...process.env,GOOS:'windows',GOARCH:'amd64',CGO_ENABLED:'0'}});
 for(const s of sources)assert.equal(sha(path.join(root,s.path)),s.sha256,'Source changed during checks');
 const total=tests.reduce((n,r)=>n+r.tests_passed,0)+1+(stage==='c'?1:0);
 const manifest={task:'RF07',substep:'RF07'+stage,sources,verify_billing:true,forwarding_engine_changed:true,diagnostics_extended:true,windows_test_executables_run:false,windows_checks_passed:true,full_linux_agent_package_passed:true,linux_top_level_tests:total};run.write('manifest',manifest);run.write('summary',{passed:true,whole_task_complete:false,substep:'RF07'+stage+'-checks',awaits_deployment:true,tests,linux_top_level_tests:total,actual_enospc:true,previous_journal_takeover:stage==='c',windows_test_executables_run:false,race_detector_executed:false,performance_claim:false});
 for(const kind of ['active','master-active'])fs.writeFileSync(path.join(root,'release/bin/refactor/rf07-'+kind+'.json'),JSON.stringify({evidence:run.relative(run.evidence),tests},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),tests:total,actual_enospc:true});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
