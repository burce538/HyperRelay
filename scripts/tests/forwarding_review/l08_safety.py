"""Owned, narrowly matched temporary filters and version restoration."""
import hashlib,json,os,pathlib,re,shutil,subprocess,sys
p=pathlib.Path(sys.argv[1]).resolve();action=sys.argv[2]
assert p.parent.parent==pathlib.Path('/opt/nyanpass/review-tests/L08') and p.parent.name.startswith('combo-') and p.stat().st_mode&0o077==0
c=json.loads(p.read_text());owner='nyanpass-review-L08-'+p.parent.name
assert c['role'] in ('ingress','egress')
run=lambda a,**k:subprocess.run(a,capture_output=True,text=True,**k)
def clear(kind):
 table='nyanpass_review_L08_'+kind
 r=run(['nft','-j','list','table','inet',table])
 if r.returncode:return
 objects=json.loads(r.stdout)['nftables'];actual=next(x['table'].get('comment') for x in objects if 'table'in x)
 listing=run(['nft','list','table','inet',table]).stdout
 assert actual==owner or re.search(r'^table inet '+re.escape(table)+r' \{\s*comment "'+re.escape(owner)+r'"\s*\n',listing),'Unowned nft table'
 subprocess.run(['nft','delete','table','inet',table],check=True)
def add(kind,dry=False):
 clear(kind);chains=[]
 for direction in ('input','output'):
  if kind=='control':
   assert c['role']=='ingress';match='ip saddr 192.168.0.194 tcp sport 18888' if direction=='input' else 'ip daddr 192.168.0.194 tcp dport 18888'
  elif c['role']=='ingress':match='ip saddr 192.168.0.206 th sport 29190' if direction=='input' else 'ip daddr 192.168.0.206 th dport 29190'
  else:match='ip saddr 192.168.0.235 th dport 29190' if direction=='input' else 'ip daddr 192.168.0.235 th sport 29190'
  if kind=='data':match='meta l4proto { tcp, udp } '+match
  chains.append('chain '+direction+' { type filter hook '+direction+' priority -10; policy accept; '+match+' counter drop; }')
 text='table inet nyanpass_review_L08_'+kind+' {\n comment "'+owner+'";\n '+'\n '.join(chains)+'\n}\n'
 subprocess.run(['nft','-c','-f','-'],input=text,text=True,check=True)
 if not dry:subprocess.run(['nft','-f','-'],input=text,text=True,check=True)
def swap(version):
 assert version in ('current','previous','baseline')
 dest=pathlib.Path(c['destination']);source=p.parent/('node-'+version);wanted=c[version+'_sha256']
 assert str(dest)==('/opt/nyanpass/node' if c['role']=='ingress' else str(p.parent/'node-active'))
 assert hashlib.sha256(source.read_bytes()).hexdigest()==wanted
 if dest.exists():assert hashlib.sha256(dest.read_bytes()).hexdigest() in (c['current_sha256'],c['previous_sha256'],c['baseline_sha256']),'Unexpected binary; refuse overwrite'
 temporary=dest.with_name(dest.name+'.p07-new');shutil.copyfile(source,temporary);temporary.chmod(0o755);os.replace(temporary,dest)
 subprocess.run(['systemctl','restart',c['service']],check=True,timeout=35)
 print(json.dumps({'role':c['role'],'requested_version':version,'disk_sha256':wanted}))
if action=='restore':
 clear('data')
 if c['role']=='ingress':
  clear('control');dest=pathlib.Path(c['destination'])
  if not dest.exists() or hashlib.sha256(dest.read_bytes()).hexdigest()!=c['baseline_sha256']:swap('baseline')
  subprocess.run(['systemctl','start',c['service']],check=True,timeout=35)
elif action.startswith('syntax-'):add(action[7:],True)
elif action.startswith('clear-'):clear(action[6:])
elif action.startswith('add-'):add(action[4:])
elif action.startswith('swap-'):swap(action[5:])
elif action=='check':
 pid=int(subprocess.check_output(['systemctl','show',c['service'],'-p','MainPID','--value'],text=True));assert pid>1
 print(json.dumps({'role':c['role'],'pid':pid,'sha256':hashlib.sha256(pathlib.Path('/proc',str(pid),'exe').read_bytes()).hexdigest()}))
else:raise ValueError(action)
