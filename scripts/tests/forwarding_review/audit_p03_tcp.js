const fs=require('fs'),path=require('path'),assert=require('assert/strict');
const {root,save}=require('./infra');
const {audit}=require('./audit_review'),nic=require('./nic_health'),network=require('./p03_network_state');
async function main(){
 const d=path.join(root,'docs/benchmarks/2026-10-27/forwarding-review'),read=n=>JSON.parse(fs.readFileSync(path.join(d,n+'.json')));
 const mode=process.argv[2]||'trace';assert(['trace','trace-after','trace-stages','trace-stages-lowat','trace-stages-lowat256','trace-stages-repeat','trace-stages-lowat-repeat','trace-lowat-release'].includes(mode));const prefix='P03-tcp-'+mode;
 const r=read(prefix+'-results'),c=read(prefix+'-cleanup');assert(r.passed&&c.cleaned&&r.base===c.base);
 const oldNic=JSON.parse(fs.readFileSync(path.join(r.base,'nic-before.json'))),before=JSON.parse(fs.readFileSync(path.join(r.base,'network-before.json'))),owner=JSON.parse(fs.readFileSync(path.join(r.base,'ownership.json')));
 const settled=await Promise.allSettled([audit('P03'),nic.capture(),network.capture(oldNic,owner.remote)]);
 for(const x of settled)if(x.status!=='fulfilled')throw x.reason;
 const [a,n,net]=settled.map(x=>x.value),issues=nic.changes(oldNic,n);assert(!issues.length,issues.join('; '));
 for(const x of net){const old=before.find(y=>y.role===x.role);for(const key of ['ip_rules','routes','qdisc','ingress_filters','egress_filters'])assert.deepEqual(JSON.parse(x[key]),JSON.parse(old[key]),x.role+' '+key+' changed');assert(!x.listeners&&!x.timers&&!x.running_units&&!x.private_config_exists&&!x.netem_state_exists&&!x.iperf_pids,x.role+' cleanup incomplete')}
 save(prefix+'-final-audit',{passed:true,base:r.base,time:new Date().toISOString(),audit:a,nic:n,network:net});console.log(JSON.stringify({passed:true,original_rules:a.original_rules,nic_issues:issues.length}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
