const { uploadFile, execRemote } = require('../../scripts/remote.js');
const path = require('path');

const rootDir = path.resolve(__dirname, '..', '..');

async function main() {
  const masterBin = path.join(rootDir, 'release', 'bin', 'master_linux');
  const tzHtml = path.join(rootDir, 'public', 'tz.html');

  console.log('[Deploy] Uploading release/bin/master_linux to 192.168.0.194 ...');
  await uploadFile(masterBin, '/opt/nyanpass/master_linux');

  console.log('[Deploy] Uploading public/tz.html to 192.168.0.194 ...');
  await uploadFile(tzHtml, '/opt/nyanpass/public/tz.html');

  console.log('[Deploy] Updating container and restarting Master service...');
  const res = await execRemote(
    'chmod +x /opt/nyanpass/master_linux && ' +
    'CONTAINER=$(docker ps -a --format "{{.Names}}" | grep -E "hyperrelay-master|nyanpass-master" | head -n 1) && ' +
    'docker cp /opt/nyanpass/master_linux $CONTAINER:/app/master && ' +
    'docker cp /opt/nyanpass/public/tz.html $CONTAINER:/app/public/tz.html && ' +
    'docker restart $CONTAINER'
  );
  console.log('[Deploy Result]', res.stdout, res.stderr);
  console.log('[Success] Master container updated and restarted successfully.');
}

main().catch(console.error);
