const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra');
const {audit}=require('./audit_review');
const {capture}=require('./capture_hosts');
const nic=require('./nic_health');
const dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+'.json')));
async function main(){
 const matrix=read('P02-weak-matrix-results'),direct=read('P02-weak-tcp-control-results');
 assert(matrix.passed&&matrix.rows.length===30&&direct.passed&&direct.rows.length===6);
 for(const p of ['matrix','tcp-control'])assert(read('P02-weak-'+p+'-cleanup').cleaned);
 const ownership=JSON.parse(fs.readFileSync(path.join(direct.base,'ownership.json'))),matrixOwner=JSON.parse(fs.readFileSync(path.join(matrix.base,'ownership.json')));
 const pre=read('P02-weak-preflight-network');
 const rows=await Promise.allSettled([audit('P02'),nic.capture(),exec(hosts.client,'python3 -',`import subprocess,json\nr=lambda a:subprocess.run(a,text=True,capture_output=True)\nu=r(['systemctl','list-units','--all','--state=running','--no-legend','--no-pager','nyanpass-review-*']);p=r(['pgrep','-x','iperf3'])\nassert u.returncode==0 and p.returncode in [0,1]\nprint(json.dumps({'passed':not u.stdout.strip() and not p.stdout.strip(),'running_review_units':u.stdout.strip(),'iperf_pids':p.stdout.split()}))\n`),capture('P02','weak-after'),...['ingress','egress'].map(async role=>{
  const r=await exec(hosts[role],'python3 -',`import subprocess,json,pathlib\nr=lambda a:subprocess.check_output(a,text=True)\nsnapshot=json.loads(r(['python3','${ownership.remote}/p02_netem.py','snapshot']))\nprint(json.dumps({'snapshot':snapshot,'qdisc':json.loads(r(['tc','-j','qdisc','show','dev','ens32'])),'active_review_timers':r(['systemctl','list-units','--type=timer','--state=active','--no-legend','--no-pager','nyanpass-review-*']).strip(),'private_config_exists':pathlib.Path('${matrixOwner.remote}/node-private.json').exists(),'owned_netem_state_exists':pathlib.Path('/run/nyanpass-review-p02-netem.json').exists(),'test_listeners':r(['ss','-H','-lntu','( sport = :29190 or sport = :29191 )']).strip()}))\n`);if(r.code!==0)throw Error(r.stderr);return {role,...JSON.parse(r.stdout)};
 })]);
 for(const r of rows)if(r.status!=='fulfilled')throw r.reason;
 const x=rows.map(r=>r.value),client=JSON.parse(x[2].stdout);assert(x[2].code===0&&client.passed);
 const baseline=JSON.parse(fs.readFileSync(path.join(matrix.base,'nic-before.json'))),issues=nic.changes(baseline,x[1]);assert(!issues.length,issues.join('; '));
 const sourceOld=JSON.parse(fs.readFileSync(path.join(direct.base,'nic-before.json')));assert(!nic.changes(sourceOld,x[1]).length);
 for(const n of x.slice(4)){
  const old=pre.find(r=>r.status==='fulfilled'&&r.value.role===n.role)?.value;assert(old);
  assert.deepEqual(n.qdisc,JSON.parse(old.qdisc.out));assert.deepEqual(n.snapshot.ingress_filters,JSON.parse(old.ingress_filters.out));
  assert(!n.snapshot.ifb.length&&!n.active_review_timers&&!n.private_config_exists&&!n.owned_netem_state_exists&&!n.test_listeners);
 }
 save('P02-weak-final-audit',x[0]);save('P02-weak-final-nic-health',{passed:true,time:new Date().toISOString(),hosts:x[1]});save('P02-weak-final-client-audit',client);save('P02-weak-final-network',{passed:true,time:new Date().toISOString(),hosts:x.slice(4)});
 console.log(JSON.stringify({passed:true,original_rules:x[0].original_rules,network_roles:x.slice(4).map(r=>r.role),nic_issues:issues,client}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
