"""Execute individually identified edit checks from the legacy acceptance manual on Linux."""
import argparse
import hashlib
import json
import os
import secrets
from decimal import Decimal
from functools import wraps
from pathlib import Path
import tempfile
import time
from urllib.error import HTTPError
from urllib.parse import parse_qs, urlencode, urlsplit
from urllib.request import urlopen

from selenium import webdriver
from selenium.common.exceptions import TimeoutException
from selenium.webdriver.common.by import By
from selenium.webdriver.common.keys import Keys
from selenium.webdriver.support.ui import Select

import admin_live as admin_ui
import client_live as ui
import coverage_live as live


def admin_read(path):
    return live.data('/admin' + path)


def admin_write(path, method, body):
    return live.request('/admin' + path, method, body)


def item(path, identity):
    return next(row for row in admin_read(path) if row['id'] == identity)


def form_element(name):
    return ui.wait(lambda: next(iter(ui.elements(f'dialog[open] [name="{name}"]')), None))


def dialog_value(name):
    return form_element(name).get_attribute('value')


def open_row(name, action, key=None, old=None):
    ui.row_action(name, action)
    if key:
        assert dialog_value(key) == str(old)


def absent_write(path, read_state, name, action, draft, *, label='保存'):
    before = read_state()
    open_row(name, action)
    for field, value in draft.items():
        ui.field(field, value)
    admin_ui.cancel()
    assert read_state() == before, path
    open_row(name, action)
    live.dialog(draft, label)


def new_group(label):
    return admin_write('/usergroup', 'PUT', {'name': live.prefix + '-' + label})['data']


def plan(label, **fields):
    body = {'name': live.prefix + '-' + label, 'group_id': 1, 'type': 'PlanType_Month',
            'multiple': 1, 'traffic': 1024**3, 'max_rules': 9, 'price': '2.50'}
    return admin_write('/shop/plan', 'PUT', {**body, **fields})['data']


def group_rename():
    group = new_group('rename')
    owner = live.actor('renamed-member')
    admin_write(f'/user/{owner["id"]}', 'POST', {'group_id': group['id']})
    product = plan('rename-plan', group_id=group['id'])
    path = '/usergroup'
    read = lambda: item(path, group['id'])
    live.visit(None, '/admin/user_group', '用户组')
    old = group['name']
    new = old + '-updated'
    open_row(old, '编辑', 'name', old)
    ui.field('name', '')
    ui.click('保存', 'dialog[open]')
    assert form_element('name').get_attribute('validationMessage')
    admin_ui.cancel()
    open_row(old, '编辑', 'name', old)
    ui.field('name', '   ')
    ui.click('保存','dialog[open]')
    invalid_alert = ui.wait(lambda: (next(iter(ui.elements('dialog[open] [role=alert]')), None),)
                            if not ui.elements('dialog[open]') or ui.elements('dialog[open] [role=alert]') else False)[0]
    if invalid_alert:
        admin_ui.cancel()
    assert read()['name'] == old
    absent_write(path, read, old, '编辑', {'name': new})
    ui.reload_page('用户组')
    open_row(new, '编辑', 'name', new)
    admin_ui.cancel()
    assert read()['user_count'] == 1 and read()['name'] == new
    assert live.profile(owner)['group_id'] == group['id'] and live.profile(owner)['group_name'] == new
    assert item('/shop/plan', product['id'])['group_id'] == group['id']
    live.visit(owner, '/userinfo', '个人资料')
    ui.text(new)
    live.visit(None, '/admin/plans', '套餐管理')
    assert new in ui.row(product['name']).text
    ui.check(True, f'M12-01 改名、重新打开及下游成功，用户组 #{group["id"]} 成员和套餐保持')
    assert invalid_alert, '用户组提交全空格时弹窗关闭并显示保存结果，未提示输入不合法，名称实际保持'
    return f'用户组 #{group["id"]} 改名后原成员数为 1，个人资料和套餐列表采用新名称'


def group_deletion():
    owner, control = live.actor('group-deleted-member'), live.actor('group-kept-member')
    group, extra_a, extra_b, kept = (new_group(suffix) for suffix in ('remove-one','remove-a','remove-b','keep'))
    for user, selected in ((owner,group),(control,kept)):
        admin_write(f'/user/{user["id"]}','POST',{'group_id':selected['id']})
    old_entry = live.group('old-group-in','DeviceGroupType_Inbound',enable_for_gid=str(group['id']),
                           config={'direct_policy':1},port_range='19642')
    default_entry = live.group('default-group-in','DeviceGroupType_Inbound',enable_for_gid='1',
                               config={'direct_policy':1},port_range='19643')
    def entrance_names(person):
        live.visit(person,'/forward_rules','转发规则')
        ui.click('新建规则','.page-actions')
        options = ui.wait(lambda: ui.elements('dialog[open] select'))[0].find_elements(By.TAG_NAME,'option')
        ids = {entry.get_attribute('value') for entry in options}
        admin_ui.cancel()
        return ids
    before = entrance_names(owner)
    assert str(old_entry['id']) in before and str(default_entry['id']) not in before
    live.visit(None,'/admin/user_group','用户组')
    ids = lambda: {row['id'] for row in admin_read('/usergroup')}
    baseline = ids()
    open_row(group['name'],'删除')
    admin_ui.cancel()
    assert ids() == baseline and live.profile(owner)['group_id'] == group['id']
    default = next(row for row in ui.elements('tbody tr.resource-row') if
                   row.find_element(By.CSS_SELECTOR,'td[data-label="组 ID"]').text == '1')
    action = next(button for button in default.find_elements(By.TAG_NAME,'button') if (button.text.strip() or button.get_attribute('aria-label')) == '删除')
    if action.is_enabled():
        action.click()
        live.dialog()
    assert ids() == baseline and 1 in baseline
    open_row(group['name'],'删除')
    live.dialog()
    assert ids() == baseline - {group['id']} and live.profile(owner)['group_id'] == 1
    for selected in (extra_a,extra_b):
        ui.row(selected['name']).find_element(By.CSS_SELECTOR,'input[type=checkbox]').click()
    ui.click('删除选中')
    live.dialog()
    assert ids() == baseline - {group['id'],extra_a['id'],extra_b['id']}
    assert live.profile(control)['group_id'] == kept['id']
    assert live.profile(live.actor('default-member'))['group_id'] == 1
    assert item('/devicegroup',old_entry['id'])['enable_for_gid'] == str(group['id'])
    token = live.login(owner['name'],ui.cfg['password'])
    after = entrance_names({**owner,'token':token})
    assert str(old_entry['id']) not in after and str(default_entry['id']) in after
    return f'单删与双组选中删除读回，默认组 #1 保留。UID #{owner["id"]} 重登回到默认组、新旧入口权限随之切换，另一组和账号保持'


def dashboard_information():
    owner = live.actor('homepage-information')
    for actor in (owner,None):
        live.visit(actor,'/','概览')
        for title,label in (('站点信息','站点名称'),('后端信息','Master 版本')):
            summary = ui.driver.find_element(By.XPATH,f'//summary[normalize-space()="{title}"]')
            detail = summary.find_element(By.XPATH,'..')
            assert detail.get_dom_attribute('open') is None
            summary.click()
            ui.text(label,'main')
            if title == '后端信息':
                assert ('授权到期' in detail.text) is (actor is None)
                if actor is None:
                    original = ui.driver.current_window_handle
                    link = detail.find_element(By.LINK_TEXT,'HyperRelay 文档')
                    expected = urlsplit(link.get_attribute('href'))
                    link.click()
                    ui.wait(lambda: len(ui.driver.window_handles) == 2)
                    ui.driver.switch_to.window(next(window for window in ui.driver.window_handles if window != original))
                    try:
                        ui.wait(lambda: urlsplit(ui.driver.current_url).hostname == expected.hostname,timeout=25)
                    finally:
                        ui.driver.close()
                        ui.driver.switch_to.window(original)
                else:
                    assert not detail.find_elements(By.LINK_TEXT,'HyperRelay 文档')
            summary.click()
            assert detail.get_dom_attribute('open') is None
    return '管理员和普通用户分别展开、折叠站点与后端信息，管理员文档链接实际打开对应站点'


def site_route_gates():
    owner = live.actor('site-routes-ordinary')
    individual = live.actor('site-routes-allowed')
    baseline = live.kv('site_info')
    path = '/kv/site_info'
    admin_write(f'/user/{individual["id"]}','POST',{'allow_device':True})
    register = {'username':live.prefix+'-closed-registration','password':ui.cfg['password']}
    user_path = '/user/devicegroup'

    def menu(route):
        return bool(ui.elements(f'nav a[href="#{route}"]'))

    def guest(route):
        ui.driver.execute_script("sessionStorage.removeItem('hyperrelay.console.session')")
        ui.driver.get(ui.ROOT+'/console/#'+route)
        ui.driver.refresh()

    try:
        admin_write(path,'PUT',{**baseline,'allow_register':False,'allow_looking_glass':False,'allow_single_tunnel':False})
        guest('/login')
        ui.text('登录控制台')
        assert not ui.elements('a[href="#/register"]'), '站点关闭注册后仍显示访客注册入口'
        guest('/register')
        ui.text('当前站点已关闭注册')
        assert not ui.elements('.register-card form')
        assert live.request('/auth/register','POST',register,token='',success=False)['code'] != 0

        for role in (owner,individual,None):
            live.visit(role,'/','概览')
            assert not menu('/looking_glass')
            assert menu('/device_group') is (role is not owner)
            assert menu('/admin/users') is (role is None)
            live.visit(role,'/looking_glass','网络拨测')
            ui.text('站点未开放网络拨测')
            stopped = live.request('/user/devicegroup/looking_glass','POST',
                {'handle':'node-1','target':'192.168.0.107','method':'ping'},
                token=role['token'] if role else ui.cfg['admin'],success=False)
            assert stopped['code'] != 0
            live.visit(role,'/device_group','设备组与单端隧道')
            buttons = [button for button in ui.elements('main button') if button.text == '新建单端隧道']
            assert bool(buttons) is (role is not owner)
        assert live.request(user_path,'PUT',{'name':live.prefix+'-must-deny'},owner['token'],False)['code'] != 0
        allowed = live.fixtures_tunnel(individual,'personally-enabled')
        assert allowed['uid'] == individual['id']

        admin_write(path,'PUT',{**baseline,'allow_register':True,'allow_looking_glass':True,'allow_single_tunnel':True})
        guest('/login')
        ui.wait(lambda: ui.elements('a[href="#/register"]'))
        ui.driver.find_element(By.LINK_TEXT,'注册账号').click()
        ui.wait(lambda: ui.elements('.register-card form'))
        for role in (owner,individual,None):
            live.visit(role,'/','概览')
            ui.wait(lambda: menu('/looking_glass') and menu('/device_group'))
        live.visit(owner,'/userinfo','个人资料')
        ui.click('退出登录')
        ui.text('登录控制台')
        assert live.request('/user/info',token=owner['token'],success=False)['code'] == 401
    finally:
        admin_write(path,'PUT',baseline)
    return '关闭/开启政策在游客、普通、个人许可及管理员菜单与直接路由同步。关闭拒绝真实写入，个人许可可创建，退出后原会话 401'


def site_overview_updates():
    owner = live.actor('site-overview-observer')
    settings_path = '/kv/site_info'
    notice_path = '/kv/site_notice'
    original = live.kv('site_info')
    old_notice = admin_read(notice_path)
    initial = {**original,'title':live.prefix+' 初始站点','theme_policy':1,
               'transparent_theme_bg_desktop':'/console/coverage-mobile.png',
               'transparent_theme_bg_mobile':'/console/coverage-desktop.png'}
    new_title, new_notice = live.prefix+' 新站点',live.prefix+' 新公告'
    desktop, mobile = '/console/coverage-desktop.png','/console/coverage-mobile.png'
    admin_write(settings_path,'PUT',initial)
    admin_write(notice_path,'PUT',{'value':live.prefix+' 初始公告'})
    live.visit(owner,'/','概览')
    observer = ui.driver.current_window_handle
    ui.driver.switch_to.new_window('tab')
    editor = ui.driver.current_window_handle
    ui.driver.get(ui.ROOT+'/console/')
    live.visit(None,'/admin/settings','系统设置')
    settings = admin_ui.section('站点与注册')
    notice = admin_ui.section('站点公告')

    def submit(section, values, cancel=False):
        for key,value in values.items():
            ui.field(key,value,section+' form')
        ui.click('保存',section+' form')
        if cancel:
            admin_ui.cancel()
        else:
            live.dialog()

    def image(expected):
        ui.wait(lambda: ui.driver.execute_script(
            "return getComputedStyle(document.querySelector('.workspace')).backgroundImage.includes(arguments[0])",expected))

    try:
        fields = {'title':new_title,'transparent_theme_bg_desktop':desktop,'transparent_theme_bg_mobile':mobile}
        submit(settings,fields,True)
        submit(notice,{'value':new_notice},True)
        ui.driver.switch_to.window(observer)
        ui.reload_page('概览')
        ui.text(initial['title'])
        ui.text(live.prefix+' 初始公告')
        image(mobile)
        ui.driver.switch_to.window(editor)
        submit(settings,fields)
        submit(notice,{'value':new_notice})
        saved = live.kv('site_info')
        assert all(saved[key] == value for key,value in fields.items()) and admin_read(notice_path) == new_notice
        ui.driver.switch_to.window(observer)
        ui.reload_page('概览')
        ui.text(new_title)
        ui.text(new_notice)
        image(desktop)
        ui.driver.set_window_size(390,844)
        image(mobile)
    finally:
        ui.driver.set_window_size(1440,960)
        ui.driver.switch_to.window(editor)
        ui.driver.close()
        ui.driver.switch_to.window(observer)
        admin_write(settings_path,'PUT',original)
        admin_write(notice_path,'PUT',{'value':old_notice})
    return '两独立浏览器标签对照。取消时原站点标题、公告、背景保持，确认后普通账号刷新实际收到新标题、公告以及两套屏幕背景'


def release_menu_smoke():
    owner = live.actor('release-menu-user')
    site = live.kv('site_info')
    path = '/kv/site_info'
    admin_write(path,'PUT',{**site,'allow_looking_glass':True,'allow_single_tunnel':True})
    ordinary = {'/':'概览','/forward_rules':'转发规则','/device_group':'设备组与单端隧道','/nodes':'节点探针',
        '/looking_glass':'网络拨测','/shop':'套餐商城','/orders':'我的订单','/afflog':'邀请返佣','/userinfo':'个人资料'}
    management = {'/admin/main':'管理概览','/admin/users':'用户管理','/admin/user_group':'用户组',
        '/admin/device_group':'设备组管理','/admin/plans':'套餐管理','/admin/orders':'订单管理',
        '/admin/afflog':'返佣记录','/admin/redeem':'兑换码管理','/admin/settings':'系统设置','/admin/push_settings':'推送设置'}
    try:
        for actor, routes in ((owner,ordinary),(None,management)):
            live.visit(actor,'/','概览')
            for route, title in routes.items():
                selector = f'nav a[href="#{route}"]'
                ui.wait(lambda: ui.elements(selector))[0].click()
                ui.text(title,'h1')
                ui.wait(lambda: ui.elements(selector+'[aria-current=page]'))
                assert not ui.elements('main [role=alert]')
                ui.check(True,f'最终构建菜单访问 {route} {title}')
    finally:
        admin_write(path,'PUT',site)
    return '最终构建逐一点击 9 个普通菜单与 10 个管理菜单'


def reorder_resource(path, create, route, heading, label):
    first, second = (create(label + tag) for tag in ('-a', '-b'))
    live.visit(None, route, heading)
    for row, order in ((first, 75), (second, 15), (first, 5)):
        read = lambda: item(path, row['id'])
        open_row(row['name'], '排序', 'show_order', read()['show_order'])
        admin_ui.cancel()
        absent_write(path, read, row['name'], '排序', {'show_order': order}, label='确认')
        assert read()['show_order'] == order
        ui.reload_page(heading)
    api_positions = [row['id'] for row in admin_read(path)]
    assert api_positions.index(first['id']) < api_positions.index(second['id'])
    labels = [row.text for row in ui.elements('tbody tr')]
    assert labels.index(ui.row(first['name']).text) < labels.index(ui.row(second['name']).text)
    return first, second


def group_order():
    first, second = reorder_resource('/usergroup', new_group, '/admin/user_group', '用户组', 'group-order')
    assert all(item('/usergroup', row['id'])['user_count'] == 0 for row in (first, second))
    return f'用户组 #{first["id"]}、#{second["id"]} 排序为 5/15，取消、刷新和成员数核对通过'


def plans_order():
    first, second = reorder_resource('/shop/plan', plan, '/admin/plans', '套餐管理', 'plan-order')
    owner = live.actor('plan-order-buyer')
    plans = live.data('/user/shop/plan', token=owner['token'])
    available = [row['id'] for row in plans]
    assert available.index(first['id']) < available.index(second['id'])
    live.visit(owner, '/shop', '套餐商城')
    ui.text(second['name'])
    headings = [row.text for row in ui.elements('main section h2')]
    assert headings.index(first['name']) < headings.index(second['name'])
    return f'套餐 #{first["id"]}、#{second["id"]} 保存排序 5/15，商城实际以同样顺序展示'


def edit_accounting(affiliate):
    label = 'commission' if affiliate else 'wallet'
    first, second = (live.actor(label + tag) for tag in ('-first', '-second'))
    route, page = ('/admin/afflog', '返佣记录') if affiliate else ('/admin/orders', '订单管理')
    path = '/admin/aff/log' if affiliate else '/admin/shop/order'
    balance = 'aff_balance' if affiliate else 'balance'
    admin_write(('/aff/log' if affiliate else '/shop/order')+'/accounting', 'POST',
                {'uid': second['id'], 'amount': '5.00', 'message': live.prefix + '-seed-' + label})
    baseline = [live.profile(owner) for owner in (first, second)]

    def records(owner):
        return live.data('/user/aff/log?size=100' if affiliate else '/user/shop/order?size=100', token=owner['token']) or []

    prior = {owner['id']: records(owner) for owner in (first, second)}
    live.visit(None, route, page)
    message = live.prefix + '-edited-' + label

    def revise(final_amount, *, confirm):
        ui.click('手工记账')
        live.preview_adjustment({'uid': first['id'], 'amount': '1.22', 'message': message+'-draft'})
        ui.text(first['name'], 'dialog[open]')
        ui.click('返回修改', 'dialog[open]')
        assert dialog_value('uid') == str(first['id'])
        assert dialog_value('amount') == '1.22' and dialog_value('message') == message+'-draft'
        live.preview_adjustment({'uid': second['id'], 'amount': final_amount, 'message': message})
        ui.text(second['name'], 'dialog[open]')
        ui.text(message, 'dialog[open]')
        assert records(first) == prior[first['id']] and records(second) == prior[second['id']]
        if confirm:
            live.dialog()
        else:
            admin_ui.cancel()

    revise('-1.23', confirm=False)
    assert live.profile(second)[balance] == baseline[1][balance]
    revise('-1.23', confirm=True)
    after = live.profile(second)
    assert Decimal(after[balance]) == Decimal('3.77') and live.profile(first)[balance] == baseline[0][balance]
    counterpart = 'balance' if affiliate else 'aff_balance'
    assert after[counterpart] == baseline[1][counterpart]
    new = [row for row in records(second) if row['message'] == message]
    assert len(new) == 1 and Decimal(new[0]['amount']) == Decimal('-1.23')
    assert {row['id'] for row in prior[second['id']]} <= {row['id'] for row in records(second)}
    ui.reload_page(page)
    ui.row(message)
    if affiliate:
        ui.click('手工记账')
        live.preview_adjustment({'uid': second['id'], 'amount': '-3.78', 'message': message+'-rejected'})
        live.rejects()
        assert live.profile(second)[balance] == after[balance]
        assert all(row['message'] != message+'-rejected' for row in records(second))
    return f'由预览 UID #{first["id"]} 改为 UID #{second["id"]}，仅确认记录 #{new[0]["id"]} 扣 1.23，余额 5.00 → 3.77'


