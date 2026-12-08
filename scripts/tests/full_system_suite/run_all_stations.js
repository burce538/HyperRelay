const path = require('node:path');
const { spawnSync } = require('node:child_process');

if (process.platform !== 'linux') {
  console.error('Run the integration suite on Linux.');
  process.exitCode = 1;
} else {
  const args = process.argv.slice(2);
  const legacy = args[0] === '--legacy';
  const executable = legacy ? 'python3' : 'bash';
  const command = legacy
    ? [path.resolve(__dirname, '../../../frontend/tests/legacy_suite.py'), 'run', ...args.slice(1)]
    : [path.join(__dirname, 'run-linux.sh'), ...args];
  const child = spawnSync(executable, command, {
    stdio: 'inherit',
  });
  if (child.error) console.error(child.error.message);
  process.exitCode = child.status ?? 1;
}
