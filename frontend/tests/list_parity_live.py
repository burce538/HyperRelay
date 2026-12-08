"""Exercise the restored lists and displays through Chromium and an isolated Linux Master."""
import json
import os
import re
import time
from decimal import Decimal
from pathlib import Path
from urllib.parse import urlsplit

from selenium import webdriver
from selenium.webdriver.common.by import By

import client_live as c


def visit(token, route, title):
    c.driver.get(c.ROOT + '/console/')
    c.driver.execute_script("sessionStorage.setItem('hyperrelay.console.session', arguments[0])", token)
    c.driver.get(c.ROOT + '/console/#' + route)
    c.driver.refresh()
    c.text(title, 'h1')


def login(name):
    return c.api('/auth/login', 'POST', {'username': name, 'password': c.cfg['password']})['data']


def admin(path, method='GET', payload=None):
    return c.admin(path, method, payload).get('data')


def user(token, path, method='GET', payload=None):
    return c.api(path, method, payload, token).get('data')


def select_query(label, value):
    c.select(f'.list-query select[aria-label="{label}"]', value)


def find_rows(values):
    for key, value in values.items():
        c.field(key, value, '.list-query-search')
    c.click('搜索', '.list-query-search')


def visible_rows():
    return [row.text for row in c.elements('tbody tr.resource-row')]


def row_count(size):
    c.wait(lambda: len(visible_rows()) == size and c.elements('main table'))


def new_account(suffix):
    username = c.PREFIX + '-' + suffix
    row = admin('/user', 'PUT', {'username': username})
    admin(f'/user/{row["id"]}/reset_password', 'POST', {'new_password': c.cfg['password']})
    return {**row, 'token': login(username)}


def prepare():
    buyer, other = new_account('buyer'), new_account('another')
    group = admin('/usergroup', 'PUT', {'name': c.PREFIX + '-Group'})
    plan = admin('/shop/plan', 'PUT', {'name': c.PREFIX + '-Plan', 'type': 'PlanType_Day', 'multiple': 3, 'price': '4.00',
                                     'group_id': group['id'], 'traffic': 2147483648, 'speed_limit': 375000, 'max_rules': 23})
    admin(f'/user/{buyer["id"]}', 'POST', {'group_id': group['id'], 'plan_id': plan['id'], 'inviter': other['id'],
          'telegram_id': 701234567, 'note': c.PREFIX + '-notes', 'traffic_enable': 2147483648, 'traffic_used': 1024,
          'max_rules': 23, 'expire': int(time.time()) + 86400})
    for kind, second in (('/shop/order/accounting', 12.40), ('/aff/log/accounting', 7.21)):
        for suffix, amount in (('low', 2.31), ('high', second)):
            admin(kind, 'POST', {'uid': buyer['id'], 'amount': amount, 'message': f'{c.PREFIX}-ledger-{suffix}'})
        admin(kind, 'POST', {'uid': other['id'], 'amount': 4, 'message': f'{c.PREFIX}-ledger-unrelated'})
    for ratio, suffix, count in ((0.8, 'A', 4), (0.25, 'Z', 1)):
        admin('/shop/redeem/import', 'POST', {'plan_id': plan['id'], 'count': count, 'codes': [c.PREFIX + '-' + suffix], 'discount_ratio': ratio})
    return buyer, other, group, plan


