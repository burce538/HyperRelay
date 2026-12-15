"""Exercise the gaps found in the 19-page audit on an isolated Linux Master."""
import argparse
import contextlib
from decimal import Decimal
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shlex
import signal
import socket
import subprocess
import tempfile
from threading import Thread
import time
import urllib.parse
import urllib.request
import urllib.error

import admin_live as a
import client_live as c
from selenium import webdriver
from selenium.common.exceptions import TimeoutException
from selenium.webdriver.common.by import By
from selenium.webdriver.support.ui import Select


cfg = c.cfg
prefix = os.environ.get('HYPERRELAY_COVERAGE_PREFIX', c.PREFIX)
driver = None
run_dir = None
owner = other = inviter = None
groups = {}
plans = {}


def request(path, method='GET', data=None, token=None, success=True):
    return c.api(path, method, data, token if token is not None else cfg['admin'], success)


def data(path, method='GET', values=None, token=None):
    return request(path, method, values, token)['data']


def fixture_read(path, values):
    address = cfg['history_url'].rsplit('/', 1)[0] + '/' + path
    call = urllib.request.Request(address, data=json.dumps(values).encode(),
        headers={'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key']})
    with urllib.request.urlopen(call, timeout=10) as response:
        return json.load(response)


def profile(person):
    return data('/user/info', token=person['token'])


def visit(person, route, heading):
    a.move_session(person['token'] if person else cfg['admin'], route, heading)
    c.wait(lambda: not any('正在加载' in element.text for element in c.elements('[role=status]')))


def login(name, password):
    return data('/auth/login', 'POST', {'username': name, 'password': password}, token='')


def actor(suffix):
    name = prefix + '-' + suffix
    token = data('/auth/register', 'POST', {'username': name, 'password': cfg['password']}, token='')
    return {'id': data('/user/info', token=token)['id'], 'name': name, 'token': token}


def dialog(values=None, label='确认'):
    for name, value in (values or {}).items():
        c.field(name, value)
    c.confirm(label, timeout=35)


def rejects(values=None, label='确认', message=None):
    for name, value in (values or {}).items():
        c.field(name, value)
    c.click(label, 'dialog[open]')
    alert = c.wait(lambda: next(iter(c.elements('dialog[open] [role=alert]')), None))
    if message:
        assert message in alert.text, alert.text
    a.cancel()


def kv(key):
    return json.loads(data('/admin/kv/' + key))


def page_value(label):
    return c.wait(lambda: next((row.find_element(By.TAG_NAME, 'strong').text for row in c.elements('.metric')
                                if row.find_element(By.CSS_SELECTOR, '.metric-label').text == label), None))


def bytes_label(value):
    if value is None:
        return '—'
    units = ('B', 'KiB', 'MiB', 'GiB', 'TiB')
    index = min(4, max(0, (max(1, int(value)).bit_length() - 1) // 10))
    return f'{value / 1024**index:,.2f}'.rstrip('0').rstrip('.') + ' ' + units[index]


def row_text(selector):
    return [[cell.text for cell in entry.find_elements(By.TAG_NAME, 'td')] for entry in c.elements(selector)]


def rule_list(person, suffix=''):
    return data('/user/forward?size=100' + suffix, token=person['token'])


def find_item(path, name, key='name'):
    return next(item for item in data(path) if item[key] == name)


def fill_new_rule(person, name, entry, exit_group, protocol, targets, port):
    visit(person, '/forward_rules', '转发规则')
    c.click('新建规则', '.page-actions')
    c.field('name', name)
    c.select('dialog[open] select:not([name]):nth-of-type(1)', entry)
    if exit_group is not None:
        c.select('dialog[open] select[aria-label="出口设备组"]', exit_group)
    c.field('port', port)
    c.field('protocol', protocol)
    c.field('targets', '\n'.join(targets))


def click_named_rule(person, name, entry, exit_group, protocol, targets, port=''):
    fill_new_rule(person, name, entry, exit_group, protocol, targets, port)
    c.confirm('创建规则')
    c.row(name)
    return next(item for item in rule_list(person) if item['name'] == name)


def group(suffix, kind, **values):
    result = data('/admin/devicegroup', 'PUT', {'name': prefix + '-' + suffix, 'type': kind, **values})
    groups[suffix] = result
    return result


def user_group(suffix, group_id, duplicate=False):
    visit(None, '/admin/user_group', '用户组')
    c.click('新建')
    values = {'name': prefix + '-' + suffix, 'id': group_id}
    if duplicate:
        rejects(values, '保存')
    else:
        dialog(values, '保存')


def prepare():
    global owner, other, inviter
    cfg['admin'] = login(cfg['admin_name'], cfg['admin_password'])
    assert profile({'token': cfg['admin']})['username'] == cfg['admin_name']
    original = kv('site_info')
    request('/admin/kv/site_info', 'PUT', {**original, 'allow_register': True, 'allow_single_tunnel': True,
                                         'allow_looking_glass': True, 'register_captcha_policy': 0, 'register_policy': 0})
    owner, other, inviter = (actor(label) for label in ('buyer', 'observer', 'inviter'))
    for person in (owner, other):
        request(f'/admin/user/{person["id"]}', 'POST', {'max_rules': 60, 'traffic_enable': 5 * 1024**3})
    request('/admin/shop/order/accounting', 'POST', {'uid': owner['id'], 'amount': 100, 'message': 'coverage fixture'})
    request('/admin/aff/log/accounting', 'POST', {'uid': owner['id'], 'amount': 5, 'message': 'coverage fixture'})
    for suffix, ports in (('entry', '19410-19429'), ('next-entry', '19430-19439')):
        group(suffix, 'DeviceGroupType_Inbound', port_range=ports, config={'direct_policy': 1})
    group('exit', 'DeviceGroupType_OutboundBySite', connect_host=cfg['runner_ip'] + ':28971', config={'protocol': 'quic'})
    group('other-exit', 'DeviceGroupType_OutboundBySite', connect_host=cfg['runner_ip'] + ':28972', config={'protocol': 'quic'})
    driver.get(c.ROOT + '/console/')
    # A local fixture on the isolated Master inserts prior-day data; UI reads still use real APIs.


def rule_editor_and_export():
    first = click_named_rule(owner, prefix + '-tcp', groups['entry']['id'], groups['exit']['id'], 'tcp',
                             [cfg['target'], cfg['second_target']])
    options = json.loads(first['config'])
    assert 19410 <= first['listen_port'] <= 19429 and options['protocol'] == 'tcp' and options['dest'] == [cfg['target'], cfg['second_target']]
    second = click_named_rule(owner, prefix + '-udp', groups['entry']['id'], groups['exit']['id'], 'udp',
                              [cfg['target']], 19429)
    assert json.loads(second['config'])['protocol'] == 'udp'
    c.row_action(second['name'], '编辑规则')
    c.select('dialog[open] select:not([name]):nth-of-type(1)', groups['next-entry']['id'])
    c.field('port', 19430)
    c.confirm('保存修改')
    moved = next(item for item in rule_list(owner) if item['id'] == second['id'])
    assert moved['device_group_in'] == groups['next-entry']['id'] and moved['listen_port'] == 19430
    c.check(True, '规则自动端口、入口切换、TCP/UDP 和多目标保存后核对')

    for name in (first['name'], second['name']):
        c.row(name).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
    c.click('批量导出')
    c.click('复制规则 JSON', 'dialog[open]')
    c.text('已复制', 'dialog[open]')
    copied = driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])')
    assert len(copied.splitlines()) == 2
    expected = {item['name']: json.loads(item['config']) for item in (first, moved)}
    c.click('关闭', 'dialog[open]')
    visit(other, '/forward_rules', '转发规则')
    c.click('批量导入')
    dialog({'device_group_in': groups['entry']['id'], 'device_group_out': groups['exit']['id'], 'content': copied})
    c.text('拒绝 0 条')
    imported = rule_list(other)
    assert {item['name'] for item in imported} == set(expected)
    for item in imported:
        config = json.loads(item['config'])
        assert config['protocol'] == expected[item['name']]['protocol'] and config['dest'] == expected[item['name']]['dest']
        assert item['device_group_in'] == groups['entry']['id'] and item['device_group_out'] == groups['exit']['id']
    c.check(True, '多选规则实际复制到剪贴板并导入另一测试账号')


def rule_input_variants():
    name = prefix + '-target-formats'
    entry, exit_group = groups['entry']['id'], groups['exit']['id']
    targets = [cfg['target'], 'echo.example.invalid:443', '[2001:db8::9]:9443']
    rule = click_named_rule(owner, name, entry, exit_group, 'tcp', targets, 19428)
    assert json.loads(rule['config'])['dest'] == targets
    for label, port, values in (('outside', 19500, targets), ('occupied', 19428, targets),
                                ('malformed-ipv6', 19427, ['2001:db8::9:9443']),
                                ('non-numeric-target-port', 19427, ['127.0.0.1:bad']),
                                ('invalid-target-port', 19427, ['127.0.0.1:65536'])):
        bad_name = prefix + '-' + label
        fill_new_rule(owner, bad_name, entry, exit_group, 'tcp', values, port)
        rejects(label='创建规则')
        assert all(item['name'] != bad_name for item in rule_list(owner))
    assert next(item for item in rule_list(owner) if item['id'] == rule['id']) == rule
    c.row_action(name, '编辑规则')
    c.select('dialog[open] select[aria-label="出口设备组"]', 0)
    dialog(label='保存修改')
    c.reload_page('转发规则')
    c.row_action(name, '编辑规则')
    assert Select(driver.find_element(By.CSS_SELECTOR, 'dialog[open] select[aria-label="出口设备组"]')).first_selected_option.get_attribute('value') == '0'
    name += '-direct'
    dialog({'name': name}, label='保存修改')
    current = next(item for item in rule_list(owner) if item['id'] == rule['id'])
    assert current['name'] == name and current['device_group_out'] == 0
    assert json.loads(current['config'])['dest'] == targets
    c.check(True, '02-05 合法 IPv4、域名、IPv6 真实保存，非法目标端口、占用、越界和缺括号全部拒绝；切直连、刷新、改名后保持')

    def advanced(label):
        c.row_action(name, '更多规则操作')
        c.click(label, 'dialog[open]')

    def saved_config():
        return json.loads(next(item['config'] for item in rule_list(owner) if item['id'] == rule['id']))

    tuning = {'dest_policy': 'ip_hash', 'accept_proxy_protocol': 1, 'speed_limit': 4194304,
              'ip_limit': 6, 'connection_limit': 27}
    for mode in (1, 2, 3, 0):
        advanced('高级配置')
        dialog({**tuning, 'proxy_protocol': mode})
        config = saved_config()
        assert all(config[key] == value for key, value in tuning.items()) and config.get('proxy_protocol', 0) == mode
        assert config['dest'] == targets
    advanced('编辑配置 JSON')
    rejects({'config': '{'}, label='确认')
    advanced('编辑配置 JSON')
    rejects({'config': json.dumps({**saved_config(), 'tls': True})}, label='确认', message='不支持 TLS 入站')
    assert not saved_config().get('tls')
    advanced('编辑配置 JSON')
    dialog({'config': json.dumps({**saved_config(), 'accept_proxy_protocol': 0, 'dest_policy': 'failover'})})
    c.reload_page('转发规则')
    advanced('高级配置')
    assert Select(driver.find_element(By.NAME, 'accept_proxy_protocol')).first_selected_option.get_attribute('value') == '0'
    assert Select(driver.find_element(By.NAME, 'dest_policy')).first_selected_option.get_attribute('value') == 'failover'
    a.cancel()
    c.check(True, 'Proxy Protocol 收发各模式和限额读回、JSON 保存与拒绝历史 TLS 入站')


def rules_page_allowance():
    expiry = int(time.time()) + 86400
    request(f'/admin/user/{owner["id"]}', 'POST', {'expire': expiry, 'traffic_used': 1024, 'traffic_enable': 8 * 1024**2})
    rules = []
    for index in range(12):
        rules.append(data('/user/forward', 'POST', {
            'name': f'{prefix}-allowance-{index:02}', 'device_group_in': groups['entry']['id'],
            'device_group_out': 0, 'listen_port': 19410 + index,
            'protocol': 'tcp', 'dest': [cfg['target']],
        }, token=owner['token']))
    body = json.dumps({'uid': owner['id'], 'gid': groups['entry']['id'], 'history_only': True}).encode()
    fixture = urllib.request.Request(cfg['history_url'], data=body, headers={
        'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key'],
    })
    with urllib.request.urlopen(fixture, timeout=10) as response:
        assert response.status == 200
    reported = data('/user/statistic', token=owner['token'])
    assert reported['expire'] == expiry and reported['traffic_today'] == 3072 and reported['traffic_yesterday'] == 8192
    visit(owner, '/forward_rules', '转发规则')
    expected_date = driver.execute_script('return new Date(arguments[0]*1000).toLocaleString("zh-CN",{hour12:false})', expiry)
    for label, value in {
        '流量（已用 / 额度）': f'{bytes_label(reported["traffic_used"])} / {bytes_label(reported["traffic_enable"])}',
        '到期时间': expected_date, '规则配额': f'{reported["rule_count"]} / {reported["max_rules"]}',
        '今日转发量（未计倍率）': bytes_label(3072), '昨日转发量（未计倍率）': bytes_label(8192),
    }.items():
        assert page_value(label) == value, (label, value)
    expected = [item['name'] for item in reversed(rules)]
    def rows():
        return [row.find_element(By.CSS_SELECTOR, '.rule-title').text for row in c.elements('tbody tr.rule-row')]
    c.select('[aria-label="规则每页条数"]', 10)
    c.wait(lambda: rows() == expected[:10])
    c.click('下一页', '.pagination')
    c.wait(lambda: rows() == expected[10:])
    c.click('上一页', '.pagination')
    c.wait(lambda: rows() == expected[:10])
    c.reload_page('转发规则')
    assert driver.find_element(By.CSS_SELECTOR, '[aria-label="规则每页条数"]').get_attribute('value') == '10'
    c.wait(lambda: rows() == expected[:10])
    request('/user/forward', 'DELETE', {'ids': [item['id'] for item in rules]}, token=owner['token'])
    c.check(True, f'02-02 核对 12 条规则双向分页和刷新，非零今日 3072、昨日 8192、用量额度、规则上限及到期秒与 API 对齐')


def probe_rule_socket(port, protocol, reply_prefix=b''):
    marker = b'acceptance-' + os.urandom(6).hex().encode()
    sock_type = socket.SOCK_STREAM if protocol == 'tcp' else socket.SOCK_DGRAM
    try:
        with socket.socket(socket.AF_INET, sock_type) as conn:
            conn.settimeout(.55)
            conn.connect((cfg['runner_ip'], port))
            conn.sendall(marker)
            return conn.recv(512) == reply_prefix + marker
    except OSError:
        return False


def rule_copy_and_edit_data_plane():
    entry = groups['entry']
    name = prefix + '-copy-original'
    tagged = os.environ['HYPERRELAY_TAGGED_TARGET']
    hops = {address.rsplit(':', 1)[0] for address in (tagged, cfg['target'])}
    with run_node(entry, allowed_targets=hops):
        source = click_named_rule(owner, name, entry['id'], 0, 'all', [cfg['target']], 19410)
        automatic = click_named_rule(owner, prefix + '-automatic', entry['id'], 0, 'tcp', [cfg['target']])
        assert 19410 <= automatic['listen_port'] <= 19429 and automatic['listen_port'] != source['listen_port']
        copy_port = next(port for port in range(19418, 19427) if port != automatic['listen_port'])
        c.row_action(name, '更多规则操作')
        c.click('复制为新规则', 'dialog[open]')
        copy_name = name + '-copied'
        dialog({'name': copy_name, 'port': copy_port}, '创建规则')
        def get_rule(label):
            return next(rule for rule in rule_list(owner) if rule['name'] == label)
        def immutable_fields(rule):
            return tuple(rule[key] for key in ('id', 'uid', 'name', 'config', 'listen_port', 'device_group_in', 'device_group_out'))
        copied = get_rule(copy_name)
        assert copied['id'] != source['id'] and copied['listen_port'] == copy_port
        assert json.loads(copied['config'])['dest'] == [cfg['target']]
        c.reload_page('转发规则')
        for protocol in ('tcp', 'udp'):
            c.wait(lambda: probe_rule_socket(copy_port, protocol), timeout=24)
        c.row_action(copy_name, '编辑规则')
        assert driver.find_element(By.NAME, 'port').get_attribute('value') == str(copy_port)
        c.field('targets', tagged)
        c.field('protocol', 'udp')
        a.cancel()
        assert immutable_fields(get_rule(copy_name)) == immutable_fields(copied)
        c.row_action(copy_name, '编辑规则')
        rejects({'port': source['listen_port']}, '保存修改')
        assert immutable_fields(get_rule(copy_name)) == immutable_fields(copied)
        c.row_action(copy_name, '编辑规则')
        dialog({'protocol': 'udp'}, '保存修改')
        c.wait(lambda: probe_rule_socket(copy_port, 'udp') and not probe_rule_socket(copy_port, 'tcp'), timeout=24)
        c.row_action(copy_name, '更多规则操作')
        c.click('高级配置', 'dialog[open]')
        dialog({'dest_policy': 'failover'})
        c.row_action(copy_name, '编辑规则')
        dialog({'targets': tagged + '\n' + cfg['target']}, '保存修改')
        assert json.loads(get_rule(copy_name)['config'])['dest'] == [tagged, cfg['target']]
        c.wait(lambda: probe_rule_socket(copy_port, 'udp', b'changed-target:'), timeout=24)
        c.row_action(copy_name, '编辑规则')
        dialog({'targets': cfg['target'] + '\n' + tagged}, '保存修改')
        c.wait(lambda: probe_rule_socket(copy_port, 'udp'), timeout=24)
        c.row_action(copy_name, '编辑规则')
        taken = {source['listen_port'], automatic['listen_port'], copy_port}
        new_port = next(port for port in range(19415, 19429) if port not in taken)
        dialog({'port': new_port}, '保存修改')
        saved = get_rule(copy_name)
        assert saved['id'] == copied['id'] and saved['uid'] == owner['id'] and saved['listen_port'] == new_port
        assert json.loads(saved['config'])['dest'] == [cfg['target'], tagged]
        c.wait(lambda: probe_rule_socket(new_port, 'udp') and not probe_rule_socket(copy_port, 'udp'), timeout=24)
        c.row_action(copy_name, '删除规则')
        a.cancel()
        assert probe_rule_socket(new_port, 'udp')
        c.row_action(copy_name, '删除规则')
        dialog(label='确认删除')
        c.wait(lambda: not probe_rule_socket(new_port, 'udp'), timeout=24)
        assert all(rule['id'] != copied['id'] for rule in rule_list(owner)) and probe_rule_socket(source['listen_port'], 'tcp')
        c.check(True, '02-04、M02-01 手填和自动端口，副本改端口后 TCP/UDP 双通，取消和冲突保持，单改协议、目标/顺序、监听迁移和删除均实测')


def rule_batch_update_port_scope():
    shared = 19430
    second_entry = group('same-port-alt', 'DeviceGroupType_Inbound', port_range='19430-19438', config={'direct_policy': 1})
    for item, suffix, port in ((groups['next-entry'], 'update-picked', shared), (second_entry, 'update-control', shared),
                               (groups['next-entry'], 'other-port-control', shared + 1)):
        data('/user/forward', 'POST', {'name': prefix + '-' + suffix, 'device_group_in': item['id'], 'device_group_out': 0,
             'listen_port': port, 'dest': [cfg['target']], 'protocol': 'tcp'}, token=owner['token'])
    read = lambda: {row['id']: row for row in rule_list(owner)}
    before = read()
    chosen = next(row for row in before.values() if row['name'] == prefix + '-update-picked')
    visit(owner, '/forward_rules', '转发规则')
    c.click('按端口更新')
    dialog({'device_group_in': chosen['device_group_in'], 'content': f'{shared},{cfg["second_target"]}'})
    now = read()
    assert now.keys() == before.keys()
    for identity, value in before.items():
        if identity == chosen['id']:
            assert json.loads(now[identity]['config'])['dest'] == [cfg['second_target']]
        else:
            assert now[identity] == value
    c.check(True, '02-08、M02-04 同端口双入口和同入口不同端口对照，浏览器按端口更新仅命中所选入口与端口')


def rule_sync_diagnostics():
    entry = groups['next-entry']
    outlet = groups['other-exit']
    direct_name, remote_name = prefix + '-bind-conflict', prefix + '-outlet-offline'
    port = 19430
    settings = kv('site_info')
    settings_path = '/admin/kv/site_info'
    host = cfg['target'].rsplit(':', 1)[0]
    records = {}
    issues = []

    def diagnose(label, is_admin, *required, reveal=False):
        route = f'/admin/users/{owner["id"]}/rules' if is_admin else '/forward_rules'
        visit(None if is_admin else owner, route, '代管规则' if is_admin else '转发规则')
        c.row_action(label, '更多规则操作')
        c.click('运行诊断', 'dialog[open]')
        dialog()
        c.text('入口诊断', '.section-stack')
        c.text('出口诊断', '.section-stack')
        c.text('面板反馈', '.section-stack')
        backend = c.elements('.result-text')[0].text
        url = (f'/admin/user/{owner["id"]}/forward' if is_admin else '/user/forward') + f'/{records[label]["id"]}/diagnose'
        actual = data(url, token=None if is_admin else owner['token'])
        assert (host in json.dumps(actual, ensure_ascii=False)) is reveal
        if not all(value in backend for value in required):
            issues.append(f'{label.rsplit("-", 1)[-1]}/{"管理员" if is_admin else "用户"} {required}: {backend.splitlines()[-1]}')
        return actual

    def result_status(identity):
        reply = data(f'/admin/devicegroup/{entry["id"]}/rule_status')
        for item in reply.get('results') or []:
            if item['rule_id'] == identity:
                return item['state']
        return None

    try:
        request(settings_path, 'PUT', {**settings, 'diagnose_hide_ip': 1})
        records[remote_name] = click_named_rule(owner, remote_name, entry['id'], outlet['id'], 'all', [cfg['target']], port + 1)
        for admin in (False, True):
            result = diagnose(remote_name, admin, '未同步', reveal=admin)
            assert '离线' in result['inbound']['result'][0]['result'] and '离线' in result['outbounds'][0]['result'][0]['result']
        records[direct_name] = click_named_rule(owner, direct_name, entry['id'], 0, 'all', [cfg['target']], port)
        identity = records[direct_name]['id']
        with contextlib.ExitStack() as closer:
            occupied = socket.socket()
            occupied.bind(('0.0.0.0', port))
            occupied.listen()
            closer.callback(occupied.close)
            with run_node(entry):
                c.wait(lambda: result_status(identity) == 'failed', timeout=26)
                visit(owner, '/forward_rules', '转发规则')
                c.select('[aria-label="按状态筛选"]', 'ForwardRuleStatus_Failed')
                assert '下发异常' in c.row(direct_name).text
                assert not probe_rule_socket(port, 'tcp')
                c.check(True, '02-07 真实监听端口冲突，Node 回报失败，规则表失败状态和连接结果一致')
                for admin in (False, True):
                    diagnose(direct_name, admin, '下发异常', reveal=admin)
                occupied.close()
                visit(owner, '/forward_rules', '转发规则')
                c.row_action(direct_name, '暂停规则')
                c.wait(lambda: result_status(identity) == 'paused', timeout=26)
                c.row_action(direct_name, '恢复规则')
                c.wait(lambda: result_status(identity) == 'running', timeout=26)
                c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=25)
                c.check(True, '02-07 解除冲突并恢复后，Node 报告运行，TCP/UDP 均恢复实际回显')
                for admin in (False, True):
                    diagnose(direct_name, admin, '正常运行', reveal=admin)
        assert not issues, ' | '.join(issues)
        c.check(True, '02-11 浏览器用两角色逐一诊断离线、未同步、端口冲突及恢复，状态和地址遮蔽与 API 一致')
    finally:
        request(settings_path, 'PUT', settings)


def rule_tuning_runtime():
    entry, port = groups['next-entry'], 19435
    name = prefix + '-runtime-tuning'
    target, tagged = cfg['target'], os.environ['HYPERRELAY_TAGGED_TARGET']
    payload = b'controlled-proxy-frame\n'

    def wire(protocol, send=payload, source=None):
        family = socket.SOCK_STREAM if protocol == 'tcp' else socket.SOCK_DGRAM
        try:
            with socket.socket(socket.AF_INET, family) as conn:
                conn.settimeout(1.2)
                if source:
                    conn.bind((source, 0))
                conn.connect((cfg['runner_ip'], port))
                conn.sendall(send)
                if protocol == 'udp':
                    return conn.recv(2048)
                response = b''
                while not response.endswith(payload) and len(response) < 2048:
                    part = conn.recv(2048)
                    if not part:
                        break
                    response += part
                return response
        except OSError:
            return b''

    def apply(values):
        endpoint = f'/admin/devicegroup/{entry["id"]}/rule_status'
        before = data(endpoint)['applied_version']
        c.row_action(name, '更多规则操作')
        c.click('高级配置', 'dialog[open]')
        dialog(values)
        result = next(row for row in rule_list(owner) if row['name'] == name)
        assert result['id'] == source['id']
        actual = json.loads(result['config'])
        for key, value in values.items():
            assert actual.get(key, 0) == value, (key, actual.get(key), value)
        c.wait(lambda: data(endpoint)['applied_version'] > before, timeout=26)

    def transfer_large():
        raw = b'T' * (64 * 1024)
        with socket.create_connection((cfg['runner_ip'], port), timeout=7) as conn:
            start = time.monotonic()
            conn.sendall(raw)
            received = bytearray()
            while len(received) < len(raw):
                part = conn.recv(len(raw) - len(received))
                assert part
                received.extend(part)
            assert received == raw
            return time.monotonic() - start

    hops = {address.rsplit(':', 1)[0] for address in (target, tagged)}
    with run_node(entry, allowed_targets=hops):
        source = click_named_rule(owner, name, entry['id'], 0, 'all', [target], port)
        c.wait(lambda: wire('tcp') == payload and wire('udp') == payload, timeout=27)
        before = transfer_large()
        frame = b'\r\n\r\n\x00\r\nQUIT\n'
        for option, tcp_prefix, udp_prefix in ((1, b'PROXY ', b''), (2, frame, frame), (3, frame, b''), (0, b'', b'')):
            apply({'proxy_protocol': option})
            for protocol, prefix_bytes in (('tcp', tcp_prefix), ('udp', udp_prefix)):
                result = wire(protocol)
                assert (result.startswith(prefix_bytes) if prefix_bytes else result == payload), (protocol, option, result[:24])
                assert result.endswith(payload)
        apply({'accept_proxy_protocol': 1})
        assert wire('tcp', b'PROXY UNKNOWN\r\n' + payload) == payload
        apply({'accept_proxy_protocol': 0})
        assert wire('tcp', b'PROXY UNKNOWN\r\n' + payload) == b'PROXY UNKNOWN\r\n' + payload

        apply({'connection_limit': 1})
        with socket.create_connection((cfg['runner_ip'], port), timeout=3) as holder:
            holder.sendall(payload)
            assert holder.recv(512) == payload
            assert wire('tcp') != payload
        c.wait(lambda: wire('tcp') == payload)
        apply({'connection_limit': 0, 'ip_limit': 1})
        with socket.create_connection((cfg['runner_ip'], port), timeout=3, source_address=('127.0.0.1', 0)) as holder:
            holder.sendall(payload)
            assert holder.recv(512) == payload
            assert wire('tcp', source='127.0.0.1') == payload
            assert wire('tcp', source='127.0.0.2') != payload
        apply({'ip_limit': 0, 'speed_limit': 32768})
        restricted = transfer_large()
        apply({'speed_limit': 0})
        cleared = transfer_large()
        assert restricted >= 1.35 and restricted - max(before, cleared) >= 1.0
        assert wire('tcp', source='127.0.0.2') == payload

        c.row_action(name, '编辑规则')
        dialog({'targets': target + '\n' + tagged}, '保存修改')
        apply({'dest_policy': 'round'})
        actual = [wire('tcp') for _ in range(4)]
        assert actual[0] == actual[2] and actual[1] == actual[3] and set(actual) == {payload, b'changed-target:' + payload}
        c.reload_page('转发规则')
        c.row_action(name, '更多规则操作')
        c.click('编辑配置 JSON', 'dialog[open]')
        config = json.loads(driver.find_element(By.NAME, 'config').get_attribute('value'))
        assert config['dest_policy'] == 'round' and config['dest'] == [target, tagged]
        for key in ('speed_limit', 'ip_limit', 'connection_limit', 'accept_proxy_protocol', 'proxy_protocol'):
            assert config.get(key, 0) == 0
        a.cancel()
        c.check(True, f'02-06、M02-03 实包核对 Proxy Protocol v1/v2 TCP/UDP、接收与关闭、双目标轮询、连接数及双源 IP、64 KiB 限速 {restricted:.2f} 秒与清零 {cleared:.2f} 秒，JSON 读回')


