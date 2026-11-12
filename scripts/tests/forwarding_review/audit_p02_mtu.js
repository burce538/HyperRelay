const fs = require('fs'), path = require('path'), assert = require('assert/strict');
const { root, hosts, exec, save } = require('./infra');
const { audit } = require('./audit_review');
const nic = require('./nic_health');
async function main() {
 const dir = path.join(root, 'docs/benchmarks/2026-10-27/forwarding-review');
 const r = JSON.parse(fs.readFileSync(path.join(dir, 'P02-mtu-results.json'))), c = JSON.parse(fs.readFileSync(path.join(dir, 'P02-mtu-cleanup.json')));
 assert(r.passed && r.rows.length === 36 && c.cleaned && r.base === c.base);
 const owner = JSON.parse(fs.readFileSync(path.join(r.base, 'ownership.json'))), before = JSON.parse(fs.readFileSync(path.join(r.base, 'nic-before.json')));
 const results = await Promise.allSettled([audit('P02'), nic.capture(), ...['ingress', 'egress'].map(async role => {
  const x = await exec(hosts[role], 'python3 -', `import pathlib,subprocess,json\nr=lambda a:subprocess.check_output(a,text=True)\ns=json.loads(r(['python3','${owner.remote}/p02_mtu.py','snapshot','${role}']))\ns.update(private_config_exists=pathlib.Path('${owner.remote}/node-private.json').exists(),owned_state_exists=pathlib.Path('/run/nyanpass-review-p02-mtu.json').exists(),listeners=r(['ss','-H','-lntu','( sport = :29190 )']).strip(),timers=r(['systemctl','list-units','--type=timer','--state=active','--no-legend','--no-pager','nyanpass-review-*']).strip())\nprint(json.dumps(s))\n`);
  assert.equal(x.code, 0, x.stderr); const s = JSON.parse(x.stdout), old = JSON.parse(fs.readFileSync(path.join(r.base, 'network-before-' + role + '.json')));
  assert.deepEqual(s.rules, old.rules); assert.deepEqual(s.table, old.table); assert.deepEqual(s.physical, old.physical);
  assert(!s.virtual_link.length && !s.private_config_exists && !s.owned_state_exists && !s.listeners && !s.timers); return s;
 }), exec(hosts.client, 'python3 -', `import subprocess,json\nu=subprocess.check_output(['systemctl','list-units','--all','--state=running','--no-legend','--no-pager','nyanpass-review-*'],text=True).strip()\np=subprocess.run(['pgrep','-x','iperf3'],text=True,capture_output=True)\nassert p.returncode in [0,1]\nprint(json.dumps({'passed':not u and not p.stdout.strip(),'units':u,'iperf':p.stdout.strip()}))\n`)]);
 for (const x of results) if (x.status !== 'fulfilled') throw x.reason;
 const v = results.map(x => x.value); assert(!nic.changes(before, v[1]).length); assert.equal(v[4].code, 0); const client = JSON.parse(v[4].stdout); assert(client.passed);
 const final = { passed: true, base: r.base, time: new Date().toISOString(), audit: v[0], nic: v[1], network: v.slice(2, 4), client };
 save('P02-mtu-final-audit', final); console.log(JSON.stringify({passed:true,original_rules:v[0].original_rules,nic_issues:0}));
}
main().catch(e=>{console.error(e.message);process.exitCode=1});
