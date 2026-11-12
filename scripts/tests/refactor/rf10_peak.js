// Current-lab adapter: reuse the existing iperf matrix/parser, normalizer,
// sampler and NIC guard. Historical P05 CLI/default evidence stays unchanged.
const fs=require('fs'),path=require('path'),zlib=require('zlib'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,upload,sha,createRun,snapshotLab}=require('./support');
const {parse,core}=require('../forwarding_review/run_p05');
const {deriveRow}=require('../forwarding_review/normalize_p01_results');
const {offeredInput,resources,sampleEvidenceName,extendedCases,iperfArgs,directionMetrics}=require('./rf10_peak_metrics');
const {login,request}=require('../forwarding_review/api'),{settleTraffic}=require('../forwarding_review/settle_traffic'),nic=require('../forwarding_review/nic_health');
const read=p=>JSON.parse(fs.readFileSync(path.join(root,p))),delay=ms=>new Promise(r=>setTimeout(r,ms));
const phase=process.argv[2];assert(['calibration','core','directions','packet-calibration','packets','udp-once','current'].includes(phase),'Expected calibration|core|directions|packet-calibration|packets|udp-once');
const current=phase==='current',single=phase==='udp-once'||current,task=current?'HP06':single?'HP02':'RF10',repetitions=current?Number(process.argv[5]||1):single?1:3;
 assert(Number.isInteger(repetitions)&&repetitions>=1&&repetitions<=3);
 const httpIdle=current&&process.argv[4]==='http-idle';
 const condition=current?(httpIdle?'tcp1':process.argv[4]||'udp1'):null;if(current)assert(['tcp1','tcp4','udp1','udp100','udp350','udp-batch','tcp-batch','transport-batch'].includes(condition));
const singleRoute=single?(process.argv[3]||'tls_simple'):null;
if(single)assert((current?['direct','tls_simple','http','quic','ws']:['tls_simple','http','quic','ws']).includes(singleRoute));
if(httpIdle)assert(singleRoute==='http'&&repetitions===1);