def rule_path_migrations():
    inputs = [group(f'migration-in-{index}', 'DeviceGroupType_Inbound',
                    port_range='19410-19419', config={'direct_policy': 1}) for index in (1, 2)]
    links = []
    for index in (1, 2):
        with socket.socket() as reservation:
            reservation.bind(('', 0))
            port = reservation.getsockname()[1]
        outlet = group(f'migration-out-{index}', 'DeviceGroupType_OutboundBySite',
                       connect_host=f'{cfg["runner_ip"]}:{port}', config={'protocol': 'quic'})
        links.append((outlet, port))
    single_name, first_name, second_name, stable_name = [prefix + '-' + key for key in ('single-path', 'batch-first', 'batch-second', 'unchanged')]
    labels = (single_name, first_name, second_name, stable_name)
    ports = list(range(19410, 19414))
    ids = {}
    token = owner['token']

    def current():
        return {row['name']: row for row in rule_list(owner)}

    def select_batch():
        for label in (first_name, second_name):
            control = c.row(label).find_element(By.CSS_SELECTOR, 'input[type=checkbox]')
            if not control.is_selected():
                control.click()

    def select_group(ingress, egress):
        if ingress is not None:
            c.select('dialog[open] select:not([name]):nth-of-type(1)', ingress)
        if egress is not None:
            c.select('dialog[open] select[aria-label="出口设备组"]', egress)

    def show_paths(ingress, egress):
        snapshot = current()
        for label in labels[:3]:
            row = snapshot[label]
            assert (row['id'], row['device_group_in'], row['device_group_out']) == (ids[label], ingress, egress)
        control = snapshot[stable_name]
        assert control['id'] == ids[stable_name] and control['device_group_in'] == inputs[0]['id'] and control['device_group_out'] == 0
        endpoint = f'/admin/devicegroup/{ingress}/rule_status'
        need = {ids[label] for label in labels[:3]}
        c.wait(lambda: {entry['rule_id'] for entry in data(endpoint).get('results') or [] if entry['state'] == 'running'} >= need, timeout=27)
        for port in ports[:3]:
            c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=27)

    def move(ingress, egress, *, cancel=False):
        visit(owner, '/forward_rules', '转发规则')
        c.row_action(single_name, '编辑规则')
        select_group(ingress, egress)
        if cancel:
            a.cancel()
        else:
            dialog(label='保存修改')
        select_batch()
        c.click('更换设备组')
        updates = {key: value for key, value in (('device_group_in', ingress), ('device_group_out', egress)) if value is not None}
        if cancel:
            for field, value in updates.items():
                c.field(field, value)
            a.cancel()
        else:
            dialog(updates)

    with run_node(inputs[0]), run_node(*links[0]):
        for label, port in zip(labels, ports, strict=True):
            outlet = 0 if label == stable_name else links[0][0]['id']
            ids[label] = click_named_rule(owner, label, inputs[0]['id'], outlet, 'all', [cfg['target']], port)['id']
        show_paths(inputs[0]['id'], links[0][0]['id'])
        original = {label: (row['device_group_in'], row['device_group_out'], row['config']) for label, row in current().items()}
        move(inputs[1]['id'], links[1][0]['id'], cancel=True)
        assert {label: (row['device_group_in'], row['device_group_out'], row['config']) for label, row in current().items()} == original

    for input_index, exit_index, update_input, update_outlet in ((1, 0, True, False), (1, 1, False, True), (0, 0, True, True)):
        entry, outlet = inputs[input_index], links[exit_index]
        with run_node(entry), run_node(*outlet):
            move(entry['id'] if update_input else None, outlet[0]['id'] if update_outlet else None)
            show_paths(entry['id'], outlet[0]['id'])
            c.check(True, f'单条和双条批量迁移：入口 #{entry["id"]}、出口 #{outlet[0]["id"]} 确认计划并实际回显 TCP/UDP')

    with run_node(inputs[0]), run_node(*links[0]):
        visit(owner, '/forward_rules', '转发规则')
        for new_exit in (0, links[0][0]['id']):
            c.row_action(single_name, '编辑规则')
            select_group(None, new_exit)
            dialog(label='保存修改')
            assert current()[single_name]['device_group_out'] == new_exit
            c.wait(lambda: probe_rule_socket(ports[0], 'tcp') and probe_rule_socket(ports[0], 'udp'), timeout=24)
        c.row_action(first_name, '更多规则操作')
        c.click('高级配置', 'dialog[open]')
        dialog({'speed_limit': 32768})
        select_batch()
        c.click('批量高级配置')
        dialog({'connection_limit': 2})
        tested = current()
        for label in (first_name, second_name):
            assert json.loads(tested[label]['config'])['connection_limit'] == 2
        assert json.loads(tested[first_name]['config'])['speed_limit'] == 32768
        assert (tested[stable_name]['device_group_in'], tested[stable_name]['device_group_out'],
                tested[stable_name]['config']) == original[stable_name]
        if not all(probe_rule_socket(port, 'tcp') for port in ports[1:3]):
            show_paths(inputs[0]['id'], links[0][0]['id'])
        c.click('修改状态')
        dialog({'paused': True})
        for port in ports[1:3]:
            c.wait(lambda: not probe_rule_socket(port, 'tcp') and not probe_rule_socket(port, 'udp'), timeout=24)
        assert probe_rule_socket(ports[3], 'tcp')
        c.click('修改状态')
        dialog({'paused': False})
        show_paths(inputs[0]['id'], links[0][0]['id'])
        c.wait(lambda: all(current()[label]['traffic_used'] > 0 for label in (first_name, second_name)), timeout=28)
        # Let the final echo receipts settle before comparing the accounting total.
        time.sleep(12)
        usage = data('/user/statistic', token=token)['traffic_used']
        c.click('清零流量')
        dialog()
        assert all(current()[label]['traffic_used'] == 0 for label in (first_name, second_name))
        assert data('/user/statistic', token=token)['traffic_used'] == usage
        c.reload_page('转发规则')
        select_batch()
        c.click('批量删除')
        a.cancel()
        assert all(label in current() for label in labels)
        c.click('批量删除')
        dialog()
        assert set(current()) == {single_name, stable_name}
        for port in ports[1:3]:
            c.wait(lambda: not probe_rule_socket(port, 'tcp') and not probe_rule_socket(port, 'udp'), timeout=24)
        assert probe_rule_socket(ports[3], 'tcp')
        c.check(True, '02-09、M02-02、M02-04 取消，单换入口/出口及双换，批量高级字段保留、暂停/恢复、清零和删除，实流量与未选规则核对')


def managed_batch_runtime():
    permit = data('/admin/usergroup', 'PUT', {'name': prefix + '-managed-permit'})
    request(f'/admin/user/{owner["id"]}', 'POST', {'group_id': permit['id']})
    entry = groups['next-entry']
    port_range = (19433, 19434, 19435)
    names = [f'{prefix}-managed-batch-{i}' for i in range(3)]
    identities = {}
    with socket.socket() as reservation:
        reservation.bind(('', 0))
        tunnel_port = reservation.getsockname()[1]
    exit_group = group('managed-eligible-out', 'DeviceGroupType_OutboundBySite',
                       connect_host=f'{cfg["runner_ip"]}:{tunnel_port}', config={'protocol': 'quic'})
    denied_exit = group('managed-single-owner-out', 'DeviceGroupType_OutboundBySite', enable_for_gid=str(permit['id']))
    scope = 'section[aria-label="用户规则搜索结果"]'
    def select_rows():
        for name in names[:2]:
            cell = c.wait(lambda: next((element for element in c.elements(scope + ' td[data-label="规则名称"]')
                                       if element.text == name), None))
            element = cell.find_element(By.XPATH, '..').find_element(By.CSS_SELECTOR, 'input[type=checkbox]')
            if not element.is_selected():
                element.click()
    def records():
        return {row['id']: row for person in (owner, other, inviter) for row in rule_list(person)}
    def config_snapshot():
        return {i: (item['uid'], item['device_group_in'], item['device_group_out'], item['paused'], item['config'])
                for i, item in records().items()}
    def reply(port, expected):
        c.wait(lambda: all(probe_rule_socket(port, net) is expected for net in ('tcp', 'udp')), timeout=26)
    def acquire(port):
        try:
            connection = socket.create_connection((cfg['runner_ip'], port), timeout=2)
        except OSError:
            return None
        try:
            connection.sendall(b'managed')
            if connection.recv(15) == b'managed':
                return connection
        except OSError:
            pass
        connection.close()
        return None
    with run_node(entry), run_node(exit_group, tunnel_port):
        request(f'/admin/user/{inviter["id"]}', 'POST', {'max_rules': 2, 'traffic_enable': 1024**2})
        for label, person, port in zip(names, (owner, other, inviter), port_range, strict=True):
            rule = click_named_rule(person, label, entry['id'], 0, 'all', [cfg['target']], port)
            identities[label] = rule['id']
            reply(port, True)
        visit(None, '/admin/users', '用户管理')
        c.click('搜索用户规则')
        dialog({'gid_in': entry['id'], 'name': prefix + '-managed-batch-'}, '搜索')
        c.text(names[-1], scope)
        begin = config_snapshot()
        select_rows()
        c.click('更换设备组', scope)
        dialog({'device_group_out': exit_group['id']})
        for identity in (identities[names[0]], identities[names[1]]):
            assert records()[identity]['device_group_out'] == exit_group['id']
        for port in port_range:
            reply(port, True)
        assert config_snapshot()[identities[names[-1]]] == begin[identities[names[-1]]]
        previous = config_snapshot()
        select_rows()
        c.click('更换设备组', scope)
        rejects({'device_group_out': denied_exit['id']})
        assert config_snapshot() == previous
        select_rows()
        c.click('批量高级配置', scope)
        dialog({'connection_limit': 1})
        for label in names[:2]:
            assert json.loads(records()[identities[label]]['config'])['connection_limit'] == 1
        for port in port_range[:2]:
            with c.wait(lambda: acquire(port), timeout=26):
                assert not probe_rule_socket(port, 'tcp')
        select_rows()
        c.click('批量高级配置', scope)
        dialog({'connection_limit': 0})
        select_rows()
        c.click('批量暂停', scope)
        dialog()
        for port in port_range[:2]:
            reply(port, False)
        reply(port_range[-1], True)
        select_rows()
        c.click('批量恢复', scope)
        dialog()
        for port in port_range:
            reply(port, True)
        assert config_snapshot()[identities[names[-1]]] == begin[identities[names[-1]]]
        c.check(True, 'M11-06 管理员跨三个所有者选中其中两条，真实迁移出口和限制并发，权限不齐整批保持，暂停恢复实包及未选规则对照')


def dashboards():
    body = json.dumps({'uid': owner['id'], 'gid': groups['entry']['id']}).encode()
    fixture = urllib.request.Request(cfg['history_url'], data=body,
                                     headers={'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key']})
    with urllib.request.urlopen(fixture, timeout=10) as response:
        assert response.status == 200
    visit(owner, '/', '概览')
    stats = data('/user/statistic', token=owner['token'])
    assert page_value('转发规则') == f'{stats["rule_count"]} / {stats["max_rules"]}' and stats['rule_count'] > 0
    for label, key in [('今日转发量', 'traffic_today'), ('昨日转发量', 'traffic_yesterday'), ('累计转发量', 'forwarded_bytes')]:
        assert page_value(label) == bytes_label(stats[key]), (label, page_value(label), stats[key])
    assert stats['traffic_today'] and stats['traffic_yesterday'] and stats['forwarded_bytes']
    c.check(True, '普通概览规则数、今日昨日与累计流量逐项对账且使用非零数据')

    visit(None, '/admin/main', '管理概览')
    stats = data('/admin/statistic')
    assert page_value('昨日汇总流量') == bytes_label(stats['total_traffic_yesterday']) and stats['total_traffic_yesterday'] > 0
    assert page_value('上月收入') == f'¥{stats["income_last_month"]:.2f}' and stats['income_last_month'] > 0
    for period, title in (('today', '今日'), ('yesterday', '昨日')):
        c.select('.rank-period select', period)
        c.text('用户' + title + '计费流量排行', 'h2')
        sections = c.elements('.content-grid > section')
        for section, kind in zip(sections, ('user', 'node'), strict=True):
            actual = [[cell.text for cell in row.find_elements(By.TAG_NAME, 'td')]
                      for row in section.find_elements(By.CSS_SELECTOR, 'tbody tr.resource-row')]
            expected = stats[f'{kind}_traffic_rank_{period}']
            assert expected and actual == [[str(row.get('username') or row.get('name') or row.get('uid') or row.get('gid')),
                                           bytes_label(row['traffic'])] for row in expected]
    c.check(True, '管理概览今日昨日用户和节点排行逐行对账、昨日流量和上月收入一致')


def dashboard_income_boundaries():
    metrics = {
        'today': '今日收入', 'yesterday': '昨日充值',
        'this_month': '本月收入', 'last_month': '上月收入',
    }
    statistic = lambda: data('/admin/statistic')
    def monetary(stats, period):
        return Decimal(str(stats['income_' + period])).quantize(Decimal('0.01'))
    before = statistic()
    newly_registered = actor('income-history')
    body = json.dumps({'uid': newly_registered['id']}).encode()
    endpoint = cfg['history_url'].rsplit('/', 1)[0] + '/income_history'
    fixture = urllib.request.Request(endpoint, data=body, headers={
        'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key'],
    })
    with urllib.request.urlopen(fixture, timeout=12) as response:
        seeded = json.load(response)
    baseline = statistic()
    assert baseline['total_users'] == before['total_users'] + 1
    for period, amount in seeded.items():
        assert monetary(baseline, period) - monetary(before, period) == Decimal(amount), (period, amount)
    original = kv('payment_info')
    wallet = Decimal(profile(newly_registered)['balance'])
    try:
        with checkout_provider() as (gateway, secret, visits):
            request('/admin/kv/payment_info', 'PUT', {'min_deposit': 1, 'gateways': [{
                'name': 'closure-income', 'type': 'epay', 'enable': True, 'url': gateway, 'pid': '102',
                'secret': secret, 'callback_host': c.ROOT, 'fee_ratio': 0,
            }]})
            visit(newly_registered, '/shop', '套餐商城')
            c.click('充值')
            dialog({'amount': '4.13', 'gateway_name': 'closure-income'})
            pay = c.wait(lambda: next((link for link in c.elements('main a') if '打开付款页面' in link.text), None))
            number = dict(urllib.parse.parse_qsl(urllib.parse.urlsplit(pay.get_attribute('href')).query))['out_trade_no']
            assert monetary(statistic(), 'today') == monetary(baseline, 'today')
            pay.click()
            c.text('我的订单', 'h1')
            assert '待支付' in c.row(number).text and visits == [number]
            c.row_action(number, '继续支付')
            dialog()
            c.wait(lambda: next((link for link in c.elements('main a') if '打开付款页面' in link.text), None)).click()
            c.text('我的订单', 'h1')
            c.wait(lambda: '已完成' in c.row(number).text and visits == [number, number])
            assert Decimal(profile(newly_registered)['balance']) - wallet == Decimal('4.13')
            after = statistic()
            for period in metrics:
                expected = Decimal('4.13') if period in ('today', 'this_month') else Decimal(0)
                assert monetary(after, period) - monetary(baseline, period) == expected
        visit(None, '/admin/main', '管理概览')
        c.click('刷新数据')
        for period, label in metrics.items():
            assert page_value(label) == f'¥{monetary(after, period):.2f}'
        assert page_value('用户总数') == str(after['total_users'])
        for period, label in (('today', '今日汇总流量'), ('yesterday', '昨日汇总流量')):
            assert page_value(label) == bytes_label(after[f'total_traffic_{period}'])
        c.check(True, '10-01 数据库构造日/月边界及排除项，新注册和真实受控充值 4.13；四个收入窗口、用户数和日流量与界面核对')
    finally:
        request('/admin/kv/payment_info', 'PUT', original)


def search_and_group_scope():
    name = prefix + '-tcp'
    for filters in ({'name': name}, {'gid_in': groups['entry']['id']}, {'gid_out': groups['exit']['id']}):
        visit(None, '/admin/users', '用户管理')
        c.click('搜索用户规则')
        dialog(filters, '搜索')
        c.text(name, 'section[aria-label="用户规则搜索结果"]')
        c.click('清除搜索结果')
        assert not c.elements('section[aria-label="用户规则搜索结果"]')
    c.click('搜索用户规则')
    dialog({'name': prefix + '-missing'}, '搜索')
    c.text('暂无记录', 'section[aria-label="用户规则搜索结果"]')
    c.check(True, '跨用户搜索独立名称入口出口、无结果及清除')

    group_id = 99000 + owner['id']
    user_group('restricted', group_id)
    assert find_item('/admin/usergroup', prefix + '-restricted')['id'] == group_id
    user_group('duplicate', group_id, duplicate=True)
    assert all(item['name'] != prefix + '-duplicate' for item in data('/admin/usergroup'))
    request(f'/admin/devicegroup/{groups["next-entry"]["id"]}', 'POST', {'enable_for_gid': str(group_id)})
    for permitted in (False, True):
        if permitted:
            request(f'/admin/user/{owner["id"]}', 'POST', {'group_id': group_id})
        visit(owner, '/forward_rules', '转发规则')
        c.click('新建规则', '.page-actions')
        select = c.elements('dialog[open] select')[0]
        names = [option.text for option in select.find_elements(By.TAG_NAME, 'option')]
        assert (groups['next-entry']['name'] in names) == permitted, names
        a.cancel()
    c.check(True, '用户组指定 ID、拒绝重复以及规则入口随用户组联动')


def authorized_forwarding():
    entitled = data('/admin/usergroup','PUT',{'name':prefix+'-entitled'})
    restricted = data('/admin/usergroup','PUT',{'name':prefix+'-restricted'})
    buyer = actor('authorized-forward')
    denied = actor('unauthorized-forward')
    for person, group_id in ((buyer,entitled['id']), (denied,restricted['id'])):
        request(f'/admin/user/{person["id"]}','POST',{'group_id':group_id,'max_rules':8,'traffic_enable':4*1024**2})
    product = data('/admin/shop/plan','PUT',{'name':prefix+'-authorized-plan','group_id':entitled['id'],
        'price':'1.00','type':'PlanType_Month','multiple':1,'max_rules':10,'traffic':1024**3})
    request('/admin/shop/order/accounting','POST',adjustment_form(buyer,'2.00',prefix+'-credit'))
    purchase(buyer,product)
    assert profile(buyer)['plan_id'] == product['id'] and profile(buyer)['group_id'] == entitled['id']
    with socket.socket() as reservation:
        reservation.bind(('',0))
        link_port = reservation.getsockname()[1]
    with socket.socket() as reservation:
        reservation.bind(('',0))
        exposed = reservation.getsockname()[1]
    inbound = group('authorized-in','DeviceGroupType_Inbound',port_range=str(exposed),config={'direct_policy':1})
    outlet = group('authorized-out','DeviceGroupType_OutboundBySite',enable_for_gid=str(entitled['id']),
                   connect_host=f'{cfg["runner_ip"]}:{link_port}',config={'protocol':'quic'})
    name = prefix+'-authorized-rule'

    def denied_write(user):
        fill_new_rule(user,prefix+'-forbidden',inbound['id'],None,'all',[cfg['target']],exposed)
        selector = driver.find_element(By.CSS_SELECTOR,'dialog[open] select[aria-label="出口设备组"]')
        assert all(option.get_attribute('value') != str(outlet['id']) for option in Select(selector).options)
        a.cancel()
        result = request('/user/forward','PUT',{'name':prefix+'-forbidden','device_group_in':inbound['id'],
            'device_group_out':outlet['id'],'listen_port':exposed,'protocol':'all','dest':[cfg['target']]},user['token'],False)
        assert result['code'] != 0 and all(row['name'] != prefix+'-forbidden' for row in rule_list(user))

    def actual(network):
        payload = b'accept-scope-' + os.urandom(5).hex().encode() + b'\n'
        kind = socket.SOCK_STREAM if network == 'tcp' else socket.SOCK_DGRAM
        try:
            with socket.socket(socket.AF_INET,kind) as connection:
                connection.settimeout(.7)
                connection.connect((cfg['runner_ip'],exposed))
                connection.sendall(payload)
                return connection.recv(200) == payload
        except OSError:
            return False

    def forwarding(expected):
        c.wait(lambda: all(actual(network) is expected for network in ('tcp','udp')),timeout=30)

    with run_node(inbound), run_node(outlet,link_port):
        denied_write(denied)
        rule = click_named_rule(buyer,name,inbound['id'],outlet['id'],'all',[cfg['target']],exposed)
        assert rule['uid'] == buyer['id'] and rule['device_group_in'] == inbound['id']
        forwarding(True)
        synced = c.wait(lambda: status(inbound['id'])['servers'][0].get('last_sync'),timeout=25)
        c.check(True,f'套餐 #{product["id"]} UID #{buyer["id"]} 规则 #{rule["id"]} 入口/出口 #{inbound["id"]}/#{outlet["id"]}，同步 {synced}，实测 TCP/UDP；另一账号前后端拒绝')
        visit(None,'/admin/users','用户管理')
        c.row_action(buyer['name'],'编辑')
        dialog({'group_id':restricted['id']},'保存')
        assert profile(buyer)['group_id'] == restricted['id']
        denied_write(buyer)
        try:
            forwarding(False)
            unpermitted = ()
        except TimeoutException:
            unpermitted = tuple(network.upper() for network in ('tcp','udp') if actual(network))
            if not unpermitted:
                raise
        visit(None,'/admin/users','用户管理')
        c.row_action(buyer['name'],'编辑')
        dialog({'group_id':entitled['id']},'保存')
        forwarding(True)
        visit(buyer,'/forward_rules','转发规则')
        c.row_action(name,'编辑规则')
        Select(driver.find_element(By.CSS_SELECTOR,'dialog[open] select[aria-label="出口设备组"]')).select_by_value('0')
        dialog(label='保存修改')
        assert next(row for row in rule_list(buyer) if row['id']==rule['id'])['device_group_out'] == 0
        forwarding(True)
        c.check(True,'管理员恢复授权真实回读，改为直连后双协议仍通过')
        assert not unpermitted, f'移到无出口授权的用户组且新规则被拒 30 秒后，原规则仍转发 {"/".join(unpermitted)}'


def rule_path_policy_matrix():
    entry = groups['next-entry']
    outlet, outsider = groups['exit'], groups['other-exit']
    tunnel = fixtures_tunnel(owner, 'scoped-single-tunnel')
    route = f'/admin/devicegroup/{entry["id"]}'

    def configure(policy, **fields):
        request(route, 'POST', {**fields, 'config': json.dumps({'direct_policy': policy})})
        saved = find_item('/admin/devicegroup', entry['name'])
        assert json.loads(saved['config'])['direct_policy'] == policy
        assert all(saved.get(key, '') == value for key, value in fields.items())

    def open_rule(name, port):
        fill_new_rule(owner, prefix + '-' + name, entry['id'], None, 'tcp', [cfg['target']], port)
        field = driver.find_element(By.CSS_SELECTOR, 'dialog[open] select[aria-label="出口设备组"]')
        return field, Select(field), {option.get_attribute('value') for option in Select(field).options}

    def reject_path(out_id, reason):
        before = rule_list(owner)
        reply = request('/user/forward', 'PUT', {
            'name': prefix + '-expected-denied', 'device_group_in': entry['id'],
            'device_group_out': out_id, 'protocol': 'tcp', 'dest': [cfg['target']], 'listen_port': 19438,
        }, token=owner['token'], success=False)
        assert reply['code'] != 0 and reason in reply['msg'], reply.get('msg')
        assert rule_list(owner) == before

    configure(0)
    _, choices, offered = open_rule('mandatory-outlet', 19430)
    assert '0' not in offered and str(outlet['id']) in offered
    choices.select_by_value(str(outlet['id']))
    c.confirm('创建规则')
    reject_path(0, '禁止直接转发')

    configure(1)
    _, choices, offered = open_rule('optional-outlet', 19431)
    assert {'0', str(outlet['id'])}.issubset(offered)
    choices.select_by_value('0')
    c.confirm('创建规则')

    configure(2)
    field, choices, offered = open_rule('forced-direct', 19432)
    assert not field.is_enabled() and choices.first_selected_option.get_attribute('value') == '0'
    assert str(outlet['id']) not in offered
    c.confirm('创建规则')
    reject_path(outlet['id'], '强制直接转发')

    configure(1, allowed_out='禁止单端')
    _, _, offered = open_rule('deny-single', 19433)
    assert str(tunnel['id']) not in offered and str(outlet['id']) in offered
    a.cancel()
    reject_path(tunnel['id'], '禁止连接单端')

    configure(1, allowed_out=str(outlet['id']))
    _, _, offered = open_rule('restricted-outlet', 19433)
    assert str(outlet['id']) in offered and str(outsider['id']) not in offered
    a.cancel()
    reject_path(outsider['id'], '不在允许列表中')

    configure(1, allowed_out='')
    request(f'/admin/devicegroup/{outsider["id"]}', 'POST', {'allowed_in': str(groups['entry']['id'])})
    _, _, offered = open_rule('restricted-entry', 19433)
    assert str(outlet['id']) in offered and str(outsider['id']) not in offered
    a.cancel()
    reject_path(outsider['id'], '无权使用该出口')
    assert {row['listen_port']: row['device_group_out'] for row in rule_list(owner)} == {
        19430: outlet['id'], 19431: 0, 19432: 0,
    }
    c.check(True, '02-10 三种直出策略、禁止单端、入口出口双向白名单的选项与真实 API 一致')


