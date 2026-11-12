const fs=require('fs');
const crypto=require('crypto');
const {hosts,exec,save}=require('./infra');
const {login,request}=require('./api');
const delay=ms=>new Promise(r=>setTimeout(r,ms));
async function audit(task){
 if(!/^[A-Z][0-9]{2}$/.test(task))throw Error('Invalid task');
 const dbResult=await exec(hosts.master,'python3 -',`import sqlite3,json
c=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)
q=lambda sql:c.execute(sql).fetchall()
print(json.dumps({'users':q("select id,username from users where username like 'review_%'"),'rules':q("select id,name from forward_rules where name like 'review_%'"),'groups':q("select id,name from device_groups where name like 'review_%'"),'triggers':q("select name from sqlite_master where type='trigger'"),'pending_inbox':q('select count(*) from traffic_inboxes where applied=0')[0][0],'retained_rejections':q("select device_group_id,sequence,rejected from traffic_inboxes where rejected not in ('','[]')"),'configs':q('select id,config from device_groups where id in (10,20)'),'original_rule_ids':[x[0] for x in q('select id from forward_rules where id between 101 and 112 or id=122 order by id')]}))
`);save(task+'-multicore'+ '-final-database-audit',dbResult);
 if(dbResult.code!==0)throw Error(dbResult.stderr);
 const db=JSON.parse(dbResult.stdout);
 if(db.users.length||db.rules.length||db.groups.length||db.triggers.length||db.pending_inbox)throw Error('Database cleanup incomplete');
 if(JSON.stringify(db.configs.map(([id,c])=>[id,JSON.parse(c)]))!==JSON.stringify([[10,{}],[20,{protocol:'quic'}]]))throw Error('Original group configs changed');
 const expected=JSON.parse(fs.readFileSync(require('path').join(__dirname,'../../../docs/benchmarks/2026-10-27/forwarding-review/L08-multicore-environment-baseline.json')));if(JSON.stringify(db.original_rule_ids)!==JSON.stringify(expected.original_rule_ids))throw Error('Current original rule IDs changed');const definition=await exec(hosts.master,'python3 -',"import sqlite3,json\nc=sqlite3.connect('/opt/nyanpass/data/data.db')\nprint(json.dumps(c.execute('select id,name,uid,listen_port,paused,config,device_group_in,device_group_out from forward_rules order by id').fetchall()))\n");if(definition.code!==0||JSON.stringify(JSON.parse(definition.stdout))!==JSON.stringify(expected.rules))throw Error('Current original rule definitions changed');
 const old=JSON.parse(JSON.parse(fs.readFileSync('docs/benchmarks/2026-10-27/forwarding-review/S02-final-database-audit.json')).stdout).retained_rejections;
 if(db.retained_rejections.some(row=>!old.some(prior=>JSON.stringify(row)===JSON.stringify(prior))))throw Error('New traffic rejection audit');
 const results=await Promise.allSettled([hosts.master,hosts.ingress,hosts.egress,hosts.target].map(async host=>{
  const service=host===hosts.target?'nyanpass-backup':'nyanpass-node';
  const script=`import subprocess,json,hashlib,os,pathlib
run=lambda args:subprocess.check_output(args,text=True).strip()
units=run(['systemctl','list-units','--all','--state=running','--no-legend','--no-pager','nyanpass-review-*'])
tables=run(['nft','list','tables'])
`+(host===hosts.master?`pid=run(['docker','inspect','--format','{{.State.Pid}}','nyanpass-master'])
active=run(['docker','inspect','--format','{{.State.Running}}','nyanpass-master'])
`:`pid=run(['systemctl','show','${service}','-p','MainPID','--value'])
active=run(['systemctl','is-active','${service}'])
`)+`exe=os.readlink('/proc/'+pid+'/exe')
binary=hashlib.sha256(open('/proc/'+pid+'/exe','rb').read()).hexdigest()
journals=[]
for p in pathlib.Path('/var/lib/nyanpass/state').glob('*/traffic.json'):
 j=json.loads(p.read_text());pending=j.get('pending') or {};n=sum(v['bytes'] for v in pending.get('stats',[]));b=sum(j.get('backlog',{}).values());journals.append({'sequence':j.get('sequence'),'pending_bytes':n,'backlog_bytes':b})
print(json.dumps({'running_review_units':units,'owned_nft_tables':[t for t in tables.splitlines() if 'review' in t.lower()],'executable':exe,'sha256':binary,'active':active,'journals':journals}))
`;
  const r=await exec(host,'python3 -',script);if(r.code!==0)throw Error(host+': '+r.stderr);return {host,...JSON.parse(r.stdout)};
 }));
 const audits=[];for(const r of results){if(r.status!=='fulfilled')throw r.reason;audits.push(r.value)}save(task+'-multicore'+ '-final-host-audits',audits);
 for(const a of audits){
  if(a.running_review_units||a.owned_nft_tables.length||a.journals.some(j=>j.pending_bytes||j.backlog_bytes))throw Error('Host cleanup incomplete: '+a.host);
  const path=a.host===hosts.master?'release/bin/master_linux':'release/bin/node_linux';
  const expected=crypto.createHash('sha256').update(fs.readFileSync(path)).digest('hex');if(expected!==a.sha256)throw Error('Actual running binary mismatch: '+a.host);
 }
 const token=await login();let statuses;
 try{
  const end=Date.now()+45000;
  while(true){
   statuses=[];for(const id of [10,20,30]){const s=await request(token,'GET','/admin/devicegroup/'+id+'/rule_status');statuses.push({id,security_version:s.security_version,traffic_version:s.traffic_version,desired:s.desired_version,applied:s.applied_version,pending:s.pending,tunnel:s.tunnel_status,diagnostics_received_at_ms:s.diagnostics_received_at_ms,diagnostics:s.diagnostics,master_traffic:s.master_traffic})}
   if(statuses.every(s=>!s.pending&&s.desired===s.applied&&(s.id===10||s.tunnel.ready&&!s.tunnel.pending_grants)&&s.diagnostics?.enabled&&!s.diagnostics.udp_buffer_bytes&&!s.diagnostics.udp_sessions&&s.master_traffic?.query_ok&&!s.master_traffic.pending_batches))break;
   if(Date.now()>end)throw Error('Final runtime state not converged');await delay(300);
  }
  save(task+'-multicore'+ '-final-runtime',statuses);
 }finally{await request(token,'POST','/auth/logout')}
 const result={passed:true,original_rules:expected.rules.length,retained_historical_rejections:db.retained_rejections.length,actual_hashes:audits.map(({host,sha256})=>({host,sha256}))};save(task+'-multicore'+ '-final-audit',result);return result;
}
module.exports={audit};
if(require.main===module)audit(process.argv[2]).then(result=>console.log(JSON.stringify(result))).catch(e=>{console.error(e.message);process.exitCode=1});
