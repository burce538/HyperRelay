"""Linux regression for the remaining legacy frontend parity gaps."""
import contextlib
import functools
import json
import os
import socket
import subprocess
from decimal import Decimal
from pathlib import Path

from selenium import webdriver
from selenium.webdriver.common.by import By
from selenium.webdriver.common.keys import Keys

import client_live as c


assert c.isolated_fixture() or (os.uname().sysname == 'Linux' and c.ROOT == 'https://192.168.0.194:18798')
assert c.PREFIX.startswith('specrepair-')
artifacts = Path(c.ARTIFACTS)
admin = c.api('/auth/login', 'POST', {'username': c.cfg['admin_name'], 'password': c.cfg['admin_password']})['data']


def data(path, method='GET', body=None, token=admin):
    return c.api(path, method, body, auth=token).get('data')


def register(suffix, invite=''):
    return data('/auth/register', 'POST', {'username': c.PREFIX + suffix, 'password': c.cfg['password'], 'invite_code': invite})


site = json.loads(data('/admin/kv/site_info'))
site.update(allow_register=True, allow_single_tunnel=True, allow_looking_glass=True, register_policy=0, register_captcha_policy=0)
data('/admin/kv/site_info', 'PUT', site)
inviter = register('-inviter')
invite = c.PREFIX + '-code'
inviter_id = data('/user/info', token=inviter)['id']
data(f'/admin/user/{inviter_id}', 'POST', {'invite_code': invite})
buyer = register('-buyer', invite)
buyer_id = data('/user/info', token=buyer)['id']
data('/admin/shop/order/accounting', 'POST', {'uid': buyer_id, 'amount': '25.00', 'message': c.PREFIX})
plan = data('/admin/shop/plan', 'PUT', {'name': c.PREFIX + '-plan', 'type': 'PlanType_Month', 'group_id': 1, 'price': '2.00',
                                      'multiple': 1, 'traffic': 1073741824, 'max_rules': 8})
devices = [data('/user/devicegroup', 'PUT', {'name': c.PREFIX + suffix, 'type': 'DeviceGroupType_OutboundByUser'}, buyer)
           for suffix in ('-private-a', '-private-b')]
entry = data('/admin/devicegroup', 'PUT', {'name': c.PREFIX + '-entry', 'type': 'DeviceGroupType_Inbound',
             'port_range': '19941', 'config': {'direct_policy': 2}})
(artifacts / 'seed-groups.json').write_text(json.dumps({'uid': buyer_id, 'ids': [item['id'] for item in devices]}))


def visit(token, path, title):
    c.driver.get(c.ROOT + '/console/')
    c.driver.execute_script("sessionStorage.setItem('hyperrelay.console.session', arguments[0]);", token)
    c.driver.get(c.ROOT + '/console/#' + path)
    c.driver.refresh()
    c.text(title, 'h1' if token else 'h2')
    c.wait(lambda: not any('加载' in e.text for e in c.elements('[role=status]')))


def element(selector):
    return c.wait(lambda: next(iter(c.elements(selector)), None))


def mark_section(heading, level='h2'):
    header = c.wait(lambda: next((h for h in c.elements(f'main {level}') if h.text == heading), None))
    section = header.find_element(By.XPATH, './ancestor::section[1]')
    c.driver.execute_script("arguments[0].setAttribute('data-audit','section');", section)
    return 'section[data-audit=section]'


def purchase():
    visit(buyer, '/shop', '套餐商城')
    c.click('购买套餐', mark_section(plan['name']))
    c.text('¥2.00', 'dialog[open]')
    c.confirm()