def enforce_edited_user_limits():
    account = actor('live-account-limits')
    path = f'/admin/user/{account["id"]}'
    request(path,'POST',{'max_rules':1,'traffic_enable':4*1024**2})
    with socket.socket() as socket_reservation:
        socket_reservation.bind(('',0))
        port = socket_reservation.getsockname()[1]
    entry = group('live-limits-entry','DeviceGroupType_Inbound',port_range=f'{port}-{port+2}',config={'direct_policy':1})
    address = (cfg['runner_ip'],port)

    def application_connection(source):
        return socket.create_connection(address,timeout=1.3,source_address=(source,0))

    def roundtrip(conn,data,timeout=12):
        conn.settimeout(timeout)
        conn.sendall(data)
        received = bytearray()
        while len(received) < len(data):
            response = conn.recv(len(data)-len(received))
            if not response:
                return False
            received.extend(response)
        return received == data

    def echo_from(source='127.0.0.1'):
        try:
            with application_connection(source) as stream:
                return roundtrip(stream,b'quota-probe',.7)
        except OSError:
            return False

    def connections_match(another_source,expected):
        try:
            with application_connection('127.0.0.1') as first:
                if not roundtrip(first,b'hold-open',.7):
                    return False
                return echo_from(another_source) is expected
        except OSError:
            return False

    def modify(values):
        visit(None,'/admin/users','用户管理')
        c.row_action(account['name'],'编辑')
        dialog(values,'保存')
        current = profile(account)
        assert all(current[key] == value for key,value in values.items())

    with run_node(entry):
        original = click_named_rule(account,prefix+'-parent-limit',entry['id'],0,'tcp',[cfg['target']],port)
        c.wait(echo_from,timeout=25)
        another = {'name':prefix+'-second-rule','device_group_in':entry['id'],'device_group_out':0,
                   'protocol':'tcp','listen_port':port+1,'dest':[cfg['target']]}
        denied = request('/user/forward','PUT',another,account['token'],False)
        assert denied['code'] != 0 and {row['id'] for row in rule_list(account)} == {original['id']}
        modify({'max_rules':2})
        second = data('/user/forward','PUT',another,account['token'])
        assert {row['id'] for row in rule_list(account)} == {original['id'],second['id']}

        c.wait(lambda: connections_match('127.0.0.1',True) and connections_match('127.0.0.2',True),timeout=24)
        modify({'connection_limit':1})
        c.wait(lambda: connections_match('127.0.0.1',False),timeout=24)
        modify({'connection_limit':0,'ip_limit':1})
        c.wait(lambda: connections_match('127.0.0.1',True) and connections_match('127.0.0.2',False),timeout=24)
        modify({'ip_limit':0})
        c.wait(lambda: connections_match('127.0.0.2',True),timeout=24)

        def elapsed():
            with application_connection('127.0.0.1') as connection:
                start = time.monotonic()
                assert roundtrip(connection,os.urandom(64*1024))
                return time.monotonic()-start
        unrestricted = elapsed()
        modify({'speed_limit':32768})
        limited = c.wait(lambda: sample if (sample := elapsed()) > max(1.2,unrestricted*4) else None,timeout=25)
        modify({'speed_limit':0})
        c.wait(lambda: elapsed() < limited/2,timeout=25)
        modify({'expire':int(time.time())-2})
        c.wait(lambda: not echo_from(),timeout=25)
        modify({'expire':0})
        c.wait(echo_from,timeout=25)
        c.check(True,f'M11-02 UID #{account["id"]} 实测规则上限、连接数、两个源 IP、限速（64 KiB 回显 {unrestricted:.2f}/{limited:.2f} 秒）和到期后的连接阻断及恢复')


def managed_rule_dataplane():
    account, other = actor('managed-account'), actor('managed-control')
    for person in (account,other):
        request(f'/admin/user/{person["id"]}','POST',{'max_rules':5,'traffic_enable':8*1024**2})
    with socket.socket() as reservation:
        reservation.bind(('',0))
        port = reservation.getsockname()[1]
    entry = group('managed-entry','DeviceGroupType_Inbound',port_range=str(port),config={'direct_policy':1})
    name = prefix+'-owned-rule'
    route = f'/admin/users/{account["id"]}/rules'
    context = (c.rule_port,cfg.get('echo_ingress_host'),cfg.get('echo_reply_prefix'))
    c.rule_port = port
    cfg.update(echo_ingress_host=cfg['runner_ip'],echo_reply_prefix='')
    try:
        with run_node(entry):
            visit(None,'/admin/users','用户管理')
            c.row(account['name']).find_element(By.LINK_TEXT,'代管规则').click()
            c.text('代管规则','h1')
            c.click('新建规则','.page-actions')
            c.field('name',name)
            c.select('dialog[open] select:not([name]):nth-of-type(1)',entry['id'])
            c.select('dialog[open] select[aria-label="出口设备组"]',0)
            c.field('port',port)
            c.field('protocol','all')
            c.field('targets',cfg['target'])
            c.confirm('创建规则')
            record, = rule_list(account)
            assert record['uid'] == account['id'] and not rule_list(other)
            c.verify_echo(True,'代管创建')
            c.row_action(name,'编辑规则')
            next_name = name+'-edited'
            dialog({'name':next_name},'保存修改')
            saved, = rule_list(account)
            assert saved['id'] == record['id'] and saved['name'] == next_name and saved['uid'] == account['id']
            c.verify_echo(True,'代管编辑')
            c.row_action(next_name,'暂停规则')
            c.wait(lambda: rule_list(account)[0]['paused'])
            c.verify_echo(False,'代管暂停')
            c.row_action(next_name,'恢复规则')
            c.verify_echo(True,'代管恢复')
            for ordinary in (account,other):
                visit(ordinary,route,'访问受限')
                response = request(f'/admin/user/{account["id"]}/forward',token=ordinary['token'],success=False)
                assert response['code'] in (401,403)
            visit(account,'/forward_rules','转发规则')
            c.row(next_name)
            visit(None,route,'代管规则')
            c.row_action(next_name,'删除规则')
            a.cancel()
            assert rule_list(account)[0]['id'] == record['id']
            status_path = f'/admin/devicegroup/{entry["id"]}/rule_status'
            before = data(status_path)['applied_version']
            c.row_action(next_name,'删除规则')
            dialog(label='确认删除')
            assert not rule_list(account) and not rule_list(other)
            def applied():
                current = data(status_path)
                if current['applied_version'] > before and not current.get('results'):
                    return current
                return None
            try:
                empty = c.wait(applied,timeout=30)
            except TimeoutException:
                current = data(status_path)
                raise AssertionError(f'已删除规则，但节点未确认空计划：phase={current.get("plan_phase")}, '
                                     f'error={current.get("plan_error")}, desired={current["desired_version"]}, '
                                     f'applied={current["applied_version"]}') from None
            c.verify_echo(False,'代管删除')
            c.check(True,f'代管删除后真实入口确认空计划 {empty["applied_version"]}')
        c.check(True,f'A-03 在 Linux 对 UID #{account["id"]} 的同一规则 #{record["id"]} 验证权限、创建、编辑、暂停、恢复和删除')
    finally:
        c.rule_port = context[0]
        for key,value in zip(('echo_ingress_host','echo_reply_prefix'),context[1:]):
            if value is None:
                cfg.pop(key,None)
            else:
                cfg[key] = value


def cleanup_candidates():
    def preview_and_delete(label, candidate, protected, read_ids):
        name = candidate.get('username', candidate.get('name'))
        visit(None, '/admin/users', '用户管理')
        assert candidate['id'] in read_ids() and protected['id'] not in read_ids()
        c.click('查看无效' + label)
        dialog()
        c.text(name, '.section-stack')
        c.click('清理无效' + label)
        c.click('预览', 'dialog[open]')
        c.text(name, 'dialog[open]')
        a.cancel()
        assert candidate['id'] in read_ids()
        c.click('清理无效' + label)
        c.click('预览', 'dialog[open]')
        c.text(name, 'dialog[open]')
        dialog()
        assert candidate['id'] not in read_ids()

    victim = actor('cleanup-user')
    request(f'/admin/user/{victim["id"]}', 'POST', {'max_rules': 2, 'traffic_enable': 1024**2})
    tunnel = fixtures_tunnel(victim, 'cleanup-private')
    link = groups['next-entry']
    payload = {'device_group_in': link['id'], 'device_group_out': 0, 'protocol': 'tcp', 'dest': [cfg['target']]}
    request('/admin/user/%d/forward' % victim['id'], 'POST',
         {**payload, 'name': prefix + '-victim-rule', 'listen_port': 19434})
    assert any(rule['name'] == prefix + '-victim-rule' for rule in rule_list(victim))
    request(f'/admin/user/{victim["id"]}', 'POST', {'group_id': 0})
    read_users = lambda: {row['id'] for row in data('/admin/user/delete_unused') or []}
    # The endpoint acts on the whole snapshot. Require our isolated fixture to be its only candidate.
    assert read_users() == {victim['id']}
    preview_and_delete('用户', {'id': victim['id'], 'username': prefix + '-cleanup-user'}, owner, read_users)
    assert request('/user/info', token=victim['token'], success=False)['code'] != 0
    assert request('/auth/login', 'POST', {'username': prefix + '-cleanup-user', 'password': cfg['password']}, token='', success=False)['code'] != 0
    assert all(row['id'] != tunnel['id'] for row in data('/admin/devicegroup?uid=' + str(victim['id'])))
    assert not data('/user/forward/search_rules', 'POST', {'name': prefix + '-victim-rule'})
    assert profile(owner)['id'] == owner['id']
    assert any(user['id'] == 1 for user in data('/admin/user?uid=1'))
    assert not read_users()
    c.click('清理无效用户')
    c.click('预览', 'dialog[open]')
    c.text('没有待清理的用户', 'dialog[open] [role=alert]')
    a.cancel()
    assert not read_users()
    c.check(True, '11-06 核对非空候选预览、取消、级联删除、正常账号与默认管理员保留及随后空候选反馈')

    old_entry = group('removed-entry', 'DeviceGroupType_Inbound', port_range='19440-19449', config={'direct_policy': 1})
    for suffix, fields in (
            ('cleanup-valid', {'listen_port': 19435}),
            ('cleanup-orphan', {'device_group_in': old_entry['id'], 'listen_port': 19440})):
        data('/user/forward', 'POST', {**payload, **fields, 'name': prefix + '-' + suffix}, token=owner['token'])
    rules = {row['name']: row for row in rule_list(owner)}
    orphan, valid = (rules[prefix + '-' + suffix] for suffix in ('cleanup-orphan', 'cleanup-valid'))
    visit(None, '/admin/device_group', '设备组管理')
    c.row_action(old_entry['name'], '删除')
    dialog()
    read_rules = lambda: {row['id'] for row in data('/admin/user/delete_unused_rules') or []}
    assert read_rules() == {orphan['id']}
    preview_and_delete('规则', orphan, valid, read_rules)
    remaining = {row['id']: row for row in rule_list(owner)}
    assert orphan['id'] not in remaining and remaining[valid['id']]['device_group_out'] == 0
    request('/user/forward/' + str(valid['id']), 'DELETE', token=owner['token'])
    c.check(True, '删除设备产生孤立规则，预览及取消保留记录，确认清理只移除孤立规则并保留合法直连')


def admin_delete_users_runtime():
    victims = [actor('delete-victim-' + str(index)) for index in range(3)]
    entry = groups['next-entry']
    admin = profile({'token': cfg['admin']})
    assert admin['id'] == 1 and admin['admin']
    def display_admin():
        visit(None, '/admin/users', '用户管理')
        c.field('id', 1, '.list-query-search')
        c.click('搜索', '.list-query-search')
        c.row(admin['username'])
    display_admin()
    c.row_action(admin['username'], '删除')
    dialog()
    c.text('没有可删除用户', '[role=status]')
    assert profile({'token': cfg['admin']})['id'] == 1
    with run_node(entry):
        for index, person in enumerate(victims):
            request(f'/admin/user/{person["id"]}', 'POST', {'max_rules': 2, 'traffic_enable': 1024**2})
            port = 19432 + index
            click_named_rule(person, person['name'] + '-rule', entry['id'], 0, 'all', [cfg['target']], port)
            c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=25)
        visit(None, '/admin/users', '用户管理')
        c.field('username', prefix + '-delete-victim-', '.list-query-search')
        c.click('搜索', '.list-query-search')
        c.row_action(victims[0]['name'], '删除')
        a.cancel()
        assert profile(victims[0])['id'] == victims[0]['id'] and probe_rule_socket(19432, 'tcp')
        c.row_action(victims[0]['name'], '删除')
        dialog()
        for person in victims[1:]:
            c.row(person['name']).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
        c.click('删除选中')
        a.cancel()
        assert all(profile(person)['id'] == person['id'] for person in victims[1:])
        c.click('删除选中')
        dialog()
        for index, person in enumerate(victims):
            port = 19432 + index
            assert request('/user/info', token=person['token'], success=False)['code'] == 401
            assert request('/auth/login', 'POST', {'username': person['name'], 'password': cfg['password']},
                           token='', success=False)['code'] != 0
            c.wait(lambda: not probe_rule_socket(port, 'tcp') and not probe_rule_socket(port, 'udp'), timeout=25)
        assert not data('/admin/user/0/forward/search_rules', 'POST', {'name': prefix + '-delete-victim-'})
        assert profile({'token': cfg['admin']})['id'] == 1 and profile(other)['id'] == other['id']
        c.check(True, '11-02 实际验证默认管理员保护，单删、批删取消与确认，三用户会话与登录失效，真实 Node 的对应 TCP/UDP 停止')


def admin_delete_binding_runtime():
    person = actor('delete-pending-binding')
    original = kv('telegram-bot-config')
    try:
        configure_bot()
        visit(person, '/userinfo', '个人资料')
        c.click('绑定 Telegram')
        dialog()
        c.wait(lambda: any(field.get_attribute('value').startswith('/bind ')
                           for field in c.elements('main input[readonly]')))
        assert fixture_read('binding_exists', {'uid': person['id']}) == {'exists': True}
        visit(None, '/admin/users', '用户管理')
        c.field('id', person['id'], '.list-query-search')
        c.click('搜索', '.list-query-search')
        c.row_action(person['name'], '删除')
        a.cancel()
        assert fixture_read('binding_exists', {'uid': person['id']}) == {'exists': True}
        c.row_action(person['name'], '删除')
        dialog()
        assert fixture_read('binding_exists', {'uid': person['id']}) == {'exists': False}
        assert request('/user/info', token=person['token'], success=False)['code'] == 401
        c.check(True, '11-02 浏览器签发真实一次性绑定指令，取消删除保留，确认删除后 SQLite 对应记录消失且会话失效')
    finally:
        request('/admin/kv/telegram-bot-config', 'PUT', original)


def orphaned_rule_kinds():
    path = '/admin/user/delete_unused_rules'
    assert not data(path), '请使用无其它清理候选的验收库'
    scope = groups['next-entry']
    dangling_entry = group('removed-rule-in', 'DeviceGroupType_Inbound', port_range='19434-19439', config={'direct_policy': 1})
    dangling_outlet = group('removed-rule-out', 'DeviceGroupType_OutboundBySite')
    with socket.socket() as reservation:
        reservation.bind(('', 0))
        tunnel_port = reservation.getsockname()[1]
    relay = group('still-valid-relay', 'DeviceGroupType_OutboundBySite',
                  connect_host=f'{cfg["runner_ip"]}:{tunnel_port}', config={'protocol': 'quic'})
    with run_node(scope), run_node(relay, tunnel_port):
        records = []
        specifications = ((scope, 0), (scope, relay['id']), (scope, 0), (scope, dangling_outlet['id']), (dangling_entry, 0))
        for index, (entry, out_id) in enumerate(specifications):
            records.append(click_named_rule(owner, f'{prefix}-orphan-kind-{index}', entry['id'], out_id, 'all',
                                            [cfg['target']], 19430 + index))
        for port in (19430, 19431, 19432):
            c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=25)
        for group_record in (dangling_entry, dangling_outlet):
            visit(None, '/admin/device_group', '设备组管理')
            c.row_action(group_record['name'], '删除')
            dialog()
        endpoint = cfg['history_url'].rsplit('/', 1)[0] + '/orphaned_user_rule'
        fixture = urllib.request.Request(endpoint, data=json.dumps({'id': records[2]['id']}).encode(), headers={
            'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key'],
        })
        with urllib.request.urlopen(fixture, timeout=10) as response:
            assert response.status == 200
        expected = {record['id'] for record in records[2:]}
        read_ids = lambda: {row['id'] for row in data(path) or []}
        assert read_ids() == expected
        visit(None, '/admin/users', '用户管理')
        for cancel in (True, False):
            c.click('清理无效规则')
            c.click('预览', 'dialog[open]')
            for record in records[2:]:
                c.text(record['name'], 'dialog[open]')
            if cancel:
                a.cancel()
                assert read_ids() == expected
            else:
                dialog()
        assert not read_ids()
        assert {row['id'] for row in rule_list(owner)} == {record['id'] for record in records[:2]}
        for port in range(19430, 19435):
            should_reply = port in (19430, 19431)
            c.wait(lambda: all(probe_rule_socket(port, protocol) is should_reply for protocol in ('tcp', 'udp')), timeout=25)
        c.check(True, '11-07 真实预览三类孤立引用，只清理三条，旧监听关闭，合法直连与中转实际仍双向回显')


def create_plan(suffix, kind, traffic=1024**2):
    visit(None, '/admin/plans', '套餐管理')
    c.click('新建')
    name = prefix + '-' + suffix
    traffic_gb = traffic / 1024**3
    traffic_input = int(traffic_gb) if float(traffic_gb).is_integer() else round(traffic_gb, 10)
    fields = {'name': name, 'price': '2.00', 'type': kind, 'group_id': 1, 'traffic': traffic_input,
              'max_rules': 20, 'speed_limit': 2000, 'ip_limit': 2, 'connection_limit': 3}
    if kind in ('PlanType_Month', 'PlanType_Day'):
        fields['multiple'] = 1
    dialog(fields, '保存')
    record = find_item('/admin/shop/plan', name)
    assert record['type'] == kind and record['traffic'] == traffic and record['max_rules'] == 20
    return record


def open_purchase(person, plan):
    visit(person, '/shop', '套餐商城')
    card = c.wait(lambda: next((item for item in c.elements('section.panel-block')
                               if item.find_element(By.TAG_NAME, 'h2').text == plan['name']), None))
    card.find_element(By.TAG_NAME, 'button').click()


def purchase(person, plan):
    open_purchase(person, plan)
    c.confirm()


def subscriptions():
    restricted_id = find_item('/admin/usergroup', prefix + '-restricted')['id']
    cases = [('monthly', 'PlanType_Month'), ('daily', 'PlanType_Day'),
             ('traffic', 'PlanType_TrafficPack'), ('stacked', 'PlanType_TrafficPack_CanStacked')]
    for name, kind in cases:
        plans[name] = create_plan(name, kind)
    c.check(True, '套餐管理四种类型逐项从表单创建并核对后端')
    before = profile(owner)
    for name in ('daily', 'traffic', 'stacked'):
        plan = plans[name]
        start = int(time.time())
        purchase(owner, plan)
        after = profile(owner)
        assert after['plan_id'] == plan['id'] and round(float(before['balance']) - float(after['balance']), 2) == 2
        if name == 'daily':
            assert abs(after['expire'] - max(start, before['expire']) - 86400) <= 15
        else:
            assert after['expire'] == 0
        assert after['traffic_enable'] == plan['traffic'] + (before['traffic_enable'] if name == 'stacked' else 0)
        before = after
    c.check(True, '商城按日、普通流量包和可叠加流量包购买到账与额度')

    plan = plans['stacked']
    visit(None, '/admin/plans', '套餐管理')
    c.row_action(plan['name'], '编辑')
    dialog({'traffic': 3, 'group_id': restricted_id, 'max_rules': 37,
            'speed_limit': 3000, 'ip_limit': 4, 'connection_limit': 6}, '保存')
    options = [('update_traffic', {'traffic_enable': 3 * 1024**3}), ('update_group', {'group_id': restricted_id}),
               ('update_max_rules', {'max_rules': 37}),
               ('update_limits', {'speed_limit': 3000, 'ip_limit': 4, 'connection_limit': 6})]
    keys = set().union(*(set(changes) for _, changes in options))
    for option, changes in options:
        prior = profile(owner)
        c.row_action(plan['name'], '同步订阅')
        dialog({option: True})
        actual = profile(owner)
        assert {key: actual[key] for key in keys} == {key: changes.get(key, prior[key]) for key in keys}
    c.check(True, '四个同步订阅选项分别验证仅更新所选权益')


def subscription_sync_runtime():
    allowed = data('/admin/usergroup', 'PUT', {'name': prefix + '-plan-allowed'})
    restricted = data('/admin/usergroup', 'PUT', {'name': prefix + '-plan-restricted'})
    fields = {'type': 'PlanType_Month', 'price': '2.00', 'multiple': 1, 'traffic': 8*1024**2,
              'max_rules': 4, 'group_id': allowed['id']}
    main_plan = data('/admin/shop/plan', 'PUT', {**fields, 'name': prefix + '-sync-main'})
    other_plan = data('/admin/shop/plan', 'PUT', {**fields, 'name': prefix + '-sync-return'})
    request('/admin/shop/order/accounting', 'POST', adjustment_form(other, '5.00', prefix + '-sync-wallet'))
    for person in (owner, other):
        purchase(person, main_plan)
    witness = profile(inviter)
    port = 19431
    entry = group('sync-runtime-in', 'DeviceGroupType_Inbound', port_range='19431-19433',
                  config={'direct_policy': 1}, enable_for_gid=str(allowed['id']))
    people = (owner, other)
    def profile_snapshot(person):
        profile_fields = ('group_id', 'plan_id', 'traffic_enable', 'max_rules', 'traffic_used', 'speed_limit',
                          'ip_limit', 'connection_limit', 'balance', 'expire')
        current = profile(person)
        return ({key: current[key] for key in profile_fields}, order_list(person))
    def connectivity(expected):
        c.wait(lambda: all(probe_rule_socket(port, proto) is expected for proto in ('tcp', 'udp')), timeout=27)
    def bulk(values, cancel=False):
        visit(None, '/admin/plans', '套餐管理')
        c.row_action(main_plan['name'], '同步订阅')
        for key, value in values.items():
            c.field(key, value)
        if cancel:
            a.cancel()
        else:
            dialog()
    def individual(product, values):
        visit(None, '/admin/users', '用户管理')
        c.row_action(owner['name'], '编辑用户套餐')
        dialog({'plan_id': product['id'], **values})
    name = prefix + '-restricted-plan-scope'
    with run_node(entry):
        click_named_rule(owner, name, entry['id'], 0, 'all', [cfg['target']], port)
        connectivity(True)
        time.sleep(12)
        for person in people:
            request(f'/admin/user/{person["id"]}', 'POST', {'traffic_used': 2*1024**2})
        opening = [profile_snapshot(person) for person in people]
        request(f'/admin/shop/plan/{main_plan["id"]}', 'POST', {
            'group_id': restricted['id'], 'traffic': 1024**2, 'max_rules': 1,
            'speed_limit': 32768, 'connection_limit': 1, 'ip_limit': 1,
        })
        flags = ('update_traffic', 'update_group', 'update_max_rules', 'update_limits')
        bulk(dict.fromkeys(flags, True), cancel=True)
        assert [profile_snapshot(person) for person in people] == opening
        bulk({'update_traffic': True})
        connectivity(False)
        for person in people:
            current = profile(person)
            assert current['traffic_enable'] == 1024**2 and current['traffic_used'] >= 2*1024**2
            assert current['group_id'] == allowed['id']
        individual(main_plan, {'sync_traffic': True})
        assert profile(owner)['traffic_used'] == 0 and profile(other)['traffic_used'] >= 2*1024**2
        connectivity(True)
        c.check(True, '管理员套餐单选推送保留已有流量并触发真实配额停转，单人同步清零后仅目标复通')
        bulk({key: True for key in flags if key != 'update_traffic'})
        for person in people:
            updated = profile(person)
            for key, value in {'group_id': restricted['id'], 'max_rules': 1,
                               'speed_limit': 32768, 'connection_limit': 1, 'ip_limit': 1}.items():
                assert updated[key] == value
        connectivity(False)
        individual(other_plan, {'sync_group': True})
        assert profile(owner)['plan_id'] == other_plan['id'] and profile(owner)['group_id'] == allowed['id']
        assert profile(other)['group_id'] == restricted['id']
        c.wait(lambda: probe_rule_socket(port, 'tcp'), timeout=27)
        fill_new_rule(owner, prefix + '-extra-rule-denied', entry['id'], 0, 'tcp', [cfg['target']], port + 1)
        rejects(label='创建规则')
        assert len(rule_list(owner)) == 1
        raw = b'subscription-limit' * 3800
        with socket.create_connection((cfg['runner_ip'], port), timeout=8) as holder:
            started = time.monotonic()
            holder.sendall(raw)
            received = bytearray()
            while len(received) < len(raw):
                piece = holder.recv(len(raw) - len(received))
                assert piece
                received.extend(piece)
            limited = time.monotonic() - started
            assert received == raw and limited >= 1.35
            assert not probe_rule_socket(port, 'tcp')
        assert profile(inviter) == witness
        for person, (prior, orders) in zip(people, opening, strict=True):
            assert profile(person)['balance'] == prior['balance'] and order_list(person) == orders
        c.check(True, f'11-03、M11-04、14-03、M14-04 单人和多选订阅推送真实 TCP/UDP、既有规则、授权回收恢复、规则上限、并发和限速 {limited:.2f} 秒，未持有者、余额及账本保持')


def traffic_lifecycle():
    buyer = actor('traffic-lifecycle')
    plan = data('/admin/shop/plan', 'PUT', {'name': buyer['name'] + '-plan', 'type': 'PlanType_Month', 'price': 2,
                                           'group_id': 1, 'multiple': 1, 'traffic': 3 * 1024**3, 'max_rules': 8})
    request('/admin/shop/order/accounting', 'POST', {'uid': buyer['id'], 'amount': '20.00', 'message': prefix + '-traffic-fixture'})
    with socket.socket() as listener:
        listener.bind(('', 0))
        port = listener.getsockname()[1]
    ingress = group('quota-entry', 'DeviceGroupType_Inbound', port_range=str(port), config={'direct_policy': 1})
    saved_context = (c.PREFIX, c.uid, c.token, c.rule_id, c.rule_port)
    overrides = {'plan': plan['id'], 'ingress': ingress['id'], 'egress': 0, 'echo_ingress_host': cfg['runner_ip'],
                 'echo_reply_prefix': '', 'quota_port': port}
    previous = {key: cfg[key] for key in overrides if key in cfg}
    cfg.update(overrides)
    try:
        c.PREFIX, c.uid, c.token = buyer['name'], buyer['id'], buyer['token']
        with run_node(ingress):
            visit(buyer, '/', '概览')
            c.traffic_quota()
    finally:
        c.PREFIX, c.uid, c.token, c.rule_id, c.rule_port = saved_context
        for key in overrides.keys() - previous.keys():
            del cfg[key]
        cfg.update(previous)