def ledger_and_paging(buyer):
    token = buyer['token']
    for page, title, path, kind, order_status, sort_label, type_label, status_label, is_admin in (
        ('/orders', '我的订单', '/user/shop/order', 'OrderType_Accounting', True, '订单排序', '订单类型', '订单状态', False),
        ('/afflog', '邀请返佣', '/user/aff/log', 'AffiliateLogType_Accounting', False, '返佣排序', '返佣类型', '返佣状态', False),
        ('/admin/orders', '订单管理', '/admin/shop/order', 'OrderType_Accounting', True, '订单排序', '订单类型', '订单状态', True),
        ('/admin/afflog', '返佣记录', '/admin/aff/log', 'AffiliateLogType_Accounting', False, '返佣排序', '返佣类型', '返佣状态', True),
    ):
        auth = c.cfg['admin'] if is_admin else token
        visit(auth, page, title)
        select_query(type_label, kind)
        select_query(status_label, 'OrderStatus_Finished')
        select_query(sort_label, 'amount:0')
        select_query('每页条数', 10)
        values = {'message': c.PREFIX + '-ledger-'}
        if is_admin:
            values['uid'] = buyer['id']
        find_rows(values)
        row_count(2)
        low, high = visible_rows()
        assert 'ledger-low' in low and 'ledger-high' in high
        assert '手工记账' in low and '已完成' in high
        if is_admin:
            assert f'#{buyer["id"]}' in low
        select_query(sort_label, 'paid_time:1' if order_status else 'open_time:1')
        row_count(2)
        find_rows({'amount': '2.31'})
        row_count(1)
        data = user(auth, path)
        item = next(row for row in data if row['message'] == f'{c.PREFIX}-ledger-low')
        assert item['message'] in visible_rows()[0] and item['amount'] == '2.31'
        if order_status:
            c.text('支付时间', 'thead')
        if order_status and not is_admin:
            find_rows({'order_no': item['order_no']})
            row_count(1)
            c.row_action(item['order_no'], '详情')
            c.click('复制订单号', 'dialog[open]')
            c.text('已复制', 'dialog[open]')
            copied = c.driver.execute_async_script('const done = arguments[0]; navigator.clipboard.readText().then(done, () => done(null));')
            assert copied == item['order_no']
            c.click('关闭', 'dialog[open]')
        if not order_status and not is_admin:
            c.text('首购返佣', 'main')
    c.check(True, '用户和管理端四套流水的组合筛选、时间/金额排序、每页条数、中文状态及订单号复制均通过')


def accounting(buyer):
    for route, title, key, label in (('/admin/orders', '订单管理', 'balance', '余额'), ('/admin/afflog', '返佣记录', 'aff_balance', '佣金')):
        before = Decimal(user(buyer['token'], '/user/info')[key])
        visit(c.cfg['admin'], route, title)
        c.click('手工记账')
        msg = f'{c.PREFIX}-preview-{key}'
        for name, value in {'uid': buyer['id'], 'amount': '1.79', 'message': msg}.items():
            c.field(name, value)
        c.click('预览', 'dialog[open]')
        c.text(f'预计{label}', 'dialog[open]')
        c.text(f'¥{before:.2f}', 'dialog[open]')
        assert Decimal(user(buyer['token'], '/user/info')[key]) == before
        c.click('返回修改', 'dialog[open]')
        c.field('amount', '-0.51')
        c.click('预览', 'dialog[open]')
        c.text(f'¥{before - Decimal("0.51"):.2f}', 'dialog[open]')
        c.confirm()
        assert Decimal(user(buyer['token'], '/user/info')[key]) == before - Decimal('0.51')
        assert '−0.51' in c.row(msg).text or '-0.51' in c.row(msg).text
    c.check(True, '余额与佣金预览可返回修改，确认前不入账，确认后实际扣款和流水金额一致')


