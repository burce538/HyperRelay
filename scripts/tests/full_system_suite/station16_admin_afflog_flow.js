const puppeteer = require('puppeteer-core');
const path = require('path');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';
const ARTIFACT_DIR = 'C:\\Users\\jacken\\.gemini\\antigravity\\brain\\7d981e2f-f01e-4dcd-83fb-5004df2ce5d0';

async function runStation16Test() {
  console.log('================================================================');
  console.log('>>> [STATION 16] Admin Affiliate Log & Commission Audit      <<<');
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

  // 2. Setup Dedicated Test Users (Inviter & Invitee)
  const timeSuffix = Date.now().toString().slice(-6);
  const inviterUsername = `s16_inviter_${timeSuffix}`;
  const inviteeUsername = `s16_invitee_${timeSuffix}`;
  const testPassword = 'Password123!';

  // Register Inviter
  await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: inviterUsername, password: testPassword })
  });

  const inviterLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: inviterUsername, password: testPassword })
  })).json();
  const authInviter = inviterLoginRes.data;

  // Query Inviter Profile to get ID & Invite Code
  const inviterProfileRes = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authInviter }
  })).json();
  const inviterId = inviterProfileRes.data.id;
  const inviteCode = inviterProfileRes.data.invite_code;
  console.log(`Setup Inviter #${inviterId} (${inviterUsername}), invite_code: ${inviteCode}`);

  // Configure Inviter Custom Affiliate Commission Rate (20%, non-cycle initially)
  const inviterAffConfig = {
    enable: true,
    commission_rate: "0.20",
    cycle: false,
    force_bind_telegram: false
  };
  await fetch(`${BASE_URL}/api/v1/admin/user/${inviterId}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
    body: JSON.stringify({
      invite_config: JSON.stringify(inviterAffConfig)
    })
  });

  // Register Invitee with Inviter's invite_code
  await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      username: inviteeUsername,
      password: testPassword,
      invite_code: inviteCode
    })
  });

  const inviteeLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: inviteeUsername, password: testPassword })
  })).json();
  const authInvitee = inviteeLoginRes.data;

  // Query Invitee Profile to verify Inviter binding
  const inviteeProfileRes = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
    headers: { 'Authorization': authInvitee }
  })).json();
  const inviteeId = inviteeProfileRes.data.id;
  const boundInviter = inviteeProfileRes.data.inviter;
  console.log(`Setup Invitee #${inviteeId} (${inviteeUsername}), bound inviter: ${boundInviter}`);

  // Create Dedicated Test Plan for Purchases (Price: 100.00 yuan)
  const planPayload = {
    name: `S16_AffPlan_${timeSuffix}`,
    price: '100.00',
    type: 'PlanType_Month',
    multiple: 1,
    group_id: 1,
    traffic: 53687091200,
    max_rules: 5,
    speed_limit: 100000000,
    ip_limit: 2,
    connection_limit: 200,
    hide: false,
    desc: 'S16 Test Plan'
  };
  const createPlanRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
    body: JSON.stringify(planPayload)
  })).json();
  const testPlanId = createPlanRes.data?.id;
  console.log(`Created Test Plan #${testPlanId} (${planPayload.name})`);

  let createdLogIds = [];

  try {
    // Flow 1: AffLog List Query & DB Consistency
    console.log('\n--- 1. Testing AffLog List Query & DB Consistency ---');
    const listRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log?page=1&size=20`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    const dbAffLogCountSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM affiliate_logs').fetchone()[0])"`;
    const dbAffLogCount = parseInt((await execRemote(dbAffLogCountSql)).stdout.trim(), 10);

    if (listRes.code === 0 && Array.isArray(listRes.data) && listRes.count === dbAffLogCount) {
      record('AffLog List Query & DB Consistency', 'GET /api/v1/admin/aff/log', 'affiliate_logs table count', 'PASS', `API count=${listRes.count}, DB count=${dbAffLogCount}`);
    } else {
      record('AffLog List Query & DB Consistency', 'GET /api/v1/admin/aff/log', 'affiliate_logs table count', 'FAIL', `API count=${listRes.count}, DB count=${dbAffLogCount}`);
    }

    // Flow 2: Inviter-Invitee Relationship Binding
    console.log('\n--- 2. Testing Inviter-Invitee Relationship Binding ---');
    if (boundInviter === inviterId) {
      record('Inviter-Invitee Binding', `Register with invite_code=${inviteCode}`, 'users.inviter column in DB', 'PASS', `invitee.inviter=${boundInviter} matches inviterId=${inviterId}`);
    } else {
      record('Inviter-Invitee Binding', `Register with invite_code=${inviteCode}`, 'users.inviter column in DB', 'FAIL', `invitee.inviter=${boundInviter} != inviterId=${inviterId}`);
    }

    // Flow 3: Downstream Plan Purchase & Automated Commission Generation
    console.log('\n--- 3. Testing Downstream Plan Purchase & Automated Commission ---');
    // Top up Invitee balance (100.00 yuan)
    await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ uid: inviteeId, amount: 100, message: '测试充值' })
    });

    // Invitee purchases plan
    const buyRes1 = await (await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authInvitee },
      body: JSON.stringify({ plan_id: testPlanId })
    })).json();

    // Verify Inviter's aff_balance (100 * 0.20 = 20.00 yuan)
    const inviterInfo1 = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const inviterAffBal1 = parseFloat(inviterInfo1.data.aff_balance);

    // Verify Affiliate Log in DB
    const getAffLogSql = `python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); rows = c.execute('SELECT id, type, uid, amount, message, status FROM affiliate_logs WHERE uid=${inviterId} ORDER BY id DESC').fetchall(); print(json.dumps(rows))"`;
    const affLogsAfterBuy1 = JSON.parse((await execRemote(getAffLogSql)).stdout.trim());

    if (buyRes1.code === 0 && inviterAffBal1 === 20.0 && affLogsAfterBuy1.length === 1) {
      const logItem = affLogsAfterBuy1[0];
      createdLogIds.push(logItem[0]);
      record('Downstream Purchase Auto-Commission', 'Invitee Plan Purchase 100元', 'Inviter aff_balance +20.00 & AffLog', 'PASS', `aff_balance=${inviterAffBal1}, logType=${logItem[1]}, logAmt=${logItem[3]}, status=${logItem[5]}`);
    } else {
      record('Downstream Purchase Auto-Commission', 'Invitee Plan Purchase 100元', 'Inviter aff_balance +20.00 & AffLog', 'FAIL', `code=${buyRes1.code}, aff_balance=${inviterAffBal1}, logsCount=${affLogsAfterBuy1.length}`);
    }

    // Flow 4: Non-Cycle Gate Verification (Repeat Purchase should NOT trigger commission)
    console.log('\n--- 4. Testing Non-Cycle Gate Interception ---');
    // Top up Invitee balance (100.00 yuan) again
    await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ uid: inviteeId, amount: 100, message: '第二次充值' })
    });

    // Invitee purchases plan second time (repeat)
    await (await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authInvitee },
      body: JSON.stringify({ plan_id: testPlanId })
    })).json();

    // Verify Inviter's aff_balance remains 20.00 (no new commission)
    const inviterInfo2 = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const inviterAffBal2 = parseFloat(inviterInfo2.data.aff_balance);

    const affLogsAfterBuy2 = JSON.parse((await execRemote(getAffLogSql)).stdout.trim());

    if (inviterAffBal2 === 20.0 && affLogsAfterBuy2.length === 1) {
      record('Non-Cycle Gate Interception', 'Invitee Repeat Purchase (cycle=false)', 'Zero duplicate commission awarded', 'PASS', `aff_balance remains ${inviterAffBal2}, logsCount remains ${affLogsAfterBuy2.length}`);
    } else {
      record('Non-Cycle Gate Interception', 'Invitee Repeat Purchase (cycle=false)', 'Zero duplicate commission awarded', 'FAIL', `aff_balance changed to ${inviterAffBal2}, logsCount=${affLogsAfterBuy2.length}`);
    }

    // Flow 5: Cycle Commission Mode Verification
    console.log('\n--- 5. Testing Cycle Commission Mode (cycle=true) ---');
    // Switch Inviter aff config to cycle=true
    await fetch(`${BASE_URL}/api/v1/admin/user/${inviterId}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({
        invite_config: JSON.stringify({ enable: true, commission_rate: "0.20", cycle: true })
      })
    });

    // Top up Invitee balance (100.00 yuan)
    await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ uid: inviteeId, amount: 100, message: '循环返佣测试充值' })
    });

    // Invitee purchases plan third time
    await (await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authInvitee },
      body: JSON.stringify({ plan_id: testPlanId })
    })).json();

    const inviterInfo3 = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const inviterAffBal3 = parseFloat(inviterInfo3.data.aff_balance);
    const affLogsAfterBuy3 = JSON.parse((await execRemote(getAffLogSql)).stdout.trim());

    if (inviterAffBal3 === 40.0 && affLogsAfterBuy3.length === 2) {
      createdLogIds.push(affLogsAfterBuy3[0][0]);
      record('Cycle Commission Trigger', 'Repeat Purchase with cycle=true', 'Second commission awarded (20+20=40元)', 'PASS', `aff_balance=${inviterAffBal3}, totalCommissionLogs=${affLogsAfterBuy3.length}`);
    } else {
      record('Cycle Commission Trigger', 'Repeat Purchase with cycle=true', 'Second commission awarded (20+20=40元)', 'FAIL', `aff_balance=${inviterAffBal3}, totalCommissionLogs=${affLogsAfterBuy3.length}`);
    }

    // Flow 6: Disabled Commission Verification (enable=false)
    console.log('\n--- 6. Testing Disabled Commission Gate (enable=false) ---');
    await fetch(`${BASE_URL}/api/v1/admin/user/${inviterId}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({
        invite_config: JSON.stringify({ enable: false, commission_rate: "0.20", cycle: true })
      })
    });

    // Top up & purchase
    await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ uid: inviteeId, amount: 100, message: '返佣关闭测试充值' })
    });
    await (await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authInvitee },
      body: JSON.stringify({ plan_id: testPlanId })
    })).json();

    const inviterInfo4 = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const inviterAffBal4 = parseFloat(inviterInfo4.data.aff_balance);
    const affLogsAfterBuy4 = JSON.parse((await execRemote(getAffLogSql)).stdout.trim());

    if (inviterAffBal4 === 40.0 && affLogsAfterBuy4.length === 2) {
      record('Disabled Aff Config Gate', 'Purchase with enable=false', 'Zero commission awarded', 'PASS', `aff_balance remains ${inviterAffBal4}, logsCount=${affLogsAfterBuy4.length}`);
    } else {
      record('Disabled Aff Config Gate', 'Purchase with enable=false', 'Zero commission awarded', 'FAIL', `aff_balance=${inviterAffBal4}, logsCount=${affLogsAfterBuy4.length}`);
    }

    // Flow 7: Commission Transfer to Balance (Deposit)
    console.log('\n--- 7. Testing Commission Transfer to Wallet Balance ---');
    const depositRes = await (await fetch(`${BASE_URL}/api/v1/user/aff/deposit`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authInviter },
      body: JSON.stringify({ amount: 15.0 })
    })).json();

    const inviterInfoAfterDep = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const affBalAfterDep = parseFloat(inviterInfoAfterDep.data.aff_balance);
    const walletBalAfterDep = parseFloat(inviterInfoAfterDep.data.balance);

    const affLogsAfterDep = JSON.parse((await execRemote(getAffLogSql)).stdout.trim());

    if (depositRes.code === 0 && affBalAfterDep === 25.0 && walletBalAfterDep === 15.0) {
      createdLogIds.push(affLogsAfterDep[0][0]);
      record('Commission Transfer to Balance', 'POST /api/v1/user/aff/deposit 15元', 'aff_balance -15, balance +15, Deposit log logged', 'PASS', `aff_balance=${affBalAfterDep}, balance=${walletBalAfterDep}, latestLogType=${affLogsAfterDep[0][1]}`);
    } else {
      record('Commission Transfer to Balance', 'POST /api/v1/user/aff/deposit 15元', 'aff_balance -15, balance +15, Deposit log logged', 'FAIL', `code=${depositRes.code}, aff_balance=${affBalAfterDep}, balance=${walletBalAfterDep}`);
    }

    // Flow 8: Commission Transfer Insufficient Balance Gate
    console.log('\n--- 8. Testing Overdraft Commission Transfer Interception ---');
    const overdraftDepRes = await (await fetch(`${BASE_URL}/api/v1/user/aff/deposit`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authInviter },
      body: JSON.stringify({ amount: 999.0 })
    })).json();

    if (overdraftDepRes.code !== 0 && overdraftDepRes.msg && overdraftDepRes.msg.includes('不足')) {
      record('Transfer Insufficient Balance Gate', 'Transfer 999元 with 25元 aff_balance', 'Blocked with error message', 'PASS', `Rejected msg: ${overdraftDepRes.msg}`);
    } else {
      record('Transfer Insufficient Balance Gate', 'Transfer 999元 with 25元 aff_balance', 'Blocked with error message', 'FAIL', `Unexpected response: ${JSON.stringify(overdraftDepRes)}`);
    }

    // Flow 9: Admin Manual Accounting Credit
    console.log('\n--- 9. Testing Admin Manual Accounting Credit ---');
    const manualCreditRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({
        uid: inviterId,
        amount: 50.0,
        message: '管理员手动奖励佣金'
      })
    })).json();

    const inviterInfoAfterCredit = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const affBalAfterCredit = parseFloat(inviterInfoAfterCredit.data.aff_balance);
    const affLogsAfterCredit = JSON.parse((await execRemote(getAffLogSql)).stdout.trim());

    if (manualCreditRes.code === 0 && affBalAfterCredit === 75.0) {
      createdLogIds.push(affLogsAfterCredit[0][0]);
      record('Admin Manual Accounting Credit', 'POST /api/v1/admin/aff/log/accounting (+50元)', 'aff_balance +50 & Accounting log logged', 'PASS', `aff_balance=${affBalAfterCredit}, latestLogType=${affLogsAfterCredit[0][1]}, msg=${affLogsAfterCredit[0][4]}`);
    } else {
      record('Admin Manual Accounting Credit', 'POST /api/v1/admin/aff/log/accounting (+50元)', 'aff_balance +50 & Accounting log logged', 'FAIL', `code=${manualCreditRes.code}, aff_balance=${affBalAfterCredit}`);
    }

    // Flow 10: Admin Manual Accounting Debit
    console.log('\n--- 10. Testing Admin Manual Accounting Debit ---');
    const manualDebitRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({
        uid: inviterId,
        amount: -20.0,
        message: '管理员扣减异常佣金'
      })
    })).json();

    const inviterInfoAfterDebit = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const affBalAfterDebit = parseFloat(inviterInfoAfterDebit.data.aff_balance);
    const affLogsAfterDebit = JSON.parse((await execRemote(getAffLogSql)).stdout.trim());

    if (manualDebitRes.code === 0 && affBalAfterDebit === 55.0) {
      createdLogIds.push(affLogsAfterDebit[0][0]);
      record('Admin Manual Accounting Debit', 'POST /api/v1/admin/aff/log/accounting (-20元)', 'aff_balance -20 & Accounting log logged', 'PASS', `aff_balance=${affBalAfterDebit}, latestLogType=${affLogsAfterDebit[0][1]}, amt=${affLogsAfterDebit[0][3]}`);
    } else {
      record('Admin Manual Accounting Debit', 'POST /api/v1/admin/aff/log/accounting (-20元)', 'aff_balance -20 & Accounting log logged', 'FAIL', `code=${manualDebitRes.code}, aff_balance=${affBalAfterDebit}`);
    }

    // Flow 11: Negative Commission Accounting Interception Gate
    console.log('\n--- 11. Testing Negative Commission Interception Gate ---');
    const negativeAccountingRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log/accounting`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({
        uid: inviterId,
        amount: -100.0,
        message: '尝试扣减超额佣金'
      })
    })).json();

    const inviterInfoAfterNeg = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authInviter }
    })).json();
    const affBalAfterNeg = parseFloat(inviterInfoAfterNeg.data.aff_balance);

    if (negativeAccountingRes.code !== 0 && negativeAccountingRes.msg && negativeAccountingRes.msg.includes('负数')) {
      record('Negative Commission Gate', 'Debit -100元 with 55元 aff_balance', 'Blocked with 操作后佣金为负数', 'PASS', `Rejected msg: ${negativeAccountingRes.msg}, aff_balance remains ${affBalAfterNeg}`);
    } else {
      record('Negative Commission Gate', 'Debit -100元 with 55元 aff_balance', 'Blocked with 操作后佣金为负数', 'FAIL', `Unexpected response: ${JSON.stringify(negativeAccountingRes)}`);
    }

    // Flow 12: Admin AffLog Multi-Field Query & Filter
    console.log('\n--- 12. Testing Admin AffLog Multi-Field Filtering ---');
    // Filter by UID
    const filterUidRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log?filter=${encodeURIComponent(JSON.stringify({ uid: [inviterId.toString()] }))}`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    // Filter by Type
    const filterTypeRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log?filter=${encodeURIComponent(JSON.stringify({ type: ['AffiliateLogType_Deposit'] }))}`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    // Filter by Message
    const filterMsgRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log?filter=${encodeURIComponent(JSON.stringify({ message: ['管理员扣减异常佣金'] }))}`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    const uidFilterPass = filterUidRes.code === 0 && filterUidRes.data.every(item => item.uid === inviterId);
    const typeFilterPass = filterTypeRes.code === 0 && filterTypeRes.data.every(item => item.type === 'AffiliateLogType_Deposit');
    const msgFilterPass = filterMsgRes.code === 0 && filterMsgRes.data.length >= 1 && filterMsgRes.data[0].message.includes('管理员扣减异常佣金');

    if (uidFilterPass && typeFilterPass && msgFilterPass) {
      record('Admin AffLog Multi-Field Query & Filter', 'filter UID, Type, Message', 'Accurate subset filtering', 'PASS', `uidMatches=${filterUidRes.count}, typeMatches=${filterTypeRes.count}, msgMatches=${filterMsgRes.count}`);
    } else {
      record('Admin AffLog Multi-Field Query & Filter', 'filter UID, Type, Message', 'Accurate subset filtering', 'FAIL', `uidPass=${uidFilterPass}, typePass=${typeFilterPass}, msgPass=${msgFilterPass}`);
    }

    // Flow 13: Admin Sorter & Pagination
    console.log('\n--- 13. Testing Admin Dynamic Sorter & Pagination ---');
    const sortAscRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log?order=open_time&desc=0&page=1&size=5`, {
      headers: { 'Authorization': authAdmin }
    })).json();
    const sortDescRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log?order=open_time&desc=1&page=1&size=5`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    const ascTime1 = sortAscRes.data[0]?.open_time || 0;
    const descTime1 = sortDescRes.data[0]?.open_time || 0;

    if (sortAscRes.code === 0 && sortDescRes.code === 0 && ascTime1 <= descTime1) {
      record('Admin AffLog Sorter & Pagination', 'order=open_time & desc=0/1', 'Ordered time sequence', 'PASS', `ascFirst=${ascTime1}, descFirst=${descTime1}`);
    } else {
      record('Admin AffLog Sorter & Pagination', 'order=open_time & desc=0/1', 'Ordered time sequence', 'FAIL', `ascFirst=${ascTime1}, descFirst=${descTime1}`);
    }

    // Flow 14: User-Side AffLog Self-Query
    console.log('\n--- 14. Testing User-Side AffLog Self-Query ---');
    const userLogRes = await (await fetch(`${BASE_URL}/api/v1/user/aff/log?page=1&size=10`, {
      headers: { 'Authorization': authInviter }
    })).json();

    if (userLogRes.code === 0 && Array.isArray(userLogRes.data) && userLogRes.data.every(item => item.uid === inviterId)) {
      record('User-Side AffLog Self-Query', 'GET /api/v1/user/aff/log', 'Only own logs returned with username', 'PASS', `Returned ${userLogRes.data.length} logs, all match uid=${inviterId}`);
    } else {
      record('User-Side AffLog Self-Query', 'GET /api/v1/user/aff/log', 'Only own logs returned with username', 'FAIL', `Returned ${userLogRes.data?.length} logs`);
    }

    // Flow 15: AffLog Single Row Deletion
    console.log('\n--- 15. Testing AffLog Single Row Deletion ---');
    const singleDeleteId = createdLogIds[0];
    const singleDelRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log`, {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify([singleDeleteId])
    })).json();

    const verifySingleSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM affiliate_logs WHERE id=${singleDeleteId}').fetchone()[0])"`;
    const singleRemaining = parseInt((await execRemote(verifySingleSql)).stdout.trim(), 10);

    if (singleDelRes.code === 0 && singleRemaining === 0) {
      record('AffLog Single Row Deletion', `DELETE /api/v1/admin/aff/log [${singleDeleteId}]`, 'Record deleted from DB', 'PASS', `singleRemaining=${singleRemaining}`);
    } else {
      record('AffLog Single Row Deletion', `DELETE /api/v1/admin/aff/log [${singleDeleteId}]`, 'Record deleted from DB', 'FAIL', `singleRemaining=${singleRemaining}`);
    }

    // Flow 16: AffLog Batch Deletion
    console.log('\n--- 16. Testing AffLog Batch Deletion ---');
    const batchDeleteIds = createdLogIds.slice(1);
    const batchDelRes = await (await fetch(`${BASE_URL}/api/v1/admin/aff/log`, {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify(batchDeleteIds)
    })).json();

    const verifyBatchSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM affiliate_logs WHERE id IN (${batchDeleteIds.join(',')})').fetchone()[0])"`;
    const batchRemaining = parseInt((await execRemote(verifyBatchSql)).stdout.trim(), 10);

    if (batchDelRes.code === 0 && batchRemaining === 0) {
      record('AffLog Batch Deletion', `DELETE /api/v1/admin/aff/log [${batchDeleteIds.join(',')}]`, 'All specified records removed from DB', 'PASS', `batchRemaining=${batchRemaining}`);
    } else {
      record('AffLog Batch Deletion', `DELETE /api/v1/admin/aff/log [${batchDeleteIds.join(',')}]`, 'All specified records removed from DB', 'FAIL', `batchRemaining=${batchRemaining}`);
    }

    // Flow 17: Puppeteer UI E2E Verification
    console.log('\n--- 17. Testing Puppeteer UI E2E Verification ---');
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

      await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
      await page.waitForSelector('input#username');
      await page.type('input#username', 'admin');
      await page.type('input#password', (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || ""));
      await page.click('button[type="submit"]');
      await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
      await sleep(1000);

      await page.goto(`${BASE_URL}/#/admin/afflog`, { waitUntil: 'networkidle2' });
      await sleep(1500);

      // Verify Column headers: should contain '用户', '创建时间', '订单信息', '金额', '类型', '状态', '操作'
      // Should NOT contain '订单号', '支付时间' (since u=true removes them)
      const columnInfo = await page.evaluate(() => {
        const ths = Array.from(document.querySelectorAll('.ant-table-thead th'));
        const titles = ths.map(th => th.innerText.trim()).filter(Boolean);
        const buttons = Array.from(document.querySelectorAll('button')).map(b => b.innerText.trim()).filter(Boolean);
        return { titles, buttons };
      });

      const hasRequiredCols = ['用户', '创建时间', '订单信息', '金额', '类型', '状态', '操作'].every(col =>
        columnInfo.titles.some(t => t.includes(col))
      );
      const omittedCols = !columnInfo.titles.some(t => t.includes('订单号')) && !columnInfo.titles.some(t => t.includes('支付时间'));
      const hasAccountingBtn = columnInfo.buttons.some(b => b.includes('手动记账'));

      if (hasRequiredCols && omittedCols && hasAccountingBtn) {
        uiTestPassed = true;
        uiDetails = `Table verified: ${columnInfo.titles.join(', ')} | Manual Accounting button present`;
      } else {
        uiDetails = `Missing cols or buttons: titles=[${columnInfo.titles.join(', ')}], buttons=[${columnInfo.buttons.join(', ')}]`;
      }
    } catch (e) {
      uiDetails = `UI error: ${e.message}`;
    } finally {
      await browser.close();
    }

    if (uiTestPassed) {
      record('Puppeteer UI E2E Verification', 'Load /#/admin/afflog in Chrome', 'Headers match specs, buttons present', 'PASS', uiDetails);
    } else {
      record('Puppeteer UI E2E Verification', 'Load /#/admin/afflog in Chrome', 'Headers match specs, buttons present', 'FAIL', uiDetails);
    }

  } finally {
    // Teardown / Cleanup
    console.log('\n--- Cleaning up temporary test resources ---');
    // Delete test plan
    if (testPlanId) {
      await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
        body: JSON.stringify([testPlanId])
      });
      console.log(`Deleted Test Plan #${testPlanId}`);
    }

    // Delete generated test orders & test users from DB
    const cleanupSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM orders WHERE uid IN (${inviterId}, ${inviteeId})'); c.execute('DELETE FROM affiliate_logs WHERE uid IN (${inviterId}, ${inviteeId})'); c.execute('DELETE FROM users WHERE id IN (${inviterId}, ${inviteeId})'); c.commit(); print('Cleaned up users ${inviterId}, ${inviteeId}')"`;
    await execRemote(cleanupSql);
    console.log('Cleanup completed.');
  }

  const passed = results.filter(r => r.status === 'PASS').length;
  const failed = results.filter(r => r.status === 'FAIL').length;
  console.log(`\n================================================================`);
  console.log(`>>> STATION 16 AUDIT COMPLETE: ${passed} PASSED, ${failed} FAILED (${results.length} TOTAL)`);
  console.log(`================================================================`);

  return { passed, failed, total: results.length, results };
}

if (require.main === module) {
  runStation16Test().catch(console.error);
}

module.exports = { runStation16Test };