def live_fractional_traffic(in_ratio='0.125', out_ratio='0.25', *, suffix='fractional', dashboard=False):
    person = actor(suffix+'-meter')
    request(f'/admin/user/{person["id"]}', 'POST', {'max_rules': 4, 'traffic_enable': 1024**2})
    if dashboard:
        plan_name = prefix+'-overview-plan'
        product = data('/admin/shop/plan','PUT',{'name':plan_name,'price':'1.00','group_id':1,
            'type':'PlanType_Month','multiple':1,'traffic':1024**2,'max_rules':4})
        request('/admin/shop/order/accounting','POST',adjustment_form(person,'5.00',prefix+'-overview-opening'))
        purchase(person,product)
    with socket.socket() as reservation:
        reservation.bind(('', 0))
        outgoing_port = reservation.getsockname()[1]
    with socket.socket() as reservation:
        reservation.bind(('', 0))
        listening_port = reservation.getsockname()[1]
    ingress = group(suffix+'-entry','DeviceGroupType_Inbound',port_range=str(listening_port),
                    config={'direct_policy':1})
    egress = group(suffix+'-exit','DeviceGroupType_OutboundBySite',connect_host=f'{cfg["runner_ip"]}:{outgoing_port}',
                   config={'protocol':'quic'})
    ingress = edit_device(ingress, {'ratio':in_ratio})
    egress = edit_device(egress, {'ratio':out_ratio})
    assert Decimal(str(ingress['ratio'])) == Decimal(in_ratio)
    assert Decimal(str(egress['ratio'])) == Decimal(out_ratio)
    expected_charge = lambda raw: int(raw * (Decimal(in_ratio) + Decimal(out_ratio)))

    with run_node(ingress), run_node(egress, outgoing_port):
        rule = click_named_rule(person, prefix+'-'+suffix+'-rule', ingress['id'], egress['id'],
                                'all', [cfg['target']], listening_port)

        def current():
            return next(row for row in rule_list(person) if row['id'] == rule['id'])

        def transfer(kind, payload):
            with socket.socket(socket.AF_INET, kind) as connection:
                connection.settimeout(3)
                connection.connect((cfg['runner_ip'],listening_port))
                connection.sendall(payload)
                assert connection.recv(200) == payload

        def counts(raw):
            billed = expected_charge(raw)
            c.wait(lambda: current()['traffic_used'] >= raw,timeout=65)
            assert current()['traffic_used'] == raw
            assert profile(person)['traffic_used'] == billed
            statistic = data('/user/statistic',token=person['token'])
            assert statistic['traffic_used'] == billed and statistic['traffic_today'] == raw
            devices = {row['id']:row['traffic_used'] for row in data('/admin/devicegroup')}
            assert devices[ingress['id']] == devices[egress['id']] == raw

        def listener_ready():
            try:
                with socket.create_connection((cfg['runner_ip'],listening_port),timeout=.4):
                    return True
            except OSError:
                return False

        c.wait(listener_ready,timeout=30)
        transfer(socket.SOCK_STREAM,b'abcde\n')
        counts(12)
        transfer(socket.SOCK_DGRAM,b'xyz')
        counts(18)
        transfer(socket.SOCK_STREAM,b'Z\n')
        counts(22)
        billed = expected_charge(22)
        visit(person,'/userinfo','个人资料')
        c.text(f'{billed} B / 1 MiB')
        if dashboard:
            opening = Decimal(profile(person)['balance'])
            message = prefix+'-overview-notice'
            note_path = '/admin/kv/site_notice'
            original = data(note_path)
            try:
                request(note_path,'PUT',{'value':message})
                request('/admin/shop/order/accounting','POST',adjustment_form(person,'1.23',prefix+'-overview-adjust'))
                visit(person,'/','概览')
                c.reload_page('概览')
                c.text(person['name'],'main')
                c.text(message,'main .announcement')
                c.text(plan_name,'main')
                account = profile(person)
                assert Decimal(account['balance']) == opening + Decimal('1.23')
                c.text(f'¥{account["balance"]}','main')
                expire = driver.execute_script("return new Date(arguments[0] * 1000).toLocaleString('zh-CN', { hour12: false })",
                                               account['expire'])
                c.text(expire,'main')
                for label,value in {'转发规则':'1 / 4','已用额度':bytes_label(billed),
                    '今日转发量':'22 B','昨日转发量':'0 B','累计转发量':'22 B','流量额度':'1 MiB'}.items():
                    assert page_value(label) == value,(label,page_value(label),value)
                c.check(True,f'01-01 UID #{person["id"]} 的欢迎、公告、现有套餐到期、实际记账及六项流量/规则指标与 API 对账')
            finally:
                request(note_path,'PUT',{'value':original})
        visit(person,'/forward_rules','转发规则')
        c.row_action(rule['name'],'更多规则操作')
        c.click('清零流量','dialog[open]')
        dialog()
        assert current()['traffic_used'] == 0 and profile(person)['traffic_used'] == billed
        visit(None,'/admin/device_group','设备组管理')
        for device in (ingress,egress):
            c.row(device['name']).find_element(By.CSS_SELECTOR,'input[type=checkbox]').click()
        c.click('批量清零流量')
        dialog()
        devices = {row['id']:row['traffic_used'] for row in data('/admin/devicegroup')}
        assert devices[ingress['id']] == devices[egress['id']] == 0
        assert profile(person)['traffic_used'] == billed
        statistic = data('/user/statistic',token=person['token'])
        assert statistic['traffic_today'] == 22 and statistic['forwarded_bytes'] == 0
        charges = '/'.join(str(expected_charge(raw)) for raw in (12,18,22))
        c.check(True,f'真实 TCP/UDP UID #{person["id"]} 规则 #{rule["id"]}，倍率 {in_ratio}+{out_ratio}：原始 12/18/22 字节，计费 {charges}；清零保留用户计费和日原始量')


def handbook_traffic_ratios():
    live_fractional_traffic('1','0.5',suffix='handbook-ratio')


def dashboard_after_traffic():
    live_fractional_traffic('1','0.5',suffix='live-dashboard',dashboard=True)


def order_list(person):
    return data('/user/shop/order?size=100', token=person['token']) or []


@contextlib.contextmanager
def checkout_provider():
    visits = []
    secret = cfg['fixture_key']

    def signature(values):
        pairs = '&'.join(f'{key}={value}' for key, value in sorted(values.items()) if key not in ('sign', 'sign_type') and value)
        return hashlib.md5((pairs + secret).encode()).hexdigest()

    class Checkout(BaseHTTPRequestHandler):
        def do_GET(self):
            url = urllib.parse.urlsplit(self.path)
            values = dict(urllib.parse.parse_qsl(url.query))
            if url.path != '/submit.php' or values.get('return_url') != c.ROOT + '/console/#/orders' or signature(values) != values.get('sign'):
                self.send_error(400, 'Unexpected fixture checkout')
                return
            visits.append(values['out_trade_no'])
            if visits.count(values['out_trade_no']) == 2:
                callback = {key: values[key] for key in ('out_trade_no', 'pid', 'money', 'type')}
                callback.update(trade_no='fixture-continued-order', trade_status='TRADE_SUCCESS', sign_type='MD5')
                callback['sign'] = signature(callback)
                url = c.ROOT + '/api/v1/payment/epay/notify?' + urllib.parse.urlencode(callback)
                with urllib.request.urlopen(url, context=c.SSL, timeout=12) as reply:
                    assert reply.read().strip() == b'success'
            self.send_response(302)
            self.send_header('Location', values['return_url'])
            self.end_headers()

        def log_message(self, *_):
            pass

    with ThreadingHTTPServer((cfg['runner_ip'], 0), Checkout) as server:
        thread = Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield f'http://{cfg["runner_ip"]}:{server.server_port}', secret, visits
        finally:
            server.shutdown()
            thread.join()


def orders_and_checkout():
    with checkout_provider() as (gateway, secret, visits):
        request('/admin/kv/payment_info', 'PUT', {'min_deposit': 1, 'gateways': [{
            'name': 'coverage-pay', 'type': 'epay', 'enable': True, 'url': gateway, 'pid': '102',
            'secret': secret, 'callback_host': c.ROOT, 'fee_ratio': 0,
        }]})
        visit(owner, '/shop', '套餐商城')
        before = float(profile(owner)['balance'])
        c.click('充值')
        dialog({'amount': 3.47, 'gateway_name': 'coverage-pay'})
        link = c.wait(lambda: next((item for item in c.elements('main a') if '打开付款页面' in item.text), None))
        assert link.get_attribute('target') == '_self'
        order = dict(urllib.parse.parse_qsl(urllib.parse.urlsplit(link.get_attribute('href')).query))['out_trade_no']
        link.click()
        c.text('我的订单', 'h1')
        assert '待支付' in c.row(order).text and visits == [order]
        c.row_action(order, '继续支付')
        dialog()
        link = c.wait(lambda: next((item for item in c.elements('main a') if '打开付款页面' in item.text), None))
        assert link.get_attribute('target') == '_self'
        link.click()
        c.text('我的订单', 'h1')
        assert visits == [order, order] and '已完成' in c.row(order).text
        assert driver.current_url == c.ROOT + '/console/#/orders' and round(float(profile(owner)['balance']) - before, 2) == 3.47
    c.check(True, '继续支付实际访问收银台结算并同标签回跳，订单金额和登录会话一致')

    c.select('[aria-label="订单状态"]', 'OrderStatus_Finished')
    c.wait(lambda: c.elements('tbody tr.resource-row') and all('已完成' in row.text for row in c.elements('tbody tr.resource-row')))
    for option, order_field, desc in [('id:0', 'id', '0'), ('amount:1', 'amount', '1')]:
        c.select('[aria-label="订单排序"]', option)
        expected = data(f'/user/shop/order?size=20&status=OrderStatus_Finished&order={order_field}&desc={desc}', token=owner['token'])
        expected_ids = [item['order_no'] for item in expected]
        c.wait(lambda: [row[0] for row in row_text('tbody tr.resource-row')] == expected_ids)
    c.check(True, '订单已完成筛选、最早优先和金额降序逐条与服务端对账')


def adjustment_form(person, amount, name):
    return {'uid': person['id'], 'amount': amount, 'message': name}


def preview_adjustment(values):
    for name, value in values.items():
        c.field(name, value)
    c.click('预览', 'dialog[open]')


def admin_orders():
    visit(None, '/admin/orders', '订单管理')
    before = profile(owner)['balance']
    c.click('手工记账')
    first = prefix + '-deduct-order'
    preview_adjustment(adjustment_form(owner, '-1.25', first))
    dialog()
    assert round(float(before) - float(profile(owner)['balance']), 2) == 1.25
    c.row(first)
    saved = profile(owner)['balance']
    c.click('手工记账')
    preview_adjustment(adjustment_form(owner, '-9999.00', 'rejected order'))
    rejects()
    assert profile(owner)['balance'] == saved and all(item['message'] != 'rejected order' for item in order_list(owner))
    c.click('手工记账')
    second = prefix + '-another-order'
    preview_adjustment(adjustment_form(owner, '1.25', second))
    dialog()
    for name in (first, second):
        a.toggle_row(name)
    c.click('删除选中')
    dialog()
    assert all(item['message'] not in (first, second) for item in order_list(owner)) and profile(owner)['balance'] == before
    visit(owner, '/orders', '我的订单')
    assert not any(first in row.text or second in row.text for row in c.elements('tbody tr.resource-row'))
    c.check(True, '订单管理负向扣款、不足拒绝和批量删除核对双方流水与余额')


def affiliate_cases():
    visit(None, '/admin/afflog', '返佣记录')
    before = profile(owner)['aff_balance']
    c.click('手工记账')
    preview_adjustment(adjustment_form(owner, '-0.55', prefix + '-deduct-aff'))
    dialog()
    current = profile(owner)['aff_balance']
    assert round(float(before) - float(current), 2) == .55
    c.row(prefix + '-deduct-aff')
    c.click('手工记账')
    preview_adjustment(adjustment_form(owner, '-9999.00', 'rejected commission'))
    rejects()
    assert profile(owner)['aff_balance'] == current
    c.check(True, '管理返佣负向调账生效且余额不足时不产生流水')

    visit(owner, '/afflog', '邀请返佣')
    balances = profile(owner)
    logs = data('/user/aff/log?size=100', token=owner['token'])
    assert all(item['message'] != 'rejected commission' for item in logs)
    for amount in ('9999.00', '0.001'):
        c.click('转入余额')
        rejects({'amount': amount})
        current = profile(owner)
        assert (current['balance'], current['aff_balance']) == (balances['balance'], balances['aff_balance'])
        assert data('/user/aff/log?size=100', token=owner['token']) == logs
    c.check(True, '佣金超余额和三位小数错误，个人余额与返佣流水对账')


def redeem_cases():
    code = prefix + '-redeem-repeat'
    for amount in (1, 2):
        visit(None, '/admin/redeem', '兑换码管理')
        c.click('导入兑换码')
        dialog({'plan_id': plans['traffic']['id'], 'discount_ratio': 0, 'count': amount, 'codes': code})
        rows = data('/admin/shop/redeem?code=' + code)
        assert len(rows) == 1 and rows[0]['count'] == amount
        c.row(code)
    c.check(True, '新版兑换码重复导入更新原记录与可用次数')
    for count in (1, 0):
        visit(owner, '/shop', '套餐商城')
        c.click('卡密兑换')
        dialog({'code': code})
        c.click('确认兑换')
        dialog()
        rows = data('/admin/shop/redeem?code=' + code)
        assert (rows[0]['count'] if rows else 0) == count
    visit(owner, '/shop', '套餐商城')
    c.click('卡密兑换')
    rejects({'code': code})
    c.check(True, '两次可用兑换码从 2 到 1 到耗尽并拒绝第三次')


def status(group_id):
    return next((row for row in data('/system/node/status') if row['id'] == group_id), {})


@contextlib.contextmanager
def run_node(device, port=None, hostname=None, state_dir=None, allowed_targets=None, executable=None, private_transports=False):
    logs = run_dir / f'node-{device["id"]}.log'
    root = state_dir or run_dir / f'node-state-{device["id"]}'
    args = [executable or cfg['node_path'], '-u', c.ROOT, '-t', device['token'], '-state-dir', str(root)]
    if port is not None:
        args += ['-o', '-ws-port', str(port)]
    if private_transports:
        args += ['-trust-private-network']
    if hostname is not None:
        args = ['unshare', '--uts', 'sh', '-ec', 'hostname "$1"; shift; exec "$@"', 'sh', hostname, *args]
    targets = allowed_targets or [cfg['target'].rsplit(':', 1)[0]]
    allowlist = ','.join(f'{target}/32' for target in targets)
    with logs.open('w') as output:
        process = subprocess.Popen(args, stdout=output, stderr=output,
                                   env=dict(os.environ, SSL_CERT_FILE='/opt/hyperrelay/security-p0/tls.crt',
                                            HYPERRELAY_ALLOW_TARGETS=allowlist))
    try:
        c.wait(lambda: status(device['id']).get('online'), timeout=28)
        yield process
    finally:
        if process.poll() is None:
            process.send_signal(signal.SIGCONT)
            process.terminate()
        process.wait(timeout=10)


def fixtures_tunnel(person, suffix):
    name = prefix + '-' + suffix
    visit(person, '/device_group', '设备组与单端隧道')
    c.click('新建单端隧道')
    dialog({'name': name, 'config': '{"protocol":"quic"}'})
    return next(row for row in data('/user/devicegroup', token=person['token']) if row['name'] == name)


def device_setup():
    with urllib.request.urlopen(c.ROOT + '/download/hyperrelay_config.json', context=c.SSL, timeout=15) as response:
        distribution = json.load(response)
    for label, port in (('online', 28973), ('offline', 28974)):
        device = fixtures_tunnel(other, 'install-' + label)
        c.row_action(device['name'], '部署')
        c.text('节点部署', 'dialog[open]')
        if label == 'online':
            c.click('复制在线安装命令', 'dialog[open]')
            command = c.wait(lambda: driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])'))
            assert command == driver.find_element(By.CSS_SELECTOR, 'dialog[open] textarea').get_attribute('value')
            assert command.startswith("bash <(curl -fLSs '" + c.ROOT + "/download/hyperrelay-install.sh')")
            archive = ''
        else:
            archive = c.wait(lambda: next((link.get_attribute('href') for link in c.elements('dialog[open] a')
                                          if link.text == 'Linux x86_64'), None))
            assert archive == c.ROOT + '/download/hyperrelay-offline-linux-amd64.tar.gz'
            c.click('复制离线安装命令', 'dialog[open]')
            c.text('已复制', 'dialog[open]')
            command = driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])')
            assert command.startswith('work_dir=$(mktemp -d) && tar -xzf offline.tar.gz')
        expected_args = f"-o -t '{device['token']}' -u '{c.ROOT}'"
        assert command.endswith(expected_args)
        if label == 'online':
            main_url = urllib.parse.urljoin(c.ROOT, distribution['clientScript'])
            overseas_url = urllib.parse.urljoin(c.ROOT, distribution['clientScriptOverseas'])
            if main_url != overseas_url:
                c.click('复制海外线路安装命令', 'dialog[open]')
                expected = f"bash <(curl -fLSs '{overseas_url}') rel_nodeclient {expected_args}"
                c.wait(lambda: driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])') == expected)
                c.check(True, '设置独立海外线路后真实复制该线路的安装命令和本组凭据')
            else:
                c.text('Linux aarch64', 'dialog[open]')
                assert all(button.text != '复制海外线路安装命令' for button in c.elements('dialog[open] button'))
            links = {link.text: link.get_attribute('href') for link in c.elements('dialog[open] a')}
            assert all(links[arch] == urllib.parse.urljoin(c.ROOT, uri) for arch, uri in distribution['offlinePkgs'].items())
            c.click('查看节点配置', 'dialog[open]')
            c.text(device['name'], 'dialog[open] pre')
            c.click('关闭', 'dialog[open]')
            temp_rule = request('/user/forward', 'PUT', {
                'name': prefix + '-allow-check',
                'device_group_in': groups['entry']['id'],
                'device_group_out': device['id'],
                'protocol': 'tcp',
                'dest': ['203.0.113.44:443'],
            }, token=other['token'])['data']
            try:
                driver.refresh()
                visit(other, '/device_group', '设备组与单端隧道')
                c.row_action(device['name'], '部署')
                c.text('节点部署', 'dialog[open]')
                c.text('203.0.113.44/32@443', 'dialog[open]')
                allowed_cmd = driver.find_element(By.CSS_SELECTOR, 'dialog[open] textarea').get_attribute('value')
                assert "--allow-targets '203.0.113.44/32@443'" in allowed_cmd
                c.check(True, '规则关联单端隧道后部署命令自动附加 --allow-targets CIDR@port')
                c.click('关闭', 'dialog[open]')
            finally:
                request('/user/forward', 'DELETE', {'ids': [temp_rule['id']]}, token=other['token'])
        else:
            c.click('关闭', 'dialog[open]')
        root = run_dir / ('installer-' + label)
        root.mkdir(mode=0o700)
        (root / 'command').write_text(command + '\n')
        if archive:
            with urllib.request.urlopen(archive, context=c.SSL, timeout=15) as response, (root / 'offline.tar.gz').open('wb') as output:
                while chunk := response.read(65536):
                    output.write(chunk)
            assert (root / 'offline.tar.gz').stat().st_size > 100000
        args = ['unshare', '--mount', '--propagation', 'private', 'bash', cfg['installer_path'], str(root),
                cfg['signing_pub'], str(port)]
        with (root / 'installer.log').open('w') as output:
            process = subprocess.Popen(args, stdout=output, stderr=output, start_new_session=True)
        try:
            c.wait(lambda: process.poll() is not None or
                   ((root / 'complete').exists() and status(device['id']).get('online')), timeout=45)
            assert process.poll() is None and status(device['id'])['online'], 'installer failed: see installer log'
            installed = root / 'opt/node'
            assert installed.stat().st_mode & 0o111
            unit = (root / 'units/hyperrelay-node.service').read_text()
            assert '/opt/hyperrelay/node -o -t ' in unit and c.ROOT in unit
            c.check(True, f'节点{label}安装命令实际执行、签名通过、安装文件和服务单元生成、真实上线')
            if label == 'online':
                c.row_action(device['name'], '重置令牌')
                a.cancel()
                assert next(item['token'] for item in data('/user/devicegroup', token=other['token'])
                            if item['id'] == device['id']) == device['token']
                assert status(device['id'])['online']
                c.row_action(device['name'], '重置令牌')
                dialog()
                replacement = next(item for item in data('/user/devicegroup', token=other['token']) if item['id'] == device['id'])
                assert replacement['token'] != device['token']
                c.row_action(device['name'], '部署')
                new_command = c.wait(lambda: next(iter(c.elements('dialog[open] textarea')), None)).get_attribute('value')
                assert replacement['token'] in new_command and device['token'] not in new_command
                c.click('关闭','dialog[open]')
                old_url = '/client/config_v2?' + urllib.parse.urlencode({'token': device['token']})
                assert request(old_url, token='', success=False)['code'] != 0
                c.wait(lambda: not status(device['id']).get('online'), timeout=20)
                if process.poll() is None:
                    os.killpg(process.pid, signal.SIGTERM)
                    process.wait(timeout=10)
                # Credential rotation keeps the same node and its traffic producer.
                with run_node(replacement, 28976, state_dir=root / 'state'):
                    new_url = '/client/config_v2?' + urllib.parse.urlencode({'token': replacement['token']})
                    assert data(new_url, token='')['device_group']['id'] == device['id']
                    assert status(device['id'])['online']
                c.check(True, '旋转令牌使老凭据和运行连接失效，新凭据读取配置并使同一设备重新上线')
                c.check(True, 'M03-04 取消令牌重置保持真实连接，重置后部署命令用新令牌')
        finally:
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGTERM)
                process.wait(timeout=10)


def arm_guest(command, timeout=100):
    root = Path(os.environ['HYPERRELAY_ARM64_QEMU_DIR'])
    args = ['ssh', '-i', str(root / 'ssh-node'), '-p', '22292', '-o', 'BatchMode=yes',
            '-o', f'UserKnownHostsFile={root / "known_hosts"}', '-o', 'ConnectTimeout=8',
            'debian@127.0.0.1', 'sudo bash -s']
    return subprocess.run(args, input=command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                          text=True, timeout=timeout)


def arm64_device_setup():
    root = Path(os.environ['HYPERRELAY_ARM64_QEMU_DIR'])
    assert (root / 'guest-prep.done').is_file()
    node_url = c.ROOT + '/download/node_linux_arm64'
    with urllib.request.urlopen(node_url, context=c.SSL, timeout=20) as response:
        expected_hash = hashlib.file_digest(response, 'sha256').hexdigest()

    try:
        for mode in ('online', 'offline'):
            device = fixtures_tunnel(owner, 'arm64-' + mode)
            c.row_action(device['name'], '部署')
            c.text('节点部署', 'dialog[open]')
            archive = next(link.get_attribute('href') for link in c.elements('dialog[open] a')
                           if link.text == 'Linux aarch64')
            assert archive == c.ROOT + '/download/hyperrelay-offline-linux-arm64.tar.gz'
            c.click('复制在线安装命令' if mode == 'online' else '复制离线安装命令', 'dialog[open]')
            c.text('已复制', 'dialog[open]')
            cmd = driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])')
            assert cmd.endswith(f"-o -t '{device['token']}' -u '{c.ROOT}'")
            c.click('关闭', 'dialog[open]')
            download = f"curl -fsSL '{archive}' -o offline.tar.gz\n" if mode == 'offline' else ''
            result = arm_guest("set -euo pipefail\n"
                           "test \"$(uname -m)\" = aarch64\n"
                           "cd \"$(mktemp -d /tmp/hyperrelay-install.XXXXXX)\"\n" + download + cmd + "\n"
                           "test \"$(od -An -j18 -N2 -t u2 /opt/hyperrelay/node)\" -eq 183\n"
                           "systemctl is-active hyperrelay-node\n"
                           "sha256sum /opt/hyperrelay/node\n")
            log_path = run_dir / f'arm64-{mode}.log'
            log_path.write_text(result.stdout.replace(device['token'], '[redacted]'))
            assert result.returncode == 0, f'ARM64 {mode} installer failed; see {log_path.name}'
            assert 'Verified OK' in result.stdout and expected_hash in result.stdout
            c.wait(lambda: status(device['id']).get('online'), timeout=40)
            visit(owner, '/nodes', '节点探针')
            c.text(device['name'], 'main')
            visit(owner, '/looking_glass', '网络拨测')
            c.click('开始拨测')
            dialog({'handle': f'node-{device["id"]}', 'target': '10.0.2.2'})
            c.text(device['name'], '.result-text')
            c.text('0% packet loss', '.result-text')
            c.check(True, f'03-04 ARM64 {mode} 真实签名安装，aarch64 用户态与 ELF 183，系统服务上线，控制台与 Ping 回读，设备 #{device["id"]}')
            time.sleep(3.1)
    finally:
        arm_guest('systemctl stop hyperrelay-node.service 2>/dev/null || true\n')


def probe_zero_socket_count():
    device = group('zero-sockets-arm', 'DeviceGroupType_AgentOnly')
    start = '''
set -euo pipefail
test "$(uname -m)" = aarch64
command -v nft >/dev/null
test -z "$(ip netns list | grep '^hyperrelay-qa-zero ' || true)"
sysctl -n net.ipv4.ip_forward >/run/hyperrelay-qa-zero-ip-forward
ip netns add hyperrelay-qa-zero
ip link add qa-zero-host type veth peer name qa-zero-peer
ip link set qa-zero-peer netns hyperrelay-qa-zero
ip addr add 172.28.97.1/30 dev qa-zero-host
ip link set qa-zero-host up
ip -n hyperrelay-qa-zero addr add 172.28.97.2/30 dev qa-zero-peer
ip -n hyperrelay-qa-zero link set lo up
ip -n hyperrelay-qa-zero link set qa-zero-peer up
ip -n hyperrelay-qa-zero route add default via 172.28.97.1
sysctl -q -w net.ipv4.ip_forward=1
nft -f - <<'RULE'
table ip hyperrelay_qa_zero {
 chain output_source {
  type nat hook postrouting priority srcnat; policy accept;
  ip saddr 172.28.97.2 ip daddr 192.168.0.194 tcp dport 18798 masquerade
 }
}
RULE
systemd-run --unit=hyperrelay-qa-zero-node ip netns exec hyperrelay-qa-zero /opt/hyperrelay/node -t %s -u %s -state-dir /run/hyperrelay-qa-zero-state
''' % (shlex.quote(device['token']), shlex.quote(c.ROOT))
    try:
        started = arm_guest(start, timeout=30)
        assert started.returncode == 0, 'ARM64 零套接字隔离网络启动失败'
        c.wait(lambda: status(device['id']).get('online'), timeout=35)
        kernel = arm_guest("ip netns exec hyperrelay-qa-zero awk '$1==\"UDP:\" || $1==\"UDP6:\" {print $3}' /proc/net/sockstat /proc/net/sockstat6\n")
        assert kernel.returncode == 0 and kernel.stdout.split() == ['0', '0'], kernel.stdout
        def zero():
            server, = status(device['id'])['servers']
            return server.get('system_state', {}).get('udp_conn_count') == 0
        c.wait(zero, timeout=25)
        visit(None, '/nodes', '节点探针')
        c.row_action(device['name'], '详情')
        c.wait(lambda: driver.find_element(By.XPATH, '//dt[normalize-space(text())="UDP 连接数"]/following-sibling::dd[1]').text == '0')
        c.click('关闭', 'dialog footer')
        ordinary = next(item for item in data('/system/node/status', token=owner['token']) if item['id'] == device['id'])
        assert set(ordinary['servers'][0]) == {'handle', 'name', 'online'}
        assert arm_guest('systemctl stop hyperrelay-qa-zero-node\n').returncode == 0
        c.wait(lambda: not status(device['id']).get('online'), timeout=25)
        visit(None, '/nodes', '节点探针')
        c.row_action(device['name'], '详情')
        for protocol in ('TCP', 'UDP'):
            c.wait(lambda: driver.find_element(By.XPATH, f'//dt[normalize-space(text())="{protocol} 连接数"]/following-sibling::dd[1]').text == '—')
        c.check(True, '04-03 ARM64 Linux 网络命名空间实测 UDP 和 UDP6 都为 0，Master 与探针显示 0，普通用户裁剪，离线后 TCP/UDP 显示缺测')
    finally:
        arm_guest('''
systemctl stop hyperrelay-qa-zero-node 2>/dev/null || true
nft delete table ip hyperrelay_qa_zero 2>/dev/null || true
ip netns delete hyperrelay-qa-zero 2>/dev/null || true
if test -f /run/hyperrelay-qa-zero-ip-forward; then
  sysctl -q -w net.ipv4.ip_forward="$(cat /run/hyperrelay-qa-zero-ip-forward)"
  rm -f /run/hyperrelay-qa-zero-ip-forward
fi
''')


