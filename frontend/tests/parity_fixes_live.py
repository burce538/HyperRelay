"""Verify the priority console parity fixes through Chromium and the Linux test Master."""
import json
import os
from pathlib import Path
from urllib.parse import urlsplit

from selenium import webdriver
from selenium.webdriver.common.by import By
from selenium.webdriver.support.ui import Select

import client_live as c


def login(username, password):
    return c.api('/auth/login', 'POST', {'username': username, 'password': password})['data']


def visit(token, route, heading):
    c.driver.get(c.ROOT + '/console/')
    c.driver.execute_script("sessionStorage.setItem('hyperrelay.console.session', arguments[0])", token)
    c.driver.get(c.ROOT + '/console/#' + route)
    c.driver.refresh()
    c.text(heading, 'h1')


def panel(title):
    return c.wait(lambda: next((section for section in c.elements('main .content-grid > section.panel-block')
                                if section.find_element(By.TAG_NAME, 'h2').text == title), None))


def button_in(element, label):
    button = next(e for e in element.find_elements(By.TAG_NAME, 'button') if e.text.strip() == label or e.get_attribute('aria-label') == label)
    c.driver.execute_script("arguments[0].scrollIntoView({block:'center'})", button)
    button.click()


def field_in(element, name, value):
    field = element.find_element(By.NAME, name)
    if field.tag_name == 'select':
        Select(field).select_by_value(str(value))
    elif field.get_attribute('type') == 'checkbox':
        if field.is_selected() != value:
            field.click()
    else:
        c.driver.execute_script('arguments[0].scrollIntoView({block:"center"})', field)
        field.clear()
        field.send_keys(str(value))


def kv(key):
    return json.loads(c.admin('/kv/' + key)['data'])


def prepare():
    account = c.admin('/user', 'PUT', {'username': c.PREFIX + '-customer'})['data']
    uid = account['id']
    c.admin(f'/user/{uid}/reset_password', 'POST', {'new_password': c.cfg['password']})
    group = c.admin('/usergroup', 'PUT', {'name': c.PREFIX + '-subscribers'})['data']
    common = {'group_id': group['id'], 'max_rules': 23, 'traffic': 1073741824,
              'speed_limit': 250000, 'ip_limit': 3, 'connection_limit': 45, 'multiple': 2, 'price': '2.00'}
    month = c.admin('/shop/plan', 'PUT', {**common, 'type': 'PlanType_Month', 'name': c.PREFIX + '-month'})['data']
    stack = c.admin('/shop/plan', 'PUT', {**common, 'type': 'PlanType_TrafficPack_CanStacked', 'name': c.PREFIX + '-stack'})['data']
    c.admin(f'/user/{uid}', 'POST', {'plan_id': 0, 'balance': '20.00', 'max_rules': 7, 'traffic_enable': 98765, 'traffic_used': 512,
                                   'speed_limit': 125000, 'ip_limit': 1, 'connection_limit': 4, 'expire': 0})
    code = c.PREFIX + '-half'
    c.admin('/shop/redeem/import', 'POST', {'codes': [code], 'count': 1, 'discount_ratio': 0.5, 'plan_id': month['id']})
    return uid, login(account['username'], c.cfg['password']), group, month, stack, code