def ledger_wallet():
    return edit_accounting(False)


def ledger_affiliate():
    return edit_accounting(True)


def code_overwrite():
    owner = live.actor('redeem-observer')
    old, new = (plan('redeem-' + tag) for tag in ('old', 'new'))
    code = live.prefix + '-overwrite'
    other = live.prefix + '-unchanged'

    def read(value):
        return admin_read('/shop/redeem?' + urlencode({'code': value}))

    def submit(product, discount, count, value, accept=True):
        ui.click('导入兑换码')
        for key, field in {'plan_id': product['id'], 'discount_ratio': discount, 'count': count, 'codes': value}.items():
            ui.field(key, field)
        if accept:
            live.dialog()
        else:
            admin_ui.cancel()

    live.visit(None, '/admin/redeem', '兑换码管理')
    submit(old, '.5', 4, code+'\n'+other)
    untouched = read(other)
    original = read(code)[0]
    submit(new, '.5', 4, code, accept=False)
    ui.reload_page('兑换码管理')
    assert read(code) == [original]
    for values in ((new,'.5',4), (new,'.8',4), (new,'.8',2)):
        submit(*values, code)
        row, = read(code)
        assert row['id'] == original['id'] and row['code'] == code
        assert (row['plan_id'], Decimal(row['discount_ratio']), row['count']) == (values[0]['id'], Decimal(values[1]), values[2])
    ui.reload_page('兑换码管理')
    ui.row(code)
    assert read(other) == untouched
    reply = live.data('/user/shop/redeem?' + urlencode({'code': code}), token=owner['token'])
    assert reply['id'] == new['id'] and Decimal(reply['price']) == Decimal('2.00')
    live.visit(owner, '/shop', '套餐商城')
    ui.click('卡密兑换')
    live.dialog({'code': code})
    ui.text('¥2.00')
    return f'兑换码 #{original["id"]} 单独更换套餐、折扣和次数，ID 保持，商城最新报价 2.00，另一条码保持'


def sign_in(name, password, *, enter=False):
    ui.field('username', name, '.login-form')
    field = ui.field('password', password, '.login-form')
    if enter:
        field.send_keys(Keys.ENTER)
    else:
        ui.click('登录', '.login-form')


def authentication():
    owner = live.actor('login-person')
    password = ui.cfg['password']
    browser_admin = live.login(ui.cfg['admin_name'], ui.cfg['admin_password'])
    admin_ui.move_session(browser_admin, '/', '概览')
    ui.click('退出登录')
    ui.text('登录控制台', 'main')
    # Reaching the protected route as a visitor keeps the real login form available.
    ui.navigate('/admin/users')
    assert ui.wait(lambda: ui.elements('a[href*="/register"]'))
    ui.click('登录', '.login-form')
    assert ui.driver.find_element(By.NAME,'username').get_attribute('validationMessage')
    ui.click('显示密码')
    assert ui.driver.find_element(By.NAME,'password').get_attribute('type') == 'text'
    ui.click('隐藏密码')
    assert ui.driver.find_element(By.NAME,'password').get_attribute('type') == 'password'
    sign_in(owner['name'], 'invalid-' + password)
    ui.text('密码', '[role=alert]')
    assert not ui.driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
    ui.navigate('/login')
    sign_in(owner['name'], password, enter=True)
    ui.text('概览', 'h1')
    session = ui.driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
    ui.reload_page('概览')
    assert live.data('/user/info', token=session)['id'] == owner['id']
    assert not ui.elements('nav a[href^="#/admin/"]')
    assert live.request('/admin/user', token=session, success=False)['code'] == 403
    ui.click('退出登录')
    ui.text('登录控制台', 'main')
    assert live.request('/user/info', token=session, success=False)['code'] == 401
    admin_write(f'/user/{owner["id"]}', 'POST', {'banned': True})
    sign_in(owner['name'], password)
    ui.wait(lambda: ui.elements('[role=alert]'))
    assert not ui.driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
    admin_write(f'/user/{owner["id"]}', 'POST', {'banned': False})
    sign_in(owner['name'], password)
    ui.text('概览', 'h1')
    ui.click('退出登录')
    ui.text('登录控制台', 'main')
    sign_in(ui.cfg['admin_name'], ui.cfg['admin_password'])
    ui.text('概览', 'h1')
    assert ui.elements('nav a[href^="#/admin/"]')
    ui.reload_page('概览')
    return f'普通账号 #{owner["id"]} 按钮/回车登录，错误凭据、封禁、解封、权限、重载和退出失效均核对'


def change_password():
    owner = live.actor('password-person')
    old_password, next_password = ui.cfg['password'], secrets.token_hex(12)
    sibling = live.login(owner['name'], old_password)
    live.visit(owner, '/userinfo', '个人资料')

    def form(current, new, confirmation=None):
        ui.click('修改密码')
        for key,value in {'old_password':current,'new_password':new,'confirmation':new if confirmation is None else confirmation}.items():
            ui.field(key,value)

    form(old_password,next_password)
    for key in ('old_password', 'new_password', 'confirmation'):
        field = form_element(key)
        value = field.get_attribute('value')
        control = field.find_element(By.XPATH, '../button')
        assert field.get_attribute('type') == 'password' and control.get_attribute('aria-label').startswith('显示')
        control.click()
        assert field.get_attribute('type') == 'text' and control.get_attribute('aria-label').startswith('隐藏')
        assert field.get_attribute('value') == value
        control.click()
        assert field.get_attribute('type') == 'password' and field.get_attribute('value') == value
    admin_ui.cancel()
    assert live.profile({'token': sibling})['id'] == owner['id']
    form('wrong-'+old_password,next_password)
    live.rejects()
    form(old_password,next_password,'mis-matched')
    live.rejects(message='两次输入的密码不同')
    assert live.profile({'token': sibling})['id'] == owner['id']
    form(old_password,next_password)
    live.dialog()
    assert live.request('/user/info',token=sibling,success=False)['code'] == 401
    assert live.request('/auth/login','POST',{'username':owner['name'],'password':old_password},token='',success=False)['code'] != 0
    owner['token']=live.login(owner['name'],next_password)
    live.visit(owner,'/userinfo','个人资料')
    form(next_password,'')
    live.dialog()
    generated = ui.wait(lambda: next((element.get_attribute('value') for element in ui.elements('main input[readonly]') if element.get_attribute('value')), None))
    assert live.profile({'token':live.login(owner['name'],generated)})['id'] == owner['id']
    ui.check(True, '09-03 逐项显隐、密码取消、旧密码/确认错误、成功、旧会话撤销和生成密码实际登录')
    return f'账户 #{owner["id"]} 改密、自动生成、另一个已登录会话失效与显示/隐藏全部验证'


def admin_password_reset():
    owner, other = live.actor('reset-command-user'), live.actor('reset-control-user')
    old = ui.cfg['password']
    replacement = secrets.token_hex(12)
    live.visit(None,'/admin/users','用户管理')
    open_row(owner['name'],'重置密码')
    ui.field('new_password',replacement)
    admin_ui.cancel()
    assert live.profile(owner)['id'] == owner['id']
    assert live.login(owner['name'],old)
    open_row(owner['name'],'重置密码')
    live.dialog({'new_password':replacement})
    current = live.login(owner['name'],replacement)
    assert live.request('/auth/login','POST',{'username':owner['name'],'password':old},token='',success=False)['code'] != 0
    assert live.request('/user/info',token=owner['token'],success=False)['code'] == 401
    open_row(owner['name'],'重置密码')
    live.dialog()
    items = [control.get_attribute('value') for control in ui.elements('main input[readonly]')
             if control.find_element(By.XPATH,'..').text == '新密码']
    assert items, '管理员留空重置后未提供可复制的生成密码'
    generated, = items
    assert len(generated) >= 12 and generated != replacement
    assert live.profile({'token':live.login(owner['name'],generated)})['id'] == owner['id']
    assert live.request('/auth/login','POST',{'username':owner['name'],'password':replacement},token='',success=False)['code'] != 0
    assert live.request('/user/info',token=current,success=False)['code'] == 401
    assert live.profile(other)['id'] == other['id']
    ui.click('复制新密码')
    assert ui.driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])') == generated
    return f'管理员重置 UID #{owner["id"]} 的取消、指定和随机生成全部真实验证，旧会话失效且另一账号保持'


def invite_change():
    owner, other = (live.actor('invite-' + tag) for tag in ('a', 'b'))
    initial, conflict, new = (live.prefix.replace('-','') + tag for tag in ('old','taken','changed'))
    for person,value in ((owner,initial),(other,conflict)):
        admin_write(f'/user/{person["id"]}', 'POST', {'invite_code':value})
    invited = live.data('/auth/register','POST',{'username':live.prefix+'-old-invitee','password':ui.cfg['password'],'invite_code':initial},token='')
    assert live.profile({'token':invited})['inviter'] == owner['id']
    live.visit(owner,'/userinfo','个人资料')
    ui.click('修改邀请码')
    assert dialog_value('invite_code') == initial
    ui.field('invite_code','')
    ui.click('确认','dialog[open]')
    assert form_element('invite_code').get_attribute('validationMessage')
    admin_ui.cancel()
    ui.click('修改邀请码')
    live.rejects({'invite_code':conflict})
    assert live.profile(owner)['invite_code'] == initial
    ui.click('修改邀请码')
    live.dialog({'invite_code':new})
    ui.reload_page('个人资料')
    assert live.profile(owner)['invite_code'] == new
    ui.click('生成邀请码')
    admin_ui.cancel()
    assert live.profile(owner)['invite_code'] == new
    ui.click('生成邀请码')
    live.dialog()
    ui.reload_page('个人资料')
    issued = live.profile(owner)['invite_code']
    assert issued not in (initial,new,conflict)
    live.visit(owner, '/afflog','邀请返佣')
    ui.click('复制邀请链接')
    ui.text('已复制')
    link = ui.driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])')
    assert link.endswith('/register/'+issued)
    original_site = live.kv('site_info')
    try:
        admin_write('/kv/site_info','PUT',{**original_site,'register_policy':2,'register_captcha_policy':0})
        for value in (initial,new):
            rejected = live.request('/auth/register','POST',{'username':live.prefix+'-obsolete','password':ui.cfg['password'],'invite_code':value},token='',success=False)
            assert rejected['code'] != 0
        token=live.data('/auth/register','POST',{'username':live.prefix+'-new-invitee','password':ui.cfg['password'],'invite_code':issued},token='')
        assert live.profile({'token':token})['inviter'] == owner['id']
    finally:
        admin_write('/kv/site_info','PUT',original_site)
    assert live.profile({'token':invited})['inviter'] == owner['id']
    return f'UID #{owner["id"]} 的旧码、手填、重复拒绝、取消生成、新链接和历史邀请关系均核对'


def pending_order_cancel():
    buyer = live.actor('cancel-order')
    ui.cfg.setdefault('fixture_key',secrets.token_hex(18))
    with live.checkout_provider() as (url,key,visits):
        admin_write('/kv/payment_info','PUT',{'min_deposit':1,'gateways':[{'name':'accept-order-cancel','type':'epay','enable':True,
            'url':url,'pid':'102','secret':key,'callback_host':ui.ROOT,'fee_ratio':0}]})
        before = live.profile(buyer)['balance']
        live.visit(buyer,'/shop','套餐商城')
        ui.click('充值')
        live.dialog({'amount':'3.10','gateway_name':'accept-order-cancel'})
        checkout = ui.wait(lambda: next((link.get_attribute('href') for link in ui.elements('main a') if '打开付款页面' in link.text),None))
        number = parse_qs(urlsplit(checkout).query)['out_trade_no'][0]

        def read():
            return next(item for item in live.data('/user/shop/order?size=100',token=buyer['token']) if item['order_no']==number)

        record=read()
        live.visit(buyer,'/orders','我的订单')
        ui.row_action(number,'取消订单')
        admin_ui.cancel()
        assert read()==record
        ui.row_action(number,'取消订单')
        live.dialog()
        ui.reload_page('我的订单')
        ui.row(number)
        saved=read()
        assert saved['status']=='OrderStatus_Closed' and not saved.get('paid_time')
        assert all(saved[key]==record[key] for key in ('uid','amount','order_no','open_time'))
        assert live.profile(buyer)['balance']==before
        assert not any((button.text.strip() or button.get_attribute('aria-label'))=='继续支付' for button in ui.row(number).find_elements(By.TAG_NAME,'button'))
        assert live.request('/user/shop/get_deposit/'+number,token=buyer['token'],success=False)['code']!=0
        live.visit(None,'/admin/orders','订单管理')
        assert '已关闭' in ui.row(number).text and visits == []
    return f'订单 #{saved["id"]} 取消弹窗保持待付，确认后只关闭该单，管理员与本人一致且原余额保留'


def query_period():
    buyer=live.actor('dashboard-order')
    ui.cfg.setdefault('fixture_key',secrets.token_hex(18))
    with live.checkout_provider() as (url,key,visits):
        admin_write('/kv/payment_info','PUT',{'min_deposit':1,'gateways':[{'name':'accept-dashboard','type':'epay','enable':True,
            'url':url,'pid':'102','secret':key,'callback_host':ui.ROOT,'fee_ratio':0}]})
        live.visit(buyer,'/shop','套餐商城')
        ui.click('充值')
        live.dialog({'amount':'3.24','gateway_name':'accept-dashboard'})
        order=live.data('/user/shop/order?size=100',token=buyer['token'])[0]
        assert order['status']=='OrderStatus_Open'
        live.visit(None,'/admin/main','管理概览')
        ui.select('main select','yesterday')
        ui.text('昨日计费流量排行')
        ui.select('main select','today')
        ui.text('今日计费流量排行')
        assert live.data('/user/shop/order?size=100',token=buyer['token'])[0]==order
        current=live.data('/admin/statistic')
        live.visit(None,'/admin/orders','订单管理')
        ui.row_action(order['order_no'],'确认收款')
        live.dialog()
        after=live.data('/admin/statistic')
        assert round(after['income_today']-current['income_today'],2)==3.24
        live.visit(None,'/admin/main','管理概览')
        ui.click('刷新数据')
        assert live.page_value('今日收入') == f'¥{after["income_today"]:.2f}'
        assert live.profile(buyer)['balance']=='3.24'
        saved=live.data('/user/shop/order?size=100',token=buyer['token'])[0]
        ui.select('main select','yesterday')
        ui.text('昨日实测流量排行')
        assert live.data('/user/shop/order?size=100',token=buyer['token'])[0]==saved
    return f'订单 #{order["id"]} 补单 3.24 后今日入账与仪表盘刷新一致，排行时段切换保持原单'


def user_metadata():
    owner, control = (live.actor('user-meta-' + tag) for tag in ('target', 'control'))
    group, offer = new_group('user-meta'), plan('user-meta')
    saved_control = live.profile(control)
    user_path = '/user?' + urlencode({'id': owner['id']})
    def current():
        return item(user_path, owner['id'])
    live.visit(None, '/admin/users', '用户管理')
    old_name = owner['name']
    revised_name = old_name + '-revised'
    open_row(old_name, '编辑', 'username', old_name)
    admin_ui.cancel()
    absent_write(user_path, current, old_name, '编辑', {'username': revised_name})
    assert current()['username'] == revised_name
    for field,value in (('note','验收专用备注'),('group_id',group['id']),('plan_id',offer['id']),
                        ('allow_device',True),('auto_renew',True),('admin',True),('admin',False),
                        ('allow_device',False),('auto_renew',False),('banned',True),('banned',False)):
        live.visit(None,'/admin/users','用户管理')
        open_row(revised_name,'编辑')
        live.dialog({field:value},'保存')
        assert current()[field] == value, field
        if field=='admin':
            token=live.login(revised_name,ui.cfg['password'])
            admin_ui.move_session(token,'/','概览')
            assert bool(ui.elements('nav a[href^="#/admin/"]')) == value
        if field=='banned' and value:
            assert live.request('/auth/login','POST',{'username':revised_name,'password':ui.cfg['password']},token='',success=False)['code'] != 0
    owner['token']=live.login(revised_name,ui.cfg['password'])
    info=live.profile(owner)
    assert (info['id'],info['username'],info['group_id'],info['plan_id'])==(owner['id'],revised_name,group['id'],offer['id'])
    live.visit(owner,'/userinfo','个人资料')
    for value in (revised_name,group['name'],offer['name']): ui.text(value)
    assert live.profile(control)==saved_control
    return f'UID #{owner["id"]} 的名称、备注、套餐、分组和四类开关逐项保存，另一账号保持'