def remove_referenced_tunnel():
    tunnel = fixtures_tunnel(owner, 'referenced-exit')
    control = fixtures_tunnel(other, 'delete-control')
    with socket.socket() as reservation:
        reservation.bind(('', 0))
        link_port = reservation.getsockname()[1]
    user_path = '/user/devicegroup'
    c.row_action(control['name'], '编辑')
    a.cancel()
    visit(owner, '/device_group', '设备组与单端隧道')
    c.row_action(tunnel['name'], '编辑')
    dialog({'connect_host': f'{cfg["runner_ip"]}:{link_port}'})
    tunnel = next(row for row in data(user_path, token=owner['token']) if row['id'] == tunnel['id'])
    entry, port = groups['next-entry'], 19436
    label = prefix + '-referencing-rule'
    with run_node(entry), run_node(tunnel, link_port):
        rule = click_named_rule(owner, label, entry['id'], tunnel['id'], 'all', [cfg['target']], port)
        c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=28)
        visit(owner, '/device_group', '设备组与单端隧道')
        c.row_action(tunnel['name'], '删除')
        a.cancel()
        assert status(tunnel['id'])['online'] and probe_rule_socket(port, 'tcp')
        c.row_action(tunnel['name'], '删除')
        dialog()
        c.wait(lambda: not status(tunnel['id']).get('online'))
        c.wait(lambda: not probe_rule_socket(port, 'tcp') and not probe_rule_socket(port, 'udp'), timeout=27)
        assert all(row['id'] != tunnel['id'] for row in data(user_path, token=owner['token']))
        assert any(row['id'] == control['id'] for row in data(user_path, token=other['token']))
        old_config = '/client/config_v2?' + urllib.parse.urlencode({'token': tunnel['token']})
        assert request(old_config, token='', success=False)['code'] != 0
        reply = data(f'/admin/devicegroup/{entry["id"]}/rule_status')
        states = {item['rule_id']: item['state'] for item in reply.get('results') or []}
        assert states.get(rule['id']) != 'running', states
        visit(owner, '/forward_rules', '转发规则')
        c.row_action(label, '编辑规则')
        c.select('dialog[open] select[aria-label="出口设备组"]', 0)
        dialog(label='保存修改')
        c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=27)
        assert next(row for row in rule_list(owner) if row['id'] == rule['id'])['device_group_out'] == 0
        c.check(True, f'03-03 真实使用设备 #{tunnel["id"]} 转发，取消删除保持，确认后旧凭据失效、TCP/UDP 停转，原规则修正为直连后恢复')
    with run_node(control):
        visit(None, '/admin/device_group', '设备组管理')
        c.row_action(control['name'], '删除')
        a.cancel()
        assert status(control['id'])['online']
        c.row_action(control['name'], '删除')
        dialog()
        c.wait(lambda: not status(control['id']).get('online'))
        assert all(row['id'] != control['id'] for row in data(user_path, token=other['token']))
        old_config = '/client/config_v2?' + urllib.parse.urlencode({'token': control['token']})
        assert request(old_config, token='', success=False)['code'] != 0
        c.check(True, f'13-05 管理员取消后已上线设备保持，确认删除后设备 #{control["id"]} 下线，旧令牌及用户列表同步')


def seed_device_counters(devices):
    endpoint = cfg['history_url'].rsplit('/', 1)[0] + '/device_counters'
    body = json.dumps({'gids': [row['id'] for row in devices]}).encode()
    http_request = urllib.request.Request(endpoint, data=body, headers={
        'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key'],
    })
    with urllib.request.urlopen(http_request, timeout=12) as response:
        assert response.status == 200


def device_sort_and_reset():
    ordinary = [fixtures_tunnel(owner, f'reset-device-{index}') for index in range(3)]
    admin_rows = [group(f'manage-reset-device-{index}', 'DeviceGroupType_AgentOnly') for index in range(3)]
    reports = ('traffic_used', 'traffic_today', 'traffic_yesterday')
    user_stats = lambda: {key: data('/user/statistic', token=owner['token'])[key] for key in reports}
    before = user_stats()

    def test_reset(devices, admin):
        who, heading, route, path = (None, '设备组管理', '/admin/device_group', '/admin/devicegroup') if admin else (
            owner, '设备组与单端隧道', '/device_group', '/user/devicegroup')
        identities = [row['id'] for row in devices]
        read = lambda: {row['id']: row for row in data(path, token=None if admin else owner['token']) if row['id'] in identities}
        values = lambda: [read()[identity]['traffic_used'] for identity in identities]
        seed_device_counters(devices)
        assert values() == [2048, 4096, 8192]
        visit(who, route, heading)
        name = devices[0]['name']
        if not admin:
            assert all(row['id'] not in identities for row in data(path, token=other['token']))
            previous = read()[identities[0]]['show_order']
            c.row_action(name, '更多设备组操作')
            c.click('调整排序', 'dialog[open]')
            dialog({'show_order': previous})
            assert read()[identities[0]]['show_order'] == previous
            c.row_action(name, '更多设备组操作')
            c.click('调整排序', 'dialog[open]')
            c.field('show_order', 217)
            a.cancel()
            assert read()[identities[0]]['show_order'] == previous
            c.row_action(name, '更多设备组操作')
            c.click('调整排序', 'dialog[open]')
            dialog({'show_order': 217})
            c.reload_page(heading)
            c.row_action(name, '更多设备组操作')
            c.click('调整排序', 'dialog[open]')
            assert driver.find_element(By.NAME, 'show_order').get_attribute('value') == '217'
            a.cancel()
            row = c.row(name)
            assert row.find_element(By.CSS_SELECTOR, 'td[data-label="排序"]').text == '217'
            assert read()[identities[0]]['show_order'] == 217
        c.row_action(name, '更多设备组操作')
        c.click('清零流量', 'dialog[open]')
        a.cancel()
        assert values() == [2048, 4096, 8192]
        c.row_action(name, '更多设备组操作')
        c.click('清零流量', 'dialog[open]')
        dialog()
        assert values() == [0, 4096, 8192]
        seed_device_counters(devices)
        visit(who, route, heading)
        for device in devices[:2]:
            c.row(device['name']).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
        c.click('批量清零流量')
        a.cancel()
        assert values() == [2048, 4096, 8192]
        c.click('批量清零流量')
        dialog()
        assert values() == [0, 0, 8192]
        c.reload_page(heading)
        assert c.row(devices[2]['name']).find_element(By.CSS_SELECTOR, 'td[data-label="流量"]').text == '8 KiB'
        assert user_stats() == before

    test_reset(ordinary, False)
    c.check(True, '03-02、M03-03 普通角色按原值/新值排序、取消、刷新，单选与双选流量清零及第三组对照，另一账号无可见设备')
    test_reset(admin_rows, True)
    c.check(True, 'M13-06 管理员三组非零用量，单条、双条取消与确认并与账户和日用量原值核对')


def device_folder_scope():
    path = '/admin/devicegroup'
    rows = [group('folder-device-' + str(index), 'DeviceGroupType_AgentOnly',
                  connect_host=cfg['target'], ratio='1.25',
                  note='管理设备字段 ' + str(index), show_order=70 + index) for index in range(3)]
    names = {item['name'] for item in rows}
    ids = {row['id'] for row in rows}
    visit(None, '/admin/device_group', '设备组管理')
    folders = []
    for suffix in ('source', 'destination'):
        name = prefix + '-folder-' + suffix
        c.click('新建文件夹')
        dialog({'name': name})
        folders.append(next(row['id'] for row in data(path + '/folder')['folders'] if row['name'] == name))
    source, destination = folders
    def read(folder=''):
        return [row for row in data(path + ('?folder_id=' + str(folder) if folder else '')) if row['id'] in ids]
    select = '[aria-label="按文件夹筛选"]'
    def choose(folder):
        c.wait(lambda: c.elements(f'{select} option[value="{folder}"]'))
        c.select(select, folder)

    first, second, control = rows
    for row in rows:
        entry = c.row(row['name'])
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="设备组"]').text == row['name']
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="备注"]').text == row['note']
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="全局排序"]').text == str(row['show_order'])
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="允许的用户组 ID"]').text == '全部'
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="连接地址"]').text == row['connect_host']
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="流量倍率"]').text == '1.25×'
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="流量"]').text == '0 B'
        assert entry.find_element(By.CSS_SELECTOR, 'td[data-label="在线节点"]').text in ('0', '0 / 0', '—')
        assert '监控' in entry.find_element(By.CSS_SELECTOR, 'td[data-label="类型"]').text
    snapshot = [row['id'] for row in read()]
    c.row_action(first['name'], '更多设备组操作')
    c.click('移动文件夹', 'dialog[open]')
    c.field('folder_id', source)
    a.cancel()
    assert not read(source)
    c.row_action(first['name'], '更多设备组操作')
    c.click('移动文件夹', 'dialog[open]')
    dialog({'folder_id': source})
    c.row_action(second['name'], '更多设备组操作')
    c.click('移动文件夹', 'dialog[open]')
    dialog({'folder_id': source})
    assert {row['id'] for row in read(source)} == {first['id'], second['id']}
    choose(source)
    c.click('重命名')
    renamed = prefix + '-renamed-folder'
    dialog({'name': renamed})
    assert next(row for row in data(path + '/folder')['folders'] if row['id'] == source)['name'] == renamed
    assert {row['id'] for row in read(source)} == {first['id'], second['id']}
    for ident in (first['name'], second['name']):
        c.row(ident)
    c.row_action(first['name'], '更多设备组操作')
    c.click('调整排序', 'dialog[open]')
    dialog({'show_order': 2})
    c.row_action(second['name'], '更多设备组操作')
    c.click('调整排序', 'dialog[open]')
    dialog({'show_order': 15})
    folder_order = [row['id'] for row in read(source)]
    assert folder_order != [] and [row['id'] for row in read()] == snapshot
    c.select(select, '')
    c.row_action(first['name'], '更多设备组操作')
    c.click('调整排序', 'dialog[open]')
    dialog({'show_order': 245})
    assert [row['id'] for row in read()] != snapshot and [row['id'] for row in read(source)] == folder_order
    c.select(select, source)
    for row in rows[:2]:
        c.row(row['name']).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
    c.click('批量移动')
    c.field('folder_id', destination)
    a.cancel()
    assert [row['id'] for row in read(source)] == folder_order and not read(destination)
    c.click('批量移动')
    dialog({'folder_id': destination})
    assert not read(source) and {row['id'] for row in read(destination)} == {first['id'], second['id']}
    choose(destination)
    c.row(first['name'])
    c.row(second['name'])
    assert all(control['name'] not in element.text for element in c.elements('tbody tr'))
    c.reload_page('设备组管理')
    choose(destination)
    c.row(first['name'])
    c.row(second['name'])
    c.click('删除文件夹')
    a.cancel()
    assert read(destination)
    c.click('删除文件夹')
    dialog()
    assert destination not in {row['id'] for row in data(path + '/folder')['folders']}
    assert {row['name'] for row in read()} == names and {row['name'] for row in read('unbound')} == names
    assert all(row['enable_for_gid'] == '' for row in read())
    c.check(True, '13-01、M13-05 列表各字段，文件夹创建/改名/删除、既有设备单移与批量移动的取消及确认、两作用域排序和授权均与 API 对照')


def device_type_and_live_ratio():
    original = group('type-edit-source', 'DeviceGroupType_AgentOnly', ratio='1.00', port_range='19430-19434')
    name = original['name']
    path = '/admin/devicegroup'
    keep = find_item(path, groups['exit']['name'])

    def read():
        return find_item(path, name)

    def edit(values, condition=None):
        visit(None, '/admin/device_group', '设备组管理')
        c.row_action(name, '编辑')
        if 'type' in values:
            c.field('type', values['type'])
        if condition is not None:
            assert c.elements(f'dialog[open] [name="{condition}"]')
        dialog(values)
        current_name = values.get('name', name)
        saved = find_item(path, current_name)
        assert saved['id'] == original['id']
        for key, value in values.items():
            config_key = {'direct_policy': 'direct_policy', 'udp_smart_bind': 'udp_smart_bind', 'admin_protocol': 'protocol'}.get(key)
            if config_key:
                assert json.loads(saved['config']).get(config_key) == value
            elif key == 'ratio':
                assert Decimal(saved[key]) == Decimal(value)
            else:
                assert str(saved[key]) == str(value), (key, saved[key], value)
        return current_name

    name = edit({'name': name + '-changed'})
    edit({'note': '真实遥测组说明'})
    edit({'connect_host': cfg['target']})
    edit({'down_sec': 19})
    edit({'type': 'DeviceGroupType_OutboundBySite', 'admin_protocol': 'tls_simple'}, 'admin_protocol')
    edit({'type': 'DeviceGroupType_OutboundByUser', 'admin_protocol': 'quic'}, 'admin_protocol')
    visit(None, '/admin/device_group', '设备组管理')
    c.row_action(name, '编辑')
    c.field('type', 'DeviceGroupType_ChainOutbound')
    c.text('链式出口节点', 'dialog[open]')
    a.cancel()
    assert read()['type'] == 'DeviceGroupType_OutboundByUser'
    edit({'type': 'DeviceGroupType_AgentOnly'})
    with run_node(read()):
        for visibility in (0, 1, 2, 0):
            edit({'hide_status': visibility})
            for person in (owner, other):
                inspect = {row['id']: row for row in data('/system/node/status', token=person['token'])}
                assert (original['id'] in inspect) is (visibility == 0)
                visit(person, '/looking_glass', '网络拨测')
                sections = c.elements('details.probe-group summary')
                assert any(name in section.text for section in sections) is (visibility == 0)
                options = {row['id'] for row in data('/user/devicegroup', token=person['token'])}
                assert (original['id'] in options) is (visibility < 2)
            assert status(original['id'])['online']
    edit({'type': 'DeviceGroupType_Inbound', 'direct_policy': 1}, 'direct_policy')
    edit({'port_range': '19430-19432'})
    edit({'udp_smart_bind': True})
    assert json.loads(read()['config'])['udp_smart_bind'] is True
    visit(None, '/admin/device_group', '设备组管理')
    c.row_action(name, '编辑')
    c.field('port_range', '19430-19439')
    a.cancel()
    assert read()['port_range'] == '19430-19432'
    new_path = read()
    port = 19430
    with run_node(new_path):
        rule = click_named_rule(owner, prefix + '-ratio-edited-rule', new_path['id'], 0, 'tcp', [cfg['target']], port)
        endpoint = f'/admin/devicegroup/{new_path["id"]}/rule_status'
        c.wait(lambda: any(row['rule_id'] == rule['id'] and row['state'] == 'running'
                           for row in data(endpoint).get('results') or []), timeout=25)
        with contextlib.closing(socket.create_connection((cfg['runner_ip'], port), timeout=5)) as stream:
            stream.sendall(b'confirm-ratio')
            assert stream.recv(512) == b'confirm-ratio'
        c.wait(lambda: profile(owner)['traffic_used'] > 0, timeout=23)
        baseline = profile(owner)['traffic_used']
        assert baseline == 2*len(b'confirm-ratio')
        edit({'ratio': '2.00'})
        assert profile(owner)['traffic_used'] == baseline
        with contextlib.closing(socket.create_connection((cfg['runner_ip'], port), timeout=5)) as stream:
            stream.sendall(b'updated-ratio')
            assert stream.recv(512) == b'updated-ratio'
        c.wait(lambda: profile(owner)['traffic_used'] == baseline + 4*len(b'updated-ratio'), timeout=24)
        fill_new_rule(owner, prefix + '-out-of-entry-range', new_path['id'], 0, 'tcp', [cfg['target']], 19433)
        rejects(label='创建规则')
        verify = read()
        assert verify['id'] == original['id'] and verify['note'] == '真实遥测组说明'
        unrelated = find_item(path, keep['name'])
        assert (unrelated['id'], unrelated['type'], unrelated['config']) == (keep['id'], keep['type'], keep['config'])
        c.check(True, '13-02、M13-01、M13-02 既有组元数据与类型条件、双账号可见性、入口端口范围及取消、UDP 开关，改倍率后仅新增真实字节按 2 倍计算')


def entry_policy_update_runtime():
    entry = groups['next-entry']
    single = fixtures_tunnel(owner, 'entry-policy-single')
    with socket.socket() as reservation:
        reservation.bind(('', 0))
        link = reservation.getsockname()[1]
    relay = group('entry-policy-relay', 'DeviceGroupType_OutboundBySite', config={'protocol': 'quic'},
                  connect_host=f'{cfg["runner_ip"]}:{link}')

    def live(port, expected):
        c.wait(lambda: all(probe_rule_socket(port, kind) is expected for kind in ('tcp', 'udp')), timeout=28)

    def rule_options(suffix, port):
        fill_new_rule(owner, prefix + '-' + suffix, entry['id'], None, 'all', [cfg['target']], port)
        select = c.elements('dialog[open] select[aria-label="出口设备组"]')[0]
        return select, {option.get_attribute('value') for option in Select(select).options}

    def rejected_path(outlet, port):
        assert request('/user/forward', 'PUT', {
            'name': prefix + '-not-created', 'device_group_in': entry['id'], 'device_group_out': outlet,
            'protocol': 'all', 'dest': [cfg['target']], 'listen_port': port,
        }, token=owner['token'], success=False)['code'] != 0

    with run_node(entry), run_node(relay, link):
        direct = click_named_rule(owner, prefix + '-actual-direct', entry['id'], 0, 'all', [cfg['target']], 19436)
        live(19436, True)
        visit(None, '/admin/device_group', '设备组管理')
        c.row_action(entry['name'], '编辑')
        c.field('direct_policy', 0)
        c.elements(f'dialog input[name=allowed_out][value="{relay["id"]}"]')[0].click()
        a.cancel()
        before = find_item('/admin/devicegroup', entry['name'])
        assert json.loads(before['config'])['direct_policy'] == 1 and not before['allowed_out']
        live(19436, True)

        policy = edit_device(entry, {'direct_policy': 0, 'allowed_out': '禁止单端',
                                     'port_range': '19436-19438', 'udp_smart_bind': True})
        assert policy['allowed_out'] == '禁止单端' and policy['port_range'] == '19436-19438'
        assert json.loads(policy['config'])['direct_policy'] == 0 and json.loads(policy['config'])['udp_smart_bind']
        live(19436, False)
        field, offered = rule_options('allow-relay-only', 19437)
        assert '0' not in offered and str(single['id']) not in offered and str(relay['id']) in offered
        a.cancel()
        rejected_path(single['id'], 19437)
        rejected_path(0, 19437)
        restricted = edit_device(entry, {'allowed_out': f'禁止单端,{relay["id"]}'})
        assert set(restricted['allowed_out'].split(',')) == {'禁止单端', str(relay['id'])}
        _, offered = rule_options('restricted-relay-choice', 19437)
        assert str(groups['exit']['id']) not in offered and str(relay['id']) in offered
        a.cancel()
        rejected_path(groups['exit']['id'], 19437)
        fill_new_rule(owner, prefix + '-outside-updated-range', entry['id'], relay['id'], 'all', [cfg['target']], 19439)
        rejects(label='创建规则')
        relayed = click_named_rule(owner, prefix + '-actual-relay', entry['id'], relay['id'], 'all', [cfg['target']], 19437)
        live(19437, True)
        disabled = edit_device(entry, {'direct_policy': 2})
        assert json.loads(disabled['config'])['direct_policy'] == 2
        field, offered = rule_options('forced-direct-choice', 19438)
        assert not field.is_enabled() and '0' in offered and str(relay['id']) not in offered
        a.cancel()
        rejected_path(relay['id'], 19438)
        live(19436, True)
        live(19437, False)
        edit_device(entry, {'direct_policy': 1})
        live(19436, True)
        live(19437, True)
        assert {row['id'] for row in rule_list(owner)} == {direct['id'], relayed['id']}
        c.check(True, '13-02、M13-02 浏览器编辑已有入口三种策略、出口白名单、禁止单端、端口范围和源进源出，校验取消和拒绝，原直出及中继规则按变更停止及恢复 TCP/UDP')


def probe_snapshot_observation():
    device = group('snapshot-observe', 'DeviceGroupType_Inbound', port_range='19430-19430', config={'direct_policy': 1})
    hostname = 'hyperrelay-qa-observation'
    driver.execute_cdp_cmd('Page.addScriptToEvaluateOnNewDocument', {'source': '''
        window.qaProbeFrames = {};
        const NativeSocket = window.WebSocket;
        window.WebSocket = new Proxy(NativeSocket, {construct(target, args) {
          const socket = Reflect.construct(target, args);
          const path = new URL(args[0]).pathname;
          if (path.includes('/system/node/status_ws')) socket.addEventListener('message', event => {
            const snapshot = JSON.parse(event.data);
            if (Array.isArray(snapshot)) window.qaProbeFrames[path] = snapshot;
          });
          return socket;
        }});
    '''})
    def rows():
        return driver.execute_script('return Object.values(window.qaProbeFrames ?? {}).at(-1) || []')
    def row():
        return next((value for value in rows() if value['id'] == device['id']), None)
    def sample():
        current = row()
        if current and current.get('online') and current.get('servers'):
            server = current['servers'][0]
            return server if server.get('system_info') and server['system_info'].get('mem_total') else None
        return None
    def network_counters():
        counters = [line.split(':', 1)[1].split() for line in Path('/proc/net/dev').read_text().splitlines() if ':' in line]
        return tuple(sum(int(fields[position]) for fields in counters) for position in (0, 8))
    net_before = network_counters()
    with run_node(device, hostname=hostname):
        visit(None, '/nodes', '节点探针')
        c.text('实时更新已连接', 'main')
        server = c.wait(sample)
        expected_rows = rows()
        count = sum(item['online'] for item in expected_rows)
        for label, expected in (('节点总数', len(expected_rows)), ('在线', count), ('离线', len(expected_rows)-count)):
            assert page_value(label) == str(expected)
        Select(driver.find_element(By.XPATH, '//label[contains(normalize-space(text()),"设备组")]/select')).select_by_value(str(device['id']))
        c.wait(lambda: len(c.elements('tbody tr.resource-row')) == 1)
        c.row(device['name'])
        driver.find_element(By.XPATH, '//summary[normalize-space(text())="设备组流量汇总"]').click()
        summary = driver.find_element(By.XPATH, '//summary[normalize-space(text())="设备组流量汇总"]/parent::details')
        def matched_throughput():
            state = sample()['system_state']
            expected = f'{bytes_label(state["net_in_speed"])}/s 入站 · {bytes_label(state["net_out_speed"])}/s 出站'
            return expected in summary.text and sample()
        server = c.wait(matched_throughput)
        initial_theme = driver.execute_script('return document.documentElement.dataset.theme')
        c.click('切换浅色主题' if initial_theme == 'dark' else '切换深色主题')
        assert driver.execute_script('return document.documentElement.dataset.theme') != initial_theme
        c.click('卡片视图')
        c.text(device['name'], '.probe-card')
        c.click('表格视图')
        c.row(device['name'])

        state, info = server['system_state'], server['system_info']
        mem = {key: int(value.split()[0])*1024 for key, value in
               (line.split(':', 1) for line in Path('/proc/meminfo').read_text().splitlines())}
        assert info['hostname'] == hostname and info['arch'] == 'amd64'
        assert info['mem_total'] == mem['MemTotal'] and info['swap_total'] == mem['SwapTotal']
        assert state['swap_used'] == mem['SwapTotal'] - mem['SwapFree']
        assert abs(state['mem_used'] - (mem['MemTotal'] - mem['MemAvailable'])) < 512*1024**2
        cpu_models = {value.strip() for line in Path('/proc/cpuinfo').read_text().splitlines() if line.startswith('model name')
                      for value in [line.split(':', 1)[1]]}
        assert set(info['cpu']) == cpu_models and 0 <= state['cpu'] <= 100
        disk = os.statvfs('/')
        assert info['disk_total'] == disk.f_blocks * disk.f_frsize
        assert abs(state['disk_used'] - (disk.f_blocks-disk.f_bfree)*disk.f_frsize) < 128*1024**2
        host_load = os.getloadavg()
        assert all(abs(state[key] - reading) < 2.0 for key, reading in zip(('load1','load5','load15'), host_load, strict=True))
        assert abs(state['process_count'] - len([path for path in Path('/proc').iterdir() if path.name.isdigit()])) < 35
        assert abs(state['uptime'] - float(Path('/proc/uptime').read_text().split()[0])) < 20
        assert info['platform'] in Path('/etc/os-release').read_text().lower()
        assert isinstance(info['version'], str) and info['version'] and server['last_seen']
        assert server['ip4_scope'] == 'private' and server['ip_source'] == 'control'
        net_after = network_counters()
        assert all(low <= state[key] <= high for low, high, key in zip(net_before, net_after, ('net_in_transfer','net_out_transfer'), strict=True))
        c.row_action(device['name'], '详情')
        expected_labels = ('设备组 ID', '地区', '出口 IPv4', '出口 IPv6', 'CPU 型号', '平均负载（1 / 5 / 15 分钟）',
                           '内存（已用 / 总量）', 'Swap（已用 / 总量）', '硬盘（已用 / 总量）', '进程数', '累计入站 / 出站流量',
                           '运行时长', '主机名', '操作系统', '架构', '节点版本', '最近在线', '最近规则同步')
        details = {key.text: key.find_element(By.XPATH, 'following-sibling::dd[1]').text
                   for key in c.elements('dialog[open] dl dt')}
        assert set(expected_labels) <= details.keys()
        assert details['主机名'] == hostname and details['架构'] == info['arch'] and details['设备组 ID'] == str(device['id'])
        assert details['CPU 型号'] == '、'.join(info['cpu'])
        assert details['出口 IPv4'] == server['ip4'] and details['出口 IPv6'] == (server['ip6'] or '—')
        assert details['节点版本'] == info['version'] and details['最近在线'] != '—'
        c.click('关闭', 'dialog footer')
        driver.find_element(By.LINK_TEXT, '紧凑视图').click()
        c.row(device['name'])
        driver.find_element(By.LINK_TEXT, '详细视图').click()
        c.row(device['name'])
        c.click('切换到用户视角')
        c.row(device['name'])
        assert all('CPU' != header.text and '详情' != header.text for header in c.elements('thead th'))
        c.click('切换到管理员视角')
        c.text('CPU', 'thead th')
        driver.find_element(By.CSS_SELECTOR, 'nav a[href="#/"]').click()
        c.text('概览', 'h1')
        ordinary = next(record for record in data('/system/node/status', token=owner['token']) if record['id'] == device['id'])
        assert set(ordinary['servers'][0]) == {'handle', 'name', 'online'}
        c.check(True, f'04-01、04-02 Node #{device["id"]} 的真实 Linux /proc、磁盘与 WebSocket 样本对照，组吞吐与在线数、主题、表格卡片、两视图和权限均实点')


