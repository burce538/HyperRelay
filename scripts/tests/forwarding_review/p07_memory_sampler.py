"""Dynamic process segments; aggregate only, no arguments/environment capture."""
import collections,gzip,json,os,pathlib,signal,subprocess,sys,time
out=pathlib.Path(sys.argv[1]);seconds=int(sys.argv[2]);unit=sys.argv[3];role=sys.argv[4]
assert unit=='nyanpass-node' or unit.startswith('nyanpass-review-p07-n-')
stop=False
signal.signal(signal.SIGTERM,lambda *_:globals().update(stop=True))
def memory(p):
 r={}
 for line in p.read_text().splitlines():
  k,_,v=line.partition(':')
  if v.strip().endswith(' kB'):r[k]=int(v.split()[0])
 return r
start=time.monotonic();out.parent.mkdir(parents=True,exist_ok=True)
with gzip.open(out,'wt',compresslevel=1) as f:
 for i in range(seconds+1):
  if stop:break
  row={'role':role,'monotonic':time.monotonic(),'time_ms':int(time.time()*1000)}
  try:
   pid=int(subprocess.check_output(['systemctl','show',unit,'-p','MainPID','--value'],text=True));row['pid']=pid
   row['host_memory_kib']=memory(pathlib.Path('/proc/meminfo'))
   if pid>1:
    p=pathlib.Path('/proc',str(pid));row['start_ticks']=p.joinpath('stat').read_text().rsplit(')',1)[1].split()[19];row['status_kib']=memory(p/'status');row['fd_count']=len(list(p.joinpath('fd').iterdir()))
    if i%10==0:
     types=collections.Counter()
     for x in p.joinpath('fd').iterdir():
      try:
       v=os.readlink(x);types['pidfd' if v=='anon_inode:[pidfd]' else 'socket' if v.startswith('socket:') else 'other']+=1
      except FileNotFoundError:pass
     row['fd_types']=dict(types)
   else:row['inactive']=True
  except (OSError,ValueError,subprocess.SubprocessError) as e:row['sample_error']=type(e).__name__
  f.write(json.dumps(row)+'\n');f.flush();tmp=out.with_suffix(out.suffix+'.latest.tmp');tmp.write_text(json.dumps(row));tmp.replace(out.with_suffix(out.suffix+'.latest.json'))
  time.sleep(max(0,start+i+1-time.monotonic()))
