const path = require('path');
const { hosts, exec, upload, save } = require('./infra');
const { checked } = require('./deploy');
const { login, request } = require('./api');
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));

async function main() {
  let token, rule;
  const timers=[];
  try {
    token = await login();
    for(const group of [20,30]){
      const deadline=Date.now()+45000;
      for(;;){
        try{await request(token,'GET','/admin/devicegroup/'+group+'/rule_status');break}catch(error){if(Date.now()>deadline)throw error;await delay(500)}
      }
    }
    await upload(hosts.target, path.join(__dirname, 'udp_route_echo.py'), '/opt/nyanpass/review-tests/udp_route_echo.py');
    await checked(hosts.target, 'systemd-run --quiet --collect --unit=nyanpass-review-route-echo --property=RuntimeMaxSec=300 /usr/bin/python3 /opt/nyanpass/review-tests/udp_route_echo.py');
    await upload(hosts.egress, path.join(__dirname, 'control_drop.py'), '/opt/nyanpass/review-tests/control_drop.py');
    await upload(hosts.client, path.join(__dirname, 'control_recovery_client.py'), '/opt/nyanpass/review-tests/control_recovery_client.py');
    rule = await request(token, 'POST', '/user/forward', {name:'review_L07_control',device_group_in:10,device_group_out:20,listen_port:19181,target_host:hosts.target,target_port:53534,protocol:'udp',tunnel_type:'tls_simple'});
    await delay(2000);
    for (const mode of ['outbound','inbound','both']) {
      const probe = exec(hosts.client, 'python3 /opt/nyanpass/review-tests/control_recovery_client.py', JSON.stringify({mode,port:rule.listen_port,duration:65}));
      await delay(3000);
      // Arm a bounded automatic rollback before touching the existing control flow.
      const timer="nyanpass-review-unblock-"+mode+"-"+Date.now();
      timers.push(timer);
      await checked(hosts.egress, `systemd-run --quiet --collect --unit=${timer} --on-active=42s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=10 /usr/bin/python3 /opt/nyanpass/review-tests/control_drop.py remove ${mode}`);
      const injection = await checked(hosts.egress, 'python3 /opt/nyanpass/review-tests/control_drop.py add ' + mode);
      save('L07-' + mode + '-injection', {...injection, injectedAt:new Date().toISOString(), automaticRollbackSeconds:42,timerAccuracyMilliseconds:100,timerUnit:timer});
      console.log('Control blackhole injected: ' + mode);
      const result = await probe;
      save('L07-' + mode + '-recovery', result);
      const report = JSON.parse(result.stdout);
      console.log(JSON.stringify({...report,replies:report.replies.length}));
      await checked(hosts.egress, 'python3 /opt/nyanpass/review-tests/control_drop.py remove ' + mode);
      if (result.code !== 0) throw new Error(mode + ' control recovery failed');
      await delay(2000);
    }
  } finally {
    const errors=[];
    for(const timer of timers)await exec(hosts.egress, `systemctl stop ${timer}.timer ${timer}.service >/dev/null 2>&1 || true`);
    try{await checked(hosts.egress, 'python3 /opt/nyanpass/review-tests/control_drop.py remove both')}catch(error){errors.push(error.message)}
    if (rule)try{await request(token,'DELETE','/user/forward/'+rule.id)}catch(error){errors.push(error.message)}
    if (token)try{await request(token,'POST','/auth/logout')}catch(error){errors.push(error.message)}
    const fixture=await exec(hosts.target,'systemctl stop nyanpass-review-route-echo');
    if(fixture.code!==0)errors.push('Fixture stop failed');
    save('L07-control-cleanup',{ruleID:rule?.id,firewallRestored:errors.length===0,errors});
    if(errors.length)throw new Error('Cleanup failed: '+errors.join('; '));
  }
}
main().catch(error=>{save('L07-harness-failure-'+Date.now(),{error:error.message});console.error(error.message);process.exitCode=1});
