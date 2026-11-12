const { execRemote, uploadFile } = require('./remote.js');
const http = require('http');
const path = require('path');
const { execSync } = require('child_process');

async function deploy() {
  console.log('[Deploy] Uploading release/bin/master_linux to 192.168.0.194:/tmp/master_linux ...');
  const localBin = path.join(__dirname, '../release/bin/master_linux');
  await uploadFile(localBin, '/tmp/master_linux');
  console.log('[Deploy] Binary uploaded successfully.');

  console.log('[Deploy] Packaging and uploading public/ frontend assets ...');
  const publicTar = path.join(__dirname, '../public.tar.gz');
  execSync(`tar -czf "${publicTar}" -C "${path.join(__dirname, '../public')}" .`);
  await uploadFile(publicTar, '/tmp/public.tar.gz');

  console.log('[Deploy] Copying binary and frontend into container and restarting ...');
  const res = await execRemote(`
    chmod +x /tmp/master_linux
    CONTAINER=$(docker ps -a --format "{{.Names}}" | grep -E "hyperrelay-master|nyanpass-master" | head -n 1)
    docker cp /tmp/master_linux $CONTAINER:/app/master
    mkdir -p /tmp/public_new
    rm -rf /tmp/public_new/*
    tar -xzf /tmp/public.tar.gz -C /tmp/public_new/
    docker cp /tmp/public_new/. $CONTAINER:/app/public/
    if [ -d /opt/hyperrelay/public ]; then cp -rf /tmp/public_new/* /opt/hyperrelay/public/; fi
    if [ -d /opt/nyanpass/public ]; then cp -rf /tmp/public_new/* /opt/nyanpass/public/; fi
    docker restart $CONTAINER
  `);
  console.log('[Deploy] Remote exec result code:', res.code, res.stdout, res.stderr);

  console.log('[Deploy] Waiting for Master health check on http://192.168.0.194:18888/api/v1/system/node/status ...');
  for (let i = 0; i < 30; i++) {
    try {
      const ok = await new Promise((resolve) => {
        const req = http.get('http://192.168.0.194:18888/api/v1/system/node/status', { timeout: 2000 }, (r) => {
          if (r.statusCode === 200) resolve(true);
          else resolve(false);
        });
        req.on('error', () => resolve(false));
      });
      if (ok) {
        console.log('[Deploy] Master is online and healthy!');
        process.exit(0);
      }
    } catch {}
    await new Promise(r => setTimeout(r, 1000));
  }
  throw new Error('Master failed to come online after 30 seconds');
}

deploy().catch(err => {
  console.error('[Deploy] FAILED:', err);
  process.exit(1);
});
