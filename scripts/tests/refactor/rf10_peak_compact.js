// Preserve collected files byte-for-byte. Commit compact views and integrity
// indices instead of repeating complete diagnostic snapshots in every row.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,sha}=require('./support'),{sampleEvidenceName}=require('./rf10_peak_metrics');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p)));
for(const phase of ['calibration','core','directions','packet-calibration','packets']){
 const pointer='docs/refactor/RF10/peak-'+phase+'-latest.json';if(!fs.existsSync(path.join(root,pointer)))continue;
 const run=read(pointer).run,summary=read(run+'/summary.json'),progress=fs.existsSync(path.join(root,run,'progress.json'))?read(run+'/progress.json'):{rows:[],skipped_conditions:summary.skipped_conditions},owned=fs.existsSync(path.join(root,run,'ownership.json'))?read(run+'/ownership.json'):{rules:[]};assert(summary.passed&&read(run+'/cleanup.json').cleaned);
 const records=[],rows=progress.rows.map(r=>{
  const source=(r.reused_from||run)+'/'+sampleEvidenceName(r.spec.key,r.rep)+'.json';assert(fs.existsSync(path.join(root,source)));records.push({path:source,sha256:sha(path.join(root,source)),bytes:fs.statSync(path.join(root,source)).size});
  let delta;if(r.spec.kind==='udp'&&r.spec.route!=='direct'){const id=owned.rules.find(x=>x.route===r.spec.route).id,a=r.node_before.ingress.diagnostics.rules.find(x=>x.rule_id===id).udp,b=r.node_after.ingress.diagnostics.rules.find(x=>x.rule_id===id).udp;delta={};for(const k of ['received_packets','forwarded_packets','queue_drops','resource_drops','expired_drops']){assert(Number.isFinite(a[k])&&Number.isFinite(b[k])&&b[k]>=a[k]);delta[k]=b[k]-a[k]}}
  let transport;if(r.spec.kind==='udp'&&r.spec.route==='quic'){transport={};const a=r.node_before.ingress.diagnostics.quic,b=r.node_after.ingress.diagnostics.quic;for(const k of ['datagram_sent','datagram_bytes','fallback_sent','fallback_bytes','fallback_size','fallback_other','fallback_errors','receive_drops','target_write_errors']){assert(Number.isFinite(a?.[k])&&Number.isFinite(b?.[k])&&b[k]>=a[k]);transport[k]=b[k]-a[k]}}
  return {spec:r.spec,rep:r.rep,valid:r.valid,offered_input:r.offered_input,stats:r.stats,resources:r.resources,command:r.command,folder:r.folder,raw_sha256:r.raw_sha256,reused_from:r.reused_from,source_record:source,ingress_udp_delta:delta,quic_transport_delta:transport};
 });assert.equal(rows.length,summary.samples);for(let i=0;i<rows.length;i++){assert.deepEqual(rows[i].stats,progress.rows[i].stats);assert.deepEqual(rows[i].resources,progress.rows[i].resources)}
 fs.writeFileSync(path.join(root,run,'measurements.json'),JSON.stringify({phase,completed:rows.length,rows,skipped_conditions:progress.skipped_conditions},null,2)+'\n');
 fs.writeFileSync(path.join(root,run,'measurement-integrity.json'),JSON.stringify({passed:true,source_progress:rows.length?{path:run+'/progress.json',sha256:sha(path.join(root,run,'progress.json'))}:null,source_records:records,compact_sha256:sha(path.join(root,run,'measurements.json')),raw_files_preserved:true,restore_from_git_alone_possible:false},null,2)+'\n');
 console.log(JSON.stringify({passed:true,phase,rows:rows.length,compact:run+'/measurements.json'}));
}
