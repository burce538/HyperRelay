const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation2Test() {
  console.log('================================================================');
  console.log('>>> [STATION 2] User Profile, Affiliates & Account Control   <<<');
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
  const authAdmin = (await adminLoginRes.json()).data;

  // Ensure registration is open
  await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ value: JSON.stringify({ title: 'HyperRelay', allow_register: true }) })
  });

  // Create User A for testing
  const userAName = `s2_userA_${Date.now().toString().slice(-5)}`;
  const regARes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: userAName, password: 'Password123!', invite_code: '' })
  });
  const regAData = await regARes.json();
  if (regAData.code !== 0) throw new Error(`Failed to create User A: ${JSON.stringify(regAData)}`);

  // Login as User A
  const loginARes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: userAName, password: 'Password123!' })
  });
  let authUserA = (await loginARes.json()).data;
  const userAInfo = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authUserA } })).json()).data;
  const userAId = userAInfo.id;
  console.log(`User A created: ID = ${userAId}, Username = ${userAName}`);

  // 2. Test Feature: auto_renew toggle
  console.log('\n--- 1. Testing auto_renew toggle ---');
  const toggleRes = await fetch(`${BASE_URL}/api/v1/user/update_column`, {
    method: 'POST',
    headers: { 'Authorization': authUserA, 'Content-Type': 'application/json' },
    body: JSON.stringify({ column: 'auto_renew', value: true })
  });
  const toggleData = await toggleRes.json();
  const dbCheckRenew = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT auto_renew FROM users WHERE id=${userAId}').fetchone())"`);
  if (toggleData.code === 0 && dbCheckRenew.stdout.includes('1')) {
    record('auto_renew=true', 'Profile UI Toggle', 'DB users.auto_renew', 'PASS', 'User auto_renew updated to 1 in DB');
  } else {
    record('auto_renew=true', 'Profile UI Toggle', 'DB users.auto_renew', 'FAIL', `Unexpected: ${toggleData.msg}, DB: ${dbCheckRenew.stdout}`);
    throw new Error('auto_renew toggle failed');
  }

  // 3. Test Feature: Password Reset
  console.log('\n--- 2. Testing Password Reset & Downstream Auth Invalidation ---');
  const resetRes = await fetch(`${BASE_URL}/api/v1/user/reset_password`, {
    method: 'POST',
    headers: { 'Authorization': authUserA, 'Content-Type': 'application/json' },
    body: JSON.stringify({ old_password: 'Password123!', new_password: 'NewPassword456!' })
  });
  const resetData = await resetRes.json();
  if (resetData.code !== 0) throw new Error(`Password reset failed: ${resetData.msg}`);

  // Old password should fail
  const oldLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: userAName, password: 'Password123!' })
  });
  const oldLoginData = await oldLoginRes.json();
  if (oldLoginData.code !== 0) {
    record('Password Reset', 'Profile Form', 'Old Password Rejection', 'PASS', 'Old password rejected');
  } else {
    record('Password Reset', 'Profile Form', 'Old Password Rejection', 'FAIL', 'Old password still worked');
    throw new Error('Old password still valid');
  }

  // New password should succeed
  const newLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: userAName, password: 'NewPassword456!' })
  });
  const newLoginData = await newLoginRes.json();
  if (newLoginData.code === 0 && newLoginData.data) {
    authUserA = newLoginData.data; // update token
    record('Password Reset', 'Profile Form', 'New Password Authentication', 'PASS', 'New password successfully logged in');
  } else {
    record('Password Reset', 'Profile Form', 'New Password Authentication', 'FAIL', 'New password failed to log in');
    throw new Error('New password failed');
  }

  // 4. Test Feature: Invite Code Generation & Invitee Registration
  console.log('\n--- 3. Testing Invite Code Generation & Invitee Relationship Linking ---');
  const customInviteCode = `INV_${Date.now().toString().slice(-6)}`;
  await fetch(`${BASE_URL}/api/v1/user/update_column`, {
    method: 'POST',
    headers: { 'Authorization': authUserA, 'Content-Type': 'application/json' },
    body: JSON.stringify({ column: 'invite_code', value: customInviteCode })
  });

  const userBName = `s2_userB_${Date.now().toString().slice(-5)}`;
  const regBRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: userBName, password: 'Password123!', invite_code: customInviteCode })
  });
  const regBData = await regBRes.json();
  if (regBData.code !== 0) throw new Error(`Invitee register failed: ${JSON.stringify(regBData)}`);

  // Verify in DB that User B's inviter is User A's ID
  const dbCheckInviter = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT id, inviter FROM users WHERE username=\\\"${userBName}\\\"').fetchone())"`);
  console.log('User B DB check:', dbCheckInviter.stdout.trim());
  if (dbCheckInviter.stdout.includes(String(userAId))) {
    record('Invite Code Registration', 'User A invite_code', 'User B users.inviter relation', 'PASS', `User B correctly linked to inviter ID ${userAId}`);
  } else {
    record('Invite Code Registration', 'User A invite_code', 'User B users.inviter relation', 'FAIL', `Expected inviter ${userAId}, got: ${dbCheckInviter.stdout}`);
    throw new Error('Inviter relationship linking failed');
  }

  // 5. Test Feature: Affiliate Commission Transfer to Balance (划转至余额)
  console.log('\n--- 4. Testing Affiliate Commission Transfer to Main Balance ---');
  // Admin funds User A's aff_balance with 50.00 and balance with 10.00
  await fetch(`${BASE_URL}/api/v1/admin/user/${userAId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ aff_balance: '50.00', balance: '10.00' })
  });

  const transferRes = await fetch(`${BASE_URL}/api/v1/user/aff/deposit`, {
    method: 'POST',
    headers: { 'Authorization': authUserA, 'Content-Type': 'application/json' },
    body: JSON.stringify({ amount: '50.00' })
  });
  const transferData = await transferRes.json();
  console.log('Transfer result:', transferData);

  // Check User A's new balances in DB
  const dbCheckBalance = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT balance, aff_balance FROM users WHERE id=${userAId}').fetchone())"`);
  console.log('User A balances after transfer:', dbCheckBalance.stdout.trim());
  const dbCheckAffLog = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT type, amount, message FROM affiliate_logs WHERE uid=${userAId} ORDER BY id DESC LIMIT 1').fetchone())"`);
  console.log('Affiliate Log written:', dbCheckAffLog.stdout.trim());

  if (dbCheckBalance.stdout.includes('60.00') && dbCheckBalance.stdout.includes('0.00') && dbCheckAffLog.stdout.includes('AffiliateLogType_Deposit')) {
    record('Commission Transfer', 'Profile 划转余额 Button', 'DB users.balance & affiliate_logs', 'PASS', 'Transferred 50.00 aff_balance -> main balance, logged in affiliate_logs');
  } else {
    record('Commission Transfer', 'Profile 划转余额 Button', 'DB users.balance & affiliate_logs', 'FAIL', `Balances: ${dbCheckBalance.stdout}, Log: ${dbCheckAffLog.stdout}`);
    throw new Error('Affiliate transfer check failed');
  }

  // 6. Test Feature: UI Profile Rendering via Puppeteer
  console.log('\n--- 5. Testing Profile Page UI Elements via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: 'new',
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input#username', { timeout: 5000 });
  await page.type('input#username', userAName);
  await page.type('input#password', 'NewPassword456!');
  await page.click('button[type="submit"]');
  await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
  await sleep(1000);

  // Navigate to 个人中心 by clicking the menu link
  const menuClicked = await page.evaluate(() => {
    const links = Array.from(document.querySelectorAll('a, .ant-menu-item'));
    const link = links.find(el => el.innerText && el.innerText.includes('个人中心'));
    if (link) {
      link.click();
      return true;
    }
    return false;
  });

  if (!menuClicked) {
    await page.goto(`${BASE_URL}/#/userinfo`, { waitUntil: 'networkidle2' });
  }
  await sleep(2000);

  const profileText = await page.evaluate(() => document.body.innerText);
  console.log('Profile page innerText:', profileText);
  if (profileText.includes('邀请注册') && profileText.includes('自动续费') && profileText.includes('重置密码')) {
    record('Profile UI E2E', 'Web UI (/#/userinfo)', 'DOM Elements & Cards', 'PASS', 'Profile page loaded with all setting cards');
  } else {
    record('Profile UI E2E', 'Web UI (/#/userinfo)', 'DOM Elements & Cards', 'FAIL', 'Missing expected elements on profile page');
    throw new Error('Profile UI check failed');
  }
  await browser.close();

  // Cleanup: Delete User A and User B
  const userBId = JSON.parse(dbCheckInviter.stdout.trim().replace('(', '[').replace(')', ']'))[0];
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify([userAId, userBId])
  });

  console.log('\n>>> STATION 2 ALL TESTS PASSED! <<<');
  return { station: 'Station 2: User Profile & Affiliates', passed: true, results };
}

if (require.main === module) {
  runStation2Test().catch(err => {
    console.error('STATION 2 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation2Test };
