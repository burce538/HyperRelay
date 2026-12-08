const puppeteer = require('puppeteer-core');
const path = require('path');
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote, BASE_URL, CHROME_PATH, ADMIN_PASSWORD, verifyPage } = require('./linux-fixture.js');


async function runStation12Test() {
  console.log('================================================================');
  console.log('>>> [STATION 12] Admin Orders Management & Accounting Audit   <<<');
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

  // 2. Setup Dedicated Test User for Order & Accounting Flow
  const testUsername = `s12_user_${Date.now().toString().slice(-6)}`;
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

  // Get test user ID
  const testUserDbSql = `python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(json.dumps(c.execute('SELECT id, balance FROM users WHERE username=\\'${testUsername}\\'').fetchone()))"`;
  const [testUid, initialBal] = JSON.parse((await execRemote(testUserDbSql)).stdout.trim());
  console.log(`Setup Test User #${testUid} (${testUsername}), initial balance: ${initialBal}`);

  try {
    // Two owners' orders seed filtering without changing the opening balance.
    await execRemote(`python3 -c "
import sqlite3
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
c.executemany('INSERT INTO orders (uid, type, status, order_no, amount) VALUES (?, ?, ?, ?, ?)', [
  (${testUid}, 'OrderType_Accounting', 'OrderStatus_Finished', 'S12-filter-subject', '0.00'),
  (1, 'OrderType_Accounting', 'OrderStatus_Finished', 'S12-filter-other', '0.00')
])
c.commit()
"`);
    // Flow 1: Order List Query & DB Consistency
    console.log('\n--- 1. Testing Order List Query & DB Consistency ---');
    const listRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order?page=1&size=20`, {
      headers: { 'Authorization': authAdmin }
    })).json();

    const dbOrderCountSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM orders').fetchone()[0])"`;
    const dbOrderCount = parseInt((await execRemote(dbOrderCountSql)).stdout.trim(), 10);

    if (listRes.code === 0 && Array.isArray(listRes.data) && listRes.count === dbOrderCount) {
      record('Order List Query', 'GET /api/v1/admin/shop/order', 'DB orders total count', 'PASS', `Total orders count=${listRes.count} matching DB count (${dbOrderCount})`);
    } else {
      record('Order List Query', 'GET /api/v1/admin/shop/order', 'DB orders total count', 'FAIL', `API count=${listRes.count}, DB count=${dbOrderCount}`);
      throw new Error('Order list query failed');
    }

    // Flow 2: Multi-Field Query & Filtering
    console.log('\n--- 2. Testing Multi-Field Query & Filtering ---');
    const sampleUid = testUid;
    const filterUidRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order?uid=${sampleUid}&page=1&size=10`, {
      headers: { 'Authorization': authAdmin }
    })).json();
    const allUidMatched = Array.isArray(filterUidRes.data) && filterUidRes.data.length === 1 &&
      filterUidRes.data[0].uid === sampleUid && filterUidRes.data[0].order_no === 'S12-filter-subject';

    if (filterUidRes.code === 0 && allUidMatched) {
      record('Order UID Filtering', `GET /api/v1/admin/shop/order?uid=${sampleUid}`, 'Filtered record UID constraint', 'PASS', `Filtered ${filterUidRes.data.length} orders, all belong to UID ${sampleUid}`);
    } else {
      record('Order UID Filtering', `GET /api/v1/admin/shop/order?uid=${sampleUid}`, 'Filtered record UID constraint', 'FAIL', `Filtering failed or records mismatch UID ${sampleUid}`);
      throw new Error('UID filtering failed');
    }

    // Flow 3: Manual Accounting (Credit) & Downstream Wallet Propagation
    console.log('\n--- 3. Testing Manual Accounting (Credit) & Downstream Wallet Propagation ---');
    const creditAmount = 50.00;
    const creditMsg = 'QA Admin Credit Flow 3';
    const creditRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: testUid, amount: creditAmount, message: creditMsg })
    })).json();

    const userBalAfterCreditSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT balance FROM users WHERE id=${testUid}').fetchone()[0])"`;
    const userBalAfterCredit = parseFloat((await execRemote(userBalAfterCreditSql)).stdout.trim());

    // Check user info via client API (downstream)
    const userProfileRes = await (await fetch(`${BASE_URL}/api/v1/user/info`, {
      headers: { 'Authorization': authTestUser }
    })).json();
    const clientBalance = parseFloat(userProfileRes.data?.balance);

    if (creditRes.code === 0 && userBalAfterCredit === 50.00 && clientBalance === 50.00) {
      record('Manual Accounting (Credit)', 'POST /admin/shop/order/accounting (+50)', 'users.balance & GET /user/info', 'PASS', `Credited +50.00: DB balance=${userBalAfterCredit}, Client Profile balance=${clientBalance}`);
    } else {
      record('Manual Accounting (Credit)', 'POST /admin/shop/order/accounting (+50)', 'users.balance & GET /user/info', 'FAIL', `Credit failed: res=${JSON.stringify(creditRes)}, DB=${userBalAfterCredit}, Client=${clientBalance}`);
      throw new Error('Manual accounting credit failed');
    }

    // Flow 4: Manual Accounting (Debit) & Downstream Wallet Deduction
    console.log('\n--- 4. Testing Manual Accounting (Debit) & Downstream Wallet Deduction ---');
    const debitAmount = -20.00;
    const debitMsg = 'QA Admin Debit Flow 4';
    const debitRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: testUid, amount: debitAmount, message: debitMsg })
    })).json();

    const userBalAfterDebitSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT balance FROM users WHERE id=${testUid}').fetchone()[0])"`;
    const userBalAfterDebit = parseFloat((await execRemote(userBalAfterDebitSql)).stdout.trim());

    if (debitRes.code === 0 && userBalAfterDebit === 30.00) {
      record('Manual Accounting (Debit)', 'POST /admin/shop/order/accounting (-20)', 'users.balance deduction', 'PASS', `Debited -20.00: DB balance decreased from 50.00 to ${userBalAfterDebit}`);
    } else {
      record('Manual Accounting (Debit)', 'POST /admin/shop/order/accounting (-20)', 'users.balance deduction', 'FAIL', `Debit failed: res=${JSON.stringify(debitRes)}, DB=${userBalAfterDebit}`);
      throw new Error('Manual accounting debit failed');
    }

    // Flow 5: Negative Balance Protection Gate on Debit
    console.log('\n--- 5. Testing Negative Balance Protection Gate on Debit ---');
    const excessiveDebit = -100.00; // current balance is 30.00
    const excessiveDebitRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order/accounting`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ uid: testUid, amount: excessiveDebit, message: 'Excessive debit attempt' })
    })).json();

    const balAfterRejectSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT balance FROM users WHERE id=${testUid}').fetchone()[0])"`;
    const balAfterReject = parseFloat((await execRemote(balAfterRejectSql)).stdout.trim());

    if (excessiveDebitRes.code === -1 && excessiveDebitRes.msg.includes('负') && balAfterReject === 30.00) {
      record('Negative Balance Protection', 'POST /admin/shop/order/accounting (-100 > 30)', 'Transaction Abort & State Rollback', 'PASS', `Excessive debit rejected: "${excessiveDebitRes.msg}", balance unchanged at ${balAfterReject}`);
    } else {
      record('Negative Balance Protection', 'POST /admin/shop/order/accounting (-100 > 30)', 'Transaction Abort & State Rollback', 'FAIL', `Protection failed: res=${JSON.stringify(excessiveDebitRes)}, DB=${balAfterReject}`);
      throw new Error('Negative balance protection gate failed');
    }

    // Flow 6: Pending Deposit Order Creation & Manual Callback ("设为已支付")
    console.log('\n--- 6. Testing Pending Deposit Order Creation & Manual Callback ---');
    const depositAmount = 35.00;
    const nowTs = Math.floor(Date.now() / 1000);
    const depositOrderNo = `DEP_TEST_${nowTs}`;
    const insertDepositSql = `python3 -c "
import sqlite3
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
cur = c.cursor()
cur.execute('''
  INSERT INTO orders (type, uid, amount, message, status, order_no, open_time, paid_time, created_at, updated_at)
  VALUES ('OrderType_DepositToBalance', ${testUid}, '${depositAmount.toFixed(2)}', 'Deposit Callback Test', 'OrderStatus_Open', '${depositOrderNo}', ${nowTs}, 0, datetime('now'), datetime('now'))
''')
c.commit()
print(cur.lastrowid)
"`;
    const depositOrderId = parseInt((await execRemote(insertDepositSql)).stdout.trim(), 10);
    console.log(`Created pending deposit order #${depositOrderId} for User #${testUid}`);

    // Trigger Manual Callback: POST /api/v1/admin/shop/order/:id/manual_callback
    const callbackRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order/${depositOrderId}/manual_callback`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin }
    })).json();

    // Verify order status and user balance in DB
    const verifyDepositSql = `python3 -c "
