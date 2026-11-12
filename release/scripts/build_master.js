const cp = require('child_process');
const path = require('path');
const fs = require('fs');

const rootDir = path.resolve(__dirname, '..', '..');
const outDir = path.join(rootDir, 'release', 'bin');

if (!fs.existsSync(outDir)) {
  fs.mkdirSync(outDir, { recursive: true });
}

console.log('[Build] Compiling master_linux (linux/amd64)...');
cp.execSync('go build -ldflags "-s -w" -o ' + path.join(outDir, 'master_linux') + ' ./cmd/master', {
  cwd: rootDir,
  env: {
    ...process.env,
    CGO_ENABLED: '0',
    GOOS: 'linux',
    GOARCH: 'amd64'
  },
  stdio: 'inherit'
});

console.log('[Build] Compiling master.exe (windows/amd64)...');
cp.execSync('go build -ldflags "-s -w" -o ' + path.join(outDir, 'master.exe') + ' ./cmd/master', {
  cwd: rootDir,
  env: {
    ...process.env,
    CGO_ENABLED: '0',
    GOOS: 'windows',
    GOARCH: 'amd64'
  },
  stdio: 'inherit'
});

console.log('[Success] Master binaries compiled into release/bin/');
