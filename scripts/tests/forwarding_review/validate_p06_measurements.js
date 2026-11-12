const fs=require('fs'),path=require('path'),zlib=require('zlib'),assert=require('assert/strict');
const {root,save}=require('./infra');
function validateRows(rows){
 let partial=0,maxWallGap=0,maxOverrun=0,maxLinuxGap=0,maxClockDrift=0;
 for(const r of rows){
  const minimum=r.measurement_complete===false?1:2;
  const controls=JSON.parse(zlib.gunzipSync(fs.readFileSync(path.join(r.folder,'control.json.gz'))));assert(controls.length>=minimum,'Too few control observations '+r.spec.key);
  for(const x of controls){assert.equal(x.ingress.diagnostics.boot_id,r.before.diagnostics.boot_id);assert.equal(x.egress.diagnostics.boot_id,r.outBefore.diagnostics.boot_id)}
  if(r.spec.route!=='direct')for(const port of r.cfg.ports){
   const applied=r.before.results.find(x=>x.active_port===port);assert(applied&&applied.state==='running','Measured listener not active');
   const a=r.before.diagnostics.rules.find(x=>x.rule_id===applied.rule_id),b=r.after.diagnostics.rules.find(x=>x.rule_id===applied.rule_id);assert(a&&b&&a.instance===b.instance&&a.pool_id===b.pool_id,'Measured rule/pool changed');
  }
  const gaps=controls.slice(1).map((x,i)=>(x.time_ms-controls[i].time_ms)/1000);assert(gaps.every(x=>x>=0),'Controller clock reversed '+r.spec.key);maxWallGap=Math.max(maxWallGap,...gaps);
  // SSH/API observations can finish after traffic ends; they are not the client clock.
  for(const role of ['master','ingress','egress','target','client']){
   const samples=zlib.gunzipSync(fs.readFileSync(path.join(r.folder,role+'.ndjson.gz'))).toString().trim().split('\n').map(JSON.parse);assert(samples.length>=minimum);
   const sg=samples.slice(1).map((x,i)=>x.monotonic-samples[i].monotonic),drift=Math.abs((samples.at(-1).time_ms-samples[0].time_ms)/1000-(samples.at(-1).monotonic-samples[0].monotonic));
   assert(sg.every(x=>x>0&&x<2.5)&&drift<1,'Linux sampler continuity/clock drift '+role+' '+r.spec.key);maxLinuxGap=Math.max(maxLinuxGap,...sg);maxClockDrift=Math.max(maxClockDrift,drift);
  }
  if(r.measurement_complete===false){assert(r.stopped_by_guard&&fs.existsSync(path.join(r.folder,'partial-progress.json'))&&!r.qualified);partial++;continue}
  const raw=JSON.parse(fs.readFileSync(path.join(r.folder,'stdout.json')));assert.deepEqual(raw,r.measured);assert.deepEqual(raw.config,r.cfg);assert(raw.received<=raw.sent&&!raw.corrupt&&!raw.duplicate);
  const expected=r.cfg.seconds+(r.cfg.kind==='udp'?3:r.cfg.flows/r.cfg.ramp_per_second),over=raw.elapsed_seconds-expected;
  const idleTail=r.cfg.kind==='udp'?Math.max(0,r.cfg.flows/r.cfg.pps-3):0;assert(over>=-.1&&over<idleTail+3,'Unexpected client process duration '+r.spec.key);maxOverrun=Math.max(maxOverrun,over);
  if(r.cfg.kind==='udp'){assert.equal(raw.rtt_ms.samples,raw.received);assert(Math.abs(raw.actual_send_pps-raw.sent/r.cfg.seconds)<1e-6);assert(Math.abs(r.loss_percent-(raw.sent-raw.received)*100/raw.sent)<1e-6)}
  else if(r.qualified)assert(raw.opened===r.cfg.flows&&raw.hold_min_active===r.cfg.flows&&!raw.socket_errors&&raw.rtt_ms.samples>0);
  for(const role of ['master','ingress','egress','target','client'])assert(fs.statSync(path.join(r.folder,role+'.ndjson.gz')).size>0);
 }
 return {passed:true,rows:rows.length,partial_guard_observations:partial,max_controller_gap_seconds:maxWallGap,max_linux_sampler_gap_seconds:maxLinuxGap,max_linux_wall_monotonic_drift_seconds:maxClockDrift,max_client_duration_overrun_seconds:maxOverrun,duration_note:'Low-rate UDP task exit can include an idle wait for the next source scheduling slot after the send deadline; packet generation still stops at configured seconds, receive deadline stays seconds+3. Process elapsed is not the traffic window.',controller_note:'SSH/API snapshots include collection overhead and may complete after the client exits; client elapsed and Linux sampler continuity are independently checked.'};
}
if(require.main===module){const phase=process.argv[2];assert(['pilot','udp','tcp','admission'].includes(phase));const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),r=JSON.parse(fs.readFileSync(path.join(d,'P06-'+phase+'-results.json')));assert(r.passed);const proof={...validateRows(r.rows),phase,base:r.base};save('P06-'+phase+'-measurement-validation',proof);console.log(JSON.stringify(proof))}
module.exports={validateRows};
