const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation1Test() {
  console.log('================================================================');
  console.log('>>> [STATION 1] Authentication, Registration & Access Control <<<');
  console.log('================================================================');

  const results = [];
  function record(feature, upstream, downstream, status, details) {
    results.push({ feature, upstream, downstream, status, details });
    console.log(`[${status}] ${feature} | Upstream: ${upstream} -> Downstream: ${downstream} (${details})`);
  }

  // 1. Get Admin Token
  const adminLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || "") })
  });
  const adminLogin = await adminLoginRes.json();
  const authAdmin = adminLogin.data;
  if (!authAdmin) throw new Error('Admin login failed for test setup');

  // 2. Test Feature: allow_register toggle impact on registration
  console.log('\n--- 1. Testing allow_register upstream toggle impact on downstream registration ---');
  // 2a. Set allow_register: false
  await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ value: JSON.stringify({ title: 'HyperRelay', allow_register: false }) })
  });

  const testUserA = `s1_user_${Date.now().toString().slice(-6)}`;
  const regBlockedRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserA, password: 'Password123!', invite_code: '' })
  });
  const regBlockedData = await regBlockedRes.json();
  if (regBlockedData.code !== 0 && regBlockedData.msg.includes('系统已关闭注册')) {
    record('allow_register=false', 'Station 8 (site_info KV)', 'Station 1 Register API', 'PASS', 'Correctly rejected registration when disabled');
  } else {
    record('allow_register=false', 'Station 8 (site_info KV)', 'Station 1 Register API', 'FAIL', `Expected rejection, got: ${JSON.stringify(regBlockedData)}`);
    throw new Error('Registration gate failed');
  }

  // 2b. Set allow_register: true and test successful registration
  await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ value: JSON.stringify({ title: 'HyperRelay', allow_register: true }) })
  });

  const regOkRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserA, password: 'Password123!', invite_code: '' })
  });
  const regOkData = await regOkRes.json();
  if (regOkData.code === 0) {
    record('allow_register=true', 'Station 8 (site_info KV)', 'Station 1 Register API', 'PASS', `Successfully registered new user ${testUserA}`);
  } else {
    record('allow_register=true', 'Station 8 (site_info KV)', 'Station 1 Register API', 'FAIL', `Failed to register: ${JSON.stringify(regOkData)}`);
    throw new Error('Registration failed when enabled');
  }

  // 2c. Test duplicate username rejection gate
  const regDupRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserA, password: 'Password123!', invite_code: '' })
  });
  const regDupData = await regDupRes.json();
  if (regDupData.code !== 0 && regDupData.msg.includes('用户名已存在')) {
    record('Duplicate Username Gate', 'Station 1 Register API', 'DB User Uniqueness Constraint', 'PASS', 'Correctly rejected duplicate username registration');
  } else {
    record('Duplicate Username Gate', 'Station 1 Register API', 'DB User Uniqueness Constraint', 'FAIL', `Expected duplicate rejection, got: ${JSON.stringify(regDupData)}`);
    throw new Error('Duplicate username gate failed');
  }

  // 2d. Test non-existent invite code rejection gate
  const regBadCodeRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: `fake_${Date.now()}`, password: 'Password123!', invite_code: 'NON_EXISTENT_INVITE_999' })
  });
  const regBadCodeData = await regBadCodeRes.json();
  if (regBadCodeData.code !== 0 && regBadCodeData.msg.includes('邀请码无效或不存在')) {
    record('Invalid Invite Code Gate', 'Station 1 Register API', 'Inviter Validation Engine', 'PASS', 'Correctly rejected invalid invite code registration');
  } else {
    record('Invalid Invite Code Gate', 'Station 1 Register API', 'Inviter Validation Engine', 'FAIL', `Expected invalid invite code rejection, got: ${JSON.stringify(regBadCodeData)}`);
    throw new Error('Invalid invite code gate failed');
  }

  // 3. Test Feature: Login credentials validation
  console.log('\n--- 2. Testing login credentials validation ---');
  // Wrong password
  const badLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserA, password: 'WrongPassword!' })
  });
  const badLoginData = await badLoginRes.json();
  if (badLoginData.code !== 0 && badLoginData.msg.includes('密码错误')) {
    record('Invalid password', 'Login form', 'Auth API', 'PASS', 'Correctly rejected incorrect password');
  } else {
    record('Invalid password', 'Login form', 'Auth API', 'FAIL', `Unexpected response: ${JSON.stringify(badLoginData)}`);
    throw new Error('Invalid login check failed');
  }

  // Valid login
  const goodLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserA, password: 'Password123!' })
  });
  const goodLoginData = await goodLoginRes.json();
  const authUserA = goodLoginData.data;
  if (goodLoginData.code === 0 && authUserA) {
    record('Valid credentials', 'Login form', 'Auth Token Generation', 'PASS', 'Issued valid token for user');
  } else {
    record('Valid credentials', 'Login form', 'Auth Token Generation', 'FAIL', `Failed to login: ${JSON.stringify(goodLoginData)}`);
    throw new Error('Valid login failed');
  }

  // Get User ID
  const userInfoRes = await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authUserA }
  });
  const userInfoData = await userInfoRes.json();
  const userAId = userInfoData.data.id;
  console.log(`Test User ID: ${userAId}`);

  // 4. Test Feature: Banned status upstream impact on downstream active sessions & login
  console.log('\n--- 3. Testing banned user impact on token validity & re-login ---');
  // Ban the user via Admin API
  await fetch(`${BASE_URL}/api/v1/admin/user/${userAId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ banned: true })
  });

  // Existing token must be blocked on protected endpoints
  const blockedReq = await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authUserA }
  });
  const blockedReqData = await blockedReq.json();
  if (blockedReqData.code !== 0 && (blockedReqData.msg.includes('封禁') || blockedReqData.msg.includes('禁用') || blockedReqData.logout)) {
    record('banned=true', 'Admin User Management', 'Active Session Token Validity', 'PASS', 'Immediately revoked access for active JWT session');
  } else {
    record('banned=true', 'Admin User Management', 'Active Session Token Validity', 'FAIL', `Active session not blocked: ${JSON.stringify(blockedReqData)}`);
    throw new Error('Banned active session check failed');
  }

  // Re-login must be blocked
  const bannedLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserA, password: 'Password123!' })
  });
  const bannedLoginData = await bannedLoginRes.json();
  if (bannedLoginData.code !== 0 && (bannedLoginData.msg.includes('禁用') || bannedLoginData.msg.includes('封禁'))) {
    record('banned=true', 'Admin User Management', 'Re-login Attempt', 'PASS', 'Correctly rejected re-login for banned user');
  } else {
    record('banned=true', 'Admin User Management', 'Re-login Attempt', 'FAIL', `Banned user could log in: ${JSON.stringify(bannedLoginData)}`);
    throw new Error('Banned login check failed');
  }

  // Unban user
  await fetch(`${BASE_URL}/api/v1/admin/user/${userAId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ banned: false })
  });

  // 5. Test Feature: Privilege Separation (Normal user accessing Admin endpoints)
  console.log('\n--- 4. Testing Role-Based Privilege Separation ---');
  // Re-login to get fresh token
  const unbannedLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserA, password: 'Password123!' })
  });
  const freshToken = (await unbannedLoginRes.json()).data;

  const adminEndpointAttempt = await fetch(`${BASE_URL}/api/v1/admin/user`, {
    headers: { 'Authorization': freshToken }
  });
  const adminEndpointData = await adminEndpointAttempt.json();
  if (adminEndpointAttempt.status === 403 || adminEndpointData.code === 403 || (adminEndpointData.msg && adminEndpointData.msg.includes('权限'))) {
    record('Role Privilege Separation', 'Normal User Token', 'Admin Protected Routes (/api/v1/admin/*)', 'PASS', 'Blocked normal user from accessing admin endpoints');
  } else {
    record('Role Privilege Separation', 'Normal User Token', 'Admin Protected Routes (/api/v1/admin/*)', 'FAIL', `Normal user accessed admin endpoint: ${JSON.stringify(adminEndpointData)}`);
    throw new Error('Privilege separation failed');
  }

  // 6. Test Feature: UI Login E2E via Puppeteer
  console.log('\n--- 5. Testing UI Login Form via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: 'new',
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input#username', { timeout: 5000 });
  await page.type('input#username', testUserA);
  await page.type('input#password', 'Password123!');
  await page.click('button[type="submit"]');
  await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
  await sleep(1000);

  const storedToken = await page.evaluate(() => localStorage.getItem('Authorization'));
  if (storedToken) {
    record('UI Login Form E2E', 'Web UI (/#/login)', 'Browser LocalStorage & Navigation', 'PASS', 'UI form submitted, stored token and transitioned state');
  } else {
    record('UI Login Form E2E', 'Web UI (/#/login)', 'Browser LocalStorage & Navigation', 'FAIL', 'Token not stored after UI login');
    throw new Error('UI login failed');
  }
  await browser.close();

  // Cleanup: Delete testUserA
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify([userAId])
  });

  console.log('\n>>> STATION 1 ALL TESTS PASSED! <<<');
  return { station: 'Station 1: Auth & Access Control', passed: true, results };
}

if (require.main === module) {
  runStation1Test().catch(err => {
    console.error('STATION 1 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation1Test };
