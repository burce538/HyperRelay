const puppeteer = require('puppeteer-core');
const path = require('path');
const sleep = ms => new Promise(r => setTimeout(r, ms));
const { execRemote, BASE_URL, CHROME_PATH, ADMIN_PASSWORD, verifyPage } = require('./linux-fixture.js');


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
    body: JSON.stringify({ username: 'admin', password: ADMIN_PASSWORD })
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
    const queuePath = `${BASE_URL}/api/v1/system/info/queue`;
    const queueInfoRes = await (await fetch(queuePath, { headers: { Authorization: authAdmin } })).json();
    const queueGuest = await (await fetch(queuePath)).json();
    const queueNormal = await (await fetch(queuePath, { headers: { Authorization: authNormal } })).json();

    if (queueInfoRes.code === 0 && queueInfoRes.data?.disabled === false && queueInfoRes.data.traffic >= 0 &&
        queueInfoRes.data.forward_status >= 0 && queueGuest.code === 401 && queueNormal.code === 403) {
      record('Queue Telemetry', 'GET /api/v1/system/info/queue', 'Queue metrics or disabled status', 'PASS', `Queue response: ${JSON.stringify(queueInfoRes.data)}`);
    } else {
      record('Queue Telemetry', 'GET /api/v1/system/info/queue', 'Queue metrics or disabled status', 'FAIL', `Unexpected queueInfo: ${JSON.stringify(queueInfoRes)}`);
    }

    // Flow 11: System Node Live Status Telemetry
    console.log('\n--- 11. Testing System Node Live Status Telemetry ---');
    const nodePath = `${BASE_URL}/api/v1/system/node/status`;
    let nodeStatusRes;
    let online;
    for (let attempt = 0; attempt < 60; attempt++) {
      nodeStatusRes = await (await fetch(nodePath, { headers: { Authorization: authAdmin } })).json();
      online = nodeStatusRes.data?.find(node => node.online && node.servers?.some(server =>
        server.last_seen > 0 && server.system_info?.version && Number.isFinite(server.system_state?.cpu)));
      if (online) break;
      await sleep(250);
    }
    const statusGuest = await (await fetch(nodePath)).json();
    const publicNodes = await (await fetch(nodePath, { headers: { Authorization: authNormal } })).json();
    const publicNode = publicNodes.data?.find(node => node.id === online?.id);

    if (nodeStatusRes.code === 0 && online && statusGuest.code === 401 && publicNode?.online === true &&
        publicNode.servers?.every(server => !('system_state' in server) && !('ip4' in server))) {
      record('Node Status Telemetry', 'Running Linux Node and authenticated status API', 'Online telemetry and role-scoped fields', 'PASS', 'Live node metrics verified for administrator and redacted for user');
    } else {
      record('Node Status Telemetry', 'Running Linux Node and authenticated status API', 'Online telemetry and role-scoped fields', 'FAIL', 'Missing online metrics or incorrect role visibility');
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
      headless: true,
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });

    try {
      const page = await browser.newPage();
      await page.setViewport({ width: 1600, height: 1000 });

      // Login as normal user
      await page.goto(`${BASE_URL}/console/#/login`, { waitUntil: 'networkidle2' });
      await page.waitForSelector('input[name="username"]');
      await page.type('input[name="username"]', normalUsername);
      await page.type('input[name="password"]', testPassword);
      await page.click('button[type="submit"]');
      await page.waitForFunction(() => !!sessionStorage.getItem('hyperrelay.console.session'), { timeout: 10000 });
      await sleep(1000);

      // Go to Dashboard
      await page.goto(`${BASE_URL}/console/#/`, { waitUntil: 'networkidle2' });
      await sleep(1500);

      await page.locator('main details.site-details:last-of-type > summary').click();
      await verifyPage(page, { headings: ['概览', '站点公告'], text: ['欢迎', 'Master 版本', '重要版本升级公告'] });
      const noAdminNav = await page.$('#console-nav a[href^="#/admin/"]') === null;
      await page.goto(`${BASE_URL}/console/#/admin/main`);
      await verifyPage(page, { headings: ['访问受限'] });
      normalUiPassed = noAdminNav;
      normalUiDetails = 'Notice and version present; administration hidden and direct navigation refused';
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
      headless: true,
      executablePath: CHROME_PATH,
      args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
    });

    try {
      const page = await adminBrowser.newPage();
      await page.setViewport({ width: 1600, height: 1000 });

      // Login as admin
      await page.goto(`${BASE_URL}/console/#/login`, { waitUntil: 'networkidle2' });
      await page.waitForSelector('input[name="username"]');
      await page.type('input[name="username"]', 'admin');
      await page.type('input[name="password"]', ADMIN_PASSWORD);
      await page.click('button[type="submit"]');
      await page.waitForFunction(() => !!sessionStorage.getItem('hyperrelay.console.session'), { timeout: 10000 });
      await sleep(1000);

      // Go to Dashboard
      await page.goto(`${BASE_URL}/console/#/`, { waitUntil: 'networkidle2' });
      await sleep(1500);

      await page.locator('main details.site-details:last-of-type > summary').click();
      await verifyPage(page, { headings: ['概览', '站点公告'], text: ['欢迎', 'Master 版本'] });
      await page.click('#console-nav a[href="#/admin/main"]');
      await verifyPage(page, {
        headings: ['管理概览', '任务队列'], text: ['用户总数', '节点总数', 'Master'],
      });
      for (const view of ['/nodes', '/nodes/compact']) {
        await page.goto(`${BASE_URL}/console/#${view}`);
        await verifyPage(page, { headings: ['节点探针'], text: ['实时更新已连接'] });
        await page.waitForFunction(name => [...document.querySelectorAll('main tbody tr')]
          .some(row => row.innerText.includes(name) && row.innerText.includes('在线')),
        { timeout: 10000 }, online?.name);
      }
      adminUiPassed = true;
      adminUiDetails = 'Admin metadata, queue telemetry and the online Linux node appeared in both probe views';
    } catch (e) {
      adminUiDetails = `UI Error: ${e.message}`;
    } finally {
      await adminBrowser.close();
    }

    if (adminUiPassed) {
      record('Puppeteer UI Administrator Dashboard', 'Load /#/ in Chrome as admin user', 'Admin-only system metadata, queue telemetry and navigation', 'PASS', adminUiDetails);
    } else {
      record('Puppeteer UI Administrator Dashboard', 'Load /#/ in Chrome as admin user', 'Admin-only system metadata, queue telemetry and navigation', 'FAIL', adminUiDetails);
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
