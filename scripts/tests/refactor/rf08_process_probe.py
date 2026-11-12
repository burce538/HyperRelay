"""High-resolution accounting for the one-process original ingress service."""
import hashlib,json,os,pathlib,subprocess,time
pid=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True))
p=pathlib.Path('/proc')/str(pid);fields=(p/'stat').read_text().rsplit(')',1)[1].split()
group=subprocess.check_output(['systemctl','show','nyanpass-node','-p','ControlGroup','--value'],text=True).strip()
assert group=='/system.slice/nyanpass-node.service'
cgroup=pathlib.Path('/sys/fs/cgroup')/group.lstrip('/')
members=[int(x) for x in (cgroup/'cgroup.procs').read_text().split()];assert members==[pid]
cpu=dict(line.split() for line in (cgroup/'cpu.stat').read_text().splitlines())
fds=list((p/'fd').iterdir());pidfds=0
for d in fds:
    try:pidfds+=int('anon_inode:[pidfd]' in os.readlink(d))
    except FileNotFoundError:pass
print(json.dumps({'pid':pid,'ticks':int(fields[11])+int(fields[12]),'hz':os.sysconf('SC_CLK_TCK'),'time':time.monotonic(),'sha256':hashlib.sha256((p/'exe').read_bytes()).hexdigest(),'fd':len(fds),'pidfd':pidfds,'service_cpu_us':int(cpu['usage_usec']),'service_processes':len(members)}))
