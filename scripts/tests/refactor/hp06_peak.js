// One sample per declared current-candidate condition. No prior binary is run.
const fs=require('fs'),path=require('path'),assert=require('assert/strict'),cp=require('child_process');
const {root,createRun,sha}=require('./support'),{sampleEvidenceName}=require('./rf10_peak_metrics');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
async function main(){
 const reference=read('docs/refactor/HP05/final-latest.json').run,version=read(reference+'/summary.json');assert(version.passed);
 const run=createRun('HP06'),rows=[],skipped=[],cases=[{route:'direct',condition:'udp100'},...['tls_simple','http','quic','ws'].flatMap(route=>['tcp1','tcp4','udp1','udp100'].map(condition=>({route,condition})))];
 run.write('manifest',{reference,node_sha256:version.node_sha256,master_sha256:version.master_sha256,cases,repetitions:1,steady_seconds:30,omit_seconds:3,scope:'one current sample per condition; no medians or A/B; UDP100 requires valid direct offered input'});
 let directValid=null;
 for(const spec of cases){
  if(spec.condition==='udp100'&&spec.route!=='direct'&&!directValid){skipped.push({...spec,reason:'direct 100Mbps input outside declared range'});continue}
  const file=path.join(run.raw,spec.route+'-'+spec.condition+'.log'),fd=fs.openSync(file,'w');
  try{await new Promise((resolve,reject)=>{const child=cp.spawn(process.execPath,['scripts/tests/refactor/rf10_peak.js','current',spec.route,spec.condition,'1'],{cwd:root,windowsHide:true,stdio:['ignore',fd,fd]});child.once('error',reject);child.once('exit',code=>code===0?resolve():reject(Error('Current peak condition failed; inspect '+run.relative(file))))})}finally{fs.closeSync(fd)}
  const evidence=read('docs/refactor/HP06/peak-current-latest.json').run,summary=read(evidence+'/summary.json'),progress=read(evidence+'/progress.json'),owned=read(evidence+'/ownership.json');assert(summary.passed&&summary.samples===1&&summary.repetitions===1&&read(evidence+'/cleanup.json').cleaned);assert.equal(summary.node_sha256,version.node_sha256);assert.equal(summary.master_sha256,version.master_sha256);
  const r=progress.rows[0];assert(r.valid&&r.spec.route===spec.route&&r.stats.receiver_seconds<=35);assert.equal(sha(path.join(root,r.folder,'client.stdout.json')),r.raw_sha256);
  let delta=null;if(r.spec.kind==='udp'&&spec.route!=='direct'){const id=owned.rules.find(x=>x.route===spec.route).id,a=r.node_before.ingress.diagnostics.rules.find(x=>x.rule_id===id).udp,b=r.node_after.ingress.diagnostics.rules.find(x=>x.rule_id===id).udp;delta={};for(const k of ['received_packets','forwarded_packets','queue_drops','resource_drops','expired_drops'])delta[k]=b[k]-a[k]}
  const row={...spec,evidence,spec:r.spec,stats:r.stats,resources:r.resources,offered_input:r.offered_input,ingress_udp_delta:delta,raw_file:r.folder+'/client.stdout.json',raw_sha256:r.raw_sha256};rows.push(row);
  if(spec.route==='direct')directValid=r.offered_input.valid;
  const source=evidence+'/'+sampleEvidenceName(r.spec.key,1)+'.json';fs.writeFileSync(path.join(root,evidence,'measurements.json'),JSON.stringify({row,source_records:[{path:source,sha256:sha(path.join(root,source))},{path:evidence+'/progress.json',sha256:sha(path.join(root,evidence,'progress.json'))}],raw_files_preserved:true,restore_from_git_alone_possible:false},null,2)+'\n');
  fs.writeFileSync(path.join(root,evidence,'.gitignore'),'/progress.json\n/*-r1.json\n/active.json\n');run.write('measurements',{rows,skipped_conditions:skipped});run.note({completed:rows.length,total:cases.length,route:spec.route,condition:spec.condition,tx_mbps:r.stats.sender_mbps,rx_mbps:r.stats.receiver_mbps,loss_percent:r.stats.lost_percent,input_valid:r.offered_input.valid});
 }
 run.write('summary',{passed:true,reference,node_sha256:version.node_sha256,master_sha256:version.master_sha256,samples:rows.length,repetitions:1,direct_100m_input_valid:directValid,skipped_conditions:skipped,whole_plan_complete:false,no_ab_tests:true,scope:'one current sample each, upstream TCP1/TCP4/UDP1400 unlimited and 100Mbps; no reverse/bidir/other pool sizes or fixed UDP4 1Gbps claim'});
 fs.writeFileSync(path.join(root,'docs/refactor/HP06/peak-final-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,evidence:run.relative(run.evidence),samples:rows.length});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
