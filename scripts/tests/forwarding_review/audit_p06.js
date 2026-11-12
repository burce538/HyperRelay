const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,hosts,exec,save}=require('./infra');
const {audit}=require('./audit_review');
const nic=require('./nic_health');
async function main(){
 const phase=process.argv[2];assert(['pilot','udp','tcp','admission'].includes(phase));
 const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,'P06-'+phase+'-'+n+'.json')));
 const r=read('results'),c=read('cleanup');assert(r.passed&&c.cleaned&&r.base===c.base&&r.rows.length);
 const results=await Promise.allSettled([audit('P06'),nic.capture(),...Object.entries(hosts).map(async([role,host])=>{const x=await exec(host,'python3 -',`import subprocess,json\nr=lambda a:subprocess.run(a,text=True,capture_output=True)\nu=r(['systemctl','list-units','--state=running','--no-legend','--no-pager','nyanpass-review-*']);s=r(['ss','-H','-lntu','( sport = :53531 or sport >= :19181 and sport <= :19189 )']);p=r(['pgrep','-x','iperf3'])\nprint(json.dumps({'role':'${role}','units':u.stdout.strip(),'listeners':s.stdout.strip(),'iperf_pids':p.stdout.strip() if '${role}'=='client' else None}))\n`);assert.equal(x.code,0,x.stderr);const v=JSON.parse(x.stdout);assert(!v.units&&!v.listeners&&!v.iperf_pids,role+' fixture cleanup incomplete');return v})]);
 for(const x of results)if(x.status!=='fulfilled')throw x.reason;
 const v=results.map(x=>x.value),issues=nic.changes(r.rows[0].nicBefore,v[1]);assert(!issues.length,issues.join('; '));
 const proof={passed:true,base:r.base,phase,audit:v[0],nic:v[1],hosts:v.slice(2)};save('P06-'+phase+'-final-audit',proof);console.log(JSON.stringify({passed:true,phase,runs:r.rows.length,original_rules:v[0].original_rules}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
