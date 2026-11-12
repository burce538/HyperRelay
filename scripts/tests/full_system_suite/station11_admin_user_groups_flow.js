const puppeteer = require('puppeteer-core');
const path = require('path');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';
const ARTIFACT_DIR = 'C:\\Users\\jacken\\.gemini\\antigravity\\brain\\7d981e2f-f01e-4dcd-83fb-5004df2ce5d0';

async function runStation11Test() {
  console.log('================================================================');
  console.log('>>> [STATION 11] Admin User Groups & Access Policy Control   <<<');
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

  // 2. Test Feature: User Group List Query & Default Group 1 Consistency
  console.log('\n--- 1. Testing User Group List Query & Baseline State ---');
  const listRes = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup`, {
    headers: { 'Authorization': authAdmin }
  })).json();

  const dbDefaultCountSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM users WHERE group_id=1').fetchone()[0])"`;
  const dbDefaultCount = parseInt((await execRemote(dbDefaultCountSql)).stdout.trim(), 10);
  const defaultGroup = listRes.data?.find(g => g.id === 1);

  if (listRes.code === 0 && defaultGroup && defaultGroup.name === '默认用户组' && defaultGroup.user_count === dbDefaultCount) {
    record('User Group List Query', 'GET /api/v1/admin/usergroup', 'DB user_groups & users.group_id count', 'PASS', `Default group #1 present with user_count=${defaultGroup.user_count} matching DB`);
  } else {
    record('User Group List Query', 'GET /api/v1/admin/usergroup', 'DB user_groups & users.group_id count', 'FAIL', `List code: ${listRes.code}, defaultGroup: ${JSON.stringify(defaultGroup)}, DBCount: ${dbDefaultCount}`);
    throw new Error('User Group list check failed');
  }

  // 3. Test Feature: Auto-Increment User Group Creation
  console.log('\n--- 2. Testing Auto-Increment User Group Creation ---');
  const autoGroupName = `S11_Auto_${Date.now().toString().slice(-6)}`;
  const autoCreateRes = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ name: autoGroupName })
  })).json();

  const autoGroupId = autoCreateRes.data?.id;
  const dbAutoCheckSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT name FROM user_groups WHERE id=${autoGroupId}').fetchone()[0])"`;
  const dbAutoName = (await execRemote(dbAutoCheckSql)).stdout.trim();

  if (autoCreateRes.code === 0 && autoGroupId > 1 && dbAutoName === autoGroupName) {
    record('Auto ID Creation', 'PUT /api/v1/admin/usergroup (no ID)', 'DB user_groups autoIncrement', 'PASS', `Created Group #${autoGroupId} (${autoGroupName}) verified in DB`);
  } else {
    record('Auto ID Creation', 'PUT /api/v1/admin/usergroup (no ID)', 'DB user_groups autoIncrement', 'FAIL', `Res: ${JSON.stringify(autoCreateRes)}, DBName: ${dbAutoName}`);
    throw new Error('Auto ID creation failed');
  }

  // 4. Test Feature: Custom ID User Group Creation
  console.log('\n--- 3. Testing Custom Specific ID User Group Creation ---');
  const customGid = 9911;
  const customGroupName = `S11_Custom_${customGid}`;
  const customCreateRes = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ id: customGid, name: customGroupName })
  })).json();

  const dbCustomCheckSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT id FROM user_groups WHERE id=${customGid}').fetchone()[0])"`;
  const dbCustomId = parseInt((await execRemote(dbCustomCheckSql)).stdout.trim(), 10);

  if (customCreateRes.code === 0 && customCreateRes.data?.id === customGid && dbCustomId === customGid) {
    record('Custom ID Creation', `PUT /api/v1/admin/usergroup (id: ${customGid})`, 'DB user_groups explicit ID', 'PASS', `Created Group #${customGid} (${customGroupName}) verified in DB`);
  } else {
    record('Custom ID Creation', `PUT /api/v1/admin/usergroup (id: ${customGid})`, 'DB user_groups explicit ID', 'FAIL', `Res: ${JSON.stringify(customCreateRes)}, DBId: ${dbCustomId}`);
    throw new Error('Custom ID creation failed');
  }

  // 5. Test Feature: Duplicate ID Collision Rejection
  console.log('\n--- 4. Testing Duplicate ID Collision Protection ---');
  const dupCreateRes = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ id: customGid, name: 'Collision_Attempt' })
  })).json();

  if (dupCreateRes.code === -1 && dupCreateRes.msg.includes('已存在')) {
    record('Duplicate ID Collision Guard', `PUT /api/v1/admin/usergroup (duplicate id: ${customGid})`, 'Backend Conflict Validation', 'PASS', `Collision correctly rejected: "${dupCreateRes.msg}"`);
  } else {
    record('Duplicate ID Collision Guard', `PUT /api/v1/admin/usergroup (duplicate id: ${customGid})`, 'Backend Conflict Validation', 'FAIL', `Unexpected response: ${JSON.stringify(dupCreateRes)}`);
    throw new Error('Duplicate ID guard failed');
  }

  // 6. Test Feature: User Group Update (Name & ShowOrder)
  console.log('\n--- 5. Testing User Group Update ---');
  const updatedName = `S11_Renamed_${customGid}`;
  const updateRes = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup/${customGid}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ name: updatedName, show_order: 55 })
  })).json();

  const dbUpdateCheckSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT name, show_order FROM user_groups WHERE id=${customGid}').fetchone())"`;
  const dbUpdatedValues = (await execRemote(dbUpdateCheckSql)).stdout.trim();

  if (updateRes.code === 0 && dbUpdatedValues.includes(updatedName) && dbUpdatedValues.includes('55')) {
    record('User Group Update', `POST /api/v1/admin/usergroup/${customGid}`, 'DB user_groups record update', 'PASS', `Updated name -> ${updatedName}, show_order -> 55 in DB: ${dbUpdatedValues}`);
  } else {
    record('User Group Update', `POST /api/v1/admin/usergroup/${customGid}`, 'DB user_groups record update', 'FAIL', `Res: ${JSON.stringify(updateRes)}, DB: ${dbUpdatedValues}`);
    throw new Error('User Group update failed');
  }

  // 7. Test Feature: User Group Name Cross-System Propagation to /user/info
  console.log('\n--- 6. Testing Downstream User Profile Reflection ---');
  const testUname = `s11_user_${Date.now().toString().slice(-6)}`;
  const userCreateRes = await (await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUname })
  })).json();
  const testUid = userCreateRes.data?.id;

  // Bind user to group customGid
  await fetch(`${BASE_URL}/api/v1/admin/user/${testUid}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ group_id: customGid })
  });

  // Login as test user
  const testUserLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUname, password: '123456' })
  })).json();
  const authTestUser = testUserLoginRes.data;

  // Query /user/info
  const userInfoRes = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authTestUser }
  })).json();

  if (userInfoRes.code === 0 && userInfoRes.data?.group_name === updatedName && userInfoRes.data?.group_id === customGid) {
    record('Profile GroupName Reflection', `Admin Group Rename (${updatedName})`, 'Downstream /api/v1/user/info & TopNav/Profile', 'PASS', `User #${testUid} dynamically resolved group_name: "${userInfoRes.data?.group_name}"`);
  } else {
    record('Profile GroupName Reflection', `Admin Group Rename (${updatedName})`, 'Downstream /api/v1/user/info & TopNav/Profile', 'FAIL', `UserInfo: ${JSON.stringify(userInfoRes)}`);
    throw new Error('Profile group_name reflection failed');
  }

  // 8. Test Feature: Dynamic User Count in /admin/usergroup
  console.log('\n--- 7. Testing Dynamic user_count Calculation ---');
  const groupListWithUser = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup`, {
    headers: { 'Authorization': authAdmin }
  })).json();
  const targetGroupWithUser = groupListWithUser.data?.find(g => g.id === customGid);

  if (targetGroupWithUser && targetGroupWithUser.user_count === 1) {
    record('User Count Telemetry', `User Assignment (group_id: ${customGid})`, 'Admin usergroup list user_count aggregator', 'PASS', `Group #${customGid} accurately reports user_count = 1`);
  } else {
    record('User Count Telemetry', `User Assignment (group_id: ${customGid})`, 'Admin usergroup list user_count aggregator', 'FAIL', `Reported user_count: ${targetGroupWithUser?.user_count}`);
    throw new Error('User count telemetry failed');
  }

  // 9. Test Feature: Downstream Station 5 & 6 Permission Gate (CheckUserGroupPermission)
  console.log('\n--- 8. Testing Downstream Device Group Access Gate ---');
  const dgOriginal = await (await fetch(`${BASE_URL}/api/v1/admin/devicegroup`, { headers: { 'Authorization': authAdmin } })).json();
  const dg1 = dgOriginal.data.find(d => d.id === 1);
  const origEnableForGid = dg1.enable_for_gid || '1';

  // Set DG 1 enable_for_gid to "1,2" (excludes customGid 9911)
  await fetch(`${BASE_URL}/api/v1/admin/devicegroup/1`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable_for_gid: '1,2' })
  });

  const ruleBlockedRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'Blocked_Rule',
      type: 'tcp',
      device_group_in: 1,
      device_group_out: 1,
      target_host: '1.1.1.1',
      target_port: 80
    })
  })).json();

  // Set DG 1 enable_for_gid to include customGid "1,2,9911"
  await fetch(`${BASE_URL}/api/v1/admin/devicegroup/1`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable_for_gid: `1,2,${customGid}` })
  });

  const ruleAllowedRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'Allowed_Rule',
      type: 'tcp',
      device_group_in: 1,
      device_group_out: 1,
      target_host: '1.1.1.1',
      target_port: 80
    })
  })).json();

  // Cleanup created rule
  if (ruleAllowedRes.data?.id) {
    await fetch(`${BASE_URL}/api/v1/user/forward/${ruleAllowedRes.data.id}`, {
      method: 'DELETE',
      headers: { 'Authorization': authTestUser }
    });
  }

  // Restore DG 1 enable_for_gid
  await fetch(`${BASE_URL}/api/v1/admin/devicegroup/1`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ enable_for_gid: origEnableForGid })
  });

  if (ruleBlockedRes.code !== 0 && ruleBlockedRes.msg.includes('无权使用') && ruleAllowedRes.code === 0 && ruleAllowedRes.data?.id > 0) {
    record('Group Permission Gate', `UserGroup ID ${customGid} <-> DG enable_for_gid`, 'Station 6 Forward Rule Admission Check', 'PASS', `Exclusion correctly blocked: "${ruleBlockedRes.msg}"; Inclusion allowed rule #${ruleAllowedRes.data?.id}`);
  } else {
    record('Group Permission Gate', `UserGroup ID ${customGid} <-> DG enable_for_gid`, 'Station 6 Forward Rule Admission Check', 'FAIL', `Blocked: ${ruleBlockedRes.msg}, Allowed: ${ruleAllowedRes.msg}`);
    throw new Error('Group permission gate failed');
  }

  // 10. Test Feature: Drag-Sort / Reorder User Groups
  console.log('\n--- 9. Testing User Group Reordering ---');
  const reorderRes = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup/reorder`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [customGid, autoGroupId], show_order: [20, 21] })
  })).json();

  const dbCheckOrder1 = (await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT show_order FROM user_groups WHERE id=${customGid}').fetchone()[0])"`)).stdout.trim();
  const dbCheckOrder2 = (await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT show_order FROM user_groups WHERE id=${autoGroupId}').fetchone()[0])"`)).stdout.trim();

  if (reorderRes.code === 0 && dbCheckOrder1 === '20' && dbCheckOrder2 === '21') {
    record('User Group Reorder', 'POST /api/v1/admin/usergroup/reorder', 'DB user_groups.show_order & List Ordering', 'PASS', `Reordered Group #${customGid} -> order 20, Group #${autoGroupId} -> order 21`);
  } else {
    record('User Group Reorder', 'POST /api/v1/admin/usergroup/reorder', 'DB user_groups.show_order & List Ordering', 'FAIL', `Reorder code: ${reorderRes.code}, DB Order: ${dbCheckOrder1}, ${dbCheckOrder2}`);
    throw new Error('User group reorder failed');
  }

  // 11. Test Feature: Group Deletion & Graceful Fallback
  console.log('\n--- 10. Testing Group Deletion & Graceful User Fallback ---');
  const deleteRes = await (await fetch(`${BASE_URL}/api/v1/admin/usergroup`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [customGid, autoGroupId] })
  })).json();

  const dbDelCheck1 = (await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM user_groups WHERE id=${customGid}').fetchone()[0])"`)).stdout.trim();
  const dbDelCheck2 = (await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM user_groups WHERE id=${autoGroupId}').fetchone()[0])"`)).stdout.trim();

  // Check user info after group deletion
  const userInfoAfterDel = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authTestUser }
  })).json();

  // Cleanup test user
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [testUid] })
  });

  if (deleteRes.code === 0 && dbDelCheck1 === '0' && dbDelCheck2 === '0' && userInfoAfterDel.data?.group_name === '默认用户组') {
    record('Group Deletion & Fallback', 'DELETE /api/v1/admin/usergroup', 'DB user_groups purge & User Info Graceful Fallback', 'PASS', `Purged groups #${customGid} and #${autoGroupId}; Orphaned user #${testUid} gracefully fell back to "默认用户组"`);
  } else {
    record('Group Deletion & Fallback', 'DELETE /api/v1/admin/usergroup', 'DB user_groups purge & User Info Graceful Fallback', 'FAIL', `DelCode: ${deleteRes.code}, DB1: ${dbDelCheck1}, DB2: ${dbDelCheck2}, Fallback: ${userInfoAfterDel.data?.group_name}`);
    throw new Error('Group deletion & fallback failed');
  }

  // 12. Test Feature: Puppeteer UI E2E Verification
  console.log('\n--- 11. Testing User Groups UI Rendering via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: 'new',
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.setViewport({ width: 1600, height: 1000 });

  await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input#username');
  await page.type('input#username', 'admin');
  await page.type('input#password', (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || ""));
  await page.click('button[type="submit"]');

  await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
  await sleep(1000);

  // Navigate to /#/admin/user_group
  await page.goto(`${BASE_URL}/#/admin/user_group`, { waitUntil: 'networkidle2' });
  await sleep(2500);

  const pageText = await page.evaluate(() => document.body.innerText);
  if (pageText.includes('用户组管理') && pageText.includes('添加用户组') && pageText.includes('查看说明') && pageText.includes('用户数量')) {
    record('Admin User Groups UI E2E', 'Web UI (/#/admin/user_group)', 'Toolbar, Table, Action Buttons & Modals', 'PASS', 'Admin user groups management page rendered completely with table and action tools');
  } else {
    record('Admin User Groups UI E2E', 'Web UI (/#/admin/user_group)', 'Toolbar, Table, Action Buttons & Modals', 'FAIL', 'Missing expected elements on user groups page');
    throw new Error('Admin user groups UI check failed');
  }

  await browser.close();

  console.log('\n>>> STATION 11 ALL TESTS PASSED! <<<');
  return { station: 'Station 11: Admin User Groups', passed: true, results };
}

if (require.main === module) {
  runStation11Test().catch(err => {
    console.error('STATION 11 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation11Test };
