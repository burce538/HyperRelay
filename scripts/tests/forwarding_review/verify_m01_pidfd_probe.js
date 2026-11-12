// Run only after the memory-cycle campaign is cleaned; probe affects its own process.
const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,upload,save}=require('./infra'),{checked}=require('./deploy'),{audit}=require('./audit_review');
const sha=f=>crypto.createHash('sha256').update(fs.readFileSync(f)).digest('hex');
async function main(){
 const done=JSON.parse(fs.readFileSync(path.join(root,'docs/benchmarks/2026-10-27/forwarding-review/M01-campaign-complete.json')));assert(done.measurements_complete&&done.phases.length===4);
 const before=await audit('M01'),stamp=Date.now(),base=path.join(root,'docs/benchmarks/2026-10-29/M01','pidfd-probe-'+stamp),remote='/opt/nyanpass/review-tests/M01/pidfd-probe-'+stamp,unit='nyanpass-review-m01-pidfd-'+stamp,binary=path.join(root,'release/bin/review/M01/pidfd_probe_linux');
 fs.mkdirSync(base,{recursive:true});const write=(f,v)=>fs.writeFileSync(path.join(base,f+'.json'),JSON.stringify(v,null,2));let result,cleaned=false;
 write('ownership',{host:hosts.client,remote,unit});write('manifest',{before,binary_sha256:sha(binary),source_sha256:sha(path.join(__dirname,'pidfd_probe/main_linux.go')),scope:'Dedicated short-lived probe on original VM4 only; no Node settings or handlers changed.'});
 try{
  await checked(hosts.client,'mkdir -p '+remote);await upload(hosts.client,binary,remote+'/pidfd_probe');await checked(hosts.client,'chmod 700 '+remote+'/pidfd_probe');assert.equal((await checked(hosts.client,'sha256sum '+remote+'/pidfd_probe')).stdout.split(/\s+/)[0],sha(binary));
  const out=await checked(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=30 --property=LimitNOFILE=1024 --property=MemoryMax=134217728 ${remote}/pidfd_probe`);fs.writeFileSync(path.join(base,'stdout.json'),out.stdout);fs.writeFileSync(path.join(base,'stderr.txt'),out.stderr||'');result=JSON.parse(out.stdout);
  assert.equal(result.calls,256);assert(result.per_sample_new_process.pidfd-result.before.pidfd>=254,'Per-sample pidfd growth not reproduced');assert(result.after_gc.pidfd<=result.before.pidfd+2,'pidfd not reclaimed after probe GC');assert(result.single_process_object.pidfd-result.after_gc.pidfd<=2,'Cached process object still accumulates pidfds');assert(result.final.pidfd<=result.before.pidfd+2);
 }finally{const s=await exec(hosts.client,'systemctl stop '+unit);if(s.code){const q=await checked(hosts.client,'systemctl show '+unit+' -p LoadState -p ActiveState');assert(q.stdout.includes('LoadState=not-found')&&q.stdout.includes('ActiveState=inactive'))}cleaned=true;write('cleanup',{cleaned,unit})}
 const after=await audit('M01');const proof={passed:true,base,host:hosts.client,result,cleaned,binary_sha256:sha(binary),source_sha256:sha(path.join(__dirname,'pidfd_probe/main_linux.go')),before,after,scope:'Isolated pinned-dependency handle-lifetime reproduction, not production throughput/memory acceptance. Only probe GC is controlled.'};write('results',proof);save('M01-pidfd-probe',proof);console.log(JSON.stringify({passed:true,base,result,cleaned}));
}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
