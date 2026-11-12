const path = require('path');
const { hosts, exec, upload, save } = require('./infra');
const { checked } = require('./deploy');
const { login, request } = require('./api');
const { settleTraffic } = require('./settle_traffic');
const { capture } = require('./capture_hosts');
const delay = ms => new Promise(r => setTimeout(r, ms));
const task=process.argv[2]||'O01';
if(!/^[A-Z][0-9]{2}$/.test(task))throw Error('Invalid task');

async function main() {
  let token, user, userToken;
  const rules = [], checks = [], observations = {};
  const call = (method, route, body) => request(token, method, route, body);
  const status = id => call('GET', '/admin/devicegroup/' + id + '/rule_status');
  async function until(fn, label, seconds = 35) {
    const end = Date.now() + seconds * 1000;
    while (true) {
      try { const v = await fn(); if (v) return v; }
      catch (e) { if (!e.message.includes('404 节点未连接')) throw e; }
      if (Date.now() > end) throw Error(label);
      await delay(250);
    }
  }
  async function fresh(after = 0) {
    return until(async () => {
      const s = await status(10);
      return s.diagnostics?.enabled && s.diagnostics.sampled_at_ms >= after && s;
    }, 'No fresh enabled diagnostics');
  }
  async function create(port, kind, tunnel, extra = {}) {
    const r = await call('POST', '/admin/user/' + user.id + '/forward', {
      name: 'review_' + task + '_' + port, device_group_in: 10, device_group_out: 20,
      listen_port: port, protocol: kind, target_host: hosts.target,
      target_port: kind === 'udp' ? 53531 : 53532, tunnel_type: tunnel, ...extra,
    });
    rules.push(r.id); return { id: r.id, port, kind, tunnel };
  }
  try {
    token = await login();
    user = await call('PUT', '/admin/user', { username: 'review_' + task + '_' + Date.now() });
    userToken = await request('', 'POST', '/auth/login', { username: user.username, password: '123456' });
    for (const [actor, auth, code] of [['anonymous', '', 401], ['user', userToken, 403]]) {
      let denied = false;
      try { await request(auth, 'GET', '/admin/devicegroup/10/rule_status'); }
      catch (e) { denied = e.message.includes(': ' + code + ' '); }
      if (!denied) throw Error('Diagnostics exposed to ' + actor);
      checks.push({ name: actor + '_denied', passed: true });
    }
    await checked(hosts.target, 'mkdir -p /opt/nyanpass/review-tests/O01');
    for (const [file, unit] of [['billing_fixture.py', 'targets'], ['tcp_eof_server.py', 'eof']]) {
      const remote = '/opt/nyanpass/review-tests/O01/' + file;
      await upload(hosts.target, path.join(__dirname, file), remote);
      await checked(hosts.target, `systemd-run --quiet --collect --unit=nyanpass-review-o01-${unit} --property=RuntimeMaxSec=240 /usr/bin/python3 ${remote}`);
    }
    const cases = [];
    for (const [i, tunnel] of ['tls_simple', 'http', 'quic', 'ws'].entries()) {
      cases.push(await create(19181 + i, 'udp', tunnel));
      cases.push(await create(19185 + i, 'tcp', tunnel));
    }
    await until(async () => {
      const statuses = [];
      for (const id of [10, 20, 30]) statuses.push(await status(id));
      return statuses.every(s => !s.pending && s.desired_version === s.applied_version) &&
        statuses[0].results.filter(r => rules.includes(r.rule_id) && r.state === 'running').length === rules.length;
    }, 'Rules or security not ready');
    observations.before = await fresh(Date.now());
    await capture(task, 'functional-before');
    const probe = await checked(hosts.client, 'python3 -', `import socket,json,hashlib
cases=json.loads(${JSON.stringify(JSON.stringify(cases))}); results=[]
for item in cases:
 if item['kind']=='udp':
  for source in range(4):
   with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as c:
    c.connect(('${hosts.ingress}',item['port']));c.settimeout(4)
    for size in [0,64,1200,1400,2000,60000]:
     data=bytes((i+source)%251 for i in range(size));c.send(data);got=c.recv(65535)
     if got!=data:raise RuntimeError(json.dumps({'tunnel':item['tunnel'],'source':source,'sent':size,'received':len(got),'expected_sha256':hashlib.sha256(data).hexdigest(),'actual_sha256':hashlib.sha256(got).hexdigest()}))
  results.append({'id':item['id'],'packets':24,'bytes':258656})
 else:
  data=b'x'*100003
  with socket.create_connection(('${hosts.ingress}',item['port']),timeout=4) as c:
   c.settimeout(6);c.sendall(data);c.shutdown(socket.SHUT_WR);got=b''
   while True:
    part=c.recv(65536)
    if not part:break
    got+=part
  assert got==b'sha256:'+hashlib.sha256(data).digest()+data[::-1]+b'z'*262144
  results.append({'id':item['id'],'sent':len(data),'received':len(got)})
print(json.dumps(results))
`);
    observations.payloads = JSON.parse(probe.stdout);
    await settleTraffic(rules);
    observations.after = await fresh(Date.now());
    const d = observations.after.diagnostics;
    for (const item of cases.filter(c => c.kind === 'udp')) {
      const stats = d.rules.find(r => r.rule_id === item.id)?.udp;
      if (!stats || stats.received_packets !== 24 || stats.forwarded_packets !== 24 || stats.return_packets !== 24 ||
          stats.received_bytes !== 258656 || stats.forwarded_bytes !== 258656 || stats.return_bytes !== 258656 ||
          stats.policy_drops + stats.resource_drops + stats.queue_drops !== 0 || stats.queued_buffer_bytes !== 0 ||
          stats.sessions !== 4 || !stats.socket.available) throw Error('Incorrect UDP stages: ' + item.tunnel);
    }
    checks.push({ name: 'four_protocol_udp_stages_exact', passed: true });
    for (const tunnel of ['tls_simple', 'http', 'quic', 'ws']) {
      const item = cases.find(c => c.tunnel === tunnel);
      const poolID = d.rules.find(r => r.rule_id === item.id)?.pool_id;
      const pools = d.pools.filter(p => p.id === poolID && p.protocol === tunnel);
      const before = observations.before.diagnostics.pools.filter(p => p.id === poolID);
      const total = (list, field) => list.reduce((sum, p) => sum + p.slots.reduce((n, s) => n + s[field], 0), 0);
      if (total(pools, 'write_bytes') - total(before, 'write_bytes') !== 358659 ||
          total(pools, 'read_bytes') - total(before, 'read_bytes') !== 620842 ||
          pools.length !== 1 || before.length !== 1 || !pools[0].slots.every(s => s.opens > before[0].slots[s.slot].opens && s.write_bytes > before[0].slots[s.slot].write_bytes)) throw Error('Incorrect slot payload accounting: ' + tunnel);
    }
    checks.push({ name: 'four_pools_actual_slots_and_business_bytes', passed: true });
    const q = d.quic, bq = observations.before.diagnostics.quic;
    if (q.datagram_sent <= bq.datagram_sent || q.fallback_sent <= bq.fallback_sent || q.fallback_size <= bq.fallback_size ||
        q.datagram_sent - bq.datagram_sent + q.fallback_sent - bq.fallback_sent !== 24 ||
        q.datagram_received - bq.datagram_received + q.fallback_received - bq.fallback_received !== 24 ||
        q.receive_drops !== bq.receive_drops) throw Error('QUIC path counts inconsistent');
    checks.push({ name: 'quic_native_and_size_fallback_distinguished', passed: true });
    if (!d.process.rss_available || !d.process.cpu_available || d.process.goroutines <= 0 || !observations.after.master_traffic?.query_ok) throw Error('Process or pipeline metrics unavailable');
    checks.push({ name: 'process_and_master_pipeline_measured', passed: true });
    const publicStatus = await call('GET', '/system/node/status');
    if (JSON.stringify(publicStatus).includes('"diagnostics"')) throw Error('Private diagnostics leaked publicly');
    const states = publicStatus.flatMap(g => g.servers || []).map(s => s.system_state);
    if (!states.length || !states.every(s => s.tcp_conn_count === null && s.udp_conn_count === null)) throw Error('Fabricated connection counts remain');
    checks.push({ name: 'public_status_has_no_diagnostics_or_fake_connections', passed: true });

    const overloaded = await create(19189, 'udp', 'tls_simple', { target_port: 53543, speed_limit: 1000 });
    await until(async () => (await status(10)).results.some(r => r.rule_id === overloaded.id && r.state === 'running'), 'Overload rule not ready');
    await checked(hosts.client, 'python3 -', `import socket
with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as c:
 c.connect(('${hosts.ingress}',19189))
 for i in range(3000):c.send(b'q'*1400)
`);
    observations.overload = await until(async () => {
      const s = await fresh(); const u = s.diagnostics.rules.find(r => r.rule_id === overloaded.id)?.udp;
      return u?.queue_drops > 0 && u.queued_packets > 0 && s;
    }, 'No observable application queue overload');
    const os = observations.overload.diagnostics.rules.find(r => r.rule_id === overloaded.id).udp;
    if (os.queued_packets > 128 || os.peak_buffer_bytes > 32 * 1024 * 1024) throw Error('Observed queue exceeded budget');
    await call('POST', '/user/forward/' + overloaded.id, { paused: true });
    await until(async () => (await status(10)).results.some(r => r.rule_id === overloaded.id && r.state === 'paused'), 'Overload pause not applied');
    checks.push({ name: 'queue_drops_budget_and_cancel_observable', passed: true });
    await capture(task, 'functional-after');
    save(task+'-after-observability', { passed: true, checks, observations });
    console.log(JSON.stringify({ passed: true, checks: checks.length, udp_packets_per_protocol: 24, overload: os }));
  } catch (e) {
    if (token) try { observations.failureStatus = await status(10); } catch (_) {}
    save(task+'-after-observability', { passed: false, error: e.message, checks, observations }); throw e;
  } finally {
    const errors = [];
    if (rules.length) try { await settleTraffic(rules); } catch (e) { errors.push(e.message); }
    for (const id of rules) try { await call('DELETE', '/user/forward/' + id); } catch (e) { errors.push(e.message); }
    if (userToken) try { await request(userToken, 'POST', '/auth/logout'); } catch (e) { errors.push(e.message); }
    if (user) try { await call('DELETE', '/admin/user', { ids: [user.id] }); } catch (e) { errors.push(e.message); }
    if (token) try {
      observations.cleaned = await until(async () => {
        const s = await fresh(Date.now() - 5000);
        return s.diagnostics.udp_buffer_bytes === 0 && s.diagnostics.udp_sessions === 0 &&
          !s.diagnostics.rules.some(r => rules.includes(r.rule_id)) && s;
      }, 'Global application resources did not return after cleanup');
      await call('POST', '/auth/logout');
    } catch (e) { errors.push(e.message); }
    for (const unit of ['targets', 'eof']) await exec(hosts.target, 'systemctl stop nyanpass-review-o01-' + unit);
    save(task+'-observability-cleanup', { cleaned: errors.length === 0, errors, diagnostics: observations.cleaned?.diagnostics });
    if (errors.length) throw Error(errors.join('; '));
  }
}
main().catch(e => { console.error(e.message); process.exitCode = 1; });
