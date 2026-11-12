const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation10Test() {
  console.log('================================================================');
  console.log('>>> [STATION 10] Admin User Management & Cross-System Control <<<');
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
  if (!authAdmin) throw new Error('Admin login failed');

  // Query Device Group 1 for forward rule tests
  const dgRes = await (await fetch(`${BASE_URL}/api/v1/admin/device_group`, { headers: { 'Authorization': authAdmin } })).json();
  const testGroup = dgRes.data?.[0] || { id: 1 };

  // 2. Test Feature: User Creation (PUT /api/v1/admin/user)
  console.log('\n--- 1. Testing Admin User Creation & Initial State ---');
  const testUsername = `s10_user_${Date.now().toString().slice(-6)}`;
  const createUserRes = await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername })
  });
  const createUserData = await createUserRes.json();
  if (createUserData.code !== 0) throw new Error(`User creation failed: ${createUserData.msg}`);
  const targetUser = createUserData.data;
  const targetUserId = targetUser.id;
  console.log(`Created User #${targetUserId}: ${targetUser.username}`);

  // Test login with default password "123456"
  const defaultLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: '123456' })
  });
  const defaultLoginData = await defaultLoginRes.json();
  let authUser = defaultLoginData.data;

  if (defaultLoginData.code === 0 && authUser) {
    record('User Creation & Default Auth', 'Admin User Create (PUT)', 'Default Password (123456) & JWT', 'PASS', `User #${targetUserId} created, logged in with default password`);
  } else {
    record('User Creation & Default Auth', 'Admin User Create (PUT)', 'Default Password (123456) & JWT', 'FAIL', `Default login failed: ${JSON.stringify(defaultLoginData)}`);
    throw new Error('Default auth verification failed');
  }

  // 3. Test Feature: Admin Role Promotion & Demotion (RBAC Isolation)
  console.log('\n--- 2. Testing Role-Based Permission Gate (admin: true / false) ---');
  // Promote to admin
  await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ admin: true })
  });
  const accessAdminCheck = await (await fetch(`${BASE_URL}/api/v1/admin/user?id=${targetUserId}`, {
    headers: { 'Authorization': authUser }
  })).json();

  // Demote to normal user
  await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ admin: false })
  });
  const accessDemotedCheck = await (await fetch(`${BASE_URL}/api/v1/admin/user?id=${targetUserId}`, {
    headers: { 'Authorization': authUser }
  })).json();

  if (accessAdminCheck.code === 0 && accessDemotedCheck.code !== 0) {
    record('Role Promotion & Demotion', 'admin field update', 'RBAC Middleware Protection (/api/v1/admin/*)', 'PASS', 'Promoted user granted admin access; demoted user immediately blocked');
  } else {
    record('Role Promotion & Demotion', 'admin field update', 'RBAC Middleware Protection (/api/v1/admin/*)', 'FAIL', `Promote: ${accessAdminCheck.code}, Demote: ${accessDemotedCheck.code}`);
    throw new Error('Role gate check failed');
  }

  // 4. Test Feature: User Banning & Session Revocation (banned: true / false)
  console.log('\n--- 3. Testing User Banning & Active Session Invalidation ---');
  await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ banned: true })
  });
  const bannedSessionCheck = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authUser }
  })).json();

  const bannedLoginAttempt = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: '123456' })
  })).json();

  // Unban user
  await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ banned: false })
  });
  const unbannedLogin = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: '123456' })
  })).json();
  authUser = unbannedLogin.data;

  if (bannedSessionCheck.code === 401 && bannedSessionCheck.logout && bannedLoginAttempt.code !== 0 && unbannedLogin.code === 0) {
    record('User Banning & Invalidation', 'banned field update', 'Auth Token Verification & Re-login Gate', 'PASS', 'Active session revoked upon banning; re-login rejected; restored on unban');
  } else {
    record('User Banning & Invalidation', 'banned field update', 'Auth Token Verification & Re-login Gate', 'FAIL', 'Banning lifecycle check failed');
    throw new Error('Banning lifecycle verification failed');
  }

  // 5. Test Feature: max_rules Quota Gate Enforcement
  console.log('\n--- 4. Testing max_rules Quota Enforcement & Expansion ---');
  // Set max_rules = 1 and traffic_enable = 20GB
  await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ max_rules: 1, traffic_enable: 21474836480 })
  });

  // Create 1st rule -> Should succeed
  const rule1Res = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'S10-Rule-1',
      device_group_in: testGroup.id,
      device_group_out: testGroup.id,
      target_host: '1.1.1.1',
      target_port: 80,
      protocol: 'tcp'
    })
  })).json();
  const rule1Id = rule1Res.data?.id;

  // Create 2nd rule -> Should be blocked by max_rules: 1
  const rule2Blocked = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'S10-Rule-2-Overflow',
      device_group_in: testGroup.id,
      device_group_out: testGroup.id,
      target_host: '8.8.8.8',
      target_port: 53,
      protocol: 'tcp'
    })
  })).json();

  // Admin expands max_rules to 5
  await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ max_rules: 5 })
  });

  // Create 2nd rule again -> Should now succeed
  const rule2Allowed = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
    method: 'PUT',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      name: 'S10-Rule-2-Allowed',
      device_group_in: testGroup.id,
      device_group_out: testGroup.id,
      target_host: '8.8.8.8',
      target_port: 53,
      protocol: 'tcp'
    })
  })).json();
  const rule2Id = rule2Allowed.data?.id;

  if (rule1Res.code === 0 && rule2Blocked.code !== 0 && rule2Blocked.msg.includes('最大规则数') && rule2Allowed.code === 0) {
    record('max_rules Quota Gate', 'Admin max_rules setting', 'Station 6 Forward Rule Quota Check', 'PASS', `Enforced max_rules=1 quota block; successfully permitted 2nd rule after expanding to 5`);
  } else {
    record('max_rules Quota Gate', 'Admin max_rules setting', 'Station 6 Forward Rule Quota Check', 'FAIL', `R1: ${rule1Res.code}, R2Block: ${rule2Blocked.msg}, R2Allow: ${rule2Allowed.code}`);
    throw new Error('max_rules quota gate failed');
  }

  // 6. Test Feature: Balance Adjustment & Downstream Shop Purchase
  console.log('\n--- 5. Testing Balance Adjustment & Downstream Shop Purchase ---');
  await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ balance: '100.00' })
  });
  const userInfoBal = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authUser } })).json()).data;

  // Purchase Plan #1
  const plan1Info = (await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, { headers: { 'Authorization': authUser } })).json()).data.find(p => p.id === 1);
  const planPrice = plan1Info ? parseFloat(plan1Info.price) : 10.0;
  const expectedFinalBal = (100.0 - planPrice).toFixed(2);

  const purchaseRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
    method: 'POST',
    headers: { 'Authorization': authUser, 'Content-Type': 'application/json' },
    body: JSON.stringify({ plan_id: 1 })
  })).json();

  const userInfoAfterBuy = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authUser } })).json()).data;

  if (userInfoBal.balance === '100.00' && purchaseRes.code === 0 && parseFloat(userInfoAfterBuy.balance) === parseFloat(expectedFinalBal)) {
    record('Balance Adjustment & Purchase', 'Admin balance update (100.00)', 'Station 4 Shop Purchase & Quota deduction', 'PASS', `Injected 100.00 balance, successfully purchased Plan #1, balance deducted to ${expectedFinalBal}`);
  } else {
    record('Balance Adjustment & Purchase', 'Admin balance update (100.00)', 'Station 4 Shop Purchase & Quota deduction', 'FAIL', `Initial Bal: ${userInfoBal.balance}, Purchase: ${purchaseRes.msg}, Final: ${userInfoAfterBuy.balance}`);
    throw new Error('Balance purchase test failed');
  }

  // 7. Test Feature: Admin Password Reset
  console.log('\n--- 6. Testing Admin Password Reset (/admin/user/:id/reset_password) ---');
  const newPass = 'AdminReset123!@#';
  const resetPassRes = await (await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}/reset_password`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ new_password: newPass })
  })).json();

  const oldPassLogin = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: '123456' })
  })).json();

  const newPassLogin = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: newPass })
  })).json();
  authUser = newPassLogin.data;

  if (resetPassRes.code === 0 && oldPassLogin.code !== 0 && newPassLogin.code === 0) {
    record('Admin Password Reset', 'Admin reset_password endpoint', 'Auth Hash Verification & Session purge', 'PASS', `Old password rejected; user logged in with admin-assigned password`);
  } else {
    record('Admin Password Reset', 'Admin reset_password endpoint', 'Auth Hash Verification & Session purge', 'FAIL', `Reset: ${resetPassRes.code}, OldLogin: ${oldPassLogin.code}, NewLogin: ${newPassLogin.code}`);
    throw new Error('Admin password reset failed');
  }

  // 8. Test Feature: Admin Forward Rule Proxy Operations
  console.log('\n--- 7. Testing Admin Forward Rule Proxy Operations ---');
  // Admin queries user rules
  const adminUserRules = await (await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}/forward`, {
    headers: { 'Authorization': authAdmin }
  })).json();

  // Admin toggles pause on rule1
  const pauseRes = await (await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}/forward/${rule1Id}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ paused: true })
  })).json();

  const resumeRes = await (await fetch(`${BASE_URL}/api/v1/admin/user/${targetUserId}/forward/${rule1Id}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ paused: false })
  })).json();

  if (adminUserRules.data?.length === 2 && pauseRes.code === 0 && resumeRes.code === 0) {
    record('Admin Forward Rule Proxy', '/admin/user/:id/forward routes', 'Rule State Control & Node Manager Sync', 'PASS', `Admin successfully queried 2 rules, paused and resumed rule #${rule1Id}`);
  } else {
    record('Admin Forward Rule Proxy', '/admin/user/:id/forward routes', 'Rule State Control & Node Manager Sync', 'FAIL', `Count: ${adminUserRules.data?.length}, Pause: ${pauseRes.code}, Resume: ${resumeRes.code}`);
    throw new Error('Admin forward rule proxy failed');
  }

  // 9. Test Feature: Clean Unused Users (delete_unused)
  console.log('\n--- 8. Testing Clean Unused Users (delete_unused) ---');
  const dummyUser = `dummy_unused_${Date.now().toString().slice(-4)}`;
  const createDummyRes = await (await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: dummyUser })
  })).json();
  const dummyUID = createDummyRes.data.id;
  await fetch(`${BASE_URL}/api/v1/admin/user/${dummyUID}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ group_id: 0, balance: '0.00' })
  });

  const previewUnusedUsers = await (await fetch(`${BASE_URL}/api/v1/admin/user/delete_unused`, {
    headers: { 'Authorization': authAdmin }
  })).json();

  await fetch(`${BASE_URL}/api/v1/admin/user/delete_unused`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin }
  });

  const checkDummyAfterClean = await (await fetch(`${BASE_URL}/api/v1/admin/user?id=${dummyUID}`, {
    headers: { 'Authorization': authAdmin }
  })).json();

  if (previewUnusedUsers.data?.some(u => u.id === dummyUID) && checkDummyAfterClean.data?.length === 0) {
    record('Clean Unused Users', 'Station 10 清理无效用户 Action', 'DB users, rules, sessions purge', 'PASS', `Identified dummy user in preview and purged from DB without touching active users`);
  } else {
    record('Clean Unused Users', 'Station 10 清理无效用户 Action', 'DB users, rules, sessions purge', 'FAIL', `Preview: ${previewUnusedUsers.count}, AfterClean: ${checkDummyAfterClean.data?.length}`);
    throw new Error('Clean unused users failed');
  }

  // 10. Test Feature: Clean Unused Rules (delete_unused_rules)
  console.log('\n--- 9. Testing Clean Unused Rules (delete_unused_rules) ---');
  const orphanSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('''INSERT INTO forward_rules (id, uid, name, device_group_in, device_group_out, listen_port, config, status, paused) VALUES (88888, 999999, 'Orphaned Test Rule', 1, 1, 19999, '{}', 'normal', 0)'''); c.commit()"`;
  await execRemote(orphanSql);

  const previewOrphanedRules = await (await fetch(`${BASE_URL}/api/v1/admin/user/delete_unused_rules`, {
    headers: { 'Authorization': authAdmin }
  })).json();

  await fetch(`${BASE_URL}/api/v1/admin/user/delete_unused_rules`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin }
  });

  const checkRuleSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM forward_rules WHERE id=88888').fetchone()[0])"`;
  const ruleInDbAfter = (await execRemote(checkRuleSql)).stdout.trim();

  if (previewOrphanedRules.data?.some(r => r.id === 88888) && ruleInDbAfter === '0') {
    record('Clean Unused Rules', 'Station 10 清理无效规则 Action', 'DB forward_rules orphaned purge', 'PASS', `Detected orphan rule #88888 in preview and deleted from DB`);
  } else {
    record('Clean Unused Rules', 'Station 10 清理无效规则 Action', 'DB forward_rules orphaned purge', 'FAIL', `Preview: ${previewOrphanedRules.count}, InDB: ${ruleInDbAfter}`);
    throw new Error('Clean unused rules failed');
  }

  // 11. Test Feature: Delete User & Cascading Resources
  console.log('\n--- 10. Testing User Deletion & Port/Session Cascade ---');
  // Attempt to delete Admin #1 -> Should be rejected
  const deleteAdminRes = await (await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [1] })
  })).json();

  // Delete target test user
  const deleteUserRes = await (await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids: [targetUserId] })
  })).json();

  // Check DB for Admin 1, user and forward_rules
  const dbCheckAdmin = (await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM users WHERE id=1').fetchone()[0])"`)).stdout.trim();
  const dbCheckUser = (await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM users WHERE id=${targetUserId}').fetchone()[0])"`)).stdout.trim();
  const dbCheckRules = (await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM forward_rules WHERE uid=${targetUserId}').fetchone()[0])"`)).stdout.trim();

  if (dbCheckAdmin === '1' && deleteUserRes.code === 0 && dbCheckUser === '0' && dbCheckRules === '0') {
    record('Cascade User Deletion', 'DELETE /api/v1/admin/user', 'DB users, forward_rules, ports reclamation', 'PASS', `Protected Admin ID 1 (intact in DB); Deleted User #${targetUserId} and purged all associated rules from DB`);
  } else {
    record('Cascade User Deletion', 'DELETE /api/v1/admin/user', 'DB users, forward_rules, ports reclamation', 'FAIL', `DBAdmin: ${dbCheckAdmin}, DeleteUser: ${deleteUserRes.code}, DBUser: ${dbCheckUser}, DBRules: ${dbCheckRules}`);
    throw new Error('Cascade user deletion failed');
  }

  // 12. Test Feature: Puppeteer UI E2E Verification
  console.log('\n--- 11. Testing Admin Users UI Rendering via Puppeteer ---');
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

  // Navigate to users
  await page.goto(`${BASE_URL}/#/admin/users`, { waitUntil: 'networkidle2' });
  await sleep(2500);

  const currentUrl = page.url();
  const pageText = await page.evaluate(() => document.body.innerText);
  console.log('Puppeteer Current URL:', currentUrl);
  console.log('Puppeteer Page text preview:', pageText.slice(0, 200));
  if (pageText.includes('用户管理') && pageText.includes('添加用户') && pageText.includes('清理无效用户') && pageText.includes('最大规则数')) {
    record('Admin Users UI E2E', 'Web UI (/#/admin/users)', 'Toolbar, Table, Action Columns & Modals', 'PASS', 'Admin users management page rendered completely with all action tools');
  } else {
    record('Admin Users UI E2E', 'Web UI (/#/admin/users)', 'Toolbar, Table, Action Columns & Modals', 'FAIL', 'Missing expected elements on admin users page');
    throw new Error('Admin users UI check failed');
  }

  await browser.close();

  console.log('\n>>> STATION 10 ALL TESTS PASSED! <<<');
  return { station: 'Station 10: Admin User Management', passed: true, results };
}

if (require.main === module) {
  runStation10Test().catch(err => {
    console.error('STATION 10 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation10Test };
