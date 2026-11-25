// Run from the repo root. All traffic and measurements run on the Linux lab.
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const https = require('node:https');
const path = require('node:path');
const { hosts, exec, upload } = require('../../scripts/tests/forwarding_review/infra');
const tag = 'quic-stage3-' + crypto.randomBytes(4).toString('hex');
const remote = '/opt/hyperrelay/' + tag;
const build = 'release/bin/rust-node-poc';
const output = path.join(build, tag);
const { ingress, egress, client, target, master } = hosts;
const roles = ['ingress', 'egress'];
const groups = {}, rules = {}, checks = {};
const units = new Map();
const directories = new Set();
const rows = [];
const repetitions = Number(process.argv[2] || '3');
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
let uid, admin, ca, frozen, cancelled;
for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => { cancelled = true; });

function save(name, data) {
  fs.writeFileSync(path.join(output, name + '.json'), JSON.stringify(data, null, 2) + '\n');
}

async function ssh(role, command, input = '') {
  const r = await exec(hosts[role], command, input);
  if (r.code !== 0) throw new Error(role + ' rc=' + r.code + ' ' + r.stderr.slice(-300));
  return r.stdout;
}

async function waitFor(label, fn, timeout = 25000) {
  const end = Date.now() + timeout;
  do {
    if (cancelled) throw new Error('Interrupted');
    const result = await fn();
    if (result) return result;
    await sleep(250);
  } while (Date.now() < end);
  throw new Error(label + ' timed out');
}

function api(method, route, body) {
  const payload = body === undefined ? undefined : JSON.stringify(body);
  return new Promise((resolve, reject) => {
    const req = https.request('https://' + master + ':18888/api/v1' + route, {
      ca, method,
      headers: {
        Authorization: admin || '', 'Content-Type': 'application/json',
        ...(payload === undefined ? {} : { 'Content-Length': Buffer.byteLength(payload) }),
      },
    }, res => {
      let data = '';
      res.setEncoding('utf8');
      res.on('data', chunk => { data += chunk; });
      res.on('end', () => {
        try {
          const result = JSON.parse(data);
          if (res.statusCode !== 200 || result.code !== 0) {
            const error = new Error(method + ' ' + route + ' HTTP ' + res.statusCode + ' ' + result.msg);
            error.status = res.statusCode;
            throw error;
          }
          resolve(result.data);
        } catch (error) { reject(error); }
      });
      res.on('error', reject);
    });
    req.setTimeout(12000, () => req.destroy(new Error('Master request timed out')));
    req.on('error', reject);
    req.end(payload);
  });
}

async function status(role) {
  try {
    return await api('GET', '/admin/devicegroup/' + groups[role].id + '/rule_status');
  } catch (error) {
    if (error.status !== 404) throw error;
  }
}

function ready(role, rule, state = 'running', oldBoot = '') {
  return waitFor(role + ' ' + state + ' ' + (rule?.id || ''), async () => {
    const s = await status(role);
    const d = s?.diagnostics;
    if (s?.pending || !d?.enabled || !d.boot_id || d.boot_id === oldBoot || d.collection?.stale) return;
    if (rule && !s.results?.some(r => r.rule_id === rule.id && r.state === state)) return;
    return s;
  });
}

function toggle(rule, paused) {
  return api('POST', '/user/forward/' + rule.id, { paused });
}

async function freePort(role) {
  const probe = [
    'import socket',
    'with socket.socket() as s, socket.socket(type=socket.SOCK_DGRAM) as d:',
    ' s.bind(("0.0.0.0", 0))',
    ' port=s.getsockname()[1]',
    ' d.bind(("0.0.0.0", port))',
    ' print(port)',
  ].join('\n');
  return Number(await ssh(role, 'python3 -', probe));
}

async function runUnit(role, name, command) {
  const unit = tag + '-' + name + '.service';
  units.set(unit, role);
  await ssh(role, 'systemd-run --quiet --unit=' + unit +
    ' --property=RuntimeMaxSec=900 --property=KillMode=mixed --property=TimeoutStopSec=25s' +
    ' --property=CPUAccounting=yes ' + command);
}

function nodeUnit(role) { return tag + '-' + role + '.service'; }

async function launch(role, backend, outPort, targetPorts) {
  const token = groups[role].token;
  assert.match(token, /^[\w.-]{16,128}$/);
  const flags = role === 'egress' ? ' -o -ws-port ' + outPort + ' -allow-targets ' +
    targetPorts.map(port => target + '/32@' + port).join(',') : '';
  const worker = backend === 'rust' ? ' -rust-quic-binary ' + remote + '/rust' : '';
  await runUnit(role, role, '--setenv=HYPERRELAY_DIAGNOSTICS=1 --setenv=SSL_CERT_FILE=' +
    remote + '/master.pem ' + remote + '/node -u https://' + master + ':18888 -t ' + token +
    ' -state-dir ' + remote + '/state -pool-size 4 -quic-udp-mode auto' + flags + worker);
}

