"""Owned temporary pool-size override. Never emit argv/env or reset state."""
import hashlib,json,os,pathlib,re,shutil,subprocess,sys

p=pathlib.Path(sys.argv[1]).resolve()
assert p.parent.parent.parent==pathlib.Path('/opt/nyanpass/review-tests')
assert p.parent.parent.name=='HP06' and re.fullmatch(r'[0-9TZ-]+-[0-9a-f]{6}',p.parent.name)
assert p.stat().st_mode&0o077==0
c=json.loads(p.read_text());action=sys.argv[2];assert action in ('prepare','candidate','restore','status')
assert c['service']=='nyanpass-node' and c['destination']=='/opt/nyanpass/node'
drop=pathlib.Path('/etc/systemd/system/nyanpass-node.service.d')/('99-review-hp06-single-'+p.parent.name+'.conf')
body=('# nyanpass-review-HP06-single: '+p.parent.name+'\n[Service]\nEnvironment="NYANPASS_TUNNEL_POOL_SIZE=1"\n').encode()
backup=pathlib.Path('/opt/nyanpass/review-backups/HP06')/p.parent.name
sha=lambda f:hashlib.sha256(pathlib.Path(f).read_bytes()).hexdigest()
def command(args):return subprocess.check_output(args,text=True,timeout=45).strip()
def status():
    pid=int(command(['systemctl','show',c['service'],'-p','MainPID','--value']));assert pid>1
    proc=pathlib.Path('/proc')/str(pid)
    # Select only this numeric option, and never serialize full process inputs.
    value=4
    for v in (proc/'environ').read_bytes().split(b'\0'):
        k,sep,n=v.partition(b'=')
        if sep and k==b'NYANPASS_TUNNEL_POOL_SIZE':value=int(n)
    args=[v.decode() for v in (proc/'cmdline').read_bytes().split(b'\0') if v]
    for i,v in enumerate(args):
        if v in ('-pool-size','--pool-size'):value=int(args[i+1])
        elif v.startswith(('-pool-size=','--pool-size=')):value=int(v.split('=',1)[1])
    return {'pid':pid,'binary_sha256':sha(proc/'exe'),'effective_pool_size':value}
def config_hashes():
    files=[]
    for key in ('FragmentPath','DropInPaths'):
        value=command(['systemctl','show',c['service'],'-p',key,'--value'])
        for name in value.split():
            f=pathlib.Path(name)
            if f==drop:continue
            assert f.is_absolute() and f.is_file()
            files.append({'path':str(f),'sha256':sha(f)})
    return sorted(files,key=lambda x:x['path'])
assert not drop.is_symlink() and not drop.parent.is_symlink()
if action=='prepare':
    assert not drop.exists()
    s=status();assert s['effective_pool_size']==4 and s['binary_sha256']==c['current_sha256']
    backup.mkdir(parents=True,exist_ok=True);backup.chmod(0o700)
    b=backup/'pool-node';assert not b.exists();shutil.copyfile(c['destination'],b);b.chmod(0o700)
    saved=p.parent/'pool-before.json';assert not saved.exists()
    saved.write_text(json.dumps({'status':s,'config_hashes':config_hashes()}));saved.chmod(0o600)
    print(json.dumps({'prepared':True,**s}))
elif action=='status':print(json.dumps(status()))
else:
    assert sha(backup/'pool-node')==c['current_sha256']
    assert sha(c['destination']) in (c['current_sha256'],c['old_sha256'])
    if drop.exists():assert drop.read_bytes()==body,'Owned pool override changed externally'
    if action=='candidate':
        drop.parent.mkdir(parents=True,exist_ok=True)
        drop.write_bytes(body);drop.chmod(0o600)
    else:
        if drop.exists():drop.unlink()
        if sha(c['destination'])!=c['current_sha256']:
            dest=pathlib.Path(c['destination']);tmp=dest.with_name(dest.name+'.hp06-pool-'+p.parent.name)
            assert not tmp.is_symlink();shutil.copyfile(backup/'pool-node',tmp);tmp.chmod(0o755);os.replace(tmp,dest)
    subprocess.run(['systemctl','daemon-reload'],check=True,timeout=30)
    subprocess.run(['systemctl','restart',c['service']],check=True,timeout=45)
    s=status();assert s['binary_sha256']==c['current_sha256'] and s['effective_pool_size']==(1 if action=='candidate' else 4)
    if action=='restore':assert config_hashes()==json.loads((p.parent/'pool-before.json').read_text())['config_hashes']
    print(json.dumps({'action':action,'original_config_verified':action=='restore',**s}))
