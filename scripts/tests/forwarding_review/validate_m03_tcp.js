const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra'),{audit}=require('./audit_review'),nic=require('./nic_health');
async function main(){const label=process.argv[2];assert(['before','after'].includes(label));const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,'M03-tcp-'+label+'-'+n+'.json'))),r=read('results'),c=read('cleanup');assert(r.passed&&c.cleaned&&r.batch===c.batch&&r.summary.length===8&&r.summary.every(x=>x.repetitions===3));
 const rows=JSON.parse(fs.readFileSync(path.join(r.base,'progress.json'))).rows;assert(rows.length===24&&rows.every(x=>x.valid&&x.spec.kind==='tcp'));
 for(const x of rows){const v=JSON.parse(fs.readFileSync(path.join(x.folder,'result.json')));assert(v.valid&&v.quality.length===0&&v.stats.receiver_seconds>=29);assert(v.before.diagnostics.boot_id===v.after.diagnostics.boot_id&&v.outBefore.diagnostics.boot_id===v.outAfter.diagnostics.boot_id);}
 const manifest=JSON.parse(fs.readFileSync(path.join(r.base,'manifest.json')));assert([3,5].includes(manifest.repetitions));
 // Preserve the initial manifest: an early M03 controller retained P05's five
 // in this metadata field, while its loop and every measured group used three.
 if(manifest.repetitions!==3)fs.writeFileSync(path.join(r.base,'manifest-correction.json'),JSON.stringify({field:'repetitions',declared:manifest.repetitions,actual:3,verified_raw_runs:24,reason:'Inherited metadata constant; all eight conditions independently contain exactly three actual measured runs. Original manifest retained.'},null,2));
 const a=await audit('M03'),n=await nic.capture(),original=JSON.parse(fs.readFileSync(path.join(r.base,'nic-baseline.json')));assert(!nic.changes(original,n).length);
 const client=await exec(hosts.client,"pgrep -x iperf3; systemctl list-units --state=running --no-legend --no-pager 'nyanpass-review-*'");assert(!client.stdout.trim(),'Client benchmark process remains');
 const proof={passed:true,label,base:r.base,runs:24,conditions:8,audit:a,nic:n,summary:r.summary};save('M03-tcp-'+label+'-validation',proof);console.log(JSON.stringify({passed:true,label,runs:24,summary:r.summary.map(x=>({key:x.spec.key,mbps:x.receiver_mbps}))}));}
main().catch(e=>{console.error(e.stack);process.exitCode=1});
