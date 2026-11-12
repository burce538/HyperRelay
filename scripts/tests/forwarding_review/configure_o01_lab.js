const {hosts,save}=require('./infra');
const {checked}=require('./deploy');
async function configure(enabled,scope='all'){
 if(!['all','ingress'].includes(scope))throw Error('Invalid scope');
 const changed=[];
 for(const host of (scope==='all'?[hosts.egress,hosts.ingress,hosts.target]:[hosts.ingress])){
  const service=host===hosts.target?'nyanpass-backup':'nyanpass-node';
  await checked(host,'python3 -',`import pathlib,json,os
p=pathlib.Path('/etc/systemd/system/${service}.service.d/60-review-diagnostics.conf')
b=pathlib.Path('/opt/nyanpass/review-backups/O01');b.mkdir(parents=True,exist_ok=True);os.chmod(b,0o700)
original=p.read_text() if p.exists() else None
if original is not None and not original.startswith('# nyanpass-review-O01:'):raise RuntimeError('Refuse to overwrite unrelated drop-in')
backup=b/'diagnostics-env-before.json'
if not backup.exists():
 backup.write_text(json.dumps({'path':str(p),'content':original}));os.chmod(backup,0o600)
p.parent.mkdir(parents=True,exist_ok=True)
p.write_text('# nyanpass-review-O01: opt-in diagnostic snapshots\\n[Service]\\nEnvironment="NYANPASS_DIAGNOSTICS=${enabled?'1':'0'}"\\n')
`);
  await checked(host,'systemctl daemon-reload');changed.push({host,service,enabled});
 }
 if(scope==='all'){
  await checked(hosts.master,'mkdir -p /opt/nyanpass/review-backups/O01 && chmod 700 /opt/nyanpass/review-backups/O01 && if [ ! -f /opt/nyanpass/review-backups/O01/config.yml ]; then docker cp nyanpass-master:/app/config.yml /opt/nyanpass/review-backups/O01/config.yml && chmod 600 /opt/nyanpass/review-backups/O01/config.yml; fi');
  await checked(hosts.master,'python3 -',`import subprocess,pathlib,re,os
p=pathlib.Path('/opt/nyanpass/review-backups/O01/config.next')
subprocess.run(['docker','cp','nyanpass-master:/app/config.yml',str(p)],check=True,capture_output=True)
s=p.read_text()
pattern=r'(?m)^diagnostics:\\s*(?:true|false)\\s*$'
if re.search(pattern,s):s=re.sub(pattern,'diagnostics: ${enabled?'true':'false'}',s)
elif re.search(r'(?m)^diagnostics:',s):raise RuntimeError('Unrecognized diagnostics configuration')
else:s=s.rstrip()+'\\n# nyanpass-review-O01: administrator diagnostics\\ndiagnostics: ${enabled?'true':'false'}\\n'
p.write_text(s);os.chmod(p,0o600)
subprocess.run(['docker','cp',str(p),'nyanpass-master:/app/config.yml'],check=True,capture_output=True)
`);changed.push({host:hosts.master,enabled,config:'/app/config.yml'});
 }
 save('O01-diagnostics-config-'+scope+(enabled?'-on':'-off'),{changed});return changed;
}
module.exports={configure};
if(require.main===module){if(!['on','off'].includes(process.argv[2]))throw Error('Expected on|off');configure(process.argv[2]==='on',process.argv[3]||'all').then(changed=>console.log(JSON.stringify({changed}))).catch(e=>{console.error(e.message);process.exitCode=1})}