function stopNodes() {
  return Promise.all(roles.map(role => stopUnit(role, nodeUnit(role))));
}

async function stopUnit(role, unit) {
  const result = await exec(hosts[role], 'systemctl stop ' + unit);
  // systemd may unload an already stopped transient unit before cleanup.
  if (result.code !== 0 && !(result.code === 5 && result.stderr.includes('not loaded'))) {
    throw new Error('Failed to stop ' + unit + ' on ' + role + ': ' + result.stderr.trim());
  }
  const state = await exec(hosts[role], 'systemctl is-failed ' + unit);
  if (state.code === 0) await ssh(role, 'systemctl reset-failed ' + unit);
}

const echoServer = [
  'import socketserver,sys,pathlib,socket',
  'class Echo(socketserver.BaseRequestHandler):',
  ' def handle(self):',
  '  marked = self.request.recv(1,socket.MSG_PEEK) == b"R"',
  '  try:',
  '   while data := self.request.recv(65536): self.request.sendall(data)',
  '  except (ConnectionResetError,BrokenPipeError): pass',
  '  if marked: pathlib.Path(sys.argv[2]).touch()',
  'class Server(socketserver.ThreadingTCPServer):',
  ' daemon_threads=True',
  'with Server(("0.0.0.0",int(sys.argv[1])),Echo) as s: s.serve_forever()',
].join('\n');

const echoClient = [
  'import json,socket,sys,time,pathlib,threading',
  'host,port,count,mode,marker=sys.argv[1:]',
  'payload=(b"R" if mode=="revocation" else b"T")*int(count)',
  'with socket.create_connection((host,int(port)),3) as s:',
  ' s.settimeout(15)',
  ' start=time.monotonic()',
  ' w=threading.Thread(target=s.sendall,args=(payload,))',
  ' w.start()',
  ' got=bytearray()',
  ' while len(got)<len(payload):',
  '  data=s.recv(65536)',
  '  if not data: raise ValueError("premature echo EOF")',
  '  got.extend(data)',
  ' w.join()',
  ' assert got==payload',
  ' elapsed=time.monotonic()-start',
  ' if mode=="revocation":',
  '  pathlib.Path(marker).touch()',
  '  try: assert not s.recv(1)',
  '  except ConnectionResetError: pass',
  'print(json.dumps(dict(bytes=len(payload)*2,seconds=elapsed)))',
].join('\n');

function echo(rule, bytes, mode = 'normal') {
  return ssh('client', 'python3 - ' + [ingress, rule.port, bytes, mode, remote + '/active'].join(' '),
    echoClient).then(JSON.parse);
}

async function ledger() {
  const query = [
    'import sqlite3,json',
    'db=sqlite3.connect("file:/opt/nyanpass/data/data.db?mode=ro",uri=True)',
    'rule,uid,ing,out=' + [rules.echo.id, uid, groups.ingress.id, groups.egress.id].join(','),
    'read=lambda sql,*args: db.execute(sql,args).fetchall()',
    'used=lambda table,id: read(f"SELECT traffic_used FROM {table} WHERE id=?",id)[0][0]',
    'print(json.dumps(dict(raw=used("forward_rules",rule),user=used("users",uid),',
    '  groups=[used("device_groups",ing),used("device_groups",out)],',
    '  pending=read("SELECT count(*) FROM traffic_inboxes WHERE device_group_id=? AND applied=0",ing)[0][0],',
    '  batches=read("SELECT sequence,applied FROM traffic_inboxes WHERE device_group_id=? ORDER BY sequence",ing),',
    '  watermarks=[x[0] for x in read("SELECT through FROM traffic_streams WHERE device_group_id=?",ing)])))',
  ].join('\n');
  return JSON.parse(await ssh('master', 'python3 -', query));
}

function settled(expected) {
  return waitFor('exact traffic settlement ' + expected, async () => {
    const snapshot = await ledger();
    assert(snapshot.raw <= expected, 'traffic was counted more than once');
    if (snapshot.raw === expected && snapshot.pending === 0 && snapshot.watermarks.some(n => n > 0)) {
      assert.equal(snapshot.user, expected * 2);
      assert.deepEqual(snapshot.groups, [expected, expected]);
      return snapshot;
    }
  }, 35000);
}

