const puppeteer = require('puppeteer-core');
const path = require('path');
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote, BASE_URL, CHROME_PATH, ADMIN_PASSWORD, verifyPage } = require('./linux-fixture.js');


async function runStation14Test() {
  console.log('================================================================');
  console.log('>>> [STATION 14] Admin Redeem Codes & Shop Voucher Lifecycle <<<');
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

  // 2. Setup Dedicated Test User for Voucher Flow
  const testUsername = `s14_user_${Date.now().toString().slice(-6)}`;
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

  const createdCodes = [];

  try {
    const secondPlan = await (await fetch(`${BASE_URL}/api/v1/admin/shop/plan`, {
      method: 'PUT', headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: 'S14 filter control plan', price: '1.00', group_id: 1, type: 'PlanType_Month' }),
    })).json();
    if (secondPlan.code !== 0 || !secondPlan.data?.id) throw new Error('Missing the comparison plan');
    for (const [plan_id, codes] of [[1, ['S14FILTERA', 'S14FILTERB']], [secondPlan.data.id, ['S14FILTEROTHER']]]) {
      const seeded = await (await fetch(`${BASE_URL}/api/v1/admin/shop/redeem/import`, {
        method: 'POST', headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
        body: JSON.stringify({ plan_id, discount_ratio: 1, count: 1, codes }),
      })).json();
      if (seeded.code !== 0) throw new Error('Missing the voucher filter fixtures');
      createdCodes.push(...codes);
    }
    // Flow 1: Redeem Code List Query & DB Consistency
    console.log('\n--- 1. Testing Redeem Code List Query & DB Consistency ---');
    const listRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/redeem?page=1&size=20`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    const dbRedeemCountSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM redeem_codes').fetchone()[0])"`;
    const dbRedeemCount = parseInt((await execRemote(dbRedeemCountSql)).stdout.trim(), 10);

    if (listRes.code === 0 && Array.isArray(listRes.data) && listRes.count === dbRedeemCount) {
      record('Redeem Code List Query', 'GET /api/v1/admin/shop/redeem', 'DB redeem_codes count', 'PASS', `Total redeem codes=${listRes.count} matching DB count (${dbRedeemCount})`);
    } else {
      record('Redeem Code List Query', 'GET /api/v1/admin/shop/redeem', 'DB redeem_codes count', 'FAIL', `API count=${listRes.count}, DB count=${dbRedeemCount}`);
      throw new Error('Redeem code list query failed');
    }

    // Flow 2: Multi-Field Query & Filtering / Sorting
    console.log('\n--- 2. Testing Multi-Field Query & Filtering / Sorting ---');
    const filterRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/redeem?plan_id=1&sort_field=id&sort_type=desc`, {
      headers: { 'Authorization': authAdmin }
    })).json();
    const allPlan1 = filterRes.data?.length === 2 && filterRes.data.every(c => c.plan_id === 1) &&
      filterRes.data[0].id > filterRes.data[1].id;

    if (filterRes.code === 0 && allPlan1) {
      record('Redeem Code Filtering & Sorting', 'GET /api/v1/admin/shop/redeem?plan_id=1', 'Filtered record plan_id constraint', 'PASS', `Filtered ${filterRes.data.length} codes, all linked to Plan #1`);
    } else {
      record('Redeem Code Filtering & Sorting', 'GET /api/v1/admin/shop/redeem?plan_id=1', 'Filtered record plan_id constraint', 'FAIL', `Filter/Sort mismatch: count=${filterRes.data?.length}`);
      throw new Error('Filtering/sorting check failed');
    }

    // Flow 3: Batch Import 100% Free Multi-Use Gift Code
    console.log('\n--- 3. Testing Batch Import 100% Free Gift Code ---');
    const freeCode = `S14_FREE_${Date.now().toString().slice(-6)}`;
    createdCodes.push(freeCode);

    const importFreeRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/redeem/import`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        plan_id: 1,
        discount_ratio: 0,
        count: 2, // Multi-use: 2 times
        codes: [freeCode]
      })
    })).json();

    const checkFreeDbSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT plan_id, count, discount_ratio FROM redeem_codes WHERE code=\\'${freeCode}\\'').fetchone()
print(json.dumps(r))
"`;
    const [freePid, freeCount, freeRatio] = JSON.parse((await execRemote(checkFreeDbSql)).stdout.trim());

    if (importFreeRes.code === 0 && freePid === 1 && freeCount === 2 && freeRatio === '0.00') {
      record('Import Free Gift Code', 'POST /admin/shop/redeem/import (ratio: 0, count: 2)', 'DB redeem_codes record', 'PASS', `Imported Code ${freeCode} for Plan #1 with count=2, discount_ratio=0.00`);
    } else {
      record('Import Free Gift Code', 'POST /admin/shop/redeem/import (ratio: 0, count: 2)', 'DB redeem_codes record', 'FAIL', `Import failed: res=${JSON.stringify(importFreeRes)}, DBCount=${freeCount}`);
      throw new Error('Import free code failed');
    }

    // Flow 4: Batch Import Discount Voucher Code
    console.log('\n--- 4. Testing Batch Import Discount Voucher Code ---');
    const discCode = `S14_DISC_${Date.now().toString().slice(-6)}`;
    createdCodes.push(discCode);

    const importDiscRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/redeem/import`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        plan_id: 1,
        discount_ratio: 0.5, // 50% discount
        count: 1,
        codes: [discCode]
      })
    })).json();

    const checkDiscDbSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT plan_id, count, discount_ratio FROM redeem_codes WHERE code=\\'${discCode}\\'').fetchone()
print(json.dumps(r))
"`;
    const [discPid, discCount, discRatio] = JSON.parse((await execRemote(checkDiscDbSql)).stdout.trim());

    if (importDiscRes.code === 0 && discPid === 1 && discCount === 1 && discRatio === '0.50') {
      record('Import Discount Voucher', 'POST /admin/shop/redeem/import (ratio: 0.5, count: 1)', 'DB discount_ratio parsing', 'PASS', `Imported Voucher ${discCode} for Plan #1 with discount_ratio=0.50`);
    } else {
      record('Import Discount Voucher', 'POST /admin/shop/redeem/import (ratio: 0.5, count: 1)', 'DB discount_ratio parsing', 'FAIL', `Import failed: res=${JSON.stringify(importDiscRes)}, ratio=${discRatio}`);
      throw new Error('Import discount voucher failed');
    }

    // Flow 5: Duplicate Import Update Logic (Upsert Behavior)
    console.log('\n--- 5. Testing Duplicate Import Update Logic (Upsert) ---');
    const updateDiscRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/redeem/import`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        plan_id: 1,
        discount_ratio: 0.4, // Update to 40% (60% off)
        count: 3,           // Update count to 3
        codes: [discCode]
      })
    })).json();

    const checkUpdatedDbSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT count, discount_ratio FROM redeem_codes WHERE code=\\'${discCode}\\'').fetchone()
print(json.dumps(r))
"`;
    const [updatedCount, updatedRatio] = JSON.parse((await execRemote(checkUpdatedDbSql)).stdout.trim());

    if (updateDiscRes.code === 0 && updatedCount === 3 && updatedRatio === '0.40') {
      record('Redeem Code Upsert Logic', 'POST /admin/shop/redeem/import (existing code)', 'DB row in-place update', 'PASS', `Existing code ${discCode} updated in-place: count=3, discount_ratio=0.40`);
    } else {
      record('Redeem Code Upsert Logic', 'POST /admin/shop/redeem/import (existing code)', 'DB row in-place update', 'FAIL', `Upsert failed: count=${updatedCount}, ratio=${updatedRatio}`);
      throw new Error('Redeem code upsert check failed');
    }

    // Flow 6: Downstream User Query Voucher Verification (`GET /api/v1/user/shop/redeem?code=...`)
    console.log('\n--- 6. Testing Downstream User Query Voucher Verification ---');
    const userQueryRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/redeem?code=${discCode}`, {
      headers: { 'Authorization': authTestUser }
    })).json();

    const plan1Info = (await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, { headers: { 'Authorization': authTestUser } })).json()).data.find(p => p.id === 1);
    const plan1PriceVal = plan1Info ? parseFloat(plan1Info.price) : 10.0;
    const expectedDiscountPrice = (plan1PriceVal * 0.4).toFixed(2);
    if (userQueryRes.code === 0 && parseFloat(userQueryRes.data?.price) === parseFloat(expectedDiscountPrice) && userQueryRes.data?.id === 1) {
      record('User Voucher Query Calculation', `GET /api/v1/user/shop/redeem?code=${discCode}`, 'Discounted Price Calculation', 'PASS', `User queried voucher: original ${plan1PriceVal.toFixed(2)} * 0.40 = ${userQueryRes.data.price} 元`);
    } else {
      record('User Voucher Query Calculation', `GET /api/v1/user/shop/redeem?code=${discCode}`, 'Discounted Price Calculation', 'FAIL', `Calculated price mismatch: got ${userQueryRes.data?.price}, expected ${expectedDiscountPrice}`);
      throw new Error('User voucher query calculation check failed');
    }

    // Flow 7: Downstream 100% Free Gift Code Redemption & Quota Allocation (Station 4 / Station 2)
    console.log('\n--- 7. Testing 100% Free Gift Code Redemption & Quota Allocation ---');
    const redeemFreeRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/redeem`, {
      method: 'POST',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ code: freeCode })
    })).json();

    // Verify User State in DB
    const checkUserAfterFreeSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