def individual_plan_sync():
    owner, control = (live.actor('sync-' + tag) for tag in ('target','control'))
    default, changed = new_group('sync-old'), new_group('sync-new')
    old = plan('sync-old',group_id=default['id'])
    new = plan('sync-new',group_id=changed['id'],traffic=9*1024**3,max_rules=13,speed_limit=150000,ip_limit=7,connection_limit=80,multiple=2)
    initial={'plan_id':old['id'],'traffic_enable':1024**3,'traffic_used':1024,'group_id':default['id'],
             'max_rules':9,'expire':2000000000,'speed_limit':100000,'ip_limit':3,'connection_limit':23}
    ledger=lambda: live.data('/user/shop/order?size=100',token=owner['token']) or []
    baseline=ledger()
    counterpart=live.profile(control)
    path=f'/user/{owner["id"]}'
    cases=(
        ({},{}),
        ({'sync_traffic':True},{'traffic_enable':new['traffic'],'traffic_used':0}),
        ({'sync_group':True},{'group_id':changed['id']}),
        ({'sync_rules':True},{'max_rules':13}),
        ({'sync_limits':True},{'speed_limit':150000,'ip_limit':7,'connection_limit':80}),
        ({'calc_expire':True},{'expire':initial['expire']+60*86400}),
        ({key:True for key in ('sync_traffic','sync_group','sync_rules','sync_limits','calc_expire')},
         {'traffic_enable':new['traffic'],'traffic_used':0,'group_id':changed['id'],'max_rules':13,
          'speed_limit':150000,'ip_limit':7,'connection_limit':80,'expire':initial['expire']+60*86400}),
    )
    for choices,expected in cases:
        admin_write(path,'POST',initial)
        before=live.profile(owner)
        live.visit(None,'/admin/users','用户管理')
        open_row(owner['name'],'编辑用户套餐','plan_id',old['id'])
        for name,value in choices.items(): ui.field(name,value)
        admin_ui.cancel()
        assert live.profile(owner)==before
        open_row(owner['name'],'编辑用户套餐','plan_id',old['id'])
        live.dialog({'plan_id':new['id'],**choices})
        actual=live.profile(owner)
        for field,value in {**initial,**expected,'plan_id':new['id']}.items():
            assert actual[field]==value,(field,actual[field],value)
        assert actual['balance']==before['balance'] and ledger()==baseline
        assert live.profile(control)==counterpart
    live.visit(owner,'/userinfo','个人资料')
    ui.text(new['name'])
    ui.text('9 GiB')
    ui.check(True, f'M11-04 单勾五项、多勾和空勾完成，UID #{owner["id"]} 的权益和账本逐项读回')
    return f'账户 #{owner["id"]} 的套餐和权益同步含流量清零、到期和未选项，真实读取一致，规则数据面另核'


def notice_edit():
    owner=live.actor('notice-observer')
    original=admin_read('/kv/site_notice')
    target=f'{live.prefix} 公告文字'
    live.visit(None,'/admin/settings','系统设置')
    scope=admin_ui.section('站点公告')

    def save_notice(value, confirm=True):
        ui.field('value',value,scope+' form')
        ui.click('保存',scope)
        if confirm:
            live.dialog()
        else:
            admin_ui.cancel()

    try:
        ui.wait(lambda: ui.elements(scope+' textarea[name=value]'))
        assert ui.elements(scope+' textarea[name=value]')[0].get_attribute('value')==original
        save_notice(target+'\n第二行',False)
        assert live.data('/user/kv/site_notice',token=owner['token'])==original
        save_notice(target+'\n第二行')
        live.visit(owner,'/','概览')
        ui.text(target)
        ui.text('第二行')
        live.visit(None,'/admin/settings','系统设置')
        styled=('<h2>公告标题</h2><p><strong>'+target+'</strong></p><ul><li>第二行</li></ul>'
                '<table><tbody><tr><th>表头</th><td>测试表格</td></tr></tbody></table>'
                '<p><a href="/console/#/shop">公告里的商城入口</a></p>'
                '<iframe title="隐藏的测试框架"></iframe><object title="隐藏的测试对象"></object>')
        ui.field('value',styled,scope+' form')
        ui.click('保存',scope)
        ui.text(target,'dialog[open] strong')
        ui.text('测试表格','dialog[open] td')
        ui.text('公告标题','dialog[open] h3')
        assert not ui.driver.find_elements(By.CSS_SELECTOR, 'dialog[open] .announcement :is(iframe,object)')
        assert live.data('/user/kv/site_notice',token=owner['token'])==target+'\n第二行'
        live.dialog()
        live.visit(owner,'/','概览')
        ui.text(target,'main .announcement strong')
        ui.text('第二行','main .announcement li')
        ui.text('公告标题','main .announcement h3')
        ui.text('测试表格','main .announcement td')
        assert not ui.driver.find_elements(By.CSS_SELECTOR, 'main .announcement :is(iframe,object)')
        ui.driver.find_element(By.LINK_TEXT,'公告里的商城入口').click()
        ui.text('套餐商城','h1')
        assert live.data('/user/kv/site_notice',token=owner['token'])==styled
        live.visit(None,'/admin/settings','系统设置')
        save_notice('')
        live.visit(owner,'/','概览')
        ui.text('暂无公告')
        assert live.data('/user/kv/site_notice',token=owner['token'])==''
    finally:
        admin_write('/kv/site_notice','PUT',{'value':original})
    return f'UID #{owner["id"]} 首页核对旧公告、取消、纯文本、富文本预览/发布、禁止嵌入和清空'


def site_config_json():
    original = live.kv('site_info')
    path = '/kv/site_info'
    owner = live.actor('site-json-observer')
    updated = {**original, 'title': live.prefix + '-site-json'}
    live.visit(None, '/admin/settings', '系统设置')
    scope = admin_ui.section('站点与注册')
    ui.click('编辑 JSON', scope)

    def save(raw):
        ui.field('raw', raw, scope)
        ui.click('保存', scope)

    try:
        raw = ui.wait(lambda: next(iter(ui.elements(scope + ' textarea[name="raw"]')), None))
        assert json.loads(raw.get_attribute('value')) == original
        save('{"title":')
        ui.click('确认', 'dialog[open]')
        ui.wait(lambda: ui.elements('dialog[open] [role=alert]'))
        assert live.kv('site_info') == original
        admin_ui.cancel()
        save(json.dumps(updated))
        live.dialog()
        ui.click('表单', scope)
        assert ui.wait(lambda: next((element for element in ui.elements(scope + ' input[name="title"]')
                                    if element.get_attribute('value') == updated['title']), None))
        assert live.kv('site_info') == updated
        live.visit(owner, '/', '概览')
        ui.text(updated['title'])
    finally:
        admin_write(path, 'PUT', original)
    return '站点配置 JSON 破损拒绝且服务端原值保持，合法保存后表单和普通用户页面均读回'


def affiliate_transfer_edit():
    owner=live.actor('commission-transfer')
    admin_write('/aff/log/accounting','POST',{'uid':owner['id'],'amount':'5.00','message':live.prefix+'-existing'})
    record=lambda: live.data('/user/aff/log?size=100',token=owner['token']) or []
    orders=lambda: live.data('/user/shop/order?size=100',token=owner['token']) or []
    opening, source, initial_orders=live.profile(owner),record(),orders()
    live.visit(owner,'/afflog','邀请返佣')
    ui.click('转入余额')
    ui.field('amount','2.14')
    ui.field('amount','1.25')
    admin_ui.cancel()
    assert live.profile(owner)==opening and record()==source and orders()==initial_orders
    for amount in ('100.00','1.001'):
        ui.click('转入余额')
        live.rejects({'amount':amount})
        assert live.profile(owner)==opening and record()==source and orders()==initial_orders
    ui.click('转入余额')
    live.dialog({'amount':'1.25'})
    ui.reload_page('邀请返佣')
    current=live.profile(owner)
    assert (current['aff_balance'],current['balance'])==('3.75','1.25')
    adjustment,=[row for row in record() if row['id'] not in {prior['id'] for prior in source}]
    wallet,=[row for row in orders() if row['id'] not in {prior['id'] for prior in initial_orders}]
    assert Decimal(wallet['amount'])==abs(Decimal(adjustment['amount']))==Decimal('1.25')
    assert all(row in record() for row in source)
    return f'UID #{owner["id"]} 佣金划转 1.25，历史保留，佣金 5.00→3.75，钱包 0→1.25，非法输入和取消无写入'


def recharge_orders():
    buyer, outsider = live.actor('paying'), live.actor('outside')
    ui.cfg.setdefault('fixture_key', secrets.token_hex(18))
    orders = lambda: live.data('/user/shop/order?size=100', token=buyer['token']) or []
    balance = lambda: Decimal(live.profile(buyer)['balance'])
    income = lambda: Decimal(str(admin_read('/statistic')['income_today'])).quantize(Decimal('0.01'))
    with live.checkout_provider() as (endpoint, key, visits):
        def gateway(name, rate, enabled=True):
            return {'name': name, 'type': 'epay', 'enable': enabled, 'url': endpoint,
                    'pid': '103', 'secret': key, 'callback_host': ui.ROOT, 'fee_ratio': rate}

        def payment(rate):
            return {'min_deposit': 2, 'gateways': [gateway('pay-a', 0), gateway('pay-b', rate),
                                                  gateway('pay-off', 0, False)]}

        def checkout_link():
            return ui.wait(lambda: next((a for a in ui.elements('main a') if '打开付款页面' in a.text), None))

        opening, initial_income = balance(), income()
        admin_write('/kv/payment_info', 'PUT', payment(.01))
        live.visit(buyer, '/shop', '套餐商城')
        ui.click('充值')
        options = form_element('gateway_name').find_elements(By.TAG_NAME, 'option')
        assert not any(option.get_attribute('value') == 'pay-off' for option in options)
        assert any('1%' in option.text and 'pay-b' in option.text for option in options)
        ui.field('gateway_name', 'pay-a')
        for amount in ('', '0', '-1', '1.99'):
            ui.field('amount', amount)
            ui.click('确认', 'dialog[open]')
            ui.wait(lambda: form_element('amount').get_attribute('validationMessage') or
                    ui.elements('dialog[open] [role=alert]'))
            assert not orders() and balance() == opening
        ui.field('amount', '6')
        ui.field('gateway_name', 'pay-a')
        ui.field('amount', '10')
        ui.field('gateway_name', 'pay-b')
        admin_ui.cancel()
        assert not orders() and balance() == opening and not visits
        assert live.request('/user/shop/deposit', 'POST', {'amount': 10, 'gateway_name': 'pay-off'},
                            buyer['token'], success=False)['code'] != 0

        admin_write('/kv/payment_info', 'PUT', payment(.02))
        ui.click('刷新商城')
        ui.click('充值')
        ui.wait(lambda: any('pay-b' in option.text and '2%' in option.text
                           for option in form_element('gateway_name').find_elements(By.TAG_NAME, 'option')))
        live.dialog({'amount': '10.00', 'gateway_name': 'pay-b'})
        link = checkout_link()
        query = {key: value[0] for key, value in parse_qs(urlsplit(link.get_attribute('href')).query).items()}
        number = query['out_trade_no']
        assert Decimal(query['money']) == Decimal('10.20')
        assert Decimal(orders()[0]['amount']) == Decimal('10.00')
        assert live.request(f'/user/shop/get_deposit/{number}', token=outsider['token'], success=False)['code'] != 0

        valid = {key: query[key] for key in ('pid', 'out_trade_no', 'money', 'type')}
        valid.update(trade_no='acceptance-fee-' + live.prefix, trade_status='TRADE_SUCCESS')

        def notify(values, *, invalid_sign=False):
            pairs = '&'.join(f'{name}={value}' for name, value in sorted(values.items()))
            signature = '0' * 32 if invalid_sign else hashlib.md5((pairs + key).encode()).hexdigest()
            url = ui.ROOT + '/api/v1/payment/epay/notify?' + urlencode({**values, 'sign': signature, 'sign_type': 'MD5'})
            try:
                with urlopen(url, context=ui.SSL, timeout=10) as result:
                    return result.read().strip()
            except HTTPError as response:
                return response.read().strip()

        assert notify(valid, invalid_sign=True) != b'success'
        assert notify({**valid, 'money': '10.00'}) != b'success'
        assert notify({**valid, 'pid': '7777'}) != b'success'
        assert orders()[0]['status'] == 'OrderStatus_Open' and balance() == opening
        link.click()
        ui.text('我的订单','h1')
        ui.row(number)

        def details(order_number):
            ui.row_action(order_number, '详情')
            ui.wait(lambda: any(e.get_attribute('value') == order_number for e in ui.elements('dialog[open] input[readonly]')))
            ui.click('复制订单号', 'dialog[open]')
            actual = ui.driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])')
            assert actual == order_number
            ui.click('关闭', 'dialog[open]')

        details(number)
        ui.row_action(number, '继续支付')
        live.dialog()
        checkout_link().click()
        ui.text('我的订单','h1')
        assert '已完成' in ui.row(number).text and visits == [number, number]
        assert notify(valid) == b'success' and balance() == opening + Decimal('10.00')
        assert income() == initial_income + Decimal('10.00')
        assert sum(row['order_no'] == number for row in orders()) == 1
        assert live.request(f'/user/shop/get_deposit/{number}', token=buyer['token'], success=False)['code'] != 0
        details(number)

        live.visit(buyer, '/shop', '套餐商城')
        ui.click('充值')
        live.dialog({'amount': '3.00', 'gateway_name': 'pay-a'})
        second_query = {key: value[0] for key, value in parse_qs(
            urlsplit(checkout_link().get_attribute('href')).query).items()}
        another = second_query['out_trade_no']
        assert another != number
        live.visit(buyer, '/orders', '我的订单')
        ui.row_action(another, '取消订单')
        live.dialog()
        assert '已关闭' in ui.row(another).text
        closed_notice = {key: second_query[key] for key in ('pid','out_trade_no','money','type')}
        closed_notice.update(trade_no='acceptance-closed-'+live.prefix,trade_status='TRADE_SUCCESS')
        assert notify(closed_notice) != b'success'
        assert live.request(f'/user/shop/get_deposit/{another}', token=buyer['token'], success=False)['code'] != 0
        details(another)
        assert balance() == opening + Decimal('10.00') and income() == initial_income + Decimal('10.00')
    ui.check(True, 'M06-01 充值金额与通道换选、取消不创建单、费率 1%→2% 随刷新生效')
    ui.check(True, '07-02 待付、完成、关闭详情和剪贴板，跨用户与已关闭/完成继续支付拒绝')
    return '收银台实付 10.20 元、钱包和今日收入均仅增 10.00；拒绝错签名、金额、商户、已取消回调和停用通道，重试不重复入账'


def change_ping_target():
    observer = live.actor('ping-observer')
    first = live.group('ping-first', 'DeviceGroupType_AgentOnly')
    second = live.group('ping-second', 'DeviceGroupType_AgentOnly')
    target_a = ui.cfg['target'].rsplit(':', 1)[0]
    target_b = ui.cfg['ping_alternate']
    live.run_dir = Path(tempfile.mkdtemp(prefix='ping-accept-', dir=ui.ARTIFACTS))
    first_handle, second_handle = (f'node-{group["id"]}' for group in (first, second))
    with live.run_node(first, allowed_targets=[target_a, target_b]), live.run_node(second, allowed_targets=[target_a, target_b]):
        live.visit(observer, '/looking_glass', '网络拨测')
        ui.click('开始拨测')
        ui.field('handle', first_handle)
        ui.field('target', target_a)
        ui.field('handle', second_handle)
        ui.field('target', target_b)
        admin_ui.cancel()
        assert not ui.elements('.result-text')
        ui.click('开始拨测')
        live.dialog({'handle': second_handle, 'target': target_b})
        ui.text(second['name'], '.result-text')
        ui.text(target_b, '.result-text')
        ui.text('0% packet loss', '.result-text')
        time.sleep(3.2)
        ui.click('开始拨测')
        live.dialog({'handle': second_handle, 'target': target_a})
        ui.text(second['name'], '.result-text')
        ui.text(target_a, '.result-text')
        ui.text('0% packet loss', '.result-text')
    return f'先选节点 #{first["id"]} 和 {target_a}，换为 #{second["id"]} 和 {target_b} 后取消。重新选择第二节点，两目标均实际 Ping，无丢包'


def rule_folders():
    owner = live.actor('folder-owner')
    entry = live.group('folder-entry', 'DeviceGroupType_Inbound', port_range='19630-19634', config={'direct_policy': 1})
    target = ui.cfg['target']
    rules = [live.request('/user/forward', 'PUT', {'name': f'{live.prefix}-folder-rule-{index}',
              'device_group_in': entry['id'], 'listen_port': 19630 + index, 'dest': [target], 'protocol': 'tcp'},
              owner['token'])['data'] for index in range(3)]
    names = [rule['name'] for rule in rules]
    folders = lambda: live.data('/user/forward/folder', token=owner['token'])['folders'] or []
    membership = lambda selected: {row['id'] for row in live.rule_list(owner, f'&folder_id={selected}')}
    live.visit(owner, '/forward_rules', '转发规则')
    before, renamed = live.prefix + '-before', live.prefix + '-after'
    ui.click('新建文件夹')
    live.dialog({'name': before})
    folder_id = next(folder['id'] for folder in folders() if folder['name'] == before)
    selector = '[aria-label="按文件夹筛选"]'
    ui.select(selector, folder_id)
    ui.click('重命名')
    assert dialog_value('name') == before
    ui.field('name', '')
    ui.click('确认', 'dialog[open]')
    assert form_element('name').get_attribute('validationMessage')
    ui.field('name', renamed)
    admin_ui.cancel()
    assert [(folder['id'], folder['name']) for folder in folders()] == [(folder_id, before)]
    ui.click('重命名')
    live.dialog({'name': renamed})
    assert [(folder['id'], folder['name']) for folder in folders()] == [(folder_id, renamed)]

    ui.select(selector, '')
    ui.row_action(names[0], '更多规则操作')
    ui.click('移动文件夹', 'dialog[open]')
    live.dialog({'folder_id': folder_id})
    assert membership(folder_id) == {rules[0]['id']}
    for name in names[1:]:
        ui.row(name).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
    ui.click('移动')
    live.dialog({'folder_id': folder_id})
    assert membership(folder_id) == {rule['id'] for rule in rules}
    ui.select(selector, folder_id)
    ui.row_action(names[0], '更多规则操作')
    ui.click('移动文件夹', 'dialog[open]')
    live.dialog({'folder_id': 0})
    assert membership(folder_id) == {rule['id'] for rule in rules[1:]}
    ui.select(selector, 'unbound')
    ui.row(names[0])
    ui.select(selector, folder_id)
    ui.click('删除文件夹')
    admin_ui.cancel()
    assert folders() and len(membership(folder_id)) == 2
    ui.click('删除文件夹')
    live.dialog()
    assert not folders() and membership('unbound') == {rule['id'] for rule in rules}
    return f'文件夹 #{folder_id} 空名被拦截，取消保留原名；单条、批量移动、未分类筛选及删除后规则保留均与 API 对账'