import sqlite3, json
c = sqlite3.connect('/opt/hyperrelay/data/data.db')
o_status, o_paid = c.execute('SELECT status, paid_time FROM orders WHERE id=${depositOrderId}').fetchone()
u_bal = c.execute('SELECT balance FROM users WHERE id=${testUid}').fetchone()[0]
print(json.dumps([o_status, o_paid > 0, float(u_bal)]))
"`;
    const [finalStatus, isPaid, newBalAfterCallback] = JSON.parse((await execRemote(verifyDepositSql)).stdout.trim());

    if (callbackRes.code === 0 && finalStatus === 'OrderStatus_Finished' && isPaid === true && newBalAfterCallback === 65.00) {
      record('Manual Callback ("设为已支付")', `POST /admin/shop/order/${depositOrderId}/manual_callback`, 'OrderStatus_Finished & Wallet Deposit (+35)', 'PASS', `Order marked Finished with paid_time, test user balance credited from 30.00 to ${newBalAfterCallback}`);
    } else {
      record('Manual Callback ("设为已支付")', `POST /admin/shop/order/${depositOrderId}/manual_callback`, 'OrderStatus_Finished & Wallet Deposit (+35)', 'FAIL', `Callback failed: res=${JSON.stringify(callbackRes)}, status=${finalStatus}, bal=${newBalAfterCallback}`);
      throw new Error('Manual callback failed');
    }

    // Flow 7: Settle Deposit Idempotency & Repeat Protection
    console.log('\n--- 7. Testing Manual Callback Idempotency Protection ---');
    const repeatCallbackRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order/${depositOrderId}/manual_callback`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin }
    })).json();

    const repeatBalSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT balance FROM users WHERE id=${testUid}').fetchone()[0])"`;
    const repeatBal = parseFloat((await execRemote(repeatBalSql)).stdout.trim());

    if (repeatCallbackRes.code === 0 && repeatBal === 65.00) {
      record('Manual Callback Idempotency', `POST /admin/shop/order/${depositOrderId}/manual_callback (repeat)`, 'No Double-Credit Protection', 'PASS', `Repeat callback succeeded idempotently without double-crediting (balance remains ${repeatBal})`);
    } else {
      record('Manual Callback Idempotency', `POST /admin/shop/order/${depositOrderId}/manual_callback (repeat)`, 'No Double-Credit Protection', 'FAIL', `Idempotency failed: res=${JSON.stringify(repeatCallbackRes)}, bal=${repeatBal}`);
      throw new Error('Manual callback idempotency check failed');
    }

    // Flow 8: Single Order Deletion & Verification
    console.log('\n--- 8. Testing Single Order Deletion ---');
    const deleteSingleRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order`, {
      method: 'DELETE',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify([depositOrderId])
    })).json();

    const checkSingleDeletedSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM orders WHERE id=${depositOrderId}').fetchone()[0])"`;
    const singleDeletedCount = parseInt((await execRemote(checkSingleDeletedSql)).stdout.trim(), 10);

    if (deleteSingleRes.code === 0 && singleDeletedCount === 0) {
      record('Single Order Deletion', `DELETE /admin/shop/order [${depositOrderId}]`, 'DB orders row removal', 'PASS', `Order #${depositOrderId} purged from DB successfully`);
    } else {
      record('Single Order Deletion', `DELETE /admin/shop/order [${depositOrderId}]`, 'DB orders row removal', 'FAIL', `Deletion failed: res=${JSON.stringify(deleteSingleRes)}, DBCount=${singleDeletedCount}`);
      throw new Error('Single order deletion failed');
    }

    // Flow 9: Batch Order Deletion
    console.log('\n--- 9. Testing Batch Order Deletion ---');
    // Get all orders associated with testUid (from accounting flows)
    const getTestOrdersSql = `python3 -c "import sqlite3, json; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(json.dumps([r[0] for r in c.execute('SELECT id FROM orders WHERE uid=${testUid}').fetchall()]))"`;
    const testOrderIds = JSON.parse((await execRemote(getTestOrdersSql)).stdout.trim());
    console.log('Batch deleting test order IDs:', testOrderIds);

    const deleteBatchRes = await (await fetch(`${BASE_URL}/api/v1/admin/shop/order`, {
      method: 'DELETE',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify(testOrderIds)
    })).json();

    const checkBatchDeletedSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); print(c.execute('SELECT count(*) FROM orders WHERE uid=${testUid}').fetchone()[0])"`;
    const batchRemainingCount = parseInt((await execRemote(checkBatchDeletedSql)).stdout.trim(), 10);

    if (deleteBatchRes.code === 0 && batchRemainingCount === 0) {
      record('Batch Order Deletion', `DELETE /admin/shop/order [${testOrderIds.join(', ')}]`, 'DB orders multi-row removal', 'PASS', `All ${testOrderIds.length} test orders successfully purged in batch`);
    } else {
      record('Batch Order Deletion', `DELETE /admin/shop/order [${testOrderIds.join(', ')}]`, 'DB orders multi-row removal', 'FAIL', `Batch deletion failed: res=${JSON.stringify(deleteBatchRes)}, remaining=${batchRemainingCount}`);
      throw new Error('Batch order deletion failed');
    }

    const gateway = process.env.CONSOLE_TEST_GATEWAY;
    const configured = await (await fetch(`${BASE_URL}/api/v1/admin/kv/payment_info`, {
      method: 'PUT', headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ min_deposit: 10, gateways: [{
        name: 'epay-sandbox', type: 'epay', enable: true, url: gateway, pid: '12345',
        secret: process.env.CONSOLE_TEST_PAYMENT_SECRET, callback_host: BASE_URL, fee_ratio: 0.02,
      }] }),
    })).json();
    if (configured.code !== 0) throw new Error('Failed to configure sandbox payment gateway');
    const deposit = await (await fetch(`${BASE_URL}/api/v1/user/shop/deposit`, {
      method: 'POST', headers: { 'Authorization': authTestUser, 'Content-Type': 'application/json' },
      body: JSON.stringify({ gateway_name: 'epay-sandbox', amount: 50 }),
    })).json();
    if (deposit.code !== 0 || new URL(deposit.data.url).origin !== gateway) {
      throw new Error('The checkout did not use the isolated gateway');
    }
    const checkout = new URL(deposit.data.url);
    if (checkout.searchParams.get('money') !== '51.00') throw new Error('Checkout fee is incorrect');
    const entry = () => fetch(checkout).then(response => response.text());
    if (await entry() !== 'success' || await entry() !== 'success') throw new Error('Signed gateway callback did not settle');
    const sandboxBalance = parseFloat((await execRemote(repeatBalSql)).stdout.trim());
    const statusResult = await (await fetch(`${BASE_URL}/api/v1/user/shop/order?order_no=${checkout.searchParams.get('out_trade_no')}`, {
      headers: { 'Authorization': authTestUser },
    })).json();
    if (sandboxBalance !== 115 || statusResult.data?.[0]?.status !== 'OrderStatus_Finished') {
      throw new Error('Gateway settlement did not credit exactly 50.00 once');
    }
    record('Sandbox Payment Checkout', 'Checkout with fee and signed gateway callback', 'Settled order and exactly-once balance', 'PASS', 'The repeated callback credited only once');

    // Flow 10: Puppeteer UI E2E Verification & Component Validation
    console.log('\n--- 10. Testing Admin Orders Management UI E2E ---');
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

    // Navigate to /#/admin/orders
    await page.goto(`${BASE_URL}/console/#/admin/orders`, { waitUntil: 'networkidle2' });
    await sleep(2500);

    try {
      await verifyPage(page, { headings: ['订单管理'], buttons: ['手工记账', '删除选中'], columns: ['订单号', '用户', '金额', '类型', '状态'] });
      record('Admin Orders UI E2E', '/admin/orders', 'Visible controls and data', 'PASS', 'New console verified');
    } finally {
      await browser.close();
    }

  } finally {
    // Cleanup test user and any remaining orders
    console.log(`\nCleaning up test user #${testUid}...`);
    await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM orders WHERE uid=${testUid}'); c.execute('DELETE FROM users WHERE id=${testUid}'); c.commit()"`);
  }

  console.log('\n>>> STATION 12 ALL TESTS PASSED! <<<');
  return { station: 'Station 12: Admin Orders Management', passed: true, results };
}

if (require.main === module) {
  runStation12Test().catch(err => {
    console.error('STATION 12 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation12Test };
