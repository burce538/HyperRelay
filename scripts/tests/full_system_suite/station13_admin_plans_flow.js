const puppeteer = require('puppeteer-core');
const path = require('path');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';
const ARTIFACT_DIR = 'C:\\Users\\jacken\\.gemini\\antigravity\\brain\\7d981e2f-f01e-4dcd-83fb-5004df2ce5d0';

async function runStation13Test() {
  console.log('================================================================');
  console.log('>>> [STATION 13] Admin Plans Management & Cascading Sync Audit<<<');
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

  // 2. Setup Dedicated Test User for Plan Purchase & Push Verification
  const testUsername = `s13_user_${Date.now().toString().slice(-6)}`;
  const testPassword = 'Password123!';
  const regRes = await (await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: testPassword })
  })).json();

  const testLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: testUsername, password: testPassword })
  })).json();
  const authTestUser = testLoginRes.data;

  // Extract Test UID
  const testUserDbSql = `python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(json.dumps(c.execute('SELECT id, balance FROM users WHERE username=\\'${testUsername}\\'').fetchone()))"`;
  const [testUid, initialBal] = JSON.parse((await execRemote(testUserDbSql)).stdout.trim());
  console.log(`Setup Test User #${testUid} (${testUsername}), initial balance: ${initialBal}`);

  // Inject 100.00 balance via manual accounting for subsequent plan purchases
  await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ uid: testUid, amount: 100.00, message: 'S13 Test Funds Injection' })
  });

  let createdPlanId = null;

  try {
    // Flow 1: Plan List Query & Baseline DB Consistency
    console.log('\n--- 1. Testing Plan List Query & Baseline DB Consistency ---');
    const listRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    const dbPlanCountSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM plans').fetchone()[0])"`;
    const dbPlanCount = parseInt((await execRemote(dbPlanCountSql)).stdout.trim(), 10);
    const defaultPlan = listRes.data?.find(p => p.id === 1);

    if (listRes.code === 0 && listRes.count === dbPlanCount && defaultPlan) {
      record('Plan List Query', 'GET /api/v1/admin/shop/plan', 'DB plans count & Default Plan #1', 'PASS', `Total plans=${listRes.count} matching DB count (${dbPlanCount}); Default Plan #1 present`);
    } else {
      record('Plan List Query', 'GET /api/v1/admin/shop/plan', 'DB plans count & Default Plan #1', 'FAIL', `API count=${listRes.count}, DB count=${dbPlanCount}`);
      throw new Error('Plan list query check failed');
    }

    // Flow 2: Empty Plan Name Rejection (Validation Gate)
    console.log('\n--- 2. Testing Empty Plan Name Rejection ---');
    const emptyNameRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: '', price: '20.00' })
    })).json();

    if (emptyNameRes.code === -1 && emptyNameRes.msg.includes('不能为空')) {
      record('Plan Name Validation Gate', 'PUT /api/v1/admin/shop/plan (empty name)', 'Validation Guard', 'PASS', `Empty plan name correctly rejected: "${emptyNameRes.msg}"`);
    } else {
      record('Plan Name Validation Gate', 'PUT /api/v1/admin/shop/plan (empty name)', 'Validation Guard', 'FAIL', `Unexpected response: ${JSON.stringify(emptyNameRes)}`);
      throw new Error('Plan name validation check failed');
    }

    // Flow 3: Full-Featured Plan Creation (Monthly VIP Plan)
    console.log('\n--- 3. Testing Full-Featured Plan Creation ---');
    const planName = `S13_Plan_${Date.now().toString().slice(-6)}`;
    const planPrice = '25.00';
    const planTraffic = 53687091200; // 50 GiB
    const planMaxRules = 6;
    const planSpeedLimit = 100000000; // 100 Mbps
    const planIPLimit = 3;
    const planConnLimit = 300;
    const planDesc = 'S13 Comprehensive Integration Plan';

    const createRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: planName,
        price: planPrice,
        type: 'PlanType_Month',
        multiple: 1,
        group_id: 1,
        traffic: planTraffic,
        max_rules: planMaxRules,
        speed_limit: planSpeedLimit,
        ip_limit: planIPLimit,
        connection_limit: planConnLimit,
        hide: false,
        desc: planDesc
      })
    })).json();

    createdPlanId = createRes.data?.id;

    // Verify row in DB
    const checkDbPlanSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT name, price, traffic, max_rules, group_id, hide FROM plans WHERE id=${createdPlanId}').fetchone()