def single_tunnel_fields():
    owner, other = live.actor('device-owner'), live.actor('device-outsider')
    device = live.fixtures_tunnel(owner, 'primary-tunnel')
    fallback = live.fixtures_tunnel(owner, 'backup-tunnel')
    path = '/user/devicegroup'
    def read():
        return next(row for row in live.data(path, token=owner['token']) if row['id'] == device['id'])

    name = device['name']
    for field, value, key in (
        ('name', name+'-new', 'name'),
        ('connect_host', urlsplit(ui.ROOT).hostname, 'connect_host'),
        ('note', 'Linux 实验备注', 'note'),
        ('down_sec', 42, 'down_sec'),
        ('tunnel_protocol', 'tls_simple', 'display_protocol'),
        ('fallback_group', fallback['id'], 'fallback_group'),
        ('note', '', 'note'),
        ('fallback_group', 0, 'fallback_group'),
    ):
        live.visit(owner, '/device_group', '设备组与单端隧道')
        old = read()
        open_row(name, '编辑')
        if field != 'down_sec':
            expected = old.get(key) or ('0' if field == 'fallback_group' else '')
            assert dialog_value(field) == str(expected)
        live.dialog({field: value})
        current = read()
        assert current[key] == value
        for unchanged in ('uid', 'type', 'token'):
            assert current[unchanged] == old[unchanged]
        name = current['name']
        ui.row(name)
    live.visit(other, '/device_group', '设备组与单端隧道')
    assert not any(name in element.text for element in ui.elements('tbody tr'))
    assert live.request(path + f'/{device["id"]}', 'POST', {'name': 'other-user'},
                        other['token'], success=False)['code'] != 0
    assert read()['name'] == name
    return f'单端设备 #{device["id"]} 逐项改名/地址/备注/阈值/协议/备用组，清空备注和撤销备用可读回；另一账号 UI 无记录且正常写接口拒绝'


def delete_ledger_records(*, affiliate):
    owner = live.actor('affiliate-cleanup' if affiliate else 'order-cleanup')
    path = '/aff/log' if affiliate else '/shop/order'
    admin_route, admin_page = ('/admin/afflog','返佣记录') if affiliate else ('/admin/orders','订单管理')
    user_route, user_page = ('/afflog','邀请返佣') if affiliate else ('/orders','我的订单')
    ids = []
    for index in range(4):
        note = f'{live.prefix}-ledger-{index}'
        admin_write(path+'/accounting', 'POST', {'uid': owner['id'], 'amount': '1.00', 'message': note})
        ids.append(note)
    rows = lambda: {row['message'] for row in live.data('/user'+path+'?size=30', token=owner['token'])}
    balances = lambda: tuple(live.profile(owner)[key] for key in ('aff_balance', 'balance'))
    opening = balances()
    live.visit(None, admin_route, admin_page)
    ui.row_action(ids[0], '删除')
    admin_ui.cancel()
    assert rows() == set(ids) and balances() == opening
    ui.row_action(ids[0], '删除')
    live.dialog()
    assert rows() == set(ids[1:]) and balances() == opening
    for name in ids[1:3]:
        ui.row(name).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()
    ui.click('删除选中')
    admin_ui.cancel()
    assert rows() == set(ids[1:]) and balances() == opening
    ui.click('删除选中')
    live.dialog()
    assert rows() == {ids[3]} and balances() == opening
    assert {row['message'] for row in admin_read(f'{path}?uid={owner["id"]}&size=30')} == {ids[3]}
    live.visit(owner, user_route, user_page)
    ui.row(ids[3])
    assert len(ui.elements('tbody tr.resource-row')) == 1
    return f'UID #{owner["id"]} 单条和批量删除分别取消和确认，个人、管理页均只保留未选流水，钱包和佣金余额保持'


def delete_affiliate_records():
    return delete_ledger_records(affiliate=True)


def delete_order_records():
    return delete_ledger_records(affiliate=False)


def wallet_accounting():
    owner = live.actor('accounting-handbook')
    orders = lambda: live.order_list(owner)
    account = lambda: Decimal(live.profile(owner)['balance'])
    opening = account()
    live.visit(None,'/admin/orders','订单管理')

    def draft(uid, amount, suffix):
        ui.click('手工记账')
        note = live.prefix + '-' + suffix
        live.preview_adjustment({'uid':uid,'amount':amount,'message':note})
        return note

    draft(2147483645,'3.50','missing')
    ui.text('用户不存在','dialog[open] [role=alert]')
    admin_ui.cancel()
    assert account() == opening and not orders()
    draft(owner['id'],'3.50','cancel')
    ui.text('¥3.50','dialog[open]')
    admin_ui.cancel()
    assert account() == opening and not orders()

    amounts = [('3.50','positive'),('-1.25','deduction')]
    notes = {}
    for amount, suffix in amounts:
        before = account()
        note = draft(owner['id'],amount,suffix)
        ui.text(owner['name'],'dialog[open]')
        preview = [value.text for value in ui.elements('dialog[open] dd')]
        assert f'¥{before:.2f}' in preview and f'¥{before + Decimal(amount):.2f}' in preview
        live.dialog()
        ui.row(note)
        notes[note] = Decimal(amount)
    draft(owner['id'],'-2.26','too-high')
    live.rejects()
    assert account() - opening == Decimal('2.25')
    actual = orders()
    assert len(actual) == 2 and all(row['status'] == 'OrderStatus_Finished' for row in actual)
    assert {row['message']: Decimal(row['amount']) for row in actual} == notes
    live.visit(owner,'/orders','我的订单')
    for note in notes:
        ui.row(note)
    return f'UID #{owner["id"]} 预览并实际记账 +3.50/-1.25，净增 2.25；无效 UID、取消和超扣未新增流水或改变钱包'


def redeem_input_boundaries():
    owner = live.actor('redeem-boundaries')
    first = plan('boundary-plan', price='4.00')
    prefix = live.prefix + '-coupon'
    code, second, third = (prefix + str(index) for index in range(3))
    path = '/shop/redeem'
    read = lambda: {row['code']:row for row in admin_read(path+'?code='+prefix+'&size=20')}
    live.visit(None,'/admin/redeem','兑换码管理')

    def form(ratio, count, codes):
        ui.click('导入兑换码')
        for key,value in (('plan_id',first['id']),('discount_ratio',ratio),('count',count),('codes',codes)):
            ui.field(key,value)

    def invalid(ratio,count,field):
        before = read()
        form(ratio,count,code)
        ui.click('确认','dialog[open]')
        assert form_element(field).get_attribute('validationMessage')
        admin_ui.cancel()
        assert read() == before

    invalid('-.1',1,'discount_ratio')
    invalid('1.1',1,'discount_ratio')
    invalid('0',0,'count')
    for ratio,count,codes in (('0',2,f'{code}\n\n{code}\n{second}\n'),('0.9',1,third),('1',1,third)):
        form(ratio,count,codes)
        live.dialog()
        assert Decimal(read()[codes if codes==third else code]['discount_ratio']) == Decimal(ratio)
    rows = read()
    assert set(rows) == {code,second,third}
    assert [rows[value]['count'] for value in (code,second,third)] == [2,2,1]
    live.visit(owner,'/shop','套餐商城')
    ui.click('卡密兑换')
    live.dialog({'code':code})
    ui.click('确认兑换')
    live.dialog()
    assert read()[code]['count'] == 1
    live.visit(None,'/admin/redeem','兑换码管理')
    invalid('0',0,'count')
    form('0',1,code)
    live.dialog()
    assert read()[code]['id'] == rows[code]['id'] and read()[code]['count'] == 1
    live.visit(owner,'/shop','套餐商城')
    ui.click('卡密兑换')
    live.dialog({'code':code})
    ui.click('确认兑换')
    live.dialog()
    assert code not in read() or read()[code]['count'] == 0
    ui.click('卡密兑换')
    live.rejects({'code':code})
    live.visit(None,'/admin/redeem','兑换码管理')
    for value in (second,third):
        ui.row(value).find_element(By.CSS_SELECTOR,'input[type=checkbox]').click()
    ui.click('删除选中')
    admin_ui.cancel()
    assert {second,third} <= set(read())
    ui.click('删除选中')
    live.dialog()
    assert not {second,third} & set(read())
    for value in (second,third):
        quote = live.request('/user/shop/redeem?'+urlencode({'code':value}),token=owner['token'],success=False)
        redeem = live.request('/user/shop/redeem','POST',{'code':value,'expected_price':'4.00'},
                              owner['token'],success=False)
        assert quote['code'] != 0 and redeem['code'] != 0
    return f'兑换码 #{rows[code]["id"]} 空行及重复去重，折扣边界与次数 0 拒绝，部分核销后可设 1，最终耗尽，批量删除取消保留'


def plan_lifecycle():
    buyer = live.actor('catalog-holder')
    admin_write('/shop/order/accounting','POST',{'uid':buyer['id'],'amount':'20.00','message':live.prefix})
    product = plan('before-catalog', desc='旧版验收说明')
    code = live.prefix + '-offer'
    admin_write('/shop/redeem/import','POST',{'plan_id':product['id'],'discount_ratio':.5,'count':3,'codes':[code]})
    live.purchase(buyer, product)
    account = lambda: live.profile(buyer)
    ledger = lambda: live.data('/user/shop/order?size=40',token=buyer['token']) or []
    history = {row['id']:row for row in ledger()}
    identity = product['id']
    path = '/shop/plan'
    name = product['name']
    new_name = live.prefix + '-changed-catalog'
    for key, value in (('name',new_name),('price','3.20'),('desc','Linux 测试更新说明'),('hide',True)):
        live.visit(None,'/admin/plans','套餐管理')
        existing = item(path, identity)
        open_row(name,'编辑')
        if key == 'hide':
            assert form_element(key).is_selected() is False
        elif key == 'price':
            assert Decimal(dialog_value(key)) == Decimal(str(existing[key]))
        else:
            assert dialog_value(key) == existing[key]
        live.dialog({key:value},'保存')
        saved = item(path,identity)
        assert str(saved[key]) == str(value)
        name = saved['name']
        ui.row(name)
    assert {row['id']:row for row in ledger()} == history
    live.visit(buyer,'/shop','套餐商城')
    assert not any(name in card.text for card in ui.elements('.plan-grid section'))
    ui.click('卡密兑换')
    live.dialog({'code':code})
    ui.text('¥1.60','main')
    ui.text(name,'main')
    live.visit(buyer,'/userinfo','个人资料')
    before_renew = account()
    ui.click('续费')
    ui.text('¥3.20','dialog[open]')
    admin_ui.cancel()
    assert account() == before_renew and {row['id']:row for row in ledger()} == history
    ui.click('续费')
    live.dialog()
    renewed = account()
    assert renewed['plan_id'] == identity and renewed['traffic_enable'] == before_renew['traffic_enable']
    assert renewed['expire'] == before_renew['expire'] + 30*86400
    assert Decimal(before_renew['balance']) - Decimal(renewed['balance']) == Decimal('3.20')
    renewed_ledger = {row['id']:row for row in ledger()}
    assert all(renewed_ledger[order_id] == row for order_id, row in history.items())
    assert len(renewed_ledger) == len(history) + 1
    live.visit(None,'/admin/plans','套餐管理')
    open_row(name,'编辑')
    live.dialog({'hide':False},'保存')
    open_row(name,'排序')
    live.dialog({'show_order':157})
    assert item(path,identity)['show_order'] == 157
    live.visit(buyer,'/shop','套餐商城')
    card = ui.wait(lambda: next((card for card in ui.elements('.plan-grid section') if name in card.text), None))
    assert 'Linux 测试更新说明' in card.text and '¥3.20' in card.text
    live.visit(None,'/admin/plans','套餐管理')
    open_row(name,'删除')
    admin_ui.cancel()
    assert item(path,identity)['name'] == name
    open_row(name,'删除')
    live.dialog()
    assert all(row['id'] != identity for row in admin_read(path))
    live.visit(buyer,'/shop','套餐商城')
    assert not any(name in card.text for card in ui.elements('.plan-grid section'))
    ui.click('卡密兑换')
    live.rejects({'code':code}, message='套餐不存在')
    live.visit(buyer,'/userinfo','个人资料')
    ui.click('续费')
    live.rejects()
    after = account()
    for key in ('balance','traffic_enable','max_rules','expire','group_id'):
        assert after[key] == renewed[key]
    assert {row['id']:row for row in ledger()} == renewed_ledger
    ui.check(True, 'M14-01 同一套餐名称、价格、描述和隐藏逐项读回，卡密按现价半折、续费按新价、旧订单保持')
    return f'套餐 #{identity} 隐藏后续费扣 3.20 元并延长 30 天，取消隐藏后重新上架，确认删除后保留现有权益且续费和卡密报价均拒绝'


def notification_drafts():
    owner = live.actor('notify-drafts')
    device = live.fixtures_tunnel(owner,'draft-notices')
    path = '/user/notification/settings'
    for name, mode, selected in (('order_paid',1,''),('balance',0,''),('device_offline',1,'')):
        live.personal_settings(owner,name,mode,selected)
    settings = lambda: {row['msg_type']:(row['mode'],row['list']) for row in live.data(path,token=owner['token'])}
    expected = {'order_paid':(1,''), 'balance':(0,''), 'device_offline':(1,'')}
    assert settings() == expected
    live.visit(owner,'/userinfo','个人资料')
    ui.click('编辑通知')
    ui.field('msg_type','order_paid')
    assert dialog_value('mode') == '1'
    ui.field('mode',0)
    ui.field('msg_type','balance')
    assert dialog_value('mode') == '0'
    options = form_element('mode').find_elements(By.TAG_NAME,'option')
    assert {option.get_attribute('value') for option in options} == {'0','1'}
    ui.field('mode',1)
    ui.field('msg_type','order_paid')
    assert dialog_value('mode') == '0'
    options = form_element('mode').find_elements(By.TAG_NAME,'option')
    assert {option.get_attribute('value') for option in options} == {'0','1'}
    assert settings() == expected
    ui.confirm('保存')
    expected['order_paid'] = (0,'')
    assert settings() == expected

    ui.reload_page('个人资料')
    ui.click('编辑通知')
    for event, current in (('order_paid','0'),('balance','0'),('device_offline','1')):
        ui.field('msg_type',event)
        assert dialog_value('mode') == current
    ui.field('mode',2)
    live.dialog({'list':str(device['id'])},'保存')
    expected['device_offline'] = (2,str(device['id']))
    assert settings() == expected
    ui.reload_page('个人资料')
    ui.click('编辑通知')
    ui.field('msg_type','device_offline')
    assert dialog_value('mode') == '2' and dialog_value('list') == str(device['id'])
    ui.field('mode',0)
    assert not ui.elements('dialog[open] [name=list]')
    ui.confirm('保存')
    expected['device_offline'] = (0,'')
    assert settings() == expected
    return f'UID #{owner["id"]} 回填三类通知。切换事件保留草稿，只保存当前事件。设备全量→指定 #{device["id"]}→关闭；订单、余额不可选指定列表'


def auto_renew_controls():
    buyer, insufficient = live.actor('auto-renew-paid'), live.actor('auto-renew-empty')
    product = plan('automatic-renew',price='1.25')
    admin_write('/shop/order/accounting','POST',{'uid':buyer['id'],'amount':'6.00','message':live.prefix})
    for account in (buyer,insufficient):
        admin_write(f'/user/{account["id"]}','POST',{'plan_id':product['id'],'traffic_enable':product['traffic'],
                                                     'expire':int(time.time())+3600,'auto_renew':False})
    live.visit(buyer,'/userinfo','个人资料')
    before = live.profile(buyer)
    ui.click('开启自动续费')
    admin_ui.cancel()
    assert live.profile(buyer) == before
    ui.click('开启自动续费')
    live.dialog()
    assert live.profile(buyer)['auto_renew']
    ui.click('关闭自动续费')
    admin_ui.cancel()
    assert live.profile(buyer)['auto_renew']
    ui.reload_page('个人资料')
    ui.click('关闭自动续费')
    live.dialog()
    assert not live.profile(buyer)['auto_renew']
    ui.click('开启自动续费')
    live.dialog()
    assert live.profile(buyer)['auto_renew']
    live.visit(insufficient,'/userinfo','个人资料')
    ui.click('开启自动续费')
    live.dialog()
    assert live.profile(insufficient)['auto_renew']
    expiry = int(time.time()) - 10
    for account in (insufficient,buyer):
        admin_write(f'/user/{account["id"]}','POST',{'expire':expiry})
    confirmed = ui.wait(lambda: profile if (profile := live.profile(buyer))['expire'] > time.time() else None,
                        timeout=38)
    denied = live.profile(insufficient)
    assert denied['expire'] == expiry and denied['balance'] == '0.00'
    assert not live.order_list(insufficient)
    assert Decimal(before['balance']) - Decimal(confirmed['balance']) == Decimal('1.25')
    paid = live.order_list(buyer)
    assert len(paid) == 2 and abs(Decimal(paid[0]['amount'])) == Decimal('1.25')
    assert paid[0]['status'] == 'OrderStatus_Finished'
    ui.click('续费')
    live.rejects(message='余额不足')
    assert live.profile(insufficient) == denied and not live.order_list(insufficient)
    live.visit(buyer,'/userinfo','个人资料')
    ui.click('关闭自动续费')
    live.dialog()
    assert not live.profile(buyer)['auto_renew']
    already = live.profile(buyer)
    ui.click('续费')
    admin_ui.cancel()
    assert live.profile(buyer) == already and live.order_list(buyer) == paid
    ui.click('续费')
    live.dialog()
    manual = live.profile(buyer)
    assert manual['expire'] == already['expire'] + 30*86400
    assert Decimal(already['balance']) - Decimal(manual['balance']) == Decimal('1.25')
    assert len(live.order_list(buyer)) == 3
    return f'UID #{buyer["id"]} 开关双向取消和保存，实际后台续费与手工均扣 1.25；UID #{insufficient["id"]} 余额不足时后台和手工保持到期、余额与账本'


