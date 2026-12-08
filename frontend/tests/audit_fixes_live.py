"""Regression of the 19-page audit against a dedicated Linux Master and Chromium."""
import json
import os
import secrets
from decimal import Decimal

from selenium import webdriver
from selenium.webdriver.common.by import By

import client_live as c


assert c.isolated_fixture() or (os.uname().sysname == 'Linux' and c.ROOT == 'https://192.168.0.194:18798')
assert c.PREFIX.startswith('parity-')
prefix = c.PREFIX + '-' + secrets.token_hex(2)
admin = c.api('/auth/login', 'POST', {'username': c.cfg['admin_name'], 'password': c.cfg['admin_password']})['data']


def data(path, method='GET', body=None, token=None):
    return c.api(path, method, body, auth=token if token is not None else admin).get('data')


def register(suffix, group_id):
    name = prefix + '-' + suffix
    token = data('/auth/register', 'POST', {'username': name, 'password': c.cfg['password']}, '')
    user_id = data('/user/info', token=token)['id']
    data(f'/admin/user/{user_id}', 'POST', {'group_id': group_id, 'max_rules': 15, 'traffic_enable': 536870912})
    return name, token, user_id


def group(suffix, kind, **fields):
    return data('/admin/devicegroup', 'PUT', {'name': prefix + '-' + suffix, 'type': 'DeviceGroupType_' + kind, **fields})


def device(device_id):
    return next(row for row in data('/admin/devicegroup') if row['id'] == device_id)


site = json.loads(data('/admin/kv/site_info'))
data('/admin/kv/site_info', 'PUT', {**site, 'allow_register': True, 'allow_single_tunnel': True,
     'allow_looking_glass': True, 'register_policy': 0, 'register_captcha_policy': 0})
data('/admin/kv/invite_config', 'PUT', {'enable': True, 'commission_rate': '0.12', 'cycle': False, 'force_bind_telegram': False})
user_group = data('/admin/usergroup', 'PUT', {'name': prefix + '-members'})['id']
username, user, uid = register('first', 1)
_, other, _ = register('second', user_group)
data('/admin/shop/order/accounting', 'POST', {'uid': uid, 'amount': '25.00', 'message': prefix})
plan = data('/admin/shop/plan', 'PUT', {'name': prefix + '-plan', 'type': 'PlanType_Month', 'multiple': 2,
            'group_id': 1, 'price': '2.00', 'traffic': 1073741824, 'max_rules': 20})
code = prefix + '-code'


def discount(value):
    data('/admin/shop/redeem/import', 'POST', {'plan_id': plan['id'], 'discount_ratio': value, 'count': 2, 'codes': [code]})


discount(0.5)
port_range = '19801-19820'
entry = group('entry', 'Inbound', port_range=port_range, config={'direct_policy': 1})
entry_alt = group('entry-alt', 'Inbound', port_range=port_range, config={'direct_policy': 1})
exit_first = group('exit-a', 'OutboundBySite', connect_host='192.168.0.206:28920')
exit_second = group('exit-b', 'OutboundBySite', connect_host='192.168.0.206:28921')
restricted = group('restricted', 'OutboundBySite', connect_host='192.168.0.206:28922', enable_for_gid='1')
for account, port in ((user, 19801), (other, 19802)):
    data('/user/forward', 'POST', {'name': f'{prefix}-rule-{port}', 'device_group_in': entry['id'], 'device_group_out': exit_first['id'],
         'listen_port': port, 'protocol': 'tcp', 'dest': ['192.168.0.107:27091']}, account)


def rules(account):
    return data('/user/forward', token=account)


def visit(token, route, heading):
    c.driver.get(c.ROOT + '/console/')
    c.driver.execute_script("sessionStorage.setItem('hyperrelay.console.session', arguments[0]);", token)
    c.driver.get(c.ROOT + '/console/#' + route)
    c.driver.refresh()
    c.text(heading, 'h1')
    c.wait(lambda: not any('加载' in item.text for item in c.elements('[role=status]')))


def single_rule():
    visit(user, '/forward_rules', '转发规则')
    c.row_action(prefix + '-rule-19801', '编辑规则')
    c.select('dialog select[aria-label="出口设备组"]', 0)
    c.confirm('保存修改')
    rule = rules(user)[0]
    assert rule['device_group_out'] == 0
    data(f'/user/forward/{rule["id"]}', 'POST', {'name': rule['name'] + '-saved'}, user)
    c.reload_page('转发规则')
    assert '直连' in c.row(rule['name'] + '-saved').text
    assert rules(user)[0]['device_group_out'] == 0