async function setIngressSignal(signal) {
  await ssh('ingress', 'systemctl kill -s ' + signal + ' --kill-whom=main ' + nodeUnit('ingress'));
}

async function acceptance(backend) {
  const rule = rules.echo;
  const initial = (await ledger()).raw;
  const pre = await ready('ingress', rule);
  const limit = pre.diagnostics.rules.find(r => r.rule_id === rule.id)?.policy?.speed_limit_bytes_per_second;
  assert.equal(limit, 250000);
  const paced = await echo(rule, 1024 * 1024);
  assert(paced.seconds >= paced.bytes / limit * 0.8 && paced.seconds < 13, 'rate limit did not take effect');
  await Promise.all(['client', 'target'].map(role => ssh(role, 'rm -f ' + remote + '/active')));
  const active = echo(rule, 1, 'revocation');
  active.catch(() => {});
  try {
    await waitFor('live connection', async () => (await exec(client, 'test -f ' + remote + '/active')).code === 0);
    frozen = true;
    await setIngressSignal('SIGSTOP');
    const pausedAt = Date.now();
    await toggle(rule, true);
    await waitFor('egress closed the authorized target while ingress was frozen', async () =>
      (await exec(target, 'test -f ' + remote + '/active')).code === 0, 10000);
    checks[backend] = { paced, egress_revocation_ms: Date.now() - pausedAt };
  } finally {
    if (frozen) {
      await setIngressSignal('SIGCONT');
      frozen = false;
    }
  }
  assert.equal((await active).bytes, 2);
  const paused = await ready('ingress', rule, 'paused');
  const reject = 'import socket,sys\ntry:\n socket.create_connection((sys.argv[1],int(sys.argv[2])),2)\nexcept OSError: sys.exit(0)\nsys.exit(1)\n';
  await ssh('client', 'python3 - ' + ingress + ' ' + rule.port, reject);
  const first = await settled(initial + paced.bytes + 2);
  const receipt = await waitFor('node durable receipt diagnostic', async () => {
    const d = (await status('ingress'))?.diagnostics?.traffic;
    if (d?.ack_count > 0 && d.pending_bytes === 0 && d.backlog_bytes === 0) return d;
  });
  await toggle(rule, false);
  await ready('ingress', rule);
  const beforeStop = await echo(rule, 16317);
  await stopNodes();
  const atStop = await ledger();
  await Promise.all(roles.map(role => launch(role, backend, checks.out_port, checks.target_ports)));
  await ready('ingress', rule, 'running', paused.diagnostics.boot_id);
  await ready('egress');
  const afterRestart = await settled(first.raw + beforeStop.bytes);
  const after = await echo(rule, 32771);
  const final = await settled(afterRestart.raw + after.bytes);
  Object.assign(checks[backend], { initial, first, receipt, beforeStop, atStop, afterRestart, after, final });
  save('acceptance', checks);
  console.log(JSON.stringify({ backend, paced_seconds: paced.seconds, revocation_ms: checks[backend].egress_revocation_ms,
    raw_bytes: final.raw - initial, ack_count: receipt.ack_count, at_stop: atStop.raw, after_restart: afterRestart.raw }));
  await toggle(rule, true);
  await ready('ingress', rule, 'paused');
}

const sampler = [
  'import json,pathlib,sys,time',
  'unit,start,duration,n=sys.argv[1:]',
  'start,duration,n=float(start),float(duration),int(n)',
  'cgroup=pathlib.Path("/sys/fs/cgroup/system.slice")/unit',
  'def sample():',
  ' cpu=int((cgroup/"cpu.stat").read_text().splitlines()[0].split()[1])',
  ' pids=(cgroup/"cgroup.procs").read_text().split()',
  ' assert len(pids)==n, pids',
  ' rss=sum(int(next(x.split()[1] for x in pathlib.Path("/proc",p,"status").read_text().splitlines() if x.startswith("VmRSS:"))) for p in pids)',
  ' return [time.time(),cpu,rss]',
  'time.sleep(max(0,start-time.time()))',
  'rows=[]',
  'while time.time()<start+duration+.25:',
  ' rows.append(sample())',
  ' time.sleep(.125)',
  'print(json.dumps(rows))',
].join('\n');

const scheduled = [
  'import json,subprocess,sys,time',
  'time.sleep(max(0,float(sys.argv[1])-time.time()))',
  'begin=time.time()',
  'r=subprocess.run(sys.argv[2:],capture_output=True,text=True,timeout=24)',
  'print(json.dumps(dict(begin=begin,code=r.returncode,stdout=r.stdout,stderr=r.stderr)))',
].join('\n');