def affiliate_cycle():
    host = live.actor('real-inviter')
    product = plan('commission-plan',price='20.00')
    original = live.kv('invite_config')
    old_policy = live.kv('site_info')
    invitation = (live.prefix + 'inviters').replace('-','')
    admin_write(f'/user/{host["id"]}','POST',{'invite_code':invitation})
    def platform(rate,cycle=False,enabled=True):
        admin_write('/kv/invite_config','PUT',{'enable':enabled,'commission_rate':rate,'cycle':cycle,
                                             'force_bind_telegram':False})

    def invited(suffix,code):
        username = live.prefix + '-' + suffix
        ui.driver.execute_script("sessionStorage.removeItem('hyperrelay.console.session')")
        ui.driver.get(ui.ROOT+'/console/#/register/'+code)
        ui.driver.refresh()
        ui.field('username',username,'.login-form')
        ui.field('password',ui.cfg['password'],'.login-form')
        ui.field('confirmation',ui.cfg['password'],'.login-form')
        ui.click('注册','.login-form')
        ui.text('概览','h1')
        token = ui.driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
        account = live.profile({'token':token})
        assert account['inviter'] == host['id']
        admin_write('/shop/order/accounting','POST',{'uid':account['id'],'amount':'180.00','message':username})
        return {'token':token,'id':account['id'],'name':username}

    def commission():
        return Decimal(live.profile(host)['aff_balance'])

    def buy(person,amount):
        before_balance = Decimal(live.profile(person)['balance'])
        before_commission = commission()
        live.purchase(person,product)
        assert before_balance - Decimal(live.profile(person)['balance']) == Decimal('20')
        assert commission() - before_commission == Decimal(amount)

    def renew(person,amount):
        before_commission = commission()
        before_balance = Decimal(live.profile(person)['balance'])
        live.visit(person,'/userinfo','个人资料')
        ui.click('续费')
        live.dialog()
        assert before_balance - Decimal(live.profile(person)['balance']) == Decimal('20')
        assert commission() - before_commission == Decimal(amount)

    try:
        admin_write('/kv/site_info','PUT',{**old_policy,'allow_register':True,
                    'register_policy':2,'register_captcha_policy':0})
        platform('.10')
        live.visit(host,'/afflog','邀请返佣')
        ui.click('复制邀请链接')
        copied = ui.driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])')
        assert copied.endswith('/register/'+invitation)
        buyer = invited('invited-purchase',invitation)
        buy(buyer,'2.00')
        buy(buyer,'0')
        renew(buyer,'0')
        platform('.10',cycle=True)
        buy(buyer,'2.00')
        renew(buyer,'2.00')
        platform('0',cycle=True)
        buy(buyer,'0')
        platform('.10',cycle=True,enabled=False)
        buy(buyer,'0')
        platform('.10',cycle=True)
        admin_write(f'/user/{host["id"]}','POST',{'invite_config':json.dumps({'enable':True,'cycle':True,'commission_rate':'.15'})})
        buy(buyer,'3.00')
        code = live.prefix + '-commission-redeem'
        admin_write('/shop/redeem/import','POST',{'plan_id':product['id'],'discount_ratio':'.5','count':1,'codes':[code]})
        before_balance, before_commission = Decimal(live.profile(buyer)['balance']), commission()
        live.visit(buyer,'/shop','套餐商城')
        ui.click('卡密兑换')
        live.dialog({'code':code})
        ui.click('确认兑换')
        live.dialog()
        assert before_balance - Decimal(live.profile(buyer)['balance']) == Decimal('10.00')
        assert commission() == before_commission

        records = lambda: live.data('/user/aff/log?size=50',token=host['token']) or []
        preceding = {row['id'] for row in records()}
        opening = Decimal(live.profile(host)['balance'])
        live.visit(host,'/afflog','邀请返佣')
        ui.click('转入余额')
        live.dialog({'amount':'1.00'})
        assert commission() == before_commission - 1
        assert Decimal(live.profile(host)['balance']) == opening + 1
        transfer, = (row for row in records() if row['id'] not in preceding)
        order, = live.order_list(host)
        assert abs(Decimal(transfer['amount'])) == Decimal('1.00') == Decimal(order['amount'])
        live.visit(host,'/userinfo','个人资料')
        ui.click('生成邀请码')
        live.dialog()
        updated = live.profile(host)['invite_code']
        assert updated != invitation and live.profile(buyer)['inviter'] == host['id']
        denied = live.request('/auth/register','POST',{'username':live.prefix+'-rejected-invite',
                  'password':ui.cfg['password'],'invite_code':invitation},token='',success=False)
        assert denied['code'] != 0
        invited('new-invite',updated)
    finally:
        admin_write('/kv/invite_config','PUT',original)
        admin_write('/kv/site_info','PUT',old_policy)
    return f'UID #{buyer["id"]} 首购、复购、续费、循环、0%/关闭、15% 个人覆盖及半价卡密均对账。实划转 1.00 元，佣金流水 #{transfer["id"]}、钱包订单 #{order["id"]}；换码保留原关系'


def payment_settings_edits():
    buyer = live.actor('payment-settings-observer')
    public = lambda: live.data('/user/shop/payment_info',token=buyer['token'])
    current = lambda: live.kv('payment_info')
    ui.cfg.setdefault('fixture_key',secrets.token_hex(18))
    with live.checkout_provider() as (endpoint,key,_):
        entry = {'name':'accept-draft-left','type':'epay','enable':True,
                 'url':endpoint,'pid':'107','secret':'initial-lab-key','callback_host':ui.ROOT,'fee_ratio':.01}
        other = {**entry,'name':'accept-draft-right','secret':key}
        admin_write('/kv/payment_info','PUT',{'min_deposit':1,'gateways':[entry,other]})
        live.visit(None,'/admin/settings','系统设置')
        scope = admin_ui.section('在线支付')
        previous_public = public()
        uid = entry['name']

        def commit(confirm=True):
            ui.click('保存支付设置',scope)
            if confirm:
                live.dialog()
            else:
                admin_ui.cancel()

        def draft(fields, *, cancel=False, rejects=False):
            ui.row_action(uid,'编辑')
            if rejects:
                live.rejects(fields,label='应用')
                return
            for name,value in fields.items():
                ui.field(name,value)
            if cancel:
                admin_ui.cancel()
            else:
                live.dialog(label='应用')

        draft({'name':other['name']},rejects=True)
        draft({'url':'bad-url'},rejects=True)
        draft({'callback_host':'bad-callback'},rejects=True)
        draft({'fee_ratio':'-0.01'},rejects=True)
        draft({'type':'epusdt'},rejects=True)
        draft({'name':'cancelled-payment-draft'},cancel=True)
        assert current()['gateways'][0] == entry and public() == previous_public
        draft({'name':'accept-draft-renamed'})
        uid = 'accept-draft-renamed'
        ui.row(uid)
        assert public() == previous_public and current()['gateways'][0] == entry
        commit(confirm=False)
        assert public() == previous_public and current()['gateways'][0] == entry
        commit()
        expected = {**entry,'name':uid}
        assert current()['gateways'][0] == expected
        for changes in ({'enable':False},{'type':'epusdt'},{'type':'epay'},{'url':endpoint+'/'},
                        {'pid':'119'},{'secret':key},{'callback_host':ui.ROOT+'/'},{'fee_ratio':.035},{'enable':True}):
            before_public = public()
            draft(changes)
            assert public() == before_public and current()['gateways'][0] == expected
            commit()
            expected = {**expected,**changes}
            assert current()['gateways'] == [expected,other]
        ui.row_action(uid,'下移')
        ui.row_action(uid,'上移')
        ui.row_action(other['name'],'上移')
        ui.field('min_deposit','3.25',scope)
        assert current()['min_deposit'] == 1 and current()['gateways'] == [expected,other]
        commit(confirm=False)
        assert current()['min_deposit'] == 1 and current()['gateways'] == [expected,other]
        commit()
        visible = public()
        assert visible['min_deposit'] == 3.25
        assert [row['name'] for row in visible['gateways']] == [other['name'],uid]
        assert live.request('/user/shop/deposit','POST',{'amount':3.24,'gateway_name':uid},
                            buyer['token'],success=False)['code'] != 0
        ui.click('编辑 JSON',scope)
        config = current()
        ui.field('config',json.dumps({**config,'min_deposit':4.00}),scope)
        ui.click('保存',scope)
        live.dialog()
        ui.click('表单',scope)
        assert Decimal(ui.elements(scope+' [name=min_deposit]')[0].get_attribute('value')) == Decimal('4.00')
        assert public()['min_deposit'] == 4
        live.visit(buyer,'/shop','套餐商城')
        ui.click('充值')
        live.dialog({'amount':'10.00','gateway_name':uid})
        link = ui.wait(lambda: next((link for link in ui.elements('main a') if '打开付款页面' in link.text),None))
        fields = parse_qs(urlsplit(link.get_attribute('href')).query)
        assert fields['pid'] == ['119'] and Decimal(fields['money'][0]) == Decimal('10.35')
        order = live.order_list(buyer)[0]
        assert Decimal(order['amount']) == Decimal('10.00') and uid in order['message']
    ui.check(True,'M18-04 调整已存在通道上下移及最低额，取消保留，保存真实商城排序及低额拒绝；JSON 提交后切回表单一致')
    return 'M18-03 逐项编辑既有通道，应用仅更新草稿，另一普通会话仅在二次确认后读到。重复名称、无效 URL、负费率和非 ePay 启用均拒绝，实际下单应付 10.35'


def offline_policy_edits():
    first = live.group('offline-first','DeviceGroupType_AgentOnly')
    second = live.group('offline-second','DeviceGroupType_AgentOnly')
    key = 'device-offline-notify-config'
    read = lambda: live.kv(key)
    def policy(grace, retention, enable_grace=True, enable_retention=True):
        return {'enable_offline_node_time':enable_grace,'offline_node_time':grace,
                'enable_offline_node_retention_time':enable_retention,'offline_node_retention_time':retention}
    baseline = {'default':policy(22,95),'groups':{str(first['id']):policy(31,130),str(second['id']):policy(41,150)}}
    admin_write('/kv/'+key,'PUT',baseline)
    live.visit(None,'/admin/push_settings','推送设置')
    scope = admin_ui.section('节点离线通知')

    def fields(group_index,field_type):
        selector = f'input[type={field_type}]'
        return ui.wait(lambda: ui.elements(scope+' .form-fields')[group_index].find_elements(By.CSS_SELECTOR,selector))

    def fill(group_index,number,value):
        element = fields(group_index,'number')[number]
        element.send_keys(Keys.CONTROL,'a')
        element.send_keys(str(value))
        return element

    def toggle(group_index,number,on):
        control = fields(group_index,'checkbox')[number]
        if control.is_selected() != on:
            control.click()
        assert fields(group_index,'number')[number].is_enabled() is on

    def group(group_id):
        Select(ui.wait(lambda: ui.elements(scope+' select')[1])).select_by_value(str(group_id))

    def save(confirm=True):
        ui.click('保存离线设置',scope)
        if confirm:
            live.dialog()
        else:
            admin_ui.cancel()

    assert [field.get_attribute('value') for field in fields(0,'number')] == ['22','95']
    for invalid in (0,-1,1.5):
        control = fill(0,0,invalid)
        ui.click('保存离线设置',scope)
        assert control.get_attribute('validationMessage') and read() == baseline
    fill(0,0,30)
    for invalid in (30,28):
        fill(0,1,invalid)
        ui.click('保存离线设置',scope)
        ui.text('全局离线保留期必须大于离线宽限期',scope)
        assert read() == baseline
    fill(0,1,120)
    save(confirm=False)
    assert read() == baseline
    save()
    assert read()['default'] == policy(30,120)
    toggle(0,0,False)
    toggle(0,1,False)
    save()
    assert read()['default'] == policy(30,120,False,False)
    ui.click('编辑 JSON',scope)
    config = read()
    config['default'] = policy(25,105)
    ui.field('config',json.dumps(config),scope)
    ui.click('保存',scope)
    live.dialog()
    ui.click('表单',scope)
    assert [field.get_attribute('value') for field in fields(0,'number')] == ['25','105']
    assert read()['default'] == policy(25,105)
    ui.check(True,'M19-02 全局两项开关和秒数，0/负数/小数/保留不大于宽限均拦截；取消无更新，合法 JSON 保存后表单一致')

    group(first['id'])
    assert [field.get_attribute('value') for field in fields(1,'number')] == ['31','130']
    fill(1,0,46)
    fill(1,1,145)
    group(second['id'])
    assert [field.get_attribute('value') for field in fields(1,'number')] == ['41','150']
    group(first['id'])
    assert [field.get_attribute('value') for field in fields(1,'number')] == ['46','145']
    save(confirm=False)
    assert read()['groups'] == baseline['groups']
    save()
    groups = read()['groups']
    assert groups[str(first['id'])] == policy(46,145) and groups[str(second['id'])] == policy(41,150)
    group(first['id'])
    toggle(1,0,False)
    save()
    assert read()['groups'][str(first['id'])] == policy(46,145,False,True)
    group(first['id'])
    ui.click('移除覆盖',scope)
    save()
    assert read()['groups'] == {str(second['id']):policy(41,150)}
    return f'A #{first["id"]}、B #{second["id"]} 草稿切换保持；只保存 A，B 原样，关闭一项后继承，移除并读回仅剩 B'


def coupon_quote_consistency():
    buyer, peer, empty = (live.actor(suffix) for suffix in ('quote-first','quote-second','quote-empty'))
    product = plan('quote-twenty',price='20.00',traffic=6*1024**3,max_rules=14)
    for account in (buyer,peer):
        admin_write('/shop/order/accounting','POST',{'uid':account['id'],'amount':'35.00','message':live.prefix})
    key = live.prefix+'-stale-quote'
    import_path = '/shop/redeem/import'
    def put_discount(value,count=2,code=key):
        admin_write(import_path,'POST',{'plan_id':product['id'],'discount_ratio':value,'count':count,'codes':[code]})
    def code_rows(code=key):
        return admin_read('/shop/redeem?'+urlencode({'code':code}))
    def state(account):
        return (live.profile(account),live.order_list(account))
    def quote(account,code=key):
        live.visit(account,'/shop','套餐商城')
        ui.click('卡密兑换')
        live.dialog({'code':code})
    def redeem():
        ui.click('确认兑换')
        live.dialog()

    put_discount('.5')
    original = state(buyer)
    quote(buyer)
    ui.text('¥10.00','main')
    ui.click('确认兑换')
    admin_ui.cancel()
    assert state(buyer) == original and code_rows()[0]['count'] == 2
    ui.click('确认兑换')
    put_discount('1')
    live.rejects()
    assert state(buyer) == original and code_rows()[0]['count'] == 2
    quote(buyer)
    ui.text('¥20.00','main')
    redeem()
    account, orders = state(buyer)
    assert account['plan_id'] == product['id'] and account['max_rules'] == 14 and account['traffic_enable'] == 6*1024**3
    assert Decimal(account['balance']) == Decimal('15.00')
    assert len(orders) == len(original[1]) + 1 and Decimal(orders[0]['amount']) == Decimal('20.00')
    assert code_rows()[0]['count'] == 1
    old_empty = state(empty)
    quote(empty)
    ui.click('确认兑换')
    live.rejects(message='余额不足')
    assert state(empty) == old_empty and code_rows()[0]['count'] == 1
    quote(peer)
    redeem()
    assert not code_rows() and Decimal(live.profile(peer)['balance']) == Decimal('15.00')
    live.visit(empty,'/shop','套餐商城')
    ui.click('卡密兑换')
    live.rejects({'code':key})
    assert state(empty) == old_empty
    complimentary = live.prefix+'-gift-quote'
    put_discount('0',1,complimentary)
    quote(empty,complimentary)
    ui.text('¥0.00','main')
    redeem()
    account, orders = state(empty)
    assert Decimal(account['balance']) == 0 and account['plan_id'] == product['id']
    assert orders[0]['status'] == 'OrderStatus_Finished' and Decimal(orders[0]['amount']) == 0
    live.visit(buyer,'/userinfo','个人资料')
    ui.text('6 GiB')
    live.visit(buyer,'/forward_rules','转发规则')
    ui.text('6 GiB')
    ui.text('14')
    return f'套餐 #{product["id"]} 实测旧价 10.00 失效、现价 20.00 结算；两账号耗尽，余额不足及取消不扣款，单独免费码落一笔零元单。权益在个人与转发页同步'


def numeric_user_edits():
    owner, reference = live.actor('limits-user'), live.actor('limits-control')
    checker = live.profile(reference)
    fields = {'traffic_enable':3*1024**3,'traffic_used':110*1024**2,'expire':int(time.time())+86400,
              'max_rules':12,'speed_limit':1024**2,'ip_limit':5,'connection_limit':32}
    profile = lambda: live.profile(owner)
    live.visit(None,'/admin/users','用户管理')
    invalid, coupled = [], []
    for key, value in fields.items():
        live.visit(None,'/admin/users','用户管理')
        original = profile()
        form_val = (value / 1024**3) if key == 'traffic_enable' else value
        orig_form_val = (original[key] / 1024**3) if key == 'traffic_enable' else original[key]
        if key == 'traffic_enable':
            form_val = int(form_val) if float(form_val).is_integer() else round(form_val, 10)
            orig_form_val = int(orig_form_val) if float(orig_form_val).is_integer() else round(orig_form_val, 10)
        open_row(owner['name'],'编辑',key,orig_form_val)
        live.dialog({key:form_val},'保存')
        updated = profile()
        assert updated[key] == value,(key,updated[key],value)
        differences = {name:(original[name],updated[name]) for name in fields
                       if name != key and updated[name] != original[name]}
        if differences:
            coupled.append((key,differences))
        open_row(owner['name'],'编辑',key,form_val)
        ui.field(key,-1)
        ui.click('保存','dialog[open]')
        ui.wait(lambda: not ui.elements('dialog[open]') or
                bool(ui.elements('dialog[open] [role=alert]')) or form_element(key).get_attribute('validationMessage'))
        after = profile()
        if ui.elements('dialog[open]'):
            admin_ui.cancel()
        if after[key] < 0:
            invalid.append(key)
            admin_write(f'/user/{owner["id"]}','POST',{key:value})
        response = live.request(f'/admin/user/{owner["id"]}', 'POST', {key:-1}, success=False)
        assert response['code'] != 0 and profile()[key] == value, key
    assert live.profile(reference) == checker
    if coupled:
        ui.check(True,f'逐项用户权益保存时检测到未编辑字段变化：{coupled}')
    assert all(profile()[key] == value for key,value in fields.items())
    live.visit(owner,'/userinfo','个人资料')
    ui.text('110 MiB / 3 GiB')
    ui.text('8.388608 Mbps')
    live.visit(None,'/admin/users','用户管理')
    for key in fields:
        cur_val = profile()[key]
        cur_form_val = (cur_val / 1024**3) if key == 'traffic_enable' else cur_val
        if key == 'traffic_enable':
            cur_form_val = int(cur_form_val) if float(cur_form_val).is_integer() else round(cur_form_val, 10)
        open_row(owner['name'],'编辑',key,cur_form_val)
        live.dialog({key:0},'保存')
        assert profile()[key] == 0,key
    assert live.profile(reference) == checker
    ui.check(True,f'UID #{owner["id"]} 所有限额正值和 0 保存，个人资料单位与另一账号范围已核')
    assert not invalid and not coupled,f'非法负值已写入字段 {invalid}，未编辑字段变化 {coupled}'
    return f'UID #{owner["id"]} 的七类数值回填、正值、归零及非法值均验证'


