// Read only the named numeric admission settings, never export full argv/env.
const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec}=require('./support');
async function main(){
 const task=process.argv[2];assert(/^(?:RF|HP)\d{2}$/.test(task));
 const evidence=JSON.parse(fs.readFileSync(path.join(root,'docs/refactor',task,'latest.json'))).run;
 const summary=JSON.parse(fs.readFileSync(path.join(root,evidence,'summary.json')));assert(summary.passed);
 const source=String.raw`import hashlib,json,pathlib,subprocess,sys
service=sys.argv[1]
pid=int(subprocess.check_output(['systemctl','show',service,'--property=MainPID','--value'],text=True).strip()); assert pid>0
proc=pathlib.Path('/proc')/str(pid)
args=[v.decode() for v in (proc/'cmdline').read_bytes().split(b'\0') if v]
settings=[('process-tcp-limit','NYANPASS_PROCESS_TCP_LIMIT',16384),('process-pending-limit','NYANPASS_PROCESS_PENDING_LIMIT',1024),('peer-pending-limit','NYANPASS_PEER_PENDING_LIMIT',128),('user-udp-buffer-bytes','NYANPASS_USER_UDP_BUFFER_BYTES',67108864),('inbound-transport-limit','NYANPASS_INBOUND_TRANSPORT_LIMIT',1024),('inbound-auth-limit','NYANPASS_INBOUND_AUTH_LIMIT',1024)]
settings.append(('authorized-udp-limit','NYANPASS_AUTHORIZED_UDP_LIMIT',4096))
settings.extend([('outbound-slot-limit','NYANPASS_OUTBOUND_SLOT_LIMIT',1024),('peer-outbound-slot-limit','NYANPASS_PEER_OUTBOUND_SLOT_LIMIT',64)])
settings.append(('listener-limit','NYANPASS_LISTENER_LIMIT',1024))
allowed={env for _,env,_ in settings}
env={}
for item in (proc/'environ').read_bytes().split(b'\0'):
 key,sep,value=item.partition(b'=')
 if sep and key.decode() in allowed: env[key.decode()]=value.decode()
out={}
for flag,key,default in settings:
 value=env.get(key) or str(default); source='environment' if env.get(key) else 'default'
 for i,arg in enumerate(args):
  if arg in ('-'+flag,'--'+flag): value=args[i+1]; source='argument'
  elif arg.startswith('-'+flag+'=') or arg.startswith('--'+flag+'='): value=arg.split('=',1)[1]; source='argument'
 value=int(value); assert value>0
 out[flag]={'effective':value,'source':source}
print(json.dumps({'pid':pid,'binary_sha256':hashlib.sha256((proc/'exe').read_bytes()).hexdigest(),'numeric_settings':out}))
`;
 const outcomes=await Promise.allSettled([['ingress','nyanpass-node'],['egress','nyanpass-node'],['target','nyanpass-backup']].map(async([role,service])=>{
  const r=await exec(hosts[role],'python3 - '+service,source);assert.equal(r.code,0,role+' numeric audit failed');const row={role,...JSON.parse(r.stdout)};assert.equal(row.binary_sha256,summary.node_sha256);
  for(const [flag,expected]of [['process-tcp-limit',16384],['process-pending-limit',1024],['peer-pending-limit',128],['user-udp-buffer-bytes',67108864],['inbound-transport-limit',1024],['inbound-auth-limit',1024]])assert.equal(row.numeric_settings[flag].effective,expected);
  assert.equal(row.numeric_settings['authorized-udp-limit'].effective,4096);
  assert.equal(row.numeric_settings['outbound-slot-limit'].effective,1024);
  assert.equal(row.numeric_settings['peer-outbound-slot-limit'].effective,64);
  assert.equal(row.numeric_settings['listener-limit'].effective,1024);
  return row;
 }));
 const rows=outcomes.map(r=>{if(r.status!=='fulfilled')throw r.reason;return r.value});
 fs.writeFileSync(path.join(root,evidence,'active-admission-limits.json'),JSON.stringify({passed:true,rule_pending_limit:128,settings_only:true,rows},null,2)+'\n');
 console.log(JSON.stringify({passed:true,roles:rows.map(r=>r.role),evidence:evidence+'/active-admission-limits.json'}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
