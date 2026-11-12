// Shared, bounded output for RF tasks. Credentials remain in the existing lab helper.
const fs=require('fs'),path=require('path'),crypto=require('crypto'),cp=require('child_process');
const {root,hosts,exec,upload}=require('../forwarding_review/infra');
const taskPattern=/^(?:RF|HP)\d{2}$/;
const sha=p=>crypto.createHash('sha256').update(fs.readFileSync(p)).digest('hex');
function createRun(task){
 if(!taskPattern.test(task))throw Error('Invalid refactor task');
 const id=new Date().toISOString().replace(/[:.]/g,'-')+'-'+crypto.randomBytes(3).toString('hex');
 const evidence=path.join(root,'docs/refactor',task,id),raw=path.join(root,'release/bin/refactor',task,id);
 fs.mkdirSync(evidence,{recursive:true});fs.mkdirSync(raw,{recursive:true});
 const write=(name,value)=>{if(!/^[a-z0-9-]+$/.test(name))throw Error('Invalid evidence name');fs.writeFileSync(path.join(evidence,name+'.json'),JSON.stringify(value,null,2)+'\n')};
 const relative=p=>path.relative(root,p).replaceAll('\\','/');
 const note=value=>console.log(JSON.stringify(value));
 const local=(name,command,args,options={})=>{
  const r=cp.spawnSync(command,args,{cwd:root,encoding:'utf8',windowsHide:true,timeout:180000,maxBuffer:32*1024*1024,...options});
  const file=path.join(raw,name+'.log');fs.writeFileSync(file,(r.stdout||'')+(r.stderr||'')+(r.error?'\n'+r.error.message:''));
  if(r.error||r.status!==0)throw Error(name+' failed; inspect '+relative(file));
  return r.stdout;
 };
 return {task,id,evidence,raw,write,relative,note,local};
}
function median(values){const a=[...values].sort((a,b)=>a-b);return a.length%2?a[(a.length-1)/2]:(a[a.length/2-1]+a[a.length/2])/2}
function assessFixedRate(rows,targetMbps){
 if(!Number.isFinite(targetMbps)||targetMbps<=0)throw Error('Invalid offered-rate target');
 const reasons=[];
 for(const r of rows){if(!['A','B'].includes(r.version)||!Number.isFinite(r.sender_mbps)||r.sender_mbps<targetMbps*.95||r.sender_mbps>targetMbps*1.05)reasons.push('offered-input-outside-declared-range')}
 const groups=['A','B'].map(v=>rows.filter(r=>r.version===v).map(r=>r.sender_mbps));
 if(groups.some(g=>!g.length))reasons.push('missing-version');
 if(!reasons.length&&Math.abs(median(groups[1])/median(groups[0])-1)>.02)reasons.push('version-offered-input-differs');
 return {valid:reasons.length===0,reasons:[...new Set(reasons)],target_mbps:targetMbps};
}
async function linuxTests(run,packages,filter,options={}){
 if(!/^[a-zA-Z0-9_.*|^$()+?-]+$/.test(filter))throw Error('Invalid fixed test filter');
 const remote='/opt/nyanpass/review-tests/'+run.task+'/'+run.id,rows=[];
 const mkdir=await exec(hosts.ingress,'mkdir -p '+remote);if(mkdir.code!==0)throw Error('Test directory setup failed');
 for(const pkg of packages){
  if(!/^\.\/[a-zA-Z0-9/_-]+$/.test(pkg)&&!['github.com/xtaci/smux','github.com/quic-go/quic-go'].includes(pkg))throw Error('Invalid package');
  const name=pkg.replaceAll('/','_').replaceAll('.','')+'.test',binary=path.join(run.raw,name),unit='nyanpass-review-'+run.task.toLowerCase()+'-'+crypto.randomBytes(5).toString('hex');
  run.local('build-'+name,'go',['test','-c','-o',binary,pkg],{env:{...process.env,GOOS:'linux',GOARCH:'amd64',CGO_ENABLED:'0'}});
  const same=filter==='^Test'&&options.reuseRows?.find(r=>r.package===pkg&&r.code===0&&r.binary_sha256===sha(binary));
  if(same){
   const previous=JSON.parse(fs.readFileSync(path.join(root,same.raw)));let count=(previous.stdout.match(/^--- PASS:/gm)||[]).length;
   if(same.partial_reconciliation){const p=JSON.parse(fs.readFileSync(path.join(root,same.partial_reconciliation))),raw=JSON.parse(fs.readFileSync(path.join(root,p.raw)));assertPartial(p,raw,same);count+=p.completed.length}
   if(previous.code===0&&count===same.tests_passed){const row={...same,reused:true,raw_sha256:sha(path.join(root,same.raw))};rows.push(row);run.write('linux-tests',{passed:true,rows});run.note({package:pkg,tests_passed:row.tests_passed,reused:true});continue}
  }
  await upload(hosts.ingress,binary,remote+'/'+name);
  let result;try{result=await exec(hosts.ingress,`chmod +x ${remote}/${name} && systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=120 ${remote}/${name} -test.v -test.run '${filter}' -test.count=1 -test.timeout=100s`)}finally{await exec(hosts.ingress,'systemctl stop '+unit)}
  const log=path.join(run.raw,name+'.json');fs.writeFileSync(log,JSON.stringify(result,null,2));
  const count=(result.stdout.match(/^--- PASS:/gm)||[]).length;
  const row={package:pkg,code:result.code,tests_passed:count,raw:run.relative(log),binary_sha256:sha(binary)};rows.push(row);run.write('linux-tests',{passed:rows.every(r=>r.code===0&&r.tests_passed>0),rows});run.note(row);
  if(result.code!==0||!count)throw Error('Linux contract regression failed; inspect '+run.relative(log));
 }
 return rows;
}
function assertPartial(p,raw,same){
 const names=[...raw.stdout.matchAll(/^--- PASS: (\w+)/gm)].map(x=>x[1]);
 if(!p.passed||p.binary_sha256!==same.binary_sha256||sha(path.join(root,p.raw))!==p.raw_sha256||JSON.stringify(names)!==JSON.stringify(p.completed))throw Error('Invalid partial test reconciliation');
}
async function snapshotLab(){
 const probe=fs.readFileSync(path.join(__dirname,'baseline_probe.py'),'utf8');
 const results=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{const r=await exec(host,'python3 - '+role,probe);if(r.code!==0)throw Error(role+' snapshot failed');return {host,...JSON.parse(r.stdout)}}));
 return results.map((r,i)=>{if(r.status!=='fulfilled')throw Error(Object.keys(hosts)[i]+' unavailable');return r.value});
}
async function auditGuards(guards){
 return Promise.all(guards.map(async({role,unit})=>{
  if(!hosts[role]||!/^nyanpass-review-(?:rf|hp)\d{2}-restore-[0-9a-f]{12}$/.test(unit))throw Error('Invalid owned restore guard');
  const r=await exec(hosts[role],'python3 - '+unit,"import json,subprocess,sys\ns={x:subprocess.run(['systemctl','is-active',sys.argv[1]+x],capture_output=True,text=True,timeout=10).stdout.strip() for x in ('.timer','.service')}\nassert all(v in ('inactive','failed','unknown') for v in s.values())\nprint(json.dumps(s))\n");
  if(r.code!==0)throw Error(role+' restore guard still active');return {role,unit,states:JSON.parse(r.stdout)};
 }));
}
module.exports={root,hosts,exec,upload,sha,createRun,assessFixedRate,linuxTests,snapshotLab,auditGuards};
