const fs = require('fs');
const { execFileSync } = require('child_process');
const path = require('path');

const rootDir = path.resolve(__dirname, '..', '..');
const binNode = path.join(rootDir, 'release', 'bin', 'node_linux');
const distDir = path.join(rootDir, 'release', 'dist');
const downloadDir = path.join(rootDir, 'public', 'download');
const signingKey = process.env.HYPERRELAY_RELEASE_SIGNING_KEY;

if (!signingKey || !fs.existsSync(signingKey)) {
  console.error('[Error] Set HYPERRELAY_RELEASE_SIGNING_KEY to the private signing key file.');
  process.exit(1);
}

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
TRUST_PRIVATE=""
ALLOW_TARGETS="\${HYPERRELAY_ALLOW_TARGETS:-}"
PUBLIC_KEY="\${HYPERRELAY_RELEASE_PUBLIC_KEY:-/etc/hyperrelay/release-signing.pub}"
for ((i=1; i<=$#; i++)); do
    arg="\${!i}"
    next_index=$((i+1))
    next_val="\${!next_index}"
    if [ "$arg" = "-o" ]; then IS_OUTBOUND="-o"; fi
    if [ "$arg" = "-t" ]; then TOKEN="$next_val"; fi
    if [ "$arg" = "-u" ]; then URL="$next_val"; fi
    if [ "$arg" = "--trust-private-network" ]; then TRUST_PRIVATE="-trust-private-network"; fi
    if [ "$arg" = "--allow-targets" ] || [ "$arg" = "-allow-targets" ]; then ALLOW_TARGETS="$next_val"; fi
done

ALLOW_TARGETS_FLAG=""
if [ -n "$ALLOW_TARGETS" ]; then
    if [[ ! "$ALLOW_TARGETS" =~ ^[0-9a-fA-F.:/@,]+$ ]]; then
        echo "错误: --allow-targets 格式无效: $ALLOW_TARGETS" >&2
        exit 1
    fi
    ALLOW_TARGETS_FLAG="-allow-targets $ALLOW_TARGETS"
fi

if [[ ! "$TOKEN" =~ ^[a-zA-Z0-9_-]+$ || ! "$URL" =~ ^https?://[][a-zA-Z0-9._:/-]+$ ]]; then
    echo "用法: bash offline.sh [-o] -t TOKEN -u MASTER_URL [--trust-private-network]" >&2
    exit 1
fi
if [[ "$URL" != https://* && -z "$TRUST_PRIVATE" ]]; then
    echo "HTTP 需要显式指定 --trust-private-network" >&2
    exit 1
fi
openssl dgst -sha256 -verify "$PUBLIC_KEY" -signature "$DIR/rel_nodeclient.sig" "$DIR/rel_nodeclient"
install -d /opt/hyperrelay
stage=$(mktemp /opt/hyperrelay/.node.XXXXXXXX)
trap 'rm -f "$stage"' EXIT
install -m 0755 "$DIR/rel_nodeclient" "$stage"
mv -f "$stage" /opt/hyperrelay/node

cat << EOF > /etc/systemd/system/hyperrelay-node.service
[Unit]
Description=HyperRelay Node Agent
After=network.target

[Service]
Type=simple
ExecStart=/opt/hyperrelay/node $IS_OUTBOUND -t $TOKEN -u $URL $TRUST_PRIVATE $ALLOW_TARGETS_FLAG
Restart=always
RestartSec=5
StandardOutput=append:/opt/hyperrelay/node.log
StandardError=append:/opt/hyperrelay/node.log

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable hyperrelay-node
systemctl restart hyperrelay-node
sleep 2
systemctl status hyperrelay-node --no-pager
`;

fs.mkdirSync(distDir, { recursive: true });
const tmpDir = fs.mkdtempSync(path.join(distDir, 'offline-'));
const stagedNode = path.join(tmpDir, 'rel_nodeclient');

function packageNode(binary, archive) {
  fs.copyFileSync(binary, stagedNode);
  const signature = stagedNode + '.sig';
  execFileSync('openssl', ['dgst', '-sha256', '-sign', signingKey, '-out', signature, stagedNode]);
  execFileSync('tar', ['-czf', archive, '-C', tmpDir, 'offline.sh', 'rel_nodeclient', 'rel_nodeclient.sig']);
  console.log('[Success] ' + path.relative(rootDir, archive));
}

try {
  fs.writeFileSync(path.join(tmpDir, 'offline.sh'), offlineSh, { mode: 0o755 });
  packageNode(binNode, path.join(distDir, 'deploy_pkg.tar.gz'));
  if (process.argv.includes('--web')) {
    fs.mkdirSync(downloadDir, { recursive: true });
    for (const arch of ['amd64', 'arm64']) {
      const binary = path.join(tmpDir, 'node_linux_' + arch);
      execFileSync('go', ['build', '-ldflags', '-s -w', '-o', binary, './cmd/node'], {
          cwd: rootDir,
          env: { ...process.env, CGO_ENABLED: '0', GOOS: 'linux', GOARCH: arch },
          stdio: 'inherit',
      });
      packageNode(binary, path.join(downloadDir, 'hyperrelay-offline-linux-' + arch + '.tar.gz'));
      fs.copyFileSync(binary, path.join(downloadDir, 'node_linux_' + arch));
      fs.copyFileSync(stagedNode + '.sig', path.join(downloadDir, 'node_linux_' + arch + '.sig'));
    }
  }
} finally {
  if (path.dirname(path.resolve(tmpDir)) === distDir) {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}