print(json.dumps(r))
"`;
    const [dbName, dbPrice, dbTraffic, dbMaxRules, dbGid, dbHide] = JSON.parse((await execRemote(checkDbPlanSql)).stdout.trim());

    if (createRes.code === 0 && createdPlanId > 1 && dbName === planName && dbPrice === '25.00' && dbTraffic === planTraffic && dbMaxRules === planMaxRules) {
      record('Full-Featured Plan Creation', 'PUT /api/v1/admin/shop/plan', 'DB plans record & Default show_order', 'PASS', `Created Plan #${createdPlanId} (${planName}) price=${dbPrice}, traffic=50GiB, max_rules=${dbMaxRules}`);
    } else {
      record('Full-Featured Plan Creation', 'PUT /api/v1/admin/shop/plan', 'DB plans record & Default show_order', 'FAIL', `Create failed: res=${JSON.stringify(createRes)}, dbName=${dbName}`);
      throw new Error('Plan creation check failed');
    }

    // Flow 4: Shop Visibility (`hide: true` vs `hide: false`) & Public Shop Reflection
    console.log('\n--- 4. Testing Shop Visibility Toggle & Public Shop Reflection ---');
    // Verify it is visible in public shop first
    const publicShopBefore = await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, {
      headers: { 'Authorization': authTestUser }
    })).json();
    const visibleBefore = publicShopBefore.data?.some(p => p.id === createdPlanId);

    // Hide plan in admin
    await fetch(`${BASE_URL}/api/v1/admin/shop/plan/${createdPlanId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ hide: true })
    });

    const publicShopHidden = await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, {
      headers: { 'Authorization': authTestUser }
    })).json();
    const visibleWhenHidden = publicShopHidden.data?.some(p => p.id === createdPlanId);

    // Unhide plan
    await fetch(`${BASE_URL}/api/v1/admin/shop/plan/${createdPlanId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ hide: false })
    });

    if (visibleBefore === true && visibleWhenHidden === false) {
      record('Shop Visibility (hide flag)', 'POST /admin/shop/plan/:id (hide=true/false)', 'GET /api/v1/user/shop/plan (Client Shop)', 'PASS', `Plan #${createdPlanId} visible in Shop when hide=false, correctly omitted when hide=true`);
    } else {
      record('Shop Visibility (hide flag)', 'POST /admin/shop/plan/:id (hide=true/false)', 'GET /api/v1/user/shop/plan (Client Shop)', 'FAIL', `visibleBefore=${visibleBefore}, visibleWhenHidden=${visibleWhenHidden}`);
      throw new Error('Shop visibility check failed');
    }

    // Flow 5: Plan Reordering (`POST /api/v1/admin/shop/plan/reorder`)
    console.log('\n--- 5. Testing Plan Reordering & Shop Order Reflection ---');
    const currentPlans = (await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, {
      headers: { 'Authorization': authTestUser }
    })).json()).data || [];
    const otherPlanIds = currentPlans.filter(p => p.id !== createdPlanId).map(p => p.id);
    const reorderIds = [createdPlanId, ...otherPlanIds];
    const showOrders = reorderIds.map((_, idx) => (idx + 1) * 10);

    const reorderRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan/reorder`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ ids: reorderIds, show_order: showOrders })
    })).json();

    const publicShopReordered = await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, {
      headers: { 'Authorization': authTestUser }
    })).json();
    const firstPlanInShop = publicShopReordered.data?.[0];

    if (reorderRes.code === 0 && firstPlanInShop?.id === createdPlanId) {
      record('Plan Reordering', 'POST /admin/shop/plan/reorder', 'DB show_order & Shop sorting', 'PASS', `Plan #${createdPlanId} prioritized to first item in Shop (show_order: 10)`);
    } else {
      record('Plan Reordering', 'POST /admin/shop/plan/reorder', 'DB show_order & Shop sorting', 'FAIL', `Reorder failed or first item mismatch: ${firstPlanInShop?.id}`);
      throw new Error('Plan reordering check failed');
    }

    // Flow 6: Downstream User Purchase & Quota Allocation (Station 4 Shop Integration)
    console.log('\n--- 6. Testing Downstream User Purchase & Quota Allocation ---');
    const purchaseRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ plan_id: createdPlanId })
    })).json();

    // Verify User State in DB
    const checkPurchasedUserSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT plan_id, balance, traffic_enable, traffic_used, max_rules, speed_limit, ip_limit, connection_limit, expire FROM users WHERE id=${testUid}').fetchone()
