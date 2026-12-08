import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'
import { createServer } from 'node:http'
import puppeteer from 'puppeteer-core'

const server = new URL(process.env.CONSOLE_TEST_BASE)
assert.equal(process.platform, 'linux', 'Run the browser regression on Linux')
assert.equal(server.hostname, '127.0.0.1', 'Use an isolated Master on loopback')
const base = server.origin
const consoleURL = base + '/console/'
const password = process.env.CONSOLE_TEST_PASSWORD
const executablePath = process.env.CONSOLE_TEST_CHROMIUM || '/usr/bin/chromium'
const username = process.env.CONSOLE_TEST_ADMIN || 'console-admin'
assert.ok(password, 'CONSOLE_TEST_PASSWORD is required')
const fixture = 'ui-' + randomBytes(3).toString('hex')
const userName = fixture + '-user'
const userPassword = randomBytes(12).toString('hex')

async function api(path, method = 'GET', body, token) {
  const response = await fetch(base + '/api/v1' + path, {
    method, body: JSON.stringify(body),
    headers: { 'Content-Type': 'application/json', ...(token ? { Authorization: 'Bearer ' + token } : {}) },
  })
  return response.json()
}

async function ok(path, method, body, token) {
  const response = await api(path, method, body, token)
  assert.equal(response.code, 0, path + ' returned an error')
  return response.data
}

const adminToken = await ok('/auth/login', 'POST', { username, password })
const groups = await ok('/admin/devicegroup', 'GET', undefined, adminToken)
const ingress = groups.find(group => group.type === 'DeviceGroupType_Inbound')
const egress = groups.find(group => group.type === 'DeviceGroupType_OutboundBySite')
assert.ok(ingress && egress, 'The isolated database must have the default device groups')

const browser = await puppeteer.launch({
  executablePath,
  args: process.getuid() === 0 ? ['--no-sandbox', '--disable-dev-shm-usage'] : ['--disable-dev-shm-usage'],
})
const adminContext = await browser.createBrowserContext()
const userContext = await browser.createBrowserContext()
const admin = await adminContext.newPage()
const user = await userContext.newPage()
const errors = []
for (const page of [admin, user]) {
  page.setDefaultTimeout(12000)
  page.on('pageerror', error => errors.push(error.message))
  await page.setViewport({ width: 1366, height: 900 })
}

async function visibleText(page, text, within = 'body') {
  await page.waitForFunction((text, selector) => document.querySelector(selector)?.innerText.includes(text), {}, text, within)
}

async function button(page, label, scope = 'body') {
  await page.waitForFunction((label, scope) => [...document.querySelectorAll(scope + ' button')].some(element =>
    !element.disabled && (element.textContent.trim() === label || element.getAttribute('aria-label') === label)
    && (!element.closest('dialog') || element.closest('dialog').open)), {}, label, scope)
  await page.evaluate((label, scope) => [...document.querySelectorAll(scope + ' button')].find(element =>
    !element.disabled && (element.textContent.trim() === label || element.getAttribute('aria-label') === label)
    && (!element.closest('dialog') || element.closest('dialog').open)).click(), label, scope)
}

async function field(page, name, value, scope = 'dialog[open]') {
  const selector = `${scope} [name="${name}"]`
  const property = await page.$eval(selector, element => ({ tag: element.tagName, type: element.type, checked: element.checked }))
  if (property.tag === 'SELECT') {
    assert.notEqual((await page.select(selector, String(value))).length, 0, 'Missing select option for ' + name)
  } else if (property.type === 'checkbox') {
    if (property.checked !== value) await page.click(selector)
  } else {
    await page.$eval(selector, element => { element.focus(); element.select() })
    await page.keyboard.press('Backspace')
    if (value !== '') await page.keyboard.type(String(value))
  }
}

async function goto(page, route, title) {
  await page.goto(consoleURL + '#' + route)
  await visibleText(page, title, 'main')
}

async function dialog(page, title, values = {}, submit = '确认') {
  await visibleText(page, title, 'dialog[open]')
  for (const [name, value] of Object.entries(values)) await field(page, name, value)
  if (title === '手工记账') await button(page, '预览', 'dialog[open]')
  await button(page, submit, 'dialog[open]')
  await page.waitForSelector('dialog[open]', { hidden: true })
}

