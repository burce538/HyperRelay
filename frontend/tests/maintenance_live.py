"""Linux browser verification for the remote terminal and signed Node updates."""
import base64
import hashlib
from http.client import HTTPSConnection
import os
import re
import sys
from pathlib import Path
from urllib.parse import urlsplit

import admin_live as a
import client_live as c
from selenium import webdriver
from selenium.webdriver.common.by import By
from selenium.webdriver.common.keys import Keys


cfg = c.cfg


def login():
    return c.api('/auth/login', 'POST', {'username': cfg['admin_name'], 'password': cfg['admin_password']})['data']


def refused(ticket, token, expected, origin=None):
    endpoint = urlsplit(c.ROOT)
    client = HTTPSConnection(endpoint.hostname, endpoint.port, context=c.SSL, timeout=10)
    try:
        client.request('GET', '/api/v1/system/node/terminal_ws/' + ticket, headers={
            'Origin': origin or c.ROOT,
            'Connection': 'Upgrade',
            'Upgrade': 'websocket',
            'Sec-WebSocket-Version': '13',
            'Sec-WebSocket-Key': base64.b64encode(os.urandom(16)).decode(),
            'Sec-WebSocket-Protocol': 'hyperrelay-terminal, session.' + token,
        })
        with client.getresponse() as response:
            assert response.status == expected, response.status
    finally:
        client.close()


def test_terminal(driver, admin):
    handle = cfg['node_handle']
    terminal_url = '/system/node/terminal/' + handle
    name = cfg['prefix'] + '-ordinary-' + os.urandom(3).hex()
    user = c.api('/admin/user', 'PUT', {'username': name}, admin)['data']
    c.api(f'/admin/user/{user["id"]}/reset_password', 'POST', {'new_password': cfg['password']}, admin)
    ordinary = c.api('/auth/login', 'POST', {'username': name, 'password': cfg['password']})['data']
    for token in ('', ordinary):
        assert c.api(terminal_url, 'POST', auth=token, success=False)['code'] in (401, 403)
        assert c.api('/system/node/update', 'POST', {'target': [handle]}, token, success=False)['code'] in (401, 403)
    c.check(True, '未登录与普通账号均不能申请终端或更新节点')

    a.move_session(admin, '/nodes', '节点探针')
    next(link for link in c.row(cfg['node_name']).find_elements(By.TAG_NAME, 'a') if link.get_attribute('aria-label') == '终端' or link.text.strip() == '终端').click()
    c.text('节点终端', 'h1')
    c.click('连接终端')
    frame = c.wait(lambda: next(iter(c.elements('iframe.node-terminal-frame')), None))
    driver.switch_to.frame(frame)
    c.wait(lambda: driver.execute_script("return typeof socket !== 'undefined' && socket.readyState === WebSocket.OPEN"))
    command = "printf 'NODE_PROOF_%s:%s\\n' \"$(cat " + cfg['base'] + "/node-proof)\" \"$(stty size)\""
    driver.execute_script('term.focus()')
    driver.switch_to.active_element.send_keys(command + Keys.ENTER)
    pattern = r'^NODE_PROOF_' + re.escape(cfg['proof']) + r':([1-9][0-9]*) ([1-9][0-9]*)$'

    def output():
        return driver.execute_script("""
          const buffer = term.buffer.active;
          return Array.from({ length: buffer.length }, (_, i) => buffer.getLine(i)?.translateToString(true));
        """)

    before = c.wait(lambda: next((match.groups() for line in output() if (match := re.match(pattern, line or ''))), None))
    driver.set_window_size(1120, 800)
    c.wait(lambda: driver.execute_script('return [term.rows, term.cols]') != list(map(int, before)))
    driver.execute_script('term.focus()')
    driver.switch_to.active_element.send_keys(command + Keys.ENTER)
    c.wait(lambda: any(match.groups() != before for line in output() if (match := re.match(pattern, line or ''))))
    c.check(True, '浏览器 xterm 在目标 Linux Node 上执行输入，并返回目标专属标记和 PTY 尺寸')
    driver.switch_to.default_content()
    assert c.api(terminal_url, 'POST', auth=admin, success=False)['code'] != 0
    c.click('断开终端')
    assert not c.elements('iframe.node-terminal-frame')

    def reconnect():
        c.click('连接终端')
        return c.wait(lambda: c.elements('iframe.node-terminal-frame') or
                               c.elements('main [role=alert]'),timeout=12)

    second = reconnect()
    if second[0].tag_name != 'iframe':
        second = reconnect()
    assert second[0].tag_name == 'iframe'
    driver.switch_to.frame(second[0])
    c.wait(lambda: driver.execute_script("return typeof socket !== 'undefined' && socket.readyState === WebSocket.OPEN"))
    c.wait(lambda: any(line and line.strip() for line in output()))
    marker = 'RECONNECT_NODE_' + cfg['proof']
    driver.execute_script('term.focus()')
    driver.switch_to.active_element.send_keys("printf 'RECONNECT_NODE_%s\\n' \"$(cat "+cfg['base']+
                                             "/node-proof)\"" + Keys.ENTER)
    c.wait(lambda: any(line == marker for line in output()))
    driver.switch_to.default_content()
    c.click('断开终端')
    assert not c.elements('iframe.node-terminal-frame')
    c.check(True,'浏览器断开后可重新连接同一 Linux Node 并再次收到终端标记')

    def new_ticket():
        value = c.api(terminal_url, 'POST', auth=admin, success=False)
        return value.get('data') if value['code'] == 0 else None

    ticket = c.wait(new_ticket, timeout=12)
    another_session = login()
    refused(ticket, another_session, 404)
    refused(ticket, admin, 403, 'https://unrelated.invalid')
    driver.execute_script("""
        window.testTerminal = new WebSocket(
            'wss://' + location.host + '/api/v1/system/node/terminal_ws/' + arguments[0],
            ['hyperrelay-terminal', 'session.' + arguments[1]]);
        window.testTerminal.onmessage = () => { window.receivedTerminal = true; };
    """, ticket, admin)
    c.wait(lambda: driver.execute_script('return window.receivedTerminal'))
    refused(ticket, admin, 404)
    c.api('/auth/logout', 'POST', auth=admin)
    c.wait(lambda: driver.execute_script('return window.testTerminal.readyState === WebSocket.CLOSED'), 12)
    c.api('/auth/logout', 'POST', auth=another_session)
    c.check(True, '终端限制同一登录会话和同源，票据不可重用，注销会关闭已连接的终端')


