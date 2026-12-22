import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHmac, createHash, generateKeyPairSync, randomBytes } from 'node:crypto'
import fs from 'node:fs'
import http from 'node:http'
import https from 'node:https'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import puppeteer from 'puppeteer-core'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, '..', '..')

function findChromium() {
  const candidates = [
    process.env.CONSOLE_TEST_CHROMIUM,
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/usr/bin/google-chrome',
    'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe',
    'C:\\Program Files (x86)\\Google\\Chrome\\Application\\chrome.exe',
  ].filter(Boolean)
  for (const candidate of candidates) {
    if (fs.existsSync(candidate)) return candidate
  }
  throw new Error('Chromium/Chrome executable not found; set CONSOLE_TEST_CHROMIUM')
}

async function freePort() {
  return await new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.unref()
    srv.on('error', reject)
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address()
      const port = typeof addr === 'object' && addr ? addr.port : 0
      srv.close(() => resolve(port))
    })
  })
}

async function waitForHealth(base, proc) {
  const deadline = Date.now() + 25000
  while (Date.now() < deadline) {
    if (proc && proc.exitCode !== null) {
      throw new Error(`ephemeral master exited early with code ${proc.exitCode}`)
    }
    try {
      const res = await fetch(base + '/api/v1/system/info')
      if (res.ok) return
    } catch { /* wait */ }
    await new Promise(r => setTimeout(r, 200))
  }
  throw new Error(`timed out waiting for ${base}/api/v1/system/info`)
}

async function setupEnvironment() {
  if (process.env.CONSOLE_TEST_BASE) {
    const server = new URL(process.env.CONSOLE_TEST_BASE)
    assert.equal(server.hostname, '127.0.0.1', 'Use an isolated Master on loopback')
    const password = process.env.CONSOLE_TEST_PASSWORD
    assert.ok(password, 'CONSOLE_TEST_PASSWORD is required when CONSOLE_TEST_BASE is set')
    return {
      base: server.origin,
      adminUser: process.env.CONSOLE_TEST_ADMIN || 'console-admin',
      adminPass: password,
      nodeBin: null,
      cleanup: async () => {},
    }
  }

  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'hr-manual-parity-'))
  const ext = process.platform === 'win32' ? '.exe' : ''
  const buildDir = process.env.CONSOLE_TEST_BUILD_DIR ? path.resolve(process.env.CONSOLE_TEST_BUILD_DIR) : ''
  let masterBin = path.join(tmp, 'master' + ext)
  let nodeBin = path.join(tmp, 'node' + ext)
  const htmlDir = path.join(tmp, 'public')
  if (buildDir) {
    masterBin = path.join(buildDir, 'master' + ext)
    nodeBin = path.join(buildDir, 'node' + ext)
    fs.cpSync(path.join(buildDir, 'public'), htmlDir, { recursive: true })
  } else {
    execFileSync('go', ['build', '-o', masterBin, './cmd/master'], { cwd: repoRoot, stdio: 'pipe' })
    execFileSync('go', ['build', '-o', nodeBin, './cmd/node'], { cwd: repoRoot, stdio: 'pipe' })
    fs.cpSync(path.join(repoRoot, 'public'), htmlDir, { recursive: true })
  }
  const docsSite = path.join(repoRoot, 'docs', 'manual', 'site')
  if (!fs.existsSync(path.join(htmlDir, 'docs', 'index.html')) && fs.existsSync(docsSite)) {
    fs.cpSync(docsSite, path.join(htmlDir, 'docs'), { recursive: true })
  }

  const port = await freePort()
  const dbPath = path.join(tmp, 'data.db').replace(/\\/g, '/')
  const cfgPath = path.join(tmp, 'config.yml')
  const adminUser = 'admin'
  const adminPass = 'Ad-' + randomBytes(8).toString('hex')
  fs.writeFileSync(cfgPath, [
    `listen: "127.0.0.1:${port}"`,
    `database-path: "sqlite3://${dbPath}"`,
    `html-path: "${htmlDir.replace(/\\/g, '/')}"`,
    'disable-queue: true',
    'diagnostics: true',
    'default-rate-limit: 1000',
    'user-rate-limit: 1000',
    'trusted-proxies:',
    '  - "127.0.0.1"',
  ].join('\n'))

  const logs = []
  const masterProc = spawn(masterBin, ['--config', cfgPath, '--admin-pass', adminPass], {
    cwd: tmp,
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  masterProc.stdout.on('data', d => logs.push(d.toString()))
  masterProc.stderr.on('data', d => logs.push(d.toString()))

  const base = `http://127.0.0.1:${port}`
  try {
    await waitForHealth(base, masterProc)
  } catch (err) {
    masterProc.kill()
    throw new Error(`${err.message}\n${logs.join('')}`)
  }

  return {
    base,
    adminUser,
    adminPass,
    nodeBin,
    tmp,
    cleanup: async () => {
      if (masterProc.exitCode === null) masterProc.kill('SIGTERM')
      await new Promise(r => setTimeout(r, 300))
      if (masterProc.exitCode === null) masterProc.kill('SIGKILL')
      try { fs.rmSync(tmp, { recursive: true, force: true }) } catch { /* best effort */ }
    },
  }
}

const env = await setupEnvironment()
const base = env.base
const consoleURL = base + '/console/'
const executablePath = findChromium()
const childrenToKill = []

async function api(pathSuffix, method = 'GET', body, token) {
  const res = await fetch(base + '/api/v1' + pathSuffix, {
    method,
    body: body === undefined ? undefined : JSON.stringify(body),
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: 'Bearer ' + token } : {}),
    },
  })
  const text = await res.text()
  let parsed = null
  try { parsed = JSON.parse(text) } catch { /* non-json */ }
  return { status: res.status, body: parsed, raw: text }
}

async function ok(pathSuffix, method = 'GET', body, token) {
  const { status, body: res, raw } = await api(pathSuffix, method, body, token)
  assert.equal(status, 200, `${pathSuffix} HTTP ${status}: ${raw}`)
  assert.equal(res?.code, 0, `${pathSuffix} error code ${res?.code}: ${res?.msg}`)
  return res.data
}

async function visibleText(page, text, within = 'body') {
  await page.waitForFunction(
    (expected, selector) => document.querySelector(selector)?.innerText.includes(expected),
    {}, text, within,
  )
}

async function selectInLabel(page, labelText, value, scope = 'dialog[open]') {
  const handle = await page.waitForFunction((lbl, sc) => {
    const label = [...document.querySelectorAll(sc + ' label')].find(l => l.innerText.includes(lbl))
    return label ? label.querySelector('select') : null
  }, {}, labelText, scope)
  await handle.asElement().select(String(value))
}

async function clickRowAction(page, rowText, actionLabel) {
  await visibleText(page, rowText, 'tbody')
  await page.evaluate((text, lbl) => {
    const row = [...document.querySelectorAll('tbody tr')].find(tr => tr.innerText.includes(text))
    row.querySelector(`button[aria-label="${lbl}"]`).click()
  }, rowText, actionLabel)
}

async function button(page, label, scope = 'body') {
  await page.waitForFunction((lbl, sel) => [...document.querySelectorAll(sel + ' button, ' + sel + ' a.button')].some(el =>
    !el.disabled && (el.textContent.trim() === lbl || el.getAttribute('aria-label') === lbl)
    && (!el.closest('dialog') || el.closest('dialog').open)), {}, label, scope)
  await page.evaluate((lbl, sel) => {
    const el = [...document.querySelectorAll(sel + ' button, ' + sel + ' a.button')].find(el =>
      !el.disabled && (el.textContent.trim() === lbl || el.getAttribute('aria-label') === lbl)
      && (!el.closest('dialog') || el.closest('dialog').open))
    el.click()
  }, label, scope)
}

async function goto(page, route, title) {
  await page.goto(consoleURL + '#' + route)
  await visibleText(page, title, 'main')
}

async function setInput(page, selector, value) {
  await page.$eval(selector, (el, val) => {
    const setter = Object.getOwnPropertyDescriptor(
      el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype,
      'value',
    ).set
    setter.call(el, val)
    el.dispatchEvent(new Event('input', { bubbles: true }))
    el.dispatchEvent(new Event('change', { bubbles: true }))
  }, String(value))
}

