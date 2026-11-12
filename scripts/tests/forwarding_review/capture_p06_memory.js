// Aggregate memory metadata only; never emit arguments or full environment.
const {hosts,exec,save}=require('./infra');
const {login,request}=require('./api');
async function main(){
 const label=process.argv[2]||'observation';if(!/^[a-z0-9-]+$/.test(label))throw Error('Invalid label');const out=[];
 for(const role of ['ingress','egress']){
  const r=await exec(hosts[role],'python3 -',`import pathlib,subprocess,json,re
pid=int(subprocess.check_output(['systemctl','show','nyanpass-node','-p','MainPID','--value'],text=True));p=pathlib.Path('/proc')/str(pid)
keys=['VmRSS','RssAnon','RssFile','VmSwap','Threads'];status=dict(x.split(':',1) for x in (p/'status').read_text().splitlines())
smaps={}
for line in (p/'smaps_rollup').read_text().splitlines()[1:]:
 k,v=line.split(':',1);smaps[k]=v.strip()
env={x.split(b'=',1)[0]:x.split(b'=',1)[1] for x in (p/'environ').read_bytes().split(bytes([0])) if b'=' in x}
opts=dict(x.split('=',1) for x in env.get(b'GODEBUG',b'').decode().split(',') if '=' in x)
v=opts.get('madvdontneed');v=v if v is not None and re.fullmatch('[0-9]+',v) else None
print(json.dumps({'role':'${role}','pid':pid,'status':{k:status.get(k,'').strip() for k in keys},'smaps_rollup':smaps,'allowed_runtime_setting':{'madvdontneed':v}}))
`);if(r.code)throw Error(r.stderr);out.push(JSON.parse(r.stdout));
 }
 const t=await login();try{for(const x of out){const s=await request(t,'GET','/admin/devicegroup/'+(x.role==='ingress'?10:20)+'/rule_status');x.node={boot_id:s.diagnostics.boot_id,process:s.diagnostics.process,udp_sessions:s.diagnostics.udp_sessions,tcp_connections:s.diagnostics.rules.reduce((n,r)=>n+r.tcp_connections,0)}}}finally{await request(t,'POST','/auth/logout')}
 const proof={time:new Date().toISOString(),label,nodes:out,scope:'Aggregate RSS/smaps and numeric madvdontneed override only; no arguments, memory contents, or other environment values emitted.'};save('P06-memory-breakdown-'+label,proof);console.log(JSON.stringify(proof));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
