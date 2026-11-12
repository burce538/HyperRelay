"""Run only the P07-owned fixture binary and persistent state. Never print token."""
import json,os,pathlib,sys
p=pathlib.Path(sys.argv[1]).resolve()
assert p.parent.parent==pathlib.Path('/opt/nyanpass/review-tests/P07') and p.parent.name.startswith('combo-')
assert p.name=='node-private.json' and p.stat().st_mode&0o077==0
c=json.loads(p.read_text());binary=p.parent/'node-active'
assert binary.is_file()
os.environ['NYANPASS_DIAGNOSTICS']='1'
os.execv(str(binary),[str(binary),'-o','-t',c['token'],'-u','http://192.168.0.194:18888','-ws-port','29190','-trust-private-network','-state-dir',str(p.parent/'state')])