def finance():
    visit(admin, '/admin/settings', '系统设置')
    scope = mark_section('邀请返佣')
    c.field('enable', True, scope)
    c.field('cycle', True, scope)
    c.field('rate', '10', scope)
    c.click('保存', scope)
    c.confirm()
    config = json.loads(data('/admin/kv/invite_config'))
    assert Decimal(config['commission_rate']) == Decimal('0.10')
    rejected = c.api('/admin/kv/invite_config', 'PUT', {**config, 'commission_rate': '10'}, admin, success=False)
    assert rejected['code'] != 0 and '0%' in rejected['msg']
    rejected = c.api(f'/admin/user/{inviter_id}', 'POST', {'invite_config': '{"commission_rate":"1.1"}'}, admin, success=False)
    assert rejected['code'] != 0 and '0%' in rejected['msg']
    purchase()
    assert Decimal(data('/user/info', token=buyer)['balance']) == Decimal('23.00')
    assert Decimal(data('/user/info', token=inviter)['aff_balance']) == Decimal('0.20')
    assert len(data('/user/aff/log', token=inviter)) == 1
    visit(admin, '/admin/settings', '系统设置')
    scope = mark_section('邀请返佣')
    assert element(scope + ' input[name=rate]').get_attribute('value') == '10'
    c.field('rate', '0', scope)
    c.click('保存', scope)
    c.confirm()
    purchase()
    assert Decimal(data('/user/info', token=buyer)['balance']) == Decimal('21.00')
    assert Decimal(data('/user/info', token=inviter)['aff_balance']) == Decimal('0.20')
    assert len(data('/user/aff/log', token=inviter)) == 1


def notification():
    data('/user/notification/settings', 'PUT', [])
    visit(admin, '/admin/push_settings', '推送设置')
    scope = mark_section('Telegram 通知范围')
    c.field('updown', 1, scope)
    search = element(scope + ' input[type=search]')
    search.send_keys(entry['name'])
    visible = c.elements(scope + ' input[name=device]')
    assert [item.get_attribute('value') for item in visible] == [str(entry['id'])]
    visible[0].click()
    search.send_keys(Keys.CONTROL, 'a')
    search.send_keys(Keys.BACKSPACE)
    c.field('updown', 2, scope)
    assert element(scope + f' input[name=device][value="{entry["id"]}"]').is_selected()
    c.click('保存通知范围', scope)
    c.confirm()
    stored = next(item for item in data('/user/notification/settings') if item['msg_type'] == 'updown')
    assert stored['mode'] == 2 and stored['list'] == str(entry['id'])

    c.navigate('/admin/push_settings', '推送设置')
    scope = mark_section('全局默认设置', 'h3')
    for item in c.elements(scope + ' input[type=checkbox]')[:2]:
        if not item.is_selected():
            item.click()

    def seconds(grace, retention):
        for item, value in zip(c.elements(scope + ' input[type=number]')[:2], (grace, retention), strict=True):
            item.send_keys(Keys.CONTROL, 'a')
            item.send_keys(str(value))

    seconds(60, 30)
    c.click('保存离线设置', scope)
    c.text('全局离线保留期必须大于离线宽限期', scope + ' [role=alert]')
    invalid = {'default': {'enable_offline_node_time': True, 'offline_node_time': 60,
                            'enable_offline_node_retention_time': True, 'offline_node_retention_time': 30}}
    assert c.api('/admin/kv/device-offline-notify-config', 'PUT', invalid, admin, success=False)['code'] != 0
    seconds(60, 120)
    c.click('保存离线设置', scope)
    c.confirm()
    defaults = json.loads(data('/admin/kv/device-offline-notify-config'))['default']
    assert defaults['offline_node_time'] == 60 and defaults['offline_node_retention_time'] == 120


def account_devices():
    visit(buyer, '/userinfo', '个人资料')
    element('main a[href="#/shop"]').click()
    c.text('套餐商城', 'h1')
    c.navigate('/userinfo', '个人资料')
    c.click('续费')
    for clue in ('当前套餐', plan['name'], '当前到期时间', '续费金额', '重置本周期已用流量', '隐藏套餐'):
        c.text(clue, 'dialog[open]')
    c.click('关闭', 'dialog[open]')

    c.wait(lambda: (artifacts / 'seed-ready').exists(), timeout=45)
    data('/admin/kv/site_info', 'PUT', {**site, 'allow_single_tunnel': False})
    visit(buyer, '/device_group', '设备组与单端隧道')
    assert not c.elements('nav a[href="#/device_group"]')
    assert all(item['traffic_used'] > 0 for item in data('/user/devicegroup', token=buyer) if item['id'] in {g['id'] for g in devices})
    for group in devices:
        c.row(group['name']).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
    c.click('批量清零流量')
    c.confirm()
    actual = {row['id']: row['traffic_used'] for row in data('/user/devicegroup', token=buyer)}
    assert [actual[group['id']] for group in devices] == [0, 0]
    data('/admin/kv/site_info', 'PUT', site)