def subscriptions(uid, token, group, month, stack, code):
    visit(c.cfg['admin'], '/admin/users', '用户管理')
    c.row_action(c.PREFIX + '-customer', '编辑用户套餐')
    c.field('plan_id', month['id'])
    c.field('sync_rules', True)
    c.confirm()
    current = c.api('/user/info', auth=token)['data']
    assert (current['plan_id'], current['max_rules'], current['traffic_enable'], current['speed_limit'], current['expire']) == (month['id'], 23, 98765, 125000, 0)
    c.row_action(c.PREFIX + '-customer', '编辑用户套餐')
    for field in ('sync_traffic', 'sync_group', 'sync_limits', 'calc_expire'):
        c.field(field, True)
    c.confirm()
    current = c.api('/user/info', auth=token)['data']
    assert current['expire'] > 0 and current['balance'] == '20.00'
    assert (current['traffic_enable'], current['traffic_used'], current['group_id'], current['speed_limit'], current['ip_limit'], current['connection_limit']) == (month['traffic'], 0, group['id'], 250000, 3, 45)
    c.check(True, '套餐独立同步及多项同步均持久化，账户余额未扣款')

    visit(token, '/shop', '套餐商城')
    c.click('卡密兑换')
    c.field('code', code)
    c.confirm()
    c.click('确认兑换')
    for value in ('实付金额', '¥1.00', '月付 · 60 天', '1 GiB', '2 Mbps', '连接上限'):
        c.text(value, 'dialog[open]')
    c.confirm()
    assert c.api('/user/info', auth=token)['data']['balance'] == '19.00'
    orders = c.api('/user/shop/order', auth=token)['data']
    assert any(order['amount'] == '1.00' and '卡密兑换' in order['message'] for order in orders)
    assert c.api('/user/shop/redeem?code=' + code, auth=token, success=False)['code'] != 0
    c.check(True, '折扣确认显示金额和权益，提交后余额、订单金额和核销次数一致')

    c.admin(f'/user/{uid}', 'POST', {'traffic_used': 2048})
    stack_card = c.wait(lambda: next((e for e in c.elements('.plan-grid section') if stack['name'] in e.text), None))
    button_in(stack_card, '购买套餐')
    c.text('保留已用流量', 'dialog[open]')
    c.confirm()
    current = c.api('/user/info', auth=token)['data']
    assert (current['balance'], current['traffic_enable'], current['traffic_used'], current['expire']) == ('17.00', 2 * month['traffic'], 2048, 0)
    c.check(True, '流量包确认说明与实际扣款、额度叠加和已用量一致')


def notification(token):
    c.api('/user/notification/settings', 'PUT', [
        {'channel': 1, 'msg_type': 'order_paid', 'mode': 1, 'list': ''},
        {'channel': 1, 'msg_type': 'device_offline', 'mode': 2, 'list': '9,17'},
    ], token)
    visit(token, '/userinfo', '个人资料')
    c.click('编辑通知')
    c.field('msg_type', 'device_offline')
    assert c.elements('dialog select[name=mode]')[0].get_attribute('value') == '2'
    assert c.elements('dialog input[name=list]')[0].get_attribute('value') == '9,17'
    c.field('list', '9,18')
    c.field('msg_type', 'order_paid')
    assert c.elements('dialog select[name=mode]')[0].get_attribute('value') == '1'
    c.field('msg_type', 'device_offline')
    assert c.elements('dialog input[name=list]')[0].get_attribute('value') == '9,18'
    c.confirm('保存')
    actual = {r['msg_type']: r for r in c.api('/user/notification/settings', auth=token)['data']}
    assert actual['device_offline']['list'] == '9,18' and actual['order_paid']['mode'] == 1
    c.reload_page('个人资料')
    c.click('编辑通知')
    c.field('msg_type', 'device_offline')
    assert c.elements('dialog input[name=list]')[0].get_attribute('value') == '9,18'
    c.click('取消', 'dialog[open]')
    c.check(True, '通知模式和名单切换回填，保存后重新打开一致且其他事件仍保留')


def profile_password():
    name = c.PREFIX + '-password'
    account = c.admin('/user', 'PUT', {'username': name})['data']
    password = c.cfg['password']
    c.admin(f'/user/{account["id"]}/reset_password', 'POST', {'new_password': password})
    token = login(name, password)
    visit(token, '/userinfo', '个人资料')
    for label in ('账号类型', '续费价格', '规则上限', '限速', 'IP 上限', '连接上限'):
        c.text(label, 'main')
    c.click('修改密码')
    c.field('old_password', password)
    c.field('new_password', 'mismatched-first-value')
    c.field('confirmation', 'mismatched-second-value')
    c.click('确认', 'dialog[open]')
    c.text('两次输入的密码不同', 'dialog [role=alert]')
    assert login(name, password)
    c.field('new_password', '')
    c.field('confirmation', '')
    c.confirm()
    generated = c.wait(lambda: next(iter(c.elements('main input[readonly]')), None)).get_attribute('value')
    assert generated != password and login(name, generated)
    c.check(True, '个人资料显示权益摘要，改密确认不一致可拦截，自动生成密码可实际登录')