function pool(backend) {
  return waitFor(backend + ' QUIC pool', async () => {
    const d = (await status('ingress'))?.diagnostics;
    const rule = d?.rules?.find(r => r.rule_id === rules.perf.id);
    const p = d?.pools?.find(p => p.id === rule?.pool_id);
    if (p?.protocol === 'quic' && p.slots?.length === 4 && p.slots.every(s => s.connected)) {
      if (p.quic_backend) assert.equal(p.quic_backend, backend);
      // Older Masters may omit the new backend field when decoding diagnostics.
      return { boot: d.boot_id, pool: p, quic: d.quic };
    }
  });
}

async function sample(backend, rep, kind, parallel) {
  const before = await pool(backend);
  const duration = 6, omit = 2;
  const args = ['iperf3', '-c', ingress, '-p', rules.perf.port, '-t', duration, '-O', omit,
    '-P', parallel, '-J', '--connect-timeout', 4000, '--get-server-output'];
  if (kind === 'udp') args.push('-u', '-b', String(160000000 / parallel), '-l', '1400');
  const start = Math.ceil(Date.now() / 1000) + 2;
  const results = await Promise.all([
    ssh('client', 'python3 - ' + [start, ...args].join(' '), scheduled),
    ...roles.map(role => ssh(role,
      'python3 - ' + [nodeUnit(role), start, duration + omit + 1, backend === 'rust' ? 2 : 1].join(' '), sampler)),
  ]);
  const [execution, ...resources] = results.map(JSON.parse);
  const perf = JSON.parse(execution.stdout);
  const key = [backend, rep, kind, parallel].join('-');
  save(key + '-raw', { execution, resources });
  assert(execution.code === 0 && !perf.error, perf.error || execution.stderr);
  const after = await pool(backend);
  assert.equal(before.boot, after.boot);
  assert.equal(before.pool.id, after.pool.id);
  const rx = perf.end.sum_received;
  const tx = perf.end.sum_sent;
  assert(rx.bytes > 0);
  const usage = resources.map(samples => {
    const steady = samples.filter(s => s[0] >= execution.begin + omit && s[0] <= execution.begin + omit + duration);
    assert(steady.length >= 30, 'Linux resource sampling did not overlap iperf');
    const first = steady[0], last = steady.at(-1);
    return { cores: (last[1] - first[1]) / 1e6 / (last[0] - first[0]),
      rss_mib: Math.max(...steady.map(s => s[2])) / 1024 };
  });
  const row = { key, backend, rep, kind, parallel, rx_mbps: rx.bits_per_second / 1e6,
    tx_mbps: tx.bits_per_second / 1e6, loss_pct: kind === 'udp' ? rx.lost_percent : null,
    cpu_cores: usage[0].cores + usage[1].cores, rss_mib: usage[0].rss_mib + usage[1].rss_mib,
    nodes: Object.fromEntries(roles.map((role, i) => [role, usage[i]])),
    diagnostics_reported_backend: before.pool.quic_backend, quic_before: before.quic, quic_after: after.quic };
  save(key, row);
  rows.push(row);
  save('results', rows);
  console.log(JSON.stringify({ key, rx_mbps: row.rx_mbps, loss_pct: row.loss_pct, cpu: row.cpu_cores, rss: row.rss_mib }));
}

async function cleanup() {
  const errors = [];
  async function safe(fn) { try { await fn(); } catch (e) { errors.push(e.message); } }
  if (frozen) await safe(() => setIngressSignal('SIGCONT'));
  for (const rule of Object.values(rules)) await safe(() => toggle(rule, true));
  for (const [unit, role] of units) await safe(async () => {
    const log = await ssh(role, 'journalctl --no-pager -n 100 -u ' + unit);
    fs.writeFileSync(path.join(output, unit + '.log'), log.replace(/ -t [\w.-]+/g, ' -t <redacted>'));
    await stopUnit(role, unit);
  });
  for (const rule of Object.values(rules)) await safe(() => api('DELETE', '/user/forward/' + rule.id));
  if (uid) await safe(() => api('DELETE', '/admin/user', { ids: [uid] }));
  const ids = Object.values(groups).map(g => g.id);
  if (ids.length) await safe(() => api('DELETE', '/admin/devicegroup', { ids }));
  for (const role of directories) await safe(() => ssh(role, 'rm -rf -- ' + remote));
  save('cleanup', { errors });
  if (errors.length) throw new Error('Fixture cleanup: ' + errors.join(', '));
}

