const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,upload,exec}=require('./infra'),{checked}=require('./deploy');
function session(kind,write){
 const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
 const build=JSON.parse(fs.readFileSync(path.join(d,'P03-stage-build-'+kind+'.json'))),release=JSON.parse(fs.readFileSync(path.join(d,'P03-window-release-package.json')));
 const tag=path.basename(build.remote).split('-').at(-1),unit='nyanpass-review-p03-stage-guard-'+tag;
 let prepared=false,guard=false,installed=false;
 const restoreSource=`import fcntl,hashlib,json,os,pathlib,shutil,subprocess
base=pathlib.Path('${build.remote}')
backup=base/'node.before';dest=pathlib.Path('/opt/nyanpass/node')
sha=lambda p:hashlib.sha256(p.read_bytes()).hexdigest()
with (base/'restore.lock').open('w') as lock:
 fcntl.flock(lock,fcntl.LOCK_EX)
 assert sha(backup)=='${release.node_sha256}'
 pid=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True))
 disk=sha(dest);live=sha(pathlib.Path('/proc')/str(pid)/'exe') if pid>1 else None
 assert disk in ['${release.node_sha256}','${build.sha256}'] and live in [None,'${release.node_sha256}','${build.sha256}'], 'Foreign binary; not restoring'
 changed=disk!='${release.node_sha256}' or live!='${release.node_sha256}'
 if changed:
  subprocess.run(['systemctl','stop','nyanpass-node'],check=True)
  shutil.copyfile(backup,base/'node.restore');os.chmod(base/'node.restore',0o755);os.replace(base/'node.restore',dest)
  subprocess.run(['systemctl','start','nyanpass-node'],check=True)
 pid=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True))
 assert pid>1 and sha(pathlib.Path('/proc')/str(pid)/'exe')=='${release.node_sha256}'
 print(json.dumps({'restored':True,'changed':changed,'sha256':sha(dest)}))
`;
 async function install(){
  for(const [file,sha]of Object.entries(build.source_hashes))assert.equal(require('crypto').createHash('sha256').update(fs.readFileSync(path.join(root,file),'utf8').replace(/\r\n/g,'\n')).digest('hex'),sha,'Overlay source changed: '+file);
  await checked(hosts.ingress,'python3 -',`import hashlib,pathlib,subprocess,shutil\nb=pathlib.Path('${build.remote}');b.mkdir(mode=0o700,parents=True,exist_ok=True);assert not (b/'node.before').exists() and not (b/'events.ndjson').exists()\np=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True));assert p>1 and hashlib.sha256((pathlib.Path('/proc')/str(p)/'exe').read_bytes()).hexdigest()=='${release.node_sha256}'\nshutil.copyfile('/opt/nyanpass/node',b/'node.before');assert hashlib.sha256((b/'node.before').read_bytes()).hexdigest()=='${release.node_sha256}'\n`);prepared=true;
  await upload(hosts.ingress,build.binary,build.remote+'/node.trace');
  fs.writeFileSync(path.join(build.base,'restore.py'),restoreSource);await upload(hosts.ingress,path.join(build.base,'restore.py'),build.remote+'/restore.py');
 }
 async function activate(){
  await install();
  await checked(hosts.ingress,`systemd-run --quiet --collect --unit=${unit} --on-active=900s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=60 /usr/bin/python3 ${build.remote}/restore.py`);guard=true;
  await checked(hosts.ingress,`systemctl stop nyanpass-node && install -m 755 ${build.remote}/node.trace /opt/nyanpass/node && systemctl start nyanpass-node`);installed=true;
  const r=await checked(hosts.ingress,'python3 -',`import pathlib,hashlib,json,subprocess\np=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True));h=hashlib.sha256((pathlib.Path('/proc')/str(p)/'exe').read_bytes()).hexdigest();assert h=='${build.sha256}';print(json.dumps({'pid':p,'sha256':h}))\n`);
  write('stage-build',{...build,guard:unit,source_rollback_sha256:release.node_sha256,...JSON.parse(r.stdout)});return JSON.parse(r.stdout);
 }
 async function collect(folder){const r=await checked(hosts.ingress,'cat '+build.event_file);const lines=r.stdout.trim().split('\n').filter(Boolean).map(JSON.parse);assert(lines.length<2048,'Trace cap reached');fs.writeFileSync(path.join(folder,'stages.ndjson'),r.stdout);return lines.length;}
 async function restore(){
  if(prepared){const r=await checked(hosts.ingress,'python3 -',restoreSource);write('stage-restored',JSON.parse(r.stdout));installed=false;}
  if(guard){for(const suffix of ['.timer','.service']){const r=await exec(hosts.ingress,'systemctl stop '+unit+suffix);if(r.code){const s=await checked(hosts.ingress,'systemctl show '+unit+suffix+' -p ActiveState --value');assert.equal(s.stdout.trim(),'inactive')}}guard=false;}
 }
 return{build,activate,collect,restore};
}
module.exports={session};