def forwarding(token):
    scope = '/user/forward'
    old_out = c.admin('/devicegroup', 'PUT', {'name': c.PREFIX + '-old-out', 'type': 'DeviceGroupType_OutboundBySite'})['data']
    new_out = c.admin('/devicegroup', 'PUT', {'name': c.PREFIX + '-new-out', 'type': 'DeviceGroupType_OutboundBySite'})['data']
    old_in = c.admin('/devicegroup', 'PUT', {'name': c.PREFIX + '-old-in', 'type': 'DeviceGroupType_Inbound',
                       'allowed_out': str(old_out['id']), 'port_range': '19510-19520'})['data']
    new_in = c.admin('/devicegroup', 'PUT', {'name': c.PREFIX + '-new-in', 'type': 'DeviceGroupType_Inbound',
                       'allowed_out': str(new_out['id']), 'port_range': '19510-19520'})['data']
    def create(name, port, destination):
        return c.api(scope, 'POST', {'name': name, 'listen_port': port, 'device_group_in': old_in['id'], 'device_group_out': old_out['id'],
                     'config': {'protocol': 'all', 'dest': [destination], 'speed_limit': 128000}}, token)['data']

    name = c.PREFIX + '-rule-a'
    original = create(name, 19510, 'relay-a.example.com:27091')
    other = create(c.PREFIX + '-rule-b', 19511, 'relay-b.example.com:27092')
    visit(token, '/forward_rules', '转发规则')
    c.click('组合搜索')
    for field, value in {'gid_in': old_in['id'], 'gid_out': old_out['id'], 'listen_port': 19510, 'dest': '27091'}.items():
        c.field(field, value)
    c.confirm('搜索')
    assert name in c.row(name).text and all(other['name'] not in e.text for e in c.elements('tbody tr'))
    c.click('组合搜索（已启用）')
    c.field('dest', '27092')
    c.confirm('搜索')
    c.text('没有符合条件的规则')
    c.click('清除组合条件')
    c.check(True, '规则组合搜索校验入口、出口、精确监听端口及解析后的目标端口')

    c.row_action(name, '更多规则操作')
    c.click('复制为新规则', 'dialog[open]')
    assert c.elements('dialog input[name=port]')[0].get_attribute('value') == ''
    c.field('name', c.PREFIX + '-copied')
    c.field('port', 19512)
    c.confirm('创建规则')
    all_rules = lambda: c.api(scope, auth=token)['data']
    copied = next(r for r in all_rules() if r['name'] == c.PREFIX + '-copied')
    assert copied['id'] != original['id'] and json.loads(copied['config']) == json.loads(original['config'])
    c.check(True, '复制生成独立规则且保留原目标、协议及高级参数')

    c.row(name).find_element(By.TAG_NAME, 'input').click()
    conflict = c.api(scope, 'POST', {'name': c.PREFIX + '-blocked-port', 'listen_port': 19510, 'device_group_in': new_in['id'],
                     'device_group_out': new_out['id'], 'dest': ['relay-c.example.com:27093']}, token)['data']
    c.click('更换设备组')
    c.field('device_group_in', new_in['id'])
    c.field('device_group_out', new_out['id'])
    c.click('确认', 'dialog[open]')
    c.text('在新入口已被占用', 'dialog [role=alert]')
    saved = next(r for r in all_rules() if r['id'] == original['id'])
    assert (saved['device_group_in'], saved['device_group_out']) == (old_in['id'], old_out['id'])
    c.api(scope + '/' + str(conflict['id']), 'DELETE', auth=token)
    c.confirm()
    saved = next(r for r in all_rules() if r['id'] == original['id'])
    assert (saved['device_group_in'], saved['device_group_out'], saved['listen_port']) == (new_in['id'], new_out['id'], 19510)
    for row in (original, other):
        control = c.row(row['name']).find_element(By.TAG_NAME, 'input')
        if not control.is_selected():
            control.click()
    c.click('批量高级配置')
    c.field('dest_policy', 'round')
    c.field('proxy_protocol', 2)
    c.field('connection_limit', 57)
    c.confirm()
    for rule in all_rules():
        if rule['id'] in (original['id'], other['id']):
            config = json.loads(rule['config'])
            assert (config['dest_policy'], config['proxy_protocol'], config['connection_limit'], config['speed_limit']) == ('round', 2, 57, 128000)
            assert config['dest'][0].endswith('27091' if rule['id'] == original['id'] else '27092')
    c.check(True, '目标入口端口冲突时两侧均回滚，释放端口后可一次迁移，批量高级参数保留各规则的原目标和限速')