def redeem():
    visit(user, '/shop', '套餐商城')
    c.click('刷新商城')

    def open_quote(price):
        c.click('卡密兑换')
        c.field('code', code)
        c.confirm()
        c.click('确认兑换')
        c.text(price, 'dialog[open]')

    def account():
        return data('/user/info', token=user)

    def orders():
        return data('/user/shop/order', token=user)

    open_quote('¥1.00')
    before = account()
    previous_orders = orders()
    discount(1)
    c.click('确认', 'dialog[open]')
    c.text('兑换金额已变化', 'dialog[open] [role=alert]')
    after = account()
    assert all(after[key] == before[key] for key in ('balance', 'plan_id', 'expire', 'traffic_enable'))
    assert orders() == previous_orders
    c.click('关闭', 'dialog[open]')
    open_quote('¥2.00')
    c.confirm()
    assert Decimal(before['balance']) - Decimal(account()['balance']) == Decimal('2.00')
    matching = [row for row in orders() if '卡密兑换' in row['message']]
    assert len(matching) == 1 and matching[0]['amount'] == '2.00' and account()['plan_id'] == plan['id']


def invitations():
    visit(admin, '/admin/users', '用户管理')
    c.row_action(username, '邀请返佣设置')
    c.field('follow_site', False)
    for field, value in {'enable': True, 'cycle': True, 'force_bind_telegram': True, 'rate': '17.5'}.items():
        c.field(field, value)
    c.confirm()
    actual = data('/user/aff/config', token=user)
    assert Decimal(actual['commission_rate']) == Decimal('0.175') and actual['cycle'] and actual['force_bind_telegram']
    visit(user, '/afflog', '邀请返佣')
    c.text('17.5%')
    visit(admin, '/admin/users', '用户管理')
    c.row_action(username, '邀请返佣设置')
    assert c.elements('dialog [name=rate]')[0].get_attribute('value') == '17.5'
    c.field('follow_site', True)
    c.confirm()
    actual = data('/user/aff/config', token=user)
    assert Decimal(actual['commission_rate']) == Decimal('0.12') and not actual['cycle'] and not actual['force_bind_telegram']


def cross_user():
    visit(admin, '/admin/users', '用户管理')
    c.click('搜索用户规则')
    c.field('name', prefix + '-rule')
    c.confirm('搜索')
    section = '[aria-label="用户规则搜索结果"]'

    def select_both():
        choices = c.wait(lambda: c.elements(section + ' tbody input[type=checkbox]'))
        assert len(choices) == 2
        for option in choices:
            if not option.is_selected():
                option.click()

    def batch(label, fields=None):
        select_both()
        c.click(label, section)
        for field, value in (fields or {}).items():
            c.field(field, value)
        c.confirm()

    def both(check):
        assert all(check(rules(token)[0]) for token in (user, other))

    batch('批量暂停')
    both(lambda row: row['paused'] is True)
    batch('批量恢复')
    both(lambda row: row['paused'] is False)
    batch('更换设备组', {'device_group_in': entry_alt['id'], 'device_group_out': 0})
    both(lambda row: row['device_group_in'] == entry_alt['id'] and row['device_group_out'] == 0)
    select_both()
    c.click('更换设备组', section)
    c.field('device_group_out', restricted['id'])
    c.click('确认', 'dialog[open]')
    c.text('规则 #', 'dialog[open] [role=alert]')
    both(lambda row: row['device_group_out'] == 0)
    c.click('关闭', 'dialog[open]')
    batch('批量高级配置', {'connection_limit': 19})
    both(lambda row: int((json.loads(row['config']) if isinstance(row['config'], str) else row['config'])['connection_limit']) == 19)
    batch('批量删除')
    assert not rules(user) and not rules(other)


def device_fields():
    visit(admin, '/admin/device_group', '设备组管理')
    c.row_action(exit_second['name'], '编辑')
    c.field('admin_protocol', 'quic')
    c.elements(f'dialog input[name=allowed_in][value="{entry["id"]}"]')[0].click()
    c.confirm()
    saved = device(exit_second['id'])
    assert str(saved['allowed_in']) == str(entry['id']) and saved['display_protocol'] == 'quic'
    c.row_action(entry['name'], '编辑')
    c.field('direct_policy', 2)
    c.elements(f'dialog input[name=enable_for_gid][value="{user_group}"]')[0].click()
    c.elements(f'dialog input[name=allowed_out][value="{exit_second["id"]}"]')[0].click()
    c.confirm()
    saved = device(entry['id'])
    config = json.loads(saved['config']) if isinstance(saved['config'], str) else saved['config']
    assert config['direct_policy'] == 2 and str(saved['allowed_out']) == str(exit_second['id']) and str(saved['enable_for_gid']) == str(user_group)
    c.click('新建设备组')
    c.field('name', prefix + '-chain')
    c.field('type', 'DeviceGroupType_ChainOutbound')
    for index, node in enumerate((exit_first, exit_second), 1):
        c.click('添加链路节点', 'dialog[open]')
        c.select(f'dialog fieldset > div:nth-of-type({index}) select[name=chain_gid]', node['id'])
    c.select('dialog select[name=chain_mux]', 'true')
    c.click('下移', 'dialog[open]')
    c.confirm()
    saved = next(row for row in data('/admin/devicegroup') if row['name'] == prefix + '-chain')
    config = json.loads(saved['config']) if isinstance(saved['config'], str) else saved['config']
    assert config['chain'] == [{'gid': exit_second['id'], 'mux': False}, {'gid': exit_first['id'], 'mux': True}]
    c.reload_page('设备组管理')
    c.row_action(saved['name'], '编辑')
    assert [int(x.get_attribute('value')) for x in c.elements('dialog select[name=chain_gid]')] == [exit_second['id'], exit_first['id']]
    c.click('关闭', 'dialog[open]')