def probe_legacy_session_lifecycle():
    node = group('probe-legacy-session', 'DeviceGroupType_AgentOnly')
    admin = cfg['admin']
    driver.execute_cdp_cmd('Page.addScriptToEvaluateOnNewDocument', {'source': '''
      window.qaSockets = [];
      const NativeSocket = window.WebSocket;
      window.WebSocket = new Proxy(NativeSocket, {construct(target, args) {
        const sock = Reflect.construct(target, args);
        const path = new URL(args[0]).pathname;
        if (path.includes('/system/node/status_ws')) {
          const observation = {path, open:false, received:0, closed:false};
          window.qaSockets.push(observation);
          sock.addEventListener('open', () => observation.open = true);
          sock.addEventListener('message', () => observation.received++);
          sock.addEventListener('close', () => observation.closed = true);
        }
        return sock;
      }});
    '''})
    sockets = lambda: driver.execute_script('return window.qaSockets || []')
    with run_node(node, executable=os.environ['HYPERRELAY_LEGACY_NODE']):
        visit(None, '/nodes', '节点探针')
        c.wait(lambda: any(item['open'] and item['received'] for item in sockets()))
        c.row_action(node['name'], '详情')
        for field in ('TCP', 'UDP'):
            assert driver.find_element(By.XPATH, f'//dt[normalize-space(text())="{field} 连接数"]/following-sibling::dd[1]').text == '—'
        c.click('关闭', 'dialog footer')
        driver.find_element(By.LINK_TEXT, '紧凑视图').click()
        c.wait(lambda: any(item['path'].endswith('status_ws_pull') and item['open'] and item['received'] for item in sockets()))
        c.row(node['name'])
        assert any(item['path'].endswith('status_ws') and item['closed'] for item in sockets())
        c.click('退出登录')
        c.text('登录控制台')
        c.wait(lambda: sockets() and all(item['closed'] for item in sockets()))
        observations = sockets()
        time.sleep(5.3)
        assert sockets() == observations
        assert request('/system/node/status', token=admin, success=False)['code'] == 401
    cfg['admin'] = login(cfg['admin_name'], cfg['admin_password'])
    c.check(True, '04-05 真实旧 Node 在详细推送与紧凑拉取均可读，旧字段缺测，切换关闭旧连接，注销两套都关且不重连，旧会话 API 401')


def probe_reconnect():
    device = group('probe-stream', 'DeviceGroupType_OutboundBySite', connect_host=cfg['runner_ip'] + ':28975')
    with run_node(device, 28975):
        script = driver.execute_cdp_cmd('Page.addScriptToEvaluateOnNewDocument', {'source': '''
            window.coverageSockets = [];
            window.coverageSnapshot = [];
            window.WebSocket = class extends WebSocket {
                constructor(...args) {
                    super(...args);
                    window.coverageSockets.push(this);
                    this.addEventListener('message', event => { window.coverageSnapshot = JSON.parse(event.data); });
                }
            };
        '''})['identifier']
        try:
            visit(None, '/nodes', '节点探针')
            c.text('实时更新已连接')
            assert '在线' in c.row(device['name']).text
            driver.execute_cdp_cmd('Network.enable', {})
            network = {'latency': 0, 'downloadThroughput': -1, 'uploadThroughput': -1}
            driver.execute_cdp_cmd('Network.emulateNetworkConditions', {**network, 'offline': True})
            try:
                driver.execute_script('window.coverageSockets.forEach(socket => socket.close())')
                c.text('使用最近一次节点快照')
                assert '在线' in c.row(device['name']).text
                request(f'/system/node/weight/{device["id"]}/node-{device["id"]}', 'PUT', {'value': 9})
                assert status(device['id'])['servers'][0]['weight'] == 9
            finally:
                driver.execute_cdp_cmd('Network.emulateNetworkConditions', {**network, 'offline': False})
            c.text('实时更新已连接', 'main')
            assert driver.execute_script('return window.coverageSockets.length') >= 2
            c.wait(lambda: driver.execute_script('''
                return window.coverageSnapshot.some(row => row.id === arguments[0] && row.servers[0].weight === 9);
            ''', device['id']))
            assert '在线' in c.row(device['name']).text
            c.row_action(device['name'], '权重')
            assert driver.find_element(By.NAME, 'value').get_attribute('value') == '9'
            a.cancel()
            c.check(True, '断开浏览器连接时保留快照，恢复后真实 WebSocket 自动重连并获取新数据')
        finally:
            driver.execute_cdp_cmd('Page.removeScriptToEvaluateOnNewDocument', {'identifier': script})


def probe_order_and_reset():
    first, second = (group('sort-' + tag, 'DeviceGroupType_AgentOnly') for tag in ('a', 'z'))
    names = (first['name'], second['name'])
    with run_node(first, hostname='coverage-z'), run_node(second, hostname='coverage-a'):
        visit(None, '/nodes', '节点探针')
        c.text('实时更新已连接')
        for name in names:
            c.row(name)

        def shown(allowed=names):
            labels = [row.text.split()[0] for row in c.elements('main tbody tr') if row.text.strip()]
            return [label for label in labels if label in allowed]

        def sorts():
            return Select(driver.find_element(By.XPATH, '//label[contains(., "节点排序")]/select'))
        sorts().select_by_value('name')
        c.wait(lambda: shown() == list(names))
        c.click('升序')
        c.wait(lambda: shown() == list(reversed(names)))
        c.click('降序')
        c.wait(lambda: status(first['id'])['servers'][0]['system_info']['hostname'] == 'coverage-z')
        c.wait(lambda: status(second['id'])['servers'][0]['system_info']['hostname'] == 'coverage-a')
        sorts().select_by_value('hostname')
        c.wait(lambda: shown() == list(reversed(names)))
        c.click('升序')
        c.wait(lambda: shown() == list(names))
        c.click('降序')

        offline_cases = [('ip4', '192.0.2.123:20080', '192.0.2.11:20080'),
                         ('ip6', '[2001:db8::123]:20080', '[2001:db8::11]:20080')]
        for dimension, high, low in offline_cases:
            offline = [group(f'sort-{dimension}-{label}', 'DeviceGroupType_OutboundBySite', connect_host=host)
                       for label, host in (('a', high), ('z', low))]
            ordered = [row['name'] for row in reversed(offline)]
            c.reload_page('节点探针')
            c.row(ordered[0])
            for host, row in zip((high, low), offline):
                server = status(row['id'])['servers'][0]
                assert server[dimension] in host and server['ip_source'] == 'configured' and not server['online']
            sorts().select_by_value(dimension)
            c.wait(lambda: shown(ordered) == ordered)
            c.click('升序')
            c.wait(lambda: shown(ordered) == list(reversed(ordered)))
            c.click('降序')
        c.check(True, '实际采集的主机名及两组 IPv4/IPv6 配置地址分别验证升序和降序')

        sorts().select_by_value('boot')
        assert sorts().first_selected_option.get_attribute('value') == 'boot'
        sorts().select_by_value('manual')
        starting = shown()
        c.row_action(starting[1], '上移')
        c.wait(lambda: shown() == list(reversed(starting)))
        c.reload_page('节点探针')
        c.wait(lambda: shown() == list(reversed(starting)))
        assert sorts().first_selected_option.get_attribute('value') == 'manual'
        c.row_action(starting[1], '下移')
        c.wait(lambda: shown() == starting)
        c.check(True, '探针按设备组名称双向排序，手动上下移实际改动行顺序且刷新后保持')

        c.row_action(names[0], '本地备注')
        dialog({'note': 'coverage-local-probe-note'})
        c.wait(lambda: next(e for e in c.elements('main summary') if e.text == '探针偏好')).click()
        c.click('优先显示本地备注')
        c.row('coverage-local-probe-note')
        c.driver.find_element(By.LINK_TEXT, '紧凑视图').click()
        c.wait(lambda: driver.current_url.endswith('/nodes/compact'))
        c.text('实时更新已连接')
        c.row('coverage-local-probe-note')
        c.driver.find_element(By.LINK_TEXT, '详细视图').click()
        c.wait(lambda: driver.current_url.endswith('/nodes'))
        c.row('coverage-local-probe-note')
        summary = c.wait(lambda: next(e for e in c.elements('main summary') if e.text == '探针偏好'))
        if not summary.find_element(By.XPATH, '..').get_attribute('open'):
            summary.click()
        c.click('重置探针偏好')
        dialog()
        c.reload_page('节点探针')
        c.row(names[0])
        assert sorts().first_selected_option.get_attribute('value') == 'default'
        assert not any('coverage-local-probe-note' in row.text for row in c.elements('main tbody tr'))
        key = 'hyperrelay.console.probe.' + str(profile({'token': cfg['admin']})['id'])
        assert driver.execute_script('return localStorage.getItem(arguments[0]);', key) is None
        c.check(True, '紧凑拉取和详细推送都读取真实节点，恢复默认清除本地备注和排序')


def probe_pull_cadence():
    device = group('cadence', 'DeviceGroupType_AgentOnly')
    with run_node(device):
        visit(None, '/nodes/compact', '节点探针')
        c.row(device['name'])
        driver.execute_script('''
            window.coveragePulls = [];
            window.coverageHidden = false;
            Object.defineProperty(document, 'hidden', {configurable: true, get: () => window.coverageHidden});
            const send = WebSocket.prototype.send;
            WebSocket.prototype.send = function(message) {
                const result = send.call(this, message);
                if (message === 'pull' && this.url.endsWith('/status_ws_pull')) window.coveragePulls.push(performance.now());
                return result;
            };
        ''')
        c.wait(lambda: next(e for e in c.elements('main summary') if e.text == '探针偏好')).click()
        c.click('刷新间隔')
        original = [driver.find_element(By.NAME, key).get_attribute('value') for key in ('foreground','background')]
        c.field('foreground',1999)
        c.click('确认','dialog[open]')
        assert driver.find_element(By.NAME,'foreground').get_attribute('validationMessage')
        a.cancel()
        c.click('刷新间隔')
        c.field('background',2200.5)
        c.click('确认','dialog[open]')
        assert driver.find_element(By.NAME,'background').get_attribute('validationMessage')
        a.cancel()
        c.click('刷新间隔')
        assert [driver.find_element(By.NAME, key).get_attribute('value') for key in ('foreground','background')] == original
        dialog({'foreground': 2200, 'background': 4300})
        try:
            intervals = []
            for hidden, configured in ((False, 2200), (True, 4300), (False, 2200)):
                driver.execute_script('''
                    window.coveragePulls = [];
                    window.coverageHidden = arguments[0];
                    document.dispatchEvent(new Event('visibilitychange'));
                ''', hidden)
                sends = c.wait(lambda: driver.execute_script('return coveragePulls.length >= 3 && coveragePulls.slice(0, 3)'), timeout=15)
                steps = [round(sends[i + 1] - sends[i]) for i in (0, 1)]
                assert all(configured - 80 <= step <= configured + 1100 for step in steps), (configured, steps)
                intervals.append(steps)
                c.row(device['name'])
            c.check(True, f'模拟浏览器可见性变化，实测拉取 WebSocket 的前台、后台及恢复间隔：{intervals}')
            c.reload_page('节点探针')
            c.wait(lambda: next(e for e in c.elements('main summary') if e.text == '探针偏好')).click()
            c.click('刷新间隔')
            assert [driver.find_element(By.NAME, key).get_attribute('value') for key in ('foreground','background')] == ['2200','4300']
            a.cancel()
            c.check(True, 'M04-02 低界、分数和取消保持，保存实际改变 WebSocket 节奏且刷新后读回')
        finally:
            c.click('重置探针偏好')
            dialog()


def looking_glass_timeout():
    device = group('probe-ping', 'DeviceGroupType_AgentOnly')
    with run_node(device) as probe:
        visit(owner, '/looking_glass', '网络拨测')
        c.click('开始拨测')
        assert any(device['name'] in opt.text for opt in driver.find_element(By.NAME, 'handle').find_elements(By.TAG_NAME, 'option'))
        a.cancel()
        probe.send_signal(signal.SIGSTOP)
        try:
            c.click('开始拨测')
            rejects({'handle': f'node-{device["id"]}', 'target': cfg['target'].rsplit(':', 1)[0]}, message='超时')
        finally:
            probe.send_signal(signal.SIGCONT)
        time.sleep(3.1)
        c.click('刷新节点')
        c.click('开始拨测')
        dialog({'handle': f'node-{device["id"]}', 'target': cfg['target'].rsplit(':', 1)[0]})
        c.text(device['name'], '.result-text')
        c.check(True, '拨测等待真实节点超时，恢复节点后刷新和重试成功')
    c.wait(lambda: not status(device['id']).get('online'))
    c.click('刷新节点')
    c.wait(lambda: not c.elements('main button[disabled]') or '暂无可用' in driver.find_element(By.TAG_NAME, 'main').text)
    buttons = [button for button in c.elements('main button') if button.text == '开始拨测']
    if buttons and buttons[0].is_enabled():
        c.click('开始拨测')
        assert all(option.get_attribute('value') != f'node-{device["id"]}' for option in driver.find_element(By.NAME, 'handle').find_elements(By.TAG_NAME, 'option'))
        a.cancel()
    else:
        c.text('暂无可用的在线节点')
    c.check(True, '刷新节点移除已离线拨测选项')


def looking_glass_permissions():
    entitled = data('/admin/usergroup', 'PUT', {'name': prefix + '-probe-entitled'})
    request(f'/admin/user/{owner["id"]}', 'POST', {'group_id': entitled['id']})
    public = group('probe-public', 'DeviceGroupType_AgentOnly')
    private = group('probe-restricted', 'DeviceGroupType_AgentOnly', enable_for_gid=str(entitled['id']))
    target = cfg['target'].rsplit(':', 1)[0]
    path = '/user/devicegroup/looking_glass'
    payload = {'handle': f'node-{private["id"]}', 'target': target, 'method': 'ping'}
    users = (owner, other)
    read = lambda person: ({key: profile(person)[key] for key in ('plan_id', 'balance', 'traffic_used')},
                           rule_list(person))
    before = [read(person) for person in users]
    def sections():
        names = (public['name'], private['name'])
        return [row for row in c.elements('details.probe-group')
                if any(name in row.find_element(By.TAG_NAME, 'summary').text for name in names)]
    def section(device):
        return next((block for block in sections() if device['name'] in block.find_element(By.TAG_NAME, 'summary').text), None)
    def node_count(device, number):
        block = section(device)
        return block is not None and f'{number} 台在线' in block.find_element(By.TAG_NAME, 'summary').text
    with run_node(public):
        with run_node(private):
            for person, expected in ((owner, {public['name'], private['name']}), (other, {public['name']})):
                visit(person, '/looking_glass', '网络拨测')
                c.wait(lambda: len(sections()) == len(expected))
                for block in sections():
                    summary = block.find_element(By.TAG_NAME, 'summary')
                    assert any(name in summary.text for name in expected) and '1 台在线' in summary.text
                visible = data('/system/node/status', token=person['token'])
                assert {row['name'] for row in visible if row['name'].startswith(prefix) and row['online']} == expected
                c.click('折叠全部')
                assert all(block.get_dom_attribute('open') is None for block in sections())
                section(public).find_element(By.TAG_NAME, 'summary').click()
                assert section(public).get_dom_attribute('open') is not None
                assert sum(block.get_dom_attribute('open') is not None for block in sections()) == 1
                c.click('展开全部')
                assert all(block.get_dom_attribute('open') is not None for block in sections())
            forbidden = request(path, 'POST', payload, token=other['token'], success=False)
            assert forbidden['code'] != 0 and ('权限' in forbidden['msg'] or '不可' in forbidden['msg']), forbidden.get('msg')
            visit(owner, '/looking_glass', '网络拨测')
            c.click('开始拨测')
            c.field('handle', payload['handle'])
            c.click('确认', 'dialog[open]')
            assert driver.find_element(By.NAME, 'target').get_attribute('validationMessage')
            dialog({'target': target})
            c.text(private['name'], '.result-text')
            c.text('0% packet loss', '.result-text')
        c.wait(lambda: not status(private['id']).get('online'), timeout=22)
        c.click('刷新节点')
        c.wait(lambda: node_count(private, 0))
        time.sleep(3.1)
        denied = request(path, 'POST', payload, token=owner['token'], success=False)
        assert denied['code'] != 0 and any(word in denied['msg'] for word in ('未连接', '离线', '不在线')), denied.get('msg')
        with run_node(private):
            c.click('刷新节点')
            c.wait(lambda: node_count(private, 1))
    assert [read(person) for person in users] == before
    c.check(True, '05-01、05-02 两账号权限清单与 API 一致，单组展开及节点停启读回，空目标拦截、越权拒绝、合法 Ping 无丢包')


def edit_device(device, fields):
    visit(None, '/admin/device_group', '设备组管理')
    c.row_action(device['name'], '编辑')
    for name, value in fields.items():
        if name in {'allowed_out', 'allowed_in', 'enable_for_gid'}:
            selected = set(value.split(','))
            for checkbox in c.elements(f'dialog input[name={name}]'):
                wanted = checkbox.get_attribute('value') in selected
                if checkbox.is_selected() != wanted:
                    checkbox.click()
        else:
            c.field(name, value)
    c.confirm(timeout=35)
    return find_item('/admin/devicegroup', device['name'])


def echo(port):
    try:
        with socket.create_connection((cfg['runner_ip'], port), timeout=1) as stream:
            stream.sendall(b'coverage-real-stream\n')
            with stream.makefile('rb') as reply:
                return b'coverage-real-stream' in reply.readline(200)
    except OSError:
        return False


def chain_and_fallback():
    first, second = groups['exit'], groups['other-exit']
    entry = groups['entry']
    visit(None, '/admin/device_group', '设备组管理')
    c.click('新建设备组')
    name = prefix + '-chain'
    chain_config = {'chain': [{'gid': first['id'], 'mux': False}, {'gid': second['id'], 'mux': False}]}
    dialog({'name': name, 'type': 'DeviceGroupType_ChainOutbound', 'config': json.dumps(chain_config)})
    chain = find_item('/admin/devicegroup', name)
    assert json.loads(chain['config'])['chain'] == chain_config['chain']
    expected = edit_device(entry, {'allowed_out': str(chain['id'])})
    assert expected['allowed_out'] == str(chain['id'])
    c.check(True, '新版设备组表单创建链式出口并保存入口限制')
    name = prefix + '-denied-exit'
    fill_new_rule(owner, name, entry['id'], None, 'tcp', [cfg['target']], '')
    excluded = lambda: first['id'] not in {int(value) for option in Select(driver.find_element(
        By.CSS_SELECTOR, 'dialog[open] select[aria-label="出口设备组"]')).options
        if (value := option.get_attribute('value')).isdigit()}
    assert excluded()
    a.cancel()
    response = request('/user/forward', 'POST', {'name': name, 'device_group_in': entry['id'], 'device_group_out': first['id'],
                       'protocol': 'tcp', 'dest': [cfg['target']]}, owner['token'], success=False)
    assert response['code'] != 0 and '不在允许列表中' in response['msg']
    assert all(item['name'] != name for item in rule_list(owner))
    c.check(True, '改用不在白名单的出口时，真实后端拒绝规则且不保存')

    # Exercise a real chain and then a regular exit with configured failover.
    with run_node(entry), run_node(second, 28972), run_node(first, 28971):
        rule = click_named_rule(owner, prefix + '-chain-rule', entry['id'], chain['id'], 'tcp', [cfg['target']], 19422)
        c.wait(lambda: echo(rule['listen_port']), timeout=36)
        c.check(True, '两跳链式出口真实转发 TCP')
    second = edit_device(second, {'allowed_in': str(entry['id'])})
    first = edit_device(first, {'fallback_group': second['id'], 'down_sec': 20, 'allowed_in': str(entry['id'])})
    entry = edit_device(entry, {'allowed_out': f'{first["id"]},{second["id"]},{chain["id"]}'})
    assert first['fallback_group'] == second['id'] and first['allowed_in'] == second['allowed_in'] == str(entry['id'])
    denied = group('denied-entry', 'DeviceGroupType_Inbound', port_range='19540-19549', config={'direct_policy': 1})
    name = prefix + '-denied-ingress'
    fill_new_rule(owner, name, denied['id'], None, 'tcp', [cfg['target']], '')
    assert excluded()
    a.cancel()
    response = request('/user/forward', 'POST', {'name': name, 'device_group_in': denied['id'], 'device_group_out': first['id'],
                       'protocol': 'tcp', 'dest': [cfg['target']]}, owner['token'], success=False)
    assert response['code'] != 0 and '无权使用该出口' in response['msg']
    assert all(item['name'] != name for item in rule_list(owner))
    c.check(True, '从不在白名单的入口提交时，真实后端拒绝规则且不保存')
    with run_node(entry), run_node(second, 28972):
        with run_node(first, 28971):
            rule = click_named_rule(owner, prefix + '-fallback-rule', entry['id'], first['id'], 'tcp', [cfg['target']], 19423)
            c.wait(lambda: echo(rule['listen_port']), timeout=30)
        c.wait(lambda: not status(first['id']).get('online'))
        c.wait(lambda: echo(rule['listen_port']), timeout=45)
        assert next(item for item in rule_list(owner) if item['id'] == rule['id'])['device_group_out'] == first['id']
    c.check(True, '备用出口和允许入口从新版表单保存，主出口下线后实际转发恢复')


def chain_editor_runtime():
    control = Path(os.environ['HYPERRELAY_CHAIN_CONTROL'])
    peers = os.environ['HYPERRELAY_CHAIN_PEERS'].split(',')
    assert control.is_dir() and len(peers) == len(set(peers)) == 3

    @contextlib.contextmanager
    def start_peer(index, device, port):
        instruction = control / f'{index}.json'
        stop = control / f'{index}.stop'
        pending = instruction.with_suffix('.pending')
        with open(pending, 'x', opener=lambda name, flags: os.open(name, flags, 0o600)) as output:
            json.dump({'token': device['token'], 'port': port}, output)
        pending.replace(instruction)
        try:
            c.wait(lambda: status(device['id']).get('online'), timeout=40)
            yield stop.touch
        finally:
            stop.touch()

    nodes = []
    for index, host in enumerate(peers):
        port = 30590 + index
        device = group(f'editable-chain-hop-{index}', 'DeviceGroupType_OutboundBySite',
                       config={'protocol': 'quic'}, connect_host=f'{host}:{port}')
        nodes.append((device, port))
    names = [node[0]['id'] for node in nodes]
    primary, secondary, alternate = names
    entry = groups['entry']
    label, rule_name, port = prefix + '-ordered-outbound', prefix + '-editable-chain-flow', 19412

    def hops():
        return [Select(item) for item in c.elements('dialog[open] select[name=chain_gid]')]

    def add(identity):
        c.click('添加链路节点', 'dialog[open]')
        hops()[-1].select_by_value(str(identity))

    def read():
        device = find_item('/admin/devicegroup', label)
        return json.loads(device['config'])['chain']

    def open_editor():
        visit(None, '/admin/device_group', '设备组管理')
        c.row_action(label, '编辑')
        c.text('链式出口节点', 'dialog[open]')
        saved = read()
        current = [int(item.first_selected_option.get_attribute('value')) for item in hops()]
        assert current == [hop['gid'] for hop in saved], (current, saved)
        current_mux = [item.first_selected_option.get_attribute('value') == 'true'
                       for item in map(Select, c.elements('dialog[open] select[name=chain_mux]'))]
        assert current_mux == [hop['mux'] for hop in saved], (current_mux, saved)

    def check_rows(expected):
        assert read() == [{'gid': gid, 'mux': mux} for gid, mux in expected]
        rows = [[index + 1, gid, expected[index + 1][0] if index + 1 < len(expected) else 0, int(mux)]
                for index, (gid, mux) in enumerate(expected)]
        assert fixture_read('chain_rows', {'group_id': chain['id']}) == rows

    def confirm(expected):
        def downstream(gids):
            return dict(zip([entry['id'], *gids], [*gids, 0], strict=True))
        old_links = downstream([hop['gid'] for hop in read()])
        new_links = downstream([gid for gid, _ in expected])
        changed = {gid: f'/admin/devicegroup/{gid}/rule_status' for gid in old_links.keys() | new_links.keys()
                   if old_links.get(gid, 0) != new_links.get(gid, 0)}
        versions = {gid: data(path)['applied_version'] for gid, path in changed.items()}
        dialog()
        check_rows(expected)
        for gid, path in changed.items():
            try:
                c.wait(lambda: data(path)['applied_version'] > versions[gid], timeout=25)
            except TimeoutException as error:
                raise AssertionError(f'节点 #{gid} 未确认已修改的下一跳') from error
        c.wait(lambda: probe_rule_socket(port, 'tcp'), timeout=34)

    visit(None, '/admin/device_group', '设备组管理')
    c.click('新建设备组')
    c.field('name', label)
    c.field('type', 'DeviceGroupType_ChainOutbound')
    add(primary)
    add(secondary)
    dialog()
    chain = find_item('/admin/devicegroup', label)
    check_rows([(primary, False), (secondary, False)])
    with contextlib.ExitStack() as cleanup:
        cleanup.enter_context(run_node(entry))
        stop_peer = [cleanup.enter_context(start_peer(index, *node)) for index, node in enumerate(nodes)]
        rule = click_named_rule(owner, rule_name, entry['id'], chain['id'], 'tcp', [cfg['target']], port)
        c.wait(lambda: probe_rule_socket(port, 'tcp'), timeout=34)
        open_editor()
        old = read()
        duplicate = next(option for option in hops()[-1].options if option.get_attribute('value') == str(primary))
        assert duplicate.get_dom_attribute('disabled') is not None, '另一跳已选出口仍可选'
        hops()[1].select_by_value(str(alternate))
        a.cancel()
        assert read() == old
        open_editor()
        hops()[1].select_by_value(str(alternate))
        confirm([(primary, False), (alternate, False)])
        open_editor()
        add(secondary)
        confirm([(primary, False), (alternate, False), (secondary, False)])
        open_editor()
        down = [button for button in c.elements('dialog[open] button') if button.text == '下移']
        down[0].click()
        mux = c.elements('dialog[open] select[name=chain_mux]')
        Select(mux[0]).select_by_value('true')
        confirm([(alternate, True), (primary, False), (secondary, False)])
        open_editor()
        remove = [button for button in c.elements('dialog[open] button') if button.text == '移除节点']
        remove[-1].click()
        confirm([(alternate, True), (primary, False)])
        open_editor()
        up = [button for button in c.elements('dialog[open] button') if button.text == '上移']
        up[1].click()
        confirm([(primary, False), (alternate, True)])
        open_editor()
        down = [button for button in c.elements('dialog[open] button') if button.text == '下移']
        down[0].click()
        confirm([(alternate, True), (primary, False)])
        open_editor()
        rejected = read()
        rejects({'config': '{'}, message='JSON')
        assert read() == rejected
        open_editor()
        duplicated = {'chain': [{'gid': alternate, 'mux': False}, {'gid': alternate, 'mux': True}]}
        rejects({'config': json.dumps(duplicated)})
        assert read() == rejected
        open_editor()
        c.field('config', json.dumps({'chain': [{'gid': alternate, 'mux': False}, {'gid': primary, 'mux': False}]}))
        confirm([(alternate, False), (primary, False)])
        open_editor()
        a.cancel()
        participants = '/admin/devicegroup/' + str(entry['id']) + '/rule_status'
        version = data(participants)['applied_version']
        stop_peer[2]()
        c.wait(lambda: not status(alternate).get('online'))
        c.wait(lambda: not probe_rule_socket(port, 'tcp'), timeout=30)
        diagnosis_path = f'/user/forward/{rule["id"]}/diagnose'
        c.wait(lambda: any('未同步' in item or '下发异常' in item or '暂停' in item
                           for item in data(diagnosis_path, token=owner['token'])['backend']), timeout=25)
        existing = next(item for item in rule_list(owner) if item['id'] == rule['id'])
        assert existing['device_group_out'] == chain['id'] and data(participants)['reported_version'] >= version
        c.check(True, '13-04、M13-04 真增删移替换已有链路和 Mux，JSON 修改、重复与破损拒绝，完整路径回显，活跃跳下线后停止并具诊断状态')


