const path = require('path');
const fs = require('fs');
const cp = require('child_process');
const { root, hosts, exec, upload, save } = require('./infra');
const { checked } = require('./deploy');

async function run(task, packages, filter = '.', phase = 'after', count = 1) {
  if (!/^[A-Z][0-9]{2}$/.test(task)) throw new Error('Invalid task ID');
  if (!Number.isInteger(count) || count < 1 || count > 100) throw new Error('Invalid repetition count');
  const dir = path.join(root, 'release/bin/review', task);
  fs.mkdirSync(dir, { recursive: true });
  const results = [];
  const remote = '/opt/nyanpass/review-tests/' + task;
  await checked(hosts.ingress, 'mkdir -p ' + remote);
  for (const pkg of packages) {
    if (!/^\.\/[a-zA-Z0-9/_-]+$/.test(pkg) && pkg !== 'github.com/xtaci/smux') throw new Error('Invalid Go package');
    const name = pkg.replaceAll('/', '_').replaceAll('.', '') + '.test';
    const binary = path.join(dir, name);
    cp.execFileSync('go', ['test', '-c', '-o', binary, pkg], { cwd: root, env: { ...process.env, GOOS: 'linux', GOARCH: 'amd64', CGO_ENABLED: '0' }, stdio: 'inherit' });
    await upload(hosts.ingress, binary, remote + '/' + name);
    const result = await exec(hosts.ingress, `chmod +x ${remote}/${name} && ${remote}/${name} -test.v -test.run '${filter}' -test.count=${count} -test.timeout=90s`);
    results.push({ pkg, ...result });
    save(task + '-' + phase + '-go-tests-progress', { task, host: hosts.ingress, results });
    console.log(JSON.stringify({ pkg, code: result.code, tests: (result.stdout.match(/^--- PASS:/gm) || []).length, ...(result.code === 0 ? {} : { stdout: result.stdout, stderr: result.stderr }) }));
  }
  save(task + '-' + phase + '-go-tests', { task, host: hosts.ingress, results });
  if (results.some(r => r.code !== 0)) throw new Error('Remote Linux Go regression tests failed');
}
module.exports = { run };
if (require.main === module) run(process.argv[2], process.argv[5].split(','), process.argv[3], process.argv[4], Number(process.argv[6] || 1)).catch(error => { console.error(error.message); process.exitCode = 1; });
