// Compile the previous release's exact journal implementation, not a re-created
// decoder, to exercise pending-batch takeover on the original Linux VM.
const fs=require('fs'),path=require('path'),cp=require('child_process'),assert=require('assert/strict');
const {root,sha,createRun,hosts,exec,upload}=require('./support');
async function main(){
 const run=createRun('RF07'),dir=path.join(run.raw,'legacy-reader');fs.mkdirSync(dir);const sources=[];
 for(const name of ['traffic_journal.go','traffic_storage.go','traffic_space_unix.go','traffic_lock_unix.go']){const p=path.join(dir,name);fs.writeFileSync(p,cp.execFileSync('git',['show','3af6e6e:internal/node/agent/'+name],{cwd:root}));sources.push({path:'internal/node/agent/'+name,sha256:sha(p),revision:'3af6e6e'})}
 fs.writeFileSync(path.join(dir,'shim_test.go'),`package agent
import("os";"testing";"sync/atomic";"nyanpass/pkg/protocol")
type NodeConfig struct{StateDir,MasterURL,Token string}
type trafficObservations struct{checkpointErrors,ackPersistErrors,sendAttempts,ackCount atomic.Uint64;ackLastMS atomic.Int64}
func TestRF07LegacyProbe(t *testing.T){
 dir:=os.Getenv("RF07_LEGACY_DIR");if dir==""{t.Fatal("missing controlled fixture")};j,e:=openTrafficJournal(dir)
 if os.Getenv("RF07_LEGACY_MODE")=="fenced"{if e==nil{j.close();t.Fatal("previous binary opened fenced source")};return}
 if e!=nil{t.Fatal(e)};defer j.close();p:=j.pending();if p==nil||p.Sequence!=1||len(p.Stats)!=1||p.Stats[0].Bytes!=100{t.Fatal("previous journal reader lost current pending")}
 if e:=j.acknowledge(protocol.TrafficAckPayload{Stream:p.Stream,Sequence:p.Sequence});e!=nil{t.Fatal(e)}
 if e:=j.checkpoint(nil);e!=nil{t.Fatal(e)};p=j.pending();if p.Sequence!=2||len(p.Stats)!=1||p.Stats[0].Bytes!=23{t.Fatal("previous writer lost next backlog")}
}
`);
 const binary=path.join(run.raw,'legacy-reader.test');run.local('build-legacy-reader','go',['test','-c','-o',binary,'./'+run.relative(dir)],{env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}});
 const remote='/opt/nyanpass/review-tests/RF07/'+run.id;assert.equal((await exec(hosts.ingress,'mkdir -p '+remote)).code,0);await upload(hosts.ingress,binary,remote+'/legacy-reader.test');assert.equal((await exec(hosts.ingress,'chmod 700 '+remote+'/legacy-reader.test')).code,0);
 const result={revision:'3af6e6e',source_files:sources,binary_sha256:sha(binary),remote_binary:remote+'/legacy-reader.test',evidence:run.relative(run.evidence)};run.write('manifest',result);fs.writeFileSync(path.join(root,'release/bin/refactor/rf07-legacy-reader.json'),JSON.stringify(result,null,2)+'\n');run.note({built:true,revision:result.revision,binary_sha256:result.binary_sha256,evidence:result.evidence});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