async function main() {
  assert(Number.isInteger(repetitions) && repetitions >= 0 && repetitions <= 5);
  fs.mkdirSync(output, { recursive: true });
  console.log(output);
  try {
    ca = await ssh('master', 'openssl s_client -connect 127.0.0.1:18888 </dev/null 2>/dev/null | openssl x509');
    const doc = fs.readFileSync('docs/TEST_ENVIRONMENT_INFRASTRUCTURE.md', 'utf8');
    const field = label => doc.match(new RegExp(label + '：\x60([^\x60]+)\x60'))[1];
    admin = await api('POST', '/auth/login', { username: field('超级管理员用户名'), password: field('超级管理员密码') });
    const [outPort, inPort, echoPort, iperfPort, secondInPort] = await Promise.all([
      freePort('egress'), freePort('ingress'), freePort('target'), freePort('target'), freePort('ingress'),
    ]);
    assert.notEqual(echoPort, iperfPort);
    assert.notEqual(inPort, secondInPort);
    checks.out_port = outPort;
    checks.target_ports = [echoPort, iperfPort];
    await Promise.all(['ingress', 'egress', 'target', 'client'].map(async role => {
      await ssh(role, 'install -d -m 700 ' + remote);
      directories.add(role);
    }));
    await Promise.all(roles.map(async role => {
      await upload(hosts[role], path.join(build, 'node-master-stage3-linux'), remote + '/node');
      await upload(hosts[role], path.join(build, 'nyanpass-node-rs-master-stage3-linux-amd64'), remote + '/rust');
      await ssh(role, 'cat > ' + remote + '/master.pem && chmod 700 ' + remote + '/node ' + remote + '/rust', ca);
    }));
    await ssh('target', 'cat > ' + remote + '/echo.py', echoServer);
    await runUnit('target', 'echo', '/usr/bin/python3 ' + remote + '/echo.py ' + echoPort + ' ' + remote + '/active');
    await runUnit('target', 'iperf', '/usr/bin/iperf3 -s -B ' + target + ' -p ' + iperfPort);
    uid = (await api('PUT', '/admin/user', { username: tag })).id;
    await api('POST', '/admin/user/' + uid, { group_id: 1, max_rules: 8, traffic_enable: 0,
      speed_limit: 0, ip_limit: 0, connection_limit: 0 });
    groups.ingress = await api('PUT', '/admin/devicegroup', { name: tag + '-in', type: 'in', ratio: '1',
      port_range: inPort + ',' + secondInPort, connect_host: ingress, hide_status: 1 });
    groups.egress = await api('PUT', '/admin/devicegroup', { name: tag + '-out', type: 'out', ratio: '1',
      connect_host: egress + ':' + outPort, config: { protocol: 'tls_simple' }, hide_status: 1 });
    for (const [name, port, targetPort] of [['echo', inPort, echoPort], ['perf', secondInPort, iperfPort]]) {
      const cfg = { tunnel_type: 'quic' };
      if (name === 'echo') cfg.speed_limit = 250000;
      const rule = await api('POST', '/admin/user/' + uid + '/forward', { name: tag + '-' + name,
        device_group_in: groups.ingress.id, device_group_out: groups.egress.id, listen_port: port, protocol: 'all',
        target_host: target, target_port: targetPort, config: cfg, paused: true });
      rules[name] = { id: rule.id, port };
      assert.equal((typeof rule.config === 'string' ? JSON.parse(rule.config) : rule.config).tunnel_type, 'quic');
    }
    save('fixtures', { tag, remote, uid, groups: Object.fromEntries(roles.map(r => [r, groups[r].id])), rules });
    for (const backend of ['rust', 'go']) {
      await Promise.all(roles.map(role => launch(role, backend, outPort, checks.target_ports)));
      await Promise.all(roles.map(role => ready(role)));
      await toggle(rules.echo, false);
      await acceptance(backend);
      await stopNodes();
    }
    for (let rep = 1; rep <= repetitions; rep++) {
      for (const backend of (rep % 2 ? ['go', 'rust'] : ['rust', 'go'])) {
        await Promise.all(roles.map(role => launch(role, backend, outPort, checks.target_ports)));
        await Promise.all(roles.map(role => ready(role)));
        await toggle(rules.perf, false);
        await ready('ingress', rules.perf);
        await pool(backend);
        for (const [kind, parallel] of [['tcp', 1], ['tcp', 4], ['udp', 4]]) {
          await sample(backend, rep, kind, parallel);
        }
        await toggle(rules.perf, true);
        await ready('ingress', rules.perf, 'paused');
        await stopNodes();
      }
    }
  } finally { await cleanup(); }
}

main().catch(err => {
  console.error(err.stack);
  process.exitCode = 1;
});
