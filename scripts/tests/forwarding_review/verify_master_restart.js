const path=require('path');
const {hosts,exec,upload,save}=require('./infra');
const {checked}=require('./deploy');
const {login,request}=require('./api');
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));

const task=process.argv[2]||"L07";
async function main(){
  let token,rule;
  try{
    token=await login();
    await upload(hosts.target,path.join(__dirname,'tcp_echo_server.py'),'/opt/nyanpass/review-tests/tcp_echo_server.py');
    await checked(hosts.target,'systemd-run --quiet --collect --unit=nyanpass-review-tcp-echo --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/tcp_echo_server.py');
    await upload(hosts.client,path.join(__dirname,'tcp_control_survival_client.py'),'/opt/nyanpass/review-tests/tcp_control_survival_client.py');
    rule=await request(token,'POST','/user/forward',{name:'review_'+task+'_master_restart',device_group_in:10,device_group_out:20,listen_port:19185,target_host:hosts.target,target_port:53533,protocol:'tcp',tunnel_type:'tls_simple'});
    await delay(2000);
    const probe=exec(hosts.client,'python3 /opt/nyanpass/review-tests/tcp_control_survival_client.py',JSON.stringify({port:rule.listen_port}));
    await delay(3000);
    const restarted=await checked(hosts.master,'docker restart nyanpass-master');
    save(task+'-master-restart-injection',{...restarted,at:new Date().toISOString()});
    const result=await probe;
    save(task+'-master-restart-survival',result);
    console.log(result.stdout);
    if(result.code!==0)throw new Error('TCP connection did not survive Master restart');
    const status=await request(token,'GET','/admin/devicegroup/10/rule_status');
    save(task+'-master-restart-rule-status',status);
    if(status.desired_version!==status.applied_version)throw new Error('Rules did not converge after reconnect');
  }finally{
    if(rule){const runtime=await request(token,'GET','/admin/devicegroup/10/rule_status');if(runtime.traffic_version>=1)await require('./settle_traffic').settleTraffic([rule.id]);await request(token,'DELETE','/user/forward/'+rule.id)}
    if(token)await request(token,'POST','/auth/logout');
    await exec(hosts.target,'systemctl stop nyanpass-review-tcp-echo');
    save(task+'-master-restart-cleanup',{removedRule:rule?.id});
  }
}
main().catch(error=>{console.error(error.message);process.exitCode=1});
