const {hosts,exec}=require('./infra');
async function capture(nics,remote){
 const states=await Promise.allSettled(Object.entries(hosts).map(async([role,host])=>{
  const dev=nics.find(x=>x.role===role).interfaces[0].name;
  const ports='( '+[29190,29191,53531,53533,19181,19182,19183,19184,19185,19186].map(p=>'sport = :'+p).join(' or ')+' )';
  const r=await exec(host,'python3 -',`import json,pathlib,subprocess\nr=lambda a:subprocess.check_output(a,text=True)\nprint(json.dumps({'role':'${role}','ip_rules':r(['ip','-4','-j','rule','show']),'routes':r(['ip','-4','-j','route','show','table','main']),'qdisc':r(['tc','-j','qdisc','show','dev','${dev}']),'ingress_filters':r(['tc','-j','filter','show','dev','${dev}','ingress']),'egress_filters':r(['tc','-j','filter','show','dev','${dev}','egress']),'listeners':r(['ss','-H','-lntu','${ports}']).strip(),'timers':r(['systemctl','list-units','--type=timer','--state=active','--no-legend','--no-pager','nyanpass-review-*']).strip(),'running_units':r(['systemctl','list-units','--state=running','--no-legend','--no-pager','nyanpass-review-*']).strip(),'private_config_exists':pathlib.Path('${remote}/node-private.json').exists(),'netem_state_exists':pathlib.Path('/run/nyanpass-review-p02-netem.json').exists(),'iperf_pids':subprocess.run(['pgrep','-x','iperf3'],capture_output=True,text=True).stdout.strip() if '${role}'=='client' else None}))\n`);
  if(r.code!==0)throw Error(role+': '+r.stderr);return JSON.parse(r.stdout);
 }));
 for(const r of states)if(r.status!=='fulfilled')throw r.reason;
 return states.map(r=>r.value);
}
module.exports={capture};