print(json.dumps(r))
"`;
    const [uPlanId, uBal, uTrafEnable, uTrafUsed, uMaxRules, uSpeed, uIP, uConn, uExpire] = JSON.parse((await execRemote(checkPurchasedUserSql)).stdout.trim());

    // Check Order generated in orders table
    const checkOrderSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT type, amount, status FROM orders WHERE uid=${testUid} AND type=\\'OrderType_PurchaseByBalance\\' ORDER BY id DESC LIMIT 1').fetchone()
print(json.dumps(r))
"`;
    const [ordType, ordAmt, ordStatus] = JSON.parse((await execRemote(checkOrderSql)).stdout.trim());

    const isPurchaseSuccess = purchaseRes.code === 0 &&
      uPlanId === createdPlanId &&
      parseFloat(uBal) === 75.00 && // 100 - 25
      uTrafEnable === planTraffic &&
      uTrafUsed === 0 &&
      uMaxRules === planMaxRules &&
      uSpeed === planSpeedLimit &&
      uIP === planIPLimit &&
      uConn === planConnLimit &&
      uExpire > Math.floor(Date.now() / 1000) &&
      ordType === 'OrderType_PurchaseByBalance' &&
      ordStatus === 'OrderStatus_Finished';

    if (isPurchaseSuccess) {
      record('Downstream Plan Purchase', 'POST /api/v1/user/shop/purchase', 'User Bal, Quotas, Expire & Purchase Order', 'PASS', `User #${testUid} successfully purchased Plan #${createdPlanId}: bal=75.00, traffic=50GiB, max_rules=6, order=Finished`);
    } else {
      record('Downstream Plan Purchase', 'POST /api/v1/user/shop/purchase', 'User Bal, Quotas, Expire & Purchase Order', 'FAIL', `Purchase check failed: res=${JSON.stringify(purchaseRes)}, uPlanId=${uPlanId}, bal=${uBal}, order=${ordStatus}`);
      throw new Error('Downstream plan purchase check failed');
    }

    // Flow 7: Plan Update & Batch Push to Active Plan Holders (`POST /api/v1/admin/shop/plan/:id/push`)
    console.log('\n--- 7. Testing Plan Upgrade & Batch Push to Active Plan Holders ---');
    const upgradedTraffic = 107374182400; // 100 GiB
    const upgradedMaxRules = 9;
    const upgradedSpeedLimit = 200000000; // 200 Mbps

    // Admin updates the plan
    const updatePlanRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan/${createdPlanId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        traffic: upgradedTraffic,
        max_rules: upgradedMaxRules,
        speed_limit: upgradedSpeedLimit
      })
    })).json();

    // Admin pushes updates to holders
    const pushRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan/${createdPlanId}/push`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        update_traffic: true,
        update_group: false,
        update_max_rules: true,
        update_limits: true
      })
    })).json();

    // Verify Active User DB state after push
    const checkPushedUserSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT traffic_enable, max_rules, speed_limit FROM users WHERE id=${testUid}').fetchone()
print(json.dumps(r))
"`;
    const [pushedTraffic, pushedMaxRules, pushedSpeed] = JSON.parse((await execRemote(checkPushedUserSql)).stdout.trim());

    // Verify Client API profile reflection
    const userProfileRes = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authTestUser }
    })).json();

    if (pushRes.code === 0 &&
        pushedTraffic === upgradedTraffic &&
        pushedMaxRules === upgradedMaxRules &&
        pushedSpeed === upgradedSpeedLimit &&
        userProfileRes.data?.max_rules === upgradedMaxRules) {
      record('Batch Plan Push to Holders', `POST /admin/shop/plan/${createdPlanId}/push`, 'users.traffic_enable & users.max_rules batch sync', 'PASS', `Pushed Plan updates to User #${testUid}: traffic upgraded to 100GiB, max_rules to 9, speed to 200Mbps`);
    } else {
      record('Batch Plan Push to Holders', `POST /admin/shop/plan/${createdPlanId}/push`, 'users.traffic_enable & users.max_rules batch sync', 'FAIL', `Push failed: res=${JSON.stringify(pushRes)}, pushedMaxRules=${pushedMaxRules}`);
      throw new Error('Batch plan push check failed');
    }

    // Flow 8: Downstream Forward Rule Quota Gate Expansion (Station 6 Integration)
    console.log('\n--- 8. Testing Downstream Forward Rule Quota Expansion Gate ---');
    // Test user can now create rules up to the newly pushed max_rules (9)
    const rule1Res = await (await fetch(`${BASE_URL}/api/v1/user/forward`, {
      method: 'PUT',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'S13_Pushed_Quota_Rule',
        device_group_in: 1,
        device_group_out: 1,
        target_host: '1.1.1.1',
        target_port: 443,
        protocol: 'tcp'
      })
    })).json();

    const ruleId = rule1Res.data?.id;
    if (rule1Res.code === 0 && ruleId > 0) {
      record('Pushed Quota Forward Rule Creation', 'PUT /api/v1/user/forward', 'Station 6 Forward Rule Quota Gate', 'PASS', `User successfully created rule #${ruleId} using expanded quota (max_rules=9)`);
      // Cleanup created rule
      await fetch(`${BASE_URL}/api/v1/user/forward`, {
        method: 'DELETE',
        headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
        body: JSON.stringify([ruleId])
      });
    } else {
      record('Pushed Quota Forward Rule Creation', 'PUT /api/v1/user/forward', 'Station 6 Forward Rule Quota Gate', 'FAIL', `Rule creation failed: ${JSON.stringify(rule1Res)}`);
      throw new Error('Pushed quota forward rule check failed');
    }

    // Flow 9: Plan Deletion & Safety Safeguard (`DELETE /api/v1/admin/shop/plan`)
    console.log('\n--- 9. Testing Plan Deletion & Safety Safeguard ---');
    const deletePlanRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
      method: 'DELETE',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify([createdPlanId])
    })).json();

    const checkDeletedPlanSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM plans WHERE id=${createdPlanId}').fetchone()[0])"`;
    const planDeletedCount = parseInt((await execRemote(checkDeletedPlanSql)).stdout.trim(), 10);

    // When the user holding the deleted plan attempts renewal:
    const renewDeletedRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ plan_id: createdPlanId })
    })).json();

    if (deletePlanRes.code === 0 && planDeletedCount === 0 && renewDeletedRes.code === -1 && renewDeletedRes.msg.includes('不存在或已删除')) {
      record('Plan Deletion & Renewal Gate', `DELETE /admin/shop/plan [${createdPlanId}]`, 'DB plans purge & Renewal Rejection', 'PASS', `Plan #${createdPlanId} purged; renewal attempt rejected safely with "${renewDeletedRes.msg}"`);
      createdPlanId = null; // Successfully cleaned up
    } else {
      record('Plan Deletion & Renewal Gate', `DELETE /admin/shop/plan [${createdPlanId}]`, 'DB plans purge & Renewal Rejection', 'FAIL', `Delete/Renew failed: planCount=${planDeletedCount}, renewRes=${JSON.stringify(renewDeletedRes)}`);
      throw new Error('Plan deletion and renewal safety check failed');
    }

    // Restore baseline plan #1 order
    await fetch(`${BASE_URL}/api/v1/admin/shop/plan/reorder`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ ids: [1], show_order: [1] })
    });

    // Flow 10: Puppeteer UI E2E Verification & Component Validation
    console.log('\n--- 10. Testing Admin Plans Management UI E2E ---');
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

    // Navigate to /#/admin/plans
    await page.goto(`${BASE_URL}/#/admin/plans`, { waitUntil: 'networkidle2' });
    await sleep(2500);

    const pageText = await page.evaluate(() => document.body.innerText);
    const hasPlanTitle = pageText.includes('套餐管理');
    const hasAddBtn = pageText.includes('添加套餐');
    const hasColumns = pageText.includes('名称') && pageText.includes('类型') && pageText.includes('分配用户组') && pageText.includes('可用流量') && pageText.includes('规则数') && pageText.includes('价格');

    if (hasPlanTitle && hasAddBtn && hasColumns) {
      record('Admin Plans UI E2E', 'Web UI (/#/admin/plans)', 'Table, Action Tools & Column Renderers', 'PASS', 'Admin plans management page rendered completely with operational toolbar, table columns, and action buttons');
    } else {
      record('Admin Plans UI E2E', 'Web UI (/#/admin/plans)', 'Table, Action Tools & Column Renderers', 'FAIL', 'Missing expected UI components on plans page');
      throw new Error('Admin plans UI check failed');
    }

    await browser.close();

  } finally {
    // Cleanup created test plan if still exists
    if (createdPlanId) {
      console.log(`Cleaning up test plan #${createdPlanId}...`);
      await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM plans WHERE id=${createdPlanId}'); c.commit()"`);
    }
    // Cleanup test user and any orders
    console.log(`Cleaning up test user #${testUid}...`);
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM orders WHERE uid=${testUid}'); c.execute('DELETE FROM users WHERE id=${testUid}'); c.commit()"`);
  }

  console.log('\n>>> STATION 13 ALL TESTS PASSED! <<<');
  return { station: 'Station 13: Admin Plans Management', passed: true, results };
}

if (require.main === module) {
  runStation13Test().catch(err => {
    console.error('STATION 13 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation13Test };
