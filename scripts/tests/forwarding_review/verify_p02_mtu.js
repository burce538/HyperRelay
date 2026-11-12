const fs = require('fs'), path = require('path'), assert = require('assert/strict');
const { root, hosts, exec, upload, save } = require('./infra');
const { checked } = require('./deploy');
const { login, request } = require('./api');
const { settleTraffic } = require('./settle_traffic');
const { audit } = require('./audit_review');
const nic = require('./nic_health');
const delay = ms => new Promise(r => setTimeout(r, ms));

async function main() {
 const resumeFrom=process.argv[2];
 if(resumeFrom && !path.resolve(resumeFrom).toLowerCase().startsWith(path.join(root,'docs/benchmarks').toLowerCase()+path.sep))throw Error('Resume path outside benchmark directory');
 const pilot = JSON.parse(fs.readFileSync(path.join(root, 'docs/benchmarks/2026-10-27/forwarding-review/P02-mtu-pilot-results.json')));
 assert(pilot.passed&&pilot.smallEcho?.passed&&pilot.smallEcho.packet_info_observations?.length===4&&pilot.selector.includes('PROBE'));
 const stamp = Date.now(), date = new Intl.DateTimeFormat('en-CA', { timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit' }).format(new Date());
 const base = path.join(root, 'docs/benchmarks', date, 'P02', 'mtu-' + stamp), remote = '/opt/nyanpass/review-tests/P02/mtu-' + stamp;
 fs.mkdirSync(base, { recursive: true });
 const write = (n, v) => fs.writeFileSync(path.join(base, n + '.json'), JSON.stringify(v, null, 2));
 let token, group, user, nodeUnit, lastBoot, cancelled = false;
 const rules = [], units = new Map(), guards = [], networkRoles = new Set(), rows = [];
 const call = (method, route, body) => request(token, method, route, body);
 const status = id => call('GET', '/admin/devicegroup/' + id + '/rule_status');
 const remember = () => write('ownership', { group_id: group?.id, user_id: user?.id, rule_ids: rules.map(r => r.id), units: [...units.values()], guards, network_roles: [...networkRoles], remote });
 process.on('SIGINT', () => { cancelled = true; }); process.on('SIGTERM', () => { cancelled = true; });
 async function until(fn, message, seconds = 60) { const end = Date.now() + seconds * 1000; while (true) { try { const x = await fn(); if (x) return x; } catch (e) { if (!e.message.includes('404 节点未连接')) throw e; } if (Date.now() > end) throw Error(message); await delay(300); } }
 const fresh = (id, after = 0) => until(async () => { const s = await status(id); return s.diagnostics?.enabled && s.diagnostics.sampled_at_ms > after && !s.pending && s.applied_version === s.desired_version && s; }, 'No fresh diagnostics');
 async function sampleAfterClient() {
  // Compare each Node's sample time only to a later timestamp from that same VM.
  // A Windows timestamp or a heartbeat merely newer than "before" is insufficient.
  const cuts=await Promise.allSettled(['ingress','egress'].map(async role=>({role,time:Number((await checked(hosts[role],"python3 -c 'import time;print(time.time_ns()//1000000)'" )).stdout.trim())})));
  for(const x of cuts)if(x.status!=='fulfilled')throw x.reason;
  const times=Object.fromEntries(cuts.map(x=>[x.value.role,x.value.time]));
  return {cuts:times,after:await fresh(10,times.ingress),fixtureAfter:await fresh(group.id,times.egress)};
 }
 async function start(host, unit, seconds, command) { units.set(host + '|' + unit, { host, unit }); remember(); await checked(host, `systemd-run --quiet --collect --unit=${unit} --property=RuntimeMaxSec=${seconds} ${command}`); }
 async function stop(host, unit) { const r = await exec(host, 'systemctl stop ' + unit); if (r.code) { const q = await checked(host, 'systemctl show ' + unit + ' -p LoadState -p ActiveState'); if (!q.stdout.includes('LoadState=not-found') || !q.stdout.includes('ActiveState=inactive')) throw Error('Could not stop ' + unit); } units.delete(host + '|' + unit); }
 const network = async (role, action) => JSON.parse((await checked(hosts[role], `python3 ${remote}/p02_mtu.py ${action}`)).stdout);
 async function profile(mtu) { for (const g of guards) await checked(g.host, 'systemctl restart ' + g.unit + '.timer'); const results = await Promise.allSettled(['ingress', 'egress'].map(async role => ({ role, ...await network(role, 'profile ' + mtu) }))); for (const x of results) if (x.status !== 'fulfilled') throw x.reason; return results.map(x => x.value); }
 async function pause() { for (const r of rules) await call('POST', '/user/forward/' + r.id, { paused: true }); await until(async () => { const s = await fresh(10); return rules.every(r => s.results?.some(x => x.rule_id === r.id && x.state === 'paused')) && s.diagnostics.udp_buffer_bytes === 0 && s.diagnostics.udp_sessions === 0; }, 'MTU rules did not release'); await settleTraffic(rules.map(r => r.id)); }
 async function boot(key) {
  if (nodeUnit) await stop(hosts.egress, nodeUnit);
  nodeUnit = 'nyanpass-review-p02-mn-' + stamp + '-' + key;
  await start(hosts.egress, nodeUnit, 1200, `--property=MemoryMax=536870912 /usr/bin/python3 ${remote}/p02_fixture_node.py ${remote}/node-private.json`);
  const s = await until(async () => { const s = await fresh(group.id); return s.tunnel_status?.ready && s.diagnostics.boot_id !== lastBoot && s; }, 'Dedicated Node did not restart');
  lastBoot = s.diagnostics.boot_id;
  const pid = (await checked(hosts.egress, 'systemctl show ' + nodeUnit + ' -p MainPID --value')).stdout.trim();
  const sha = (await checked(hosts.egress, 'sha256sum /proc/' + pid + '/exe')).stdout.split(/\s+/)[0];
  assert.equal(sha, release.node_sha256); return { boot_id: lastBoot, pid: Number(pid), sha256: sha };
 }
 async function activate(proto) {
  const selected = rules.filter(r => r.proto === proto), sample = (await fresh(10)).diagnostics.sampled_at_ms;
  for (const r of selected) await call('POST', '/user/forward/' + r.id, { paused: false });
  await until(async () => { const s = await fresh(10, sample); return selected.every(r => s.results?.some(x => x.rule_id === r.id && x.state === 'running')); }, 'MTU rules not running');
  const port = selected.find(r => r.kind === 'tcp').port;
  const warm = await checked(hosts.client, 'python3 -', `import socket,json,concurrent.futures\ndef probe(i):\n p=b'mtu-warmup'*10+bytes([i])\n with socket.create_connection(('${hosts.ingress}',${port}),timeout=5) as s:\n  s.settimeout(5);s.sendall(p);b=bytearray()\n  while len(b)<len(p):\n   q=s.recv(len(p)-len(b))\n   assert q\n   b.extend(q)\n  assert b==p\nwith concurrent.futures.ThreadPoolExecutor(max_workers=4) as ex:list(ex.map(probe,range(4)))\nprint(json.dumps({'passed':True}))\n`);
  assert(JSON.parse(warm.stdout).passed);
  return until(async () => { const s = await fresh(10, sample), ds = selected.map(r => s.diagnostics.rules.find(x => x.rule_id === r.id)), p = s.diagnostics.pools.find(p => p.id === ds[0]?.pool_id); write('readiness-latest', {proto,selected,diagnostics:s.diagnostics,results:s.results}); return ds.every(d => d?.pool_id === p?.id) && p?.references === 2 && p.slots.length === 4 && p.slots.every(x => x.connected) && s; }, 'MTU physical pool not ready');
 }
 async function probe(proto, key) {
  const rr = rules.filter(r => r.proto === proto), u = rr.find(r => r.kind === 'udp').port, t = rr.find(r => r.kind === 'tcp').port, unit = 'nyanpass-review-p02-mc-' + key;
  units.set(hosts.client + '|' + unit, { host: hosts.client, unit }); remember();
  const r = await exec(hosts.client, `systemd-run --quiet --wait --pipe --collect --unit=${unit} --property=RuntimeMaxSec=125 --property=MemoryMax=134217728 /usr/bin/taskset -c 1 /usr/bin/python3 ${remote}/p02_mtu_client.py ${hosts.ingress} ${u} ${t}`);
  await stop(hosts.client, unit); return r;
 }
 const release = JSON.parse(fs.readFileSync(path.join(root, 'docs/benchmarks/2026-10-27/forwarding-review/P02-age-release-package.json')));
 let baseline;
 try {
  const pre = await audit('P02'); write('before-audit', pre); assert(pre.actual_hashes.every(x => x.sha256 === (x.host === hosts.master ? release.master_sha256 : release.node_sha256)));
  baseline = await nic.capture(); write('nic-before', baseline); assert(!nic.changes(baseline, baseline).length);
  if(resumeFrom){
   const m=JSON.parse(fs.readFileSync(path.join(resumeFrom,'manifest.json'))),c=JSON.parse(fs.readFileSync(path.join(resumeFrom,'cleanup.json'))),n=JSON.parse(fs.readFileSync(path.join(resumeFrom,'nic-before.json')));
   assert(c.cleaned && JSON.stringify(m.binaries)===JSON.stringify(pre.actual_hashes));assert.deepEqual(nic.profile(n),nic.profile(baseline));assert(!nic.changes(n,baseline).length);
   for(const proto of ['tls_simple','http','ws'])for(const condition of ['baseline1500','cold1280','warm1280']){
    const rr=[1,2,3].map(rep=>JSON.parse(fs.readFileSync(path.join(resumeFrom,proto+'-'+condition+'-r'+rep,'result.json'))));
    for(const r of rr){assert(r.proto===proto&&r.condition===condition&&r.measured.count===53&&r.measured.success===53&&r.recovery.success===53&&r.fixture.sha256===release.node_sha256);assert.deepEqual(r.measured.client_cpu,[1]);assert(!nic.changes(n,r.nic_after).length&&!nic.changes(r.nic_after,baseline).length);
     for(const x of [...r.network_before,...r.network_after]){assert(x.physical.mtu===1500&&x.table[0].metrics[0].mtu===(condition==='baseline1500'?1500:1280));const own=x.rules.filter(q=>[31910,31911].includes(q.priority));assert(own.length===2&&own.every(q=>q.iif==='lo'&&q.src==='all'&&Number(q.table)===29190));}
     assert.equal(r.before.diagnostics.boot_id,r.after.diagnostics.boot_id);assert.equal(r.fixture_before.diagnostics.boot_id,r.fixture_after.diagnostics.boot_id);
     const ids=r.before.results.filter(q=>q.active_port>=19181&&q.active_port<=19188&&q.state==='running').map(q=>q.rule_id),ds=ids.map(id=>r.before.diagnostics.rules.find(q=>q.rule_id===id));assert(ds.length===2&&ds.every(q=>q.pool_id===ds[0].pool_id));const p=r.before.diagnostics.pools.find(p=>p.id===ds[0].pool_id);assert(p.references===2&&p.slots.length===4&&p.slots.every(q=>q.connected));
     for(const s of r.sockets){const v=[...s.stdout.matchAll(/\bpmtu:(\d+)/g)].map(m=>Number(m[1]));assert(v.length===4&&v.every(m=>m===(condition==='baseline1500'?1500:1280)));}
     rows.push({...r,reused_from:resumeFrom});
    }
   }
   assert.equal(rows.length,27);
  }
  write('manifest', { protocols: ['tls_simple', 'http', 'quic', 'ws'], conditions: ['baseline1500', 'cold1280', 'warm1280'], repetitions: 3, binaries: pre.actual_hashes, nic_profile: nic.profile(baseline), scope: 'IPv4 port-scoped MTU: reused TCP transports use route MTU; new QUIC uses dedicated IPvlan device MTU; no ICMP blackhole claim', client_cpu: 1,resumed_from:resumeFrom||null,reused_protocols:resumeFrom?['tls_simple','http','ws']:[],quic_counter_cut:'same VM clock after client completion' });
  save('P02-mtu-progress',{base,rows});
  const uploaded = await Promise.allSettled(Object.entries(hosts).filter(([r]) => ['ingress', 'egress', 'target', 'client'].includes(r)).map(async ([role, host]) => { await checked(host, 'mkdir -p ' + remote); const files = [...(['ingress', 'egress'].includes(role) ? ['p02_mtu.py'] : []), ...(role === 'client' ? ['p02_mtu_client.py'] : []), ...(role === 'egress' ? ['p02_fixture_node.py'] : []), ...(role === 'target' ? ['p02_weak_targets.py'] : [])]; for (const f of files) await upload(host, path.join(__dirname, f), remote + '/' + f); await checked(host, 'python3 -', `import ast,pathlib\nfor p in pathlib.Path('${remote}').glob('*.py'):ast.parse(p.read_text())\n`); })); for (const r of uploaded) if (r.status !== 'fulfilled') throw r.reason;
  for (const role of ['ingress', 'egress']) { write('network-before-' + role, await network(role, 'snapshot ' + role)); const unit = 'nyanpass-review-p02-mg-' + stamp + '-' + role; guards.push({ host: hosts[role], unit }); remember(); await checked(hosts[role], `systemd-run --quiet --collect --unit=${unit} --on-active=180s --timer-property=AccuracySec=100ms --property=RuntimeMaxSec=30 /usr/bin/python3 ${remote}/p02_mtu.py cleanup`); networkRoles.add(role); remember(); write('setup-' + role, await network(role, 'setup ' + role+' device')); }
  token = await login(); group = await call('PUT', '/admin/devicegroup', { name: 'review_P02_mtu_' + stamp, type: 'out', connect_host: hosts.egress + ':29190', config: '{"protocol":"quic"}' }); remember();
  await checked(hosts.egress, 'python3 -c "import sys,json,pathlib;x=json.load(sys.stdin);p=pathlib.Path(x[\'path\']);p.parent.chmod(0o700);p.write_text(json.dumps({\'token\':x[\'token\']}));p.chmod(0o600)"', JSON.stringify({ path: remote + '/node-private.json', token: group.token }));
  await boot('initial');
  await start(hosts.target, 'nyanpass-review-p02-mt-' + stamp, 3600, `/usr/bin/python3 ${remote}/p02_weak_targets.py target 3590`);
  user = await call('PUT', '/admin/user', { username: 'review_P02_mtu_' + stamp }); await call('POST', '/admin/user/' + user.id, { traffic_enable: 0 }); remember();
  for (const [i, proto] of ['tls_simple', 'http', 'quic', 'ws'].entries()) for (const [j, kind, target] of [[0, 'udp', 53531], [1, 'tcp', 53533]]) { const port = 19181 + i * 2 + j; const r = await call('POST', '/admin/user/' + user.id + '/forward', { name: 'review_P02_mtu_' + proto + '_' + kind, device_group_in: 10, device_group_out: group.id, listen_port: port, target_host: hosts.target, target_port: target, protocol: kind, tunnel_type: proto }); rules.push({ id: r.id, proto, kind, port }); remember(); }
  await pause();
  for (const proto of ['tls_simple', 'http', 'quic', 'ws']) for (const condition of ['baseline1500', 'cold1280', 'warm1280']) for (let rep = 1; rep <= 3; rep++) {
   if(resumeFrom&&proto!=='quic')continue;
   if (cancelled || fs.existsSync(path.join(base, 'CANCEL'))) throw Error('MTU run cancelled');
   const folder = path.join(base, proto + '-' + condition + '-r' + rep); fs.mkdirSync(folder);
   await profile(1500); await pause(); const fixture = await boot(rows.length);
   if (condition === 'cold1280') await profile(1280);
   const ready = await activate(proto);
   const networks = await profile(condition === 'baseline1500' ? 1500 : 1280);
   await delay(2300); const before = await fresh(10, ready.diagnostics.sampled_at_ms), fixtureBefore = await fresh(group.id);
   fs.writeFileSync(path.join(folder, 'before.json'), JSON.stringify({ fixture, before, fixtureBefore, networks }, null, 2));
   const client = await probe(proto, Date.now()); fs.writeFileSync(path.join(folder, 'client.stdout.json'), client.stdout); fs.writeFileSync(path.join(folder, 'client.stderr.txt'), client.stderr || '');
   if (client.code !== 0) throw Error('MTU client failed: ' + client.stderr);
   const measured = JSON.parse(client.stdout); assert(measured.count === 53);
   const {after,fixtureAfter,cuts}=await sampleAfterClient();
   assert.equal(before.diagnostics.boot_id, after.diagnostics.boot_id); assert.equal(fixtureBefore.diagnostics.boot_id, fixtureAfter.diagnostics.boot_id);
   for (const r of rules.filter(r => r.proto === proto)) assert.equal(before.diagnostics.rules.find(x => x.rule_id === r.id).instance, after.diagnostics.rules.find(x => x.rule_id === r.id).instance);
   const networkAfter = await Promise.all(['ingress', 'egress'].map(role => network(role, 'snapshot ' + role)));
   const sockets = await Promise.all(['ingress', 'egress'].map(async role => ({ role, ...(await checked(hosts[role], "ss -tinm '( sport = :29190 or dport = :29190 )'")) })));
   const checkpoint={proto,condition,rep,folder,injection:'ipvlan-device',fixture,before,fixture_before:fixtureBefore,after,fixture_after:fixtureAfter,diagnostic_after_client_cuts:cuts,network_before:networks,network_after:networkAfter,sockets,measured};
   fs.writeFileSync(path.join(folder,'measurement-checkpoint.json'),JSON.stringify(checkpoint,null,2));
   await profile(1500); const recovery = await probe(proto, Date.now()); fs.writeFileSync(path.join(folder, 'recovery.json'), recovery.stdout); assert.equal(recovery.code, 0);
   const firstRecovery=JSON.parse(recovery.stdout);let recoveryReset=null,postResetRecovery=null;
   if(firstRecovery.success!==53){
    // Preserve the failed automatic recovery; reset only our fixture to continue
    // collecting the remaining repetitions. Never count this as automatic success.
    fs.writeFileSync(path.join(folder,'automatic-recovery-failed.json'),JSON.stringify({passed:false,success:firstRecovery.success,count:firstRecovery.count},null,2));
    await pause();const resetFixture=await boot('recovery-'+rows.length),resetReady=await activate(proto);
    recoveryReset={reason:'Automatic recovery guard failed; fixture reset solely for next test',fixture:resetFixture,diagnostics:resetReady.diagnostics};
    const p=await probe(proto,Date.now());fs.writeFileSync(path.join(folder,'post-reset-recovery.json'),p.stdout);assert.equal(p.code,0);postResetRecovery=JSON.parse(p.stdout);assert.equal(postResetRecovery.success,53);
   }
   const health = await nic.capture(), issues = nic.changes(baseline, health); assert(!issues.length, issues.join('; '));
   const row = {...checkpoint,recovery:firstRecovery,automatic_recovery_passed:firstRecovery.success===53,recovery_reset:recoveryReset,post_reset_recovery:postResetRecovery,nic_after:health};
   fs.writeFileSync(path.join(folder, 'result.json'), JSON.stringify(row, null, 2)); rows.push(row); save('P02-mtu-progress', { base, rows }); console.log(JSON.stringify({ proto, condition, rep, success: measured.success, count: measured.count }));
  }
  save('P02-mtu-results', { passed: true, scope: 'Known local route MTU, cold/warm; no blackhole validation', base, rows });
 } catch (e) { write('failure', { error: e.message, rows: rows.length }); save('P02-mtu-results', { passed: false, error: e.message, base, rows }); throw e; }
 finally {
  const errors = [];
  for (const role of networkRoles) try { write('network-cleanup-' + role, await network(role, 'cleanup')); } catch (e) { errors.push(e.message); }
  if (token && rules.length) try { await pause(); } catch (e) { errors.push(e.message); }
  for (const { host, unit } of [...units.values()]) try { await stop(host, unit); } catch (e) { errors.push(e.message); }
  for (const r of rules) try { await call('DELETE', '/user/forward/' + r.id); } catch (e) { errors.push(e.message); }
  if (user) try { await call('DELETE', '/admin/user', { ids: [user.id] }); } catch (e) { errors.push(e.message); }
  if (group) try { await call('DELETE', '/admin/devicegroup', { ids: [group.id] }); } catch (e) { errors.push(e.message); }
  for (const g of guards) for (const suffix of ['.timer', '.service']) try { await stop(g.host, g.unit + suffix); } catch (e) { errors.push(e.message); }
  if (group) try { await checked(hosts.egress, `python3 -c "import pathlib;pathlib.Path('${remote}/node-private.json').unlink(missing_ok=True)"`); } catch (e) { errors.push(e.message); }
  if (token) try { await call('POST', '/auth/logout'); } catch (e) { errors.push(e.message); }
  const c = { cleaned: !errors.length, base, errors }; write('cleanup', c); save('P02-mtu-cleanup', c); if (errors.length) throw Error(errors.join('; '));
 }
}
main().catch(e => { console.error(e.message); process.exitCode = 1; });