async function main(){
 const poolSize=Number(process.env.HP06_POOL_SIZE||4);assert([1,4].includes(poolSize)&&(!current?poolSize===4:true));
 const tcRelease=current&&process.env.TC_CURRENT_RELEASE;
 const ubRelease=tcRelease||current&&process.env.UB_CURRENT_RELEASE;
 if(ubRelease)assert(/^docs\/refactor\/HP06\/[0-9TZ-]+-[0-9a-f]{6}$/.test(ubRelease));
 const previousRun=ubRelease||read(current?'docs/refactor/HP05/final-latest.json':single?'docs/refactor/HP02/final-latest.json':'docs/refactor/RF10/latest.json').run,previous=read(previousRun+'/summary.json');let freeze;const profile=current&&process.env.HP06_PROFILE_MANIFEST?require('./hp06_profile_hook').load(process.env.HP06_PROFILE_MANIFEST,previous.node_sha256):null;const legacyFile=current&&process.env.PRE_REFACTOR_MANIFEST;
 if(legacyFile)assert(/^docs\/refactor\/HP06\/[0-9TZ-]+-[0-9a-f]{6}\/legacy-version.json$/.test(legacyFile));
 const legacy=legacyFile?read(legacyFile):null;
 if(legacy){assert(legacy.purpose==='user-authorized-pre-refactor-once'&&legacy.reference_release===ubRelease&&!profile);const rf00=read(read('docs/refactor/RF00/latest.json').run+'/baseline.json');assert.equal(legacy.node_sha256,rf00.artifacts.node_linux);assert.equal(sha(path.join(root,legacy.binary)),legacy.node_sha256);}
 const activeSHA=legacy?legacy.node_sha256:profile?profile.sha256:previous.node_sha256;const activeHash=role=>(legacy&&['ingress','egress','target'].includes(role)||profile&&['ingress','egress'].includes(role))?activeSHA:previous.node_sha256;
 if(httpIdle)assert(tcRelease&&previous.substep==='TC-followup-http-ready'&&poolSize===4&&!profile&&!legacy);
 if(ubRelease){
  assert(previous.passed&&previous.task==='HP06'&&(tcRelease?['TC-final','TC-followup-ws-buffer','TC-followup-http-ready'].includes(previous.substep):previous.substep==='UB06'));
  assert(!profile||(tcRelease&&profile.purpose==='tc-quic-tcp'&&condition==='tcp1'&&singleRoute==='quic'),'Production performance matrix cannot use profile overlays');
  const release=read(previousRun+'/release.json'),cleanup=read(previousRun+'/cleanup.json');
  assert(cleanup.cleaned&&cleanup.accepted&&!cleanup.rollback_performed);
  for(const p of ['guard-audit','runtime-audit'])assert(read(previousRun+'/'+p+'.json').passed);
  for(const p of ['deployed-payload','deployed-halfclose','deployed-billing'])assert(read(previousRun+'/'+p+'.json').passed);
  previous.master_sha256=release.master_sha256;
  freeze={sources:release.sources,artifacts:[
   {path:'release/bin/node_linux',sha256:release.node_sha256},{path:'release/bin/node.exe',sha256:release.windows_node_sha256},
   {path:'release/dist/deploy_pkg.tar.gz',sha256:release.package_sha256},{path:'release/bin/master_linux',sha256:release.master_sha256},{path:'release/bin/master.exe',sha256:release.master_windows_sha256}]};
 }else if(single){
  assert(previous.passed&&previous.task===(current?'HP05':'HP02')&&read(previousRun+'/acceptance.json').passed);
  const release=read(previous.release_run+'/release.json'),baseline=read(previous.baseline_run+'/baseline.json');
  freeze={sources:[...new Map([...release.sources,...read(previousRun+'/dependency-audit.json').files].map(s=>[s.path,s])).values()],artifacts:[
   {path:'release/bin/node_linux',sha256:previous.node_sha256},{path:'release/bin/node.exe',sha256:release.windows_node_sha256},
   {path:'release/dist/deploy_pkg.tar.gz',sha256:release.package_sha256},...(current?[{path:'release/bin/master_linux',sha256:previous.master_sha256},{path:'release/bin/master.exe',sha256:release.master_windows_sha256}]:baseline.artifacts.filter(a=>a.path.includes('master')))]};
 }else{freeze=read(previousRun+'/freeze.json');assert(previous.passed&&previous.substep==='RF10a'&&read(previousRun+'/acceptance.json').passed)}
 for(const row of [...freeze.sources,...freeze.artifacts])assert.equal(sha(path.join(root,row.path)),row.sha256,'Frozen source/artifact changed');
 const run=createRun(task),before=await snapshotLab(),network=await nic.capture(),base=before.find(h=>h.role==='master').database;
 assert.equal(nic.changes(network,network).length,0);assert.equal(base.rules.length,8);assert.equal(base.review_users+base.review_rules+base.pending_inbox,0);
 const live=rows=>{for(const h of rows){const b=before.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);if(h.role!=='client'){assert(h.active);assert.equal(h.pid,b.pid);assert.equal(h.sha256,h.role==='master'?previous.master_sha256:activeHash(h.role))}}const d=rows.find(h=>h.role==='master').database;for(const k of ['groups_hash','schema_hash'])assert.equal(d[k],base[k]);for(const r of base.rules)assert.equal(d.rules.find(x=>x.id===r.id)?.definition_hash,r.definition_hash)};
 live(before);for(const h of before)assert(!h.running_review_units.length&&!h.review_firewall_tables.length);
 let cases=current?(['udp100','udp350'].includes(condition)?[{key:singleRoute+'-udp1-'+(condition==='udp350'?'350M':'100M'),route:singleRoute,kind:'udp',parallel:1,rate:condition==='udp350'?350000000:100000000,length:1400,clientCPU:1}]:core.filter(s=>s.route===singleRoute&&(condition.startsWith('tcp')?s.kind==='tcp'&&s.parallel===Number(condition.slice(3)):s.kind==='udp'&&s.parallel===1&&s.rate===0)).map(s=>({...s,clientCPU:1}))):single?core.filter(s=>s.route===singleRoute&&s.kind==='udp'&&s.parallel===1&&s.rate===0).map(s=>({...s,clientCPU:1})):['calibration','core'].includes(phase)?core.filter(s=>phase==='calibration'?s.route==='direct':!['direct','single'].includes(s.route)).map(s=>({...s,clientCPU:1})):extendedCases(phase),calibrationRun=null,skipped=[];
 if(current&&condition==='udp-batch'){
  assert(ubRelease,'UDP batch validation requires an accepted UB release');
  cases=['direct','tls_simple','http','quic','ws'].map(route=>({key:route+'-udp1-350M',route,kind:'udp',parallel:1,rate:350000000,length:1400,clientCPU:1}))
   .concat(['direct','tls_simple','http','quic','ws'].map(route=>({key:route+'-udp4-1G',route,kind:'udp',parallel:4,rate:250000000,length:1400,clientCPU:1})));
 }
 if(current&&condition==='tcp-batch'){assert(ubRelease&&!legacy&&poolSize===4,'Current TCP matrix requires accepted current release and original pool4');cases=['direct','tls_simple','http','quic','ws'].flatMap(route=>[1,4].map(parallel=>({key:route+'-tcp'+parallel,route,kind:'tcp',parallel,clientCPU:1})));}
 if(current&&condition==='transport-batch'){
  assert(tcRelease&&!profile&&!legacy&&poolSize===4&&repetitions===1);
  cases=['direct','tls_simple','http','quic','ws'].flatMap(route=>[
   ...[1,4].map(parallel=>({key:route+'-tcp'+parallel,route,kind:'tcp',parallel,clientCPU:1})),
   ...[1,4].map(parallel=>({key:route+'-udp'+parallel,route,kind:'udp',parallel,rate:parallel===1?350000000:250000000,length:1400,clientCPU:1}))
  ]).concat(['tls_simple','http','ws'].map(route=>({key:route+'-tcp1-reverse',route,kind:'tcp',parallel:1,direction:'reverse',clientCPU:1})));
 }
 if(['directions','packet-calibration','packets'].includes(phase)){const p=read('docs/refactor/RF10/peak-core-latest.json').run,s=read(p+'/summary.json');assert(s.passed&&read(p+'/cleanup.json').cleaned);assert.equal(s.node_sha256,previous.node_sha256);assert.equal(s.master_sha256,previous.master_sha256);assert.equal(nic.changes(read(p+'/nic-after.json').rows,network).length,0)}
 if(phase==='core'){
  calibrationRun=read('docs/refactor/RF10/peak-calibration-latest.json').run;const c=read(calibrationRun+'/summary.json');assert(c.passed&&c.phase==='calibration'&&read(calibrationRun+'/cleanup.json').cleaned);assert.equal(c.node_sha256,previous.node_sha256);assert.equal(c.master_sha256,previous.master_sha256);
  assert.equal(nic.changes(read(calibrationRun+'/nic-after.json').rows,network).length,0);
  if(!c.fixed_1g_input_valid){skipped=cases.filter(s=>s.kind==='udp'&&s.parallel===4).map(spec=>({spec,reason:'Direct calibration failed predeclared 1Gbps input gate; formal fixed-input condition stopped'}));cases=cases.filter(s=>s.kind!=='udp'||s.parallel!==4)}
 }
 if(phase==='packets'){
  calibrationRun=read('docs/refactor/RF10/peak-packet-calibration-latest.json').run;const c=read(calibrationRun+'/summary.json'),m=read(calibrationRun+'/manifest.json'),p=read(calibrationRun+'/progress.json');assert(c.passed&&c.phase==='packet-calibration'&&read(calibrationRun+'/cleanup.json').cleaned);assert.equal(c.node_sha256,previous.node_sha256);assert.equal(c.master_sha256,previous.master_sha256);assert.equal(nic.changes(read(calibrationRun+'/nic-after.json').rows,network).length,0);
  const eligible=new Set();for(const s of m.cases){const group=p.rows.filter(r=>r.spec.key===s.key);assert(group.length===3&&group.every(r=>r.valid));if(group.every(r=>r.offered_input.valid))eligible.add(s.length)}
  skipped=cases.filter(s=>!eligible.has(s.length)).map(spec=>({spec,reason:'Direct packet-length calibration failed 100Mbps input gate; corresponding formal QUIC condition stopped'}));cases=cases.filter(s=>eligible.has(s.length));
 }
 run.write('manifest',{phase,previous_run:previousRun,calibration_run:calibrationRun,node_sha256:activeSHA,baseline_node_sha256:previous.node_sha256,diagnostic_only:!!profile,pre_refactor:!!legacy,legacy_manifest:legacyFile||null,master_sha256:previous.master_sha256,cases,skipped_conditions:skipped,repetitions,order:condition==='transport-batch'?'one TC candidate TCP/UDP1/4 round, direct+four protocols, plus three reverse TCP samples':condition==='tcp-batch'?'one current TCP round: direct + four tunnel protocols, 1/4 business streams; four prewarmed physical slots':condition==='udp-batch'?'one current candidate round: direct + four protocols, UDP1/UDP4; invalid inputs remain observational':single?'one UDP condition, one run':'rep1 all conditions, rep2 all, rep3 all',steady_seconds:30,omit_seconds:3,udp_input_fraction_min:.95,udp_input_fraction_max:1.05,node_rss_stop_bytes:1024**3,pool:{size:poolSize,mode:'auto',prewarm:true},original:before,network,helpers:['scripts/tests/refactor/rf10_peak.js','scripts/tests/refactor/rf10_peak_metrics.js','scripts/tests/forwarding_review/run_p05.js','scripts/tests/forwarding_review/normalize_p01_results.js','scripts/tests/forwarding_review/perf_sampler.py'].map(p=>({path:p,sha256:sha(path.join(root,p))}))});
 const remote='/opt/nyanpass/review-tests/'+task+'/'+run.id,units=new Map(),rules=[],rows=[],toolchain=[];let token,user,accepted=false,cancelled=false;
 process.on('SIGINT',()=>{cancelled=true});process.on('SIGTERM',()=>{cancelled=true});
 const checked=async(role,cmd,input)=>{const r=await exec(hosts[role],cmd,input);if(r.code!==0){const p=path.join(run.raw,'remote-failure-'+role+'.json');fs.writeFileSync(p,JSON.stringify(r,null,2));throw Error(role+' peak command failed; inspect '+run.relative(p))}return r};
 const call=(method,p,body)=>request(token,method,p,body),status=id=>call('GET','/admin/devicegroup/'+id+'/rule_status');
 const ownership=()=>run.write('ownership',{remote,user_id:user?.id,rules,units:[...units.values()]});
 const poolSnapshot=(s,rule)=>{const r=s.diagnostics.rules.find(r=>r.rule_id===rule.id),p=s.diagnostics.pools.find(p=>p.id===r?.pool_id);assert(p&&p.slots.length===4&&p.slots.every(slot=>slot.connected));return {instance:r.instance,pool_id:p.id,slots:p.slots};};
 async function until(fn,label){const deadline=Date.now()+60000;while(Date.now()<deadline){const v=await fn();if(v)return v;assert(!cancelled,'Peak interrupted');await delay(300)}throw Error(label)}
 async function ready(rule,freshAfter=0){return until(async()=>{const s=await status(10);return !s.pending&&s.plan_phase==='applied'&&s.desired_version===s.applied_version&&s.diagnostics?.enabled&&(legacy?(!s.diagnostics.collection||!s.diagnostics.collection.stale):(s.diagnostics.collection?.available&&!s.diagnostics.collection.stale))&&s.diagnostics.sampled_at_ms>freshAfter&&(!rule||s.results.some(r=>r.rule_id===rule.id&&r.state==='running'))&&s},'Ingress did not converge')}
 async function stop(role,unit){await exec(hosts[role],'systemctl stop '+unit);units.delete(role+'|'+unit);ownership()}
 async function start(role,unit,seconds,args){units.set(role+'|'+unit,{role,unit});ownership();return checked(role,`systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=${seconds} ${args}`)}
 async function pauseAll(){for(const r of rules){await call('POST','/user/forward/'+r.id,{paused:true});r.paused=true}await ready()}
 async function pools(rule,after){
  let identity=null,sequence=null,stable=0;
  return until(async()=>{
   const s=await ready(rule,after),r=s.diagnostics.rules.find(r=>r.rule_id===rule.id),p=s.diagnostics.pools.find(p=>p.id===r?.pool_id);
   const valid=p&&p.slots.length===poolSize&&p.prewarm&&p.warmup_finished&&p.slots.every(s=>s.connected)&&p.udp_mode===(rule.route==='quic'?'auto':'stream');
   if(!tcRelease)return valid&&s;
   const next=JSON.stringify([r?.instance,p?.id]),seq=s.diagnostics.collection.sequence;
   if(!valid||r.state!=='running'){identity=null;stable=0;return false}
   if(next!==identity){identity=next;sequence=seq;stable=1;return false}
   if(seq!==sequence){sequence=seq;stable++}
   return stable>=3&&s;
  },'Expected '+poolSize+'-slot prewarmed physical pool not stable')
 }
 try{
  for(const [role,host]of Object.entries(hosts)){
   await checked(role,'mkdir -p '+remote);await upload(host,path.join(root,'scripts/tests/forwarding_review/perf_sampler.py'),remote+'/perf_sampler.py');
   const p=await checked(role,'python3 -',"import os,json,shutil,hashlib,subprocess\np=shutil.which('iperf3')\nprint(json.dumps({'hz':os.sysconf('SC_CLK_TCK'),'iperf_version':subprocess.check_output([p,'--version'],text=True).splitlines()[0] if p else None,'iperf_sha256':hashlib.sha256(open(p,'rb').read()).hexdigest() if p else None}))\n");toolchain.push({role,...JSON.parse(p.stdout)});
  }
  for(const role of ['client','target'])assert(/^iperf 3\.12(?:\s|$)/.test(toolchain.find(x=>x.role===role).iperf_version),'Original iperf3 version changed');run.write('tools',{rows:toolchain});
  if(!single&&process.argv[3]){
   const resume=process.argv[3];assert(/^docs\/refactor\/RF10\/[0-9TZ-]+-[0-9a-f]{6}$/.test(resume));assert.equal(phase,'calibration');const m=read(resume+'/manifest.json');assert.equal(m.phase,phase);assert.equal(read(resume+'/failure.json').error,'Invalid evidence name');assert(read(resume+'/cleanup.json').cleaned&&read(resume+'/failure-runtime-audit.json').passed);
   assert.equal(m.node_sha256,previous.node_sha256);assert.equal(m.master_sha256,previous.master_sha256);assert.equal(nic.changes(m.network,network).length,0);for(const h of before){const b=m.original.find(x=>x.role===h.role);assert.equal(h.boot_id,b.boot_id);if(h.role!=='client'){assert.equal(h.pid,b.pid);assert.equal(h.sha256,b.sha256)}}
   assert.deepEqual(toolchain,read(resume+'/tools.json').rows);for(const s of m.helpers.filter(s=>s.path!=='scripts/tests/refactor/rf10_peak.js'))assert.equal(sha(path.join(root,s.path)),s.sha256);
   for(const row of read(resume+'/progress.json').rows){assert(row.valid&&cases.some(s=>JSON.stringify(s)===JSON.stringify(row.spec)));assert.equal(sha(path.join(root,row.folder,'client.stdout.json')),row.raw_sha256);assert.equal(nic.changes(read(row.folder+'/nic-before.json'),read(row.folder+'/nic-after.json')).length,0);rows.push({...row,reused_from:resume})}
   run.write('resume',{passed:true,from:resume,reused_samples:rows.length,reason:'Only evidence-name persistence fix; unchanged Go/artifacts, iperf tools/parser/sampler, host boot/PID and NIC; incomplete fourth sample is not reused'});
  }
  token=await login();await ready();
  if(cases.some(s=>s.route!=='direct')){
   user=await call('PUT','/admin/user',{username:'review_'+task+'_peak_'+run.id});ownership();await call('POST','/admin/user/'+user.id,{traffic_enable:0,speed_limit:0,connection_limit:0,ip_limit:0});
   for(const [i,route]of [...new Set(cases.filter(s=>s.route!=='direct').map(s=>s.route))].entries()){const r=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_'+task+'_peak_'+route,device_group_in:10,device_group_out:20,listen_port:19181+i,protocol:'all',target_host:hosts.target,target_port:5201,tunnel_type:route,paused:true});rules.push({id:r.id,route,port:19181+i,paused:true});ownership()}
   await ready();
  }
  for(let rep=1;rep<=repetitions;rep++)for(const [index,spec]of cases.entries()){
   if(rows.some(r=>r.rep===rep&&r.spec.key===spec.key))continue;
   assert(!cancelled&&!fs.existsSync(path.join(run.evidence,'CANCEL')),'Peak interrupted');await pauseAll();const rule=rules.find(r=>r.route===spec.route),folder=path.join(run.raw,spec.key,'r'+rep);fs.mkdirSync(folder,{recursive:true});
   let idleEvidence;
   if(rule){await call('POST','/user/forward/'+rule.id,{paused:false});rule.paused=false;await ready(rule);if(!single){const key=crypto.randomBytes(5).toString('hex'),u='nyanpass-review-rf10-w-'+key;units.set('client|'+u,{role:'client',unit:u});ownership();const warm=await checked('client',`systemd-run --quiet --wait --pipe --collect --unit=${u} --property=RuntimeMaxSec=15 iperf3 -c ${hosts.ingress} -p ${rule.port} -t 1 -P 4 -A 1 -J --get-server-output --connect-timeout 5000`);await stop('client',u);fs.writeFileSync(path.join(folder,'warmup.json'),warm.stdout);assert(!JSON.parse(warm.stdout).error)}const old=(await ready(rule)).diagnostics.sampled_at_ms;const stable=await pools(rule,old);
    if(httpIdle){const start=Date.now(),idleBefore=poolSnapshot(stable,rule);assert(idleBefore.slots.every(s=>s.opens===0&&s.dials===1),'Expected unused fresh pool');await delay(11000);const idleAfter=poolSnapshot(await ready(rule,Date.now()),rule);assert.deepEqual(idleAfter,idleBefore,'Unused HTTP slots changed during idle');idleEvidence={idle_ms:Date.now()-start,before:idleBefore,after_idle:idleAfter};run.write('http-idle',{...idleEvidence,idle_passed:true});}
   }
   const a=await ready(rule),b=await status(20),beforeRule=a.diagnostics.rules.find(r=>r.rule_id===rule?.id),nicBefore=await nic.capture();assert.equal(nic.changes(network,nicBefore).length,0);run.write('active',{phase,spec,rep,index,folder:run.relative(folder)});
   const key=crypto.randomBytes(5).toString('hex'),sampleUnits=[];
   const launched=await Promise.allSettled(Object.keys(hosts).map(async role=>{const unit='nyanpass-review-rf10-s-'+key+'-'+role,file=remote+'/'+key+'-'+role+'.jsonl';sampleUnits.push({role,unit,file});await start(role,unit,60,`/usr/bin/python3 ${remote}/perf_sampler.py ${file} 50 ${role}`)}));for(const x of launched)if(x.status==='rejected')throw x.reason;
   const clientUnit='nyanpass-review-rf10-c-'+key,args=iperfArgs(spec,rule?hosts.ingress:hosts.target,rule?rule.port:5201);
   let watching=true,watchError=null;const control=[];const watch=(async()=>{while(watching){try{assert(!cancelled&&!fs.existsSync(path.join(run.evidence,'CANCEL')),'Peak interrupted');const x=await status(10),y=await status(20);assert.equal(x.diagnostics.boot_id,a.diagnostics.boot_id);assert.equal(y.diagnostics.boot_id,b.diagnostics.boot_id);for(const s of [x,y])assert(s.diagnostics.process?.rss_bytes>0&&s.diagnostics.process.rss_bytes<1024**3,'Node RSS unavailable or safety guard reached');control.push({time_ms:Date.now(),ingress:x,egress:y})}catch(e){watchError=e;await exec(hosts.client,'systemctl stop '+clientUnit);return}if(watching)await delay(3000)}})();
   units.set('client|'+clientUnit,{role:'client',unit:clientUnit});ownership();let result;const profileJob=profile?profile.start(run,spec,key):null;
   try{result=await exec(hosts.client,`systemd-run --quiet --wait --pipe --collect --unit=${clientUnit} --property=RuntimeMaxSec=45 ${args.join(' ')}`)}finally{watching=false;await watch;await stop('client',clientUnit);for(const s of sampleUnits)await stop(s.role,s.unit)}
   fs.writeFileSync(path.join(folder,'client.stdout.json'),result.stdout);fs.writeFileSync(path.join(folder,'client.stderr.txt'),result.stderr||'');fs.writeFileSync(path.join(folder,'control.json.gz'),zlib.gzipSync(JSON.stringify(control)));
   const resourceRows=[];const captured=await Promise.allSettled(sampleUnits.map(async s=>{const r=await checked(s.role,'cat '+s.file);fs.writeFileSync(path.join(folder,s.role+'.ndjson.gz'),zlib.gzipSync(r.stdout));const samples=r.stdout.trim().split(/\r?\n/).filter(Boolean).map(l=>JSON.parse(l));resourceRows.push({role:s.role,...resources(samples,toolchain.find(t=>t.role===s.role).hz)})}));for(const x of captured)if(x.status==='rejected')throw x.reason;
   if(profileJob)await profile.finish(profileJob,run,spec);if(watchError)throw watchError;assert.equal(result.code,0);const raw=JSON.parse(result.stdout);assert(!raw.error,raw.error);const stats=directionMetrics(raw,spec,parse(raw)),derived=deriveRow({folder,spec,stats}),input=offeredInput(raw,spec),fresh=await ready(rule,(await ready(rule)).diagnostics.sampled_at_ms),outAfter=await status(20),afterRule=fresh.diagnostics.rules.find(r=>r.rule_id===rule?.id),nicAfter=await nic.capture();
   assert.equal(nic.changes(nicBefore,nicAfter).length,0);assert.equal(fresh.diagnostics.boot_id,a.diagnostics.boot_id);assert.equal(outAfter.diagnostics.boot_id,b.diagnostics.boot_id);if(rule){assert.equal(afterRule?.instance,beforeRule?.instance);assert.equal(afterRule?.pool_id,beforeRule?.pool_id)}live(await snapshotLab());
   if(idleEvidence){const afterTraffic=poolSnapshot(fresh,rule);assert(afterTraffic.slots.every(s=>s.dials===1));assert(afterTraffic.slots.some(s=>s.opens>0)&&stats.receiver_mbps>0);run.write('http-idle',{...idleEvidence,after_traffic:afterTraffic,receiver_mbps:stats.receiver_mbps,passed:true});}
   const row={spec,rep,valid:true,offered_input:input,stats:derived.stats,derivation:derived,resources:resourceRows,command:args,folder:run.relative(folder),raw_sha256:sha(path.join(folder,'client.stdout.json')),node_before:{ingress:a,egress:b},node_after:{ingress:fresh,egress:outAfter}};run.write(sampleEvidenceName(spec.key,rep),row);fs.writeFileSync(path.join(folder,'nic-before.json'),JSON.stringify(nicBefore));fs.writeFileSync(path.join(folder,'nic-after.json'),JSON.stringify(nicAfter));rows.push(row);run.write('progress',{phase,completed:rows.length,total:cases.length*repetitions,rows,skipped_conditions:skipped});run.note({phase,completed:rows.length,total:cases.length*repetitions,key:spec.key,rep,tx_mbps:stats.sender_mbps,rx_mbps:stats.receiver_mbps,loss_percent:derived.stats.lost_percent,input_valid:input.valid});
   if(rule){await call('POST','/user/forward/'+rule.id,{paused:true});rule.paused=true;await ready();await settleTraffic([rule.id])}
  }
  accepted=true;
 }catch(e){run.write('failure',{passed:false,error:e.message,completed:rows.length});throw e}
 finally{
  const errors=[];for(const {role,unit}of [...units.values()])try{await stop(role,unit)}catch(e){errors.push('unit cleanup failed')}
  if(token)try{await pauseAll();if(rules.length)await settleTraffic(rules.map(r=>r.id))}catch(e){errors.push('pause/accounting cleanup failed')}
  for(const r of rules)try{await call('DELETE','/user/forward/'+r.id)}catch(e){errors.push('rule cleanup failed')}
  if(user)try{await call('DELETE','/admin/user',{ids:[user.id]})}catch(e){errors.push('user cleanup failed')}
  if(token)try{await call('POST','/auth/logout')}catch(e){errors.push('logout failed')}
  run.write('cleanup',{cleaned:!errors.length,accepted,errors});if(errors.length)throw Error(errors.join('; '));
 }
 const after=await snapshotLab();live(after);const db=after.find(h=>h.role==='master').database;assert.equal(db.rules_hash,base.rules_hash);assert.equal(db.review_users+db.review_rules+db.pending_inbox,0);for(const h of after){assert(!h.running_review_units.length&&!h.review_firewall_tables.length);assert(h.journal_watermarks.every(j=>!j.pending_bytes&&!j.backlog_bytes))}for(const row of [...freeze.sources,...freeze.artifacts])assert.equal(sha(path.join(root,row.path)),row.sha256);const nicAfter=await nic.capture();assert.equal(nic.changes(network,nicAfter).length,0);run.write('nic-after',{passed:true,rows:nicAfter});run.write('runtime-audit',{passed:true,hosts:after,original_rules:8,processes_config_nic_unchanged:true});
 const fixed=rows.filter(r=>r.offered_input.fixed_rate),fixedValid=fixed.length>0&&fixed.every(r=>r.offered_input.valid);run.write('summary',{passed:true,task,substep:legacy?'RF00-pre-refactor-performance':current?'HP06-current-perf':single?'HP02-udp-once':'RF10b-'+phase,phase,substep_complete:phase.endsWith('calibration')||!skipped.length,whole_task_complete:false,previous_run:previousRun,calibration_run:calibrationRun,node_sha256:activeSHA,baseline_node_sha256:previous.node_sha256,diagnostic_only:!!profile,pre_refactor:!!legacy,legacy_manifest:legacyFile||null,master_sha256:previous.master_sha256,samples:rows.length,repetitions,pool_size:poolSize,fixed_1g_input_valid:['calibration','core'].includes(phase)?fixedValid:null,fixed_input_valid:fixed.length?fixedValid:null,skipped_conditions:skipped,original_rules:8,windows_test_executables_run:false,scope:condition==='transport-batch'?'One TC candidate TCP/UDP round; direct+four protocols, 1/4 business streams and three reverse TCP samples; pool4; not maximum-capacity or soak certification':condition==='tcp-batch'?'One current physical tunnel TCP round; direct + TLS/HTTP/QUIC/WS, 1/4 streams, original four prewarmed physical slots; not UDP, reverse/bidir, peak-capacity or soak certification':legacy?'One authorized pre-refactor Node UDP round; existing Master fixed; same 350M single and total 1G four-flow; invalid inputs observational':condition==='udp-batch'?'One final UB candidate UDP round; 350M single and 1G four-flow offered-input gates reported separately; no A/B, invalid samples observational only':single?'One accepted current candidate condition; declared input and repetitions; no A/B or capacity claim':phase==='directions'?'Direct and four-protocol TCP reverse and bidirectional; separate per-direction receiver metrics':phase==='packet-calibration'||phase==='packets'?'100Mbps application packet sizes at fixed MTU1500; not runtime MTU change; input failures remain unresolved':phase==='calibration'?'Direct original endpoints; no forwarding-capacity claim':'Four protocols, upstream TCP and UDP1400; declared skipped inputs remain unresolved'});
 fs.writeFileSync(path.join(root,'docs/refactor',task,'peak-'+(condition==='transport-batch'?'tc-transport':condition==='tcp-batch'?'tcp-current':legacy?'pre-refactor':phase)+(poolSize===1?'-pool1':'')+'-latest.json'),JSON.stringify({run:run.relative(run.evidence)},null,2)+'\n');run.note({passed:true,phase,samples:rows.length,fixed_input_valid:fixed.length?fixedValid:null,evidence:run.relative(run.evidence)});
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