def account_invite_edits():
    person, other, host = (live.actor(suffix) for suffix in ('ledger-user','ledger-control','ledger-host'))
    initial_code, duplicate = (live.prefix.replace('-', '') + 'ledger' + suffix for suffix in ('valid', 'taken'))
    admin_write(f'/user/{person["id"]}','POST',{'invite_code':initial_code})
    admin_write(f'/user/{other["id"]}','POST',{'invite_code':duplicate})
    profile = lambda: live.profile(person)
    saved = profile()
    control = live.profile(other)
    wallet = live.order_list(person)
    affiliate = live.data('/user/aff/log?size=20',token=person['token']) or []
    live.visit(None,'/admin/users','用户管理')
    first_values = {'balance':'9.60','aff_balance':'2.60','inviter':host['id'],
                    'invite_code':live.prefix.replace('-','')+'updated',
                    'invite_config':json.dumps({'enable':True,'commission_rate':'.12','cycle':True})}
    open_row(person['name'],'编辑')
    for key,value in first_values.items():
        ui.field(key,value)
    admin_ui.cancel()
    assert profile() == saved
    for key,value in first_values.items():
        open_row(person['name'],'编辑')
        live.dialog({key:value},'保存')
        if key != 'invite_config':
            assert profile()[key] == value,key
    policy = live.data('/user/aff/config',token=person['token'])
    assert Decimal(policy['commission_rate']) == Decimal('.12') and policy['cycle']
    assert live.order_list(person) == wallet
    assert (live.data('/user/aff/log?size=20',token=person['token']) or []) == affiliate
    open_row(person['name'],'编辑')
    ui.field('invite_code',duplicate)
    ui.click('保存','dialog[open]')
    ui.wait(lambda: not ui.elements('dialog[open]') or ui.elements('dialog[open] [role=alert]'))
    duplicate_saved = profile()['invite_code'] == duplicate
    if ui.elements('dialog[open]'):
        admin_ui.cancel()
    assert live.profile(other) == control
    open_row(person['name'],'编辑')
    original = {key:saved[key] for key in first_values if key != 'invite_config'}
    live.dialog({**original,'invite_config':''},'保存')
    assert all(profile()[key] == value for key,value in original.items())
    assert live.order_list(person) == wallet
    assert not duplicate_saved,'管理员用户编辑提示保存成功并将邀请码修改为另一个用户已持有的值'
    return f'UID #{person["id"]} 独立修改并恢复余额、佣金与邀请设置；取消、重复码和另一个 UID 均经过后端读回'


def rule_table_filters():
    owner = live.actor('filter-rules')
    entries = [live.group(f'list-in-{index}','DeviceGroupType_Inbound',port_range='19650-19653',
                          config={'direct_policy':1}) for index in (1,2)]
    exits = [live.group(f'list-out-{index}','DeviceGroupType_OutboundBySite') for index in (1,2)]
    records = []
    for label,entry,out,port,target,paused in (
        ('alpha',entries[0],exits[0],19650,'192.168.0.107:19942',False),
        ('beta',entries[0],exits[1],19651,'192.168.0.107:19943',True),
        ('gamma',entries[1],exits[1],19650,'qa-filter.example:21007',False),
    ):
        records.append(live.data('/user/forward','PUT',{'name':live.prefix+'-'+label,'device_group_in':entry['id'],
            'device_group_out':out['id'],'listen_port':port,'dest':[target],'protocol':'tcp','paused':paused},owner['token']))
    names = [row['name'] for row in records]
    def visible():
        return [next((name for name in names if name in tr.text),'unknown') for tr in ui.elements('.rules-panel tbody tr')]
    def expect(*wanted):
        ui.wait(lambda: sorted(visible()) == sorted(wanted))
    live.visit(owner,'/forward_rules','转发规则')
    expect(*names)
    search = ui.driver.find_element(By.CSS_SELECTOR,'[aria-label="按规则名称搜索"]')
    search.send_keys('-alpha')
    ui.click('搜索','.panel-toolbar')
    expect(names[0])
    search.send_keys(Keys.CONTROL,'a')
    search.send_keys(Keys.BACKSPACE)
    expect(*names)

    cases = (
        ({'gid_in':entries[0]['id']},names[:2]),
        ({'gid_out':exits[1]['id']},names[1:]),
        ({'listen_port':19650},[names[0],names[2]]),
        ({'dest':'qa-filter'},[names[2]]),
        ({'dest':'19943'},[names[1]]),
        ({'gid_in':entries[0]['id'],'gid_out':exits[1]['id'],'listen_port':19651,'dest':'19943'},[names[1]]),
    )
    for search_fields, expected in cases:
        ui.click('组合搜索')
        live.dialog(search_fields,'搜索')
        expect(*expected)
        ui.click('清除组合条件')
        expect(*names)
    ui.select('[aria-label="按状态筛选"]','paused')
    expect(names[1])
    ui.select('[aria-label="按状态筛选"]','')
    ui.select('[aria-label="规则排序"]','listen_port:0')
    ports = {r['name']:r['listen_port'] for r in records}
    ui.wait(lambda: len(visible()) == 3 and list(map(ports.get,visible())) == [19650,19650,19651])
    ui.select('[aria-label="规则排序"]','listen_port:1')
    ui.wait(lambda: len(visible()) == 3 and list(map(ports.get,visible())) == [19651,19650,19650])
    ui.click('刷新规则')
    expect(*names)
    assert {row['id'] for row in live.rule_list(owner)} == {row['id'] for row in records}
    return '三条隔离规则逐一按名称、入口、出口、精确端口、目标地址或端口、状态及组合筛选，双向排序和清空刷新逐项读回'


def redeem_table_filters():
    first, second = plan('catalog-filter-a'), plan('catalog-filter-b')
    prefix = live.prefix+'-table-code-'
    main = [prefix+f'{index:02}' for index in range(23)]
    for product,codes,count in ((first,main[:12],3),(second,main[12:],1)):
        admin_write('/shop/redeem/import','POST',{'plan_id':product['id'],'discount_ratio':.25*count,
                    'count':count,'codes':codes})
    read = lambda: admin_read('/shop/redeem?'+urlencode({'code':prefix,'size':50}))
    stored = {row['code']:row for row in read()}
    assert set(stored) == set(main)
    live.visit(None,'/admin/redeem','兑换码管理')
    ui.field('code',prefix,'main')
    ui.click('搜索','main')
    ui.select('[aria-label="每页条数"]',10)
    ui.select('[aria-label="排序"]','code:0')
    def codes():
        return [e.text for e in ui.elements('tbody td[data-label="兑换码"]')]
    ui.wait(lambda: codes() == main[:10])
    first_row = ui.row(main[0])
    for label,value in (('编号',stored[main[0]]['id']),('折扣','0.75'),('剩余次数',3)):
        assert first_row.find_element(By.CSS_SELECTOR,f'td[data-label="{label}"]').text == str(value)
    assert f'{first["name"]} (#{first["id"]})' in first_row.text
    ui.click('下一页','.pagination')
    ui.wait(lambda: codes() == main[10:20])
    ui.click('下一页','.pagination')
    ui.wait(lambda: codes() == main[20:])
    ui.click('上一页','.pagination')
    ui.wait(lambda: codes() == main[10:20])
    ui.select('[aria-label="排序"]','count:0')
    ui.wait(lambda: len(codes()) == 10 and all(stored[code]['count'] == 1 for code in codes()))
    ui.select('[aria-label="排序"]','plan_id:0')
    ui.wait(lambda: len(codes()) == 10 and all(stored[code]['plan_id'] == first['id'] for code in codes()))
    ui.field('plan_id',second['id'],'main')
    ui.click('搜索','main')
    ui.wait(lambda: len(codes()) == 10 and all(stored[code]['plan_id'] == second['id'] for code in codes()))
    admin_write('/shop/plan','DELETE',{'ids':[second['id']]})
    ui.reload_page('兑换码管理')
    ui.field('code',main[-1],'main')
    ui.click('搜索','main')
    ui.wait(lambda: codes() == [main[-1]])
    ui.text(f'未找到套餐 (#{second["id"]})','tbody')
    return '23 条码经真实列表核对字段、代码/套餐筛选、数值与代码排序、每页 10 条与往返，删除套餐后原卡密显示回退名称'


def order_search_fields():
    owner, other = live.actor('order-filter-owner'), live.actor('order-filter-other')
    for index in range(12):
        admin_write('/shop/order/accounting', 'POST', live.adjustment_form(owner, f'{index+1}.27', f'{live.prefix}-accounting-{index:02}'))
    admin_write('/shop/order/accounting', 'POST', live.adjustment_form(other, '9.27', live.prefix + '-another-owner'))
    product = plan('order-filter-plan', price='0.85')
    live.request('/user/shop/purchase', 'POST', {'plan_id': product['id']}, token=owner['token'])
    original_payment = live.kv('payment_info')
    ui.cfg.setdefault('fixture_key', secrets.token_hex(18))
    with live.checkout_provider() as (url, secret, _):
        admin_write('/kv/payment_info', 'PUT', {'min_deposit': 1, 'gateways': [{
            'name': 'order-filter', 'type': 'epay', 'enable': True, 'url': url, 'pid': '103',
            'secret': secret, 'callback_host': ui.ROOT, 'fee_ratio': 0,
        }]})
        try:
            for amount in ('3.57', '3.58'):
                live.request('/user/shop/deposit?return_to=console', 'POST',
                             {'amount': amount, 'gateway_name': 'order-filter'}, token=owner['token'])
            open_orders = [row for row in live.order_list(owner) if row['status'] == 'OrderStatus_Open']
            assert len(open_orders) == 2
            live.request('/user/shop/order/' + open_orders[0]['order_no'] + '/cancel', 'POST', token=owner['token'])
        finally:
            admin_write('/kv/payment_info', 'PUT', original_payment)
    mine = live.order_list(owner)
    other_order, = live.order_list(other)
    picked = next(row for row in mine if Decimal(row['amount']) == Decimal('9.27'))
    labels = {'订单号': 'order_no', '说明': 'message', '金额（元）': 'amount'}

    def rendered_numbers():
        return [cell.text for cell in ui.elements('tbody td[data-label="订单号"]')]

    def visible(expected):
        ui.wait(lambda: rendered_numbers() == [record['order_no'] for record in expected])

    def search(**values):
        for name, value in values.items():
            ui.field(name, value, '.list-query-search')
        ui.click('搜索', '.list-query-search')

    def multi(field, labels):
        select = ui.driver.find_element(By.CSS_SELECTOR, f'[aria-label="{field}"]')
        control = select.find_element(By.XPATH, '..')
        control.find_element(By.TAG_NAME, 'summary').click()
        for label in control.find_elements(By.TAG_NAME, 'label'):
            if label.text.strip() in labels:
                label.find_element(By.TAG_NAME, 'input').click()
        assert select.get_attribute('value') == '__multiple'

    for is_admin, route, title in ((False, '/orders', '我的订单'), (True, '/admin/orders', '订单管理')):
        live.visit(None if is_admin else owner, route, title)
        ui.select('[aria-label="每页条数"]', 10)
        search(message=picked['message'])
        visible([picked])
        display = ui.row(picked['order_no'])
        for label, field in labels.items():
            assert display.find_element(By.CSS_SELECTOR, f'td[data-label="{label}"]').text == str(picked[field])
        assert all(word in display.text for word in ('手工记账', '已完成'))
        for label, field in (('创建时间', 'open_time'), ('支付时间', 'paid_time')):
            expected = ui.driver.execute_script('return new Date(arguments[0]*1000).toLocaleString("zh-CN",{hour12:false})', picked[field])
            assert display.find_element(By.CSS_SELECTOR, f'td[data-label="{label}"]').text == expected
        if is_admin:
            assert f'{owner["name"]} (#{owner["id"]})' in display.text
        ui.click('清除筛选')
        search(order_no=picked['order_no'])
        visible([picked])
        ui.click('清除筛选')
        search(amount='9.27')
        if is_admin:
            ui.wait(lambda: {picked['order_no'], other_order['order_no']}.issubset(rendered_numbers()))
            search(uid=owner['id'])
        visible([picked])
        ui.click('清除筛选')
        assert all(not field.get_attribute('value') for field in ui.elements('.list-query-search input'))
        if is_admin:
            search(uid=owner['id'])
        ui.select('[aria-label="订单排序"]', 'amount:0')
        ordered = sorted(mine, key=lambda item: Decimal(item['amount']))
        visible(ordered[:10])
        ui.click('下一页', '.pagination')
        visible(ordered[10:])
        ui.click('上一页', '.pagination')
        visible(ordered[:10])
        ui.reload_page(title)
        assert ui.driver.find_element(By.CSS_SELECTOR, '[aria-label="每页条数"]').get_attribute('value') == '10'
        newest = sorted(mine, key=lambda item: item['id'], reverse=True)
        if is_admin:
            search(uid=owner['id'])
        multi('订单类型', {'在线充值', '余额购买或续费'})
        visible([row for row in newest if row['type'] != 'OrderType_Accounting'])
        multi('订单状态', {'待支付', '已关闭'})
        visible([row for row in newest if row['status'] in ('OrderStatus_Open', 'OrderStatus_Closed')])
        ui.click('清除筛选')
        if not is_admin:
            visible(newest[:10])
            search(order_no=other_order['order_no'])
            ui.text('暂无记录', 'tbody')
    return f'07-01、15-01 分别按单号、说明、金额、UID 查询，三类订单、两组多选交集、逐列查实、清空、翻页和刷新，普通 UID #{owner["id"]} 隔离另一账户订单'


def user_table_filters():
    owner, sibling, source = (live.actor(label) for label in ('users-filter-owner', 'users-filter-sibling', 'users-filter-source'))
    group = new_group('users-filter-group')
    product = plan('users-filter-plan', group_id=group['id'])
    chat = 2000000000 + owner['id']
    admin_write(f'/user/{owner["id"]}', 'POST', {
        'group_id': group['id'], 'plan_id': product['id'], 'inviter': source['id'], 'telegram_id': chat,
        'aff_balance': '3.17', 'banned': True,
    })
    admin_write(f'/user/{sibling["id"]}', 'POST', {'group_id': group['id']})
    live.visit(None, '/admin/users', '用户管理')
    scope = '.list-query-search'

    def names():
        return {cell.text for cell in ui.elements('tbody td[data-label="用户名"]')}

    for fields, expected in (
            ({'username': owner['name']}, {owner['name']}),
            ({'id': owner['id']}, {owner['name']}),
            ({'group_id': group['id']}, {owner['name'], sibling['name']}),
            ({'plan_id': product['id']}, {owner['name']}),
            ({'inviter': source['id']}, {owner['name']}),
            ({'telegram_id': chat}, {owner['name']}),
            ({'group_id': group['id'], 'inviter': source['id'], 'plan_id': product['id']}, {owner['name']}),
            ({'id': sibling['id'], 'telegram_id': chat}, set())):
        for key, value in fields.items():
            ui.field(key, value, scope)
        ui.click('搜索', scope)
        if expected:
            ui.wait(lambda: names() == expected)
        else:
            ui.text('暂无记录', 'tbody')
        ui.click('清除筛选')
    ui.field('id', owner['id'], scope)
    ui.click('搜索', scope)
    ui.wait(lambda: names() == {owner['name']})
    row = ui.row(owner['name'])
    assert all(value in row.text for value in (group['name'], product['name'], '已禁用'))
    ui.driver.find_element(By.CSS_SELECTOR, '.column-options summary').click()
    for label in ('佣金', '邀请人 ID', 'Telegram ID', '管理员'):
        checkbox = next(option for option in ui.elements('.column-options label') if option.text.strip() == label)
        checkbox.find_element(By.TAG_NAME, 'input').click()
        ui.text(label, 'thead')
    values = {'佣金': '3.17', '邀请人 ID': str(source['id']), 'Telegram ID': str(chat)}
    row = ui.row(owner['name'])
    for label, expected in values.items():
        assert row.find_element(By.CSS_SELECTOR, f'td[data-label="{label}"]').text == expected
    checkbox = next(option for option in ui.elements('.column-options label') if option.text.strip() == 'Telegram ID')
    checkbox.find_element(By.TAG_NAME, 'input').click()
    assert all(col.text != 'Telegram ID' for col in ui.elements('thead th'))
    ui.reload_page('用户管理')
    assert all(col.text != 'Telegram ID' for col in ui.elements('thead th'))
    live.visit(sibling, '/admin/users', '访问受限')
    assert live.request('/admin/user', token=sibling['token'], success=False)['code'] in (401,403)
    return f'UID #{owner["id"]} 姓名、UID、套餐、组、邀请人及 Telegram 单项及组合筛选，开关列、刷新和普通账号权限校验'


def catalogue_card(name):
    return ui.wait(lambda: next((card for card in ui.elements('.plan-grid section')
                                 if card.find_element(By.TAG_NAME, 'h2').text == name), None))


