const http = require('http');

function post(url, body, token) {
  return new Promise((resolve, reject) => {
    const u = new URL(url);
    const postData = JSON.stringify(body);
    const req = http.request({
      hostname: u.hostname,
      port: u.port,
      path: u.pathname,
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'Content-Length': Buffer.byteLength(postData),
        'Authorization': 'Bearer ' + token
      }
    }, res => {
      let d = '';
      res.on('data', c => d += c);
      res.on('end', () => resolve({ status: res.statusCode, body: JSON.parse(d) }));
    });
    req.on('error', reject);
    req.write(postData);
    req.end();
  });
}

async function main() {
  const loginRes = await post('http://192.168.0.194:18888/api/v1/auth/login', {
    username: 'admin',
    password: (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || "")
  }, '');
  const token = loginRes.body.data;
  console.log('Admin token:', token);

  const diag = await post('http://192.168.0.194:18888/api/v1/admin/forward/57/diagnose', {}, token);
  console.log('Diagnose Rule 57:', JSON.stringify(diag.body, null, 2));

  const diag61 = await post('http://192.168.0.194:18888/api/v1/admin/forward/61/diagnose', {}, token);
  console.log('Diagnose Rule 61:', JSON.stringify(diag61.body, null, 2));
}

main().catch(console.error);