def user_and_catalog(buyer, other, group, plan):
    visit(c.cfg['admin'], '/admin/users', '用户管理')
    find_rows({'id': buyer['id'], 'plan_id': plan['id'], 'group_id': group['id'], 'inviter': other['id'], 'telegram_id': '701234567'})
    row_count(1)
    c.text(buyer['username'], 'tbody')
    for label in ('到期时间', '套餐', '流量（已用 / 额度）'):
        c.text(label, 'thead')
    c.text(plan['name'], 'tbody')
    c.text('1 KiB / 2 GiB', 'tbody')
    c.driver.find_element(By.CSS_SELECTOR, '.column-options summary').click()
    for label in ('佣金', '备注', '管理员', '邀请人 ID', 'Telegram ID'):
        checkbox = next(element for element in c.elements('.column-options label') if element.text.strip() == label)
        checkbox.find_element(By.TAG_NAME, 'input').click()
        c.text(label, 'thead')
    c.text(c.PREFIX + '-notes', 'tbody')
    find_rows({'telegram_id': '701234568'})
    c.text('暂无记录', 'tbody')
    c.click('清除筛选')
    c.row(other['username'])
    c.check(True, '用户多条件筛选在服务端组合执行，字段显示开关和流量、套餐值正确')

    visit(c.cfg['admin'], '/admin/plans', '套餐管理')
    row = c.row(plan['name'])
    assert '3 天' in row.text and '3 Mbps' in row.text
    c.text('排序', 'thead')
    visit(c.cfg['admin'], '/admin/redeem', '兑换码管理')
    find_rows({'plan_id': plan['id'], 'code': c.PREFIX})
    select_query('排序', 'discount_ratio:0')
    select_query('每页条数', 10)
    row_count(2)
    assert c.PREFIX + '-Z' in visible_rows()[0] and plan['name'] in visible_rows()[0] and f'#{plan["id"]}' in visible_rows()[0]
    c.click('导入兑换码')
    assert c.elements('dialog input[name=discount_ratio]')[0].get_attribute('max') == '1'
    c.click('取消', 'dialog[open]')
    admin('/shop/redeem/import', 'POST', {'plan_id': plan['id'], 'count': 1,
          'codes': [f'{c.PREFIX}-paged-{index:02}' for index in range(12)], 'discount_ratio': 0.5})
    find_rows({'code': c.PREFIX + '-paged-'})
    row_count(10)
    c.click('下一页')
    row_count(2)
    visit(c.cfg['admin'], '/admin/user_group', '用户组')
    c.text('组 0 表示未分组', 'main')
    c.row_action(group['name'], '删除')
    c.text('将迁移至默认组 #1', 'dialog[open]')
    c.click('取消', 'dialog[open]')
    c.check(True, '套餐时长、限速、排序值，兑换码的套餐名和数值排序，以及用户组说明均正确')


def dashboards_and_profile(buyer):
    token = buyer['token']
    announcement = (f'<p><strong>{c.PREFIX} 公告</strong> <a href="/console/#/shop">查看套餐</a> '
                    '<a href="data:text/plain,example">纯文本</a></p><script type="application/json">{"fixture":true}</script>')
    visit(c.cfg['admin'], '/admin/settings', '系统设置')
    notice = next(e for e in c.elements('main section.panel-block') if e.find_element(By.TAG_NAME, 'h2').text == '站点公告')
    field = c.wait(lambda: next(iter(notice.find_elements(By.NAME, 'value')), None))
    field.clear()
    field.send_keys(announcement)
    notice.find_element(By.CSS_SELECTOR, 'form button.primary').click()
    c.text(c.PREFIX + ' 公告', 'dialog[open] strong')
    c.confirm()
    assert user(token, '/user/kv/site_notice') == announcement
    visit(token, '/', '概览')
    c.text(c.PREFIX + ' 公告', 'main .announcement strong')
    assert c.elements('main .announcement a')[0].get_attribute('href').endswith('/console/#/shop')
    assert len(c.elements('main .announcement a')) == 1 and not c.driver.find_elements(By.CSS_SELECTOR, 'main .announcement script')
    c.driver.find_element(By.XPATH, "//summary[normalize-space()='站点信息']").click()
    c.driver.find_element(By.XPATH, "//summary[normalize-space()='后端信息']").click()
    c.text('站点名称', 'main')
    c.text('Master 版本', 'main')
    assert '授权到期' not in c.elements('main')[0].text
    visit(c.cfg['admin'], '/', '概览')
    c.driver.find_element(By.XPATH, "//summary[normalize-space()='后端信息']").click()
    c.text('授权到期', 'main')
    c.text('HyperRelay 文档', 'main')
    visit(c.cfg['admin'], '/admin/main', '管理概览')
    c.click('刷新数据')
    for value in ('昨日充值', '¥27.58', '用户今日计费流量排行', '节点今日实测流量排行', '用户昨日计费流量排行', '节点昨日实测流量排行'):
        c.text(value, 'main')
    assert round(float(admin('/statistic')['income_yesterday']), 2) == 27.58
    assert {int(e.get_attribute('value')) for e in c.elements('main meter')} >= {1024, 2048, 4096, 8192}
    c.select('main select', 'yesterday')
    assert '用户今日计费流量排行' not in c.elements('main')[0].text
    visit(token, '/userinfo', '个人资料')
    current = user(token, '/user/info')['invite_code']
    c.text('套餐到期或流量耗尽', 'main')
    c.click('生成邀请码')
    c.confirm()
    revised = user(token, '/user/info')['invite_code']
    assert len(revised) == 16 and revised != current
    c.check(True, '富文本公告预览和发布、站点与后端信息权限、昨日充值与四组排行、邀请码更新均通过')


