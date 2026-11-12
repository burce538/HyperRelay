const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));

async function main(){
  let token,user,deleted=false;
  const created=[];
  const results=[];
  const call=(method,route,body)=>request(token,method,route,body);
  async function ready(minVersion=0,removed=false){
    const deadline=Date.now()+10000;
    for(;;){
      const status=await call('GET','/admin/devicegroup/10/rule_status');
      const active=new Set((status.results||[]).filter(r=>r.state==='running').map(r=>r.rule_id));
      if(status.policy_version===1&&!status.pending&&status.reported_version===status.desired_version&&status.desired_version>=minVersion&&created.every(r=>removed?!active.has(r.id):active.has(r.id)))return status;
      if(Date.now()>deadline)throw new Error('Policy rules did not converge');
      await delay(100);
    }
  }
  async function configure(limits){
    const before=(await call('GET','/admin/devicegroup/10/rule_status')).desired_version;
    await call('POST','/admin/user/'+user.id,limits);
    if(created.length)await ready(before+1);
  }
  async function probe(mode,config={},host=hosts.client){
    const result=await exec(host,'python3 /opt/nyanpass/review-tests/policy_client.py',JSON.stringify({mode,tcp_port:19181,udp_port:19182,...config}));
    save('F01-'+mode+'-'+results.length,result);
    const report=JSON.parse(result.stdout);results.push(report);console.log(JSON.stringify(report));
    if(result.code!==0)throw new Error(mode+' policy check failed');
    return report;
  }
  try{
    token=await login();
    user=await call('PUT','/admin/user',{username:'review_F01_'+Date.now()});
    save('F01-test-user',{uid:user.id});
    await configure({connection_limit:2,ip_limit:1,speed_limit:0});
    for(const [file,unit] of [['tcp_echo_server.py','tcp-echo'],['udp_echo.py','udp']]){
      await upload(hosts.target,path.join(__dirname,file),'/opt/nyanpass/review-tests/'+file);
      await checked(hosts.target,`systemd-run --quiet --collect --unit=nyanpass-review-${unit} --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/${file}`);
    }
    for(const host of [hosts.client,hosts.target])await upload(host,path.join(__dirname,'policy_client.py'),'/opt/nyanpass/review-tests/policy_client.py');
    for(const item of [{port:19181,kind:'tcp',target:53533,protocol:'tls_simple'},{port:19182,kind:'udp',target:53531,protocol:'quic'},{port:19183,kind:'udp',target:53531,protocol:'http'}]){
      const rule=await call('POST','/admin/user/'+user.id+'/forward',{name:'review_F01_'+item.kind+'_'+item.port,device_group_in:10,device_group_out:20,listen_port:item.port,target_host:hosts.target,target_port:item.target,protocol:item.kind,tunnel_type:item.protocol});
      created.push(rule);
    }
    await ready();
    await probe('admission');
    await configure({connection_limit:0,ip_limit:1,speed_limit:0});
    await Promise.all([probe('ip_hold'),(async()=>{await delay(1000);return probe('ip_denied',{},hosts.target)})()]);
    await configure({connection_limit:0,ip_limit:0,speed_limit:12500});
    await probe('rate',{bytes_per_second:12500,streams:[{kind:'tcp',port:19181},{kind:'udp',port:19182},{kind:'udp',port:19183}]});
    await configure({speed_limit:125000,connection_limit:0,ip_limit:0});
    let before=(await call('GET','/admin/devicegroup/10/rule_status')).desired_version;
    await call('POST','/user/forward/'+created[0].id,{speed_limit:12500});
    await ready(before+1);
    await probe('rate',{bytes_per_second:12500,streams:[{kind:'tcp',port:19181}]});
    before=(await call('GET','/admin/devicegroup/10/rule_status')).desired_version;
    await call('POST','/user/forward/'+created[0].id,{config:JSON.stringify({speed_limit:0})});
    await ready(before+1);
    const refreshed=await call('GET','/admin/user/'+user.id+'/forward');
    const cleared=refreshed.find(r=>r.id===created[0].id);
    const cfg=typeof cleared.config==='string'?JSON.parse(cleared.config):cleared.config;
    if((cfg.speed_limit||0)!==0||cfg.protocol!=='tcp')throw new Error('Explicit zero failed to clear policy while preserving protocol');
    await configure({speed_limit:0,connection_limit:0,ip_limit:0});
    const deletion=probe('delete').then(result=>({result}),error=>({error}));
    await delay(1000);
    before=(await call('GET','/admin/devicegroup/10/rule_status')).desired_version;
    await call('DELETE','/admin/user',{ids:[user.id]});deleted=true;
    await ready(before+1,true);
    const outcome=await deletion;if(outcome.error)throw outcome.error;
    save('F01-policy-summary',{passed:true,uid:user.id,results});
  }finally{
    const errors=[];
    if(token&&user&&!deleted){
      try{
        const rules=await call('GET','/admin/user/'+user.id+'/forward');
        for(const r of rules){if(r.uid!==user.id||!r.name.startsWith('review_F01_'))throw new Error('Unexpected rule under temporary user');await call('DELETE','/user/forward/'+r.id)}
        await call('DELETE','/admin/user',{ids:[user.id]});
      }catch(error){errors.push(error.message)}
    }
    if(token)try{await call('POST','/auth/logout')}catch(error){errors.push(error.message)}
    for(const unit of ['tcp-echo','udp'])await exec(hosts.target,'systemctl stop nyanpass-review-'+unit);
    save('F01-policy-cleanup',{uid:user?.id,deleted,errors});
    if(errors.length)throw new Error('Policy test cleanup failed: '+errors.join('; '));
  }
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
