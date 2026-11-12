// Reuse the documented lab. Credentials stay in the existing infrastructure
// document (or environment overrides), never in result files or command logs.
const fs = require('fs');
const path = require('path');
const { Client } = require('ssh2');

const root = path.resolve(__dirname, '../../..');
const hosts = { master: '192.168.0.194', ingress: '192.168.0.235', egress: '192.168.0.206', target: '192.168.0.107', client: '192.168.0.247' };
function config(host) {
  if (!Object.values(hosts).includes(host)) throw new Error('Host is outside the documented lab');
  const doc = fs.readFileSync(path.join(root, 'docs/TEST_ENVIRONMENT_INFRASTRUCTURE.md'), 'utf8');
  const row = doc.split(/\r?\n/).find(line => line.startsWith('|') && line.includes('`' + host + '`'));
  if (!row) throw new Error('Missing documented SSH configuration for ' + host);
  const columns = row.split('|').map(s => s.replace(/`/g, '').trim());
  const hostPassword = host === hosts.master ? process.env.NYANPASS_MASTER_SSH_PASSWORD : undefined;
  const password = hostPassword || process.env.NYANPASS_REVIEW_SSH_PASSWORD || columns[8];
  if (password.startsWith('<')) throw new Error('Set the SSH password environment variable for the test host');
  return { host, port: Number(columns[6]), username: columns[7], password, readyTimeout: 15000,
    keepaliveInterval: 5000, keepaliveCountMax: 3 };
}
async function connect(host) {
  for (let attempt = 1; attempt <= 3; attempt++) {
    const conn = new Client();
    try {
      await new Promise((resolve, reject) => conn.once('ready', resolve).once('error', reject).connect(config(host)));
      return conn;
    } catch (error) {
      conn.on('error', () => {});
      conn.end();
      const transient = /timed out|ECONNRESET|ETIMEDOUT|EPIPE|socket.*closed/i.test(error.message);
      connectionEvents.push({ host, attempt, time: new Date().toISOString(), message: error.message });
      if (connectionEvents.length > 256) connectionEvents.shift();
      if (!transient || attempt === 3) throw new Error('SSH ' + host + ' handshake (' + attempt + '/3): ' + error.message);
      await new Promise(resolve => setTimeout(resolve, attempt * 250));
    }
  }
}
const connectionEvents = [];
function takeConnectionEvents() { return connectionEvents.splice(0); }
async function exec(host, command, input = '') {
  const conn = await connect(host);
  try {
    return await new Promise((resolve, reject) => conn.exec(command, (err, stream) => {
      if (err) return reject(err);
      let stdout = '', stderr = '';
      stream.on('data', data => stdout += data).stderr.on('data', data => stderr += data);
      stream.once('close', (code, signal) => resolve({ host, code, signal, stdout, stderr }));
      stream.once('error', reject);
      stream.end(input);
    }));
  } finally { conn.end(); }
}
async function upload(host, localPath, remotePath) {
  const conn = await connect(host);
  try {
    await new Promise((resolve, reject) => conn.sftp((err, sftp) => {
      if (err) return reject(err);
      sftp.fastPut(localPath, remotePath, err => err ? reject(err) : resolve());
    }));
  } finally { conn.end(); }
}
async function download(host, remotePath, localPath) {
  const conn = await connect(host);
  try {
    await new Promise((resolve, reject) => conn.sftp((err, sftp) => {
      if (err) return reject(err);
      sftp.fastGet(remotePath, localPath, err => err ? reject(err) : resolve());
    }));
  } finally { conn.end(); }
}
function save(name, value) {
  const dir = path.join(root, 'docs/benchmarks/2026-10-27/forwarding-review');
  fs.mkdirSync(dir, { recursive: true });
  fs.writeFileSync(path.join(dir, name + '.json'), JSON.stringify(value, null, 2) + '\n');
}
module.exports = { root, hosts, exec, upload, download, save, takeConnectionEvents };
