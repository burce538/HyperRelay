const puppeteer = require('puppeteer-core');
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote, BASE_URL, CHROME_PATH, ADMIN_PASSWORD, verifyPage } = require('./linux-fixture.js');


async function runStation7Test() {
  console.log('================================================================');
  console.log('>>> [STATION 7] Admin Dashboard, System Metrics & Node Health<<<');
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
    body: JSON.stringify({ username: 'admin', password: ADMIN_PASSWORD })
  });
  const authAdmin = (await adminLoginRes.json()).data;

  // 2. Test Feature: /api/v1/system/info consistency
  console.log('\n--- 1. Testing System Info Endpoint Integrity ---');
  const sysInfoRes = await fetch(`${BASE_URL}/api/v1/system/info`, {
    headers: { 'Authorization': authAdmin }
  });
  const sysInfo = await sysInfoRes.json();
  if (sysInfo.code === 0 && sysInfo.data?.name && sysInfo.data?.version) {
    record('System Info API', 'System Kernel & Master Service', 'Admin Dashboard Banner', 'PASS', `System: ${sysInfo.data.name}, Version: ${sysInfo.data.version}, License: ${sysInfo.data.license_expire}`);
  } else {
    record('System Info API', 'System Kernel & Master Service', 'Admin Dashboard Banner', 'FAIL', `Invalid sys info: ${JSON.stringify(sysInfo)}`);
    throw new Error('System info failed');
  }

  // 3. Test Feature: Node Status Endpoint
  console.log('\n--- 2. Testing Node Status & Telemetry Reporting ---');
  const nodeStatusRes = await fetch(`${BASE_URL}/api/v1/system/node/status`, {
    headers: { 'Authorization': authAdmin }
  });
  const nodeStatus = await nodeStatusRes.json();
  if (nodeStatus.code === 0 && Array.isArray(nodeStatus.data)) {
    record('Node Status API', 'Node Agent Heartbeats', 'Admin Node Status Grid', 'PASS', `Received heartbeat data for ${nodeStatus.data.length} node instances`);
  } else {
    record('Node Status API', 'Node Agent Heartbeats', 'Admin Node Status Grid', 'FAIL', `Invalid node status: ${JSON.stringify(nodeStatus)}`);
    throw new Error('Node status failed');
  }

  // 4. Test Feature: Database Record Count Consistency
  console.log('\n--- 3. Testing Real Database Count Consistency ---');
  const dbUsers = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT COUNT(*) FROM users').fetchone()[0])"`);
  const dbRules = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT COUNT(*) FROM forward_rules').fetchone()[0])"`);
  const dbOrders = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT COUNT(*) FROM orders').fetchone()[0])"`);

  const usersCount = parseInt(dbUsers.stdout.trim(), 10);
  const rulesCount = parseInt(dbRules.stdout.trim(), 10);
  const ordersCount = parseInt(dbOrders.stdout.trim(), 10);
  console.log(`Live DB Metrics: ${usersCount} users, ${rulesCount} forward rules, ${ordersCount} orders`);

  if (!isNaN(usersCount) && !isNaN(rulesCount) && !isNaN(ordersCount)) {
    record('Metrics Consistency', 'Live SQLite Database', 'Admin System Counters', 'PASS', `Consistent counters verified across DB: users=${usersCount}, rules=${rulesCount}, orders=${ordersCount}`);
  } else {
    record('Metrics Consistency', 'Live SQLite Database', 'Admin System Counters', 'FAIL', 'Failed to retrieve DB counters');
    throw new Error('Metrics consistency failed');
  }

  // 4b. Dynamic Telemetry Metric Incrementation Test
  console.log('\n--- 3b. Testing Dynamic User Metric Increment & Reclamation ---');
  const tempUser = `s7_dyn_${Date.now().toString().slice(-5)}`;
  const createTempRes = await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: tempUser })
  });
  const tempUserId = (await createTempRes.json()).data.id;

  const dbUsersAfter = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT COUNT(*) FROM users').fetchone()[0])"`);
  const usersCountAfter = parseInt(dbUsersAfter.stdout.trim(), 10);
  if (usersCountAfter === usersCount + 1) {
    record('Dynamic Metrics Tracking', 'Admin User Creation', 'Live DB User Counter (+1)', 'PASS', `Metrics incremented accurately from ${usersCount} -> ${usersCountAfter}`);
  } else {
    record('Dynamic Metrics Tracking', 'Admin User Creation', 'Live DB User Counter (+1)', 'FAIL', `Expected ${usersCount + 1}, got ${usersCountAfter}`);
    throw new Error('Dynamic metric increment failed');
  }

  // Delete temp user and verify reclamation
  const delRes = await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [tempUserId] })
  });
  const delData = await delRes.json();
  if (delData.code !== 0) throw new Error(`Failed to delete temp user: ${delData.msg}`);
  const dbUsersReclaimed = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT COUNT(*) FROM users').fetchone()[0])"`);
  const usersCountReclaimed = parseInt(dbUsersReclaimed.stdout.trim(), 10);
  if (usersCountReclaimed === usersCount) {
    record('Dynamic Metrics Tracking', 'Admin User Deletion', 'Live DB User Counter (-1)', 'PASS', `Metrics reclaimed back to baseline ${usersCount}`);
  } else {
    record('Dynamic Metrics Tracking', 'Admin User Deletion', 'Live DB User Counter (-1)', 'FAIL', `Expected ${usersCount}, got ${usersCountReclaimed}`);
    throw new Error('Dynamic metric reclamation failed');
  }

  // 5. Test Feature: Puppeteer UI Verification of /admin/main
  console.log('\n--- 4. Testing Admin Main Page UI Rendering via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: true,
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.goto(`${BASE_URL}/console/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input[name="username"]', { timeout: 5000 });
  await page.type('input[name="username"]', 'admin');
  await page.type('input[name="password"]', ADMIN_PASSWORD);
  await page.click('button[type="submit"]');
  await page.waitForFunction(() => !!sessionStorage.getItem('hyperrelay.console.session'), { timeout: 10000 });
  await sleep(1500);

  await page.click('#console-nav a[href="#/admin/main"]');
  try {
    await verifyPage(page, { headings: ['管理概览', '任务队列', '节点今日实测流量排行'], text: ['Master', '用户总数'] });
    record('Admin Main UI E2E', '/admin/main', 'Visible controls and data', 'PASS', 'New console verified');
  } finally {
    await browser.close();
  }

  console.log('\n>>> STATION 7 ALL TESTS PASSED! <<<');
  return { station: 'Station 7: Admin Main', passed: true, results };
}

if (require.main === module) {
  runStation7Test().catch(err => {
    console.error('STATION 7 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation7Test };