def notifications_and_probe():
    data('/user/notification/settings', 'PUT', [{'channel': 1, 'msg_type': 'order_paid', 'mode': 1, 'list': ''}], user)
    visit(user, '/userinfo', '个人资料')
    assert 'Telegram' in c.row('订单支付').text
    c.click('编辑通知')
    assert not c.driver.find_elements(By.CSS_SELECTOR, 'dialog select[name=mode] option[value="2"]')
    c.field('msg_type', 'device_offline')
    c.field('mode', 2)
    c.field('list', str(entry_alt['id']))
    c.confirm('保存')
    assert {r['msg_type']: r['mode'] for r in data('/user/notification/settings', token=user)} == {'order_paid': 1, 'device_offline': 2}
    assert '指定列表' in c.row('节点离线').text
    visit(user, '/looking_glass', '网络拨测')
    c.text('站点入口 · 0 台在线', 'summary')
    c.click('折叠全部')
    assert not c.driver.find_elements(By.CSS_SELECTOR, 'details.probe-group[open]')
    c.click('展开全部')
    assert c.driver.find_elements(By.CSS_SELECTOR, 'details.probe-group[open]')


def admin_displays():
    visit(admin, '/admin/plans', '套餐管理')
    c.row_action(plan['name'], '编辑')
    assert c.elements('dialog input[name=multiple]')
    c.field('type', 'PlanType_TrafficPack')
    assert not c.elements('dialog input[name=multiple]')
    c.field('type', 'PlanType_Day')
    assert c.elements('dialog input[name=multiple]')[0].get_attribute('value') == '2'
    c.click('关闭', 'dialog[open]')
    visit(admin, '/admin/main', '管理概览')
    c.text('今日汇总流量')
    visit(admin, '/admin/push_settings', '推送设置')
    c.text('Bot 通过轮询接收消息')


def menu_smoke():
    pages = [(user, route, title) for route, title in [('/', '概览'), ('/forward_rules', '转发规则'), ('/device_group', '设备组与单端隧道'),
             ('/looking_glass', '网络拨测'), ('/shop', '套餐商城'), ('/orders', '我的订单'), ('/afflog', '邀请返佣'), ('/userinfo', '个人资料')]]
    pages += [(admin, route, title) for route, title in [('/nodes', '节点探针'), ('/admin/main', '管理概览'), ('/admin/users', '用户管理'),
              ('/admin/user_group', '用户组'), ('/admin/device_group', '设备组管理'), ('/admin/plans', '套餐管理'), ('/admin/orders', '订单管理'),
              ('/admin/afflog', '返佣记录'), ('/admin/redeem', '兑换码管理'), ('/admin/settings', '系统设置'), ('/admin/push_settings', '推送设置')]]
    for token, route, title in pages:
        visit(token, route, title)
        assert not c.elements('main [role=alert]'), title
        c.check(True, f'页面加载 {route} {title}')


options = webdriver.ChromeOptions()
for arg in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1440,965'):
    options.add_argument(arg)
c.driver = webdriver.Chrome(options=options)


def confirm_case(label, action):
    action()
    c.check(True, label)


try:
    for name, action in [('单条直连保存及省略字段兼容', single_rule), ('兑换价格变化拒绝扣款并二次确认', redeem),
                         ('邀请返佣个性设置和站点继承', invitations), ('跨用户规则批量操作与事务回滚', cross_user),
                         ('设备组入口、协议、白名单及链路编排', device_fields), ('通知范围、显示与拨测摘要', notifications_and_probe),
                         ('套餐有效期字段、总流量口径及 Bot 轮询提示', admin_displays),
                         ('19 个菜单冒烟', menu_smoke)]:
        c.run(name, lambda action=action, name=name: confirm_case(name, action))
finally:
    c.driver.quit()
assert all(row['status'] == 'PASS' for row in c.results)