def test_update(admin, signature):
    a.move_session(admin, '/nodes', '节点探针')
    c.row_action(cfg['node_name'], '更新')
    c.confirm()
    if signature == 'bad':
        c.text('更新失败', '[role=status]')
        c.text('签名校验失败', '[role=status]')
        c.check(True, '真实节点拒绝错误签名，面板显示失败')
    else:
        c.text('更新完成，节点已上线', '[role=status]')
        assert '在线' in c.row(cfg['node_name']).text
        c.check(True, '面板提交签名更新，真实 Node 重启回连并确认新版摘要')


def test_multiple_updates(admin, mode):
    nodes = cfg['update_nodes']
    assert len(nodes) >= 2 and cfg['isolated'] is True
    handles = {node['handle'] for node in nodes}

    def servers():
        return {server['handle']: server for group in c.api('/system/node/status', auth=admin)['data']
                for server in group.get('servers') or []}

    def eligible_snapshot():
        current = servers()
        return current if all(current.get(handle, {}).get('remote_update') for handle in handles) else None

    current = c.wait(eligible_snapshot, 30)
    assert {handle for handle, server in current.items() if server.get('remote_update')} == handles
    a.move_session(admin, '/nodes', '节点探针')
    c.driver.execute_script('''
        window.updateRequests = [];
        const fetchOriginal = window.fetch;
        window.fetch = async function(input, init) {
            const response = await fetchOriginal.call(window, input, init);
            if (new URL(input, location.origin).pathname === '/api/v1/system/node/update' && init?.method === 'POST') {
                window.updateRequests.push({target: JSON.parse(init.body).target, result: await response.clone().json()});
            }
            return response;
        };
    ''')
    if mode == 'batch':
        hashes = {}
        for node in nodes:
            c.row(node['name']).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
            with Path(node['binary']).open('rb') as binary:
                hashes[node['handle']] = hashlib.file_digest(binary, 'sha256').hexdigest()
        c.click(f'批量更新（{len(nodes)}）')
        a.cancel()
        assert c.driver.execute_script('return window.updateRequests;') == []
        assert all(servers()[node['handle']]['online'] for node in nodes)
        for node in nodes:
            with Path(node['binary']).open('rb') as binary:
                assert hashlib.file_digest(binary, 'sha256').hexdigest() == hashes[node['handle']]
        c.check(True, 'M04-04 两台真实节点勾选批量更新后取消，未提交任务，在线状态和已安装摘要保持')
        c.click(f'批量更新（{len(nodes)}）')
    else:
        c.click('更新全部可升级节点')
    c.confirm(timeout=30)
    requests = c.driver.execute_script('return window.updateRequests;')
    assert len(requests) == (1 if mode == 'batch' else len(nodes))
    assert [len(item['target']) for item in requests] == ([len(nodes)] if mode == 'batch' else [1] * len(nodes))
    assert {target for item in requests for target in item['target']} == handles
    assert all(item['result']['code'] == 0 for item in requests)
    jobs = [job for item in requests for job in item['result']['data']]
    assert len({job['id'] for job in jobs}) == len(nodes)
    assert {'node-' + str(job['node_id']) for job in jobs} == handles

    def completed():
        states = [c.api('/system/node/update/' + job['id'], auth=admin)['data']['state'] for job in jobs]
        assert 'failed' not in states, states
        return all(state == 'succeeded' for state in states)

    c.wait(completed, timeout=75)
    c.wait(lambda: sum('更新完成，节点已上线' in element.text for element in c.elements('[role=status] strong')) == len(nodes))
    assert all(servers()[node['handle']]['online'] for node in nodes)
    for node in nodes:
        with Path(node['binary']).open('rb') as binary:
            assert hashlib.file_digest(binary, 'sha256').hexdigest() == cfg['release_sha256']
    c.check(True, ('勾选批量' if mode == 'batch' else '更新全部') + '逐台核对签名更新、任务完成、回连和已安装文件摘要')


def main():
    assert os.uname().sysname == 'Linux' and Path(c.ARTIFACTS).name.startswith('hyperrelay-maintenance-')
    options = webdriver.ChromeOptions()
    for value in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1400,960'):
        options.add_argument(value)
    driver = c.driver = webdriver.Chrome(options=options)
    try:
        driver.get(c.ROOT + '/console/')
        admin = login()
        phase = sys.argv[1]
        if phase == 'terminal':
            test_terminal(driver, admin)
        elif phase in ('batch', 'all'):
            test_multiple_updates(admin, phase)
        else:
            assert phase in ('bad', 'good')
            test_update(admin, phase)
    finally:
        driver.quit()


if __name__ == '__main__':
    main()