def ledger_and_signup():
    visit(buyer, '/orders', '我的订单')
    c.select('select[aria-label="每页条数"]', 500)
    details = c.wait(lambda: next((e for e in c.elements('main details summary') if e.text == '多选订单类型'), None))
    details.click()
    labels = details.find_element(By.XPATH, '..').find_elements(By.TAG_NAME, 'label')
    for label in labels:
        if label.text in ('余额购买或续费', '手工记账'):
            label.find_element(By.TAG_NAME, 'input').click()
    c.wait(lambda: len(c.elements('main tbody tr.resource-row')) == 3)
    c.text('已选 2 项', 'main select[aria-label="订单类型"]')
    c.reload_page('我的订单')
    assert element('select[aria-label="每页条数"]').get_attribute('value') == '500'
    visit('', '/register/' + invite, '注册账号')
    assert element('input[name=invite_code]').get_attribute('value') == invite
    c.click('显示密码')
    c.click('显示确认密码')
    assert all(element(f'input[name={name}]').get_attribute('type') == 'text' for name in ('password', 'confirmation'))
    c.click('隐藏密码')
    assert element('input[name=password]').get_attribute('type') == 'password'


@contextlib.contextmanager
def udp_node():
    target = os.environ.get('HYPERRELAY_SPEC_ECHO', '192.168.0.107:19942')
    target_ip = target.split(':', 1)[0]
    with (artifacts / 'node.log').open('w') as output:
        args = [str(artifacts / 'node'), '-u', c.ROOT, '-t', entry['token'], '-state-dir', str(artifacts / f'node-state-{entry["id"]}')]
        process = subprocess.Popen(args, stdout=output, stderr=output, env={**os.environ,
            'SSL_CERT_FILE': '/opt/hyperrelay/security-p0/tls.crt', 'HYPERRELAY_ALLOW_TARGETS': target_ip + '/32'})
        try:
            yield target
        finally:
            process.terminate()
            process.wait(timeout=15)


