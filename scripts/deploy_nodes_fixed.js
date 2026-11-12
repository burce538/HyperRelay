const { execHost, uploadFileToHost } = require('./remote.js');
const path = require('path');

async function deployNode(host, token) {
  console.log(`[DeployNode] Setting up node on ${host} ...`);
  const localBin = path.join(__dirname, '../release/bin/node_linux');

  await execHost(host, `
    systemctl stop nyanpass-node 2>/dev/null || true
    systemctl disable nyanpass-node 2>/dev/null || true
    systemctl stop hyperrelay-node 2>/dev/null || true
    mkdir -p /opt/hyperrelay /var/log/hyperrelay
  `);

  console.log(`[DeployNode] Uploading node binary to ${host}:/opt/hyperrelay/node ...`);
  await uploadFileToHost(host, localBin, '/opt/hyperrelay/node');

  const unit = [
    '[Unit]',
    'Description=HyperRelay Node Agent',
    'After=network.target',
    '',
    '[Service]',
    'Type=simple',
    'LimitNOFILE=1048576',
    'LimitNPROC=512000',
    'Environment=HYPERRELAY_TRUST_PRIVATE_NETWORK=1',
    `ExecStart=/opt/hyperrelay/node -t ${token} -u http://192.168.0.194:18888 -trust-private-network`,
    'Restart=always',
    'RestartSec=5',
    'StandardOutput=append:/opt/hyperrelay/node.log',
    'StandardError=append:/opt/hyperrelay/node.log',
    '',
    '[Install]',
    'WantedBy=multi-user.target'
  ].join('\n');

  await execHost(host, `
    chmod +x /opt/hyperrelay/node
    cat <<'EOF' > /etc/systemd/system/hyperrelay-node.service
${unit}
EOF
    systemctl daemon-reload
    systemctl enable hyperrelay-node
    systemctl restart hyperrelay-node
  `);

  const res = await execHost(host, 'systemctl is-active hyperrelay-node');
  console.log(`[DeployNode] ${host} hyperrelay-node status:`, res.stdout.trim());
}

async function main() {
  await deployNode('192.168.0.235', (process.env.NYANPASS_REVIEW_NODE_TOKEN_1 || ""));
  await deployNode('192.168.0.206', (process.env.NYANPASS_REVIEW_NODE_TOKEN_2 || ""));
}

main().catch(err => {
  console.error('[DeployNode FAILED]:', err);
  process.exit(1);
});