def settings(token):
    c.admin('/kv/payment_info', 'PUT', {'min_deposit': 10, 'gateways': []})
    c.admin('/kv/device-offline-notify-config', 'PUT', {'default': {}, 'groups': {}})
    visit(c.cfg['admin'], '/admin/settings', '系统设置')
    payment = panel('在线支付')
    for index in (1, 2):
        button_in(payment, '添加支付通道')
        for key, value in {'name': f'{c.PREFIX}-pay{index}', 'enable': True, 'url': 'https://payment.invalid/submit.php',
                           'pid': '123', 'secret': 'isolated-test-key', 'callback_host': c.ROOT, 'fee_ratio': '0.025'}.items():
            c.field(key, value)
        c.confirm('应用')
    c.row_action(c.PREFIX + '-pay2', '上移')
    field_in(payment, 'min_deposit', '0.50')
    button_in(payment, '保存支付设置')
    c.confirm()
    data = kv('payment_info')
    assert data['min_deposit'] == .5 and [g['name'][-1] for g in data['gateways']] == ['2', '1']
    c.wait(lambda: len(c.elements('main form input[name=min_deposit]')) > 0)
    payment = panel('在线支付')
    c.row_action(c.PREFIX + '-pay1', '编辑')
    c.field('enable', False)
    c.confirm('应用')
    c.row_action(c.PREFIX + '-pay1', '删除')
    c.confirm()
    button_in(payment, '保存支付设置')
    c.confirm()
    effective = c.api('/user/shop/payment_info', auth=token)['data']
    assert len(effective['gateways']) == 1 and effective['gateways'][0]['fee_ratio'] == .025
    visit(token, '/shop', '套餐商城')
    c.click('充值')
    c.text('手续费 2.5%', 'dialog select[name=gateway_name]')
    c.click('取消', 'dialog[open]')
    c.check(True, '支付通道新增、编辑、排序、删除及费率在真实 KV 和商城一致')

    visit(c.cfg['admin'], '/admin/push_settings', '推送设置')
    telegram = panel('Telegram Bot')
    button_in(telegram, '自动填充 Webhook')
    assert telegram.find_element(By.NAME, 'webhook_url').get_attribute('value') == c.ROOT + '/api/v1/guest/telegram/webhook'
    offline = panel('节点离线通知')
    group_id = str(c.cfg['nodes'][0]['id'])
    c.wait(lambda: len(offline.find_elements(By.CSS_SELECTOR, 'select option')) > 1)
    defaults = offline.find_elements(By.CSS_SELECTOR, '.form-fields')[0]
    for index, value in enumerate((45, 1440)):
        defaults.find_elements(By.CSS_SELECTOR, 'input[type=checkbox]')[index].click()
        field = defaults.find_elements(By.CSS_SELECTOR, 'input[type=number]')[index]
        field.clear()
        field.send_keys(str(value))
    Select(offline.find_elements(By.TAG_NAME, 'select')[0]).select_by_value(group_id)
    button_in(offline, '添加覆盖')
    group = offline.find_elements(By.CSS_SELECTOR, '.form-fields')[1]
    group.find_elements(By.CSS_SELECTOR, 'input[type=checkbox]')[0].click()
    field = group.find_elements(By.CSS_SELECTOR, 'input[type=number]')[0]
    field.clear()
    field.send_keys('70')
    button_in(offline, '保存离线设置')
    c.confirm()
    data = kv('device-offline-notify-config')
    assert data['default']['offline_node_time'] == 45 and data['default']['offline_node_retention_time'] == 1440
    assert data['groups'][group_id]['offline_node_time'] == 70 and not data['groups'][group_id]['enable_offline_node_retention_time']
    offline = panel('节点离线通知')
    c.wait(lambda: len(offline.find_elements(By.TAG_NAME, 'select')) == 2)
    Select(offline.find_elements(By.TAG_NAME, 'select')[1]).select_by_value(group_id)
    assert offline.find_elements(By.CSS_SELECTOR, '.form-fields input[type=number]')[2].get_attribute('value') == '70'
    button_in(offline, '移除覆盖')
    button_in(offline, '保存离线设置')
    c.confirm()
    assert not kv('device-offline-notify-config')['groups']
    c.check(True, 'Webhook 自动填充及真实离线全局设置、覆盖、回填和删除')


