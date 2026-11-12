const puppeteer = require('puppeteer-core');
const path = require('path');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';
const ARTIFACT_DIR = 'C:\\Users\\jacken\\.gemini\\antigravity\\brain\\7d981e2f-f01e-4dcd-83fb-5004df2ce5d0';

async function runStation17Test() {
  console.log('================================================================');
  console.log('>>> [STATION 17] User Profile & Account Settings Audit       <<<');
  console.log('================================================================');

  const results = [];
  function record(feature, upstream, downstream, status, details) {
    results.push({ feature, upstream, downstream, status, details });
    console.log(`[${status}] ${feature} | Upstream: ${upstream} -> Downstream: ${downstream} (${details})`);
  }

  // 1. Admin Login (for administrative setup & verification)
  const adminLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'admin', password: (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || "") })
  });
  const authAdmin = (await adminLoginRes.json()).data;

  // 2. Setup Dedicated Test User for Userinfo Audit
  const timeSuffix = Date.now().toString().slice(-6);
  const testUsername = `s17_user_${timeSuffix}`;
  let currentPassword = 'Password123!';

  await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: currentPassword })
  });

  const userLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: currentPassword })
  })).json();
  let authUser = userLoginRes.data;

  // Retrieve User ID
  const initialProfile = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authUser }
  })).json();
  const testUserId = initialProfile.data.id;
  console.log(`Setup Test User #${testUserId} (${testUsername})`);

  let testPlanId = null;
  let testRuleId = null;
  let dummyUserId = null;
  let inviteeUserId = null;

  try {
    // Flow 1: User Profile Retrieval & DB Consistency Check
    console.log('\n--- 1. Testing User Profile Retrieval & DB Consistency ---');
    const dbUserSql = `python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); row = c.execute('SELECT username, balance, aff_balance, auto_renew, invite_code FROM users WHERE id=${testUserId}').fetchone(); print(json.dumps(row))"`;
    const [dbUname, dbBal, dbAffBal, dbAutoRenew, dbInviteCode] = JSON.parse((await execRemote(dbUserSql)).stdout.trim());

    if (
      initialProfile.code === 0 &&
      initialProfile.data.username === dbUname &&
      initialProfile.data.balance === dbBal &&
      initialProfile.data.aff_balance === dbAffBal &&
      initialProfile.data.auto_renew === (dbAutoRenew === 1) &&
      initialProfile.data.invite_code === dbInviteCode
    ) {
      record('User Profile Retrieval & DB Consistency', 'GET /api/v1/user/info', 'DB users table fields', 'PASS', `Username=${dbUname}, balance=${dbBal}, aff_balance=${dbAffBal}, auto_renew=${dbAutoRenew}`);
    } else {
      record('User Profile Retrieval & DB Consistency', 'GET /api/v1/user/info', 'DB users table fields', 'FAIL', `API/DB mismatch: API=${JSON.stringify(initialProfile.data)}, DB=[${dbUname}, ${dbBal}, ${dbAffBal}]`);
    }

    // Flow 2: Auto-Renew Toggle (Positive & Negative)
    console.log('\n--- 2. Testing Auto-Renew Toggle Policy ---');
    // Toggle ON
    const toggleOnRes = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'auto_renew', value: true })
    })).json();

    const dbCheckOn = parseInt((await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT auto_renew FROM users WHERE id=${testUserId}').fetchone()[0])"`)).stdout.trim(), 10);

    // Toggle OFF
    const toggleOffRes = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'auto_renew', value: false })
    })).json();

    const dbCheckOff = parseInt((await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT auto_renew FROM users WHERE id=${testUserId}').fetchone()[0])"`)).stdout.trim(), 10);

    if (toggleOnRes.code === 0 && dbCheckOn === 1 && toggleOffRes.code === 0 && dbCheckOff === 0) {
      record('Auto-Renew Toggle Policy', 'POST /api/v1/user/update_column (auto_renew)', 'DB users.auto_renew (1/0)', 'PASS', `Toggled to 1 then 0 successfully`);
    } else {
      record('Auto-Renew Toggle Policy', 'POST /api/v1/user/update_column (auto_renew)', 'DB users.auto_renew (1/0)', 'FAIL', `dbCheckOn=${dbCheckOn}, dbCheckOff=${dbCheckOff}`);
    }

    // Flow 3: Security Column Protection Gate
    console.log('\n--- 3. Testing Security Column Protection Gate ---');
    const illegalColRes1 = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'balance', value: '9999.00' })
    })).json();

    const illegalColRes2 = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'admin', value: true })
    })).json();

    if (illegalColRes1.code === -1 && illegalColRes2.code === -1 && illegalColRes1.msg.includes('不支持')) {
      record('Security Column Protection Gate', 'Attempt update balance/admin via update_column', 'Rejection with 不支持修改该字段', 'PASS', `Blocked illegal updates: "${illegalColRes1.msg}"`);
    } else {
      record('Security Column Protection Gate', 'Attempt update balance/admin via update_column', 'Rejection with 不支持修改该字段', 'FAIL', `Unexpected responses: res1=${JSON.stringify(illegalColRes1)}, res2=${JSON.stringify(illegalColRes2)}`);
    }

    // Flow 4: Password Reset - Invalid Current Password Guard
    console.log('\n--- 4. Testing Password Reset Invalid Current Password Guard ---');
    const wrongOldPassRes = await (await fetch(`${BASE_URL}/api/v1/user/reset_password`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ current_password: 'WrongPassword999', new_password: 'NewStrongPassword123!' })
    })).json();

    if (wrongOldPassRes.code === -1 && wrongOldPassRes.msg.includes('原密码不正确')) {
      record('Password Reset Invalid Current Password Guard', 'reset_password with incorrect current_password', 'Blocked with 原密码不正确', 'PASS', `Blocked: "${wrongOldPassRes.msg}"`);
    } else {
      record('Password Reset Invalid Current Password Guard', 'reset_password with incorrect current_password', 'Blocked with 原密码不正确', 'FAIL', `Unexpected response: ${JSON.stringify(wrongOldPassRes)}`);
    }

    // Flow 5: Password Reset - Full Lifecycle & Downstream Auth Session Invalidation
    console.log('\n--- 5. Testing Password Reset Full Lifecycle & Session Invalidation ---');
    const newPassword = 'NewSecretPass!2026';
    const resetSuccessRes = await (await fetch(`${BASE_URL}/api/v1/user/reset_password`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ current_password: currentPassword, new_password: newPassword })
    })).json();

    // Verify old password cannot log in
    const oldLoginAttempt = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: testUsername, password: currentPassword })
    })).json();

    // Verify new password logs in successfully
    const newLoginAttempt = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: testUsername, password: newPassword })
    })).json();

    if (resetSuccessRes.code === 0 && oldLoginAttempt.code !== 0 && newLoginAttempt.code === 0) {
      currentPassword = newPassword;
      authUser = newLoginAttempt.data; // Update auth token
      record('Password Reset Lifecycle', 'reset_password with valid credentials', 'Old password rejected & New password authenticated', 'PASS', `Reset succeeded; old pass rejected; new pass logged in with new token`);
    } else {
      record('Password Reset Lifecycle', 'reset_password with valid credentials', 'Old password rejected & New password authenticated', 'FAIL', `resetRes=${JSON.stringify(resetSuccessRes)}, oldLoginCode=${oldLoginAttempt.code}, newLoginCode=${newLoginAttempt.code}`);
    }

    // Flow 6: Invite Code Format Validation & Length Limits
    console.log('\n--- 6. Testing Invite Code Format Validation & Length Limits ---');
    const tooShortRes = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'invite_code', value: 'abc' }) // 3 chars < 4
    })).json();

    const tooLongRes = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'invite_code', value: 'a'.repeat(35) }) // 35 chars > 32
    })).json();

    if (tooShortRes.code === -1 && tooLongRes.code === -1 && tooShortRes.msg.includes('4-32位')) {
      record('Invite Code Format Guard', 'update_column invite_code length <4 or >32', 'Blocked with 邀请代码格式无效', 'PASS', `Correctly rejected: "${tooShortRes.msg}"`);
    } else {
      record('Invite Code Format Guard', 'update_column invite_code length <4 or >32', 'Blocked with 邀请代码格式无效', 'FAIL', `resShort=${JSON.stringify(tooShortRes)}, resLong=${JSON.stringify(tooLongRes)}`);
    }

    // Flow 7: Invite Code Uniqueness Interception
    console.log('\n--- 7. Testing Invite Code Uniqueness Interception ---');
    const dummyUsername = `s17_dummy_${timeSuffix}`;
    const sharedCode = `SHR_${timeSuffix}`;
    await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: dummyUsername, password: 'Password123!' })
    });
    const dummyLogin = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: dummyUsername, password: 'Password123!' })
    })).json();
    const dummyAuth = dummyLogin.data;
    const dummyProfile = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': dummyAuth } })).json()).data;
    dummyUserId = dummyProfile.id;

    // Set dummy user's invite code to sharedCode
    await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': dummyAuth },
      body: JSON.stringify({ column: 'invite_code', value: sharedCode })
    });

    // Test user attempts to claim the same sharedCode
    const duplicateCodeRes = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'invite_code', value: sharedCode })
    })).json();

    if (duplicateCodeRes.code === -1 && duplicateCodeRes.msg.includes('已被占用')) {
      record('Invite Code Uniqueness Interception', `Attempt claim duplicate code ${sharedCode}`, 'Blocked with 邀请代码已被占用', 'PASS', `Rejected: "${duplicateCodeRes.msg}"`);
    } else {
      record('Invite Code Uniqueness Interception', `Attempt claim duplicate code ${sharedCode}`, 'Blocked with 邀请代码已被占用', 'FAIL', `Unexpected response: ${JSON.stringify(duplicateCodeRes)}`);
    }

    // Flow 8: Invite Code Regeneration & Downstream Registration Invalidation
    console.log('\n--- 8. Testing Invite Code Regeneration & Downstream Registration ---');
    const oldCode = initialProfile.data.invite_code;
    const newCode = `INV_${timeSuffix}`;

    const updateCodeRes = await (await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ column: 'invite_code', value: newCode })
    })).json();

    // Downstream test 1: Register with old code -> must fail
    const oldCodeReg = await (await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: `s17_fail_${timeSuffix}`, password: 'Password123!', invite_code: oldCode })
    })).json();

    // Downstream test 2: Register with new code -> must succeed and bind inviter
    const inviteeUsername = `s17_invitee_${timeSuffix}`;
    const newCodeReg = await (await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: inviteeUsername, password: 'Password123!', invite_code: newCode })
    })).json();

    const inviteeDbSql = `python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(json.dumps(c.execute('SELECT id, inviter FROM users WHERE username=\\'${inviteeUsername}\\'').fetchone()))"`;
    const [invId, boundInviter] = JSON.parse((await execRemote(inviteeDbSql)).stdout.trim());
    inviteeUserId = invId;

    if (updateCodeRes.code === 0 && oldCodeReg.code === -1 && oldCodeReg.msg.includes('无效或不存在') && newCodeReg.code === 0 && boundInviter === testUserId) {
      record('Invite Code Regeneration & Registration', `Regenerate invite_code -> ${newCode}`, 'Old code fails, New code binds inviter', 'PASS', `Old code rejected safely; new code bound invitee #${inviteeUserId} to inviter #${testUserId}`);
    } else {
      record('Invite Code Regeneration & Registration', `Regenerate invite_code -> ${newCode}`, 'Old code fails, New code binds inviter', 'FAIL', `updateRes=${JSON.stringify(updateCodeRes)}, oldCodeMsg=${oldCodeReg.msg}, boundInviter=${boundInviter}`);
    }

    // Flow 9: Renewal - No Plan Rejection Gate
    console.log('\n--- 9. Testing Renewal No Plan Rejection Gate ---');
    const renewNoPlanRes = await (await fetch(`${BASE_URL}/api/v1/user/renew`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser }
    })).json();

    if (renewNoPlanRes.code === -1 && renewNoPlanRes.msg.includes('未订购任何套餐')) {
      record('Renewal No Plan Gate', 'POST /api/v1/user/renew when plan_id=0', 'Blocked with 未订购任何套餐', 'PASS', `Rejected safely: "${renewNoPlanRes.msg}"`);
    } else {
      record('Renewal No Plan Gate', 'POST /api/v1/user/renew when plan_id=0', 'Blocked with 未订购任何套餐', 'FAIL', `Unexpected response: ${JSON.stringify(renewNoPlanRes)}`);
    }

    // Flow 10: Renewal - Insufficient Balance Protection Gate
    console.log('\n--- 10. Testing Renewal Insufficient Balance Protection Gate ---');
    // Create dedicated test plan (Price: 50.00 yuan)
    const createPlanRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({
        name: `S17_Plan_${timeSuffix}`,
        price: '50.00',
        type: 'PlanType_Month',
        multiple: 1,
        group_id: 1,
        traffic: 21474836480, // 20 GiB
        max_rules: 5,
        speed_limit: 50000000,
        ip_limit: 2,
        connection_limit: 100,
        hide: false,
        desc: 'S17 Test Renewal Plan'
      })
    })).json();
    testPlanId = createPlanRes.data?.id;

    // Assign user to this plan with balance = 0.00
    await fetch(`${BASE_URL}/api/v1/admin/user/${testUserId}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({
        plan_id: testPlanId,
        balance: '0.00'
      })
    });

    const renewLowBalRes = await (await fetch(`${BASE_URL}/api/v1/user/renew`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser }
    })).json();

    if (renewLowBalRes.code === -1 && renewLowBalRes.msg.includes('余额不足')) {
      record('Renewal Insufficient Balance Gate', 'POST /api/v1/user/renew with balance=0 & price=50', 'Blocked with 余额不足提示', 'PASS', `Blocked safely: "${renewLowBalRes.msg}"`);
    } else {
      record('Renewal Insufficient Balance Gate', 'POST /api/v1/user/renew with balance=0 & price=50', 'Blocked with 余额不足提示', 'FAIL', `Unexpected response: ${JSON.stringify(renewLowBalRes)}`);
    }

    // Flow 11: Renewal - Successful Execution, Quota Reset & Rule Unpause
    console.log('\n--- 11. Testing Renewal Successful Execution & Rule Unpause ---');
    // Top up balance with 100.00 yuan
    await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ uid: testUserId, amount: 100.0, message: 'S17 充值续费测试金' })
    });

    // Create a forward rule for test user and pause it
    const createRuleRes = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({
        name: `S17_Rule_${timeSuffix}`,
        inbound_id: 1,
        outbound_id: 1,
        listen_port: 0,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();
    testRuleId = createRuleRes.data?.id;

    // Manually pause rule in DB to simulate quota freeze
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('UPDATE forward_rules SET paused=1 WHERE id=${testRuleId}'); c.commit()"`);

    // Call /renew
    const renewSuccessRes = await (await fetch(`${BASE_URL}/api/v1/user/renew`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser }
    })).json();

    // Verify user balance = 50.00, rule paused = 0, and renewal order created
    const userDbAfterRenew = JSON.parse((await execRemote(`python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); u=c.execute('SELECT balance, traffic_used FROM users WHERE id=${testUserId}').fetchone(); r=c.execute('SELECT paused FROM forward_rules WHERE id=${testRuleId}').fetchone(); o=c.execute('SELECT count(*) FROM orders WHERE uid=${testUserId} AND type=\\'OrderType_PurchaseByBalance\\' AND message LIKE \\'%套餐续费%\\'').fetchone(); print(json.dumps([u, r, o]))"`)).stdout.trim());
    const [[remBal, remTrafficUsed], [rulePaused], [renewOrderCount]] = userDbAfterRenew;

    if (renewSuccessRes.code === 0 && remBal === '50.00' && remTrafficUsed === 0 && rulePaused === 0 && renewOrderCount >= 1) {
      record('Renewal Execution & Rule Unpause', 'POST /api/v1/user/renew with 100元 balance', 'Deducted 50元, reset traffic, unpaused rule, logged order', 'PASS', `Balance: ${remBal}, traffic_used: ${remTrafficUsed}, rulePaused: ${rulePaused}, renewOrders: ${renewOrderCount}`);
    } else {
      record('Renewal Execution & Rule Unpause', 'POST /api/v1/user/renew with 100元 balance', 'Deducted 50元, reset traffic, unpaused rule, logged order', 'FAIL', `renewRes=${JSON.stringify(renewSuccessRes)}, dbState=${JSON.stringify(userDbAfterRenew)}`);
    }

    // Flow 12: Commission Transfer (Deposit) - Legitimate Transfer
    console.log('\n--- 12. Testing Commission Transfer Legitimate Transfer ---');
    // Inject 40.00 aff_balance into user
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('UPDATE users SET aff_balance=\\'40.00\\' WHERE id=${testUserId}'); c.commit()"`);

    // Transfer 25.00
    const depRes = await (await fetch(`${BASE_URL}/api/v1/user/aff/deposit`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ amount: 25.0 })
    })).json();

    const dbAfterDep = JSON.parse((await execRemote(`python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); u=c.execute('SELECT balance, aff_balance FROM users WHERE id=${testUserId}').fetchone(); l=c.execute('SELECT count(*) FROM affiliate_logs WHERE uid=${testUserId} AND type=\\'AffiliateLogType_Deposit\\' AND amount=\\'25.00\\'').fetchone(); print(json.dumps([u, l]))"`)).stdout.trim());
    const [[depBal, depAffBal], [depLogCount]] = dbAfterDep;

    if (depRes.code === 0 && depBal === '75.00' && depAffBal === '15.00' && depLogCount === 1) {
      record('Commission Transfer to Balance', 'POST /api/v1/user/aff/deposit 25.00元', 'aff_balance -> 15.00, balance -> 75.00, deposit log created', 'PASS', `Balance=${depBal}, aff_balance=${depAffBal}, depositLogs=${depLogCount}`);
    } else {
      record('Commission Transfer to Balance', 'POST /api/v1/user/aff/deposit 25.00元', 'aff_balance -> 15.00, balance -> 75.00, deposit log created', 'FAIL', `depRes=${JSON.stringify(depRes)}, dbState=${JSON.stringify(dbAfterDep)}`);
    }

    // Flow 13: Commission Transfer - Overdraft Rejection Gate
    console.log('\n--- 13. Testing Commission Overdraft Rejection Gate ---');
    const overdraftRes = await (await fetch(`${BASE_URL}/api/v1/user/aff/deposit`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ amount: 999.0 })
    })).json();

    if (overdraftRes.code === -1 && overdraftRes.msg.includes('不足')) {
      record('Commission Overdraft Gate', 'Deposit 999.00 with aff_balance=15.00', 'Blocked with 可划转佣金余额不足', 'PASS', `Rejected safely: "${overdraftRes.msg}"`);
    } else {
      record('Commission Overdraft Gate', 'Deposit 999.00 with aff_balance=15.00', 'Blocked with 可划转佣金余额不足', 'FAIL', `Unexpected response: ${JSON.stringify(overdraftRes)}`);
    }

    // Flow 14: Commission Transfer - Non-Positive Amount Rejection Gate
    console.log('\n--- 14. Testing Non-Positive Amount Rejection Gate ---');
    const negativeDepRes = await (await fetch(`${BASE_URL}/api/v1/user/aff/deposit`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify({ amount: -10.0 })
    })).json();

    if (negativeDepRes.code === -1 && negativeDepRes.msg.includes('大于 0')) {
      record('Commission Negative Amount Gate', 'Deposit -10.00 yuan', 'Blocked with 请输入大于 0 的划转金额', 'PASS', `Rejected safely: "${negativeDepRes.msg}"`);
    } else {
      record('Commission Negative Amount Gate', 'Deposit -10.00 yuan', 'Blocked with 请输入大于 0 的划转金额', 'FAIL', `Unexpected response: ${JSON.stringify(negativeDepRes)}`);
    }

    // Flow 15: Telegram Unbind Lifecycle
    console.log('\n--- 15. Testing Telegram Unbind Lifecycle ---');
    // Set mock telegram_id = 987654321
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('UPDATE users SET telegram_id=987654321 WHERE id=${testUserId}'); c.commit()"`);

    const tgProfileCheck = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authUser } })).json()).data;
    const tgBeforeUnbind = tgProfileCheck.telegram_id;

    // Unbind
    const unbindRes = await (await fetch(`${BASE_URL}/api/v1/user/telegram/bind?unbind=true`, {
      method: 'POST',
      headers: { 'Authorization': authUser }
    })).json();

    const tgAfterDb = parseInt((await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT telegram_id FROM users WHERE id=${testUserId}').fetchone()[0])"`)).stdout.trim(), 10);

    if (tgBeforeUnbind === 987654321 && unbindRes.code === 0 && tgAfterDb === 0) {
      record('Telegram Unbind Lifecycle', 'POST /api/v1/user/telegram/bind?unbind=true', 'telegram_id reset to 0 in DB & API', 'PASS', `Before: ${tgBeforeUnbind}, UnbindMsg: "${unbindRes.msg}", After in DB: ${tgAfterDb}`);
    } else {
      record('Telegram Unbind Lifecycle', 'POST /api/v1/user/telegram/bind?unbind=true', 'telegram_id reset to 0 in DB & API', 'FAIL', `tgBefore=${tgBeforeUnbind}, unbindRes=${JSON.stringify(unbindRes)}, tgAfter=${tgAfterDb}`);
    }

    // Flow 16: Notification Settings Persistence Lifecycle
    console.log('\n--- 16. Testing Notification Settings Persistence Lifecycle ---');
    const sampleSettings = [
      { channel: 0, msg_type: 'income', mode: 2, list: '' },
      { channel: 0, msg_type: 'updown', mode: 1, list: '1,2,3' }
    ];

    const putSettingsRes = await (await fetch(`${BASE_URL}/api/v1/user/notification/settings`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
      body: JSON.stringify(sampleSettings)
    })).json();

    const getSettingsRes = await (await fetch(`${BASE_URL}/api/v1/user/notification/settings`, {
      headers: { 'Authorization': authUser }
    })).json();

    const dbSettingsCount = parseInt((await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM user_notification_settings WHERE uid=${testUserId}').fetchone()[0])"`)).stdout.trim(), 10);

    if (putSettingsRes.code === 0 && getSettingsRes.code === 0 && getSettingsRes.data.length === 2 && dbSettingsCount === 2) {
      record('Notification Settings Persistence', 'PUT & GET /api/v1/user/notification/settings', 'user_notification_settings table persistence', 'PASS', `Saved and queried 2 settings accurately: DB count=${dbSettingsCount}`);
    } else {
      record('Notification Settings Persistence', 'PUT & GET /api/v1/user/notification/settings', 'user_notification_settings table persistence', 'FAIL', `putRes=${JSON.stringify(putSettingsRes)}, getLen=${getSettingsRes.data?.length}, dbCount=${dbSettingsCount}`);
    }

    // Flow 17: Puppeteer UI E2E Validation of /#/userinfo
    console.log('\n--- 17. Testing Puppeteer UI E2E on /#/userinfo ---');
    let uiTestPassed = false;
    let uiDetails = '';
    const browser = await puppeteer.launch({
      headless: 'new',
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });

    try {
      const page = await browser.newPage();
      await page.setViewport({ width: 1600, height: 1000 });

      // Login as test user
      await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
      await page.waitForSelector('input#username');
      await page.type('input#username', testUsername);
      await page.type('input#password', currentPassword);
      await page.click('button[type="submit"]');
      await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
      await sleep(1000);

      // Navigate to /#/userinfo
      await page.goto(`${BASE_URL}/#/userinfo`, { waitUntil: 'networkidle2' });
      await sleep(2000);

      // Verify DOM: all 3 Card titles should exist
      const pageInfo = await page.evaluate(() => {
        const cardTitles = Array.from(document.querySelectorAll('.ant-card-head-title')).map(el => el.innerText.trim());
        const buttons = Array.from(document.querySelectorAll('button')).map(el => el.innerText.trim());
        const bodyText = document.body.innerText;
        return { cardTitles, buttons, bodyText };
      });

      const hasUserInfoCard = pageInfo.cardTitles.some(t => t.includes('用户信息'));
      const hasAccountCard = pageInfo.cardTitles.some(t => t.includes('账户设置'));
      const hasAffCard = pageInfo.cardTitles.some(t => t.includes('邀请注册'));
      const hasRenewBtn = pageInfo.buttons.some(b => b.includes('立即续费'));
      const hasDepositBtn = pageInfo.buttons.some(b => b.includes('划转余额'));
      const hasAutoRenew = pageInfo.bodyText.includes('自动续费');
      const hasResetPass = pageInfo.bodyText.includes('重置密码');

      if (hasUserInfoCard && hasAccountCard && hasAffCard && hasRenewBtn && hasDepositBtn && hasAutoRenew && hasResetPass) {
        uiTestPassed = true;
        uiDetails = `All 3 Cards verified: [${pageInfo.cardTitles.join(', ')}]; Buttons verified: 立即续费, 划转余额, 重置密码, 自动续费`;
      } else {
        uiDetails = `Missing components: cards=[${pageInfo.cardTitles.join(', ')}], buttons=[${pageInfo.buttons.join(', ')}]`;
      }
    } catch (e) {
      uiDetails = `Puppeteer error: ${e.message}`;
    } finally {
      await browser.close();
    }

    if (uiTestPassed) {
      record('Puppeteer UI E2E Validation', 'Load /#/userinfo in Chrome', 'DOM components & interactive controls', 'PASS', uiDetails);
    } else {
      record('Puppeteer UI E2E Validation', 'Load /#/userinfo in Chrome', 'DOM components & interactive controls', 'FAIL', uiDetails);
    }

  } finally {
    // Teardown / Cleanup
    console.log('\n--- Cleaning up temporary test resources ---');
    if (testRuleId) {
      await fetch(`${BASE_URL}/api/v1/user/forward`, {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json', 'Authorization': authUser },
        body: JSON.stringify([testRuleId])
      });
      console.log(`Deleted Test Rule #${testRuleId}`);
    }

    if (testPlanId) {
      await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
        body: JSON.stringify([testPlanId])
      });
      console.log(`Deleted Test Plan #${testPlanId}`);
    }

    const uidsToClean = [testUserId, dummyUserId, inviteeUserId].filter(Boolean);
    if (uidsToClean.length > 0) {
      const cleanupSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM user_notification_settings WHERE uid IN (${uidsToClean.join(',')})'); c.execute('DELETE FROM forward_rules WHERE uid IN (${uidsToClean.join(',')})'); c.execute('DELETE FROM orders WHERE uid IN (${uidsToClean.join(',')})'); c.execute('DELETE FROM affiliate_logs WHERE uid IN (${uidsToClean.join(',')})'); c.execute('DELETE FROM users WHERE id IN (${uidsToClean.join(',')})'); c.commit(); print('Cleaned up users ${uidsToClean.join(',')}')"`;
      await execRemote(cleanupSql);
    }
    console.log('Cleanup completed.');
  }

  const passed = results.filter(r => r.status === 'PASS').length;
  const failed = results.filter(r => r.status === 'FAIL').length;
  console.log(`\n================================================================`);
  console.log(`>>> STATION 17 AUDIT COMPLETE: ${passed} PASSED, ${failed} FAILED (${results.length} TOTAL)`);
  console.log(`================================================================`);

  return { passed, failed, total: results.length, results };
}

if (require.main === module) {
  runStation17Test().catch(console.error);
}

module.exports = { runStation17Test };