def route_and_probe():
    visit(admin, '/admin/device_group', '设备组管理')
    c.row_action(entry['name'], '编辑')
    c.field('udp_smart_bind', True)
    c.confirm()
    entry_saved = next(item for item in data('/admin/devicegroup') if item['id'] == entry['id'])
    assert json.loads(entry_saved['config'])['udp_smart_bind']

    with udp_node() as target:
        def observation():
            return next((group['servers'][0] for group in data('/system/node/status') if group['id'] == entry['id']), {})

        c.wait(lambda: observation().get('online'), timeout=32)
        data('/user/forward', 'POST', {'name': c.PREFIX + '-udp', 'device_group_in': entry['id'], 'device_group_out': 0,
             'listen_port': 19941, 'protocol': 'udp', 'dest': [target]}, buyer)
        c.wait(lambda: any(row.get('active_port') == 19941 and row.get('state') == 'running'
                           for row in (data(f'/admin/devicegroup/{entry["id"]}/rule_status')['results'] or [])), timeout=25)
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
            sock.bind(('127.0.0.1', 0))
            sock.settimeout(7)
            sent = {b'first ingress address': '127.0.0.1', b'second ingress address': '127.0.0.2'}
            for packet, address in sent.items():
                sock.sendto(packet, (address, 19941))
            seen = dict((packet, peer[0]) for packet, peer in (sock.recvfrom(2048), sock.recvfrom(2048)))
            assert seen == sent, seen
        server = observation()
        assert server['system_info']['hostname'] == socket.gethostname() and server['last_sync'] > 0
        visit(admin, '/nodes', '节点探针')
        c.row_action(entry['name'], '详情')
        c.text(socket.gethostname(), 'dialog[open]')
        c.text('最近规则同步', 'dialog[open]')
        c.click('关闭', 'dialog[open]')
        c.row_action(entry['name'], '本地备注')
        c.field('note', '双地址 UDP 样机')
        c.confirm()
        c.click('卡片视图')
        c.wait(lambda: c.elements('.probe-card'))
        c.select('main select', entry['id'])
        assert len(c.elements('.probe-card')) == 1
        c.click('切换到用户视角')
        assert not c.elements('.probe-card button.danger')
        c.reload_page('节点探针')
        c.wait(lambda: c.elements('.probe-card'))
        assert any(button.text == '切换到管理员视角' for button in c.elements('main button'))
        c.click('切换到管理员视角')
        summary = c.wait(lambda: next((e for e in c.elements('main summary') if e.text == '探针偏好'), None))
        summary.click()
        c.click('优先显示本地备注')
        c.text('双地址 UDP 样机', '.probe-card h3')
        c.click('刷新间隔')
        c.field('foreground', '3000')
        c.field('background', '10000')
        c.confirm()
        c.reload_page('节点探针')
        key = 'hyperrelay.console.probe.' + str(data('/user/info')['id'])
        assert c.driver.execute_script('return JSON.parse(localStorage.getItem(arguments[0])).refresh.background', key) == 10000

    visit(buyer, '/forward_rules', '转发规则')
    c.text('今日转发量（未计倍率）')
    c.select('[aria-label="规则每页条数"]', 100)
    c.reload_page('转发规则')
    assert element('[aria-label="规则每页条数"]').get_attribute('value') == '100'
    c.row_action(c.PREFIX + '-udp', '更多规则操作')
    c.click('运行诊断', 'dialog[open]')
    c.confirm()
    for item in ('入口诊断', '出口诊断', '面板反馈'):
        c.text(item, 'main h3')


def menus():
    pages = [(buyer, route, heading) for route, heading in (
        ('/', '概览'), ('/forward_rules', '转发规则'), ('/device_group', '设备组与单端隧道'), ('/nodes', '节点探针'),
        ('/looking_glass', '网络拨测'), ('/shop', '套餐商城'), ('/orders', '我的订单'), ('/afflog', '邀请返佣'), ('/userinfo', '个人资料'))]
    pages += [(admin, route, heading) for route, heading in (
        ('/admin/main', '管理概览'), ('/admin/users', '用户管理'), ('/admin/user_group', '用户组'), ('/admin/device_group', '设备组管理'),
        ('/admin/plans', '套餐管理'), ('/admin/orders', '订单管理'), ('/admin/afflog', '返佣记录'), ('/admin/redeem', '兑换码管理'),
        ('/admin/settings', '系统设置'), ('/admin/push_settings', '推送设置'))]
    for token, route, heading in pages:
        visit(token, route, heading)
        assert not c.elements('main [role=alert]'), route


options = webdriver.ChromeOptions()
for arg in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1440,965'):
    options.add_argument(arg)
c.driver = webdriver.Chrome(options=options)


def checked(label, action):
    action()
    c.check(True, label)


try:
    for label, action in [('10% 与 0% 真实购买及 API 越界拒绝', finance), ('通知名单检索保存及离线时间验证', notification),
                          ('个人资料充值与续费和普通用户两组批量清零', account_devices), ('订单多选分页记忆及注册密码显隐', ledger_and_signup),
                          ('真实 UDP 双地址回包、探针本地偏好和规则诊断', route_and_probe), ('19 个菜单加载', menus)]:
        c.run(label, functools.wraps(action)(lambda label=label, action=action: checked(label, action)))
finally:
    c.driver.quit()
assert len(c.results) == 6 and all(item['status'] == 'PASS' for item in c.results)
