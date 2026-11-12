"""Only RF08-owned diagnostic switch on the original ingress service."""
import hashlib,json,os,pathlib,re,subprocess,sys
config=pathlib.Path(sys.argv[1]);assert re.fullmatch(r'/opt/nyanpass/review-tests/RF08/[0-9TZ-]+-[0-9a-f]{6}/cost-config.json',str(config))
c=json.loads(config.read_text());mode=sys.argv[2];assert mode in ('on','off','restore')
p=pathlib.Path('/etc/systemd/system/nyanpass-node.service.d/60-review-diagnostics.conf')
backup=config.parent/'diagnostics.original';original=backup.read_bytes();digest=lambda b:hashlib.sha256(b).hexdigest();assert digest(original)==c['original_sha256']
def content(enabled):return ('# nyanpass-review-O01: RF08 controlled diagnostic cost\n[Service]\nEnvironment="NYANPASS_DIAGNOSTICS='+('1' if enabled else '0')+'"\n').encode()
assert p.read_bytes() in (original,content(True),content(False)),'Drop-in changed externally; refuse overwrite'
pid=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True));assert digest(pathlib.Path('/proc',str(pid),'exe').read_bytes())==c['node_sha256']
data=original if mode=='restore' else content(mode=='on');tmp=p.with_name(p.name+'.rf08-'+config.parent.name);assert not tmp.is_symlink();tmp.write_bytes(data);tmp.chmod(0o644);os.replace(tmp,p)
subprocess.run(['systemctl','daemon-reload'],check=True,timeout=15);subprocess.run(['systemctl','restart','nyanpass-node'],check=True,timeout=40)
pid=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True));assert digest(pathlib.Path('/proc',str(pid),'exe').read_bytes())==c['node_sha256']
print(json.dumps({'mode':mode,'pid':pid,'config_restored':mode=='restore','binary_unchanged':True}))
