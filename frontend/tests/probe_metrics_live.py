"""Verify real Linux socket counts and probe locations in the HTTP API and console."""
from contextlib import ExitStack
import os
from pathlib import Path
import socket
from urllib.parse import urlsplit

from selenium import webdriver
from selenium.webdriver.common.by import By
from selenium.webdriver.support.ui import Select

import client_live as c


def kernel_counts():
    counts = {}
    for file in ('sockstat', 'sockstat6'):
        for line in (Path('/proc/net') / file).read_text().splitlines():
            fields = line.split()
            if fields[0] in ('TCP:', 'TCP6:', 'UDP:', 'UDP6:'):
                assert fields[1] == 'inuse'
                counts[fields[0]] = int(fields[2])
    return counts['TCP:'] + counts['TCP6:'], counts['UDP:'] + counts['UDP6:']


def status(token, name):
    rows = c.api('/system/node/status', auth=token)['data']
    return next(row['servers'][0] for row in rows if row['name'] == name)


def measured_counts(server):
    state = server['system_state']
    return state['tcp_conn_count'], state['udp_conn_count']


def track_counts(node, minimum=None, maximum=None):
    def matches():
        server = status(c.cfg['admin'], node)
        counts = measured_counts(server)
        kernel = kernel_counts()
        if not server['online'] or not all(isinstance(value, int) for value in counts):
            return None
        if any(abs(actual - expected) > slack for actual, expected, slack in zip(counts, kernel, (5, 2))):
            return None
        if minimum and any(actual < low for actual, low in zip(counts, minimum)):
            return None
        if maximum and any(actual > high for actual, high in zip(counts, maximum)):
            return None
        return counts
    return c.wait(matches, timeout=24)


def open_local_sockets(stack, address, family, tcp, udp):
    for kind, count in ((socket.SOCK_STREAM, tcp), (socket.SOCK_DGRAM, udp)):
        for _ in range(count):
            sock = stack.enter_context(socket.socket(family, kind))
            sock.bind((address, 0))
            if kind == socket.SOCK_STREAM:
                sock.listen(1)


def visit(token, path='/nodes'):
    c.driver.get(c.ROOT + '/console/')
    c.driver.execute_script("sessionStorage.setItem('hyperrelay.console.session',arguments[0])", token)
    c.driver.get(c.ROOT + '/console/#' + path)
    c.driver.refresh()
    c.text('节点探针', 'h1')
    c.text('实时更新已连接', 'main')


def api_checks():
    cfg = c.cfg
    admin = cfg['admin']
    live = status(admin, cfg['current']['name'])
    assert live['ip4_scope'] == 'private' and live['ip4_geo'] == '' and live['ip_source'] == 'control'
    for key, family, country in (('ipv4', '4', 'US'), ('ipv6', '6', 'CA')):
        fixture = cfg[key]
        server = status(admin, fixture['name'])
        assert server['ip' + family] == fixture['ip'] and server['ip' + family + '_geo'] == country
        assert server['ip_source'] == 'configured' and measured_counts(server) == (None, None) and not server['online']
    c.check(True, '实际内网控制连接标记为内网，公网 IPv4 和 IPv6 配置地址查询地区成功')

    def legacy_online():
        server = status(admin, cfg['legacy']['name'])
        return server if server['online'] else None
    old = c.wait(legacy_online, timeout=22)
    assert measured_counts(old) == (None, None)
    assert {'tcp_conn_count', 'udp_conn_count'} <= set(old['system_state']['metrics_unavailable'])
    ordinary = status(cfg['ordinary'], cfg['current']['name'])
    assert set(ordinary) == {'handle', 'name', 'online'}
    c.check(True, '旧 Node 字段保持不可用，普通用户 API 只返回基本节点状态')