r = c.execute('SELECT plan_id, balance, traffic_enable, max_rules, expire FROM users WHERE id=${testUid}').fetchone()
print(json.dumps(r))
"`;
    const [uPlanId, uBal, uTrafEnable, uMaxRules, uExpire] = JSON.parse((await execRemote(checkUserAfterFreeSql)).stdout.trim());

    // Verify Remaining Count in redeem_codes (should decrement from 2 to 1)
    const checkFreeRemainingSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count FROM redeem_codes WHERE code=\\'${freeCode}\\'').fetchone()[0])"`;
    const remainingFreeCount = parseInt((await execRemote(checkFreeRemainingSql)).stdout.trim(), 10);

    // Fetch Plan 1 baseline metadata dynamically
    const p1Meta = (await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, { headers: { 'Authorization': authTestUser } })).json()).data.find(p => p.id === 1);
    const expectedTrafEnable = p1Meta ? p1Meta.traffic : 107374182400;
    const expectedMaxRules = p1Meta ? p1Meta.max_rules : 5;
    const p1PriceVal = p1Meta ? parseFloat(p1Meta.price) : 10.00;

    const isFreeRedeemSuccess = redeemFreeRes.code === 0 &&
      uPlanId === 1 &&
      parseFloat(uBal) === 0.00 && // Free! No deduction
      uTrafEnable === expectedTrafEnable &&
      uMaxRules === expectedMaxRules &&
      uExpire > Math.floor(Date.now() / 1000) &&
      remainingFreeCount === 1;

    if (isFreeRedeemSuccess) {
      record('Free Gift Code Redemption', `POST /user/shop/redeem (${freeCode})`, 'users.traffic_enable & code.count decrement', 'PASS', `Redeemed successfully without balance deduction: traffic=${(expectedTrafEnable / (1024**3)).toFixed(0)}GiB, max_rules=${expectedMaxRules}, code count decremented to 1`);
    } else {
      record('Free Gift Code Redemption', `POST /user/shop/redeem (${freeCode})`, 'users.traffic_enable & code.count decrement', 'FAIL', `Free redeem check failed: res=${JSON.stringify(redeemFreeRes)}, remaining=${remainingFreeCount}`);
      throw new Error('Free gift code redemption check failed');
    }

    // Flow 8: Downstream Discount Code Redemption with Wallet Deduction & Insufficient Balance Gate
    console.log('\n--- 8. Testing Discount Code Redemption & Insufficient Balance Gate ---');
    // Test user currently has balance 0.00, but discounted voucher requires payment
    const failedRedeemRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/redeem`, {
      method: 'POST',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ code: discCode })
    })).json();

    const isBlocked = failedRedeemRes.code === -1 && failedRedeemRes.msg.includes('余额不足');

    // Fund test user with 20.00 balance via manual accounting
    await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: testUid, amount: 20.00, message: 'Redeem Topup' })
    });

    // Re-redeem discount code with sufficient balance
    const successDiscRedeemRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/redeem`, {
      method: 'POST',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ code: discCode })
    })).json();

    // Check user balance after discount deduction (20.00 - (p1PriceVal * 0.40))
    const expectedBalAfterDisc = (20.00 - (p1PriceVal * 0.40)).toFixed(2);
    const checkUserBalSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT balance FROM users WHERE id=${testUid}').fetchone()[0])"`;
    const userBalAfterDisc = parseFloat((await execRemote(checkUserBalSql)).stdout.trim());

    // Check code count (was 3, now should be 2)
    const checkDiscCountSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count FROM redeem_codes WHERE code=\\'${discCode}\\'').fetchone()[0])"`;
    const discRemainingCount = parseInt((await execRemote(checkDiscCountSql)).stdout.trim(), 10);

    if (isBlocked && successDiscRedeemRes.code === 0 && Math.abs(userBalAfterDisc - parseFloat(expectedBalAfterDisc)) < 0.01 && discRemainingCount === 2) {
      record('Discount Voucher & Wallet Deduction', `POST /user/shop/redeem (${discCode})`, 'Balance Guard & Exact Deduction', 'PASS', `Insufficient balance safely blocked; after topup 20.00, deducted ${(p1PriceVal * 0.4).toFixed(2)} -> balance: ${expectedBalAfterDisc}, remaining count: 2`);
    } else {
      record('Discount Voucher & Wallet Deduction', `POST /user/shop/redeem (${discCode})`, 'Balance Guard & Exact Deduction', 'FAIL', `isBlocked=${isBlocked}, success=${JSON.stringify(successDiscRedeemRes)}, bal=${userBalAfterDisc}, expected=${expectedBalAfterDisc}, remaining=${discRemainingCount}`);
      throw new Error('Discount voucher redemption check failed');
    }

    // Flow 9: Single-Use Code Depletion (Burn-Out / Count -> 0) & Deletion Verification
    console.log('\n--- 9. Testing Single-Use Code Depletion (Burn-Out) ---');
    const burnCode = `S14_BURN_${Date.now().toString().slice(-6)}`;
    createdCodes.push(burnCode);

    // Import 1-time free code
    await fetch(`${BASE_URL}/api/v1/admin/shop/redeem/import`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ plan_id: 1, discount_ratio: 0, count: 1, codes: [burnCode] })
    });

    // User redeems it (count decrements to 0)
    const burnRedeemRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/redeem`, {
      method: 'POST',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ code: burnCode })
    })).json();

    // Verify row is physically DELETED from redeem_codes
    const checkBurnDbSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM redeem_codes WHERE code=\\'${burnCode}\\'').fetchone()[0])"`;
    const burnRowCount = parseInt((await execRemote(checkBurnDbSql)).stdout.trim(), 10);

    // Second redemption attempt must fail
    const secondBurnRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/redeem`, {
      method: 'POST',
      headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ code: burnCode })
    })).json();

    if (burnRedeemRes.code === 0 && burnRowCount === 0 && secondBurnRes.code === -1 && (secondBurnRes.msg.includes('无效') || secondBurnRes.msg.includes('已被兑换'))) {
      record('Single-Use Code Burn-Out', `POST /user/shop/redeem (${burnCode})`, 'DB Row Purge on count=0', 'PASS', `Code consumed, auto-purged from DB; repeat redemption rejected with "${secondBurnRes.msg}"`);
    } else {
      record('Single-Use Code Burn-Out', `POST /user/shop/redeem (${burnCode})`, 'DB Row Purge on count=0', 'FAIL', `Burn failed: rowCount=${burnRowCount}, secondRes=${JSON.stringify(secondBurnRes)}`);
      throw new Error('Single-use burn-out check failed');
    }

    // Flow 10: Admin Batch Deletion (`DELETE /api/v1/admin/shop/redeem`)
    console.log('\n--- 10. Testing Admin Batch Deletion ---');
    // Get IDs of our created test codes
    const getCodeIdsSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
ids = [r[0] for r in c.execute('SELECT id FROM redeem_codes WHERE code IN (\\'${freeCode}\\', \\'${discCode}\\')').fetchall()]
print(json.dumps(ids))
"`;
    const codeIdsToDelete = JSON.parse((await execRemote(getCodeIdsSql)).stdout.trim());
    console.log('Batch deleting redeem code IDs:', codeIdsToDelete);

    const deleteBatchRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/redeem`, {
      method: 'DELETE',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify(codeIdsToDelete)
    })).json();

    const checkBatchDeletedSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM redeem_codes WHERE code IN (\\'${freeCode}\\', \\'${discCode}\\')').fetchone()[0])"`;
    const batchRemainingCount = parseInt((await execRemote(checkBatchDeletedSql)).stdout.trim(), 10);

    if (deleteBatchRes.code === 0 && batchRemainingCount === 0) {
      record('Batch Redeem Deletion', `DELETE /admin/shop/redeem [${codeIdsToDelete.join(', ')}]`, 'DB redeem_codes multi-row removal', 'PASS', `All test redeem codes successfully purged in batch`);
    } else {
      record('Batch Redeem Deletion', `DELETE /admin/shop/redeem [${codeIdsToDelete.join(', ')}]`, 'DB redeem_codes multi-row removal', 'FAIL', `Batch delete failed: remaining=${batchRemainingCount}`);
      throw new Error('Batch redeem deletion check failed');
    }

    // Flow 11: Puppeteer UI E2E Verification & Component Validation
    console.log('\n--- 11. Testing Admin Redeem Codes UI E2E ---');
    const browser = await puppeteer.launch({
      headless: true,
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });
    const page = await browser.newPage();
    await page.setViewport({ width: 1600, height: 1000 });

    await page.goto(`${BASE_URL}/console/#/login`, { waitUntil: 'networkidle2' });
    await page.waitForSelector('input[name="username"]');
    await page.type('input[name="username"]', 'admin');
    await page.type('input[name="password"]', ADMIN_PASSWORD);
    await page.click('button[type="submit"]');

    await page.waitForFunction(() => !!sessionStorage.getItem('hyperrelay.console.session'), { timeout: 10000 });
    await sleep(1000);

    // Navigate to /#/admin/redeem
    await page.goto(`${BASE_URL}/console/#/admin/redeem`, { waitUntil: 'networkidle2' });
    await sleep(2500);

    try {
      await verifyPage(page, { headings: ['兑换码管理'], buttons: ['导入兑换码', '删除选中'], columns: ['编号', '兑换码', '套餐', '折扣', '剩余次数'] });
      record('Admin Redeem UI E2E', '/admin/redeem', 'Visible controls and data', 'PASS', 'New console verified');
    } finally {
      await browser.close();
    }

  } finally {
    // Cleanup any lingering test codes and user
    if (createdCodes.length > 0) {
      const placeholders = createdCodes.map(() => '?').join(',');
      await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM redeem_codes WHERE code IN (${placeholders})', ${JSON.stringify(createdCodes)}); c.commit()"`);
    }
    console.log(`Cleaning up test user #${testUid}...`);
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM orders WHERE uid=${testUid}'); c.execute('DELETE FROM users WHERE id=${testUid}'); c.commit()"`);
  }

  console.log('\n>>> STATION 14 ALL TESTS PASSED! <<<');
  return { station: 'Station 14: Admin Redeem Codes', passed: true, results };
}

if (require.main === module) {
  runStation14Test().catch(err => {
    console.error('STATION 14 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation14Test };
