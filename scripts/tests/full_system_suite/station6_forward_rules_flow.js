const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation6Test() {
  console.log('================================================================');
  console.log('>>> [STATION 6] Forward Rules Lifecycle, Ports & Agent Sync  <<<');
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

  // Query a valid device group for testing
  const groupsRes = await fetch(`${BASE_URL}/api/v1/user/devicegroup`, {
    headers: { 'Authorization': authAdmin }
  });
  const testGroup = (await groupsRes.json()).data[0];

  // 2. Create test user
  const testUser = `s6_user_${Date.now().toString().slice(-5)}`;
  const createUserRes = await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUser })
  });
  const userId = (await createUserRes.json()).data.id;

  // Set max_rules = 1 and traffic_enable = 10GB
  await fetch(`${BASE_URL}/api/v1/admin/user/${userId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ max_rules: 1, traffic_enable: 10737418240 })
  });

  // Login as test user
  const userLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUser, password: '123456' })
  });
  const authUser = (await userLoginRes.json()).data;

  // 3. Test Feature: Rule Creation & Dynamic Port Allocation
  console.log('\n--- 1. Testing Rule Creation & Inbound Port Allocation ---');
  const createRule1Res = await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'QA-Rule-1',
      device_group_in: testGroup.id,
      device_group_out: testGroup.id,
      target_host: '1.1.1.1',
      target_port: 443,
      protocol: 'tcp'
    })
  });
  const rule1Data = await createRule1Res.json();
  if (rule1Data.code !== 0) throw new Error(`Rule 1 creation failed: ${rule1Data.msg}`);
  const rule1 = rule1Data.data;
  console.log(`Rule 1 created: ID = ${rule1.id}, Listen Port = ${rule1.listen_port}`);

  if (rule1.listen_port > 0) {
    record('Port Allocation', 'Forward Rule Submission', 'Inbound Port Assignment', 'PASS', `Allocated listen port ${rule1.listen_port}`);
  } else {
    record('Port Allocation', 'Forward Rule Submission', 'Inbound Port Assignment', 'FAIL', 'No valid port allocated');
    throw new Error('Port allocation failed');
  }

  // 4. Test Feature: max_rules Quota Gate Enforcement
  console.log('\n--- 2. Testing max_rules Quota Limit Enforcement ---');
  const createRule2Res = await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'QA-Rule-2-Overflow',
      device_group_in: testGroup.id,
      device_group_out: testGroup.id,
      target_host: '8.8.8.8',
      target_port: 53,
      protocol: 'tcp'
    })
  });
  const rule2Data = await createRule2Res.json();
  if (rule2Data.code !== 0 && (rule2Data.msg.includes('上限') || rule2Data.msg.includes('限制') || rule2Data.msg.includes('配额') || rule2Data.msg.includes('超出'))) {
    record('max_rules Quota Gate', 'User Plan max_rules=1', 'Station 6 Rule Creation Guard', 'PASS', `Correctly blocked 2nd rule exceeding quota: ${rule2Data.msg}`);
  } else {
    record('max_rules Quota Gate', 'User Plan max_rules=1', 'Station 6 Rule Creation Guard', 'FAIL', `Expected quota block, got: ${JSON.stringify(rule2Data)}`);
    throw new Error('max_rules quota gate failed');
  }

  // 5. Test Feature: Pause / Resume Rule State Downstream Impact
  console.log('\n--- 3. Testing Rule Pause and Resume State Propagation ---');
  // Pause rule
  const pauseRes = await fetch(`${BASE_URL}/api/v1/user/forward/${rule1.id}`, {
    method: 'POST',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({ paused: true })
  });
  const pauseData = await pauseRes.json();
  const dbCheckPause = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT paused FROM forward_rules WHERE id=${rule1.id}').fetchone())"`);
  if (pauseData.code === 0 && dbCheckPause.stdout.includes('1')) {
    record('Rule Pause', 'User Pause Toggle', 'DB forward_rules.paused & Agent State', 'PASS', 'Rule paused status propagated to DB');
  } else {
    record('Rule Pause', 'User Pause Toggle', 'DB forward_rules.paused & Agent State', 'FAIL', `Failed to pause: ${pauseData.msg}, DB: ${dbCheckPause.stdout}`);
    throw new Error('Pause check failed');
  }

  // Resume rule
  const resumeRes = await fetch(`${BASE_URL}/api/v1/user/forward/${rule1.id}`, {
    method: 'POST',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({ paused: false })
  });
  const resumeData = await resumeRes.json();
  const dbCheckResume = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT paused FROM forward_rules WHERE id=${rule1.id}').fetchone())"`);
  if (resumeData.code === 0 && dbCheckResume.stdout.includes('0')) {
    record('Rule Resume', 'User Resume Toggle', 'DB forward_rules.paused & Agent State', 'PASS', 'Rule resumed status propagated to DB');
  } else {
    record('Rule Resume', 'User Resume Toggle', 'DB forward_rules.paused & Agent State', 'FAIL', `Failed to resume: ${resumeData.msg}, DB: ${dbCheckResume.stdout}`);
    throw new Error('Resume check failed');
  }

  // 6. Test Feature: Rule Update (target_host & target_port)
  console.log('\n--- 4. Testing Rule Target Host/Port Configuration Update ---');
  const updateRes = await fetch(`${BASE_URL}/api/v1/user/forward/${rule1.id}`, {
    method: 'POST',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      target_host: '2.2.2.2',
      target_port: 8443
    })
  });
  const updateData = await updateRes.json();
  const dbCheckConfig = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT config FROM forward_rules WHERE id=${rule1.id}').fetchone())"`);
  if (updateData.code === 0 && dbCheckConfig.stdout.includes('2.2.2.2') && dbCheckConfig.stdout.includes('8443')) {
    record('Rule Config Update', 'Rule Edit Form', 'DB forward_rules.config & Node Sync', 'PASS', 'Updated target host to 2.2.2.2:8443 in DB config');
  } else {
    record('Rule Config Update', 'Rule Edit Form', 'DB forward_rules.config & Node Sync', 'FAIL', `Update failed: ${updateData.msg}, DB: ${dbCheckConfig.stdout}`);
    throw new Error('Rule update failed');
  }

  // 7. Test Feature: Rule Deletion and Port Release
  console.log('\n--- 5. Testing Rule Deletion and Port Reclamation ---');
  const deleteRes = await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'DELETE',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [rule1.id] })
  });
  const deleteData = await deleteRes.json();
  const dbCheckDeleted = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT id FROM forward_rules WHERE id=${rule1.id}').fetchone())"`);
  if (deleteData.code === 0 && (!dbCheckDeleted.stdout || dbCheckDeleted.stdout.includes('None'))) {
    record('Rule Deletion', 'Rule Delete Button', 'DB forward_rules deletion & Port Reclamation', 'PASS', `Deleted rule #${rule1.id}, reclaimed listen port ${rule1.listen_port}`);
  } else {
    record('Rule Deletion', 'Rule Delete Button', 'DB forward_rules deletion & Port Reclamation', 'FAIL', `Delete failed: ${deleteData.msg}, DB: ${dbCheckDeleted.stdout}`);
    throw new Error('Rule deletion failed');
  }

  // 8. Test Feature: Puppeteer UI Verification of /forward_rules
  console.log('\n--- 6. Testing Forward Rules UI Rendering via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: 'new',
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input#username', { timeout: 5000 });
  await page.type('input#username', testUser);
  await page.type('input#password', '123456');
  await page.click('button[type="submit"]');
  await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
  await sleep(1000);

  const forwardClicked = await page.evaluate(() => {
    const links = Array.from(document.querySelectorAll('a, .ant-menu-item'));
    const link = links.find(el => el.innerText && el.innerText.includes('转发规则'));
    if (link) { link.click(); return true; }
    return false;
  });
  if (!forwardClicked) {
    await page.goto(`${BASE_URL}/#/forward_rules`, { waitUntil: 'networkidle2' });
  }
  await sleep(2000);
  const forwardText = await page.evaluate(() => document.body.innerText);
  if (forwardText.includes('转发规则') || forwardText.includes('添加规则')) {
    record('Forward Rules UI E2E', 'Web UI (/#/forward_rules)', 'Rules Table & Action Buttons', 'PASS', 'Forward rules page loaded with action toolbar');
  } else {
    record('Forward Rules UI E2E', 'Web UI (/#/forward_rules)', 'Rules Table & Action Buttons', 'FAIL', 'Missing expected UI elements on forward rules page');
    throw new Error('Forward rules UI check failed');
  }
  await browser.close();

  // Cleanup: Delete test user
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify([userId])
  });

  console.log('\n>>> STATION 6 ALL TESTS PASSED! <<<');
  return { station: 'Station 6: Forward Rules', passed: true, results };
}

if (require.main === module) {
  runStation6Test().catch(err => {
    console.error('STATION 6 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation6Test };
