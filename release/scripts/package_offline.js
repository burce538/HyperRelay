const fs = require('fs');
const { execFileSync } = require('child_process');
const path = require('path');

const rootDir = path.resolve(__dirname, '..', '..');
const binNode = path.join(rootDir, 'release', 'bin', 'node_linux');
const distDir = path.join(rootDir, 'release', 'dist');
const downloadDir = path.join(rootDir, 'public', 'download');

if (!fs.existsSync(binNode)) {
  console.error('[Error] release/bin/node_linux not found. Run build_node.js first.');
  process.exit(1);
}

const offlineSh = `#!/bin/bash
set -e
DIR="$(cd "$(dirname "$0")" && pwd)"

IS_OUTBOUND=""
TOKEN=""
URL=""
for ((i=1; i<=$#; i++)); do
    arg="\${!i}"
    next_index=$((i+1))
    next_val="\${!next_index}"
    if [ "$arg" = "-o" ]; then IS_OUTBOUND="-o"; fi
    if [ "$arg" = "-t" ]; then TOKEN="$next_val"; fi
    if [ "$arg" = "-u" ]; then URL="$next_val"; fi
done

if [[ ! "$TOKEN" =~ ^[a-zA-Z0-9_-]+$ || ! "$URL" =~ ^https?://[^[:space:]]+$ ]]; then
    echo "用法: bash offline.sh [-o] -t TOKEN -u MASTER_URL" >&2
    exit 1
fi
install -d /opt/hyperrelay
install -m 0755 "$DIR/rel_nodeclient" /opt/hyperrelay/node

cat << EOF > /etc/systemd/system/hyperrelay-node.service
[Unit]
Description=HyperRelay Node Agent
After=network.target

[Service]
Type=simple
ExecStart=/opt/hyperrelay/node $IS_OUTBOUND -t $TOKEN -u $URL -trust-private-network
Restart=always
RestartSec=5
StandardOutput=append:/opt/hyperrelay/node.log
StandardError=append:/opt/hyperrelay/node.log

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now hyperrelay-node
sleep 2
systemctl status hyperrelay-node --no-pager
`;

fs.mkdirSync(distDir, { recursive: true });
const tmpDir = fs.mkdtempSync(path.join(distDir, 'offline-'));
const stagedNode = path.join(tmpDir, 'rel_nodeclient');

function packageNode(binary, archive) {
  fs.copyFileSync(binary, stagedNode);
  execFileSync('tar', ['-czf', archive, '-C', tmpDir, 'offline.sh', 'rel_nodeclient']);
  console.log('[Success] ' + path.relative(rootDir, archive));
}

try {
  fs.writeFileSync(path.join(tmpDir, 'offline.sh'), offlineSh, { mode: 0o755 });
  packageNode(binNode, path.join(distDir, 'deploy_pkg.tar.gz'));
  if (process.argv.includes('--web')) {
    fs.mkdirSync(downloadDir, { recursive: true });
    for (const arch of ['amd64', 'arm64']) {
      let binary = path.join(downloadDir, 'node_linux_' + arch);
      if (!fs.existsSync(binary)) {
        binary = path.join(distDir, 'offline-node-linux-' + arch);
        execFileSync('go', ['build', '-ldflags', '-s -w', '-o', binary, './cmd/node'], {
          cwd: rootDir,
          env: { ...process.env, CGO_ENABLED: '0', GOOS: 'linux', GOARCH: arch },
          stdio: 'inherit',
        });
      }
      packageNode(binary, path.join(downloadDir, 'hyperrelay-offline-linux-' + arch + '.tar.gz'));
    }
  }
} finally {
  if (path.dirname(path.resolve(tmpDir)) === distDir) {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}
