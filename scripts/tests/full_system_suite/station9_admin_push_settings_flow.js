const puppeteer = require('puppeteer-core');
const sleep = ms => new Promise(r => setTimeout(r, ms));
const crypto = require('crypto');
const fs = require('node:fs');
const path = require('node:path');
const { execRemote, BASE_URL, CHROME_PATH, ADMIN_PASSWORD, ARTIFACT_DIR, verifyPage } = require('./linux-fixture.js');


async function runStation9Test() {
  console.log('================================================================');
  console.log('>>> [STATION 9] Push Notifications, Telegram & Alert Lifecycle<<<');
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

  // 2. Test Feature: Telegram Bot Config Upstream Setting & Downstream Binding Challenge
  console.log('\n--- 1. Testing Telegram Bot Config & User Binding Challenge Generation ---');
  const testBotToken = `987654321:AAFnk_${Date.now().toString().slice(-8)}`;
  const testWebhookUrl = BASE_URL + '/api/v1/guest/telegram/webhook';
  const secret = crypto.randomBytes(32).toString('hex');

  await fetch(`${BASE_URL}/api/v1/admin/kv/telegram-bot-config`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({
      value: JSON.stringify({
        enable: true,
        token: testBotToken,
        webhook_url: testWebhookUrl,
        webhook_secret: secret,
        api_base_url: process.env.CONSOLE_TEST_GATEWAY
      })
    })
  });

  // User generates Telegram bind command
  const bindRes = await fetch(`${BASE_URL}/api/v1/user/telegram/bind`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin },
    body: JSON.stringify({})
  });
  const bindData = await bindRes.json();
  if (bindData.code === 0 && bindData.msg.includes('/bind')) {
    record('Telegram Bot Config', 'Station 9 Telegram Form', 'User Telegram Bind Challenge (/user/telegram/bind)', 'PASS', 'Issued a one-time binding challenge');
  } else {
    record('Telegram Bot Config', 'Station 9 Telegram Form', 'User Telegram Bind Challenge (/user/telegram/bind)', 'FAIL', `Failed to issue bind token: ${JSON.stringify(bindData)}`);
    throw new Error('Telegram bind challenge failed');
  }

  const match = bindData.msg.match(/\/bind\s+(\d+)\.([a-f0-9]+)/);
  if (!match) throw new Error('Could not parse bind instruction');
  const uid = match[1];
  const token = match[2];

  // 3. Test Feature: Webhook Callback with HMAC Secret Verification & DB Binding
  console.log('\n--- 2. Testing Webhook Callback Verification & DB Binding ---');
  // 3a. Security check: Invalid secret must be rejected with 403 Forbidden
  const badWebhookRes = await fetch(`${BASE_URL}/api/v1/guest/telegram/webhook`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Telegram-Bot-Api-Secret-Token': 'INVALID_FAKE_SECRET_TOKEN_XYZ'
    },
    body: JSON.stringify({ message: { text: 'malicious payload' } })
  });
  if (badWebhookRes.status === 403) {
    record('Telegram Webhook Auth Gate', 'Forged Webhook Call', 'HMAC Constant-Time Secret Validation', 'PASS', 'Correctly rejected request with fake secret token (HTTP 403 Forbidden)');
  } else {
    record('Telegram Webhook Auth Gate', 'Forged Webhook Call', 'HMAC Constant-Time Secret Validation', 'FAIL', `Expected HTTP 403, got: ${badWebhookRes.status}`);
    throw new Error('Telegram webhook security check failed');
  }

  // 3b. Use the explicitly configured webhook secret.
  const testTgId = 888999111;

  const webhookRes = await fetch(`${BASE_URL}/api/v1/guest/telegram/webhook`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-Telegram-Bot-Api-Secret-Token': secret
    },
    body: JSON.stringify({
      message: {
        from: { id: testTgId, is_bot: false },
        chat: { id: testTgId, type: 'private' },
        text: `/bind ${uid}.${token}`
      }
    })
  });
  const webhookData = await webhookRes.json();
  if (webhookData.ok) {
    record('Telegram Webhook', 'Telegram Platform Webhook Callback', 'DB users.telegram_id Update', 'PASS', `Processed binding command, webhook returned ok=true`);
  } else {
    record('Telegram Webhook', 'Telegram Platform Webhook Callback', 'DB users.telegram_id Update', 'FAIL', `Webhook failed: ${JSON.stringify(webhookData)}`);
    throw new Error('Telegram webhook verification failed');
  }

  // Check in DB
  const dbCheck = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT telegram_id FROM users WHERE id=${uid}').fetchone()[0])"`);
  if (dbCheck.stdout.includes(String(testTgId))) {
    record('Telegram DB Integrity', 'Webhook Binding Processor', 'DB users.telegram_id', 'PASS', `User #${uid} telegram_id updated to ${testTgId}`);
  } else {
    record('Telegram DB Integrity', 'Webhook Binding Processor', 'DB users.telegram_id', 'FAIL', `Expected ${testTgId}, got ${dbCheck.stdout}`);
    throw new Error('DB telegram_id verification failed');
  }

  const deliveryFile = path.join(ARTIFACT_DIR, 'telegram-delivery.jsonl');
  let delivered = false;
  for (let attempt = 0; attempt < 30 && !delivered; attempt++) {
    if (fs.existsSync(deliveryFile)) {
      delivered = fs.readFileSync(deliveryFile, 'utf8').trim().split('\n').some(line => {
        const delivery = JSON.parse(line);
        return delivery.chat_id === testTgId && delivery.text.includes('关联成功');
      });
    }
    if (!delivered) await sleep(100);
  }
  if (!delivered) throw new Error('The Telegram API fixture did not receive the binding confirmation');
  record('Telegram Outbound Delivery', 'Master notification queue', 'Isolated Bot API', 'PASS', 'Binding confirmation received');

  // Unbind
  await fetch(`${BASE_URL}/api/v1/user/telegram/bind?unbind=1`, {
    method: 'POST',
    headers: { 'Authorization': authAdmin },
    body: JSON.stringify({})
  });
  const dbCheckUnbind = await execRemote(`python3 -c "import sqlite3; conn = sqlite3.connect('/opt/hyperrelay/data/data.db'); print(conn.execute('SELECT telegram_id FROM users WHERE id=${uid}').fetchone()[0])"`);
  if (dbCheckUnbind.stdout.trim() === '0') {
    record('Telegram Unbind', 'User Unbind Action', 'DB users.telegram_id Reset', 'PASS', 'User telegram_id reset to 0');
  } else {
    record('Telegram Unbind', 'User Unbind Action', 'DB users.telegram_id Reset', 'FAIL', `Expected 0, got ${dbCheckUnbind.stdout}`);
    throw new Error('Unbind check failed');
  }

  // 4. Test Feature: Offline Alert Config Saving & KV Persistence
  console.log('\n--- 3. Testing Offline Alert Config Persistence ---');
  const alertConfig = {
    enable: true,
    grace_period: 45,
    retention_period: 90
  };
  await fetch(`${BASE_URL}/api/v1/admin/kv/device-offline-notify-config`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ value: JSON.stringify(alertConfig) })
  });

  const readAlertCfg = await (await fetch(`${BASE_URL}/api/v1/admin/kv/device-offline-notify-config`, { headers: { 'Authorization': authAdmin } })).json();
  const parsedAlertCfg = JSON.parse(readAlertCfg.data);
  if (parsedAlertCfg.grace_period === 45 && parsedAlertCfg.retention_period === 90 && parsedAlertCfg.enable === true) {
    record('device-offline-notify-config', 'Station 9 Alert Form', 'Offline Daemon Parameters', 'PASS', 'Persisted grace_period=45s, retention_period=90s, enable=true');
  } else {
    record('device-offline-notify-config', 'Station 9 Alert Form', 'Offline Daemon Parameters', 'FAIL', `Unexpected alert config: ${JSON.stringify(parsedAlertCfg)}`);
    throw new Error('Offline alert config failed');
  }

  // 5. Test Feature: Puppeteer UI Verification of /admin/push_settings
  console.log('\n--- 4. Testing Push Settings UI Rendering via Puppeteer ---');
  const browser = await puppeteer.launch({
    headless: true,
    executablePath: CHROME_PATH,
    args: ['--no-sandbox', '--disable-setuid-sandbox', '--window-size=1600,1000']
  });
  const page = await browser.newPage();
  await page.goto(`${BASE_URL}/console/#/login`, { waitUntil: 'networkidle2' });
  await page.waitForSelector('input[name="username"]', { timeout: 5000 });
  await page.type('input[name="username"]', 'admin');
  await page.type('input[name="password"]', ADMIN_PASSWORD);
  await page.click('button[type="submit"]');
  await page.waitForFunction(() => !!sessionStorage.getItem('hyperrelay.console.session'), { timeout: 10000 });
  await sleep(1000);

  await page.goto(`${BASE_URL}/console/#/admin/push_settings`, { waitUntil: 'networkidle2' });
  await sleep(2500);
  try {
    await verifyPage(page, { headings: ['推送设置', 'Telegram Bot', '节点离线通知'], fields: ['webhook_secret', 'api_base_url'] });
    record('Push Settings UI E2E', '/admin/push_settings', 'Visible controls and data', 'PASS', 'New console verified');
  } finally {
    await browser.close();
  }

  // Cleanup: Reset Telegram bot config to baseline
  await fetch(`${BASE_URL}/api/v1/admin/kv/telegram-bot-config`, {
    method: 'PUT',
    headers: { 'Authorization': authAdmin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ value: JSON.stringify({ enable: false, token: '', webhook_url: '' }) })
  });

  console.log('\n>>> STATION 9 ALL TESTS PASSED! <<<');
  return { station: 'Station 9: Push Settings', passed: true, results };
}

if (require.main === module) {
  runStation9Test().catch(err => {
    console.error('STATION 9 TEST ERROR:', err);
    process.exit(1);
  });
}

module.exports = { runStation9Test };