def plan_catalog_and_preview():
    buyer, insufficient = (live.actor(label) for label in ('plan-card-buyer', 'plan-card-insufficient'))
    group = new_group('plan-card-group')
    admin_write('/shop/order/accounting', 'POST', live.adjustment_form(buyer, '30.00', live.prefix))
    kinds = (('Day', 3, '日付 · 3 天'), ('Month', 2, '月付 · 60 天'),
             ('TrafficPack', 0, '流量包 · 无到期时间'), ('TrafficPack_CanStacked', 0, '叠加流量包 · 无到期时间'))
    active = []
    for index, (kind, multiple, duration) in enumerate(kinds, 1):
        values = {'name': f'{live.prefix}-catalogue-{kind}', 'type': 'PlanType_' + kind,
                  'price': f'{index}.20', 'group_id': group['id'], 'traffic': index * 1024**3,
                  'max_rules': 10 + index, 'speed_limit': index * 1000000, 'ip_limit': 2 + index,
                  'connection_limit': 20 + index, 'desc': f'方案说明 {index}'}
        live.visit(None, '/admin/plans', '套餐管理')
        ui.click('新建', '.page-actions')
        ui.field('type', values['type'])
        assert bool(ui.elements('dialog[open] input[name="multiple"]')) is bool(multiple)
        live.dialog({**values, **({'multiple': multiple} if multiple else {})}, '保存')
        product = next(row for row in admin_read('/shop/plan') if row['name'] == values['name'])
        assert all(str(product[key]) == str(value) for key, value in values.items())
        if multiple:
            assert product['multiple'] == multiple
        row = ui.row(product['name'])
        assert group['name'] in row.text and (f'{multiple * (30 if kind=="Month" else 1)} 天' if multiple else '无固定到期') in row.text
        active.append((product, duration))

    live.visit(buyer, '/shop', '套餐商城')
    ui.click('刷新商城')
    ui.text('账户余额 ¥30.00')
    documented = lambda product, duration: {
        '套餐与时长': duration, '流量额度': live.bytes_label(product['traffic']),
        '规则上限': str(product['max_rules']), '限速': f'{product["speed_limit"]*8//1000000} Mbps',
        'IP 上限': str(product['ip_limit']), '连接上限': str(product['connection_limit']),
    }
    def details(scope):
        return {key.text: key.find_element(By.XPATH, 'following-sibling::dd[1]').text
                for key in scope.find_elements(By.CSS_SELECTOR, 'dt')}
    def check_preview(product, duration):
        panel = ui.driver.find_element(By.CSS_SELECTOR, 'dialog[open]')
        expected = documented(product, duration)
        assert {**expected, '实付金额': f'¥{product["price"]}'} == details(panel)
        assert ('保留已用流量' if product['type'].endswith('CanStacked') else '清零已用流量') in panel.text
    first, first_duration = active[0]
    live.open_purchase(insufficient, first)
    check_preview(first, first_duration)
    opening = live.profile(insufficient)
    live.rejects(message='余额不足')
    assert live.profile(insufficient) == opening and not live.order_list(insufficient)
    live.open_purchase(buyer, first)
    check_preview(first, first_duration)
    before = live.profile(buyer)
    orders = live.order_list(buyer)
    admin_ui.cancel()
    assert live.profile(buyer) == before and live.order_list(buyer) == orders

    for product, duration in active:
        if product['type'].endswith('CanStacked'):
            admin_write(f'/user/{buyer["id"]}', 'POST', {'traffic_used': 2048})
        before, ledger = live.profile(buyer), live.order_list(buyer)
        catalogue_card(product['name'])
        live.open_purchase(buyer, product)
        card = catalogue_card(product['name'])
        assert details(card) == documented(product, duration) and product['desc'] in card.text
        assert card.find_element(By.CSS_SELECTOR, '.plan-price').text == '¥' + product['price']
        check_preview(product, duration)
        start = int(time.time())
        live.dialog()
        effective = live.profile(buyer)
        new = live.order_list(buyer)
        assert len(new) == len(ledger) + 1 and new[0]['status'] == 'OrderStatus_Finished'
        assert Decimal(before['balance']) - Decimal(effective['balance']) == Decimal(new[0]['amount']) == Decimal(product['price'])
        assert effective['plan_id'] == product['id']
        assert all(effective[key] == product[key] for key in ('group_id', 'max_rules', 'speed_limit', 'connection_limit', 'ip_limit'))
        stacked = product['type'].endswith('CanStacked')
        assert effective['traffic_enable'] == product['traffic'] + (before['traffic_enable'] if stacked else 0)
        assert effective['traffic_used'] == (before['traffic_used'] if stacked else 0)
        days = 3 if product['type'].endswith('_Day') else 60 if product['type'].endswith('_Month') else 0
        if days:
            assert abs(effective['expire'] - max(start, before['expire']) - days * 86400) <= 10
        else:
            assert effective['expire'] == 0

    for product, _ in active:
        witness = next(row['name'] for row, _ in active if row['id'] != product['id'])
        for hide in (True, False):
            live.visit(None, '/admin/plans', '套餐管理')
            open_row(product['name'], '编辑')
            live.dialog({'hide': hide}, '保存')
            assert item('/shop/plan', product['id'])['hide'] is hide
            live.visit(buyer, '/shop', '套餐商城')
            ui.click('刷新商城')
            catalogue_card(witness)
            assert (product['id'] in {row['id'] for row in live.data('/user/shop/plan', token=buyer['token'])}) is not hide
            ui.wait(lambda: any(product['name'] == card.find_element(By.TAG_NAME, 'h2').text
                                for card in ui.elements('.plan-grid section')) is not hide)
    product = active[0][0]
    live.visit(None, '/admin/plans', '套餐管理')
    open_row(product['name'], '删除')
    live.dialog()
    live.visit(buyer, '/shop', '套餐商城')
    catalogue_card(active[-1][0]['name'])
    assert product['id'] not in {row['id'] for row in live.data('/user/shop/plan', token=buyer['token'])}
    assert all(product['name'] != card.find_element(By.TAG_NAME, 'h2').text for card in ui.elements('.plan-grid section'))
    return '06-01、06-03、14-01 四类型由管理页实际创建。字段、条件倍率、商城卡片与预览、真实扣款权益、取消/余额不足、隐藏和删除均逐项核对'


def change_purchase_selection():
    buyer = live.actor('change-purchase')
    admin_write('/shop/order/accounting', 'POST', live.adjustment_form(buyer, '20.00', live.prefix))
    first = plan('changed-choice-first', price='6.00', traffic=4*1024**3)
    second = plan('changed-choice-second', price='8.00', traffic=6*1024**3)
    before, orders = live.profile(buyer), live.order_list(buyer)
    live.open_purchase(buyer, first)
    ui.text('¥6.00', 'dialog[open]')
    admin_ui.cancel()
    assert live.profile(buyer) == before and live.order_list(buyer) == orders
    live.open_purchase(buyer, second)
    ui.text('¥8.00', 'dialog[open]')
    live.dialog()
    after = live.profile(buyer)
    assert after['plan_id'] == second['id'] and after['traffic_enable'] == second['traffic']
    assert Decimal(before['balance']) - Decimal(after['balance']) == Decimal('8')

    code_a, code_b = live.prefix + '-choice-a', live.prefix + '-choice-b'
    for code, product, ratio in ((code_a, second, '.25'), (code_b, first, '.50')):
        admin_write('/shop/redeem/import', 'POST', {'plan_id': product['id'], 'discount_ratio': ratio,
                    'count': 2, 'codes': [code]})
    before, orders = live.profile(buyer), live.order_list(buyer)
    read_code = lambda code: admin_read('/shop/redeem?' + urlencode({'code': code}))[0]
    def quote(code, name, amount):
        ui.click('卡密兑换')
        live.dialog({'code': code})
        ui.click('确认兑换')
        ui.text(name, 'dialog[open]')
        ui.text(amount, 'dialog[open]')
    quote(code_a, second['name'], '¥2.00')
    admin_ui.cancel()
    assert live.profile(buyer) == before and live.order_list(buyer) == orders
    assert read_code(code_a)['count'] == 2 and read_code(code_b)['count'] == 2
    quote(code_b, first['name'], '¥3.00')
    live.dialog()
    after = live.profile(buyer)
    assert after['plan_id'] == first['id'] and after['traffic_enable'] == first['traffic']
    assert Decimal(before['balance']) - Decimal(after['balance']) == Decimal('3')
    assert len(live.order_list(buyer)) == len(orders) + 1
    assert read_code(code_a)['count'] == 2 and read_code(code_b)['count'] == 1
    return '取消首个套餐和首个卡密预览保持余额权益，改选对象后分别扣 8.00 和 3.00，只有最终卡密次数减少'


def single_tunnel_permission_matrix():
    accounts = (live.actor('tunnel-default'), live.actor('tunnel-allowed'))
    enabled = accounts[1]
    admin_write(f'/user/{enabled["id"]}', 'POST', {'allow_device': True})
    settings_path = '/kv/site_info'
    original = live.kv('site_info')
    path = '/user/devicegroup'
    records = {}
    try:
        for site_open, explicit in ((False, True), (True, True), (True, False), (False, False)):
            admin_write(settings_path, 'PUT', {**original, 'allow_single_tunnel': site_open})
            admin_write(f'/user/{enabled["id"]}', 'POST', {'allow_device': explicit})
            for index, person in enumerate(accounts):
                live.visit(person, '/device_group', '设备组与单端隧道')
                allowed = site_open or (index == 1 and explicit)
                buttons = [button for button in ui.elements('main button') if button.text == '新建单端隧道']
                assert bool(buttons) is allowed
                if allowed:
                    device = live.fixtures_tunnel(person, f'public-{int(site_open)}-override-{int(explicit)}-{index}')
                    assert device['uid'] == person['id'] and device['type'] == 'DeviceGroupType_OutboundByUser'
                    records.setdefault(person['id'], []).append(device)
                else:
                    before = live.data(path, token=person['token'])
                    result = live.request(path, 'PUT', {'name': live.prefix + '-disallowed'}, token=person['token'], success=False)
                    assert result['code'] != 0
                    assert live.data(path, token=person['token']) == before
        for person, other in (accounts, accounts[::-1]):
            device = records[person['id']][0]
            live.visit(person, '/device_group', '设备组与单端隧道')
            open_row(device['name'], '编辑', 'name', device['name'])
            for field in ('ratio', 'port_range', 'hide_status', 'allowed_in', 'allowed_out', 'enable_for_gid'):
                assert not ui.elements(f'dialog[open] [name="{field}"]')
            live.rejects({'config': '{'}, message='JSON')
            live.visit(other, '/device_group', '设备组与单端隧道')
            assert all(row['id'] != device['id'] for row in live.data(path, token=other['token']))
            assert not any(device['name'] in row.text for row in ui.elements('tbody tr'))
    finally:
        admin_write(settings_path, 'PUT', original)
    return '站点与个人四种组合逐角色逐次创建或拒绝，管理员专属字段未出现在自助表单，破损 JSON 被拒且设备只对所有者可见'