async function rowAction(page, rowText, label) {
  await page.waitForFunction((text, label) => [...document.querySelectorAll('tbody tr')].some(row => row.innerText.includes(text) &&
    [...row.querySelectorAll('button')].some(element => element.textContent.trim() === label || element.getAttribute('aria-label') === label)
  ), {}, rowText, label)
  await page.evaluate((text, label) => [...document.querySelectorAll('tbody tr')].find(row => row.innerText.includes(text))
    .querySelectorAll('button').forEach(element => {
      if (element.textContent.trim() === label || element.getAttribute('aria-label') === label) element.click()
    }), rowText, label)
}

async function signIn(page, name, pass) {
  await goto(page, '/login', '登录控制台')
  await field(page, 'username', name, '.login-form')
  await field(page, 'password', pass, '.login-form')
  await button(page, '登录', '.login-form')
  await visibleText(page, '概览', 'main')
}

const pass = text => console.log('PASS ' + text)
const userToken = () => user.evaluate(() => sessionStorage.getItem('hyperrelay.console.session'))

const checkoutServer = createServer((request, response) => {
  const checkout = new URL(request.url, base)
  const returnURL = checkout.searchParams.get('return_url')
  if (checkout.pathname !== '/submit.php' || returnURL !== consoleURL + '#/orders') {
    response.writeHead(400).end('Unexpected checkout return URL')
    return
  }
  response.writeHead(302, { Location: returnURL }).end()
})