def outbound_protocol_and_permissions():
    def port():
        with socket.socket() as reserved:
            reserved.bind(('', 0))
            return reserved.getsockname()[1]
    primary_port, backup_port = port(), port()
    primary = group('protocol-primary', 'DeviceGroupType_OutboundBySite',
                    connect_host=f'{cfg["runner_ip"]}:{primary_port}', config={'protocol': 'quic'})
    backup = group('protocol-backup', 'DeviceGroupType_OutboundBySite',
                   connect_host=f'{cfg["runner_ip"]}:{backup_port}', config={'protocol': 'quic'})
    inbound = groups['next-entry']
    rule_name, exposed = prefix + '-protocol-runtime', 19434
    def exchange():
        c.wait(lambda: probe_rule_socket(exposed, 'tcp') and probe_rule_socket(exposed, 'udp'), timeout=35)
    identity = None
    for protocol in ('quic', 'tls_simple', 'tls', 'ws', 'http'):
        primary = edit_device(primary, {'admin_protocol': protocol})
        assert json.loads(primary['config'])['protocol'] == protocol
        private = protocol in ('ws', 'http')
        with run_node(inbound, private_transports=private), run_node(primary, primary_port, private_transports=private):
            if identity is None:
                identity = click_named_rule(owner, rule_name, inbound['id'], primary['id'], 'all', [cfg['target']], exposed)['id']
            exchange()
            current = next(item for item in rule_list(owner) if item['id'] == identity)
            assert current['device_group_in'] == inbound['id'] and current['device_group_out'] == primary['id']
            c.check(True, f'13-03 浏览器保存协议 {protocol}，Node 重新接入，TCP/UDP 实包回显')

    allowed = data('/admin/usergroup', 'PUT', {'name': prefix + '-out-allowed'})
    request(f'/admin/user/{owner["id"]}', 'POST', {'group_id': allowed['id']})
    primary = edit_device(primary, {'admin_protocol': 'quic', 'allowed_in': str(inbound['id']),
        'enable_for_gid': str(allowed['id']), 'down_sec': 5, 'fallback_group': backup['id']})
    assert primary['allowed_in'] == str(inbound['id']) and primary['enable_for_gid'] == str(allowed['id'])
    assert primary['down_sec'] == 5 and primary['fallback_group'] == backup['id']
    for person in (owner, other):
        permitted = person == owner
        name = prefix + '-check-catalogue-permission'
        fill_new_rule(person, name, inbound['id'], None, 'tcp', [cfg['target']], exposed + 1)
        field = Select(driver.find_element(By.CSS_SELECTOR, 'dialog[open] select[aria-label="出口设备组"]'))
        assert (str(primary['id']) in {item.get_attribute('value') for item in field.options}) is permitted
        a.cancel()
    with run_node(inbound), run_node(backup, backup_port) as reserve:
        with run_node(primary, primary_port):
            exchange()
        c.wait(lambda: not status(primary['id']).get('online'))
        exchange()
        with run_node(primary, primary_port):
            reserve.terminate()
            c.wait(lambda: not status(backup['id']).get('online'))
            exchange()
            primary = edit_device(primary, {'allowed_in': '', 'enable_for_gid': '', 'fallback_group': 0})
            assert primary['allowed_in'] == primary['enable_for_gid'] == '' and primary['fallback_group'] == 0
            exchange()
            new = click_named_rule(other, prefix + '-out-now-authorized', inbound['id'], primary['id'], 'all', [cfg['target']], exposed + 1)
            c.wait(lambda: probe_rule_socket(new['listen_port'], 'tcp') and probe_rule_socket(new['listen_port'], 'udp'), timeout=27)
    c.check(True, '13-03、M13-03 出口入口配对、用户组限制、协议、下线阈值和备用读回，真实停启接管，清空后原拒绝用户的新规则实际 TCP/UDP 回显')


def personal_tunnel_fallback_runtime():
    first = fixtures_tunnel(owner, 'personal-fallback-primary')
    second = fixtures_tunnel(owner, 'personal-fallback-backup')
    threshold = 22
    note = '备用切换真实验收'

    def read_device(device):
        return next(row for row in data('/user/devicegroup', token=owner['token']) if row['id'] == device['id'])

    groups_with_ports = {}
    for device in (second, first):
        with socket.socket() as reserved:
            reserved.bind(('', 0))
            port = reserved.getsockname()[1]
        visit(owner, '/device_group', '设备组与单端隧道')
        c.row_action(device['name'], '编辑')
        fields = {'connect_host': f'{cfg["runner_ip"]}:{port}', 'down_sec': threshold, 'note': note,
                  'config': '{"protocol":"quic"}'}
        if device == first:
            fields['fallback_group'] = second['id']
        dialog(fields)
        c.wait(lambda: read_device(device)['down_sec'] == threshold)
        saved = read_device(device)
        assert saved['connect_host'] == fields['connect_host'] and saved['note'] == note
        assert json.loads(saved['config'])['protocol'] == 'quic'
        if device == first:
            assert saved['fallback_group'] == second['id']
        groups_with_ports[device['id']] = (saved, port)
    entry = groups['next-entry']
    port = 19435
    with run_node(entry), run_node(*groups_with_ports[second['id']]), run_node(*groups_with_ports[first['id']]) as primary:
        click_named_rule(owner, prefix + '-private-failover-rule', entry['id'], first['id'], 'all', [cfg['target']], port)
        c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=30)
        assert status(first['id']).get('online')
        primary.send_signal(signal.SIGSTOP)
        start = time.monotonic()
        time.sleep(3)
        assert status(first['id']).get('online')
        c.wait(lambda: not status(first['id']).get('online'), timeout=30)
        delay = time.monotonic() - start
        assert threshold - 7 < delay < threshold + 8, delay
        c.wait(lambda: probe_rule_socket(port, 'tcp') and probe_rule_socket(port, 'udp'), timeout=35)
        visit(owner, '/device_group', '设备组与单端隧道')
        c.row_action(first['name'], '编辑')
        dialog({'fallback_group': 0})
        c.wait(lambda: read_device(first)['fallback_group'] == 0)
        final = read_device(first)
        assert final['note'] == note and json.loads(final['config'])['protocol'] == 'quic'
        c.wait(lambda: not probe_rule_socket(port, 'tcp') and not probe_rule_socket(port, 'udp'), timeout=24)
    c.check(True, f'M03-02 个人单端阈值 {threshold} 秒，保留 TCP 控制连接并暂停主 Node 后 {delay:.1f} 秒转离线，备用接管 TCP/UDP，清空备用后实际停转，协议和备注保留')


def weight_zero_routing():
    port = 28977
    entry = group('weight-entry', 'DeviceGroupType_Inbound', port_range='19450-19459')
    outlet = group('weight-exit', 'DeviceGroupType_OutboundBySite', connect_host=f'{cfg["runner_ip"]}:{port}',
                   config={'protocol': 'quic'})
    with run_node(entry), run_node(outlet, port):
        rule = click_named_rule(owner, prefix + '-weight-rule', entry['id'], outlet['id'], 'tcp', [cfg['target']], 19450)
        c.wait(lambda: echo(rule['listen_port']), timeout=30)
        visit(None, '/nodes', '节点探针')
        c.row_action(outlet['name'], '权重')
        previous = int(driver.find_element(By.NAME,'value').get_attribute('value'))
        c.field('value',0)
        a.cancel()
        assert status(outlet['id'])['servers'][0]['weight'] == previous
        c.row_action(outlet['name'], '权重')
        dialog({'value': 0})
        assert status(outlet['id'])['servers'][0]['weight'] == 0
        driver.find_element(By.LINK_TEXT, '紧凑视图').click()
        c.row_action(outlet['name'], '权重')
        assert driver.find_element(By.NAME,'value').get_attribute('value') == '0'
        a.cancel()
        driver.find_element(By.LINK_TEXT, '详细视图').click()
        c.check(True, '出口权重在探针界面保存为 0，Master 遥测立即读回')
        deadline = time.monotonic() + 24
        while time.monotonic() < deadline and echo(rule['listen_port']):
            time.sleep(1)
        routes_at_zero = echo(rule['listen_port'])
        c.row_action(outlet['name'], '权重')
        restored = 7 if previous != 7 else 6
        dialog({'value': restored})
        assert status(outlet['id'])['servers'][0]['weight'] == restored
        c.wait(lambda: echo(rule['listen_port']),timeout=25)
        c.check(True, '取消写零保持原权重；恢复非零后节点值正确且 TCP 可继续转发')
        assert not routes_at_zero, '出口权重为 0 后仍接受新的 TCP 连接'
        c.check(True, '权重为 0 的唯一出口停止接收新转发连接')


def probe_kick_and_remove():
    first = group('kick-cancel','DeviceGroupType_AgentOnly')
    protected = group('kick-keep','DeviceGroupType_AgentOnly')
    offline = group('kick-offline','DeviceGroupType_AgentOnly')
    read = lambda: {row['id']:row for row in data('/admin/devicegroup')}
    def removed_or_hidden(device):
        row = read().get(device['id'])
        return row is None or row['hide_status'] == 1
    with run_node(first),run_node(protected):
        visit(None,'/nodes','节点探针')
        c.row_action(first['name'],'断开')
        a.cancel()
        assert status(first['id'])['online'] and status(protected['id'])['online']
        assert read()[first['id']]['hide_status'] == 0
        c.row_action(first['name'],'断开')
        dialog()
        assert removed_or_hidden(first) and status(protected['id'])['online']
        assert read()[protected['id']]['hide_status'] == 0
        c.row_action(offline['name'],'删除离线')
        a.cancel()
        assert read()[offline['id']]['hide_status'] == 0
        c.row_action(offline['name'],'删除离线')
        dialog()
        assert removed_or_hidden(offline) and status(protected['id'])['online']
        c.reload_page('节点探针')
        c.row(protected['name'])
        assert not any(offline['name'] in row.text for row in c.elements('tbody tr.resource-row'))
    c.check(True, '断开在线与删除单个离线分别取消和确认，读回目标已移除或隐藏，另一在线节点保持')


def events(chat):
    fixture = urllib.request.Request(cfg['bot_url'] + '/events', headers={'X-Fixture-Key': cfg['fixture_key']})
    with urllib.request.urlopen(fixture, timeout=10) as response:
        return [row['text'] for row in json.load(response) if row['chat_id'] == chat]


def configure_bot(enabled=True, polling=False):
    visit(None, '/admin/push_settings', '推送设置')
    a.config_form('Telegram Bot', {'enable': enabled, 'token': cfg['bot_token'], 'api_base_url': cfg['bot_url'],
                                   'webhook_url': '' if polling else c.ROOT + '/api/v1/guest/telegram/webhook',
                                   'webhook_secret': cfg['bot_secret']})
    assert kv('telegram-bot-config')['enable'] is enabled


def bind(person, chat, denied=False):
    origin = c.ROOT
    if denied:
        driver.execute_cdp_cmd('Browser.resetPermissions', {})
        driver.execute_cdp_cmd('Browser.setPermission', {'permission': {'name': 'clipboard-write', 'allowWithoutSanitization': False},
                                                        'setting': 'denied', 'origin': origin})
    try:
        visit(person, '/userinfo', '个人资料')
        c.click('绑定 Telegram')
        dialog()
        if denied:
            c.text('请选中并复制绑定指令', '[role=status]')
        command = c.wait(lambda: next((control.get_attribute('value') for control in c.elements('main input[readonly]')
                                      if control.get_attribute('value').startswith('/bind ')), None))
        webhook = urllib.request.Request(c.ROOT + '/api/v1/guest/telegram/webhook', method='POST',
            data=json.dumps({'message': {'from': {'id': chat}, 'chat': {'id': chat, 'type': 'private'}, 'text': command}}).encode(),
            headers={'Content-Type': 'application/json', 'X-Telegram-Bot-Api-Secret-Token': cfg['bot_secret']})
        with urllib.request.urlopen(webhook, context=c.SSL, timeout=12) as reply:
            assert json.load(reply)['ok']
        c.wait(lambda: profile(person)['telegram_id'] == chat)
        c.wait(lambda: any('关联成功' in event for event in events(chat)))
        if denied:
            c.check(True, '实际拒绝浏览器剪贴板权限后仍可手动取得指令并完成绑定')
    finally:
        if denied:
            driver.execute_cdp_cmd('Browser.resetPermissions', {})
            driver.execute_cdp_cmd('Browser.grantPermissions', {'origin': c.ROOT, 'permissions': ['clipboardReadWrite', 'clipboardSanitizedWrite']})


def personal_settings(person, event, mode, selected=''):
    visit(person, '/userinfo', '个人资料')
    c.click('编辑通知')
    dialog({'msg_type': event, 'mode': mode, **({'list': selected} if event == 'device_offline' and mode == 2 else {})}, '保存')


def telegram_polling():
    configure_bot(polling=True)
    c.text('Bot 通过轮询接收消息')
    assert not kv('telegram-bot-config').get('webhook_url')
    chat = 91812008
    person = actor('polling-bind')
    visit(person, '/userinfo', '个人资料')
    c.click('绑定 Telegram')
    dialog()
    command = c.wait(lambda: next((control.get_attribute('value') for control in c.elements('main input[readonly]')
                                  if control.get_attribute('value').startswith('/bind ')), None))
    for number, text in enumerate(('/bind', command), start=time.time_ns() // 1_000_000):
        update = {'update_id': number, 'message': {'text': text, 'from': {'id': chat},
                                                  'chat': {'id': chat, 'type': 'private'}}}
        req = urllib.request.Request(cfg['bot_url'] + '/updates', data=json.dumps(update).encode(),
                  headers={'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key']})
        with urllib.request.urlopen(req, timeout=12) as reply:
            assert json.load(reply)['ok']
    try:
        c.wait(lambda: profile(person)['telegram_id'] == chat, timeout=18)
        c.wait(lambda: 'Telegram 关联成功。' in events(chat), timeout=18)
        assert any('一次性 Telegram 绑定指令' in text for text in events(chat))
        time.sleep(4)
        assert events(chat).count('Telegram 关联成功。') == 1
        c.reload_page('个人资料')
        c.text('已绑定')
        c.check(True, 'Webhook 留空后真实 Master 轮询 Bot，裸命令提示及一次性绑定成功，重复轮询不重投')
    finally:
        configure_bot()


def bot_configuration_changes():
    config_key = 'telegram-bot-config'
    original = kv(config_key)
    path = '/admin/kv/' + config_key
    endpoint = c.ROOT + '/api/v1/guest/telegram/webhook'
    alternate_token = cfg['bot_token'] + '_acceptance_alt'
    secret = 'coverage_alternate_' + os.urandom(18).hex()
    person = actor('edited-telegram-path')
    chat = 94770000 + person['id']
    variant_url = cfg['bot_url'] + '/qa-alternate'
    def form():
        visit(None, '/admin/push_settings', '推送设置')
        return a.section('Telegram Bot')
    def save(name, value, use_auto_fill=False):
        scope = form()
        current = kv(config_key)
        control = next(iter(c.elements(scope + f' [name="{name}"]')))
        if name == 'enable':
            assert control.is_selected() is current[name]
        else:
            assert control.get_attribute('value') == current[name]
        if use_auto_fill:
            c.click('自动填充 Webhook', scope)
            assert control.get_attribute('value') == endpoint
        c.field(name, value, scope)
        c.click('保存', scope)
        a.cancel()
        assert kv(config_key) == current
        c.click('保存', scope)
        dialog()
        assert kv(config_key) == {**current, name: value}
    def callback(text, credential):
        webhook = urllib.request.Request(endpoint + '?acceptance=edited', method='POST',
            data=json.dumps({'message': {'from': {'id': chat}, 'chat': {'id': chat, 'type': 'private'}, 'text': text}}).encode(),
            headers={'Content-Type': 'application/json', 'X-Telegram-Bot-Api-Secret-Token': credential})
        try:
            with urllib.request.urlopen(webhook, context=c.SSL, timeout=12) as response:
                return response.status
        except urllib.error.HTTPError as error:
            return error.code
    def alternate_events():
        fixture = urllib.request.Request(cfg['bot_url'] + '/events', headers={'X-Fixture-Key': cfg['fixture_key']})
        with urllib.request.urlopen(fixture, timeout=10) as response:
            return [event['text'] for event in json.load(response) if event['chat_id'] == chat and event['alternate']]
    try:
        configure_bot()
        save('enable', False)
        save('enable', True)
        save('token', alternate_token)
        save('webhook_url', endpoint + '?acceptance=edited', use_auto_fill=True)
        save('webhook_secret', secret)
        save('api_base_url', variant_url)
        assert callback('/bind', cfg['bot_secret']) in (401, 403)
        assert callback('/bind', secret) == 200
        c.wait(lambda: any('一次性 Telegram 绑定指令' in text for text in alternate_events()), timeout=20)
        save('webhook_url', '')
        visit(person, '/userinfo', '个人资料')
        c.click('绑定 Telegram')
        dialog()
        command = c.wait(lambda: next((item.get_attribute('value') for item in c.elements('main input[readonly]')
                                      if item.get_attribute('value').startswith('/bind ')), None))
        update = {'update_id': time.time_ns() // 1_000_000, 'message': {'text': command, 'from': {'id': chat},
                  'chat': {'id': chat, 'type': 'private'}}}
        update_address = cfg['bot_url'] + '/updates'
        for _ in range(2):
            inbox = urllib.request.Request(update_address, data=json.dumps(update).encode(), headers={
                'Content-Type': 'application/json', 'X-Fixture-Key': cfg['fixture_key'],
            })
            with urllib.request.urlopen(inbox, timeout=10) as status_reply:
                assert status_reply.status == 200
        c.wait(lambda: profile(person)['telegram_id'] == chat, timeout=24)
        c.wait(lambda: alternate_events().count('Telegram 关联成功。') == 1, timeout=24)
        time.sleep(4)
        assert alternate_events().count('Telegram 关联成功。') == 1
        c.check(True, 'M19-01 五项旧值、取消、保存后逐项读回，自动填充后手工修正，旧密钥拒绝，新地址和令牌经受控回调与真实轮询，重复绑定只通知一次')
    finally:
        request(path, 'PUT', original)


def binding_challenge_age():
    configure_bot()
    visit(None,'/admin/push_settings','推送设置')
    c.reload_page('推送设置')
    assert kv('telegram-bot-config')['webhook_url'] == c.ROOT+'/api/v1/guest/telegram/webhook'
    valid, stale = (actor(label) for label in ('active-bind','expired-bind'))
    chat, expired_chat = 94000000 + valid['id'] * 3, 94000000 + stale['id'] * 3

    def challenge(person):
        visit(person,'/userinfo','个人资料')
        c.click('绑定 Telegram')
        dialog()
        command = c.wait(lambda: next((field.get_attribute('value') for field in c.elements('main input[readonly]')
                                      if field.get_attribute('value').startswith('/bind ')),None))
        assert driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])') == command
        return command

    def callback(text, recipient, secret=None):
        request = urllib.request.Request(c.ROOT+'/api/v1/guest/telegram/webhook',method='POST',
            data=json.dumps({'message':{'text':text,'from':{'id':recipient},
                'chat':{'id':recipient,'type':'private'}}}).encode(),
            headers={'Content-Type':'application/json',
                     'X-Telegram-Bot-Api-Secret-Token':cfg['bot_secret'] if secret is None else secret})
        try:
            with urllib.request.urlopen(request,context=c.SSL,timeout=12) as reply:
                assert json.load(reply)['ok'] is True
                return reply.status
        except urllib.error.HTTPError as reply:
            return reply.code

    expired_command = challenge(stale)
    expiry = time.monotonic() + 301
    active = challenge(valid)
    assert callback(active,chat,'wrong-lab-secret') == 403
    assert not profile(valid)['telegram_id']
    assert callback('/bind',chat) == 200
    c.wait(lambda: any('一次性 Telegram 绑定指令' in message for message in events(chat)))
    assert callback(active,chat) == 200
    c.wait(lambda: profile(valid)['telegram_id'] == chat)
    c.wait(lambda: 'Telegram 关联成功。' in events(chat))
    assert callback(active,chat) == 200
    c.check(True,'真实 Webhook 错密钥 403，裸命令提示，有效命令正确绑定，已提交重复命令')

    while time.monotonic() < expiry:
        time.sleep(min(30,max(0,expiry-time.monotonic())))
    assert callback(expired_command,expired_chat) == 200
    assert not profile(stale)['telegram_id'] and not events(expired_chat)
    assert events(chat).count('Telegram 关联成功。') == 1
    visit(valid,'/userinfo','个人资料')
    c.click('解绑 Telegram')
    dialog()
    assert not profile(valid)['telegram_id']
    assert callback(active,chat) == 200 and not profile(valid)['telegram_id']
    c.check(True,'浏览器生成的指令自然超过 5 分钟后实投无绑定；同指令重放无重复通知，解绑后旧指令不能恢复')


def offline_policy(ids, grace=8):
    request('/admin/kv/device-offline-notify-config', 'PUT', {'groups': {str(group_id): {
        'enable_offline_node_time': True, 'offline_node_time': grace,
    } for group_id in ids}})


def profile_notifications():
    configure_bot()
    chat = 91812001
    bind(owner, chat, denied=True)
    personal_settings(owner, 'balance', 1)
    chosen = fixtures_tunnel(owner, 'notify-chosen')
    omitted = fixtures_tunnel(owner, 'notify-omitted')
    personal_settings(owner, 'device_offline', 2, str(chosen['id']))
    saved = data('/user/notification/settings', token=owner['token'])
    assert any(item['msg_type'] == 'device_offline' and item['mode'] == 2 and item['list'] == str(chosen['id']) for item in saved)
    offline_policy([chosen['id'], omitted['id']])
    with run_node(omitted, 28974):
        pass
    with run_node(chosen, 28973):
        pass
    c.wait(lambda: any(chosen['name'] in line and '离线' in line for line in events(chat)), timeout=25)
    assert not any(omitted['name'] in line for line in events(chat))
    c.check(True, '个人指定设备实际投递选中节点并过滤未选节点')

    visit(owner, '/userinfo', '个人资料')
    c.click('解绑 Telegram')
    dialog()
    c.text('尚未绑定 Telegram')
    assert not profile(owner)['telegram_id']
    prior = len(events(chat))
    adjustment = adjustment_form(owner, '0.37', prefix + '-unbound-event')
    visit(None, '/admin/orders', '订单管理')
    c.click('手工记账')
    preview_adjustment(adjustment)
    dialog()
    c.row(adjustment['message'])
    time.sleep(2)
    assert len(events(chat)) == prior
    c.check(True, '普通用户实际解绑后，余额事件成功入账但停止通知')


def push_scope(mode, selected=None, save=True):
    visit(None, '/admin/push_settings', '推送设置')
    scope = a.section('Telegram 通知范围') + ' form'
    c.field('updown', mode, scope)
    for checkbox in c.elements(scope + ' input[name=device]'):
        wanted = selected is not None and checkbox.get_attribute('value') == str(selected)
        if checkbox.is_selected() != wanted:
            checkbox.click()
    c.click('保存通知范围', scope)
    if save:
        dialog()
    else:
        a.cancel()


def push_preferences():
    configure_bot()
    actor = {'token': cfg['admin']}
    chat = 91812002
    bind(actor, chat)
    device = group('push-event', 'DeviceGroupType_AgentOnly')
    offline_policy([device['id']])
    push_scope(1, device['id'])
    push_scope(0, save=False)
    stored = data('/user/notification/settings')
    assert any(item['msg_type'] == 'updown' and item['mode'] == 1 and item['list'] == str(device['id']) for item in stored)
    with run_node(device):
        pass
    c.wait(lambda: any(device['name'] in line and '离线' in line for line in events(chat)), timeout=26)
    c.check(True, '推送范围取消保存后，旧白名单仍实际投递')

    push_scope(1)
    stored = data('/user/notification/settings')
    assert any(item['msg_type'] == 'updown' and item['mode'] == 1 and item['list'] == '' for item in stored)
    previous = len(events(chat))
    with run_node(device):
        time.sleep(2)
    time.sleep(11)
    assert len(events(chat)) == previous
    c.check(True, '空白名单数据保存且真实节点上下线后没有投递')
    push_scope(1, device['id'])
    configure_bot(False)
    with run_node(device):
        time.sleep(2)
    time.sleep(11)
    assert len(events(chat)) == previous
    c.check(True, '禁用 Bot 时已订阅设备上下线也不投递')
    configure_bot()


