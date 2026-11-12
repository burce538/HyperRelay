const {hosts,exec,save}=require('./infra');
const {checked}=require('./deploy');
async function main(){
 const applied=[];
 for(const [host,unit,destination] of [[hosts.target,'nyanpass-backup','/usr/local/bin/nyanpass-node'],[hosts.egress,'nyanpass-node','/usr/local/bin/nyanpass-node'],[hosts.ingress,'nyanpass-node','/opt/nyanpass/node']]){
  const current=await checked(host,`p=$(systemctl show ${unit} -p MainPID --value); readlink /proc/$p/exe`);if(current.stdout.trim()!==destination)throw new Error('Unexpected documented service binary');
  const result=await checked(host,'python3 -',`import pathlib,json,os,hashlib\np=pathlib.Path('/etc/systemd/system/${unit}.service.d/50-review-trusted-lan.conf')\ncontent='# nyanpass-review-S02: explicit existing private lab trust\\n[Service]\\nEnvironment="NYANPASS_TRUST_PRIVATE_NETWORK=1"\\n'\nif p.exists() and p.read_text()!=content:raise RuntimeError('Refusing to overwrite a preexisting unrelated drop-in')\nbackup=pathlib.Path('/opt/nyanpass/review-backups/S02');backup.mkdir(parents=True,exist_ok=True)\nb=backup/'trusted-lan-env-before.json'\nif not b.exists():\n with os.fdopen(os.open(str(b),os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600),'w') as f:json.dump({'path':str(p),'previous':p.read_text() if p.exists() else None},f)\np.parent.mkdir(parents=True,exist_ok=True);p.write_text(content)\nprint(json.dumps({'path':str(p),'sha256':hashlib.sha256(content.encode()).hexdigest()}))\n`);
  await checked(host,'systemctl daemon-reload');applied.push({host,unit,...JSON.parse(result.stdout)});
 }
 save('S02-private-lab-config',{applied,explicitTrust:true,reason:'Reuse the existing private-IP HTTP control and HTTP/WS test paths; no new test environment or agent created'});console.log(JSON.stringify({configured:applied.length}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
