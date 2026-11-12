const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation3Test() {
  console.log('================================================================');
  console.log('>>> [STATION 3] Dashboard, Metrics, Quotas & Site Notices     <<<');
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

  // Create a dedicated test user
  const testUser = `s3_user_${Date.now().toString().slice(-5)}`;
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUser })
  });
  const loginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUser, password: '123456' })
  });
  const authUser = (await loginRes.json()).data;
  const userObj = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authUser } })).json()).data;
  const userId = userObj.id;

  // 2. Test Feature: traffic quota & usage reflection
  console.log('\n--- 1. Testing traffic enable/used upstream updates & dashboard reflection ---');
  // Admin sets traffic_enable = 50 GiB (53687091200 bytes) and traffic_used = 12 GiB (12884901888 bytes)
  await fetch(`${BASE_URL}/api/v1/admin/user/${userId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      traffic_enable: 53687091200,
      traffic_used: 12884901888,
      max_rules: 5
    })
  });

  const refreshedInfo = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authUser } })).json()).data;
  if (refreshedInfo.traffic_enable === 53687091200 && refreshedInfo.traffic_used === 12884901888 && refreshedInfo.max_rules === 5) {
    record('Quota Updates', 'Admin User Settings', 'User Info & Dashboard Model', 'PASS', 'Reflected 50GB enable, 12GB used, 5 max_rules');
  } else {
    record('Quota Updates', 'Admin User Settings', 'User Info & Dashboard Model', 'FAIL', `Expected 53687091200/12884901888/5, got ${refreshedInfo.traffic_enable}/${refreshedInfo.traffic_used}/${refreshedInfo.max_rules}`);
    throw new Error('Quota reflection failed');
  }

  // 3. Test Feature: site_notice update & downstream user display
  console.log('\n--- 2. Testing site_notice upstream update & user dashboard display ---');
  const testNoticeContent = `## 📢 [TEST NOTICE] 专线系统全面升级完成 ${Date.now()}`;
  await fetch(`${BASE_URL}/api/v1/admin/kv/site_notice`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ value: testNoticeContent })
  });

  const userNoticeRes = await fetch(`${BASE_URL}/api/v1/user/kv/site_notice`, {
    headers: { 'Authorization': authUser }
  });
  const userNoticeData = await userNoticeRes.json();
  if (userNoticeData.code === 0 && userNoticeData.data.includes('[TEST NOTICE]')) {
    record('site_notice KV', 'Station 8/Admin KV', 'User Dashboard Notice Component', 'PASS', 'User API accurately retrieved updated site notice markdown');
  } else {
    record('site_notice KV', 'Station 8/Admin KV', 'User Dashboard Notice Component', 'FAIL', `Expected notice content, got: ${JSON.stringify(userNoticeData)}`);
    throw new Error('site_notice reflection failed');
  }

  // 4. Test Feature: Puppeteer UI Dashboard Verification
  console.log('\n--- 3. Testing Dashboard Page UI Rendering via Puppeteer ---');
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

  // Navigate to Dashboard (/#/)
  await page.goto(`${BASE_URL}/#/`, { waitUntil: 'networkidle2' });
  await sleep(1500);

  const dashboardText = await page.evaluate(() => document.body.innerText);
  console.log('Dashboard innerText snippet:\n' + dashboardText.substring(0, 300));

  if (dashboardText.includes('TEST NOTICE') && dashboardText.includes('hyperrelay 面板版本') && dashboardText.includes('站点公告')) {
    record('Dashboard UI E2E', 'Web UI (/#/)', 'DOM Metric Cards & Notice Box', 'PASS', 'Dashboard correctly rendered version, site notice and info components');
  } else {
    record('Dashboard UI E2E', 'Web UI (/#/)', 'DOM Metric Cards & Notice Box', 'FAIL', 'Dashboard missing expected metrics or notice');
    throw new Error('Dashboard UI elements check failed');
  }
  await browser.close();

  // Cleanup: Delete test user and restore baseline notice
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify([userId])
  });

  const baselineNotice = `## 🎉 HyperRelay 专线转发系统公告\n- 节点与网络状态正常，延迟低于 15ms\n- 全网双端隧道专线已投入运行\n- 欢迎使用！`;
  await fetch(`${BASE_URL}/api/v1/admin/kv/site_notice`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ value: baselineNotice })
  });

  console.log('\n>>> STATION 3 ALL TESTS PASSED! <<<');
  return { station: 'Station 3: Dashboard & Notices', passed: true, results };
}

if (require.main === module) {
  runStation3Test().catch(err => {
    console.error('STATION 3 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation3Test };