try {
  await admin.emulateMediaFeatures([{ name: 'prefers-color-scheme', value: 'dark' }])
  await signIn(admin, username, password)
  assert.equal(await admin.$eval('html', html => html.dataset.theme), 'dark')
  await button(admin, '切换浅色主题')
  await admin.reload()
  await visibleText(admin, '概览', 'main')
  assert.equal(await admin.$eval('html', html => html.dataset.theme), 'light')

  await goto(user, '/register', '注册账号')
  await user.waitForSelector('.login-form [name="confirmation"]')
  await field(user, 'username', userName, '.login-form')
  await field(user, 'password', userPassword, '.login-form')
  await field(user, 'confirmation', userPassword, '.login-form')
  await button(user, '注册', '.login-form')
  await visibleText(user, '概览', 'main')
  const info = await ok('/user/info', 'GET', undefined, await userToken())
  assert.equal(info.username, userName)
  pass('1 登录、注册、深浅主题、刷新恢复会话')

  await goto(admin, '/admin/settings', '系统设置')
  await admin.waitForSelector('form textarea[name="value"]')
  await field(admin, 'value', '公告 ' + fixture, 'main form')
  const notice = await admin.$('main textarea[name="value"]')
  await notice.evaluate(element => element.form.requestSubmit())
  await dialog(admin, '保存站点公告')
  await user.reload()
  await visibleText(user, '公告 ' + fixture, 'main')
  pass('3/8/18 站点公告保存后用户概览可见')

  await goto(user, '/userinfo', '个人资料')
  await button(user, '开启自动续费')
  await dialog(user, '开启自动续费')
  assert.equal((await ok('/user/info', 'GET', undefined, await userToken())).auto_renew, true)
  await button(user, '修改邀请码')
  await dialog(user, '修改邀请码', { invite_code: fixture + 'invite' })
  assert.equal((await ok('/user/info', 'GET', undefined, await userToken())).invite_code, fixture + 'invite')
  await button(user, '编辑通知')
  await dialog(user, '消息通知设置', { msg_type: 'order_paid', mode: 1 }, '保存')
  assert.ok((await ok('/user/notification/settings', 'GET', undefined, await userToken())).some(item => item.msg_type === 'order_paid'))
  pass('2/17 账户资料、邀请码、自动续费与通知')

  await goto(admin, '/admin/main', '管理概览')
  await visibleText(admin, '转发规则', 'main')
  await admin.select('main select', 'yesterday')
  await visibleText(admin, '用户昨日计费流量排行', 'main')
  await visibleText(admin, '节点昨日实测流量排行', 'main')
  await goto(admin, '/admin/push_settings', '推送设置')
  await admin.waitForSelector('form input[name="token"]')
  const telegram = await admin.$('form input[name="token"]')
  await telegram.evaluate(element => element.form.requestSubmit())
  await dialog(admin, '保存Telegram Bot')
  await visibleText(admin, '保存成功', 'main')
  pass('7/9 管理概览和推送配置')

  await goto(admin, '/admin/user_group', '用户组')
  await button(admin, '新建', 'main')
  await dialog(admin, '新建用户组', { name: fixture + '-group' }, '保存')
  await visibleText(admin, fixture + '-group', 'tbody')
  const userGroups = await ok('/admin/usergroup', 'GET', undefined, adminToken)
  const group = userGroups.find(row => row.name === fixture + '-group')
  assert.ok(group)
  pass('11 创建用户组')

  await goto(admin, '/admin/users', '用户管理')
  await visibleText(admin, userName, 'tbody')
  await rowAction(admin, userName, '编辑')
  await dialog(admin, '编辑用户管理', { group_id: group.id, allow_device: true }, '保存')
  const scoped = await ok('/user/info', 'GET', undefined, await userToken())
  assert.equal(scoped.group_id, group.id)
  assert.equal(scoped.allow_device, true)
  await goto(admin, `/admin/users/${info.id}/rules`, '代管规则')
  await visibleText(admin, '暂无转发规则', 'tbody')
  await goto(user, '/admin/users', '访问受限')
  assert.equal((await api('/admin/user', 'GET', undefined, await userToken())).code, 403)
  await ok(`/admin/user/${info.id}`, 'POST', { allow_device: false }, adminToken)
  await user.reload()
  pass('10 用户编辑、代管规则和普通用户权限')

  await goto(admin, '/admin/device_group', '设备组管理')
  await button(admin, '新建设备组')
  await dialog(admin, '新建设备组', { name: fixture + '-device', type: 'DeviceGroupType_AgentOnly' })
  await visibleText(admin, fixture + '-device', 'tbody')
  await button(admin, '新建文件夹')
  await dialog(admin, '新建文件夹', { name: fixture + '-folder' })
  await rowAction(admin, fixture + '-device', '更多设备组操作')
  await button(admin, '移动文件夹', 'dialog[open]')
  const { folders } = await ok('/admin/devicegroup/folder', 'GET', undefined, adminToken)
  await dialog(admin, '移动到文件夹', { folder_id: folders.find(row => row.name === fixture + '-folder').id })
  const tunnelLink = '#console-nav a[href="#/device_group"]'
  assert.equal(await user.$eval(tunnelLink, link => link.innerText.trim()), '单端隧道')
  await user.click(tunnelLink)
  await visibleText(user, '设备组与单端隧道', 'main')
  await button(user, '新建单端隧道')
  await dialog(user, '新建单端隧道', { name: fixture + '-tunnel' })
  await visibleText(user, fixture + '-tunnel', 'tbody')
  assert.equal(await user.$$eval('tbody tr', rows => rows.length), 1)
  await user.bringToFront()
  await rowAction(user, fixture + '-tunnel', '部署')
  await visibleText(user, '节点部署', 'dialog[open]')
  assert.match(await user.$eval('dialog[open] textarea', input => input.value), /hyperrelay-install\.sh.* -o -t /)
  await button(user, '复制在线安装命令', 'dialog[open]')
  await visibleText(user, '已复制', 'dialog[open]')
  await visibleText(user, '离线下载', 'dialog[open]')
  assert.match(await user.$eval('dialog[open] a', link => link.pathname), /hyperrelay-offline-linux-/)
  await button(user, '查看节点配置', 'dialog[open]')
  await visibleText(user, fixture + '-tunnel', 'dialog[open] pre')
  await button(user, '关闭', 'dialog[open]')
  await rowAction(user, fixture + '-tunnel', '更多设备组操作')
  await button(user, '调整排序', 'dialog[open]')
  await dialog(user, '调整设备组排序', { show_order: 17 })
  const device = (await ok('/user/devicegroup', 'GET', undefined, await userToken())).find(item => item.name === fixture + '-tunnel')
  assert.equal(device.show_order, 17)
  const site = JSON.parse(await ok('/guest/kv/site_info'))
  await ok('/admin/kv/site_info', 'PUT', { ...site, allow_single_tunnel: false, allow_looking_glass: false }, adminToken)
  const siteReloaded = user.waitForResponse(response => response.url() === base + '/api/v1/guest/kv/site_info')
  await user.reload()
  assert.equal(JSON.parse((await (await siteReloaded).json()).data).allow_single_tunnel, false)
  await visibleText(user, fixture + '-tunnel', 'tbody')
  assert.equal(await user.$$eval('main button', buttons => buttons.some(item => item.textContent.includes('新建单端隧道'))), false)
  await goto(admin, '/device_group', '设备组与单端隧道')
  await button(admin, '新建单端隧道')
  await visibleText(admin, '新建单端隧道', 'dialog[open]')
  await button(admin, '取消', 'dialog[open]')
  assert.equal(await user.$('#console-nav a[href="#/looking_glass"]'), null)
  await goto(user, '/looking_glass', '站点未开放网络拨测。')
  assert.equal(await user.$$eval('main button', buttons => buttons.some(item => item.textContent.includes('开始拨测'))), false)
  await ok('/admin/kv/site_info', 'PUT', site, adminToken)
  await user.reload()
  pass('5/15 创建设备组、文件夹移动、普通用户按站点开放策略创建单端隧道')
  pass('单端隧道部署命令与剪贴板、配置预览、排序及站点关闭拨测')

  await goto(user, '/forward_rules', '转发规则')
  await button(user, '批量导入')
  await dialog(user, '批量导入规则', {
    device_group_in: ingress.id, device_group_out: egress.id,
    content: fixture + '-rule,service.example.com:443',
  })
  await visibleText(user, fixture + '-rule', 'tbody')
  await rowAction(user, fixture + '-rule', '暂停规则')
  await visibleText(user, '规则已暂停', 'main')
  await rowAction(user, fixture + '-rule', '恢复规则')
  await visibleText(user, '规则已恢复', 'main')
  await rowAction(user, fixture + '-rule', '更多规则操作')
  await button(user, '编辑配置 JSON', 'dialog[open]')
  await dialog(user, '编辑配置 JSON', { config: JSON.stringify({ protocol: 'all', dest: ['service.example.com:443'], speed_limit: 128000 }) })
  const [savedRule] = await ok('/user/forward', 'GET', undefined, await userToken())
  assert.equal(JSON.parse(savedRule.config).protocol, 'all')
  await user.waitForSelector('input[aria-label="选择 ' + fixture + '-rule"]')
  await user.click('input[aria-label="选择 ' + fixture + '-rule"]')
  await button(user, '批量导出')
  await visibleText(user, '批量导出规则', 'dialog[open]')
  const exported = JSON.parse(await user.$eval('dialog[open] textarea', input => input.value))
  assert.deepEqual(exported, { ...JSON.parse(savedRule.config), name: savedRule.name, listen_port: savedRule.listen_port })
  await button(user, '复制规则 JSON', 'dialog[open]')
  await visibleText(user, '已复制', 'dialog[open]')
  await button(user, '关闭', 'dialog[open]')
  pass('6 批量规则、暂停恢复与高级配置')
  pass('批量导出内容可直接用于批量导入')

  await goto(admin, '/admin/users', '用户管理')
  await button(admin, '搜索用户规则')
  await dialog(admin, '搜索用户规则', { listen_port: savedRule.listen_port, dest: 'service.example.com' }, '搜索')
  const results = 'section[aria-label="用户规则搜索结果"]'
  await visibleText(admin, savedRule.name, results)
  await visibleText(admin, userName, results)
  await admin.click(results + ' a[href="#/admin/users/' + info.id + '/rules"]')
  await visibleText(admin, '代管规则', 'main h1')
  await visibleText(admin, savedRule.name, 'tbody')
  pass('管理员按端口与目标跨用户搜索，并从结果进入代管规则')

  await goto(admin, '/admin/plans', '套餐管理')
  await button(admin, '新建', 'main')
  await dialog(admin, '新建套餐管理', {
    name: fixture + '-plan', price: 2, group_id: group.id, traffic: 1048576, max_rules: 20,
  }, '保存')
  await visibleText(admin, fixture + '-plan', 'tbody')
  const plan = (await ok('/admin/shop/plan', 'GET', undefined, adminToken)).find(row => row.name === fixture + '-plan')
  await rowAction(admin, fixture + '-plan', '同步订阅')
  await dialog(admin, '同步订阅', { update_traffic: true })
  pass('13 创建套餐并同步订阅')

  await goto(admin, '/admin/orders', '订单管理')
  await button(admin, '手工记账')
  await dialog(admin, '手工记账', { uid: info.id, amount: 12, message: fixture + '-deposit' })
  await visibleText(admin, fixture + '-deposit', 'tbody')
  await goto(user, '/shop', '套餐商城')
  await visibleText(user, fixture + '-plan', 'main')
  await button(user, '购买套餐', `.plan-grid section:nth-child(${(await ok('/user/shop/plan', 'GET', undefined, await userToken())).findIndex(row => row.id === plan.id) + 1})`)
  await dialog(user, '购买套餐')
  await goto(user, '/orders', '我的订单')
  await visibleText(user, fixture + '-plan', 'tbody')
  pass('4/12 手工记账、商城购买、用户订单与管理端订单')

  await new Promise(resolve => checkoutServer.listen(0, '127.0.0.1', resolve))
  const gateway = 'http://127.0.0.1:' + checkoutServer.address().port
  await ok('/admin/kv/payment_info', 'PUT', { min_deposit: 1, gateways: [{
    name: fixture, type: 'epay', enable: true, url: gateway, pid: 'test-merchant',
    secret: randomBytes(16).toString('hex'), callback_host: base, fee_ratio: 0,
  }] }, adminToken)
  await goto(user, '/shop', '套餐商城')
  await button(user, '充值')
  await dialog(user, '余额充值', { amount: 2, gateway_name: fixture })
  const payLink = 'main a[href^="' + gateway + '/submit.php"]'
  await user.waitForSelector(payLink)
  const firstCheckout = await user.$eval(payLink, link => ({ href: link.href, target: link.target }))
  assert.equal(firstCheckout.target, '_self')
  const checkoutParams = new URL(firstCheckout.href).searchParams
  assert.equal(checkoutParams.get('return_url'), consoleURL + '#/orders')
  const orderNo = checkoutParams.get('out_trade_no')
  await user.click(payLink)
  await visibleText(user, orderNo, 'tbody')
  assert.equal(user.url(), consoleURL + '#/orders')
  assert.ok(await userToken())
  await rowAction(user, orderNo, '继续支付')
  await dialog(user, '继续支付')
  await user.waitForSelector(payLink)
  assert.equal(await user.$eval(payLink, link => new URL(link.href).searchParams.get('return_url')), consoleURL + '#/orders')
  pass('新建充值与继续支付均返回新版订单页，并保留浏览器登录')

  await goto(admin, '/admin/redeem', '兑换码管理')
  await button(admin, '导入兑换码')
  const code = fixture + 'code'
  await dialog(admin, '导入兑换码', { plan_id: plan.id, discount_ratio: 1, count: 1, codes: code })
  await visibleText(admin, code, 'tbody')
  await goto(user, '/shop', '套餐商城')
  await button(user, '卡密兑换')
  await dialog(user, '查看兑换信息', { code })
  await button(user, '确认兑换')
  await dialog(user, '确认兑换')
  await visibleText(user, '兑换成功', 'main')
  await goto(admin, '/admin/redeem', '兑换码管理')
  await visibleText(admin, code, 'tbody')
  await admin.evaluate(code => [...document.querySelectorAll('tbody tr')]
    .find(row => row.innerText.includes(code)).querySelector('input[type="checkbox"]').click(), code)
  await button(admin, '删除选中', 'main')
  await dialog(admin, '删除记录')
  assert.equal((await ok(`/admin/shop/redeem?code=${encodeURIComponent(code)}`, 'GET', undefined, adminToken)).length, 0)
  pass('14 导入兑换码、查询、兑换与批量删除')

  await goto(admin, '/admin/afflog', '返佣记录')
  await button(admin, '手工记账')
  await dialog(admin, '手工记账', { uid: info.id, amount: 3, message: fixture + '-commission' })
  await goto(user, '/afflog', '邀请返佣')
  await visibleText(user, fixture + '-commission', 'tbody')
  await button(user, '转入余额')
  await dialog(user, '佣金转入余额', { amount: 1 })
  pass('16 管理端返佣记账、用户记录与佣金转余额')

  for (const view of ['/nodes', '/nodes/compact']) {
    await goto(admin, view, '节点探针')
    await visibleText(admin, '实时更新已连接', 'main')
    await visibleText(admin, ingress.name, 'tbody')
    const disk = await admin.evaluate(name => [...document.querySelectorAll('tbody tr')]
      .find(row => row.querySelector('[data-label="节点"]')?.textContent === name)
      ?.querySelector('[data-label="硬盘"]')?.textContent, ingress.name)
    assert.equal(disk ?? null, view === '/nodes' ? '—' : null)
  }
  await goto(user, '/looking_glass', '网络拨测')
  await visibleText(user, '暂无可用的在线节点', 'main')
  await button(user, '刷新节点')
  await visibleText(user, '暂无可用的在线节点', 'main')
  await goto(admin, `/terminal/node-${ingress.id}`, '节点终端')
  await button(admin, '连接终端')
  await visibleText(admin, '节点不在线', '[role=alert]')
  assert.notEqual((await api(`/system/node/terminal/node-${ingress.id}`, 'POST', undefined, adminToken)).code, 0)
  pass('探针推送与拉取、无在线节点状态、拒绝离线终端')

  await goto(admin, '/admin/settings', '系统设置')
  await admin.waitForSelector('form select[name="diagnose_hide_ip"]')
  const siteForm = 'form:has(select[name="diagnose_hide_ip"])'
  await field(admin, 'diagnose_hide_ip', 2, siteForm)
  await field(admin, 'theme_policy', 2, siteForm)
  await field(admin, 'transparent_theme_bg_desktop', '/console/background-fixture.png', siteForm)
  await field(admin, 'transparent_theme_bg_mobile', '/console/background-mobile-fixture.png', siteForm)
  await admin.$eval(siteForm, form => form.requestSubmit())
  await dialog(admin, '保存站点与注册')
  const configured = JSON.parse(await ok('/guest/kv/site_info'))
  assert.equal(configured.diagnose_hide_ip, 2)
  assert.equal(configured.theme_policy, 2)
  await button(admin, '切换透明主题')
  assert.ok(await admin.$('.workspace.site-background'))
  await admin.reload()
  await admin.waitForSelector('.workspace.site-background')
  assert.match(await admin.$eval('.workspace', element => getComputedStyle(element).backgroundImage), /background-fixture\.png/)
  await button(admin, '切换经典主题')
  assert.equal(await admin.$('.workspace.site-background'), null)
  pass('昨日流量排行、诊断隐私设置和透明背景主题持久化')

  const headings = {
    '/': '概览', '/forward_rules': '转发规则', '/device_group': '设备组与单端隧道',
    '/nodes': '节点探针', '/looking_glass': '网络拨测', '/shop': '套餐商城', '/orders': '我的订单',
    '/afflog': '邀请返佣', '/userinfo': '个人资料', '/admin/main': '管理概览',
    '/admin/users': '用户管理', '/admin/user_group': '用户组', '/admin/device_group': '设备组管理',
    '/admin/plans': '套餐管理', '/admin/orders': '订单管理', '/admin/afflog': '返佣记录',
    '/admin/redeem': '兑换码管理', '/admin/settings': '系统设置', '/admin/push_settings': '推送设置',
  }
  const navRoutes = await admin.$$eval('#console-nav a[href^="#/"]', links => links.map(link => link.hash.slice(1)))
  assert.deepEqual(navRoutes.slice().sort(), Object.keys(headings).sort())
  for (const route of navRoutes) {
    const link = '#console-nav a[href="#' + route + '"]'
    await admin.click(link)
    await admin.waitForFunction(title => document.querySelector('main h1')?.textContent === title, {}, headings[route])
    assert.equal(await admin.$eval(link, element => element.getAttribute('aria-current')), 'page')
  }
  await goto(admin, '/missing-page', '页面不存在')
  pass('逐一点击 19 个菜单页并核对标题和导航选中状态')

  for (const width of [375, 390]) {
    await user.setViewport({ width, height: 844 })
    await goto(user, '/forward_rules', '转发规则')
    assert.ok(await user.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  }
  await button(user, '打开导航')
  assert.equal(await user.$eval('button[aria-controls="console-nav"]', node => node.getAttribute('aria-expanded')), 'true')
  const token = await userToken()
  await button(user, '退出登录')
  await visibleText(user, '登录控制台')
  assert.equal((await api('/user/info', 'GET', undefined, token)).code, 401)
  assert.deepEqual(errors, [])
  pass('375–390px 布局、移动导航及退出使服务端会话失效')
} finally {
  checkoutServer.close()
  await browser.close()
}
