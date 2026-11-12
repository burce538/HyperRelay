"""Switch only the original lab Master binary; never restore its live database."""
import hashlib,json,pathlib,re,subprocess,sys,time,urllib.request

config=pathlib.Path(sys.argv[1]).resolve()
assert re.fullmatch(r'/opt/nyanpass/review-tests/RF06/[0-9TZ-]+-[0-9a-f]{6}/master-config.json',str(config))
c=json.loads(config.read_text());assert c['task']=='RF06'
run=config.parent.name
backup=pathlib.Path('/opt/nyanpass/review-backups/RF06')/run/'master'
candidate=config.parent/'master.next'
def sha(p):return hashlib.sha256(pathlib.Path(p).read_bytes()).hexdigest()
def call(*args):return subprocess.check_output(args,text=True,timeout=50).strip()
mode=sys.argv[2];assert mode in ('candidate','restore')
source=candidate if mode=='candidate' else backup
wanted=c['candidate_sha256'] if mode=='candidate' else c['before_sha256']
assert sha(source)==wanted
assert sha(backup)==c['before_sha256']
if call('docker','inspect','--format','{{.State.Running}}','nyanpass-master')=='true':
    pid=int(call('docker','inspect','--format','{{.State.Pid}}','nyanpass-master'))
    assert sha('/proc/%d/exe'%pid) in (c['candidate_sha256'],c['before_sha256'])
call('docker','stop','-t','20','nyanpass-master')
call('docker','cp',str(source),'nyanpass-master:/app/master')
call('docker','start','nyanpass-master')
for i in range(60):
    try:
        with urllib.request.urlopen('http://127.0.0.1:18888/api/v1/system/node/status',timeout=2) as r:assert r.status==200
        break
    except Exception:
        if i==59:raise
        time.sleep(.5)
pid=int(call('docker','inspect','--format','{{.State.Pid}}','nyanpass-master'))
assert sha('/proc/%d/exe'%pid)==wanted
print(json.dumps({'mode':mode,'pid':pid,'sha256':wanted,'database_restored':False}))
