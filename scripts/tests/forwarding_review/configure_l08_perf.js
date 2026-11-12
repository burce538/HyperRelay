const {hosts,save}=require('./infra');
const {checked}=require('./deploy');
async function configure(size=4,mode='auto',prewarm=true){
 if(![1,2,4,8].includes(size)||!['auto','stream'].includes(mode)||typeof prewarm!=='boolean')throw Error('Invalid benchmark options');
 await checked(hosts.ingress,'python3 -',`import pathlib,json,os
p=pathlib.Path('/etc/systemd/system/nyanpass-node.service.d/80-review-l08-perf.conf')
b=pathlib.Path('/opt/nyanpass/review-backups/L08-perf');b.mkdir(parents=True,exist_ok=True);os.chmod(b,0o700)
original=p.read_text() if p.exists() else None
if original is not None and not original.startswith('# nyanpass-review-L08-perf:'):raise RuntimeError('Unrelated benchmark drop-in')
backup=b/'benchmark-env-before.json'
if not backup.exists():backup.write_text(json.dumps({'path':str(p),'content':original}));os.chmod(backup,0o600)
p.parent.mkdir(parents=True,exist_ok=True)
p.write_text('# nyanpass-review-L08-perf: controlled benchmark options\\n[Service]\\nEnvironment="NYANPASS_TUNNEL_POOL_SIZE=${size}"\\nEnvironment="NYANPASS_QUIC_UDP_MODE=${mode}"\\nEnvironment="NYANPASS_NO_PREWARM=${prewarm?'0':'1'}"\\n')
`);
 await checked(hosts.ingress,'systemctl daemon-reload && systemctl restart nyanpass-node');
 return {size,mode,prewarm};
}
async function restore(){
 const r=await checked(hosts.ingress,'python3 -',`import pathlib,json
b=pathlib.Path('/opt/nyanpass/review-backups/L08-perf/benchmark-env-before.json')
if b.exists():
 original=json.loads(b.read_text());p=pathlib.Path(original['path'])
 if p.exists() and not p.read_text().startswith('# nyanpass-review-L08-perf:'):raise RuntimeError('Benchmark drop-in changed externally')
 if original['content'] is None:
  if p.exists():p.unlink()
 else:p.write_text(original['content'])
`);
 await checked(hosts.ingress,'systemctl daemon-reload && systemctl restart nyanpass-node');
 save('L08-perf-options-restored',{restored:true});return r;
}
module.exports={configure,restore};
if(require.main===module){const action=process.argv[2]==='restore'?restore():configure(Number(process.argv[2]||4),process.argv[3]||'auto',process.argv[4]!=='cold');action.then(()=>console.log('Benchmark options applied')).catch(e=>{console.error(e.message);process.exitCode=1})}
