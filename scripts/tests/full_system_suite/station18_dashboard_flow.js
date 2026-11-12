const puppeteer = require('puppeteer-core');
const path = require('path');
const CHROME_PATH = 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe';
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote } = require('../../remote.js');

const BASE_URL = 'http://192.168.0.194:18888';
const ARTIFACT_DIR = 'C:\\Users\\jacken\\.gemini\\antigravity\\brain\\7d981e2f-f01e-4dcd-83fb-5004df2ce5d0';

async function runStation18Test() {
  console.log('================================================================');
  console.log('>>> [STATION 18] Dashboard & System Telemetry Audit          <<<');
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

  // 2. Setup Dedicated Test Normal User
  const timeSuffix = Date.now().toString().slice(-6);
  const normalUsername = `s18_user_${timeSuffix}`;
  const testPassword = 'Password123!';

  await fetch(`${BASE_URL}/api/v1/auth/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: normalUsername, password: testPassword })
  });

  const normalLoginRes = await (await fetch(`${BASE_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: normalUsername, password: testPassword })
  })).json();
  const authNormal = normalLoginRes.data;

  const normalProfile = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authNormal } })).json()).data;
  const normalUserId = normalProfile.id;
  console.log(`Setup Test Normal User #${normalUserId} (${normalUsername})`);

  // Backup original site_info and site_notice
  let originalSiteInfo = null;
  let originalSiteNotice = null;

  try {
    const origInfoRes = await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json();
    originalSiteInfo = origInfoRes.data;

    const origNoticeRes = await (await fetch(`${BASE_URL}/api/v1/user/kv/site_notice`, { headers: { 'Authorization': authNormal } })).json();
    originalSiteNotice = origNoticeRes.data;
  } catch (e) {
    console.log('Warning reading original KV:', e.message);
  }

  try {
    // Flow 1: Backend Info Telemetry Integrity
    console.log('\n--- 1. Testing Backend Info Telemetry Integrity ---');
    const sysInfoRes = await (await fetch(`${BASE_URL}/api/v1/system/info`)).json();

    if (
      sysInfoRes.code === 0 &&
      sysInfoRes.data &&
      sysInfoRes.data.version &&
      sysInfoRes.data.name === 'HyperRelay' &&
      sysInfoRes.data.license_expire > 1700000000 &&
      Array.isArray(sysInfoRes.data.enable_functions) &&
      sysInfoRes.data.enable_functions.includes('forward')
    ) {
      record('Backend Info Telemetry', 'GET /api/v1/system/info', 'Version, Name, LicenseExpire, Functions', 'PASS', `Name=${sysInfoRes.data.name}, Version=${sysInfoRes.data.version}, Expire=${sysInfoRes.data.license_expire}`);
    } else {
      record('Backend Info Telemetry', 'GET /api/v1/system/info', 'Version, Name, LicenseExpire, Functions', 'FAIL', `Invalid sysInfo: ${JSON.stringify(sysInfoRes)}`);
    }

    // Flow 2: Guest KV Site Info Endpoint
    console.log('\n--- 2. Testing Guest KV Site Info Endpoint ---');
    const guestSiteInfoRes = await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`);
    const guestSiteInfoData = await guestSiteInfoRes.json();

    const dbSiteInfoSql = `python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); row=c.execute('SELECT value FROM kvs WHERE key=\\'site_info\\'').fetchone(); print(row[0] if row else '')"`;
    const dbSiteInfoStr = (await execRemote(dbSiteInfoSql)).stdout.trim();

    if (guestSiteInfoRes.status === 200 && guestSiteInfoData.code === 0 && (guestSiteInfoData.data === dbSiteInfoStr || dbSiteInfoStr === '')) {
      record('Guest KV Site Info', 'GET /api/v1/guest/kv/site_info', 'Public KV Read & DB Consistency', 'PASS', `Status=200, Data=${guestSiteInfoData.data}`);
    } else {
      record('Guest KV Site Info', 'GET /api/v1/guest/kv/site_info', 'Public KV Read & DB Consistency', 'FAIL', `Status=${guestSiteInfoRes.status}, Data=${JSON.stringify(guestSiteInfoData)}`);
    }

    // Flow 3: Guest KV Access Control Security Gate (Confidentiality Protection)
    console.log('\n--- 3. Testing Guest KV Access Control Security Gate ---');
    const guestPayRes = await fetch(`${BASE_URL}/api/v1/guest/kv/payment_info`);
    const guestInvRes = await fetch(`${BASE_URL}/api/v1/guest/kv/invite_config`);
    const guestNoticeRes = await fetch(`${BASE_URL}/api/v1/guest/kv/site_notice`);

    if (guestPayRes.status === 404 && guestInvRes.status === 404 && guestNoticeRes.status === 404) {
      record('Guest KV Security Gate', 'Attempt read payment/invite/notice via guest KV', 'Blocked with 404 Not Found', 'PASS', `payment=404, invite=404, notice=404`);
    } else {
      record('Guest KV Security Gate', 'Attempt read payment/invite/notice via guest KV', 'Blocked with 404 Not Found', 'FAIL', `payment=${guestPayRes.status}, invite=${guestInvRes.status}, notice=${guestNoticeRes.status}`);
    }

    // Flow 4: User KV Site Notice Access & Privilege Boundary
    console.log('\n--- 4. Testing User KV Site Notice Access & Privilege Boundary ---');
    const userNoticeRes = await fetch(`${BASE_URL}/api/v1/user/kv/site_notice`, {
      headers: { 'Authorization': authNormal }
    });
    const userNoticeData = await userNoticeRes.json();

    const userPayRes = await fetch(`${BASE_URL}/api/v1/user/kv/payment_info`, {
      headers: { 'Authorization': authNormal }
    });

    if (userNoticeRes.status === 200 && userNoticeData.code === 0 && userPayRes.status === 404) {
      record('User KV Boundary Gate', 'Normal user reads site_notice vs payment_info', 'site_notice 200 OK, payment_info 404 Blocked', 'PASS', `noticeStatus=${userNoticeRes.status}, paymentStatus=${userPayRes.status}`);
    } else {
      record('User KV Boundary Gate', 'Normal user reads site_notice vs payment_info', 'site_notice 200 OK, payment_info 404 Blocked', 'FAIL', `noticeStatus=${userNoticeRes.status}, paymentStatus=${userPayRes.status}`);
    }

    // Flow 5: Upstream Site Notice Plain Text Modification & Downstream Live Sync
    console.log('\n--- 5. Testing Plain Text Site Notice Modification & Sync ---');
    const plainNoticeText = `【S18 测试公告】本周日凌晨进行节点例行维护升级 (${timeSuffix})`;
    const updatePlainRes = await (await fetch(`${BASE_URL}/api/v1/admin/kv/site_notice`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ value: plainNoticeText })
    })).json();

    const fetchPlainRes = await (await fetch(`${BASE_URL}/api/v1/user/kv/site_notice`, {
      headers: { 'Authorization': authNormal }
    })).json();

    if (updatePlainRes.code === 0 && fetchPlainRes.code === 0 && fetchPlainRes.data === plainNoticeText) {
      record('Plain Text Notice Live Sync', 'Admin PUT /admin/kv/site_notice (Plain Text)', 'User GET /user/kv/site_notice', 'PASS', `Updated and verified notice: "${fetchPlainRes.data}"`);
    } else {
      record('Plain Text Notice Live Sync', 'Admin PUT /admin/kv/site_notice (Plain Text)', 'User GET /user/kv/site_notice', 'FAIL', `updateRes=${JSON.stringify(updatePlainRes)}, fetchRes=${JSON.stringify(fetchPlainRes)}`);
    }

    // Flow 6: Upstream Site Notice Rich HTML Modification & Downstream Branching
    console.log('\n--- 6. Testing Rich HTML Site Notice Modification & Branching ---');
    const htmlNoticeText = `<div class="s18-rich-box" style="color: #52c41a; font-weight: bold;"><h3>📢 重要版本升级公告 (${timeSuffix})</h3><p>欢迎体验全新跨节点 QUIC 隧道功能！</p></div>`;
    const updateHtmlRes = await (await fetch(`${BASE_URL}/api/v1/admin/kv/site_notice`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ value: htmlNoticeText })
    })).json();

    const fetchHtmlRes = await (await fetch(`${BASE_URL}/api/v1/user/kv/site_notice`, {
      headers: { 'Authorization': authNormal }
    })).json();

    const startsWithTag = fetchHtmlRes.data && fetchHtmlRes.data.trim().startsWith('<');

    if (updateHtmlRes.code === 0 && fetchHtmlRes.code === 0 && startsWithTag) {
      record('Rich HTML Notice Live Sync', 'Admin PUT /admin/kv/site_notice (HTML markup)', 'HTML startsWith("<") triggers dangerouslySetInnerHTML', 'PASS', `Notice starts with "<": "${fetchHtmlRes.data.slice(0, 30)}..."`);
    } else {
      record('Rich HTML Notice Live Sync', 'Admin PUT /admin/kv/site_notice (HTML markup)', 'HTML startsWith("<") triggers dangerouslySetInnerHTML', 'FAIL', `startsWithTag=${startsWithTag}, data=${fetchHtmlRes.data}`);
    }

    // Flow 7: Upstream Site Title & Policy Modification & Downstream Sync
    console.log('\n--- 7. Testing Site Info Title Modification & Sync ---');
    const newSiteTitle = `HyperRelay S18 Portal ${timeSuffix}`;
    const testSiteInfo = {
      title: newSiteTitle,
      description: 'S18 Comprehensive Audit Description',
      allow_register: true,
      allow_single_tunnel: true,
      allow_looking_glass: true
    };

    const updateSiteInfoRes = await (await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ value: JSON.stringify(testSiteInfo) })
    })).json();

    const querySiteInfoRes = await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json();
    const parsedSiteInfo = JSON.parse(querySiteInfoRes.data);

    if (updateSiteInfoRes.code === 0 && parsedSiteInfo.title === newSiteTitle) {
      record('Site Info Title Live Sync', 'Admin PUT /admin/kv/site_info', 'Guest/User GET /guest/kv/site_info parsed title', 'PASS', `title="${parsedSiteInfo.title}" matches expected`);
    } else {
      record('Site Info Title Live Sync', 'Admin PUT /admin/kv/site_info', 'Guest/User GET /guest/kv/site_info parsed title', 'FAIL', `parsedTitle=${parsedSiteInfo?.title}, expected=${newSiteTitle}`);
    }

    // Flow 8: Looking Glass Feature Toggle Upstream/Downstream Dynamic Visibility
    console.log('\n--- 8. Testing Looking Glass Policy Toggle ---');
    // Toggle OFF
    testSiteInfo.allow_looking_glass = false;
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ value: JSON.stringify(testSiteInfo) })
    });
    const infoOff = JSON.parse((await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json()).data);

    // Toggle ON
    testSiteInfo.allow_looking_glass = true;
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ value: JSON.stringify(testSiteInfo) })
    });
    const infoOn = JSON.parse((await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json()).data);

    if (infoOff.allow_looking_glass === false && infoOn.allow_looking_glass === true) {
      record('Looking Glass Policy Toggle', 'Toggle allow_looking_glass false -> true', 'Downstream site_info reflects state', 'PASS', `Toggled false -> true successfully`);
    } else {
      record('Looking Glass Policy Toggle', 'Toggle allow_looking_glass false -> true', 'Downstream site_info reflects state', 'FAIL', `infoOff=${infoOff.allow_looking_glass}, infoOn=${infoOn.allow_looking_glass}`);
    }

    // Flow 9: Single Tunnel Mode Policy Toggle
    console.log('\n--- 9. Testing Single Tunnel Policy Toggle ---');
    testSiteInfo.allow_single_tunnel = false;
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ value: JSON.stringify(testSiteInfo) })
    });
    const tunnelOff = JSON.parse((await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json()).data);

    testSiteInfo.allow_single_tunnel = true;
    await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
      body: JSON.stringify({ value: JSON.stringify(testSiteInfo) })
    });
    const tunnelOn = JSON.parse((await (await fetch(`${BASE_URL}/api/v1/guest/kv/site_info`)).json()).data);

    if (tunnelOff.allow_single_tunnel === false && tunnelOn.allow_single_tunnel === true) {
      record('Single Tunnel Policy Toggle', 'Toggle allow_single_tunnel false -> true', 'Downstream site_info reflects state', 'PASS', `Toggled false -> true successfully`);
    } else {
      record('Single Tunnel Policy Toggle', 'Toggle allow_single_tunnel false -> true', 'Downstream site_info reflects state', 'FAIL', `tunnelOff=${tunnelOff.allow_single_tunnel}, tunnelOn=${tunnelOn.allow_single_tunnel}`);
    }

    // Flow 10: System Distributed Queue Telemetry
    console.log('\n--- 10. Testing System Distributed Queue Telemetry ---');
    const queueInfoRes = await (await fetch(`${BASE_URL}/api/v1/system/info/queue`)).json();

    if (queueInfoRes.code === 0 && queueInfoRes.data) {
      record('Queue Telemetry', 'GET /api/v1/system/info/queue', 'Queue metrics or disabled status', 'PASS', `Queue response: ${JSON.stringify(queueInfoRes.data)}`);
    } else {
      record('Queue Telemetry', 'GET /api/v1/system/info/queue', 'Queue metrics or disabled status', 'FAIL', `Unexpected queueInfo: ${JSON.stringify(queueInfoRes)}`);
    }

    // Flow 11: System Node Live Status Telemetry
    console.log('\n--- 11. Testing System Node Live Status Telemetry ---');
    const nodeStatusRes = await (await fetch(`${BASE_URL}/api/v1/system/node/status`)).json();

    if (nodeStatusRes.code === 0 && Array.isArray(nodeStatusRes.data)) {
      record('Node Status Telemetry', 'GET /api/v1/system/node/status', 'Node metrics & telemetry array', 'PASS', `Returned ${nodeStatusRes.data.length} node status entries`);
    } else {
      record('Node Status Telemetry', 'GET /api/v1/system/node/status', 'Node metrics & telemetry array', 'FAIL', `Unexpected nodeStatus: ${JSON.stringify(nodeStatusRes)}`);
    }

    // Flow 12: Role-Based Dashboard Privilege Separation
    console.log('\n--- 12. Testing Role-Based Dashboard Privilege Separation ---');
    const normalUserCheck = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authNormal } })).json()).data;
    const adminUserCheck = (await (await fetch(`${BASE_URL}/api/v1/user/info`, { headers: { 'Authorization': authAdmin } })).json()).data;

    if (normalUserCheck.admin === false && adminUserCheck.admin === true) {
      record('Role Dashboard Separation', 'Check admin boolean on user profiles', 'Drives conditional admin block r() in component us', 'PASS', `normalUser.admin=${normalUserCheck.admin}, adminUser.admin=${adminUserCheck.admin}`);
    } else {
      record('Role Dashboard Separation', 'Check admin boolean on user profiles', 'Drives conditional admin block r() in component us', 'FAIL', `normalUser.admin=${normalUserCheck.admin}, adminUser.admin=${adminUserCheck.admin}`);
    }

    // Flow 13: Puppeteer UI E2E Validation - Normal User Dashboard
    console.log('\n--- 13. Testing Puppeteer UI E2E - Normal User Dashboard ---');
    let normalUiPassed = false;
    let normalUiDetails = '';
    const browser = await puppeteer.launch({
      headless: 'new',
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });

    try {
      const page = await browser.newPage();
      await page.setViewport({ width: 1600, height: 1000 });

      // Login as normal user
      await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
      await page.waitForSelector('input#username');
      await page.type('input#username', normalUsername);
      await page.type('input#password', testPassword);
      await page.click('button[type="submit"]');
      await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
      await sleep(1000);

      // Go to Dashboard
      await page.goto(`${BASE_URL}/#/`, { waitUntil: 'networkidle2' });
      await sleep(1500);

      const pageState = await page.evaluate(() => {
        const bodyText = document.body.innerText;
        const menuItems = Array.from(document.querySelectorAll('.ant-menu-item, .ant-menu-submenu-title')).map(el => el.innerText.trim());
        const hasLicense = bodyText.includes('面板授权到期时间');
        const hasDocsLink = bodyText.includes('官方文档');
        const hasWelcome = bodyText.includes('欢迎使用');
        const hasVersion = bodyText.includes('hyperrelay 面板版本: 20261022-open');
        const hasNotice = bodyText.includes('重要版本升级公告');
        const hasAdminMenu = menuItems.some(m => m.includes('管理'));
        return { hasLicense, hasDocsLink, hasWelcome, hasVersion, hasNotice, hasAdminMenu, menuItems };
      });

      if (pageState.hasWelcome && pageState.hasVersion && pageState.hasNotice && !pageState.hasLicense && !pageState.hasDocsLink && !pageState.hasAdminMenu) {
        normalUiPassed = true;
        normalUiDetails = `Normal user dashboard verified: Welcome, Version, HTML Notice present; License, Docs Link & Admin Menu correctly hidden`;
      } else {
        normalUiDetails = `Verification failed: welcome=${pageState.hasWelcome}, version=${pageState.hasVersion}, notice=${pageState.hasNotice}, licenseHidden=${!pageState.hasLicense}, adminMenuHidden=${!pageState.hasAdminMenu}`;
      }
    } catch (e) {
      normalUiDetails = `UI Error: ${e.message}`;
    } finally {
      await browser.close();
    }

    if (normalUiPassed) {
      record('Puppeteer UI Normal User Dashboard', 'Load /#/ in Chrome as normal user', 'Standard dashboard elements rendered, admin features hidden', 'PASS', normalUiDetails);
    } else {
      record('Puppeteer UI Normal User Dashboard', 'Load /#/ in Chrome as normal user', 'Standard dashboard elements rendered, admin features hidden', 'FAIL', normalUiDetails);
    }

    // Flow 14: Puppeteer UI E2E Validation - Administrator Dashboard
    console.log('\n--- 14. Testing Puppeteer UI E2E - Administrator Dashboard ---');
    let adminUiPassed = false;
    let adminUiDetails = '';
    const adminBrowser = await puppeteer.launch({
      headless: 'new',
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });

    try {
      const page = await adminBrowser.newPage();
      await page.setViewport({ width: 1600, height: 1000 });

      // Login as admin
      await page.goto(`${BASE_URL}/#/login`, { waitUntil: 'networkidle2' });
      await page.waitForSelector('input#username');
      await page.type('input#username', 'admin');
      await page.type('input#password', (process.env.NYANPASS_REVIEW_ADMIN_PASSWORD || ""));
      await page.click('button[type="submit"]');
      await page.waitForFunction(() => !!localStorage.getItem('Authorization'), { timeout: 10000 });
      await sleep(1000);

      // Go to Dashboard
      await page.goto(`${BASE_URL}/#/`, { waitUntil: 'networkidle2' });
      await sleep(1500);

      const pageState = await page.evaluate(() => {
        const bodyText = document.body.innerText;
        const menuItems = Array.from(document.querySelectorAll('.ant-menu-item, .ant-menu-submenu-title')).map(el => el.innerText.trim());
        const hasLicense = bodyText.includes('面板授权到期时间');
        const hasDocsLink = bodyText.includes('官方文档');
        const hasWelcome = bodyText.includes('欢迎使用');
        const hasVersion = bodyText.includes('hyperrelay 面板版本: 20261022-open');
        const hasNotice = bodyText.includes('重要版本升级公告');
        const hasAdminMenu = menuItems.some(m => m.includes('管理'));
        const collapseTitles = Array.from(document.querySelectorAll('.ant-collapse-header')).map(el => el.innerText.trim());
        return { hasLicense, hasDocsLink, hasWelcome, hasVersion, hasNotice, hasAdminMenu, collapseTitles };
      });

      if (pageState.hasWelcome && pageState.hasVersion && pageState.hasLicense && pageState.hasDocsLink && pageState.hasAdminMenu && pageState.collapseTitles.some(t => t.includes('站点信息'))) {
        adminUiPassed = true;
        adminUiDetails = `Admin dashboard verified: License expire visible, Docs link present, Admin Menu present, Collapses present`;
      } else {
        adminUiDetails = `Admin check failed: welcome=${pageState.hasWelcome}, license=${pageState.hasLicense}, docs=${pageState.hasDocsLink}, adminMenu=${pageState.hasAdminMenu}, collapses=[${pageState.collapseTitles.join(', ')}]`;
      }
    } catch (e) {
      adminUiDetails = `UI Error: ${e.message}`;
    } finally {
      await adminBrowser.close();
    }

    if (adminUiPassed) {
      record('Puppeteer UI Administrator Dashboard', 'Load /#/ in Chrome as admin user', 'Full admin telemetry, license expire, docs link & admin navigation', 'PASS', adminUiDetails);
    } else {
      record('Puppeteer UI Administrator Dashboard', 'Load /#/ in Chrome as admin user', 'Full admin telemetry, license expire, docs link & admin navigation', 'FAIL', adminUiDetails);
    }

  } finally {
    // Teardown / Cleanup: restore original site_info and site_notice
    console.log('\n--- Restoring environment and cleaning up temporary test resources ---');
    if (originalSiteInfo) {
      await fetch(`${BASE_URL}/api/v1/admin/kv/site_info`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
        body: JSON.stringify({ value: originalSiteInfo })
      });
      console.log('Restored original site_info');
    }

    if (originalSiteNotice) {
      await fetch(`${BASE_URL}/api/v1/admin/kv/site_notice`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json', 'Authorization': authAdmin },
        body: JSON.stringify({ value: originalSiteNotice })
      });
      console.log('Restored original site_notice');
    }

    if (normalUserId) {
      await execRemote(`python3 -c "import sqlite3; c=sqlite3.connect('/opt/hyperrelay/data/data.db'); c.execute('DELETE FROM users WHERE id=${normalUserId}'); c.commit(); print('Cleaned up user ${normalUserId}')"`);
    }
    console.log('Cleanup completed.');
  }

  const passed = results.filter(r => r.status === 'PASS').length;
  const failed = results.filter(r => r.status === 'FAIL').length;
  console.log(`\n================================================================`);
  console.log(`>>> STATION 18 AUDIT COMPLETE: ${passed} PASSED, ${failed} FAILED (${results.length} TOTAL)`);
  console.log(`================================================================`);

  return { passed, failed, total: results.length, results };
}

if (require.main === module) {
  runStation18Test().catch(console.error);
}

module.exports = { runStation18Test };