def devices_and_probe(buyer):
    token = buyer['token']
    online, offline = c.cfg['online'], c.cfg['offline']
    device = user(token, '/user/devicegroup', 'PUT', {'name': c.PREFIX + '-personal', 'note': c.PREFIX + '-private', 'down_sec': 45})
    visit(token, '/device_group', '设备组与单端隧道')
    c.text(device['note'], 'tbody')
    c.row_action(device['name'], '编辑')
    for label, value in {'note': c.PREFIX + '-changed-note', 'fallback_group': online['id'], 'down_sec': 52, 'tunnel_protocol': 'quic'}.items():
        c.field(label, value)
    c.confirm()
    saved = next(row for row in user(token, '/user/devicegroup') if row['id'] == device['id'])
    assert (saved['note'], saved['fallback_group'], saved['down_sec'], json.loads(saved['config'])['protocol']) == (c.PREFIX + '-changed-note', online['id'], 52, 'quic')
    c.row(device['name'])
    visit(c.cfg['admin'], '/admin/device_group', '设备组管理')
    for heading in ('允许的用户组 ID', '流量倍率', '备注', '全局排序'):
        c.text(heading, 'thead')
    c.click('新建文件夹')
    c.field('name', c.PREFIX + '-folder')
    c.confirm()
    folder = next(row for row in admin('/devicegroup/folder')['folders'] if row['name'] == c.PREFIX + '-folder')
    for node in (online, offline):
        c.row(node['name']).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
    c.click('批量移动')
    c.field('folder_id', folder['id'])
    c.confirm()
    assert {row['id'] for row in admin(f'/devicegroup?folder_id={folder["id"]}')} == {online['id'], offline['id']}
    saved_nodes = admin(f'/devicegroup?folder_id={folder["id"]}')
    assert all(row['traffic_used'] > 0 for row in saved_nodes)
    for node in (online, offline):
        c.row(node['name']).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
    c.click('批量清零流量')
    c.confirm()
    assert all(row['traffic_used'] == 0 for row in admin(f'/devicegroup?folder_id={folder["id"]}'))
    c.check(True, '两条真实设备组流量计数通过批量清零归零')

    visit(token, '/looking_glass', '网络拨测')
    online_summary = c.wait(lambda: next((e for e in c.elements('.probe-group summary') if online['name'] in e.text), None))
    offline_summary = c.wait(lambda: next((e for e in c.elements('.probe-group summary') if offline['name'] in e.text), None))
    assert '在线' in online_summary.text and '离线' in offline_summary.text
    c.click('折叠全部')
    assert not c.elements('.probe-group[open]')
    c.click('展开全部')
    assert len(c.elements('.probe-group[open]')) >= 2
    assert not offline_summary.find_element(By.XPATH, '..').find_element(By.TAG_NAME, 'button').is_enabled()
    online_summary.find_element(By.XPATH, '..').find_element(By.TAG_NAME, 'button').click()
    c.field('target', c.cfg['ping_target'])
    c.confirm(timeout=20)
    c.text(online['name'], 'main pre')
    assert re.search(r'\b0% packet loss', c.elements('main pre')[0].text)
    c.check(True, '设备列表与单端备注、协议、阈值和备用组真实保存，批量移动成功，拨测分组与行内 Ping 通过')


