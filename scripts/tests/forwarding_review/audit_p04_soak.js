const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra');
const {audit}=require('./audit_review');
const nic=require('./nic_health');
async function main(){
 const mode=process.argv[2]||'full';assert(['pilot','full'].includes(mode));
 const name='P04-soak'+(mode==='pilot'?'-pilot':''),dir=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review');
 const r=JSON.parse(fs.readFileSync(path.join(dir,name+'-results.json'))),c=JSON.parse(fs.readFileSync(path.join(dir,name+'-cleanup.json')));
 assert(r.passed&&r.business_checks_passed&&c.cleaned&&r.base===c.base);assert(r.duration_seconds>=(mode==='full'?3600:100));
 const owner=JSON.parse(fs.readFileSync(path.join(r.base,'ownership.json'))),before=JSON.parse(fs.readFileSync(path.join(r.base,'network-before.json'))),oldNic=JSON.parse(fs.readFileSync(path.join(r.base,'nic-before.json')));
 const portFilter='( '+[29190,53531,53534,53533,53535,19181,19182,19183,19184,19185,19186,19187,19188].map(p=>'sport = :'+p).join(' or ')+' )';
 const results=await Promise.allSettled([audit('P04'),nic.capture(),...Object.entries(hosts).map(async([role,host])=>{
  const dev=oldNic.find(r=>r.role===role).interfaces[0].name;
  const x=await exec(host,'python3 -',`import pathlib,json,subprocess\nr=lambda a:subprocess.check_output(a,text=True)\nprint(json.dumps({'role':'${role}','ip_rules':r(['ip','-4','-j','rule','show']),'qdisc':r(['tc','-j','qdisc','show','dev','${dev}']),'ingress_filters':r(['tc','-j','filter','show','dev','${dev}','ingress']),'listeners':r(['ss','-H','-lntu','${portFilter}']).strip(),'timers':r(['systemctl','list-units','--type=timer','--state=active','--no-legend','--no-pager','nyanpass-review-*']).strip(),'running_units':r(['systemctl','list-units','--state=running','--no-legend','--no-pager','nyanpass-review-*']).strip(),'private_config_exists':pathlib.Path('${owner.remote}/node-private.json').exists(),'iperf_pids':subprocess.run(['pgrep','-x','iperf3'],capture_output=True,text=True).stdout.strip() if '${role}'=='client' else None}))\n`);
  assert.equal(x.code,0,x.stderr);const v=JSON.parse(x.stdout),old=before.find(x=>x.role===role);
  for(const key of ['ip_rules','qdisc','ingress_filters'])assert.deepEqual(JSON.parse(v[key]),JSON.parse(old[key]),role+' '+key+' changed');
  assert(!v.listeners&&!v.timers&&!v.running_units&&!v.private_config_exists&&!v.iperf_pids,role+' cleanup incomplete');return v;
 })]);
 for(const x of results)if(x.status!=='fulfilled')throw x.reason;
 const v=results.map(x=>x.value),issues=nic.changes(oldNic,v[1]);assert(!issues.length,issues.join('; '));
 const proof={passed:true,base:r.base,time:new Date().toISOString(),audit:v[0],nic:v[1],network:v.slice(2)};save(name+'-final-audit',proof);console.log(JSON.stringify({passed:true,original_rules:v[0].original_rules,nic_issues:issues.length,mode}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