def receipt_and_blacklist():
    configure_bot()
    admin = {'token': cfg['admin']}
    subject = group('blacklist-blocked', 'DeviceGroupType_AgentOnly')
    visible = group('blacklist-allowed', 'DeviceGroupType_AgentOnly')
    root_chat = 92000000 + subject['id'] * 5
    first_chat, second_chat = root_chat + 1, root_chat + 2
    if profile(admin)['telegram_id']:
        visit(admin, '/userinfo', '个人资料')
        c.click('解绑 Telegram')
        dialog()
    bind(admin, root_chat)
    bind(owner, first_chat)
    visit(owner, '/userinfo', '个人资料')
    c.click('解绑 Telegram')
    a.cancel()
    assert profile(owner)['telegram_id'] == first_chat
    c.click('解绑 Telegram')
    dialog()
    assert not profile(owner)['telegram_id']
    bind(owner, second_chat)
    assert profile(owner)['telegram_id'] == second_chat
    c.check(True, 'M09-05 真实解绑取消保留原会话，确认后换另一受控会话绑定')
    personal_settings(owner, 'order_paid', 1)
    original_personal = data('/user/notification/settings', token=owner['token'])

    def settings():
        return {(row['channel'], row['msg_type']):(row['mode'],row['list'])
                for row in data('/user/notification/settings')}

    def scope():
        visit(None, '/admin/push_settings', '推送设置')
        return a.section('Telegram 通知范围') + ' form'

    pending = scope()
    before = settings()
    c.field('income',2,pending)
    c.field('updown',1,pending)
    search = c.wait(lambda: next(iter(c.elements(pending+' input[type=search]')),None))
    search.send_keys(visible['name'])
    checkbox = c.wait(lambda: next(iter(c.elements(pending+' input[name=device]')),None))
    assert checkbox.get_attribute('value') == str(visible['id'])
    checkbox.click()
    c.click('保存通知范围',pending)
    a.cancel()
    assert settings() == before

    pending = scope()
    c.field('income',2,pending)
    c.field('updown',2,pending)
    for checkbox in c.elements(pending+' input[name=device]:checked'):
        checkbox.click()
    search = c.wait(lambda: next(iter(c.elements(pending+' input[type=search]')),None))
    search.send_keys('#'+str(subject['id']))
    selector = f'{pending} input[name=device][value="{subject["id"]}"]'
    checkbox = c.wait(lambda: next(iter(c.elements(selector)),None))
    checkbox.click()
    checkbox.click()
    assert not checkbox.is_selected()
    checkbox.click()
    c.click('保存通知范围',pending)
    dialog()
    active = settings()
    assert active[(0,'income')] == (2,'')
    assert active[(0,'updown')] == (2,str(subject['id']))

    offline_policy([subject['id'],visible['id']])
    with run_node(subject), run_node(visible):
        pass
    c.wait(lambda: any(visible['name'] in event and '离线' in event for event in events(root_chat)), timeout=25)
    with run_node(visible):
        c.wait(lambda: any(visible['name'] in event and '恢复在线' in event for event in events(root_chat)), timeout=25)
    assert not any(subject['name'] in event for event in events(root_chat))
    c.check(True, '管理员黑名单过滤排除设备，真实允许设备离线和恢复均投递')

    with checkout_provider() as (gateway,key,_):
        request('/admin/kv/payment_info','PUT',{'min_deposit':1,'gateways':[{
            'name':'receipt-check','type':'epay','enable':True,'url':gateway,'pid':'108',
            'secret':key,'callback_host':c.ROOT,'fee_ratio':0,
        }]})
        visit(owner,'/shop','套餐商城')
        before = profile(owner)['balance']
        c.click('充值')
        dialog({'amount':'2.34','gateway_name':'receipt-check'})
        order = next(item for item in order_list(owner) if 'receipt-check' in item['message'])
        visit(None,'/admin/orders','订单管理')
        c.row_action(order['order_no'],'确认收款')
        a.cancel()
        assert profile(owner)['balance'] == before
        assert not any(order['order_no'] in line for line in events(root_chat))
        c.row_action(order['order_no'],'确认收款')
        dialog()
        request(f'/admin/shop/order/{order["id"]}/manual_callback','POST')
        c.wait(lambda: all(any(order['order_no'] in line for line in events(chat)) for chat in (root_chat,second_chat)), timeout=24)
        assert not any(order['order_no'] in line for line in events(first_chat))
        assert all(sum(order['order_no'] in line for line in events(chat)) == 1 for chat in (root_chat,second_chat))
        assert round(float(profile(owner)['balance']) - float(before),2) == 2.34
        paid = next(item for item in order_list(owner) if item['id'] == order['id'])
        assert paid['status'] == 'OrderStatus_Finished' and paid['paid_time'] > 0
        assert not any((button.text.strip() or button.get_attribute('aria-label')) == '确认收款' for button in c.row(order['order_no']).find_elements(By.TAG_NAME,'button'))
        test_order = next(item for item in order_list(owner) if item['type'] != order['type'])
        assert not any((button.text.strip() or button.get_attribute('aria-label')) == '确认收款' for button in c.row(test_order['order_no']).find_elements(By.TAG_NAME,'button'))
        visit(owner,'/orders','我的订单')
        c.row_action(order['order_no'],'详情')
        c.text('已完成','dialog[open]')
        c.text('2.34','dialog[open]')
        c.check(True, 'M15-02 真实补单先取消再确认，只入账 2.34；双端详情及管理员收款推送去重')
    pending = scope()
    c.field('income',0,pending)
    c.field('updown',0,pending)
    c.click('保存通知范围',pending)
    dialog()
    assert settings()[(0,'income')] == (0,'') and settings()[(0,'updown')] == (0,'')
    assert data('/user/notification/settings', token=owner['token']) == original_personal
    c.check(True, 'M19-04 管理员搜索设备、勾选取消、白黑名单和不接收保存均核，普通用户本人的设置保持')


def offline_policy_timing():
    configure_bot()
    host = {'token':cfg['admin']}
    group_a, group_b = (group(suffix,'DeviceGroupType_AgentOnly') for suffix in ('timing-override','timing-default'))
    def policy(grace,retention):
        return {'enable_offline_node_time':True,'offline_node_time':grace,
                'enable_offline_node_retention_time':True,'offline_node_retention_time':retention}

    if profile(host)['telegram_id']:
        visit(host,'/userinfo','个人资料')
        c.click('解绑 Telegram')
        dialog()
    chat = 96500000+group_a['id']
    bind(host,chat)
    push_scope(2)
    personal_settings(owner,'device_offline',1)
    assert not profile(owner)['telegram_id']
    request('/admin/kv/device-offline-notify-config','PUT',{'default':policy(12,17),
            'groups':{str(group_a['id']):policy(5,16)}})
    assert status(group_a['id']) and status(group_b['id'])

    def reports(node_group,phrase):
        return [line for line in events(chat) if node_group['name'] in line and phrase in line]

    def observed(node_group):
        return next(iter(status(node_group['id']).get('servers') or []),{})

    def short_outage():
        with run_node(group_b):
            pass
        with run_node(group_b):
            time.sleep(3)
            assert not reports(group_b,'离线') and not reports(group_b,'恢复在线')
        c.check(True,'实际短暂断开在全局宽限内回连，未触发离线或恢复消息')

    short_outage()
    with run_node(group_a), run_node(group_b):
        baseline = {group['id']:observed(group).get('last_seen') for group in (group_a,group_b)}
        assert all(baseline.values())
        start = time.monotonic()
    assert not any(observed(group).get('online') for group in (group_a,group_b))
    c.wait(lambda: reports(group_a,'离线'),timeout=18)
    first_report = time.monotonic()-start
    assert not reports(group_b,'离线')
    c.wait(lambda: reports(group_b,'离线'),timeout=20)
    second_report = time.monotonic()-start
    assert 2 <= first_report <= 10 and 8 <= second_report <= 17,(first_report,second_report)
    assert len(reports(group_a,'离线')) == len(reports(group_b,'离线')) == 1
    c.wait(lambda: not observed(group_a).get('last_seen') and not observed(group_b).get('last_seen'),timeout=38)
    visit(owner,'/looking_glass','网络拨测')
    c.click('刷新节点')
    c.wait(lambda: all(not button.is_enabled() for button in c.elements('.probe-group button')
                       if button.find_element(By.XPATH,'ancestor::details').find_element(By.TAG_NAME,'summary').text
                       .split()[0] in {group_a['name'],group_b['name']}))
    with run_node(group_a), run_node(group_b):
        for node_group in (group_a,group_b):
            c.wait(lambda: reports(node_group,'恢复在线'),timeout=20)
            assert len(reports(node_group,'恢复在线')) == 1
        target = cfg['target'].rsplit(':',1)[0]
        for person in (None,owner):
            visit(person,'/looking_glass','网络拨测')
            c.click('开始拨测')
            dialog({'handle':f'node-{group_a["id"]}','target':target})
            c.text(target,'.result-text')
            c.text('0% packet loss','.result-text')
    c.check(True,f'两真 Node 组覆盖/全局回退离线推送 {first_report:.1f}s/{second_report:.1f}s；超过保留后探针历史移除，重连恢复投递')
    c.check(True,'管理员与未绑定且已订阅的普通用户对同一真实节点完成 Ping')
    fallback = group('timing-master-fallback','DeviceGroupType_AgentOnly',down_sec=20)
    request('/admin/kv/device-offline-notify-config','PUT',{'default':{
        'enable_offline_node_time':False,'offline_node_time':5,
        'enable_offline_node_retention_time':False,'offline_node_retention_time':10},'groups':{}})
    with run_node(fallback):
        start = time.monotonic()
    c.wait(lambda: reports(fallback,'离线'),timeout=31)
    elapsed = time.monotonic()-start
    assert 17 <= elapsed <= 25 and len(reports(fallback,'离线')) == 1,elapsed
    assert observed(fallback).get('last_seen')
    c.check(True,f'全局宽限和保留均关闭，真实设备回退 Master 的组阈值 20 秒，实际 {elapsed:.1f} 秒发出离线，保留未被短配置提前删除')


def system_ui():
    visit(None, '/admin/settings', '系统设置')
    a.config_form('站点与注册', {'diagnose_hide_ip': 2, 'theme_policy': 1,
                                   'transparent_theme_bg_desktop': '/console/coverage-desktop.png',
                                   'transparent_theme_bg_mobile': '/console/coverage-mobile.png'})
    try:
        visit(owner, '/forward_rules', '转发规则')
        c.row_action(prefix + '-tcp', '更多规则操作')
        c.click('运行诊断', 'dialog[open]')
        dialog()
        sections = ('入口诊断', '出口诊断', '面板反馈')
        for heading in sections:
            c.text(heading, 'main h3')
        result = driver.find_element(By.CSS_SELECTOR, 'main .section-stack:has(> h3)').text
        target = cfg['target'].rsplit(':', 1)[0]
        assert '已隐藏' in result and target not in result
        c.check(True, '诊断 IP 可见性保存后，真实诊断结果隐藏目标 IP')

        visit(owner, '/', '概览')
        for width, height, expected in ((1400, 960, 'desktop'), (390, 844, 'mobile')):
            driver.set_window_size(width, height)
            image = '/coverage-' + expected + '.png'
            c.wait(lambda: driver.execute_script("return getComputedStyle(document.querySelector('.workspace')).backgroundImage.includes(arguments[0])", image))
            c.wait(lambda: driver.execute_script('''return performance.getEntriesByType('resource').some(
                entry => entry.name.endsWith(arguments[0]) && entry.decodedBodySize > 0);''', image))
        c.click('打开导航')
        nav = driver.find_element(By.ID, 'console-nav')
        assert nav.value_of_css_property('display') != 'none'
        nav.find_element(By.CSS_SELECTOR, 'a[href="#/shop"]').click()
        c.text('套餐商城', 'h1')
        assert driver.find_element(By.CSS_SELECTOR, '[aria-label="打开导航"]').get_attribute('aria-expanded') == 'false'
        c.check(True, '横竖屏实际使用并下载各自背景，移动抽屉跳转商城后关闭')
        driver.set_window_size(1400, 960)
        visit(None, '/admin/settings', '系统设置')
        a.config_form('站点与注册', {'theme_policy': 2})
        assert kv('site_info')['theme_policy'] == 2
        visit(owner, '/', '概览')
        c.click('切换透明主题')
        c.wait(lambda: c.elements('.workspace.site-background'))
        c.click('切换经典主题')
        c.wait(lambda: not c.elements('.workspace.site-background'))
        original = driver.find_element(By.TAG_NAME, 'html').get_attribute('data-theme')
        next_theme = 'light' if original == 'dark' else 'dark'
        c.click('切换浅色主题' if next_theme == 'light' else '切换深色主题')
        c.reload_page('概览')
        assert driver.find_element(By.TAG_NAME, 'html').get_attribute('data-theme') == next_theme
        c.click('切换深色主题' if next_theme == 'light' else '切换浅色主题')
        c.check(True, '站点允许切换后透明/经典均生效，深浅主题切换刷新后保留')
    finally:
        driver.set_window_size(1400, 960)


def theme_separate_sessions():
    global driver
    baseline = kv('site_info')
    path = '/admin/kv/site_info'
    assets = {'transparent_theme_bg_desktop':'/console/coverage-desktop.png',
              'transparent_theme_bg_mobile':'/console/coverage-mobile.png'}
    browser = driver
    def selected_theme():
        return driver.find_element(By.TAG_NAME,'html').get_attribute('data-theme')

    def select_site(policy):
        request(path,'PUT',{**baseline,**assets,'theme_policy':policy})
        visit(owner,'/','概览')

    try:
        select_site(0)
        assert not c.elements('.workspace.site-background') and not c.elements('[aria-label="切换透明主题"]')
        select_site(1)
        c.wait(lambda: c.elements('.workspace.site-background'))
        assert not c.elements('[aria-label="切换经典主题"]')
        select_site(2)
        c.click('切换透明主题')
        c.wait(lambda: c.elements('.workspace.site-background'))
        if selected_theme() != 'dark':
            c.click('切换深色主题')
        c.reload_page('概览')
        assert selected_theme() == 'dark'
        c.click('切换浅色主题')
        c.reload_page('概览')
        assert selected_theme() == 'light' and c.elements('.workspace.site-background')
        c.click('退出登录')
        c.text('登录控制台')
        c.field('username',owner['name'],'.login-form')
        c.field('password',cfg['password'],'.login-form')
        c.click('登录','.login-form')
        c.text('概览','h1')
        assert selected_theme() == 'light' and c.elements('.workspace.site-background')
        c.click('切换经典主题')
        c.wait(lambda: not c.elements('.workspace.site-background'))
        c.click('切换透明主题')
        c.wait(lambda: c.elements('.workspace.site-background'))

        options = webdriver.ChromeOptions()
        for flag in ('--headless=new','--no-sandbox','--disable-dev-shm-usage','--ignore-certificate-errors'):
            options.add_argument(flag)
        with webdriver.Chrome(options=options) as isolated:
            driver = c.driver = isolated
            isolated.get(c.ROOT+'/console/')
            isolated.execute_cdp_cmd('Emulation.setEmulatedMedia',{'features':[{'name':'prefers-color-scheme','value':'dark'}]})
            new_session = {**owner,'token':login(owner['name'],cfg['password'])}
            visit(new_session,'/','概览')
            assert selected_theme() == 'dark'
            assert not c.elements('.workspace.site-background')
        driver = c.driver = browser
        c.check(True,'M01-01 深浅、经典/透明、刷新、真实退出再登录和独立浏览器的本地偏好均实测')
        c.check(True,'仅经典、仅透明和允许切换三种站点策略逐一实测')
    finally:
        driver = c.driver = browser
        request(path,'PUT',baseline)


def force_bound_affiliate():
    configure_bot()
    visit(None, '/admin/settings', '系统设置')
    a.config_form('邀请返佣', {'enable': True, 'rate': '10', 'cycle': True, 'force_bind_telegram': True})
    config = data('/user/aff/config', token=inviter['token'])
    assert config['force_bind_telegram']
    inviter_uid = inviter['id']
    unbound, bound = actor('not-bound-buyer'), actor('bound-buyer')
    for buyer in (unbound, bound):
        request(f'/admin/user/{buyer["id"]}', 'POST', {'inviter': inviter_uid})
        request('/admin/shop/order/accounting', 'POST', adjustment_form(buyer, '20.00', 'commission fixture'))
    bind(bound, 91812003)
    initial = float(profile(inviter)['aff_balance'])
    purchase(bound, plans['monthly'])
    assert round(float(profile(inviter)['aff_balance']) - initial, 2) == .20
    c.check(True, '要求绑定 Telegram 时，已绑定的受邀购买者可首次购买并产生佣金')

    before = profile(unbound)
    orders = order_list(unbound)
    commission = profile(inviter)['aff_balance']
    open_purchase(unbound, plans['monthly'])
    c.click('确认', 'dialog[open]')
    outcome = c.wait(lambda: next((item.text for item in c.elements('dialog[open] [role=alert]')), '') or
                     ('订单已提交' if not c.elements('dialog[open]') else ''))
    if c.elements('dialog[open]'):
        a.cancel()
    after = profile(unbound)
    entitlement = ('balance', 'plan_id', 'expire', 'traffic_enable', 'traffic_used')
    c.check('Telegram' in outcome and all(before[key] == after[key] for key in entitlement) and
            order_list(unbound) == orders and profile(inviter)['aff_balance'] == commission,
            f'未绑定的受邀购买者首购被拒绝，订单、余额、权益和佣金不变（{outcome}，余额 {before["balance"]} → {after["balance"]}）')

    bind(unbound, 91812004)
    purchase(unbound, plans['monthly'])
    after = profile(unbound)
    c.check(round(float(before['balance']) - float(after['balance']), 2) == 2.00 and
            after['plan_id'] == plans['monthly']['id'] and len(order_list(unbound)) == len(orders) + 1 and
            round(float(profile(inviter)['aff_balance']) - float(commission), 2) == .20,
            '首购被拒的受邀用户绑定后重试成功，余额、权益、订单及佣金一致')


def affiliate_override_edits():
    inviter, comparison, buyer = (actor(label) for label in ('overridden-affiliate','default-affiliate','override-buyer'))
    baseline = kv('invite_config')
    def active(person):
        cfg = data('/user/aff/config',token=person['token'])
        cfg['commission_rate'] = Decimal(cfg['commission_rate'])
        return cfg
    settings_path = '/admin/kv/invite_config'
    request(settings_path,'PUT',{'enable':True,'commission_rate':'0.10','cycle':False,'force_bind_telegram':False})
    inherited = active(comparison)
    try:
        visit(None,'/admin/users','用户管理')
        c.row_action(inviter['name'],'邀请返佣设置')
        follow = driver.find_element(By.NAME,'follow_site')
        assert follow.is_selected()
        a.cancel()
        current = inherited.copy()
        for draft,key,value in (
            ({'follow_site':False,'enable':False},'enable',False),
            ({'enable':True},'enable',True),
            ({'rate':'15'},'commission_rate',Decimal('0.15')),
            ({'cycle':True},'cycle',True),
            ({'force_bind_telegram':True},'force_bind_telegram',True),
        ):
            c.row_action(inviter['name'],'邀请返佣设置')
            dialog(draft)
            current[key] = value
            assert active(inviter) == current and active(comparison) == inherited,(key,active(inviter),current)
        c.reload_page('用户管理')
        c.row_action(inviter['name'],'邀请返佣设置')
        assert driver.find_element(By.NAME,'force_bind_telegram').is_selected()
        assert not driver.find_element(By.NAME,'follow_site').is_selected()
        assert driver.find_element(By.NAME,'rate').get_attribute('value') == '15'
        a.cancel()

        configure_bot()
        test = data('/admin/shop/plan','PUT',{'name':prefix+'-override-affiliate-plan','group_id':1,
               'type':'PlanType_Month','multiple':1,'price':'2.00','traffic':1024**3,'max_rules':8})
        request(f'/admin/user/{buyer["id"]}','POST',{'inviter':inviter['id']})
        request('/admin/shop/order/accounting','POST',adjustment_form(buyer,'10.00',prefix+'-override-wallet'))
        opening = profile(buyer)
        starting_orders = order_list(buyer)
        open_purchase(buyer,test)
        rejects(message='Telegram')
        assert profile(buyer) == opening and order_list(buyer) == starting_orders
        bind(buyer,94700000 + buyer['id'])
        purchase(buyer,test)
        assert Decimal(profile(inviter)['aff_balance']) == Decimal('.30')
        assert Decimal(profile(comparison)['aff_balance']) == 0
        visit(None,'/admin/users','用户管理')
        c.row_action(inviter['name'],'邀请返佣设置')
        dialog({'follow_site':True})
        assert active(inviter) == active(comparison) == inherited
        c.reload_page('用户管理')
        c.row_action(inviter['name'],'邀请返佣设置')
        assert driver.find_element(By.NAME,'follow_site').is_selected()
        a.cancel()

        for suffix, override, expected in (
                ('inherit', None, Decimal('.20')),
                ('zero', {'follow_site': False, 'enable': True, 'rate': '0'}, Decimal(0)),
                ('disabled', {'enable': False, 'rate': '15'}, Decimal(0))):
            if override:
                visit(None, '/admin/users', '用户管理')
                c.row_action(inviter['name'], '邀请返佣设置')
                dialog(override)
            recipient = actor('affiliate-' + suffix)
            request(f'/admin/user/{recipient["id"]}', 'POST', {'inviter': inviter['id']})
            request('/admin/shop/order/accounting', 'POST', adjustment_form(recipient, '3.00', prefix + '-affiliate-wallet'))
            before_amount = Decimal(profile(inviter)['aff_balance'])
            before_rows = data('/user/aff/log', token=inviter['token']) or []
            purchase(recipient, test)
            assert Decimal(profile(inviter)['aff_balance']) - before_amount == expected
            rows = data('/user/aff/log', token=inviter['token']) or []
            assert len(rows) == len(before_rows) + int(expected > 0)

        visit(None, '/admin/users', '用户管理')
        driver.find_element(By.CSS_SELECTOR, '.column-options summary').click()
        column = next(label for label in c.elements('.column-options label') if label.text.strip() == '邀请人 ID')
        column.find_element(By.TAG_NAME, 'input').click()
        recipient_row = c.row(recipient['name'])
        assert recipient_row.find_element(By.CSS_SELECTOR, 'td[data-label="邀请人 ID"]').text == str(inviter['id'])
        c.row_action(inviter['name'], '邀请返佣设置')
        dialog({'follow_site': True})
        assert active(inviter) == active(comparison) == inherited
        c.check(True,f'M11-05、11-04 UID #{inviter["id"]} 自定义回填及绑定购买返佣 0.30，恢复继承后实付返佣 0.20，零比率及禁用无返佣，管理页邀请人 ID 对账')
    finally:
        request(settings_path,'PUT',baseline)


def main():
    global driver, run_dir
    if (not c.isolated_fixture() or not prefix.startswith('covered-') or cfg['admin_name'] != 'coverage-admin' or
            not Path(c.ARTIFACTS).name.startswith('hyperrelay-coverage-')):
        raise RuntimeError('Use an isolated Linux coverage instance with assertions enabled.')
    run_dir = Path(tempfile.mkdtemp(prefix='coverage-run-', dir=c.ARTIFACTS))
    options = webdriver.ChromeOptions()
    for value in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1400,960'):
        options.add_argument(value)
    driver = c.driver = webdriver.Chrome(options=options)
    driver.execute_cdp_cmd('Browser.grantPermissions', {'origin': c.ROOT, 'permissions': ['clipboardReadWrite', 'clipboardSanitizedWrite']})
    try:
        scenarios = [('规则编辑与导出重导', rule_editor_and_export), ('规则输入和高级选项', rule_input_variants),
                     ('规则表额度以及分页', rules_page_allowance),
                     ('按端口更新的入口隔离', rule_batch_update_port_scope),
                     ('下发失败与双角色诊断', rule_sync_diagnostics),
                     ('单条和批量路径迁移', rule_path_migrations),
                     ('代管跨账户批次的实际转发', managed_batch_runtime),
                     ('普通和管理概览', dashboards), ('收入窗口精确时间边界', dashboard_income_boundaries),
                     ('用户搜索和用户组权限', search_and_group_scope), ('非空清理候选', cleanup_candidates),
                     ('管理员删除用户的数据面', admin_delete_users_runtime), ('删除用户的绑定指令失效', admin_delete_binding_runtime),
                     ('三类孤立规则清理', orphaned_rule_kinds),
                     ('套餐与用户组真实授权数据面', authorized_forwarding),
                     ('直出选项与出入口限制矩阵', rule_path_policy_matrix),
                     ('编辑用户限制后的真实 TCP 准入', enforce_edited_user_limits),
                     ('管理员代管数据面', managed_rule_dataplane),
                     ('四种套餐和独立同步项', subscriptions), ('订阅同步的真实转发结果', subscription_sync_runtime),
                     ('真实流量耗尽、续费和换套餐', traffic_lifecycle),
                     ('真实 TCP/UDP 小数倍率与分周期计费', live_fractional_traffic),
                     ('手册倍率 1 + 0.5 实流量核对', handbook_traffic_ratios),
                     ('主页字段与真实到账、计量闭环', dashboard_after_traffic),
                     ('订单筛选排序与继续支付完成', orders_and_checkout), ('订单管理补充项', admin_orders),
                     ('双端返佣负向校验', affiliate_cases), ('兑换码重复导入和核销', redeem_cases),
                     ('节点在线离线部署', device_setup), ('实流量中的设备删除', remove_referenced_tunnel),
                     ('设备组排序及流量归零', device_sort_and_reset), ('设备全局及文件夹作用域', device_folder_scope),
                     ('已有设备类型及倍率下发', device_type_and_live_ratio), ('已有入口配置实时重算', entry_policy_update_runtime),
                     ('节点探针断线重连', probe_reconnect),
                     ('探针系统字段及实时汇总', probe_snapshot_observation),
                     ('探针双视图、排序和重置', probe_order_and_reset), ('探针拉取前后台间隔', probe_pull_cadence),
                     ('网络拨测超时与重试', looking_glass_timeout),
                     ('网络拨测权限与真实停启', looking_glass_permissions),
                     ('链式出口与备用切换', chain_and_fallback),
                     ('出口五协议及授权备用', outbound_protocol_and_permissions),
                     ('个人单端真实备用切换', personal_tunnel_fallback_runtime),
                     ('权重为零时的实流量', weight_zero_routing),
                     ('探针断开和单个离线清理', probe_kick_and_remove),
                     ('个人通知和剪贴板异常', profile_notifications),
                     ('推送取消、空名单和禁用', push_preferences), ('Telegram 受控轮询绑定', telegram_polling),
                     ('逐项 Bot 配置与新通道收件', bot_configuration_changes),
                     ('真实 Webhook 密钥、一次性和自然过期', binding_challenge_age),
                     ('推送黑名单、重新关联与补单到账', receipt_and_blacklist),
                     ('真实节点离线宽限、保留与覆盖时刻', offline_policy_timing),
                     ('系统设置实际联动', system_ui),
                     ('主题站点策略和独立会话', theme_separate_sessions),
                     ('强制 Telegram 绑定与返佣', force_bound_affiliate),
                     ('逐项个人返佣与真实购买', affiliate_override_edits)]
        if os.environ.get('HYPERRELAY_TAGGED_TARGET'):
            scenarios.append(('复制与编辑后真实转发', rule_copy_and_edit_data_plane))
            scenarios.append(('规则高级设置实包验收', rule_tuning_runtime))
        if os.environ.get('HYPERRELAY_CHAIN_CONTROL') and os.environ.get('HYPERRELAY_CHAIN_PEERS'):
            scenarios.append(('链式编辑和实际下发', chain_editor_runtime))
        if os.environ.get('HYPERRELAY_ARM64_QEMU_DIR'):
            scenarios.append(('ARM64 签名安装与接入', arm64_device_setup))
            scenarios.append(('真实零套接字数及离线状态', probe_zero_socket_count))
        if os.environ.get('HYPERRELAY_LEGACY_NODE'):
            scenarios.append(('旧 Node 与探针注销切换', probe_legacy_session_lifecycle))
        parser = argparse.ArgumentParser(description=__doc__)
        parser.add_argument('--case', choices=[run.__name__ for _, run in scenarios], action='append')
        selected = set(parser.parse_args().case or [])
        dependencies = {
            'redeem_cases': {'subscriptions'}, 'force_bound_affiliate': {'subscriptions'},
            'subscriptions': {'search_and_group_scope'}, 'system_ui': {'rule_editor_and_export'},
            'dashboards': {'rule_editor_and_export'}, 'search_and_group_scope': {'rule_editor_and_export'},
        }
        pending = list(selected)
        while pending:
            extra = dependencies.get(pending.pop(), set()) - selected
            selected.update(extra)
            pending.extend(extra)
        prepare()
        for name, run in scenarios:
            if selected and run.__name__ not in selected:
                continue
            c.run(name, run)
    finally:
        driver.quit()
        c.save()
    failed = sum(row['status'] == 'FAIL' for row in c.results)
    print(json.dumps({'passed': len(c.results) - failed, 'failed': failed}, ensure_ascii=False), flush=True)
    raise SystemExit(bool(failed))


if __name__ == '__main__':
    main()
