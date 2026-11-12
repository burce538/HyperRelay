"""Atomic RF task switch/rollback on the three original services only."""
import hashlib,json,os,pathlib,re,shutil,subprocess,sys
p=pathlib.Path(sys.argv[1]).resolve()
assert p.parent.parent.parent==pathlib.Path('/opt/nyanpass/review-tests')
assert re.fullmatch(r'(?:RF|HP)[0-9]{2}',p.parent.parent.name)
assert re.fullmatch(r'[0-9TZ-]+-[0-9a-f]{6}',p.parent.name)
assert p.stat().st_mode&0o077==0
c=json.loads(p.read_text());assert c['task']==p.parent.parent.name
action=sys.argv[2];assert action in ('candidate','restore')
assert (c['role'],c['destination'],c['service']) in [('egress','/usr/local/bin/nyanpass-node','nyanpass-node'),('ingress','/opt/nyanpass/node','nyanpass-node'),('target','/usr/local/bin/nyanpass-node','nyanpass-backup')]
dest=pathlib.Path(c['destination']);assert not dest.is_symlink()
source=p.parent/'node.next' if action=='candidate' else pathlib.Path(c['backup'])
assert pathlib.Path(c['backup'])==pathlib.Path('/opt/nyanpass/review-backups',c['task'],p.parent.name,'node')
sha=lambda v:hashlib.sha256(v.read_bytes()).hexdigest()
wanted=c['candidate_sha256'] if action=='candidate' else c['before_sha256']
assert sha(source)==wanted
assert sha(dest) in (c['before_sha256'],c['candidate_sha256']),'Binary changed externally; refuse overwrite'
tmp=dest.with_name(dest.name+'.'+c['task'].lower()+'-'+p.parent.name);assert not tmp.is_symlink()
shutil.copyfile(source,tmp);tmp.chmod(0o755);os.replace(tmp,dest)
subprocess.run(['systemctl','restart',c['service']],check=True,timeout=45)
pid=int(subprocess.check_output(['systemctl','show',c['service'],'-p','MainPID','--value'],text=True).strip());assert pid>1
assert sha(pathlib.Path('/proc',str(pid),'exe'))==wanted
print(json.dumps({'role':c['role'],'action':action,'pid':pid,'sha256':wanted}))