let browser
try {
  const adminToken = await ok('/auth/login', 'POST', { username: env.adminUser, password: env.adminPass })

  // Enable registration and clear notice first
  await ok('/admin/kv/site_info', 'PUT', {
    title: 'HyperRelay E2E',
    allow_register: true,
    allow_single_tunnel: true,
    allow_looking_glass: true,
    register_policy: 0,
    register_captcha_policy: 0,
    diagnose_hide_ip: 1,
    theme_policy: 0,
    transparent_theme_bg_desktop: '',
    transparent_theme_bg_mobile: '',
  }, adminToken)

  browser = await puppeteer.launch({
    executablePath,
    args: [
      ...(process.getuid?.() === 0 || process.platform === 'linux' ? ['--no-sandbox', '--disable-dev-shm-usage'] : []),
    ],
  })

  const pageErrors = []
  const adminCtx = await browser.createBrowserContext()
  const userCtx = await browser.createBrowserContext()
  const adminPage = await adminCtx.newPage()
  const userPage = await userCtx.newPage()
  for (const p of [adminPage, userPage]) {
    p.setDefaultTimeout(15000)
    p.on('pageerror', err => pageErrors.push(err.message))
    await p.setViewport({ width: 1366, height: 900 })
  }

  // Spy navigator.credentials.store on userPage to verify PasswordCredential integration (commit d612232)
  await userPage.evaluateOnNewDocument(() => {
    window.__credCalls = []
    window.PasswordCredential = window.PasswordCredential || function PasswordCredential(init) {
      this.id = init.id
      this.password = init.password
      this.name = init.name
    }
    const creds = navigator.credentials || {}
    Object.defineProperty(navigator, 'credentials', {
      configurable: true,
      value: {
        get: creds.get ? creds.get.bind(creds) : async () => null,
        store: async cred => {
          window.__credCalls.push({ id: cred?.id, password: cred?.password })
        },
      },
    })
  })

  // ---------------------------------------------------------------------------
  // 1. Online Help Center (/docs/) Routing, Subpages & Images
  // ---------------------------------------------------------------------------
  const docsSiteExists = fs.existsSync(path.join(repoRoot, 'docs', 'manual', 'site', 'index.html'))
  if (docsSiteExists) {
    const resRedir = await fetch(base + '/docs', { redirect: 'manual' })
    assert.ok([301, 308].includes(resRedir.status), `GET /docs expected redirect, got ${resRedir.status}`)
    await userPage.goto(base + '/docs/')
    await visibleText(userPage, 'HyperRelay')
    await userPage.goto(base + '/docs/user/')
    await visibleText(userPage, '用户')
    await userPage.goto(base + '/docs/admin/')
    await visibleText(userPage, '管理')
    console.log('[PASS] 1. /docs/ online manual routes & sub-sites verified')
  }

  // ---------------------------------------------------------------------------
  // 2. Register, Invite Prefill, Eye Toggle, PasswordCredential, 72B/Spaces Password
  // ---------------------------------------------------------------------------
  const fix = 'mp-' + randomBytes(3).toString('hex')
  const regUser = fix + '-u1'
  const regPass = '  Pass ' + randomBytes(6).toString('hex') + '  ' // preserves leading/trailing spaces!

  // Invite prefill on #/register/<invite_code>
  await userPage.goto(consoleURL + '#/register/TESTINVITE88')
  await userPage.waitForSelector('input[name="username"][autocomplete="username"]')
  const prefilled = await userPage.$eval('input[name="invite_code"]', el => el.value)
  assert.equal(prefilled, 'TESTINVITE88', 'Expected #/register/<code > to prefill invite_code')

  // Password eye toggle on #/register
  const typeBefore = await userPage.$eval('input[name="password"]', el => el.type)
  assert.equal(typeBefore, 'password')
  await button(userPage, '显示密码')
  assert.equal(await userPage.$eval('input[name="password"]', el => el.type), 'text')
  await button(userPage, '隐藏密码')
  assert.equal(await userPage.$eval('input[name="password"]', el => el.type), 'password')

  // 73-byte password rejection via API & clean registration via UI (validating PasswordCredential spy)
  const bad73 = await api('/auth/register', 'POST', { username: fix + '-73b', password: 'a'.repeat(73) })
  assert.notEqual(bad73.body?.code, 0, '73-byte password must be rejected by bcrypt limit')

  await setInput(userPage, 'input[name="username"]', regUser)
  await setInput(userPage, 'input[name="password"]', regPass)
  await setInput(userPage, 'input[name="confirmation"]', regPass)
  await setInput(userPage, 'input[name="invite_code"]', '')
  await button(userPage, '注册')
  await visibleText(userPage, '概览', 'main')

  const regCreds = await userPage.evaluate(() => window.__credCalls)
  assert.ok(regCreds.some(c => c.id === regUser && c.password === regPass), 'Register must invoke PasswordCredential store')

  // Logout & verify login form autocomplete + eye toggle + PasswordCredential
  await button(userPage, '退出登录')
  await userPage.waitForSelector('input[name="username"][autocomplete="username"]')
  assert.equal(await userPage.$eval('input[name="password"]', el => el.type), 'password')
  await button(userPage, '显示密码')
  assert.equal(await userPage.$eval('input[name="password"]', el => el.type), 'text')
  await userPage.evaluate(() => { window.__credCalls = [] })
  await setInput(userPage, 'input[name="username"]', regUser)
  await setInput(userPage, 'input[name="password"]', regPass)
  await button(userPage, '登录')
  await visibleText(userPage, '概览', 'main')
  const loginCreds = await userPage.evaluate(() => window.__credCalls)
  assert.ok(loginCreds.some(c => c.id === regUser && c.password === regPass), 'Login must invoke PasswordCredential store')
  console.log('[PASS] 2. Register/Login PasswordCredential, invite prefill, eye toggle, spaces & 72B check')

  // ---------------------------------------------------------------------------
  // 3. Profile (#/userinfo): Top-up link, Password Regen & Session Revocation, Invite Regen
  // ---------------------------------------------------------------------------
  await goto(userPage, '/userinfo', '个人资料')
  await userPage.waitForSelector('a.button[href="#/shop"]')
  const topupHref = await userPage.$eval('a.button[href="#/shop"]', el => ({ href: el.getAttribute('href'), text: el.textContent.trim() }))
  assert.equal(topupHref.text, '充值')

  // Create a 2nd session via API, then change password with empty new_password -> 12-char gen & 2nd session revoked
  const secondToken = await ok('/auth/login', 'POST', { username: regUser, password: regPass })
  const oldInviteCode = (await ok('/user/info', 'GET', undefined, secondToken)).invite_code
  assert.equal(oldInviteCode.length, 10, 'Initial invite code length must be 10')

  await button(userPage, '修改密码')
  await visibleText(userPage, '修改密码', 'dialog[open]')
  await setInput(userPage, 'dialog[open] input[name="old_password"]', regPass)
  await button(userPage, '确认', 'dialog[open]')
  await userPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await userPage.waitForSelector('.panel-block input[readonly]')
  const generatedPw = await userPage.$eval('.panel-block input[readonly]', el => el.value.trim())
  assert.equal(generatedPw.length, 12, `Expected 12-char auto-generated password, got ${generatedPw}`)

  const secondCheck = await api('/user/info', 'GET', undefined, secondToken)
  assert.notEqual(secondCheck.body?.code, 0, '2nd session must be revoked after password change')

  // Regen 16-char invite code and verify old code no longer resolves
  await button(userPage, '生成邀请码')
  await visibleText(userPage, '生成新邀请码', 'dialog[open]')
  await button(userPage, '确认', 'dialog[open]')
  await userPage.waitForFunction(oldCode => !document.body.innerText.includes(oldCode), {}, oldInviteCode)
  const updatedUser = await ok('/auth/login', 'POST', { username: regUser, password: generatedPw })
  const newInvite = (await ok('/user/info', 'GET', undefined, updatedUser)).invite_code
  assert.equal(newInvite.length, 16, `Regenerated invite code expected 16 chars, got ${newInvite}`)
  console.log('[PASS] 3. Profile shop link, 12-char password regen + session revocation, 16-char invite regen')

  // ---------------------------------------------------------------------------
  // 4. Admin Auth, Settings (theme_policy, site_notice XSS safety), Retired Gateway Check
  // ---------------------------------------------------------------------------
  await adminPage.goto(consoleURL)
  await adminPage.waitForSelector('input[name="username"]')
  await setInput(adminPage, 'input[name="username"]', env.adminUser)
  await setInput(adminPage, 'input[name="password"]', env.adminPass)
  await button(adminPage, '登录')
  await visibleText(adminPage, '管理', 'aside')

  await goto(adminPage, '/admin/settings', '系统设置')
  // Save site_notice with <script> tag and verify Dashboard renders safely without script execution
  const xssPayload = '<script>window.__hrXssFired=true</script>安全公告-' + fix
  await ok('/admin/kv/site_notice', 'PUT', { value: xssPayload }, adminToken)
  await goto(userPage, '/', '概览')
  await visibleText(userPage, '安全公告-' + fix)
  assert.equal(await userPage.evaluate(() => window.__hrXssFired), undefined, 'site_notice XSS script must not execute')

  // Update theme_policy=3 & bg URLs in admin UI settings
  await adminPage.select('select[name="theme_policy"]', '3')
  await setInput(adminPage, 'input[name="transparent_theme_bg_desktop"]', 'https://example.invalid/desktop.webp')
  await adminPage.evaluate(() => {
    const sec = [...document.querySelectorAll('section.panel-block')].find(s => s.innerText.includes('站点与注册'))
    sec.querySelector('button.primary').click()
  })
  await visibleText(adminPage, '保存站点与注册', 'dialog[open]')
  await button(adminPage, '确认', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const siteAfter = JSON.parse(await ok('/guest/kv/site_info'))
  assert.equal(siteAfter.theme_policy, 3)
  assert.equal(siteAfter.transparent_theme_bg_desktop, 'https://example.invalid/desktop.webp')

  // Verify theme_policy=3 downstream: fresh browser session defaults to transparent & can toggle to classic
  await userPage.evaluate(() => sessionStorage.removeItem('hyperrelay.console.background'))
  await userPage.reload({ waitUntil: 'networkidle0' })
  await userPage.waitForSelector('.workspace.site-background')
  await userPage.click('button[aria-label="切换经典主题"]')
  await userPage.waitForFunction(() => !document.querySelector('.workspace.site-background'))

  // Verify all 4 UI styles (infra / emerald / swiss / obsidian) live update without reload, swiss default-light, obsidian omitted
  for (const styleName of ['infra', 'emerald', 'swiss', 'obsidian']) {
    await adminPage.select('select[name="ui_style"]', styleName)
    await adminPage.evaluate(() => {
      const sec = [...document.querySelectorAll('section.panel-block')].find(s => s.innerText.includes('站点与注册'))
      sec.querySelector('button.primary').click()
    })
    await visibleText(adminPage, '保存站点与注册', 'dialog[open]')
    await button(adminPage, '确认', 'dialog[open]')
    await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
    await adminPage.waitForFunction(s => document.documentElement.dataset.style === s, {}, styleName)
    const kvNow = JSON.parse(await ok('/guest/kv/site_info'))
    if (styleName === 'obsidian') {
      assert.equal(kvNow.ui_style, undefined, 'obsidian default style must omit ui_style from site_info JSON')
    } else {
      assert.equal(kvNow.ui_style, styleName, `site_info.ui_style must save ${styleName}`)
    }
    if (styleName === 'swiss') {
      await userPage.evaluate(() => localStorage.removeItem('hyperrelay.console.theme'))
      await userPage.reload({ waitUntil: 'networkidle0' })
      await userPage.waitForFunction(() => document.documentElement.dataset.style === 'swiss' && document.documentElement.dataset.theme === 'light')
    }
  }
  console.log('[PASS] 4B. 4 UI styles (obsidian/infra/emerald/swiss), swiss default-light & theme_policy=3 toggle')

  // Retired gateway URL (/api/) check: save legacy /api/ gateway, verify deposit checkout rejects it!
  await ok('/admin/kv/payment_info', 'PUT', {
    min_deposit: 1,
    gateways: [{ name: 'legacy-cyber', type: 'epay', url: 'https://pay.example.com/api/create', pid: '1', key: 'k', enable: true }],
  }, adminToken)
  const retDeposit = await api('/user/shop/deposit', 'POST', { gateway_name: 'legacy-cyber', amount: 10 }, updatedUser)
  assert.notEqual(retDeposit.body?.code, 0, 'Deposit checkout against legacy /api/ gateway must be rejected')
  console.log('[PASS] 4. Admin theme_policy, site_notice XSS safety & retired payment guard')

  // ---------------------------------------------------------------------------
  // 5. Device Groups: fallback_group outbound-only + auto-clear, --allow-targets,
  //    outbound_config redaction, server_ips/features, HTTP rejects UDP
  // ---------------------------------------------------------------------------
  const outA = await ok('/admin/devicegroup', 'PUT', {
    name: fix + '-out-A', type: 'DeviceGroupType_OutboundBySite', connect_host: '203.0.113.10',
    config: { protocol: 'tls_simple', server_ips: ['192.0.2.10'], features: { keep: 1 }, outbound_type: 'socks5', outbound_config: 'socks5://alice:pw-secret@203.0.113.20:1080' },
  }, adminToken)
  const outB = await ok('/admin/devicegroup', 'PUT', {
    name: fix + '-out-B', type: 'DeviceGroupType_OutboundBySite', connect_host: '203.0.113.11', config: { protocol: 'tls_simple' },
  }, adminToken)
  const outHttp = await ok('/admin/devicegroup', 'PUT', {
    name: fix + '-out-HTTP', type: 'DeviceGroupType_OutboundBySite', connect_host: '203.0.113.12',
    config: { protocol: 'tls_simple', outbound_type: 'http', outbound_config: 'http://203.0.113.21:8080' },
  }, adminToken)
  const inA = await ok('/admin/devicegroup', 'PUT', {
    name: fix + '-in-A', type: 'DeviceGroupType_Inbound', connect_host: '203.0.113.13', port_range: '31000-31100',
    config: { direct_policy: 1, udp_smart_bind: true },
  }, adminToken)
  const inDir0 = await ok('/admin/devicegroup', 'PUT', {
    name: fix + '-in-NoDir', type: 'DeviceGroupType_Inbound', port_range: '31101-31150', config: { direct_policy: 0 },
  }, adminToken)
  const inDir2 = await ok('/admin/devicegroup', 'PUT', {
    name: fix + '-in-ForceDir', type: 'DeviceGroupType_Inbound', port_range: '31151-31200', config: { direct_policy: 2 },
  }, adminToken)

  // Verify outbound_config secret redaction & historical field preservation on outA
  const userGroups = await ok('/user/devicegroup', 'GET', undefined, updatedUser)
  const userOutA = userGroups.find(g => g.id === outA.id)
  assert.ok(!JSON.stringify(userOutA).includes('pw-secret'), 'Normal user /user/devicegroup must redact outbound_config secrets')
  assert.ok(outA.config.includes('server_ips') && outA.config.includes('features'), 'Historical server_ips/features must round-trip cleanly')
  assert.ok(outHttp.config.includes('http://203.0.113.21:8080'), 'HTTP outbound config must persist')

  // Verify UI fallback_group visibility & auto-clear when changing away from Outbound (commit 11f50e1)
  await goto(adminPage, '/admin/device_group', '设备组管理')
  await clickRowAction(adminPage, fix + '-out-A', '编辑')
  await visibleText(adminPage, '编辑设备组', 'dialog[open]')
  await adminPage.waitForSelector('dialog[open] select[name="fallback_group"]')
  await adminPage.select('dialog[open] select[name="fallback_group"]', String(outB.id))
  // Switch type to Inbound -> fallback_group must vanish cleanly!
  await adminPage.select('dialog[open] select[name="type"]', 'DeviceGroupType_Inbound')
  const fallbackGone = await adminPage.$('dialog[open] select[name="fallback_group"]')
  assert.equal(fallbackGone, null, 'fallback_group must disappear when switching type away from Outbound')
  // Submit as Inbound temporarily -> API clears fallback_group to 0, then restore Outbound
  await button(adminPage, '确认', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  let allDGs = await ok('/admin/devicegroup', 'GET', undefined, adminToken)
  let checkedOutA = allDGs.find(g => g.id === outA.id)
  assert.equal(checkedOutA.fallback_group, 0, 'Changing type away from Outbound must clear fallback_group=0')
  // Restore outA back to OutboundBySite (with server_ips/features intact)
  await ok(`/admin/devicegroup/${outA.id}`, 'POST', {
    name: fix + '-out-A', type: 'DeviceGroupType_OutboundBySite', connect_host: '203.0.113.10', fallback_group: outB.id,
    config: { protocol: 'tls_simple', server_ips: ['192.0.2.10'], features: { keep: 1 }, outbound_type: 'socks5', outbound_config: 'socks5://alice:pw-secret@203.0.113.20:1080' },
  }, adminToken)

  // Check Deploy modal BEFORE any rule targets outA -> NO --allow-targets
  await goto(adminPage, '/admin/device_group', '设备组管理')
  await clickRowAction(adminPage, fix + '-out-A', '部署')
  await visibleText(adminPage, '节点部署', 'dialog[open]')
  const cleanDeployText = await adminPage.$eval('dialog[open]', el =>
    el.innerText + '\n' + [...el.querySelectorAll('textarea, input')].map(n => n.value).join('\n'))
  assert.ok(!cleanDeployText.includes('--allow-targets'), 'Deploy command before targeting rules must NOT have --allow-targets')
  await button(adminPage, '关闭', 'dialog[open]')
  console.log('[PASS] 5. Device group fallback_group auto-clear, clean deploy & outbound secret redaction')

  // ---------------------------------------------------------------------------
  // 6. Forward Rules (#/forward_rules): direct_policy 0/1/2, SSRF, Copy, Batch 128-limit,
  //    Target-only Batch Create, Space/Colon Batch Update, Reset Rule Traffic & --allow-targets
  // ---------------------------------------------------------------------------
  // Give user Month plan with large quota + admin create rule pointing to outA so we check --allow-targets too
  const monthPlan = await ok('/admin/shop/plan', 'PUT', {
    name: fix + '-Month', type: 'PlanType_Month', price: '10.00', traffic: 1000000000, max_rules: 50, group_id: 1, enable: true,
  }, adminToken)
  const stackPlan = await ok('/admin/shop/plan', 'PUT', {
    name: fix + '-StackPack', type: 'PlanType_TrafficPack_CanStacked', price: '5.00', traffic: 500000000, max_rules: 50, group_id: 1, enable: true,
  }, adminToken)
  const userList = await ok('/admin/user', 'GET', undefined, adminToken)
  const targetUser = (userList.items || userList).find(u => u.username === regUser)
  assert.ok(targetUser, 'Must locate newly registered test user')
  await ok(`/admin/user/${targetUser.id}`, 'POST', { balance: '100.00' }, adminToken)
  await ok('/user/shop/purchase', 'POST', { plan_id: monthPlan.id }, updatedUser)

  await goto(userPage, '/forward_rules', '转发规则')
  await button(userPage, '新建规则')
  await visibleText(userPage, '新建规则', 'dialog[open]')

  // Before selecting inbound -> egress select MUST be disabled
  assert.equal(await userPage.$eval('dialog[open] select[aria-label="出口设备组"]', el => el.disabled), true)
  // direct_policy=0 -> "直接转发" absent
  await selectInLabel(userPage, '入口设备组', String(inDir0.id))
  const hasDir0 = await userPage.$$eval('dialog[open] select[aria-label="出口设备组"] option', opts => opts.some(o => o.value === '0'))
  assert.equal(hasDir0, false, 'direct_policy=0 must hide 直接转发')
  // direct_policy=2 -> "直接转发" forced & disabled
  await selectInLabel(userPage, '入口设备组', String(inDir2.id))
  assert.equal(await userPage.$eval('dialog[open] select[aria-label="出口设备组"]', el => el.disabled && el.value === '0'), true)
  // direct_policy=1 -> choose outA and test SSRF target denial
  await selectInLabel(userPage, '入口设备组', String(inA.id))
  await userPage.select('dialog[open] select[aria-label="出口设备组"]', String(outA.id))
  await setInput(userPage, 'dialog[open] input[name="name"]', fix + '-ssrf')
  await setInput(userPage, 'dialog[open] textarea[name="targets"]', '127.0.0.1:80')
  await button(userPage, '创建规则', 'dialog[open]')
  await userPage.waitForSelector('dialog[open] [role="alert"]')

  // Now create valid rule targeting 203.0.113.44:443
  await setInput(userPage, 'dialog[open] input[name="name"]', fix + '-r1')
  await setInput(userPage, 'dialog[open] textarea[name="targets"]', '203.0.113.44:443')
  await button(userPage, '创建规则', 'dialog[open]')
  await userPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await visibleText(userPage, fix + '-r1')

  // Verify Deploy dialog on outA NOW shows --allow-targets with 203.0.113.44/32@443 (commit 26fc237)
  await goto(adminPage, '/admin/main', '管理概览')
  await goto(adminPage, '/admin/device_group', '设备组管理')
  await clickRowAction(adminPage, fix + '-out-A', '部署')
  await visibleText(adminPage, '203.0.113.44/32@443', 'dialog[open]')
  const updatedDeployText = await adminPage.$eval('dialog[open]', el =>
    el.innerText + '\n' + [...el.querySelectorAll('textarea, input')].map(n => n.value).join('\n'))
  assert.ok(updatedDeployText.includes("--allow-targets '203.0.113.44/32@443'"), 'Deploy command must include --allow-targets CIDR@port')
  await button(adminPage, '关闭', 'dialog[open]')

  // Copy rule UI workflow ("复制为新规则")
  await clickRowAction(userPage, fix + '-r1', '更多规则操作')
  await visibleText(userPage, '规则操作', 'dialog[open]')
  await button(userPage, '复制为新规则', 'dialog[open]')
  await visibleText(userPage, '复制规则', 'dialog[open]')
  await setInput(userPage, 'dialog[open] input[name="name"]', fix + '-r1-copy')
  await button(userPage, '创建规则', 'dialog[open]')
  await userPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await visibleText(userPage, fix + '-r1-copy')

  // Batch import >128 lines error & 2 target-only lines
  await button(userPage, '批量导入')
  await visibleText(userPage, '批量导入规则', 'dialog[open]')
  await userPage.select('dialog[open] select[name="device_group_in"]', String(inA.id))
  await userPage.select('dialog[open] select[name="device_group_out"]', String(outA.id))
  const lines129 = Array.from({ length: 129 }, (_, i) => `203.0.113.80:${9000 + i}`).join('\n')
  await setInput(userPage, 'dialog[open] textarea[name="content"]', lines129)
  await button(userPage, '确认', 'dialog[open]')
  await visibleText(userPage, '128', 'dialog[open]')
  await setInput(userPage, 'dialog[open] textarea[name="content"]', '203.0.113.50:8080\n203.0.113.51:8443')
  await button(userPage, '确认', 'dialog[open]')
  await userPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await visibleText(userPage, '拒绝 0 条', 'main')

  // Empty rule name on single create defaults to 规则-<port>
  const autoNamed = await ok('/user/forward', 'PUT', {
    device_group_in: inA.id, device_group_out: outA.id, protocol: 'tcp', dest: ['198.51.100.77:443'],
  }, updatedUser)
  assert.equal(autoNamed.name, `规则-${autoNamed.listen_port}`, 'Empty single-rule name must default to 规则-<port>')

  //按端口更新 space & colon separators (target-only batch rules default to target string as name)
  const rulesPageData = await ok('/user/forward?page=1&size=20', 'GET', undefined, updatedUser)
  const rulesArr = Array.isArray(rulesPageData) ? rulesPageData : (rulesPageData.items || [])
  const imported = rulesArr.filter(r => JSON.stringify(r).includes('203.0.113.5'))
  assert.equal(imported.length, 2, 'Two target-only batch rules expected')
  assert.ok(imported.some(r => r.name === '203.0.113.50:8080') && imported.some(r => r.name === '203.0.113.51:8443'), 'Target-only batch rules default to target host:port')
  await button(userPage, '按端口更新')
  await visibleText(userPage, '按端口批量更新', 'dialog[open]')
  await userPage.select('dialog[open] select[name="device_group_in"]', String(inA.id))
  await setInput(userPage, 'dialog[open] textarea[name="content"]', `${imported[0].listen_port} 198.51.100.10:8080\n${imported[1].listen_port}:198.51.100.11:9090`)
  await button(userPage, '确认', 'dialog[open]')
  await userPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await visibleText(userPage, '拒绝 0 条', 'main')
  console.log('[PASS] 6. Forward rules direct_policy 0/1/2, SSRF, copy, batch 128-limit/import/update, --allow-targets')

  // ---------------------------------------------------------------------------
  // 7. Shop Stackable TrafficPack vs Manual Renew & Probe/Weight=0/LookingGlass/Ban/429
  // ---------------------------------------------------------------------------
  // Purchase PlanType_TrafficPack_CanStacked on #/shop and verify quota stacks!
  const beforeStack = await ok('/user/info', 'GET', undefined, updatedUser)
  assert.equal(beforeStack.traffic_enable, 1000000000)
  await goto(userPage, '/shop', '套餐商城')
  await visibleText(userPage, fix + '-StackPack', 'main')
  await userPage.evaluate(planName => {
    const sec = [...document.querySelectorAll('section')].find(s => s.innerText.includes(planName))
    sec.querySelector('button.primary').click()
  }, fix + '-StackPack')
  await visibleText(userPage, '购买套餐', 'dialog[open]')
  await button(userPage, '确认', 'dialog[open]')
  await userPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const afterStack = await ok('/user/info', 'GET', undefined, updatedUser)
  assert.equal(afterStack.traffic_enable, 1500000000, 'CanStacked traffic pack must add quota onto existing quota')

  // Connect live ephemeral node if built, verify weight=0 + probe IP redaction + live ban eviction + 429 rate-limit
  let nodeProc = null
  if (env.nodeBin) {
    const stateDir = path.join(env.tmp, 'node-state')
    fs.mkdirSync(stateDir, { recursive: true })
    nodeProc = spawn(env.nodeBin, ['-t', inA.token, '-u', base, '--trust-private-network', '--state-dir', stateDir], {
      cwd: env.tmp, stdio: 'ignore',
    })
    childrenToKill.push(nodeProc)
    const waitDeadline = Date.now() + 15000
    let onlineGroup = null
    while (Date.now() < waitDeadline) {
      const nodes = await ok('/system/node/status', 'GET', undefined, adminToken)
      onlineGroup = (nodes.items || nodes).find(n => (n.gid === inA.id || n.id === inA.id) && n.servers?.[0]?.online)
      if (onlineGroup) break
      await new Promise(r => setTimeout(r, 250))
    }
    assert.ok(onlineGroup, 'Ephemeral node binary must connect to local master')
    const srv = onlineGroup.servers[0]
    // Set weight=0 + verify weight persisted in admin probe and non-admin probe redacts ip4
    await ok(`/system/node/weight/${inA.id}/${encodeURIComponent(srv.handle)}`, 'PUT', { value: 0 }, adminToken)
    const adminNodes = await ok('/system/node/status', 'GET', undefined, adminToken)
    const adminGrp = (adminNodes.items || adminNodes).find(n => n.gid === inA.id || n.id === inA.id)
    assert.equal(adminGrp.servers[0].weight, 0, 'Weight=0 must persist in node probe telemetry')
    const userProbeNodes = await ok('/system/node/status', 'GET', undefined, updatedUser)
    assert.ok(!JSON.stringify(userProbeNodes).includes(srv.ip4 || '203.0.113.13'), 'Probe node API must redact ip4/connect_host for non-admin')
  }

  // Ban user while holding active JWT -> immediate rejection on next API call AND active browser tab eviction to login!
  await ok(`/admin/user/${targetUser.id}`, 'POST', { banned: true }, adminToken)
  const afterBan = await api('/user/info', 'GET', undefined, updatedUser)
  assert.ok(afterBan.status === 401 || afterBan.body?.code !== 0, 'Banned user JWT must be rejected immediately')
  await userPage.reload({ waitUntil: 'networkidle0' })
  await userPage.waitForSelector('input[name="username"]', { timeout: 10000 })
  await ok(`/admin/user/${targetUser.id}`, 'POST', { banned: false }, adminToken)

  // ---------------------------------------------------------------------------
  // 8. GB Quota UI (Plans & Users: label, decimal, negative, prefill, odd-byte zero-drift),
  //    telegram bot_username normalization & validation, and Admin DeviceGroup UI Create (In/Out/User)
  // ---------------------------------------------------------------------------
  await goto(adminPage, '/admin/plans', '套餐管理')
  await button(adminPage, '新建', 'main')
  await adminPage.waitForSelector('dialog[open] input[name="traffic"]')
  const planDlgText = await adminPage.$eval('dialog[open]', el => el.innerText)
  assert.ok(planDlgText.includes('流量额度（GB）') && !planDlgText.includes('流量额度（字节）'), 'Plans dialog must label 流量额度（GB）')
  await setInput(adminPage, 'dialog[open] input[name="name"]', fix + '-GB-Plan')
  await setInput(adminPage, 'dialog[open] input[name="price"]', '9.90')
  await setInput(adminPage, 'dialog[open] input[name="multiple"]', '1')
  await setInput(adminPage, 'dialog[open] input[name="traffic"]', '0.5')
  await button(adminPage, '保存', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const gbPlan = (await ok('/admin/shop/plan', 'GET', undefined, adminToken)).find(p => p.name === fix + '-GB-Plan')
  assert.equal(gbPlan.traffic, 512 * 1024 ** 2, '0.5 GB plan must persist as 536870912 bytes')

  // Reopen edit -> prefill '0.5', reject negative -1, then verify odd-byte zero-drift on unrelated edit
  await clickRowAction(adminPage, fix + '-GB-Plan', '编辑')
  await adminPage.waitForSelector('dialog[open] input[name="traffic"]')
  assert.equal(await adminPage.$eval('dialog[open] input[name="traffic"]', el => el.value), '0.5')
  await setInput(adminPage, 'dialog[open] input[name="traffic"]', '-1')
  await button(adminPage, '保存', 'dialog[open]')
  const planNegBlocked = await adminPage.evaluate(() => {
    const inp = document.querySelector('dialog[open] input[name="traffic"]')
    return Boolean(inp && inp.validationMessage) || Boolean(document.querySelector('dialog[open] [role="alert"]'))
  })
  assert.equal(planNegBlocked, true, 'Negative plan GB quota must be rejected in UI')
  await button(adminPage, '取消', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))

  await ok(`/admin/shop/plan/${gbPlan.id}`, 'POST', { name: gbPlan.name, type: gbPlan.type, price: '9.90', multiple: 1, group_id: 1, traffic: 1234567 }, adminToken)
  await adminPage.reload({ waitUntil: 'networkidle0' })
  await visibleText(adminPage, fix + '-GB-Plan')
  await clickRowAction(adminPage, fix + '-GB-Plan', '编辑')
  await adminPage.waitForSelector('dialog[open] textarea[name="desc"]')
  await setInput(adminPage, 'dialog[open] textarea[name="desc"]', 'zero-drift-plan')
  await button(adminPage, '保存', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const gbPlanAfter = (await ok('/admin/shop/plan', 'GET', undefined, adminToken)).find(p => p.id === gbPlan.id)
  assert.equal(gbPlanAfter.traffic, 1234567, 'Editing unrelated plan field must preserve odd legacy byte quota with zero drift')

  // Admin Users GB quota: label, 2.5 GB, odd-byte zero-drift
  await goto(adminPage, '/admin/users', '用户管理')
  await clickRowAction(adminPage, regUser, '编辑')
  await adminPage.waitForSelector('dialog[open] input[name="traffic_enable"]')
  const userDlgText = await adminPage.$eval('dialog[open]', el => el.innerText)
  assert.ok(userDlgText.includes('流量额度（GB）') && !userDlgText.includes('流量额度（字节）'), 'Users dialog must label 流量额度（GB）')
  await setInput(adminPage, 'dialog[open] input[name="traffic_enable"]', '2.5')
  await button(adminPage, '保存', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const gbUser1 = (await ok('/admin/user?page=1&size=50', 'GET', undefined, adminToken)).find(u => u.id === targetUser.id)
  assert.equal(gbUser1.traffic_enable, 2.5 * 1024 ** 3, '2.5 GB user quota must persist as 2684354560 bytes')
  await ok(`/admin/user/${targetUser.id}`, 'POST', { traffic_enable: 7654321 }, adminToken)
  await adminPage.reload({ waitUntil: 'networkidle0' })
  await visibleText(adminPage, regUser)
  await clickRowAction(adminPage, regUser, '编辑')
  await adminPage.waitForSelector('dialog[open] textarea[name="note"]')
  await setInput(adminPage, 'dialog[open] textarea[name="note"]', 'zero-drift-user')
  await button(adminPage, '保存', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const gbUser2 = (await ok('/admin/user?page=1&size=50', 'GET', undefined, adminToken)).find(u => u.id === targetUser.id)
  assert.equal(gbUser2.traffic_enable, 7654321, 'Editing unrelated user field must preserve odd legacy byte quota with zero drift')

  // Admin Push Settings: telegram-bot-config bot_username invalid rejection + URL normalization + /user/kv/telegram_bot readback
  await goto(adminPage, '/admin/push_settings', '推送设置')
  await adminPage.waitForSelector('input[name="bot_username"]')
  await setInput(adminPage, 'input[name="token"]', '123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11')
  await setInput(adminPage, 'input[name="bot_username"]', 'bad bot!')
  await adminPage.evaluate(() => {
    const sec = [...document.querySelectorAll('section.panel-block')].find(s => s.innerText.includes('Telegram Bot'))
    const chk = sec.querySelector('input[name="enable"]')
    if (chk && !chk.checked) chk.click()
    sec.querySelector('button.primary').click()
  })
  await visibleText(adminPage, '保存Telegram Bot', 'dialog[open]')
  await button(adminPage, '确认', 'dialog[open]')
  await visibleText(adminPage, 'Telegram Bot 用户名格式无效', 'dialog[open]')
  await button(adminPage, '取消', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))

  await setInput(adminPage, 'input[name="bot_username"]', 'https://t.me/OurHyperRelayBot?start=1')
  await adminPage.evaluate(() => {
    const sec = [...document.querySelectorAll('section.panel-block')].find(s => s.innerText.includes('Telegram Bot'))
    sec.querySelector('button.primary').click()
  })
  await visibleText(adminPage, '保存Telegram Bot', 'dialog[open]')
  await button(adminPage, '确认', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const tgCfg = JSON.parse(await ok('/admin/kv/telegram-bot-config', 'GET', undefined, adminToken))
  assert.equal(tgCfg.bot_username, 'OurHyperRelayBot', 'bot_username must strip https://t.me/ prefix and query string')
  const userTgBot = JSON.parse(await ok('/user/kv/telegram_bot', 'GET', undefined, updatedUser))
  assert.equal(userTgBot.bot_username, 'OurHyperRelayBot', '/user/kv/telegram_bot must expose normalized bot_username')

  // Admin DeviceGroup UI Create for Inbound, OutboundBySite, OutboundByUser (closing 5-type UI creation gap)
  await goto(adminPage, '/admin/device_group', '设备组管理')
  for (const [dgType, suffix] of [
    ['DeviceGroupType_Inbound', 'ui-in'],
    ['DeviceGroupType_OutboundBySite', 'ui-out'],
    ['DeviceGroupType_OutboundByUser', 'ui-user-out'],
  ]) {
    await button(adminPage, '新建设备组', 'main')
    await adminPage.waitForSelector('dialog[open] select[name="type"]')
    await setInput(adminPage, 'dialog[open] input[name="name"]', `${fix}-${suffix}`)
    await adminPage.select('dialog[open] select[name="type"]', dgType)
    await button(adminPage, '确认', 'dialog[open]')
    await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
    const found = (await ok('/admin/devicegroup', 'GET', undefined, adminToken)).find(g => g.name === `${fix}-${suffix}`)
    assert.ok(found && found.type === dgType, `UI-created DeviceGroup ${suffix} must persist with type ${dgType}`)
  }
  console.log('[PASS] 8. GB quota edge cases + zero-drift, bot_username, Admin DeviceGroup 3-type UI create & live browser ban eviction')

  // =========================================================================
  // 9. Ops features UI E2E: i18n (zh/en), EPUSDT UI, Auto-Backup, Prometheus /metrics, Audit Logs, 2FA TOTP & Forgot Password
  // =========================================================================
  function computeTotp(base32Secret) {
    const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
    const clean = base32Secret.toUpperCase().replace(/[^A-Z2-7]/g, '')
    let bits = ''
    for (const ch of clean) bits += alphabet.indexOf(ch).toString(2).padStart(5, '0')
    const keyBytes = []
    for (let i = 0; i + 8 <= bits.length; i += 8) keyBytes.push(parseInt(bits.slice(i, i + 8), 2))
    const counter = BigInt(Math.floor(Date.now() / 1000 / 30))
    const buf = Buffer.alloc(8)
    buf.writeBigUInt64BE(counter, 0)
    const hmac = createHmac('sha1', Buffer.from(keyBytes)).update(buf).digest()
    const offset = hmac[hmac.length - 1] & 0x0f
    const code = (((hmac[offset] & 0x7f) << 24) | (hmac[offset + 1] << 16) | (hmac[offset + 2] << 8) | hmac[offset + 3]) % 1000000
    return String(code).padStart(6, '0')
  }

  // 9a. i18n zh-CN -> en-US toggle, reload persistence, full 20-page EN UI chrome audit, bilingual manual links & /docs/en/ check, and switch back to zh-CN
  assert.equal(await adminPage.evaluate(() => document.documentElement.lang), 'zh-CN')
  const zhManualHrefs = await adminPage.evaluate(() => [...document.querySelectorAll('#console-nav a[href^="/docs/"]')].map(a => a.getAttribute('href')))
  assert.deepEqual(zhManualHrefs, ['/docs/user/', '/docs/admin/'], 'ZH mode sidebar manual links must point to /docs/user/ and /docs/admin/')
  await button(adminPage, 'EN', 'header')
  await adminPage.waitForFunction(() => document.documentElement.lang === 'en-US' && document.querySelector('main h1')?.textContent === 'Device Groups')
  await adminPage.reload({ waitUntil: 'networkidle0' })
  await adminPage.waitForFunction(() => document.documentElement.lang === 'en-US')
  const enManualHrefs = await adminPage.evaluate(() => [...document.querySelectorAll('#console-nav a[href^="/docs/"]')].map(a => a.getAttribute('href')))
  assert.deepEqual(enManualHrefs, ['/docs/en/user/', '/docs/en/admin/'], 'EN mode sidebar manual links must point to /docs/en/user/ and /docs/en/admin/')

  // Verify bilingual online manual pages (/docs/en/ + /docs/en/user/ + /docs/en/admin/ + search-data-en.js + lang switcher)
  for (const [docPath, expectedH1] of [
    ['/docs/en/', 'HyperRelay'],
    ['/docs/en/user/', 'HyperRelay User Manual'],
    ['/docs/en/admin/', 'HyperRelay Administrator &amp; Operations Manual'],
    ['/docs/en/user/03-single-tunnel-and-tools.html', 'Chapter 3: Single-End Tunnels'],
    ['/docs/en/admin/05-settings-push-and-linkage.html', 'Chapter 5: System Settings'],
  ]) {
    const res = await fetch(base + docPath)
    assert.equal(res.status, 200, `${docPath} must return HTTP 200`)
    const html = await res.text()
    assert.ok(html.includes('<html lang="en"'), `${docPath} must declare lang="en"`)
    assert.ok(html.includes(expectedH1), `${docPath} must contain expected English heading "${expectedH1}"`)
    assert.ok(html.includes('class="lang-switch"') && html.includes('>中文</a>'), `${docPath} must include top-bar switcher back to Chinese`)
    assert.ok(html.includes('search-data-en.js'), `${docPath} must load English search index`)
  }
  const zhDocHome = await (await fetch(base + '/docs/')).text()
  assert.ok(zhDocHome.includes('class="lang-switch"') && zhDocHome.includes('>EN</a>'), '/docs/ must include top-bar switcher to English')

  const enRoutes = [
    '/', '/forward_rules', '/device_group', '/nodes', '/looking_glass', '/shop', '/orders',
    '/afflog', '/userinfo', '/admin/main', '/admin/users', '/admin/user_group', '/admin/device_group',
    '/admin/plans', '/admin/orders', '/admin/afflog', '/admin/redeem', '/admin/settings',
    '/admin/push_settings', '/admin/audit_logs',
  ]
  const dbSeedIgnore = ['默认用户组', '入口节点组', '出口节点组', '单端隧道组', '主控入口节点', '专线出口节点', '单端出口节点', '专线套餐', '系统默认', '公测', '内测', '在线充值', '测试']
  const strayZh = []
  for (const r of enRoutes) {
    await adminPage.goto(base + '/console/#' + r, { waitUntil: 'networkidle0' })
    await adminPage.waitForSelector('main h1')
    await new Promise(res => setTimeout(res, 150))
    const hits = await adminPage.evaluate(ignore => {
      const cjk = /[\u4e00-\u9fff]/
      const out = []
      const els = document.querySelectorAll('main h1, main h2, main h3, main th, main dt, main label, main button, main p, main legend, nav a, header .breadcrumb')
      for (const el of els) {
        if (el.closest('[data-no-i18n="true"], code, pre, .announcement, .result-text')) continue
        // inspect direct text nodes + span/strong children (skip select/option data values)
        for (const n of el.childNodes) {
          if (n.nodeType === Node.TEXT_NODE) {
            const t = (n.nodeValue || '').trim()
            if (t && cjk.test(t) && !ignore.some(k => t.includes(k))) out.push(`${el.tagName}:${t}`)
          }
        }
      }
      return [...new Set(out)]
    }, dbSeedIgnore)
    for (const h of hits) strayZh.push(`${r} -> ${h}`)
  }
  assert.deepEqual(strayZh, [], `Untranslated Chinese UI chrome found in EN mode:\n${strayZh.join('\n')}`)

  await goto(adminPage, '/admin/device_group', 'Device Groups')
  await button(adminPage, '中文', 'header')
  await adminPage.waitForFunction(() => document.documentElement.lang === 'zh-CN' && document.querySelector('main h1')?.textContent === '设备组管理')

  // 9b. Admin Settings: EPUSDT UI enable (no PID), Auto-Backup trigger, Prometheus /metrics enable & live scrape
  await goto(adminPage, '/admin/settings', '系统设置')
  await button(adminPage, '添加支付通道', 'main')
  await adminPage.waitForSelector('dialog[open] input[name="name"]')
  await setInput(adminPage, 'dialog[open] input[name="name"]', `${fix}-usdt`)
  await adminPage.select('dialog[open] select[name="type"]', 'epusdt')
  await adminPage.$eval('dialog[open] input[name="enable"]', el => { if (!el.checked) el.click() })
  await setInput(adminPage, 'dialog[open] input[name="url"]', 'https://epusdt.example.com')
  await setInput(adminPage, 'dialog[open] input[name="secret"]', 'epusdt-ui-token-123')
  await setInput(adminPage, 'dialog[open] input[name="callback_host"]', 'https://panel.example.com')
  await setInput(adminPage, 'dialog[open] input[name="fee_ratio"]', '0.02')
  await button(adminPage, '应用', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await button(adminPage, '保存支付设置', 'main')
  await button(adminPage, '确认', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  const savedPay = JSON.parse(await ok('/admin/kv/payment_info', 'GET', undefined, adminToken))
  assert.ok(savedPay.gateways.some(g => g.name === `${fix}-usdt` && g.type === 'epusdt' && g.enable === true), 'EPUSDT gateway must persist enabled without PID')

  // Trigger manual backup via UI & confirm backup file appears
  await button(adminPage, '立即热备', 'main')
  await button(adminPage, '确认', 'dialog[open]')
  await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await adminPage.waitForFunction(() => document.body.innerText.includes('hyperrelay-manual-'))

  // Enable Prometheus metrics via API & verify /metrics endpoint returns 401 without token and 200 with Bearer token
  const metricsTok = 'e2e-prom-secret-token-999'
  await ok('/admin/kv/metrics_config', 'PUT', { enable: true, token: metricsTok }, adminToken)
  const mUnauth = await fetch(base + '/metrics')
  assert.equal(mUnauth.status, 401, '/metrics without token must return 401')
  const mAuth = await fetch(base + '/metrics', { headers: { Authorization: 'Bearer ' + metricsTok } })
  assert.equal(mAuth.status, 200, '/metrics with Bearer token must return 200')
  const mText = await mAuth.text()
  assert.ok(mText.includes('hyperrelay_users_total ') && mText.includes('hyperrelay_build_info{'), 'Prometheus metrics must expose core gauges')

  // 9c. Audit Logs page via button & verify redaction
  await button(adminPage, '查看审计日志', 'main')
  await adminPage.waitForFunction(() => document.querySelector('main h1')?.textContent === '审计日志')
  await adminPage.waitForFunction(() => document.body.innerText.includes('/admin/kv/:key') && document.body.innerText.includes('[REDACTED]'))
  const auditBody = await adminPage.evaluate(() => document.body.innerText)
  assert.ok(!auditBody.includes(metricsTok), 'Audit Logs UI must never display plaintext secret tokens')

  // 9d. 2FA TOTP UI setup -> enable -> logout -> 2FA login challenge -> verify login -> disable + Forgot Password view
  const totpCtx = await browser.createBrowserContext()
  const totpPage = await totpCtx.newPage()
  totpPage.setDefaultTimeout(15000)
  totpPage.on('pageerror', err => pageErrors.push(err.message))
  await totpPage.goto(base + '/console/#/forgot-password', { waitUntil: 'networkidle0' })
  await totpPage.waitForFunction(() => document.body.innerText.includes('通过 Telegram 找回密码'))
  await totpPage.goto(base + '/console/#/login', { waitUntil: 'networkidle0' })
  const totpUser = `${fix}-2fa`
  const totpPass = 'TotpPass123456!'
  await ok('/admin/user', 'PUT', { username: totpUser }, adminToken)
  const uList2 = await ok('/admin/user', 'GET', undefined, adminToken)
  const u2 = uList2.find(u => u.username === totpUser)
  await ok(`/admin/user/${u2.id}/reset_password`, 'POST', { new_password: totpPass }, adminToken)

  await setInput(totpPage, 'input[name="username"]', totpUser)
  await setInput(totpPage, 'input[name="password"]', totpPass)
  await button(totpPage, '登录')
  await totpPage.waitForFunction(() => document.querySelector('main h1')?.textContent === '概览')
  await goto(totpPage, '/userinfo', '个人资料')
  await button(totpPage, '开启两步验证', 'main')
  await button(totpPage, '确认', 'dialog[open]')
  await totpPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await totpPage.waitForFunction(() => [...document.querySelectorAll('main input[readonly]')].some(i => i.value.startsWith('otpauth://totp/')))
  const secretVal = await totpPage.evaluate(() => {
    const inputs = [...document.querySelectorAll('main input[readonly]')]
    return inputs.find(i => /^[A-Z2-7]{24,}$/.test(i.value))?.value ?? ''
  })
  assert.ok(secretVal.length >= 24, 'TOTP Base32 secret must be displayed after setup')
  await button(totpPage, '输入动态码完成启用', 'main')
  await setInput(totpPage, 'dialog[open] input[name="code"]', computeTotp(secretVal))
  await button(totpPage, '确认', 'dialog[open]')
  await totpPage.waitForFunction(() => !document.querySelector('dialog[open]'))
  await totpPage.waitForFunction(() => document.body.innerText.includes('备用恢复码'))

  // Logout & verify 2FA login challenge works in browser UI
  await button(totpPage, '退出登录', 'header')
  await totpPage.waitForSelector('#login-title')
  await totpPage.goto(base + '/console/#/login', { waitUntil: 'networkidle0' })
  await setInput(totpPage, 'input[name="username"]', totpUser)
  await setInput(totpPage, 'input[name="password"]', totpPass)
  await button(totpPage, '登录')
  await totpPage.waitForSelector('input[name="totp_code"]')
  await setInput(totpPage, 'input[name="totp_code"]', computeTotp(secretVal))
  await button(totpPage, '登录')
  await totpPage.waitForFunction(() => document.querySelector('main h1')?.textContent === '概览')
  await totpCtx.close()
  console.log('[PASS] 9. Ops features UI E2E: zh/en i18n, EPUSDT UI, Auto-Backup, Prometheus /metrics, Audit Logs, TOTP 2FA & Forgot Password')

  // 10. Reverse-Proxy HTTPS Node Probe UI (checkbox + OTA update + terminal + plaintext guard + 1:N multi-node rows)
  const connectMockNodeWS = async ({ token, hostname, trafficStream, bootId, xForwardedProto }) => {
    const u = new URL(base)
    const wsKey = randomBytes(16).toString('base64')
    const { publicKey } = generateKeyPairSync('ed25519')
    const rawPub = publicKey.export({ format: 'der', type: 'spki' }).subarray(-32).toString('base64').replace(/=+$/, '')
    const sock = net.createConnection({ host: u.hostname, port: Number(u.port) })
    await new Promise((resolve, reject) => {
      sock.once('connect', resolve)
      sock.once('error', reject)
    })
    const headers = [
      `GET /api/v1/client/ws HTTP/1.1`,
      `Host: ${u.host}`,
      `Upgrade: websocket`,
      `Connection: Upgrade`,
      `Sec-WebSocket-Key: ${wsKey}`,
      `Sec-WebSocket-Version: 13`,
      ...(xForwardedProto ? [`X-Forwarded-Proto: ${xForwardedProto}`] : []),
      '', '',
    ].join('\r\n')
    sock.write(headers)
    await new Promise((resolve, reject) => {
      let buf = ''
      const onData = chunk => {
        buf += chunk.toString('latin1')
        if (buf.includes('\r\n\r\n')) {
          sock.off('data', onData)
          if (!buf.startsWith('HTTP/1.1 101')) return reject(new Error('WS upgrade failed: ' + buf.split('\r\n')[0]))
          resolve()
        }
      }
      sock.on('data', onData)
      sock.once('error', reject)
    })
    const sendText = text => {
      const payload = Buffer.from(text, 'utf8')
      const mask = randomBytes(4)
      let head
      if (payload.length < 126) {
        head = Buffer.from([0x81, 0x80 | payload.length])
      } else {
        head = Buffer.alloc(4)
        head[0] = 0x81
        head[1] = 0x80 | 126
        head.writeUInt16BE(payload.length, 2)
      }
      const masked = Buffer.alloc(payload.length)
      for (let i = 0; i < payload.length; i++) masked[i] = payload[i] ^ mask[i & 3]
      sock.write(Buffer.concat([head, mask, masked]))
    }
    sendText(JSON.stringify({
      type: 'auth',
      payload: {
        token,
        version: 'v1.0.9-e2e',
        hostname,
        boot_id: bootId,
        target_policy_version: 1,
        security_version: 1,
        policy_version: 1,
        outbound_version: 1,
        plan_version: 1,
        plan_capabilities: ['rules-v1', 'user-policy-v1', 'outbound-policy-v1', 'tunnel-auth-v1'],
        traffic_version: 2,
        traffic_stream: trafficStream,
        tunnel_public_key: rawPub,
        maintenance: { terminal: true, update: true, arch: 'amd64', build: 'a'.repeat(64) },
      },
    }))
    return sock
  }

  const proxySocks = []
  try {
    await ok('/admin/devicegroup', 'PUT', { name: `${fix}-proxy-ota`, type: 'DeviceGroupType_Inbound', port_range: '10000-20000', down_sec: 30 }, adminToken)
    await ok('/admin/devicegroup', 'PUT', { name: `${fix}-proxy-plain`, type: 'DeviceGroupType_Inbound', port_range: '10000-20000', down_sec: 30 }, adminToken)
    const dgAll = await ok('/admin/devicegroup', 'GET', undefined, adminToken)
    const dgOta = dgAll.find(g => g.name === `${fix}-proxy-ota`)
    const dgPlain = dgAll.find(g => g.name === `${fix}-proxy-plain`)
    assert.ok(dgOta && dgPlain, 'created reverse-proxy OTA test device groups')

    // Connect 2 physical instances to dgOta via trusted-proxy X-Forwarded-Proto: https, and 1 plaintext instance to dgPlain
    proxySocks.push(await connectMockNodeWS({
      token: dgOta.token, hostname: 'edge-proxy-1',
      trafficStream: randomBytes(16).toString('hex'), bootId: randomBytes(16).toString('hex'),
      xForwardedProto: 'https',
    }))
    proxySocks.push(await connectMockNodeWS({
      token: dgOta.token, hostname: 'edge-proxy-2',
      trafficStream: randomBytes(16).toString('hex'), bootId: randomBytes(16).toString('hex'),
      xForwardedProto: 'https',
    }))
    proxySocks.push(await connectMockNodeWS({
      token: dgPlain.token, hostname: 'edge-plain-1',
      trafficStream: randomBytes(16).toString('hex'), bootId: randomBytes(16).toString('hex'),
      xForwardedProto: '',
    }))

    // Wait until master status reports 2 online OTA-capable servers on dgOta and 1 non-OTA server on dgPlain
    const deadline10 = Date.now() + 10000
    let otaGroup, plainGroup
    while (Date.now() < deadline10) {
      const st = await ok('/system/node/status', 'GET', undefined, adminToken)
      otaGroup = st.find(g => g.id === dgOta.id)
      plainGroup = st.find(g => g.id === dgPlain.id)
      if (otaGroup?.display_num === 2 && plainGroup?.display_num === 1) break
      await new Promise(r => setTimeout(r, 200))
    }
    assert.equal(otaGroup?.display_num, 2, '1:N reverse-proxy group must show display_num=2')
    assert.equal(otaGroup.servers.length, 2, '1:N reverse-proxy group must expose 2 server entries')
    for (const sv of otaGroup.servers) {
      assert.equal(sv.remote_update, true, `trusted-proxy HTTPS node ${sv.handle} must have remote_update=true`)
      assert.equal(sv.remote_terminal, true, `trusted-proxy HTTPS node ${sv.handle} must have remote_terminal=true`)
    }
    assert.equal(plainGroup.servers[0].remote_update, false, 'plaintext node must have remote_update=false')
    assert.equal(plainGroup.servers[0].remote_terminal, false, 'plaintext node must have remote_terminal=false')

    // Verify in real Chrome Probe UI (#/nodes): 2 expanded rows, checkboxes enabled & checkable, Update enabled, Terminal link visible, plaintext checkbox disabled
    await goto(adminPage, '/nodes', '节点探针')
    await adminPage.waitForFunction(
      prefix => document.body.innerText.includes(`${prefix}-proxy-ota (edge-proxy-1)`) && document.body.innerText.includes(`${prefix}-proxy-ota (edge-proxy-2)`),
      {},
      fix,
    )
    const probeCheck = await adminPage.evaluate(prefix => {
      const rows = [...document.querySelectorAll('tbody tr')]
      const findRow = text => rows.find(r => r.textContent.includes(text))
      const r1 = findRow(`${prefix}-proxy-ota (edge-proxy-1)`)
      const r2 = findRow(`${prefix}-proxy-ota (edge-proxy-2)`)
      const rp = findRow(`${prefix}-proxy-plain`)
      const info = r => {
        if (!r) return null
        const cb = r.querySelector('input[type="checkbox"]')
        const upd = r.querySelector('button[aria-label="更新"]')
        const term = r.querySelector('a[aria-label="终端"]')
        return {
          cbDisabled: cb?.disabled ?? null,
          updDisabled: upd?.disabled ?? null,
          termHref: term?.getAttribute('href') ?? null,
        }
      }
      return { r1: info(r1), r2: info(r2), rp: info(rp) }
    }, fix)
    assert.equal(probeCheck.r1?.cbDisabled, false, 'proxy node #1 checkbox must be enabled in Probe UI')
    assert.equal(probeCheck.r1?.updDisabled, false, 'proxy node #1 Update button must be enabled in Probe UI')
    assert.ok(probeCheck.r1?.termHref?.startsWith('#/terminal/node-'), 'proxy node #1 Terminal link must render in Probe UI')
    assert.equal(probeCheck.r2?.cbDisabled, false, 'proxy node #2 checkbox must be enabled in Probe UI')
    assert.equal(probeCheck.r2?.updDisabled, false, 'proxy node #2 Update button must be enabled in Probe UI')
    assert.equal(probeCheck.rp?.cbDisabled, true, 'plaintext node checkbox must remain disabled in Probe UI')
    assert.equal(probeCheck.rp?.updDisabled, true, 'plaintext node Update button must remain disabled in Probe UI')
    assert.equal(probeCheck.rp?.termHref, null, 'plaintext node Terminal link must not render in Probe UI')

    // Click both checkboxes and verify batch update button enables with count (2)
    await adminPage.evaluate(prefix => {
      for (const label of [`${prefix}-proxy-ota (edge-proxy-1)`, `${prefix}-proxy-ota (edge-proxy-2)`]) {
        const row = [...document.querySelectorAll('tbody tr')].find(r => r.textContent.includes(label))
        row.querySelector('input[type="checkbox"]').click()
      }
    }, fix)
    await adminPage.waitForFunction(() => [...document.querySelectorAll('button')].some(b => b.textContent.includes('批量更新（2）') && !b.disabled))

    // Verify DeviceSetup dialog across ALL 4 transport modes in real Chrome:
    // (1) Private LAN HTTP (127.0.0.1) -> auto --trust-private-network + LAN hint
    await goto(adminPage, '/admin/device_group', '设备组管理')
    await clickRowAction(adminPage, `${fix}-proxy-ota`, '部署')
    await visibleText(adminPage, '节点部署', 'dialog[open]')
    const setupText = await adminPage.$eval('dialog[open]', el =>
      el.innerText + '\n' + [...el.querySelectorAll('textarea, input')].map(n => n.value).join('\n'))
    assert.ok(setupText.includes('--trust-private-network'), 'private HTTP DeviceSetup must auto-append --trust-private-network')
    assert.ok(setupText.includes('检测到内网 HTTP 访问'), 'private HTTP DeviceSetup must display private LAN HTTP hint')
    assert.ok(!setupText.includes('当前通过公网 HTTP 访问面板'), 'private HTTP must not show public HTTP warning')
    await button(adminPage, '关闭', 'dialog[open]')

    // (2) Public / non-private-IP HTTP (http://localhost:<port>) -> red warning alert, NO --trust-private-network
    const basePort = new URL(base).port
    const pubHttpCtx = await browser.createBrowserContext()
    try {
      const pubPage = await pubHttpCtx.newPage()
      await pubPage.goto(`http://localhost:${basePort}/console/#/login`, { waitUntil: 'networkidle0' })
      await pubPage.evaluate(t => { window.sessionStorage.setItem('hyperrelay.console.session', t) }, adminToken)
      await pubPage.goto(`http://localhost:${basePort}/console/#/admin/device_group`, { waitUntil: 'networkidle0' })
      await pubPage.reload({ waitUntil: 'networkidle0' })
      await visibleText(pubPage, '设备组管理')
      await clickRowAction(pubPage, `${fix}-proxy-ota`, '部署')
      await visibleText(pubPage, '节点部署', 'dialog[open]')
      const pubText = await pubPage.$eval('dialog[open]', el =>
        el.innerText + '\n' + [...el.querySelectorAll('textarea, input')].map(n => n.value).join('\n'))
      assert.ok(pubText.includes('当前通过公网 HTTP 访问面板'), 'public/non-private HTTP must display red alert warning')
      assert.ok(!pubText.includes("rel_nodeclient -t") || !pubText.includes(`-u 'http://localhost:${basePort}' --trust-private-network`), 'public HTTP must NOT auto-append --trust-private-network')
    } finally {
      await pubHttpCtx.close()
    }

    // (3) Self-signed HTTPS & (4) Official HTTPS via local TLS proxy injecting /api/v1/system/info fingerprints
    const opensslBin = ['openssl', 'C:\\Program Files\\Git\\usr\\bin\\openssl.exe'].find(c => c === 'openssl' ? (() => { try { execFileSync(c, ['version'], { stdio: 'ignore' }); return true } catch { return false } })() : fs.existsSync(c))
    assert.ok(opensslBin, 'openssl binary required for HTTPS DeviceSetup E2E')
    const tlsTmp = fs.mkdtempSync(path.join(os.tmpdir(), 'hr-ui-tls-'))
    const keyFile = path.join(tlsTmp, 'k.pem')
    const certFile = path.join(tlsTmp, 'c.pem')
    execFileSync(opensslBin, ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', keyFile, '-out', certFile, '-days', '1', '-subj', '/CN=127.0.0.1'], { stdio: 'ignore' })
    const fakePubSha = 'a'.repeat(64)
    const fakeCaSha = 'b'.repeat(64)
    let injectSelfSignedCa = true
    const tlsServer = https.createServer({ key: fs.readFileSync(keyFile), cert: fs.readFileSync(certFile) }, (req, res) => {
      const upstream = http.request({ hostname: '127.0.0.1', port: Number(basePort), path: req.url, method: req.method, headers: { ...req.headers, host: `127.0.0.1:${basePort}`, 'x-forwarded-proto': 'https' } }, upRes => {
        if (req.url === '/api/v1/system/info') {
          const chunks = []
          upRes.on('data', c => chunks.push(c))
          upRes.on('end', () => {
            const body = JSON.parse(Buffer.concat(chunks).toString('utf8'))
            body.data = {
              ...body.data,
              tls_enabled: true,
              signing_pub_sha256: fakePubSha,
              ...(injectSelfSignedCa ? { self_signed_ca_sha256: fakeCaSha } : {}),
            }
            if (!injectSelfSignedCa) delete body.data.self_signed_ca_sha256
            const out = Buffer.from(JSON.stringify(body))
            res.writeHead(200, { 'content-type': 'application/json', 'content-length': out.length })
            res.end(out)
          })
          return
        }
        res.writeHead(upRes.statusCode || 200, upRes.headers)
        upRes.pipe(res)
      })
      req.pipe(upstream)
    })
    await new Promise(resolve => tlsServer.listen(0, '127.0.0.1', resolve))
    const tlsPort = tlsServer.address().port
    const tlsBrowser = await puppeteer.launch({ executablePath: findChromium(), headless: 'new', ignoreHTTPSErrors: true, args: ['--no-sandbox', '--ignore-certificate-errors'] })
    try {
      const openTlsSetup = async () => {
        const ctx = await tlsBrowser.createBrowserContext()
        try {
          const p = await ctx.newPage()
          await p.goto(`https://127.0.0.1:${tlsPort}/console/#/login`, { waitUntil: 'networkidle0' })
          await p.evaluate(t => { window.sessionStorage.setItem('hyperrelay.console.session', t) }, adminToken)
          await p.goto(`https://127.0.0.1:${tlsPort}/console/#/admin/device_group`, { waitUntil: 'networkidle0' })
          await p.reload({ waitUntil: 'networkidle0' })
          await visibleText(p, '设备组管理')
          await clickRowAction(p, `${fix}-proxy-ota`, '部署')
          await visibleText(p, '节点部署', 'dialog[open]')
          await p.waitForFunction(() => [...document.querySelectorAll('dialog[open] textarea, dialog[open] input')].some(n => n.value.includes('--pub-sha256')))
          return await p.$eval('dialog[open]', el => el.innerText + '\n' + [...el.querySelectorAll('textarea, input')].map(n => n.value).join('\n'))
        } finally {
          await ctx.close()
        }
      }
      // Mode 3: Self-signed HTTPS
      injectSelfSignedCa = true
      const ssText = await openTlsSetup()
      assert.ok(ssText.includes('当前主控使用自签 HTTPS 证书'), 'self-signed HTTPS must show green CA-pin status banner')
      assert.ok(ssText.includes(`curl -fksSL 'https://127.0.0.1:${tlsPort}/download/master-ca.crt'`), 'self-signed HTTPS must fetch master-ca.crt')
      assert.ok(ssText.includes(`'${fakeCaSha}  /etc/hyperrelay/master-ca.crt' | sha256sum -c -`), 'self-signed HTTPS must verify exact CA SHA-256 pin')
      assert.ok(ssText.includes('--ca-cert /etc/hyperrelay/master-ca.crt'), 'self-signed HTTPS must pass --ca-cert')
      assert.ok(ssText.includes(`--pub-sha256 '${fakePubSha}'`), 'self-signed HTTPS must pass --pub-sha256')
      assert.ok(!ssText.includes('--trust-private-network'), 'HTTPS must never include --trust-private-network')

      // Mode 4: Official HTTPS (no self_signed_ca_sha256)
      injectSelfSignedCa = false
      const offText = await openTlsSetup()
      assert.ok(!offText.includes('当前主控使用自签 HTTPS 证书'), 'official HTTPS must not show self-signed banner')
      assert.ok(!offText.includes('当前通过公网 HTTP 访问面板'), 'official HTTPS must not show HTTP warning')
      assert.ok(!offText.includes('master-ca.crt') && !offText.includes('--ca-cert'), 'official HTTPS must not include CA pin bootstrap')
      assert.ok(offText.includes(`--pub-sha256 '${fakePubSha}'`), 'official HTTPS must still embed --pub-sha256')
      assert.ok(!offText.includes('--trust-private-network'), 'official HTTPS must not include --trust-private-network')
    } finally {
      await tlsBrowser.close()
      tlsServer.close()
      fs.rmSync(tlsTmp, { recursive: true, force: true })
    }
    console.log('[PASS] 10. Reverse-proxy HTTPS Probe UI + DeviceSetup 4-mode Chrome E2E (Private HTTP / Public HTTP / Self-Signed HTTPS / Official HTTPS)')

    // 11. NAT Port Mapping (30443->10443) + TLS Inbound UI (DeviceGroup tls_inbound_policy=1 + shared-port multi-SNI rules)
    await ok('/admin/devicegroup', 'PUT', {
      name: `${fix}-nat-tls-in`,
      type: 'DeviceGroupType_Inbound',
      connect_host: 'nat-in.example.com',
      port_range: '30443->10443,30001-30005->10001-10005',
      config: { direct_policy: 1, tls_inbound_policy: 1 },
    }, adminToken)
    const dgAfterNat = await ok('/admin/devicegroup', 'GET', undefined, adminToken)
    const natIn = dgAfterNat.find(g => g.name === `${fix}-nat-tls-in`)
    assert.ok(natIn, 'created NAT+TLS inbound device group')

    await goto(adminPage, '/forward_rules', '转发规则')
    const createTlsRuleViaUI = async (ruleName, sniVal, alpnVal, destVal) => {
      await button(adminPage, '新建规则')
      await visibleText(adminPage, '新建规则', 'dialog[open]')
      await setInput(adminPage, 'dialog[open] input[name="name"]', ruleName)
      await adminPage.evaluate(gid => {
        const sel = document.querySelectorAll('dialog[open] select')[0]
        sel.value = String(gid)
        sel.dispatchEvent(new Event('change', { bubbles: true }))
      }, natIn.id)
      await adminPage.waitForSelector('dialog[open] input[type="checkbox"]')
      await adminPage.evaluate(() => {
        const cb = document.querySelector('dialog[open] input[type="checkbox"]')
        if (!cb.checked) cb.click()
      })
      await adminPage.waitForSelector('dialog[open] input[name="tls_sni"]')
      await setInput(adminPage, 'dialog[open] input[name="port"]', '30443')
      await setInput(adminPage, 'dialog[open] textarea[name="targets"]', destVal)
      await setInput(adminPage, 'dialog[open] input[name="tls_sni"]', sniVal)
      await setInput(adminPage, 'dialog[open] input[name="tls_alpn"]', alpnVal)
      await button(adminPage, '创建规则', 'dialog[open]')
      await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
    }
    await createTlsRuleViaUI(`${fix}-sni-baidu`, 'baidu.com', 'http/1.1', '1.1.1.1:8080')
    await createTlsRuleViaUI(`${fix}-sni-cf`, 'cloudflare.com', 'h2', '1.0.0.1:8080')
    await adminPage.waitForFunction(
      prefix => document.body.innerText.includes(`${prefix}-sni-baidu`) && document.body.innerText.includes(`${prefix}-sni-cf`),
      {},
      fix,
    )
    const rulesBody = await adminPage.evaluate(() => document.body.innerText)
    assert.ok(rulesBody.includes('nat-in.example.com:30443'), 'NAT public endpoint must display in rules table')
    assert.ok(rulesBody.includes('本机 :10443'), 'NAT mapped local listen port must display in rules table')
    assert.ok(rulesBody.includes('TLS 入站 (baidu.com)') && rulesBody.includes('TLS 入站 (cloudflare.com)'), 'Both shared-port TLS SNI tags must render')

    // 11b. Verify tls_inbound_policy=2 locks TLS checkbox & disables UDP option in RuleEditor
    await ok('/admin/devicegroup', 'PUT', {
      name: `${fix}-force-tls-in`,
      type: 'DeviceGroupType_Inbound',
      connect_host: 'force-tls.example.com',
      port_range: '30555->10555',
      config: { direct_policy: 1, tls_inbound_policy: 2 },
    }, adminToken)
    const dgAfterForce = await ok('/admin/devicegroup', 'GET', undefined, adminToken)
    const forceIn = dgAfterForce.find(g => g.name === `${fix}-force-tls-in`)
    assert.ok(forceIn, 'created force-TLS inbound device group')
    await adminPage.reload({ waitUntil: 'networkidle0' })
    await visibleText(adminPage, '转发规则')
    await button(adminPage, '新建规则')
    await visibleText(adminPage, '新建规则', 'dialog[open]')
    await adminPage.evaluate(gid => {
      const sel = document.querySelectorAll('dialog[open] select')[0]
      sel.value = String(gid)
      sel.dispatchEvent(new Event('change', { bubbles: true }))
    }, forceIn.id)
    await adminPage.waitForSelector('dialog[open] input[name="tls_sni"]')
    const forceUiState = await adminPage.evaluate(() => {
      const cb = document.querySelector('dialog[open] input[type="checkbox"]')
      const udpOpt = document.querySelector('dialog[open] select[name="protocol"] option[value="udp"]')
      return { checked: cb?.checked, disabled: cb?.disabled, udpDisabled: udpOpt?.disabled }
    })
    assert.deepEqual(forceUiState, { checked: true, disabled: true, udpDisabled: true }, 'policy=2 must auto-check & lock TLS and disable UDP')
    await button(adminPage, '取消', 'dialog[open]')
    await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))

    // 11c. Verify tuneJSON ("编辑配置 JSON") deleting "tls" clears TLS cleanly on a solo port (30001)
    await ok('/user/forward', 'POST', {
      name: `${fix}-json-clear-tls`,
      device_group_in: natIn.id,
      device_group_out: 0,
      listen_port: 30001,
      dest: ['1.1.1.1:8080'],
      config: { tls: [{ sni: 'removable.example.com' }] },
    }, adminToken)
    await adminPage.reload({ waitUntil: 'networkidle0' })
    await adminPage.waitForFunction(prefix => document.body.innerText.includes('TLS 入站 (removable.example.com)'), {}, fix)
    await clickRowAction(adminPage, `${fix}-json-clear-tls`, '更多规则操作')
    await button(adminPage, '编辑配置 JSON', 'dialog[open]')
    await visibleText(adminPage, '编辑配置 JSON', 'dialog[open]')
    await adminPage.evaluate(() => {
      const ta = document.querySelector('dialog[open] textarea')
      const obj = JSON.parse(ta.value)
      delete obj.tls
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set
      setter.call(ta, JSON.stringify(obj, null, 2))
      ta.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await button(adminPage, '确认', 'dialog[open]')
    await adminPage.waitForFunction(() => !document.querySelector('dialog[open]'))
    await adminPage.waitForFunction(() => !document.body.innerText.includes('TLS 入站 (removable.example.com)'))
    console.log('[PASS] 11. NAT port mapping (30443->10443) + shared-port multi-SNI + force-TLS lock + JSON TLS clear UI E2E')
  } finally {
    for (const s of proxySocks) {
      try { s.destroy() } catch { /* ignore */ }
    }
  }

  // Auth rate-limit HTTP 429 burst check at the very end
  let hit429 = false
  for (let i = 0; i < 30; i++) {
    const r = await api('/auth/login', 'POST', { username: regUser, password: 'wrong-password-' + i })
    if (r.status === 429) { hit429 = true; break }
  }
  assert.equal(hit429, true, 'Rapid login failures must trigger HTTP 429 rate limit')
  console.log('[PASS] 7. CanStacked shop pack, live ephemeral node, instant ban kick & 429 rate-limit')

  assert.deepEqual(pageErrors, [], `Unexpected pageerror(s): ${pageErrors.join(' | ')}`)
  console.log('ALL MANUAL PARITY E2E CHECKS PASSED')
} finally {
  for (const p of childrenToKill) {
    try { p.kill('SIGKILL') } catch { /* ignore */ }
  }
  await browser?.close()
  await env.cleanup()
}