def browser_checks():
    cfg = c.cfg
    active = cfg['current']['name']
    visit(cfg['admin'])
    for heading in ('地区', 'TCP / UDP 连接'):
        c.text(heading, 'thead')
    c.text('IP 地区数据来自 DB-IP', 'main')
    first = c.row(active)
    assert '内网' in first.text
    for key, country in (('ipv4', '美国'), ('ipv6', '加拿大')):
        assert country in c.row(cfg[key]['name']).text
    def detail(label):
        return c.driver.find_element(By.XPATH, f"//dialog//dt[normalize-space()='{label}']/following-sibling::dd").text

    c.row_action(active, '详情')
    for label in ('TCP 连接数', 'UDP 连接数', '地区', '在用套接字'):
        c.text(label, 'dialog[open]')
    c.wait(lambda: all(detail(label).replace(',', '').isdigit() for label in ('TCP 连接数', 'UDP 连接数')))
    c.click('关闭', 'dialog footer')
    c.row_action(cfg['legacy']['name'], '详情')
    for label in ('TCP 连接数', 'UDP 连接数'):
        assert detail(label) == '—'
    c.click('关闭', 'dialog footer')
    visit(cfg['admin'], '/nodes/compact')
    c.row_action(active, '详情')
    c.text('TCP 连接数', 'dialog[open]')
    c.text('UDP 连接数', 'dialog[open]')
    c.click('关闭', 'dialog footer')
    visit(cfg['ordinary'])
    c.row(active)
    assert all('地区' not in header.text and 'TCP / UDP' not in header.text for header in c.elements('thead'))
    assert not any((button.text.strip() or button.get_attribute('aria-label')) == '详情' for button in c.elements('tbody button'))
    c.check(True, '浏览器通过实时推送显示地区和连接数，紧凑探针详情可读，权限区分正确')


def compare_boot_times():
    cfg = c.cfg
    names = [cfg[key]['name'] for key in ('current', 'boot_peer')]
    times = {name: status(cfg['admin'], name)['system_info']['boot_time'] for name in names}
    assert len(set(times.values())) == 2 and min(times.values()) > 0, times
    visit(cfg['admin'])
    for name in names:
        c.row(name)
    Select(c.driver.find_element(By.XPATH, '//label[contains(., "节点排序")]/select')).select_by_value('boot')

    def displayed():
        return [cell.text for cell in c.elements('tbody td[data-label="节点"]') if cell.text in times]

    ascending = sorted(times, key=times.get)
    c.wait(lambda: displayed() == ascending)
    c.click('升序')
    c.wait(lambda: displayed() == list(reversed(ascending)))
    c.check(True, '跨两台 Linux 节点使用各自真实上报的启动时间，核对探针双向排序')


def browser_preferences():
    cfg = c.cfg
    active, peer = (cfg[key]['name'] for key in ('current','boot_peer'))
    visit(cfg['admin'])
    groups = c.api('/system/node/status',auth=cfg['admin'])['data']
    group_id = next(group.get('gid') or group['id'] for group in groups if group['name'] == active)
    picker = c.driver.find_element(By.XPATH,'//label[starts-with(normalize-space(),"设备组")]/select')
    Select(picker).select_by_value(str(group_id))
    c.wait(lambda: len(c.elements('tbody tr.resource-row')) == 1)
    c.row(active)
    summary = c.driver.find_element(By.XPATH,'//summary[normalize-space()="设备组流量汇总"]')
    summary.click()
    aggregate = summary.find_element(By.XPATH,'..').find_element(By.TAG_NAME,'dl')
    assert len(aggregate.find_elements(By.TAG_NAME,'dt')) == 1
    assert active in aggregate.text and '入站' in aggregate.text and '出站' in aggregate.text
    Select(picker).select_by_value('')
    c.row(peer)
    c.click('切换到用户视角')
    assert not c.elements('main th[data-label="地区"]')
    assert not any((button.text.strip() or button.get_attribute('aria-label')) == '详情' for button in c.elements('tbody button'))
    c.click('切换到管理员视角')
    c.row_action(active,'本地备注')
    c.field('note','Linux 探针旧备注')
    c.confirm()
    preferences = '//summary[normalize-space()="探针偏好"]'
    c.driver.find_element(By.XPATH,preferences).click()
    c.click('优先显示本地备注')
    c.row('Linux 探针旧备注')
    c.row_action('Linux 探针旧备注','本地备注')
    note = c.wait(lambda: next(iter(c.elements('dialog[open] [name=note]')),None))
    assert note.get_attribute('value') == 'Linux 探针旧备注'
    c.field('note','Linux 探针新备注')
    c.confirm()
    c.row('Linux 探针新备注')
    c.click('使用设备名称作为标题')
    c.row(active)
    c.click('优先显示本地备注')
    c.click('卡片视图')
    c.text('Linux 探针新备注','.probe-card h3')
    c.driver.find_element(By.LINK_TEXT,'紧凑视图').click()
    c.text('实时更新已连接','main')
    c.text('Linux 探针新备注','.probe-card h3')
    c.click('表格视图')
    c.row('Linux 探针新备注')
    c.driver.find_element(By.LINK_TEXT,'详细视图').click()
    c.text('实时更新已连接','main')
    c.row('Linux 探针新备注')
    c.driver.refresh()
    c.row('Linux 探针新备注')
    c.row_action('Linux 探针新备注','本地备注')
    c.field('note','')
    c.confirm()
    c.row(active)
    sorting = c.driver.find_element(By.XPATH,'//label[contains(., "节点排序")]/select')
    Select(sorting).select_by_value('manual')
    get_order = lambda: [cell.text for cell in c.elements('tbody td[data-label="节点"]')]
    before = get_order()
    c.row_action(before[1],'上移')
    c.wait(lambda: get_order()[0] == before[1])
    c.driver.refresh()
    c.wait(lambda: get_order() and get_order()[0] == before[1])
    c.row_action(before[1],'下移')
    c.wait(lambda: get_order()[0] == before[0])
    c.driver.find_element(By.XPATH,preferences).click()
    c.click('重置探针偏好')
    c.confirm()
    c.driver.refresh()
    c.row(active)
    assert Select(c.driver.find_element(By.XPATH,'//label[contains(., "节点排序")]/select')).first_selected_option.get_attribute('value') == 'default'
    c.check(True,'M04-01 真节点备注旧→新→空、两种标题与卡片/表格、双视图、手动顺序及重置刷新')
    c.check(True,'探针按真实设备组过滤，流量统计仅显示该设备组，用户视角隐藏管理细节')


