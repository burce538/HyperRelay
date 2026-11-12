const fs = require('fs');
const path = require('path');
const { hosts, exec, upload, save } = require('./infra');
const { checked } = require('./deploy');

async function main() {
  const phase = process.argv[2];
  if (!['before', 'after'].includes(phase)) throw new Error('Expected before or after');
  const task = process.argv[3] || 'C01';
  const recovery = process.argv[4] === 'recovery';
  const halfclose = process.argv[4] === 'halfclose';
  const fixture = halfclose ? 'tcp_eof_server.py' : 'udp_echo.py';
  const unit = halfclose ? 'nyanpass-review-tcp' : 'nyanpass-review-udp';
  const artifact = recovery ? '-recovery' : halfclose ? '-halfclose' : '-payload';
  const failFast = process.argv.includes('fail-fast');
  const created = [];
  let identity;
  const call = async (method, route, body) => {
    const response = await fetch('http://' + hosts.master + ':18888/api/v1' + route, {
      method, headers: { Authorization: 'Bearer ' + identity.token, 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(10000),
    });
    const data = await response.json();
    if (data.code !== 0) throw new Error(route + ': ' + data.msg);
    return data.data;
  };
  try {
    const account = await checked(hosts.master, 'python3 -', `import sqlite3,secrets,time,json\nc=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)\nt=secrets.token_hex(24)\nu=c.execute("INSERT INTO users(username,password,admin,banned) VALUES(?,?,1,0)",('review_${task}_'+secrets.token_hex(6),'!review-disabled-login')).lastrowid\nc.execute('INSERT INTO user_sessions(uid,token,token_expire) VALUES(?,?,?)',(u,t,int(time.time())+600))\nc.commit()\nprint(json.dumps({'uid':u,'token':t}))\nc.close()\n`);
    identity = JSON.parse(account.stdout);
    save(task+'-'+phase+artifact+'-ownership',{uid:identity.uid,createdRuleIDs:created,unit});
    await checked(hosts.target, 'mkdir -p /opt/nyanpass/review-tests');
    await upload(hosts.target, path.join(__dirname, fixture), '/opt/nyanpass/review-tests/' + fixture);
    await checked(hosts.target, `systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=180 /usr/bin/python3 /opt/nyanpass/review-tests/${fixture}`);
    const cases = [];
    for (const [index, protocol] of ['tls_simple', 'http', 'ws', 'quic'].entries()) {
      const rule = await call('POST', '/user/forward', {
        name: `review_${task}_${protocol}`, device_group_in: 10, device_group_out: 20,
        listen_port: 19181 + index, target_host: hosts.target, target_port: halfclose ? 53532 : 53531,
        protocol: halfclose ? 'tcp' : 'udp', tunnel_type: protocol,
      });
      created.push(rule.id);
      save(task+'-'+phase+artifact+'-ownership',{uid:identity.uid,createdRuleIDs:created,unit});
      for (let client = 0; client < (phase === 'before' || recovery ? 1 : 3); client++) cases.push({ protocol, port: rule.listen_port, client });
    }
    if(phase==='after'){
      const deadline=Date.now()+10000;
      for(;;){
        const status=await call('GET','/admin/devicegroup/10/rule_status');
        const applied=new Set((status.results||[]).filter(r=>r.state==='running').map(r=>r.rule_id));
        if(!status.pending&&status.reported_version===status.desired_version&&created.every(id=>applied.has(id)))break;
        if(Date.now()>deadline)throw new Error('New test rules did not become ready within 10 seconds');
        await new Promise(resolve=>setTimeout(resolve,100));
      }
    }else await new Promise(resolve => setTimeout(resolve, 1500));
    await checked(hosts.client, 'mkdir -p /opt/nyanpass/review-tests');
    await upload(hosts.client, path.join(__dirname, 'udp_payload_client.py'), '/opt/nyanpass/review-tests/udp_payload_client.py');
    const probe = exec(hosts.client, 'python3 /opt/nyanpass/review-tests/udp_payload_client.py', JSON.stringify({ phase, cases, recovery, halfclose, fail_fast:failFast }));
    let injected;
    if (recovery) {
      const restart = (async () => {
        await new Promise(resolve => setTimeout(resolve, 3000));
        const result = await checked(hosts.egress, 'systemctl restart nyanpass-node && systemctl is-active nyanpass-node');
        save(task + '-recovery-injection', { ...result, injectedAt: new Date().toISOString() });
      })();
      [injected] = await Promise.all([probe, restart]);
    }
    const result = injected || await probe;
    save(task + '-' + phase + artifact, result);
    if (result.stderr) console.error(result.stderr);
    const report = JSON.parse(result.stdout);
    console.log(JSON.stringify({ task, phase, passed: report.passed, cases: report.results.map(r => halfclose ? r : recovery ? {protocol:r.protocol, replies:r.successful_reply_offsets.length, maximumGapSeconds:Math.max(0,...r.successful_reply_offsets.slice(1).map((t,i)=>t-r.successful_reply_offsets[i]))} : { protocol: r.protocol, client: r.client, packets: r.results.length, failures: r.results.filter(p => !p.equal) }) }));
    process.exitCode = report.passed ? 0 : 1;
  } finally {
    const errors = [];
    if(identity&&created.length&&phase==='after')try{const status=await call('GET','/admin/devicegroup/10/rule_status');if(status.traffic_version>=1)await require('./settle_traffic').settleTraffic(created)}catch(error){errors.push(error.message)}
    for (const id of created) { try { await call('DELETE', '/user/forward/' + id); } catch (error) { errors.push(error.message); } }
    if (identity && errors.length === 0) await checked(hosts.master, 'python3 -', `import sqlite3\nc=sqlite3.connect('/opt/nyanpass/data/data.db',timeout=10)\nc.execute('DELETE FROM user_sessions WHERE uid=?',(${identity.uid},))\nc.execute('DELETE FROM users WHERE id=?',(${identity.uid},))\nc.commit()\nc.close()\n`);
    const stopped = await exec(hosts.target, 'systemctl stop ' + unit);
    if (stopped.code !== 0) errors.push('Unable to stop bounded UDP fixture: ' + stopped.stderr);
    save(task + '-' + phase + artifact + '-cleanup', { createdRuleIDs: created, errors, cleaned: errors.length === 0 });
    if (errors.length) throw new Error(errors.join('\n'));
  }
}
main().catch(error => { console.error(error.message); process.exitCode = 1; });
