const puppeteer = require('puppeteer-core');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';

async function runStation8Test() {
  console.log('================================================================');
  console.log('>>> [STATION 8] Admin Site Settings & Cross-System Propagation <<<');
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

  // Backup original site_info and invite_config
  let originalSiteInfo = { title: 'HyperRelay', allow_register: true, register_policy: 0 };
  let originalInviteConfig = { enable: true, commission_rate: '0.10', cycle: false };
  try {
    const origSiRes = await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json();
    if (origSiRes.data) originalSiteInfo = JSON.parse(origSiRes.data);
    const origIcRes = await (await fetch(`${BASE_URL}/api/v1/admin/kv/invite_config`, { headers: { 'Authorization': authAdmin } })).json();
    if (origIcRes.data) originalInviteConfig = JSON.parse(origIcRes.data);
  } catch (e) {
    console.log('Notice: using default fallbacks for backup');
  }

  const createdUserIds = [];

  try {
    // -------------------------------------------------------------
    // 2. Test Feature: site_info.title reflection in guest endpoint
    // -------------------------------------------------------------
    console.log('\n--- 1. Testing Site Title Upstream Setting & Guest API / DOM Reflection ---');
    const customTitle = `HyperRelay-E2E-${Date.now().toString().slice(-4)}`;
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ value: JSON.stringify({ ...originalSiteInfo, title: customTitle, allow_register: true, register_policy: 0 }) })
    });

    const guestSiteInfo = await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json();
    const parsedGuestInfo = JSON.parse(guestSiteInfo.data);
    if (parsedGuestInfo.title === customTitle) {
      record('site_info.title', 'Station 8 Setting Input', 'Guest Public Endpoint (/guest/kv/site_info)', 'PASS', `Guest endpoint reflected updated title: ${customTitle}`);
    } else {
      record('site_info.title', 'Station 8 Setting Input', 'Guest Public Endpoint (/guest/kv/site_info)', 'FAIL', `Expected title ${customTitle}, got ${parsedGuestInfo.title}`);
      throw new Error('Site title reflection failed');
    }

    // -------------------------------------------------------------
    // 3. Test Feature: site_info.allow_register = false gate
    // -------------------------------------------------------------
    console.log('\n--- 2. Testing allow_register=false Downstream Registration Gate ---');
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ value: JSON.stringify({ ...originalSiteInfo, title: customTitle, allow_register: false }) })
    });

    const regClosedRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: `s8_closed_${Date.now()}`, password: 'Password123!', invite_code: '' })
    });
    const regClosedData = await regClosedRes.json();
    if (regClosedData.code !== 0 && regClosedData.msg.includes('系统已关闭注册')) {
      record('site_info.allow_register=false', 'Station 8 Site Switch', 'Auth Register Endpoint Gate', 'PASS', 'Correctly rejected registration with "系统已关闭注册"');
    } else {
      record('site_info.allow_register=false', 'Station 8 Site Switch', 'Auth Register Endpoint Gate', 'FAIL', `Unexpected response: ${JSON.stringify(regClosedData)}`);
      throw new Error('allow_register=false gate failed');
    }

    // -------------------------------------------------------------
    // 4. Test Feature: site_info.register_policy = 1 (disallow invite code)
    // -------------------------------------------------------------
    console.log('\n--- 3. Testing register_policy=1 (Invite Code Forbidden) Downstream Gate ---');
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ value: JSON.stringify({ ...originalSiteInfo, allow_register: true, register_policy: 1 }) })
    });

    // Attempt with invite code -> must be rejected
    const regPol1BlockedRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: `s8_pol1_bad_${Date.now()}`, password: 'Password123!', invite_code: 'ANYCODE' })
    });
    const regPol1BlockedData = await regPol1BlockedRes.json();
    if (regPol1BlockedData.code !== 0 && regPol1BlockedData.msg.includes('当前站点不允许使用邀请码注册')) {
      record('register_policy=1 Block', 'Station 8 Registration Policy', 'Auth Register Endpoint Gate', 'PASS', 'Correctly rejected registration with invite code');
    } else {
      record('register_policy=1 Block', 'Station 8 Registration Policy', 'Auth Register Endpoint Gate', 'FAIL', `Unexpected response: ${JSON.stringify(regPol1BlockedData)}`);
      throw new Error('register_policy=1 block failed');
    }

    // Attempt without invite code -> must succeed
    const pol1GoodUser = `s8_pol1_ok_${Date.now().toString().slice(-5)}`;
    const regPol1OkRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: pol1GoodUser, password: 'Password123!', invite_code: '' })
    });
    const regPol1OkData = await regPol1OkRes.json();
    if (regPol1OkData.code === 0) {
      record('register_policy=1 Allow', 'Station 8 Registration Policy', 'Auth Register Endpoint Gate', 'PASS', 'Successfully registered without invite code under policy 1');
      const dbU = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT id FROM users WHERE username=\\\"${pol1GoodUser}\\\"').fetchone()[0])"`);
      if (dbU.stdout.trim()) createdUserIds.push(parseInt(dbU.stdout.trim(), 10));
    } else {
      record('register_policy=1 Allow', 'Station 8 Registration Policy', 'Auth Register Endpoint Gate', 'FAIL', `Registration failed: ${JSON.stringify(regPol1OkData)}`);
      throw new Error('register_policy=1 allow failed');
    }

    // -------------------------------------------------------------
    // 5. Test Feature: site_info.register_policy = 2 (require invite code)
    // -------------------------------------------------------------
    console.log('\n--- 4. Testing register_policy=2 (Invite Code Required) Downstream Gate ---');
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ value: JSON.stringify({ ...originalSiteInfo, allow_register: true, register_policy: 2 }) })
    });

    // Attempt without invite code -> must be rejected
    const regPol2BlockedRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: `s8_pol2_bad_${Date.now()}`, password: 'Password123!', invite_code: '' })
    });
    const regPol2BlockedData = await regPol2BlockedRes.json();
    if (regPol2BlockedData.code !== 0 && regPol2BlockedData.msg.includes('当前站点仅开放邀请注册，请输入邀请码')) {
      record('register_policy=2 Block', 'Station 8 Registration Policy', 'Auth Register Endpoint Gate', 'PASS', 'Correctly rejected registration without invite code');
    } else {
      record('register_policy=2 Block', 'Station 8 Registration Policy', 'Auth Register Endpoint Gate', 'FAIL', `Unexpected response: ${JSON.stringify(regPol2BlockedData)}`);
      throw new Error('register_policy=2 block failed');
    }

    // Reopen unrestricted registration for downstream affiliate testing
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ value: JSON.stringify({ ...originalSiteInfo, allow_register: true, register_policy: 0 }) })
    });

    // -------------------------------------------------------------
    // 6. Test Feature: invite_config Upstream Setting -> Real Downstream Affiliate Commission Flow
    // -------------------------------------------------------------
    console.log('\n--- 5. Testing invite_config Upstream Setting & Real Downstream Affiliate Purchase Commission ---');
    // Set 25% commission rate, cycle=false, enable=true
    await fetch(`${BASE_URL}/api/v1/admin/kv/invite_config`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        value: JSON.stringify({
          enable: true,
          commission_rate: '0.25',
          cycle: false,
          force_bind_telegram: false
        })
      })
    });

    // Find or ensure a test plan exists
    const plansRes = await (await fetch(`${BASE_URL}/api/v1/user/shop/plan`, { headers: { 'Authorization': authAdmin } })).json();
    let testPlan = plansRes.data?.[0];
    if (!testPlan) {
      throw new Error('No plans found in system for affiliate testing');
    }
    const planPrice = parseFloat(testPlan.price);
    console.log(`Using Plan #${testPlan.id} "${testPlan.name}" (Price: ${planPrice.toFixed(2)} 元) for commission calculation`);

    // Register Inviter
    const inviterName = `s8_inviter_${Date.now().toString().slice(-5)}`;
    const regInviterRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: inviterName, password: 'Password123!', invite_code: '' })
    });
    const regInviterData = await regInviterRes.json();
    if (regInviterData.code !== 0) throw new Error(`Inviter registration failed: ${JSON.stringify(regInviterData)}`);

    const inviterLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: inviterName, password: 'Password123!' })
    })).json();
    const authInviter = inviterLoginRes.data;
    const inviterInfo = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authInviter } })).json()).data;
    const inviterId = inviterInfo.id;
    createdUserIds.push(inviterId);

    // Set custom invite code for Inviter
    const inviterInviteCode = `S8INV_${Date.now().toString().slice(-6)}`;
    await fetch(`${BASE_URL}/api/v1/user/update_column`, {
      method: 'POST',
      headers: { 'Authorization': authInviter, 'Content-Type': 'application/json' },
      body: JSON.stringify({ column: 'invite_code', value: inviterInviteCode })
    });

    // Register Invitee with inviter's code
    const inviteeName = `s8_invitee_${Date.now().toString().slice(-5)}`;
    const regInviteeRes = await fetch(`${BASE_URL}/api/v1/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: inviteeName, password: 'Password123!', invite_code: inviterInviteCode })
    });
    const regInviteeData = await regInviteeRes.json();
    if (regInviteeData.code !== 0) throw new Error(`Invitee registration failed: ${JSON.stringify(regInviteeData)}`);

    const inviteeLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: inviteeName, password: 'Password123!' })
    })).json();
    const authInvitee = inviteeLoginRes.data;
    const inviteeInfo = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authInvitee } })).json()).data;
    const inviteeId = inviteeInfo.id;
    createdUserIds.push(inviteeId);

    // Admin funds Invitee with plan price + 10.00 buffer
    const fundingAmount = (planPrice + 10.00).toFixed(2);
    await fetch(`${BASE_URL}/api/v1/admin/user/${inviteeId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ balance: fundingAmount })
    });

    // Invitee purchases the plan
    const buyRes = await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Authorization': authInvitee, 'Content-Type': 'application/json' },
      body: JSON.stringify({ plan_id: testPlan.id })
    });
    const buyData = await buyRes.json();
    if (buyData.code !== 0) throw new Error(`Invitee purchase failed: ${buyData.msg}`);

    // Verify Inviter's aff_balance calculation: (planPrice * 0.25).toFixed(2)
    const expectedCommission = (planPrice * 0.25).toFixed(2);
    const inviterInfoAfter = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authInviter } })).json()).data;
    console.log(`Inviter aff_balance after purchase: ${inviterInfoAfter.aff_balance} (Expected: ${expectedCommission})`);

    // Verify affiliate_logs in DB
    const dbCheckAffLog = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT type, amount, message FROM affiliate_logs WHERE uid=${inviterId} ORDER BY id DESC LIMIT 1').fetchone())"`);
    console.log('Affiliate Log in DB:', dbCheckAffLog.stdout.trim());

    if (inviterInfoAfter.aff_balance === expectedCommission && dbCheckAffLog.stdout.includes('AffiliateLogType_Commission')) {
      record('Global 25% Affiliate Commission', 'invite_config.commission_rate=0.25', 'Inviter aff_balance & affiliate_logs table', 'PASS', `Downstream purchase credited exactly ${expectedCommission} 元 (25% of ${planPrice.toFixed(2)}) to Inviter aff_balance`);
    } else {
      record('Global 25% Affiliate Commission', 'invite_config.commission_rate=0.25', 'Inviter aff_balance & affiliate_logs table', 'FAIL', `Expected ${expectedCommission}, got aff_balance=${inviterInfoAfter.aff_balance}, DB: ${dbCheckAffLog.stdout}`);
      throw new Error('Downstream affiliate commission calculation failed');
    }

    // -------------------------------------------------------------
    // 7. Test Feature: cycle=false non-recurring commission rule
    // -------------------------------------------------------------
    console.log('\n--- 6. Testing cycle=false Non-Recurring Commission Gate ---');
    // Fund Invitee again and purchase a 2nd time
    await fetch(`${BASE_URL}/api/v1/admin/user/${inviteeId}`, {
      method: 'POST',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ balance: fundingAmount })
    });
    await fetch(`${BASE_URL}/api/v1/user/shop/purchase`, {
      method: 'POST',
      headers: { 'Authorization': authInvitee, 'Content-Type': 'application/json' },
      body: JSON.stringify({ plan_id: testPlan.id })
    });

    const inviterInfoCycleCheck = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authInviter } })).json()).data;
    if (inviterInfoCycleCheck.aff_balance === expectedCommission) {
      record('cycle=false Gate', 'invite_config.cycle=false', 'Inviter aff_balance Non-Repeat', 'PASS', `Non-recurring policy respected: 2nd purchase did not award redundant commission (${inviterInfoCycleCheck.aff_balance} 元 unchanged)`);
    } else {
      record('cycle=false Gate', 'invite_config.cycle=false', 'Inviter aff_balance Non-Repeat', 'FAIL', `Commission unexpectedly increased: ${inviterInfoCycleCheck.aff_balance}`);
      throw new Error('cycle=false gate failed');
    }

    // -------------------------------------------------------------
    // 8. Test Feature: Puppeteer UI Form Verification of /admin/settings
    // -------------------------------------------------------------
    console.log('\n--- 7. Testing Admin Settings Page UI Rendering via Puppeteer ---');
    const browser = await puppeteer.launch({
      headless: 'new',
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });
    const page = await browser.newPage();
    await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
    await page.waitForSelector('input#username', { timeout: 5000 });
    await page.type('input#username', 'admin');
    await page.type('input#password', (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || ""));
    await page.click('button[type="submit"]');
    await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
    await sleep(1000);

    await page.goto(`${BASE_URL}/#/admin/settings`, { waitUntil: 'networkidle2' });
    await sleep(2500);
    const settingsText = await page.evaluate(() => document.body.innerText);
    if (settingsText.includes('站点名称') && settingsText.includes('允许注册') && settingsText.includes('支付设置')) {
      record('Admin Settings UI E2E', 'Web UI (/#/admin/settings)', '4 Configuration Cards & Save Buttons', 'PASS', 'Rendered all setting cards with form inputs');
    } else {
      record('Admin Settings UI E2E', 'Web UI (/#/admin/settings)', '4 Configuration Cards & Save Buttons', 'FAIL', 'Missing expected cards on settings page');
      throw new Error('Settings UI elements check failed');
    }
    await browser.close();

  } finally {
    // -------------------------------------------------------------
    // Cleanup: Restore original site_info and invite_config & delete users
    // -------------------------------------------------------------
    console.log('\n--- Cleaning up Station 8 test artifacts and restoring baselines ---');
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ value: JSON.stringify(originalSiteInfo) })
    });
    await fetch(`${BASE_URL}/api/v1/admin/kv/invite_config`, {
      method: 'PUT',
      headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
      body: JSON.stringify({ value: JSON.stringify(originalInviteConfig) })
    });

    if (createdUserIds.length > 0) {
      await fetch(`${BASE_URL}/api/v1/admin/user`, {
        method: 'DELETE',
        headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
        body: JSON.stringify(createdUserIds)
      });
      console.log(`Deleted ${createdUserIds.length} test users`);
    }
  }

  console.log('\n>>> STATION 8 ALL TESTS PASSED! <<<');
  return { station: 'Station 8: Site Settings', passed: true, results };
}

if (require.main === module) {
  runStation8Test().catch(err => {
    console.error('STATION 8 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation8Test };