def maintenance_eligibility():
    cfg = c.cfg
    admin = cfg['admin']
    visit(admin)
    for key in ('legacy','ipv4'):
        name = cfg[key]['name']
        server = status(admin,name)
        assert server['online'] is (key == 'legacy')
        assert not server.get('remote_terminal') and not server.get('remote_update'),key
        row = c.row(name)
        assert not any(link.get_attribute('aria-label') == '终端' or link.text.strip() == '终端' for link in row.find_elements(By.TAG_NAME, 'a'))
        update = next(button for button in row.find_elements(By.TAG_NAME,'button') if (button.text.strip() or button.get_attribute('aria-label')) == '更新')
        assert not update.is_enabled()
        assert c.api('/system/node/terminal/'+server['handle'],'POST',auth=admin,success=False)['code'] != 0
        assert c.api('/system/node/update','POST',{'target':[server['handle']]},admin,success=False)['code'] != 0
    c.check(True,'在线旧 Node 和离线 Node 都不提供终端入口，更新不可用且后台拒绝')


def main():
    historical = urlsplit(c.ROOT).port == 18798 and Path(c.ARTIFACTS).name == 'ui-probe-metrics-20261126'
    if not __debug__ or os.uname().sysname != 'Linux' or not (c.isolated_fixture() or historical):
        raise RuntimeError('Use the isolated Linux probe fixture with assertions enabled')
    active = c.cfg['current']['name']
    counts = track_counts(active)
    api_checks()
    with ExitStack() as stack:
        open_local_sockets(stack, '127.0.0.1', socket.AF_INET, 23, 21)
        ipv4 = track_counts(active, (counts[0] + 18, counts[1] + 19))
        open_local_sockets(stack, '::1', socket.AF_INET6, 27, 25)
        ipv6 = track_counts(active, (ipv4[0] + 22, ipv4[1] + 23))
        c.check(True, f'节点连接数随真实 IPv4 和 IPv6 套接字增加并与 Linux 内核读数核对：{counts} → {ipv4} → {ipv6}')
    released = track_counts(active, maximum=(ipv6[0] - 42, ipv6[1] - 42))
    c.check(True, f'套接字关闭后节点计数回落：{ipv6} → {released}')

    options = webdriver.ChromeOptions()
    for arg in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1440,960'):
        options.add_argument(arg)
    c.driver = webdriver.Chrome(options=options)
    try:
        browser_checks()
        if c.cfg.get('boot_peer'):
            compare_boot_times()
            browser_preferences()
            maintenance_eligibility()
        else:
            print('SKIP 启动时间双向排序需要启动时间不同的第二台 Linux 主机', flush=True)
    finally:
        c.driver.quit()


if __name__ == '__main__':
    main()