def plan_type_switch():
    holder, buyer = (live.actor(label) for label in ('plan-edit-holder', 'plan-edit-new'))
    for person in (holder, buyer):
        admin_write('/shop/order/accounting', 'POST', live.adjustment_form(person, '15.00', live.prefix))
    product = plan('plan-kind-change', type='PlanType_Day', multiple=2)
    live.purchase(holder, product)
    old_account, ledger = live.profile(holder), live.order_list(holder)
    destination = new_group('plan-edited-group')
    baseline = product
    name = product['name']
    options = (
        {'type': 'PlanType_Month', 'multiple': 2},
        {'type': 'PlanType_TrafficPack'},
        {'type': 'PlanType_Day', 'multiple': 5},
        {'group_id': destination['id'], 'traffic': 9*1024**3, 'max_rules': 17,
         'speed_limit': 1500000, 'ip_limit': 4, 'connection_limit': 11},
    )
    for values in options:
        form_values = {k: (int(v // 1024**3) if k == 'traffic' and v % 1024**3 == 0 else (v / 1024**3 if k == 'traffic' else v)) for k, v in values.items()}
        live.visit(None, '/admin/plans', '套餐管理')
        open_row(name, '编辑', 'type', baseline['type'])
        if 'type' in values:
            ui.field('type', values['type'])
        assert bool(ui.elements('dialog[open] input[name="multiple"]')) is (not values.get('type', baseline['type']).endswith('TrafficPack'))
        for key, value in form_values.items():
            ui.field(key, value)
        admin_ui.cancel()
        assert item('/shop/plan', product['id']) == baseline
        open_row(name, '编辑')
        if 'multiple' in values:
            ui.field('type', values['type'])
            ui.field('multiple', -1)
            ui.click('保存', 'dialog[open]')
            assert form_element('multiple').get_attribute('validationMessage')
        live.dialog(form_values, '保存')
        baseline = item('/shop/plan', product['id'])
        assert all(baseline[key] == value for key, value in values.items())
    assert live.profile(holder) == old_account and live.order_list(holder) == ledger
    live.open_purchase(buyer, product)
    for text in ('日付 · 5 天', '9 GiB', '12 Mbps', '17', '11'):
        ui.text(text, 'dialog[open]')
    live.dialog()
    actual = live.profile(buyer)
    assert actual['plan_id'] == product['id']
    for key in ('group_id', 'max_rules', 'speed_limit', 'ip_limit', 'connection_limit'):
        assert actual[key] == baseline[key]
    assert actual['traffic_enable'] == baseline['traffic']
    assert abs(actual['expire'] - int(time.time()) - 5*86400) <= 12
    assert live.profile(holder) == old_account and live.order_list(holder) == ledger
    return f'套餐 #{product["id"]} 日付、月付、流量包再切回日付，非法倍率拦截，取消不写入，新购买者权益正确，历史持有者权益及流水保持'


def console_date(value):
    return ui.driver.execute_script(
        "const value=arguments[0]; return value ? new Date(typeof value==='number'?value*1000:value).toLocaleString('zh-CN',{hour12:false}) : '—'",
        value)


def profile_account_and_renewal():
    group = new_group('profile-fields')
    product = plan('profile-fields', price='7.42', group_id=group['id'])
    for role, is_admin in (('ordinary', False), ('admin', True)):
        person = live.actor('profile-' + role)
        expires = int(time.time()) + (3600 if is_admin else 7200)
        admin_write(f'/user/{person["id"]}', 'POST', {
            'admin': is_admin, 'plan_id': product['id'], 'group_id': group['id'], 'expire': expires,
            'traffic_used': 2048, 'traffic_enable': 5*1024**3, 'speed_limit': 1750000,
            'ip_limit': 5, 'connection_limit': 16, 'max_rules': 8, 'balance': '9.41',
        })
        person['token'] = live.login(person['name'], ui.cfg['password'])
        account = live.profile(person)
        orders = live.order_list(person)
        live.visit(person, '/userinfo', '个人资料')
        ui.text(account['username'])
        actual = {dt.text: dt.find_element(By.XPATH, 'following-sibling::dd[1]').text
                  for dt in ui.elements('main dl.details dt')}
        expected = {
            '用户名': account['username'], '账号类型': '管理员' if is_admin else '普通用户',
            '用户组': account['group_name'], '账户余额': '¥'+account['balance'],
            '当前套餐': account['plan_name'], '到期时间': console_date(account['expire']),
            '流量': f'{live.bytes_label(account["traffic_used"])} / {live.bytes_label(account["traffic_enable"])}',
            '规则上限': str(account['max_rules']), '限速': '14 Mbps', 'IP 上限': str(account['ip_limit']),
            '连接上限': str(account['connection_limit']), '续费价格': '¥'+account['renew_price'],
        }
        assert all(actual[label] == value for label, value in expected.items()), actual
        ui.click('续费')
        for value in (account['plan_name'], '¥7.42', console_date(expires), '重置本周期已用流量'):
            ui.text(value, 'dialog[open]')
        admin_ui.cancel()
        ui.driver.find_element(By.LINK_TEXT, '充值').click()
        ui.text('套餐商城', 'h1')
        assert live.profile(person) == account and live.order_list(person) == orders
    return '普通及管理账号分别逐项与 /user/info 对照，实点充值跳转，续费预览核对全部字段，取消保持钱包、权益及订单'


def affiliate_ledger_types():
    person, buyer, outsider = (live.actor(tag) for tag in ('ledger-inviter', 'ledger-recipient', 'ledger-outsider'))
    original = live.kv('invite_config')
    product = plan('ledger-commission', price='6.40')
    try:
        admin_write('/kv/invite_config', 'PUT', {'enable': True, 'commission_rate': '.20', 'cycle': False, 'force_bind_telegram': False})
        admin_write(f'/user/{buyer["id"]}', 'POST', {'inviter': person['id']})
        admin_write('/shop/order/accounting', 'POST', live.adjustment_form(buyer, '9.00', live.prefix))
        live.purchase(buyer, product)
        for account in (person, outsider):
            admin_write('/aff/log/accounting', 'POST', live.adjustment_form(account, '2.53', live.prefix + '-ledger-note'))
        live.visit(person, '/afflog', '邀请返佣')
        ui.click('转入余额')
        live.dialog({'amount': '1.13'})
    finally:
        admin_write('/kv/invite_config', 'PUT', original)
    sample = live.data('/user/aff/log', token=person['token']) or []
    types = {'AffiliateLogType_Commission': '邀请返佣', 'AffiliateLogType_Accounting': '手工记账',
             'AffiliateLogType_Deposit': '划转至余额'}
    assert len(sample) == len(types) and {record['type'] for record in sample} == set(types)
    def visible_ids():
        return [int(cell.text) for cell in ui.elements('tbody td[data-label="编号"]')]
    def field(name, value):
        ui.field(name, value, '.list-query-search')
        ui.click('搜索', '.list-query-search')
    scopes = ((False, '/afflog', '邀请返佣'), (True, '/admin/afflog', '返佣记录'))
    for is_admin, route, title in scopes:
        live.visit(None if is_admin else person, route, title)
        if is_admin:
            field('uid', person['id'])
        ui.select('[aria-label="返佣状态"]', 'OrderStatus_Finished')
        ui.wait(lambda: set(visible_ids()) == {row['id'] for row in sample})
        for record in sample:
            ui.select('[aria-label="返佣类型"]', record['type'])
            ui.wait(lambda: visible_ids() == [record['id']])
            element = ui.elements('tbody tr.resource-row')[0]
            expected = {'说明': record['message'], '金额（元）': record['amount'],
                        '类型': types[record['type']], '状态': '已完成', '创建时间': console_date(record['created_at'])}
            for label, value in expected.items():
                rendered = element.find_element(By.CSS_SELECTOR, f'td[data-label="{label}"]').text
                assert rendered == (value or '—'), (label, rendered, value)
            if is_admin:
                assert f'{person["name"]} (#{person["id"]})' in element.text
        assert not ui.elements('td[data-label="订单号"],td[data-label="支付时间"]')
        ui.select('[aria-label="返佣类型"]', '')
        for state in ('OrderStatus_Open', 'OrderStatus_Closed'):
            ui.select('[aria-label="返佣状态"]', state)
            ui.text('暂无记录', 'tbody')
        ui.select('[aria-label="返佣状态"]', 'OrderStatus_Finished')
        field('message', live.prefix + '-ledger-note')
        field('amount', '2.53')
        want = next(row['id'] for row in sample if row['type'] == 'AffiliateLogType_Accounting')
        ui.wait(lambda: visible_ids() == [want])
        ui.click('刷新列表')
        ui.wait(lambda: visible_ids() == [want])
    return '08-01、16-01 真实购买、记账与划转产生三类流水。两侧逐字段和三状态筛选，按说明及金额组合、刷新、归属隔离均核对'


def registration_invite_modes():
    inviter = live.actor('registration-inviter')
    token = live.prefix.replace('-', '') + 'joincode'
    admin_write(f'/user/{inviter["id"]}', 'POST', {'invite_code': token})
    original = live.kv('site_info')
    path = '/kv/site_info'
    password = ui.cfg['password']
    scope = '.register-card form'

    def form(suffix=''):
        ui.driver.execute_script("sessionStorage.removeItem('hyperrelay.console.session')")
        ui.driver.get(ui.ROOT + '/console/#/register' + suffix)
        ui.driver.refresh()
        ui.wait(lambda: ui.elements(scope))

    def fill(name, confirmation=password):
        ui.field('username', name, scope)
        ui.field('password', password, scope)
        ui.field('confirmation', confirmation, scope)

    def submit(expected_inviter, name):
        ui.click('注册', scope)
        ui.text('概览', 'h1')
        session = ui.driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
        account = live.profile({'token': session})
        assert account['username'] == name and (account['inviter'] or 0) == expected_inviter and account['group_id'] == 1

    try:
        admin_write(path, 'PUT', {**original, 'allow_register': True, 'register_policy': 0, 'register_captcha_policy': 0})
        form()
        username = live.prefix + '-optional-no-invite'
        ui.click('注册', scope)
        assert ui.driver.find_element(By.NAME, 'username').get_attribute('validationMessage')
        fill(username, password + 'mismatch')
        ui.click('注册', scope)
        ui.text('两次输入的密码不同', scope)
        ui.click('显示密码', scope)
        assert ui.driver.find_element(By.NAME, 'password').get_attribute('type') == 'text'
        ui.click('隐藏密码', scope)
        ui.click('显示确认密码', scope)
        assert ui.driver.find_element(By.NAME, 'confirmation').get_attribute('type') == 'text'
        ui.click('隐藏确认密码', scope)
        fill(username)
        submit(0, username)
        form()
        fill(username)
        ui.click('注册', scope)
        ui.text('用户名', scope + ' [role=alert]')
        form()
        username = live.prefix + '-optional-manual'
        fill(username)
        ui.field('invite_code', token, scope)
        submit(inviter['id'], username)

        admin_write(path, 'PUT', {**original, 'allow_register': True, 'register_policy': 1, 'register_captcha_policy': 0})
        form('/' + token)
        assert not ui.elements(scope + ' [name="invite_code"]')
        username = live.prefix + '-invites-disabled'
        fill(username)
        submit(0, username)

        admin_write(path, 'PUT', {**original, 'allow_register': True, 'register_policy': 2, 'register_captcha_policy': 0})
        form()
        username = live.prefix + '-required-invite'
        fill(username)
        ui.click('注册', scope)
        assert ui.driver.find_element(By.NAME, 'invite_code').get_attribute('validationMessage')
        ui.field('invite_code', token + 'unknown', scope)
        ui.click('注册', scope)
        ui.text('邀请码', scope + ' [role=alert]')
        form('/' + token)
        assert ui.driver.find_element(By.NAME, 'invite_code').get_attribute('value') == token
        fill(username)
        submit(inviter['id'], username)
    finally:
        admin_write(path, 'PUT', original)
    return '游客真实注册覆盖可选、禁止和必需邀请码，手填和邀请链接实际落库，校验缺项、两项显隐、密码不一致、用户名重复及错误邀请码，读回默认组'


def dashboard_queue_details():
    expected_disabled = os.environ.get('HYPERRELAY_QUEUE_DISABLED', '1') == '1'
    queue = live.data('/system/info/queue')
    assert queue['disabled'] is expected_disabled, queue
    live.visit(None, '/admin/main', '管理概览')
    ui.click('刷新数据')
    ui.text('任务队列', 'main h2')
    if expected_disabled:
        ui.text('队列已关闭', 'main')
    else:
        assert 'traffic' in queue and 'forward_status' in queue
        expected = {key: str(value) for key, value in queue.items() if key != 'disabled'}
        def details():
            panels = ui.driver.find_elements(By.XPATH, '//h2[normalize-space(text())="任务队列"]/parent::section')
            panel = next(iter(panels), None)
            return panel.find_elements(By.CSS_SELECTOR, 'dl.details dt') if panel else []
        try:
            ui.wait(lambda: len(details()) == len(expected))
        except TimeoutException:
            raise AssertionError(f'队列字段 {[row.text for row in details()]} != {list(expected)}') from None
        actual = {key.text: key.find_element(By.XPATH, 'following-sibling::dd[1]').text
                  for key in details()}
        assert actual == expected, (actual, expected)
    ui.driver.find_element(By.LINK_TEXT, '查看节点探针').click()
    ui.text('节点探针', 'h1')
    mode = '关闭' if expected_disabled else '启用'
    return f'管理概览队列{mode}时逐项对照真实 API，实际点击跳转探针'


def site_settings_switches():
    ordinary = live.actor('site-field-consumer')
    original = live.kv('site_info')
    path = '/kv/site_info'
    baseline = {**original, 'title': live.prefix + '-original', 'allow_register': True,
                'allow_single_tunnel': True, 'allow_looking_glass': True, 'register_policy': 0,
                'register_captcha_policy': 0, 'diagnose_hide_ip': 0, 'theme_policy': 0,
                'transparent_theme_bg_desktop': '', 'transparent_theme_bg_mobile': ''}
    admin_write(path, 'PUT', baseline)
    guest_site = lambda: json.loads(live.data('/guest/kv/site_info', token=''))
    variants = (
        ('title', live.prefix + '-saved'),
        ('allow_register', False), ('allow_register', True),
        ('register_policy', 2), ('register_captcha_policy', 1),
        ('allow_single_tunnel', False), ('allow_looking_glass', False),
        ('diagnose_hide_ip', 1), ('theme_policy', 1),
        ('transparent_theme_bg_desktop', '/console/coverage-desktop.png'),
        ('transparent_theme_bg_mobile', '/console/coverage-mobile.png'),
        ('transparent_theme_bg_desktop', ''), ('transparent_theme_bg_mobile', ''),
    )

    def form():
        live.visit(None, '/admin/settings', '系统设置')
        return admin_ui.section('站点与注册')

    def guest(route):
        ui.driver.execute_script("sessionStorage.removeItem('hyperrelay.console.session')")
        ui.driver.get(ui.ROOT + '/console/#' + route)
        ui.driver.refresh()

    def background(expected):
        ui.wait(lambda: ui.driver.execute_script(
            "const bg=getComputedStyle(document.querySelector('.workspace')).backgroundImage; "
            "return arguments[0] ? bg.includes(arguments[0]) : !bg.includes('/coverage-')", expected))

    try:
        for name, value in variants:
            scope = form()
            element = ui.wait(lambda: next(iter(ui.elements(scope + f' [name="{name}"]')), None))
            old = live.kv('site_info')
            if isinstance(value, bool):
                assert element.is_selected() is old[name]
            else:
                assert element.get_attribute('value') == str(old[name])
            ui.field(name, value, scope)
            ui.click('保存', scope)
            admin_ui.cancel()
            assert live.kv('site_info') == guest_site() == old
            ui.click('保存', scope)
            live.dialog()
            assert live.kv('site_info') == guest_site() == {**old, name: value}
            if name == 'title':
                live.visit(ordinary, '/', '概览')
                ui.text(value, 'main')
            elif name == 'allow_register':
                guest('/register')
                if value:
                    ui.wait(lambda: ui.elements('.register-card form'))
                else:
                    ui.text('站点已关闭注册')
            elif name in ('register_policy', 'register_captcha_policy'):
                guest('/register')
                if name == 'register_policy':
                    assert ui.wait(lambda: next(iter(ui.elements('input[name="invite_code"]')), None)).get_dom_attribute('required')
                else:
                    ui.click('获取验证码')
                    ui.wait(lambda: ui.elements('.captcha-image img'))
            elif name == 'allow_single_tunnel':
                live.visit(ordinary, '/device_group', '设备组与单端隧道')
                assert all(button.text != '新建单端隧道' for button in ui.elements('main button'))
            elif name == 'allow_looking_glass':
                live.visit(ordinary, '/looking_glass', '网络拨测')
                ui.text('站点未开放网络拨测')
            elif name.startswith('transparent_theme_bg'):
                mobile = name.endswith('mobile')
                other = 'transparent_theme_bg_desktop' if mobile else 'transparent_theme_bg_mobile'
                ui.driver.set_window_size(*( (390, 844) if mobile else (1440, 960) ))
                live.visit(ordinary, '/', '概览')
                background(value or old[other])
        harmless = ('site_notice', 'payment_info', 'invite_config')
        for key in harmless:
            assert live.request('/guest/kv/' + key, token='', success=False)['code'] == 404
    finally:
        ui.driver.set_window_size(1440, 960)
        admin_write(path, 'PUT', original)
    return '18-01、M18-01 十项站点设置逐项旧值、取消、保存与公共 API 对账，真实访客和普通角色检查注册、验证码、隧道、拨测，横竖屏背景设置和清空'


def invite_policy_history_and_transfer():
    inviter, buyer, comparison = (live.actor(tag) for tag in ('invite-history', 'old-invite-buyer', 'invite-control'))
    original = live.kv('invite_config')
    site = live.kv('site_info')
    config_path, site_path = '/kv/invite_config', '/kv/site_info'
    inviter_path = f'/user/{inviter["id"]}'
    old_code = live.prefix.replace('-', '') + 'joinhistory'
    admin_write(inviter_path, 'POST', {'invite_code': old_code})
    admin_write(f'/user/{buyer["id"]}', 'POST', {'inviter': inviter['id']})
    product = plan('invite-history', price='4.00')
    admin_write('/shop/order/accounting', 'POST', live.adjustment_form(buyer, '20.00', live.prefix))
    aff = lambda: live.data('/user/aff/log', token=inviter['token']) or []
    balance = lambda: Decimal(live.profile(inviter)['aff_balance'])
    flags = {'enable': True, 'commission_rate': '.10', 'cycle': False, 'force_bind_telegram': False}

    def edit_inviter(values):
        live.visit(None, '/admin/users', '用户管理')
        cell = ui.wait(lambda: next((item for item in ui.elements('td[data-label="用户名"]')
                                     if item.text == inviter['name']), None))
        row = cell.find_element(By.XPATH, '..')
        row.find_element(By.XPATH, './/button[normalize-space(text())="邀请返佣设置" or @aria-label="邀请返佣设置"]').click()
        live.dialog(values)

    try:
        admin_write(config_path, 'PUT', flags)
        live.purchase(buyer, product)
        assert balance() == Decimal('.40')
        history = {row['id']: row for row in aff()}
        assert len(history) == 1
        live.visit(inviter, '/userinfo', '个人资料')
        ui.click('生成邀请码')
        live.dialog()
        new_code = live.profile(inviter)['invite_code']
        assert new_code != old_code
        edit_inviter({'follow_site': False, 'enable': True, 'rate': '25', 'cycle': True})
        live.visit(inviter, '/afflog', '邀请返佣')
        ui.text('25%', 'main')
        ui.text('循环返佣按受邀用户', 'main')
        ui.click('复制邀请链接')
        link = ui.driver.execute_async_script('navigator.clipboard.readText().then(arguments[0])')
        assert link.endswith('/register/'+new_code)
        assert {row['id']: row for row in aff()} == history and live.profile(buyer)['inviter'] == inviter['id']
        live.purchase(buyer, product)
        assert balance() == Decimal('1.40')
        assert all({row['id']: row for row in aff()}[identity] == row for identity, row in history.items())

        admin_write(site_path, 'PUT', {**site, 'allow_register': True, 'register_policy': 2, 'register_captcha_policy': 0})
        def register(url, name):
            ui.driver.execute_script("sessionStorage.removeItem('hyperrelay.console.session')")
            ui.driver.get(url)
            ui.driver.refresh()
            for key, value in {'username': name, 'password': ui.cfg['password'], 'confirmation': ui.cfg['password']}.items():
                ui.field(key, value, '.register-card form')
            ui.click('注册', '.register-card form')
        name = live.prefix+'-regenerated-invite'
        register(ui.ROOT + '/console/#/register/' + old_code, name)
        ui.text('邀请码', '.register-card [role=alert]')
        register(link, name)
        ui.text('概览', 'h1')
        session = ui.driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
        assert live.profile({'token': session})['inviter'] == inviter['id']

        edit_inviter({'enable': False})
        live.visit(inviter, '/afflog', '邀请返佣')
        ui.text('未开启', 'main')
        live.purchase(buyer, product)
        assert balance() == Decimal('1.40')
        edit_inviter({'follow_site': True})
        assert live.data('/user/aff/config', token=inviter['token']) == live.data('/user/aff/config', token=comparison['token'])
        live.visit(inviter, '/afflog', '邀请返佣')
        ui.text('首购返佣按受邀用户', 'main')
        start = (live.profile(inviter), live.order_list(inviter), aff())
        for amount in ('0', '100'):
            ui.click('转入余额')
            live.rejects({'amount': amount})
            assert (live.profile(inviter), live.order_list(inviter), aff()) == start
        ui.click('转入余额')
        live.dialog({'amount': '.40'})
        assert balance() == Decimal('1.00') and Decimal(live.profile(inviter)['balance']) == Decimal('.40')
        assert len(aff()) == len(start[2]) + 1 and len(live.order_list(inviter)) == len(start[1]) + 1
    finally:
        admin_write(site_path, 'PUT', site)
        admin_write(config_path, 'PUT', original)
    return '09-06、M08-02 真实旧链接拒绝、新链接注册，历史关系和账本保持。个人覆盖 25% 循环购买实际到账，停用及继承有效，零额/超额拒绝与合法划转对账'


def site_affiliate_policy_panel():
    payee, override, buyer, peer, blocked = (live.actor('site-aff-' + suffix) for suffix in ('payee', 'override', 'buyer', 'peer', 'blocked'))
    config = '/kv/invite_config'
    original = live.kv('invite_config')
    product = plan('site-affiliate', price='10.00')
    for shopper, sponsor in ((buyer, payee), (peer, override), (blocked, payee)):
        admin_write(f'/user/{shopper["id"]}', 'POST', {'inviter': sponsor['id']})
        admin_write('/shop/order/accounting', 'POST', live.adjustment_form(shopper, '60.00', live.prefix))
    override_values = {'enable': True, 'commission_rate': '.20', 'cycle': True, 'force_bind_telegram': False}
    admin_write(f'/user/{override["id"]}', 'POST', {'invite_config': json.dumps(override_values)})
    defaults = {**override_values, 'commission_rate': '.10', 'cycle': False}
    def settings():
        live.visit(None, '/admin/settings', '系统设置')
        return admin_ui.section('邀请返佣')
    def effective(person):
        policy = live.data('/user/aff/config', token=person['token'])
        return {**policy, 'commission_rate': Decimal(policy['commission_rate'])}
    def save(field, value):
        section = settings()
        before = live.kv('invite_config')
        control = ui.wait(lambda: next(iter(ui.elements(section + f' [name="{field}"]')), None))
        if field == 'rate':
            assert Decimal(control.get_attribute('value')) == Decimal(before['commission_rate']) * 100
        else:
            assert control.is_selected() is before[field]
        ui.field(field, value, section)
        ui.click('保存', section)
        admin_ui.cancel()
        assert live.kv('invite_config') == before
        ui.click('保存', section)
        live.dialog()
        saved = live.kv('invite_config')
        if field == 'rate':
            assert Decimal(saved['commission_rate']) == Decimal(value) / 100
        else:
            assert saved[field] is value
        assert effective(override) == {**override_values, 'commission_rate': Decimal('.20')}

    def buy(purchaser, sponsor, earned):
        before = Decimal(live.profile(sponsor)['aff_balance'])
        rows = live.data('/user/aff/log', token=sponsor['token']) or []
        live.purchase(purchaser, product)
        assert Decimal(live.profile(sponsor)['aff_balance']) == before + Decimal(earned)
        assert len(live.data('/user/aff/log', token=sponsor['token']) or []) == len(rows) + int(Decimal(earned) > 0)

    try:
        admin_write(config, 'PUT', defaults)
        save('cycle', True)
        buy(buyer, payee, '1.00')
        buy(buyer, payee, '1.00')
        save('rate', '0')
        buy(buyer, payee, '0')
        buy(peer, override, '2.00')
        save('rate', '10')
        section = settings()
        ui.field('rate', '101', section)
        ui.click('保存', section)
        assert ui.driver.find_element(By.CSS_SELECTOR, section + ' [name="rate"]').get_attribute('validationMessage')
        assert Decimal(effective(payee)['commission_rate']) == Decimal('.10')
        save('enable', False)
        buy(buyer, payee, '0')
        save('enable', True)
        save('force_bind_telegram', True)
        before = (live.profile(blocked), live.order_list(blocked))
        live.open_purchase(blocked, product)
        live.rejects(message='Telegram')
        assert (live.profile(blocked), live.order_list(blocked)) == before
        save('force_bind_telegram', False)
        buy(blocked, payee, '1.00')
        save('cycle', False)
        buy(blocked, payee, '0')
    finally:
        admin_write(config, 'PUT', original)
    return '18-04、M18-05 真实站点返佣逐项取消和保存，循环两次、0%/10%、停用和首购绑定门槛实测，一组个人覆盖独立到账并核对钱包与流水'


CASES = {
    '01-02': dashboard_information, '01-05': site_route_gates, 'M01-02': site_overview_updates, '12-02': group_deletion,
    'SMOKE': release_menu_smoke,
    'M12-01': group_rename, 'M12-02': group_order, 'M14-03': plans_order,
    'M15-01': ledger_wallet, 'M16-01': ledger_affiliate, 'M17-01': code_overwrite,
    'A-01': authentication, 'M09-01': change_password, 'M09-02': invite_change,
    'M07-01': pending_order_cancel, 'M10-01': query_period,
    'M11-01': user_metadata, 'M11-04': individual_plan_sync, 'M18-02': notice_edit,
    'M08-01': affiliate_transfer_edit, '06-02': recharge_orders, 'M05-01': change_ping_target,
    'M02-05': rule_folders, 'M03-01': single_tunnel_fields, 'M16-02': delete_affiliate_records,
    '14-02': plan_lifecycle,
    'M09-04': notification_drafts,
    '15-02': wallet_accounting, '15-04': delete_order_records, '17-02': redeem_input_boundaries,
    'M09-03': auto_renew_controls,
    'X-05': affiliate_cycle,
    'M18-03': payment_settings_edits,
    'M19-03': offline_policy_edits,
    'X-04': coupon_quote_consistency,
    'M11-02': numeric_user_edits, 'M11-03': account_invite_edits,
    'M11-06': admin_password_reset,
    '02-01': rule_table_filters, '17-01': redeem_table_filters, '18-02': site_config_json,
    '07-01': order_search_fields, '11-01': user_table_filters,
    '03-01': single_tunnel_permission_matrix, '06-01': plan_catalog_and_preview,
    'M06-02': change_purchase_selection, 'M14-02': plan_type_switch,
    '08-01': affiliate_ledger_types, '09-01': profile_account_and_renewal, 'A-02': registration_invite_modes,
    '10-02': dashboard_queue_details,
    '09-06': invite_policy_history_and_transfer, '18-01': site_settings_switches,
    '18-04': site_affiliate_policy_panel,
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--case', choices=CASES, action='append')
    selected = parser.parse_args().case or list(CASES)
    if not ui.isolated_fixture():
        raise RuntimeError('Use the disposable Linux fixture')
    live.prefix = 'edits-' + secrets.token_hex(4)
    ui.cfg['admin'] = live.login(ui.cfg['admin_name'], ui.cfg['admin_password'])
    options = webdriver.ChromeOptions()
    for value in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--ignore-certificate-errors', '--window-size=1440,960'):
        options.add_argument(value)
    with webdriver.Chrome(options=options) as driver:
        ui.driver = live.driver = driver
        driver.get(ui.ROOT + '/console/')
        driver.execute_cdp_cmd('Browser.grantPermissions', {'origin':ui.ROOT,'permissions':['clipboardReadWrite','clipboardSanitizedWrite']})
        for code in selected:
            @wraps(CASES[code])
            def verify():
                ui.check(True, code + ' ' + CASES[code]())
            ui.run(code, verify)
    ui.save()
    raise SystemExit(any(row['status'] == 'FAIL' for row in ui.results))


if __name__ == '__main__':
    main()