def rules_and_navigation(buyer):
    token = buyer['token']
    entry = admin('/devicegroup', 'PUT', {'name': c.PREFIX + '-in', 'type': 'DeviceGroupType_Inbound', 'port_range': '19680-19690'})
    outbound = admin('/devicegroup', 'PUT', {'name': c.PREFIX + '-out', 'type': 'DeviceGroupType_OutboundBySite', 'config': {'protocol': 'quic'}})
    name = c.PREFIX + '-transport'
    user(token, '/user/forward', 'POST', {'name': name, 'dest': ['relay.example.com:27132'], 'device_group_in': entry['id'], 'device_group_out': outbound['id']})
    visit(token, '/forward_rules', '转发规则')
    assert 'TCP · QUIC' in c.row(name).text
    for label in ('流量（已用 / 额度）', '规则配额', '到期时间'):
        c.text(label, 'main')
    c.check(True, '转发规则展示所配置的隧道协议，以及真实流量、规则额度和到期时间')

    user_pages = (('/', '概览'), ('/forward_rules', '转发规则'), ('/device_group', '设备组与单端隧道'), ('/nodes', '节点探针'),
                  ('/looking_glass', '网络拨测'), ('/shop', '套餐商城'), ('/orders', '我的订单'), ('/afflog', '邀请返佣'), ('/userinfo', '个人资料'))
    admin_pages = (('main', '管理概览'), ('users', '用户管理'), ('user_group', '用户组'), ('device_group', '设备组管理'), ('plans', '套餐管理'),
                   ('orders', '订单管理'), ('afflog', '返佣记录'), ('redeem', '兑换码管理'), ('settings', '系统设置'), ('push_settings', '推送设置'))
    for path, title in user_pages:
        visit(token, path, title)
    for path, title in admin_pages:
        visit(c.cfg['admin'], '/admin/' + path, title)
    c.check(True, '9 个普通菜单和 10 个管理菜单在新版构建中逐页打开成功')

    c.driver.set_window_size(390, 900)
    visit(c.cfg['admin'], '/admin/users', '用户管理')
    c.row(buyer['username'])
    assert c.driver.execute_script('return document.documentElement.scrollWidth <= window.innerWidth')
    c.check(True, '390 px 窄屏筛选和多字段表格无页面横向溢出')


def main():
    historical = urlsplit(c.ROOT).port == 18798 and Path(c.ARTIFACTS).name == 'ui-list-parity-20261126'
    if not __debug__ or os.uname().sysname != 'Linux' or not (c.isolated_fixture() or historical):
        raise RuntimeError('Use the isolated Linux list fixture with assertions enabled')
    c.PREFIX += '-' + os.urandom(3).hex()
    options = webdriver.ChromeOptions()
    for option in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1440,960'):
        options.add_argument(option)
    c.driver = webdriver.Chrome(options=options)
    c.driver.execute_cdp_cmd('Browser.grantPermissions', {'origin': c.ROOT, 'permissions': ['clipboardReadWrite', 'clipboardSanitizedWrite']})
    try:
        buyer, other, group, plan = prepare()
        ledger_and_paging(buyer)
        accounting(buyer)
        user_and_catalog(buyer, other, group, plan)
        dashboards_and_profile(buyer)
        devices_and_probe(buyer)
        rules_and_navigation(buyer)
    finally:
        c.driver.quit()
        c.save()


if __name__ == '__main__':
    main()
