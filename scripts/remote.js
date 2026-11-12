const { Client } = require('ssh2');
const fs = require('fs');
const path = require('path');

const SSH_CONFIG = {
  host: '192.168.0.194',
  port: 22,
  username: 'root',
  password: (process.env.NYANPASS_MASTER_SSH_PASSWORD || "")
};

function execRemote(cmd) {
  return new Promise((resolve, reject) => {
    const conn = new Client();
    conn.on('ready', () => {
      conn.exec(cmd, (err, stream) => {
        if (err) {
          conn.end();
          return reject(err);
        }
        let stdout = '';
        let stderr = '';
        stream.on('close', (code) => {
          conn.end();
          resolve({ code, stdout, stderr });
        }).on('data', d => stdout += d).stderr.on('data', d => stderr += d);
      });
    }).on('error', err => reject(err)).connect(SSH_CONFIG);
  });
}

function uploadFile(localPath, remotePath) {
  return new Promise((resolve, reject) => {
    const conn = new Client();
    conn.on('ready', () => {
      conn.sftp((err, sftp) => {
        if (err) {
          conn.end();
          return reject(err);
        }
        sftp.fastPut(localPath, remotePath, (err) => {
          conn.end();
          if (err) reject(err);
          else resolve();
        });
      });
    }).on('error', err => reject(err)).connect(SSH_CONFIG);
  });
}

async function uploadDir(localDir, remoteDir) {
  const conn = new Client();
  await new Promise((resolve, reject) => {
    conn.on('ready', resolve).on('error', reject).connect(SSH_CONFIG);
  });

  const sftp = await new Promise((resolve, reject) => {
    conn.sftp((err, s) => err ? reject(err) : resolve(s));
  });

  async function ensureRemoteDir(dir) {
    try {
      await new Promise((res, rej) => sftp.mkdir(dir, err => err ? res() : res()));
    } catch {}
  }

  async function walkAndUpload(curLocal, curRemote) {
    await ensureRemoteDir(curRemote);
    const entries = fs.readdirSync(curLocal, { withFileTypes: true });
    for (const ent of entries) {
      const loc = path.join(curLocal, ent.name);
      const rem = curRemote + '/' + ent.name;
      if (ent.isDirectory()) {
        await walkAndUpload(loc, rem);
      } else {
        await new Promise((res, rej) => {
          sftp.fastPut(loc, rem, err => err ? rej(err) : res());
        });
      }
    }
  }

  await walkAndUpload(localDir, remoteDir);
  conn.end();
}

function execHost(host, cmd, password = (process.env.NYANPASS_REVIEW_SSH_PASSWORD || "")) {
  return new Promise((resolve, reject) => {
    const conn = new Client();
    conn.on('ready', () => {
      conn.exec(cmd, (err, stream) => {
        if (err) {
          conn.end();
          return reject(err);
        }
        let stdout = '';
        let stderr = '';
        stream.on('close', (code) => {
          conn.end();
          resolve({ code, stdout, stderr });
        }).on('data', d => stdout += d).stderr.on('data', d => stderr += d);
      });
    }).on('error', err => reject(err)).connect({
      host,
      port: 22,
      username: 'root',
      password: host === '192.168.0.194' ? (process.env.NYANPASS_MASTER_SSH_PASSWORD || password) : password,
      readyTimeout: 10000
    });
  });
}

function uploadFileToHost(host, localPath, remotePath, password = (process.env.NYANPASS_REVIEW_SSH_PASSWORD || "")) {
  return new Promise((resolve, reject) => {
    const conn = new Client();
    conn.on('ready', () => {
      conn.sftp((err, sftp) => {
        if (err) {
          conn.end();
          return reject(err);
        }
        sftp.fastPut(localPath, remotePath, (err) => {
          conn.end();
          if (err) reject(err);
          else resolve();
        });
      });
    }).on('error', err => reject(err)).connect({
      host,
      port: 22,
      username: 'root',
      password: host === '192.168.0.194' ? (process.env.NYANPASS_MASTER_SSH_PASSWORD || password) : password,
      readyTimeout: 10000
    });
  });
}

module.exports = { execRemote, uploadFile, uploadDir, execHost, uploadFileToHost };

if (require.main === module) {
  const cmd = process.argv.slice(2).join(' ') || 'docker ps -a && ss -tulpn';
  execRemote(cmd).then(res => {
    console.log('Exit code:', res.code);
    if (res.stdout) console.log(res.stdout);
    if (res.stderr) console.error(res.stderr);
  }).catch(console.error);
}
