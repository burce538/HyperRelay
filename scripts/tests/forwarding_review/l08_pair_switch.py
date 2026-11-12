"""Switch only the declared original Node services between two known binaries."""
import hashlib,json,pathlib,shutil,subprocess,sys,os
p=pathlib.Path(sys.argv[1]).resolve();assert p.parent.parent==pathlib.Path('/opt/nyanpass/review-tests/L08') and p.parent.name.startswith('paired-') and p.stat().st_mode&0o077==0
c=json.loads(p.read_text());version=sys.argv[2];assert version in ('A','B','restore');version='B' if version=='restore' else version
assert (c['role'],c['destination'],c['service']) in [('ingress','/opt/nyanpass/node','nyanpass-node'),('egress','/usr/local/bin/nyanpass-node','nyanpass-node'),('target','/usr/local/bin/nyanpass-node','nyanpass-backup')]
dest=pathlib.Path(c['destination']);source=p.parent/('node-'+version)
sha=lambda x:hashlib.sha256(x.read_bytes()).hexdigest()
assert sha(source)==c['hashes'][version] and sha(dest) in c['hashes'].values(),'Unknown binary; refuse overwrite'
tmp=dest.with_name(dest.name+'.l08-pair-new');shutil.copyfile(source,tmp);tmp.chmod(0o755);os.replace(tmp,dest)
subprocess.run(['systemctl','restart',c['service']],check=True,timeout=45)
pid=int(subprocess.check_output(['systemctl','show',c['service'],'-p','MainPID','--value'],text=True));assert pid>1
assert sha(pathlib.Path('/proc',str(pid),'exe'))==c['hashes'][version]
print(json.dumps({'role':c['role'],'version':version,'pid':pid,'sha256':c['hashes'][version]}))
