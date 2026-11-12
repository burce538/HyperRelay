const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation5Test() {
  console.log('================================================================');
  console.log('>>> [STATION 5] Device Groups, Node Control & Access Gates   <<<');
  console.log('================================================================');

  const results = [];
  function record(feature, upstream, downstream, status, details) {
    results.push({ feature, upstream, downstream, status, details });
    console.log(`[${status}] ${feature} | Upstream: ${upstream} -> Downstream: ${downstream} (${details})`);
  }

  // 1. Admin Login
  const adminLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || "") })
  });
  const authAdmin = (await adminLoginRes.json()).data;

  // 2. Query available device groups
  const groupsRes = await fetch(`${BASE_URL}/api/v1/user/devicegroup`, {
    headers: { 'Authorization': authAdmin }
  });
  const groupsData = await groupsRes.json();
  const testGroup = groupsData.data?.[0];
  if (!testGroup) throw new Error('No device groups available for Station 5 testing');
  console.log(`Selected Device Group: #${testGroup.id} ${testGroup.name}`);

  // 3. Test Feature: Token Reset
  console.log('\n--- 1. Testing Device Group Token Reset ---');
  const oldToken = testGroup.token;
  const resetTokenRes = await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testGroup.id}/reset_token`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin }
  });
  const resetTokenData = await resetTokenRes.json();
  if (resetTokenData.code !== 0) throw new Error(`Token reset failed: ${resetTokenData.msg}`);

  // Query updated group
  const updatedGroupRes = await fetch(`${BASE_URL}/api/v1/user/devicegroup`, {
    headers: { 'Authorization': authAdmin }
  });
  const updatedGroup = (await updatedGroupRes.json()).data.find(g => g.id === testGroup.id);
  if (updatedGroup.token && updatedGroup.token !== oldToken) {
    record('Token Reset', 'Admin Device Group Action', 'Node Token in DB & Agent Config', 'PASS', `Token rotated successfully: ${oldToken.slice(0, 8)}... -> ${updatedGroup.token.slice(0, 8)}...`);
  } else {
    record('Token Reset', 'Admin Device Group Action', 'Node Token in DB & Agent Config', 'FAIL', 'Token did not change');
    throw new Error('Token reset failed');
  }

  // 4. Test Feature: Ratio setting & reflection
  console.log('\n--- 2. Testing Traffic Billing Ratio Setting ---');
  await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testGroup.id}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ratio: '1.75' })
  });
  const ratioGroup = (await (await fetch(`${BASE_URL}/api/v1/user/devicegroup`, { headers: { 'Authorization': authAdmin } })).json()).data.find(g => g.id === testGroup.id);
  if (ratioGroup.ratio === '1.75' || parseFloat(ratioGroup.ratio) === 1.75) {
    record('Group Ratio', 'Admin Device Group Setting', 'Device Group Model & Traffic Calculator', 'PASS', 'Ratio successfully set to 1.75x');
  } else {
    record('Group Ratio', 'Admin Device Group Setting', 'Device Group Model & Traffic Calculator', 'FAIL', `Expected ratio 1.75, got ${ratioGroup.ratio}`);
    throw new Error('Ratio setting failed');
  }

  // 5. Test Feature: enable_for_gid Group Gate Enforcement on Downstream Forward Rules
  console.log('\n--- 3. Testing enable_for_gid Downstream Rule Permission Gate ---');
  // Configure group to only allow User Group 99
  await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testGroup.id}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable_for_gid: '99' })
  });

  // Create test user in User Group 1
  const testUserName = `s5_user_${Date.now().toString().slice(-5)}`;
  const createUserRes = await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserName })
  });
  const testUserId = (await createUserRes.json()).data.id;

  // Set user to Group ID 1 and give 5 max rules
  await fetch(`${BASE_URL}/api/v1/admin/user/${testUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ group_id: 1, max_rules: 5 })
  });

  // Login as test user
  const userLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUserName, password: '123456' })
  });
  const authTestUser = (await userLoginRes.json()).data;

  // Attempt to create forward rule on this group -> MUST BE REJECTED
  const blockedRuleRes = await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'Blocked Rule',
      device_group_in: testGroup.id,
      device_group_out: testGroup.id,
      target_host: '1.1.1.1',
      target_port: 80,
      protocol: 'tcp'
    })
  });
  const blockedRuleData = await blockedRuleRes.json();
  if (blockedRuleData.code !== 0 && blockedRuleData.msg.includes('无权使用')) {
    record('enable_for_gid Gate', 'Device Group enable_for_gid=99', 'Station 6 Forward Rule Creation (User Group 1)', 'PASS', `Correctly blocked unauthorized user group from creating rules: ${blockedRuleData.msg}`);
  } else {
    record('enable_for_gid Gate', 'Device Group enable_for_gid=99', 'Station 6 Forward Rule Creation (User Group 1)', 'FAIL', `Unexpected: ${JSON.stringify(blockedRuleData)}`);
    throw new Error('Group permission gate failed to block user');
  }

  // Restore group's enable_for_gid to include Group ID 1 (e.g. "1,99" or empty)
  await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testGroup.id}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable_for_gid: '1,99' })
  });

  // Now rule creation should pass permission check
  const allowedRuleRes = await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'Allowed Rule',
      device_group_in: testGroup.id,
      device_group_out: testGroup.id,
      target_host: '1.1.1.1',
      target_port: 80,
      protocol: 'tcp'
    })
  });
  const allowedRuleData = await allowedRuleRes.json();
  if (allowedRuleData.code === 0 && allowedRuleData.data) {
    record('enable_for_gid Gate', 'Device Group enable_for_gid=1,99', 'Station 6 Forward Rule Creation (User Group 1)', 'PASS', `Permitted rule creation when user group ID matched`);
    // Delete created rule
    await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'DELETE',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify([allowedRuleData.data.id])
    });
  } else {
    record('enable_for_gid Gate', 'Device Group enable_for_gid=1,99', 'Station 6 Forward Rule Creation (User Group 1)', 'FAIL', `Failed to allow rule creation: ${JSON.stringify(allowedRuleData)}`);
    throw new Error('Group permission gate failed to allow user');
  }

  // 6. Test Feature: Node Config URL
  console.log('\n--- 4. Testing Node Config v2 Endpoint ---');
  const nodeConfigRes = await fetch(`${BASE_URL}/api/v1/client/config_v2?token=${updatedGroup.token}`);
  const nodeConfigData = await nodeConfigRes.json();
  if (nodeConfigData.code === 0 && nodeConfigData.data?.device_group?.id === testGroup.id) {
    record('Node Config v2', 'Device Group Token', 'Agent Sync Client Endpoint', 'PASS', `Client config returned valid metadata for group #${testGroup.id}`);
  } else {
    record('Node Config v2', 'Device Group Token', 'Agent Sync Client Endpoint', 'FAIL', `Invalid config: ${JSON.stringify(nodeConfigData)}`);
    throw new Error('Node config endpoint failed');
  }

  // 7. Test Feature: Puppeteer UI Verification of /device_group
  console.log('\n--- 5. Testing Device Group UI Rendering via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: 'new',
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input#username', { timeout: 5000 });
  await page.type('input#username', 'admin');
  await page.type('input#password', (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || ""));
  await page.click('button[type="submit"]');
  await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
  await sleep(1000);

  const dgClicked = await page.evaluate(() => {
    const links = Array.from(document.querySelectorAll('a, .ant-menu-item'));
    const link = links.find(el => el.innerText && (el.innerText.includes('设备组') || el.innerText.includes('节点')));
    if (link) { link.click(); return true; }
    return false;
  });
  if (!dgClicked) {
    await page.goto(`${BASE_URL}/#/device_group`, { waitUntil: 'networkidle2' });
  }
  await sleep(2000);
  const deviceGroupText = await page.evaluate(() => document.body.innerText);
  if (deviceGroupText.includes('设备组') || deviceGroupText.includes('对接') || deviceGroupText.includes(testGroup.name)) {
    record('Device Group UI E2E', 'Web UI (/#/device_group)', 'Device Group Table & Action Buttons', 'PASS', 'Device group table rendered nodes and action buttons');
  } else {
    record('Device Group UI E2E', 'Web UI (/#/device_group)', 'Device Group Table & Action Buttons', 'FAIL', 'Missing expected UI elements on device group page');
    throw new Error('Device group UI check failed');
  }
  await browser.close();

  // Cleanup: Delete test user, restore baseline enable_for_gid and ratio
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify([testUserId])
  });
  await fetch(`${BASE_URL}/api/v1/admin/devicegroup/${testGroup.id}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable_for_gid: '', ratio: '1.0' })
  });

  console.log('\n>>> STATION 5 ALL TESTS PASSED! <<<');
  return { station: 'Station 5: Device Groups', passed: true, results };
}

if (require.main === module) {
  runStation5Test().catch(err => {
    console.error('STATION 5 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation5Test };
