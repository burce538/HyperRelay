const fs = require('fs');
const path = require('path');
const { hosts, exec, upload, save } = require('./infra');
const { checked } = require('./deploy');
const { request, login } = require('./api');

async function main() {
  let identity, rule;
  try {
    identity = { token: await login() };
    await checked(hosts.target, 'mkdir -p /opt/nyanpass/review-tests');
    await upload(hosts.target, path.join(__dirname, 'tcp_echo_server.py'), '/opt/nyanpass/review-tests/tcp_echo_server.py');
    await checked(hosts.target, 'systemd-run --quiet --collect --unit=nyanpass-review-tcp-echo --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/tcp_echo_server.py');
    await checked(hosts.ingress, `systemd-run --quiet --collect --unit=nyanpass-review-port-occupy --property=RuntimeMaxSec=180 /usr/bin/python3 -c "import socket,time;s=socket.socket();s.bind(('0.0.0.0',19182));s.listen();time.sleep(180)"`);
    await upload(hosts.client, path.join(__dirname, 'rule_lifecycle_client.py'), '/opt/nyanpass/review-tests/rule_lifecycle_client.py');
    const initial = await exec(hosts.client, 'python3 /opt/nyanpass/review-tests/rule_lifecycle_client.py', JSON.stringify({ phase: 'initial', token: identity.token }));
    save('L05-lifecycle-initial', initial);
    const result = JSON.parse(initial.stdout);
    rule = result.rule_id;
    console.log(JSON.stringify(result));
    if (initial.code !== 0) throw new Error('Initial lifecycle verification failed');
    await checked(hosts.ingress, 'systemctl stop nyanpass-review-port-occupy');
    const retry = await exec(hosts.client, 'python3 /opt/nyanpass/review-tests/rule_lifecycle_client.py', JSON.stringify({ phase: 'retry', token: identity.token, rule_id: rule }));
    save('L05-lifecycle-retry', retry);
    console.log(retry.stdout);
    if (retry.code !== 0) throw new Error('Retry lifecycle verification failed');
  } finally {
    if (identity) {
      const rules = await request(identity.token, 'GET', '/user/forward');
      const own = rules.filter(item => item.name.startsWith('review_L05') && [19181, 19182].includes(item.listen_port));
      for (const item of own) await request(identity.token, 'DELETE', '/user/forward/' + item.id);
      const remaining = await request(identity.token, 'GET', '/user/forward');
      if (remaining.some(item => item.name.startsWith('review_L05'))) throw new Error('Review rules remain');
      await request(identity.token, 'POST', '/auth/logout');
    }
    await exec(hosts.target, 'systemctl stop nyanpass-review-tcp-echo');
    await exec(hosts.ingress, 'systemctl stop nyanpass-review-port-occupy');
    save('L05-lifecycle-cleanup', { cleaned: true, ruleID: rule });
  }
}
main().catch(error => { console.error(error.message); process.exitCode = 1; });