def probe(token):
    visit(c.cfg['admin'], '/nodes', '节点探针')
    name = c.cfg['nodes'][0]['name']
    c.row_action(name, '详情')
    for value in ('运行时长', '出口 IPv4', '硬盘（已用 / 总量）', 'Swap（已用 / 总量）', '累计入站 / 出站流量', '平均负载', '节点版本'):
        c.text(value, 'dialog[open]')
    assert '— / —' not in c.elements('dialog dl dd')[8].text
    c.click('关闭', 'dialog footer')
    for node in c.cfg['nodes']:
        entry = c.row(node['name']).find_element(By.TAG_NAME, 'input')
        c.wait(lambda: c.row(node['name']).find_element(By.TAG_NAME, 'input').is_enabled())
        entry.click()
    c.click('批量更新（2）')
    c.confirm()
    c.wait(lambda: sum('更新完成，节点已上线' in e.text for e in c.elements('main div[role=status]')) == 2, timeout=60)
    visit(token, '/nodes', '节点探针')
    c.wait(lambda: bool(c.elements('main table')))
    assert not any('硬盘' in e.text for e in c.elements('thead'))
    assert all(not any((btn.text.strip() or btn.get_attribute('aria-label')) in ('详情', '更新') for btn in r.find_elements(By.TAG_NAME, 'button')) for r in c.elements('tbody tr'))
    c.check(True, '两台真实 Linux 节点签名更新并回连，普通用户仍无遥测或批量更新入口')


def main():
    historical = urlsplit(c.ROOT).port == 18798 and Path(c.ARTIFACTS).name == 'ui-parity-fix-20261126'
    if not __debug__ or os.uname().sysname != 'Linux' or not (c.isolated_fixture() or historical):
        raise RuntimeError('Use the isolated Linux parity fixture with assertions enabled')
    c.PREFIX += '-' + os.urandom(3).hex()
    options = webdriver.ChromeOptions()
    for setting in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1440,960'):
        options.add_argument(setting)
    c.driver = webdriver.Chrome(options=options)
    try:
        uid, token, group, month, stack, code = prepare()
        for scenario, arguments in (
            (subscriptions, (uid, token, group, month, stack, code)), (notification, (token,)),
            (profile_password, ()), (forwarding, (token,)), (settings, (token,)), (probe, (token,)),
        ):
            scenario(*arguments)
    finally:
        c.driver.quit()
        c.save()
    raise SystemExit(any(result['status'] == 'FAIL' for result in c.results))


if __name__ == '__main__':
    main()
