const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
async function main(){
 const modes=['trace-stages','trace-stages-lowat','trace-stages-lowat256','trace-stages-repeat','trace-stages-lowat-repeat'];
 const overlays=[],proof=[];
 for(const mode of modes){
  const r=read('P03-tcp-'+mode+'-results'),c=read('P03-tcp-'+mode+'-cleanup'),a=read('P03-tcp-'+mode+'-final-audit');assert(r.passed&&c.cleaned&&a.passed&&r.base===c.base&&r.base===a.base);
  const owner=JSON.parse(fs.readFileSync(path.join(r.base,'ownership.json'))),b=JSON.parse(fs.readFileSync(path.join(r.base,'stage-build.json')));
  const checks=await Promise.allSettled([exec(hosts.client,'sha256sum '+['p03_stage_client.py','p03_tcp_snapshot.py'].map(n=>owner.remote+'/'+n).join(' ')),exec(hosts.ingress,'sha256sum '+owner.remote+'/p02_netem.py')]);
  for(const x of checks){assert.equal(x.status,'fulfilled');assert.equal(x.value.code,0,x.value.stderr)}
  const values=Object.fromEntries(checks.flatMap(x=>x.value.stdout.trim().split('\n')).map(l=>{const [sha,file]=l.trim().split(/\s+/);return[path.basename(file),sha]}));
  for(const [file,sha]of Object.entries(values))assert.equal(sha,crypto.createHash('sha256').update(fs.readFileSync(path.join(__dirname,file))).digest('hex'),mode+' remote tool differs: '+file);
  const ov=JSON.parse(fs.readFileSync(b.overlay)).Replace;
  const normalized=Object.fromEntries(Object.entries(ov).map(([original,backing])=>[path.relative(root,original),crypto.createHash('sha256').update(fs.readFileSync(backing,'utf8').replaceAll(b.remote,'<OWNED_TRACE_DIR>')).digest('hex')]));overlays.push({mode,normalized});
  const p={mode,base:r.base,actual_remote_tools:values,overlay_build_sha256:b.sha256,restored_sha256:JSON.parse(fs.readFileSync(path.join(r.base,'stage-restored.json'))).sha256,legacy_manifest_note:'Earlier stage runs list the unused legacy client hash; these actual remote hashes supplement, without rewriting, that historical manifest.'};
  fs.writeFileSync(path.join(r.base,'actual-tool-hashes.json'),JSON.stringify(p,null,2));proof.push(p);
 }
 for(const x of overlays)for(const file of Object.keys(overlays[0].normalized))assert.equal(x.normalized[file],overlays[0].normalized[file],'Instrumentation differs after trace-path normalization: '+file);
 save('P03-stage-tool-validation',{passed:true,proof,overlays,scope:'Same stage instrumentation and actual client/network/socket tools; only socket candidate and per-build trace path differ'});
 console.log(JSON.stringify({passed:true,runs:proof.length,tools_per_run:3,forwarding_sources_unchanged:true}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
