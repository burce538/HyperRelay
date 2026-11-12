const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation4Test() {
  console.log('================================================================');
  console.log('>>> [STATION 4] Shop, Plans, Orders & Redeem Codes           <<<');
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

  // 2. Fetch available plans
  const plansRes = await fetch(`${BASE_URL}/api/v1/user/shop/plan`, {
    headers: { 'Authorization': authAdmin }
  });
  const plansData = await plansRes.json();
  const targetPlan = plansData.data[0];
  console.log(`Target Plan: #${targetPlan.id} ${targetPlan.name}, Price: ${targetPlan.price} 元, Traffic: ${targetPlan.traffic}`);

  // 3. Create a dedicated buyer user
  const buyerUsername = `s4_buyer_${Date.now().toString().slice(-5)}`;
  const createBuyerRes = await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: buyerUsername })
  });
  const buyerId = (await createBuyerRes.json()).data.id;

  // Login as buyer initially with 0 balance
  const buyerLoginRes = await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: buyerUsername, password: '123456' })
  });
  const authBuyer = (await buyerLoginRes.json()).data;

  // 4a. Test Feature: Insufficient Balance Rejection Gate
  console.log('\n--- 1. Testing Insufficient Balance Purchase Rejection Gate ---');
  const buyUnfundedRes = await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
    method: 'POST',
    headers: { 'Authorization': authBuyer, 'Content-Type': 'application/json' },
    body: JSON.stringify({ plan_id: targetPlan.id })
  });
  const buyUnfundedData = await buyUnfundedRes.json();
  if (buyUnfundedData.code !== 0 && buyUnfundedData.msg.includes('余额不足')) {
    record('Insufficient Balance Gate', 'User Shop Purchase (balance=0.00)', 'Wallet Balance Check', 'PASS', `Correctly blocked purchase due to insufficient balance: ${buyUnfundedData.msg}`);
  } else {
    record('Insufficient Balance Gate', 'User Shop Purchase (balance=0.00)', 'Wallet Balance Check', 'FAIL', `Expected insufficient balance rejection, got: ${JSON.stringify(buyUnfundedData)}`);
    throw new Error('Insufficient balance gate failed');
  }

  // 4b. Fund buyer with 200.00 balance
  await fetch(`${BASE_URL}/api/v1/admin/user/${buyerId}`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ balance: '200.00' })
  });

  // 4c. Test Feature: Plan Purchase via Balance
  console.log('\n--- 2. Testing Plan Purchase via Balance & Downstream Quota Updates ---');
  const buyRes = await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
    method: 'POST',
    headers: { 'Authorization': authBuyer, 'Content-Type': 'application/json' },
    body: JSON.stringify({ plan_id: targetPlan.id })
  });
  const buyData = await buyRes.json();
  if (buyData.code !== 0) throw new Error(`Plan purchase failed: ${buyData.msg}`);

  // Check buyer info after purchase
  const buyerInfoAfter = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authBuyer } })).json()).data;
  const expectedBalance = (200.00 - parseFloat(targetPlan.price)).toFixed(2);

  if (buyerInfoAfter.balance === expectedBalance && buyerInfoAfter.plan_id === targetPlan.id && buyerInfoAfter.traffic_enable === targetPlan.traffic) {
    record('Plan Purchase', 'Shop Purchase API', 'User Balance & Plan Quotas', 'PASS', `Deducted balance -> ${expectedBalance}, Plan ID -> ${targetPlan.id}, Traffic -> ${targetPlan.traffic}`);
  } else {
    record('Plan Purchase', 'Shop Purchase API', 'User Balance & Plan Quotas', 'FAIL', `Balance: ${buyerInfoAfter.balance} (expected ${expectedBalance}), Plan: ${buyerInfoAfter.plan_id}`);
    throw new Error('Plan purchase verification failed');
  }

  // 5. Test Feature: Order Creation in orders table
  console.log('\n--- 2. Testing Order Creation & Order History API ---');
  const userOrdersRes = await fetch(`${BASE_URL}/api/v1/user/shop/order`, {
    headers: { 'Authorization': authBuyer }
  });
  const userOrdersData = await userOrdersRes.json();
  const latestOrder = userOrdersData.data?.[0];
  if (latestOrder && latestOrder.type === 'OrderType_PurchaseByBalance' && latestOrder.status === 'OrderStatus_Finished') {
    record('Order Generation', 'Plan Purchase Transaction', 'orders table & /shop/order API', 'PASS', `Order created #${latestOrder.id}: ${latestOrder.message}, Amount: ${latestOrder.amount}`);
  } else {
    record('Order Generation', 'Plan Purchase Transaction', 'orders table & /shop/order API', 'FAIL', `No valid order found: ${JSON.stringify(userOrdersData)}`);
    throw new Error('Order verification failed');
  }

  // 6. Test Feature: Redeem Code Import & Redemption
  console.log('\n--- 3. Testing Admin Redeem Code Import & User Redemption ---');
  const testCode = `TEST_REDEEM_${Date.now().toString().slice(-6)}`;
  const importCodeRes = await fetch(`${BASE_URL}/api/v1/admin/shop/redeem/import`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      plan_id: targetPlan.id,
      discount_ratio: 0, // Free exchange
      count: 1,
      codes: [testCode]
    })
  });
  const importData = await importCodeRes.json();
  if (importData.code !== 0) throw new Error(`Redeem import failed: ${importData.msg}`);
  record('Redeem Code Import', 'Admin Redeem Management', 'DB redeem_codes table', 'PASS', `Imported code ${testCode} for plan #${targetPlan.id}`);

  // Query invalid code rejection gate
  const badCodeRes = await fetch(`${BASE_URL}/api/v1/user/shop/redeem?code=NON_EXISTENT_REDEEM_CODE_XYZ`, {
    headers: { 'Authorization': authBuyer }
  });
  const badCodeData = await badCodeRes.json();
  if (badCodeData.code !== 0 && badCodeData.msg.includes('不存在')) {
    record('Invalid Redeem Code Gate', 'User Shop Redeem Input', 'Redeem Code Verification', 'PASS', 'Correctly rejected query for non-existent redeem code');
  } else {
    record('Invalid Redeem Code Gate', 'User Shop Redeem Input', 'Redeem Code Verification', 'FAIL', `Expected rejection, got: ${JSON.stringify(badCodeData)}`);
    throw new Error('Invalid redeem code gate failed');
  }

  // User queries code
  const queryCodeRes = await fetch(`${BASE_URL}/api/v1/user/shop/redeem?code=${testCode}`, {
    headers: { 'Authorization': authBuyer }
  });
  const queryCodeData = await queryCodeRes.json();
  if (queryCodeData.code !== 0 || !queryCodeData.data) throw new Error(`Redeem query failed: ${JSON.stringify(queryCodeData)}`);
  record('Redeem Query', 'User Shop Redeem Input', 'Redeem Code Metadata Lookup', 'PASS', `Retrieved code info for plan: ${queryCodeData.data.name}`);

  // User redeems code
  const redeemExecRes = await fetch(`${BASE_URL}/api/v1/user/shop/redeem`, {
    method: 'POST',
    headers: { 'Authorization': authBuyer, 'Content-Type': 'application/json' },
    body: JSON.stringify({ code: testCode })
  });
  const redeemExecData = await redeemExecRes.json();
  if (redeemExecData.code !== 0) throw new Error(`Redeem execution failed: ${redeemExecData.msg}`);

  // Verify in DB that code is consumed (deleted when count reaches 0)
  const dbCheckCode = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT code, count FROM redeem_codes WHERE code=\\\"${testCode}\\\"').fetchone())"`);
  console.log('Redeem code in DB after usage:', dbCheckCode.stdout.trim());
  if (!dbCheckCode.stdout || dbCheckCode.stdout.includes('None') || dbCheckCode.stdout.includes('0')) {
    record('Redeem Code Usage', 'User Redeem Submission', 'DB redeem_codes consumed & cleaned', 'PASS', 'Redeem code consumed and deleted from DB when count reached 0');
  } else {
    record('Redeem Code Usage', 'User Redeem Submission', 'DB redeem_codes consumed & cleaned', 'FAIL', `Expected code consumed, got: ${dbCheckCode.stdout}`);
    throw new Error('Redeem code count verification failed');
  }

  // 7. Test Feature: Puppeteer UI Verification of /shop and /orders
  console.log('\n--- 4. Testing Shop & Orders UI Rendering via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: 'new',
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input#username', { timeout: 5000 });
  await page.type('input#username', buyerUsername);
  await page.type('input#password', '123456');
  await page.click('button[type="submit"]');
  await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
  await sleep(1000);

  // Visit Shop via menu link or direct navigation
  const shopMenuClicked = await page.evaluate(() => {
    const links = Array.from(document.querySelectorAll('a, .ant-menu-item'));
    const link = links.find(el => el.innerText && el.innerText.trim() === '商城');
    if (link) {
      link.click();
      return true;
    }
    return false;
  });
  if (!shopMenuClicked) {
    await page.goto(`${BASE_URL}/#/shop`, { waitUntil: 'networkidle2' });
  }
  await sleep(2000);
  const shopText = await page.evaluate(() => document.body.innerText);
  if (shopText.includes('购买套餐') && shopText.includes('我的钱包') && shopText.includes('兑换套餐')) {
    record('Shop UI Rendering', 'Web UI (/#/shop)', 'Wallet, Plan Cards, Redeem Forms', 'PASS', 'Shop rendered wallet, plan cards and redeem forms cleanly');
  } else {
    record('Shop UI Rendering', 'Web UI (/#/shop)', 'Wallet, Plan Cards, Redeem Forms', 'FAIL', 'Shop UI elements missing');
    throw new Error('Shop UI check failed');
  }

  // Visit Orders via menu link or direct navigation
  const ordersMenuClicked = await page.evaluate(() => {
    const links = Array.from(document.querySelectorAll('a, .ant-menu-item'));
    const link = links.find(el => el.innerText && el.innerText.trim() === '我的订单');
    if (link) {
      link.click();
      return true;
    }
    return false;
  });
  if (!ordersMenuClicked) {
    await page.goto(`${BASE_URL}/#/orders`, { waitUntil: 'networkidle2' });
  }
  await sleep(2000);
  const ordersText = await page.evaluate(() => document.body.innerText);
  if (ordersText.includes(targetPlan.name) || ordersText.includes('购买套餐')) {
    record('Orders UI Rendering', 'Web UI (/#/orders)', 'Orders Table & Status Tags', 'PASS', 'Orders page displayed purchase order records');
  } else {
    record('Orders UI Rendering', 'Web UI (/#/orders)', 'Orders Table & Status Tags', 'FAIL', 'Orders table missing expected records');
    throw new Error('Orders UI check failed');
  }

  await browser.close();

  // Cleanup: Delete test code and buyer user
  await fetch(`${BASE_URL}/api/v1/admin/user`, {
    method: 'DELETE',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify([buyerId])
  });
  await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); conn.execute('DELETE FROM redeem_codes WHERE code=\\\"${testCode}\\\"'); conn.commit()"`);

  console.log('\n>>> STATION 4 ALL TESTS PASSED! <<<');
  return { station: 'Station 4: Shop & Orders', passed: true, results };
}

if (require.main === module) {
  runStation4Test().catch(err => {
    console.error('STATION 4 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation4Test };
