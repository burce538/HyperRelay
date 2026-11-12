"""Exercise the deployed CLI and an accidental empty namespace on original VM1."""
import hashlib,json,os,pathlib,shutil,subprocess,sys,time
root=pathlib.Path(sys.argv[1]);binary=pathlib.Path(sys.argv[2])
assert root.parent==pathlib.Path('/opt/nyanpass/review-tests/RF07')
assert binary==pathlib.Path('/opt/nyanpass/node')
fixture=root/'migration-fixture';fixture.mkdir(mode=0o700)
source,target=fixture/'old',fixture/'new';source.mkdir(mode=0o700)
state={'stream':'a'*32,'sequence':1,'pending':{'stream':'a'*32,'sequence':1,'stats':[{'rule_id':1,'bytes':100}]},'backlog':{'2':23}}
# The exact wire field is rule_id, inherited from TrafficStatItem.
(source/'traffic.json').write_text(json.dumps(state));(source/'traffic.json').chmod(0o600)
def migrate(a,b):
    p=subprocess.run([str(binary),'traffic-migrate','-from',str(a),'-to',str(b)],capture_output=True,text=True,timeout=15)
    assert p.returncode==0,'deployed migration CLI failed'
    assert json.loads(p.stdout)['sequence']==1
migrate(source,target)
assert json.loads((target/'traffic.json').read_text())==state
assert json.loads((source/'traffic.json').read_text())['kind']=='source'
migrate(source,target);migrate(target,source)
assert json.loads((source/'traffic.json').read_text())==state
pid=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True).strip())
proc=pathlib.Path('/proc')/str(pid)
args=[x.decode() for x in (proc/'cmdline').read_bytes().split(b'\0') if x]
def option(name):
    for i,a in enumerate(args):
        if a in ('-'+name,'--'+name):return args[i+1]
        if a.startswith('-'+name+'=') or a.startswith('--'+name+'='):return a.split('=',1)[1]
    raise AssertionError('original service option unavailable')
env={x.split(b'=',1)[0].decode():x.split(b'=',1)[1].decode() for x in (proc/'environ').read_bytes().split(b'\0') if b'=' in x}
empty=fixture/'empty-namespace';log=fixture/'rejected.log'
p=None
try:
    with log.open('wb') as output:
        p=subprocess.Popen([str(binary),'-t',option('t'),'-u',option('u'),'-state-dir',str(empty),'-trust-private-network'],stdout=output,stderr=output,env=env)
        end=time.monotonic()+12
        while time.monotonic()<end:
            if '计量身份确认失败' in log.read_text(errors='replace'):break
            assert p.poll() is None,'empty-namespace process exited before auth response'
            time.sleep(.2)
        else:raise AssertionError('empty namespace rejection not observed')
    assert int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True))==pid
finally:
    if p is not None:
        p.terminate()
        try:p.wait(timeout=8)
        except subprocess.TimeoutExpired:p.kill();p.wait(timeout=5)
    # Only this run's newly created fixture is removed; never production state.
    assert fixture.resolve()==root/'migration-fixture' and not fixture.is_symlink()
    shutil.rmtree(fixture)
print(json.dumps({'passed':True,'deployed_cli_forward_retry_reverse':True,'pending_bytes':100,'backlog_bytes':23,'identity_preserved':True,'empty_namespace_auth_rejected':True,'original_pid_unchanged':True,'fixture_removed':not fixture.exists()}))
