"""Manage acceptance fixtures through the production console on Linux."""
import contextlib
import base64
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
import urllib.parse
import urllib.request

import client_live as c
from selenium import webdriver
from selenium.webdriver.common.action_chains import ActionChains
from selenium.webdriver.common.by import By
from selenium.webdriver.common.keys import Keys

cfg = c.cfg
prefix = c.PREFIX
api, admin, check = c.api, c.admin, c.check
click, field, confirm, row, row_action = c.click, c.field, c.confirm, c.row, c.row_action
navigate, text, wait = c.navigate, c.text, c.wait
user_token = ''
group_id = 0
plan_id = 0
device_id = 0


def named(path, name, key='name'):
    return next((item for item in admin(path)['data'] or [] if item.get(key) == name), None)


def match_user(name):
    return named('/user?username=' + urllib.parse.quote(name), name, 'username')


def user(path, method='GET', values=None, success=True):
    return api(path, method, values, user_token, success)


def move_session(value, route, heading):
    c.driver.execute_script("sessionStorage.setItem('hyperrelay.console.session',arguments[0])", value)
    c.driver.get(c.ROOT + '/console/#' + route)
    c.driver.refresh()
    text(heading, 'h1')


@contextlib.contextmanager
def user_view(route, heading):
    try:
        move_session(user_token, route, heading)
        yield
    finally:
        move_session(cfg['admin'], '/admin/main', '管理概览')


def edit(values, submit='保存'):
    for name, value in values.items():
        field(name, value)
    confirm(submit)


def cancel():
    click('取消', 'dialog[open]')
    wait(lambda: not c.elements('dialog[open]'))


def search(label, value):
    element = c.driver.find_element(By.CSS_SELECTOR, f'input[aria-label="{label}"]')
    element.send_keys(Keys.CONTROL, 'a')
    element.send_keys(value or Keys.BACKSPACE)
    click('搜索')


def delete_one(name):
    row_action(name, '删除')
    confirm()


def toggle_row(name):
    row(name).find_element(By.CSS_SELECTOR, 'input[type=checkbox]').click()


def dashboard():
    navigate('/admin/main', '管理概览')
    stats = admin('/statistic')['data']
    for label, key in [('用户总数','total_users'), ('节点总数','total_nodes'), ('转发规则','total_rules')]:
        metric = next(e for e in c.elements('.metric') if label in e.text)
        count = int(re.sub(r'[^0-9]', '', metric.find_element(By.TAG_NAME, 'strong').text))
        check(count == stats[key], '管理概览 ' + label + ' 与服务端一致')
    text('用户今日计费流量排行')
    text('节点今日实测流量排行')
    text('任务队列')
    for rank in stats.get('user_traffic_rank_today', []) or []:
        if rank.get('username') == prefix:
            text(prefix, 'tbody')
    check(True, '实时概览流量排行及任务队列可读')
    c.driver.find_element(By.LINK_TEXT, '查看节点探针').click()
    text('节点探针', 'h1')
    text('实时更新已连接')
    check(True, '管理概览跳转真实节点探针')


def groups():
    global group_id
    navigate('/admin/user_group', '用户组')
    n = prefix + '-group'
    click('新建')
    cancel()
    check(not named('/usergroup', n), '用户组创建取消')
    click('新建')
    edit({'name': n})
    group = named('/usergroup', n)
    group_id = group['id']
    row_action(n, '编辑')
    edit({'name': n + '-edited'})
    row_action(n + '-edited', '排序')
    edit({'show_order': 93}, '确认')
    click('刷新列表')
    row(n + '-edited')
    check(named('/usergroup', n + '-edited')['show_order'] == 93, '用户组创建、编辑、排序刷新持久化')
    for tag in ('-group-single', '-group-batch-a', '-group-batch-b'):
        click('新建')
        edit({'name': prefix + tag})
        row(prefix + tag)
    row_action(prefix + '-group-single', '删除')
    cancel()
    check(named('/usergroup', prefix + '-group-single'), '删除用户组取消')
    delete_one(prefix + '-group-single')
    for tag in ('-group-batch-a', '-group-batch-b'):
        toggle_row(prefix + tag)
    click('删除选中')
    confirm()
    check(all(not named('/usergroup', prefix + tag) for tag in ('-group-single', '-group-batch-a','-group-batch-b')),
          '用户组单条和批量删除')


def users():
    navigate('/admin/users', '用户管理')
    search('搜索用户名', 'missing-' + prefix)
    text('暂无记录', 'tbody')
    search('搜索用户名', prefix)
    row(prefix)
    check(True, '管理员搜索用户无结果和命中')
    name = prefix + '-managed'
    if not match_user(name):
        click('新建用户')
        edit({'username':name})
    created = match_user(name)
    search('搜索用户名', name)
    row_action(name, '编辑')
    edit({'group_id':group_id,'traffic_enable':1048576,'max_rules':4,'allow_device':True,'note':prefix})
    after = match_user(name)
    check(after['group_id']==group_id and after['max_rules']==4 and after['traffic_enable']==1048576,
          '创建管理用户后编辑用户组、额度及规则上限')
    navigate('/admin/user_group', '用户组')
    check(named('/usergroup', prefix+'-group-edited')['user_count']>=1, '用户组人数随用户归属更新')
    navigate('/admin/users', '用户管理')
    search('搜索用户名', name)
    row_action(name, '重置密码')
    edit({'new_password':cfg['password2']}, '确认')
    result = api('/auth/login', 'POST', {'username':name,'password':cfg['password2']}, auth='')['data']
    check(api('/user/info', auth=result)['data']['id']==created['id'], '管理员密码重置后新密码实际登录')
    row_action(name, '编辑')
    edit({'banned':True})
    denied=api('/auth/login','POST',{'username':name,'password':cfg['password2']},auth='',success=False)
    check(denied['code']!=0 and match_user(name)['banned'], '禁用用户后拒绝真实登录')
    row_action(name, '编辑')
    edit({'banned':False})
    result=api('/auth/login','POST',{'username':name,'password':cfg['password2']},auth='')['data']
    check(bool(result), '解禁用户后重新登录')
    row(name).find_element(By.LINK_TEXT,'代管规则').click()
    text('代管规则','h1')
    click('新建规则','.page-actions')
    c.rule_form(prefix+'-managed-rule',19021)
    confirm('创建规则')
    rule_row=row(prefix+'-managed-rule')
    actual=api('/user/forward',auth=result)['data'][0]
    c.rule_port=actual['listen_port']
    check(actual['uid']==created['id'] and bool(rule_row), '代管规则实际落到目标账号')
    c.verify_echo(True,'管理端代管创建')
    row_action(prefix+'-managed-rule','删除规则')
    confirm('确认删除')
    c.verify_echo(False,'管理端代管删除')
    navigate('/admin/users','用户管理')
    for what, path in [('用户','/user/delete_unused'),('规则','/user/delete_unused_rules')]:
        click('查看无效'+what)
        confirm()
        text('查看无效'+what,'.section-stack h2')
        click('清理无效'+what)
        cancel()
        check(True,'预览及取消全局清理无效'+what)
        candidates=admin(path)['data'] or []
        if not candidates:
            click('清理无效'+what)
            click('预览','dialog[open]')
            text('没有待清理的'+what,'dialog[open] [role=alert]')
            cancel()
            check(not admin(path)['data'],'空候选停止清理无效'+what)
    search('搜索用户名',name)
    toggle_row(name)
    click('删除选中')
    confirm()
    check(not match_user(name),'管理员批量删除测试用户')


def devices():
    global device_id
    navigate('/admin/device_group','设备组管理')
    n=prefix+'-device-admin'
    if named('/devicegroup',n+'-edited'):
        admin('/devicegroup','DELETE',{'ids':[named('/devicegroup',n+'-edited')['id']]})
        click('刷新列表')
    if not named('/devicegroup',n):
        click('新建设备组')
        edit({'name':n,'type':'DeviceGroupType_AgentOnly','ratio':1.25,'note':prefix},'确认')
    created=named('/devicegroup',n)
    device_id=created['id']
    row_action(n,'编辑')
    edit({'name':n+'-edited','ratio':1.5,'hide_status':1,'config':'{"protocol":"tls"}'},'确认')
    n+='-edited'
    row_action(n,'更多设备组操作')
    click('调整排序','dialog[open]')
    edit({'show_order':91},'确认')
    check(named('/devicegroup',n)['show_order']==91,'管理设备组创建、编辑与排序持久化')
    row_action(n,'更多设备组操作')
    click('查看令牌','dialog[open]')
    text('节点令牌','dialog[open]')
    confirm('关闭')
    row_action(n,'重置令牌')
    cancel()
    check(named('/devicegroup',n)['token']==created['token'],'管理端取消重置保留节点令牌')
    row_action(n,'重置令牌')
    confirm()
    check(named('/devicegroup',n)['token']!=created['token'],'管理端重置生成新节点令牌')
    row_action(n,'更多设备组操作')
    click('清零流量','dialog[open]')
    confirm()
    check(named('/devicegroup',n)['traffic_used']==0,'管理设备组清零流量')
    row_action(n,'更多设备组操作')
    click('下发状态','dialog[open]')
    click('确认','dialog[open]')
    text('节点未连接','dialog[open] [role="alert"]')
    cancel()
    check(True,'离线设备组下发状态显示后端提示')
    click('新建文件夹')
    edit({'name':prefix+'-device-folder'},'确认')
    folder=next(f for f in admin('/devicegroup/folder')['data']['folders'] if f['name']==prefix+'-device-folder')
    row_action(n,'更多设备组操作')
    click('移动文件夹','dialog[open]')
    edit({'folder_id':folder['id']},'确认')
    c.select('[aria-label="按文件夹筛选"]',folder['id'])
    row(n)
    click('重命名')
    edit({'name':prefix+'-device-folder-edited'},'确认')
    check(any(f['name']==prefix+'-device-folder-edited' for f in admin('/devicegroup/folder')['data']['folders']),
          '管理设备组文件夹创建、移动、筛选及重命名')
    click('删除文件夹')
    confirm()
    row(n)
    check(not any(f['id']==folder['id'] for f in admin('/devicegroup/folder')['data']['folders'] or []),
          '删除设备组文件夹后设备组保留')
    click('刷新列表')
    row(n)
    row_action(n,'删除')
    cancel()
    check(named('/devicegroup',n),'管理设备组取消删除')


def plans():
    global plan_id
    navigate('/admin/plans','套餐管理')
    n=prefix+'-admin-plan'
    click('新建')
    edit({'name':n,'price':2.25,'group_id':group_id,'traffic':1048576,'multiple':1,'max_rules':20,'desc':'QA plan'},'保存')
    plan_id=named('/shop/plan',n)['id']
    row_action(n,'排序')
    edit({'show_order':87},'确认')
    check(named('/shop/plan',n)['show_order']==87,'管理端新建套餐、排序持久化')
    with user_view('/shop','套餐商城'):
        card=next(e for e in c.elements('section.panel-block') if n in e.text)
        card.find_element(By.TAG_NAME,'button').click()
        confirm()
    info=user('/user/info')['data']
    check(info['plan_id']==plan_id and info['traffic_enable']==1048576 and info['group_id']==group_id,
          '管理套餐上架后客户端购买及权益生效')
    navigate('/admin/plans','套餐管理')
    row_action(n,'编辑')
    edit({'traffic':2097152,'max_rules':12,'speed_limit':200,'hide':True})
    row_action(n,'同步订阅')
    edit({'update_traffic':True,'update_group':True,'update_max_rules':True,'update_limits':True},'确认')
    revised=user('/user/info')['data']
    check(revised['traffic_enable']==2097152 and revised['max_rules']==12 and revised['speed_limit']==200,
          '套餐改额和限速同步给现有订阅')
    with user_view('/shop','套餐商城'):
        check(all(n not in e.text for e in c.elements('section.panel-block')),'隐藏套餐后普通用户商城实时移除')
    navigate('/admin/plans','套餐管理')
    row_action(n,'编辑')
    edit({'hide':False})
    check(not named('/shop/plan',n)['hide'],'取消隐藏套餐后保存')


def orders():
    navigate('/admin/orders','订单管理')
    uid=user('/user/info')['data']['id']
    before=float(user('/user/info')['data']['balance'])
    click('手工记账')
    for key, value in {'uid':uid,'amount':3.50,'message':prefix+'-accounting'}.items():
        field(key, value)
    click('预览','dialog[open]')
    confirm()
    ledger=next(r for r in user('/user/shop/order?size=100')['data'] if r['message']==prefix+'-accounting')
    search('搜索订单号',ledger['order_no'])
    row(ledger['order_no'])
    check(round(float(user('/user/info')['data']['balance'])-before,2)==3.50,'管理员手工记账与客户端余额及流水对账')
    click('刷新列表')
    row(ledger['order_no'])
    with user_view('/shop','套餐商城'):
        click('充值')
        edit({'amount':'1.31','gateway_name':cfg['gateway']},'确认')
        text('打开付款页面')
    opened=next(r for r in user('/user/shop/order?status=OrderStatus_Open')['data'] if r['amount']=='1.31')
    navigate('/admin/orders','订单管理')
    search('搜索订单号',opened['order_no'])
    row_action(opened['order_no'],'确认收款')
    cancel()
    check(any(r['id']==opened['id'] for r in user('/user/shop/order?status=OrderStatus_Open')['data']),
          '退出确认收款后订单仍待支付')
    row_action(opened['order_no'],'确认收款')
    confirm()
    with user_view('/orders','我的订单'):
        check('已完成' in row(opened['order_no']).text,'管理员确认收款后用户订单状态更新')
    check(round(float(user('/user/info')['data']['balance'])-before,2)==4.81,'手工收款仅按订单金额记一次')
    navigate('/admin/orders','订单管理')
    search('搜索订单号',ledger['order_no'])
    delete_one(ledger['order_no'])
    check(not any(r['id']==ledger['id'] for r in user('/user/shop/order?size=100')['data']),
          '订单删除后用户流水同步移除')


def affiliates():
    navigate('/admin/afflog','返佣记录')
    info=user('/user/info')['data']
    click('手工记账')
    for key, value in {'uid':info['id'],'amount':'2.37','message':prefix+'-commission'}.items():
        field(key, value)
    click('预览','dialog[open]')
    confirm()
    search('按用户 ID 筛选',str(info['id']))
    row(prefix+'-commission')
    check(round(float(user('/user/info')['data']['aff_balance'])-float(info['aff_balance']),2)==2.37,
          '返佣手工记账后用户佣金余额更新')
    with user_view('/afflog','邀请返佣'):
        row(prefix+'-commission')
        click('转入余额')
        edit({'amount':'.23'},'确认')
    revised=user('/user/info')['data']
    check(round(float(revised['balance'])-float(info['balance']),2)==.23,'佣金划转到钱包后金额正确')
    navigate('/admin/afflog','返佣记录')
    search('按用户 ID 筛选',str(info['id']))
    click('刷新列表')
    toggle_row(prefix+'-commission')
    click('删除选中')
    cancel()
    row(prefix+'-commission')
    click('删除选中')
    confirm()
    check(not any(r['message']==prefix+'-commission' for r in user('/user/aff/log?size=100')['data']),
          '管理返佣批量删除同步至客户端')


def redeems():
    navigate('/admin/redeem','兑换码管理')
    primary=prefix+'-redeem-a'
    secondary=prefix+'-redeem-b'
    click('导入兑换码')
    edit({'plan_id':plan_id,'discount_ratio':0,'count':1,'codes':primary+'\n'+secondary},'确认')
    search('搜索兑换码',prefix+'-redeem')
    row(primary)
    row(secondary)
    code=named('/shop/redeem?code='+primary,primary,'code')
    check(code['plan_id']==plan_id and code['count']==1,'管理端批量导入及搜索兑换码')
    with user_view('/shop','套餐商城'):
        click('卡密兑换')
        edit({'code':primary},'确认')
        click('确认兑换')
        confirm()
        text('兑换成功')
    navigate('/admin/redeem','兑换码管理')
    search('搜索兑换码',prefix+'-redeem')
    remaining=named('/shop/redeem?code='+primary,primary,'code')
    check(remaining is None or remaining['count']==0,'用户核销后管理端剩余次数更新')
    click('刷新列表')
    for name in ([primary,secondary] if remaining else [secondary]):
        toggle_row(name)
    click('删除选中')
    confirm()
    check(not admin('/shop/redeem?code='+prefix+'-redeem')['data'],'批量删除兑换码')


def remaining_list_controls():
    uid=user('/user/info')['data']['id']
    for route,title,path in [('/admin/orders','订单管理','/shop/order'),('/admin/afflog','返佣记录','/aff/log')]:
        navigate(route,title)
        missing = 21 - admin(path+'?size=20')['count']
        if missing > 0:
            for _ in range(missing):
                admin(path+'/accounting','POST',{'uid':uid,'amount':'0.01','message':prefix+'-pagination'})
            click('刷新列表')
        click('下一页','.pagination')
        response=admin(path+'?page=2&size=20')
        assert response['data']
        wait(lambda:len(c.elements('tbody tr.resource-row'))==len(response['data']))
        check(True,title+'分页和后端总数一致')
        click('上一页','.pagination')
        wait(lambda:len(c.elements('tbody tr.resource-row'))==20)
    navigate('/admin/redeem','兑换码管理')
    codes=[prefix+f'-page-{i:02d}' for i in range(21)]
    for start in range(0,len(codes),7):
        click('导入兑换码')
        for key,value in [('plan_id',plan_id),('discount_ratio',1),('count',2)]:
            field(key,value)
        batch='\n'.join(codes[start:start+7])
        check(field('codes',batch).get_attribute('value')==batch,'兑换码导入输入框保留完整多行数据 '+str(start))
        confirm()
    search('搜索兑换码',prefix+'-page')
    click('下一页','.pagination')
    wait(lambda:len(c.elements('tbody tr.resource-row'))==1)
    toggle_row(c.elements('tbody tr.resource-row')[0].find_elements(By.TAG_NAME,'td')[2].text)
    click('删除选中')
    confirm()
    wait(lambda:len(c.elements('tbody tr.resource-row'))==20)
    check(admin('/shop/redeem?code='+prefix+'-page')['count']==20,'兑换码分页及删除末页最后一条自动回退')
    navigate('/admin/plans','套餐管理')
    temp=prefix+'-delete-plan'
    click('新建')
    edit({'name':temp,'price':1,'group_id':group_id})
    row_action(temp,'删除')
    cancel()
    delete_one(temp)
    with user_view('/shop','套餐商城'):
        check(not named('/shop/plan',temp) and all(temp not in e.text for e in c.elements('section.panel-block')),
              '管理员删除套餐后普通用户商城同步移除')
    navigate('/admin/users','用户管理')
    for index in range(21):
        admin('/user','PUT',{'username':prefix+f'-page-user-{index:02d}'})
    search('搜索用户名',prefix+'-page-user')
    click('下一页','.pagination')
    wait(lambda:len(c.elements('tbody tr.resource-row'))==1)
    expected=admin('/user?username='+prefix+'-page-user&page=2&size=20')['data']
    row(expected[0]['username'])
    check(True,'用户管理按用户名筛选后分页准确')
    delete_one(expected[0]['username'])
    wait(lambda:len(c.elements('tbody tr.resource-row'))==20)
    check(True,'用户管理删除末页记录后回到有效页')
    navigate('/admin/device_group','设备组管理')
    n=prefix+'-device-admin-edited'
    delete_one(n)
    check(not named('/devicegroup',n),'管理设备组确认删除并同步列表')


def section(heading):
    return 'main section.panel-block:nth-of-type(' + str(next(i for i, e in enumerate(c.elements('main section.panel-block'),1)
                                                      if e.find_element(By.TAG_NAME,'h2').text==heading)) + ')'


def config_form(heading, values, advanced=False, submit='保存'):
    scope=section(heading)
    if advanced:
        click('编辑 JSON',scope)
    for name,value in values.items():
        field(name,value,scope+' form')
    click(submit,scope+' form')
    confirm()


def kv(key):
    value=admin('/kv/'+key)['data']
    return value if key=='site_notice' else json.loads(value or '{}')


def settings():
    navigate('/admin/settings','系统设置')
    site=kv('site_info')
    announcement=kv('site_notice')
    invitation=kv('invite_config')
    payment=kv('payment_info')
    try:
        config_form('站点公告',{'value':prefix+' 公告'})
        with user_view('/','概览'):
            text(prefix+' 公告')
        check(kv('site_notice')==prefix+' 公告','后台公告保存后普通用户概览展示')
        navigate('/admin/settings','系统设置')
        config_form('站点与注册',{'title':prefix,'allow_register':False,'allow_single_tunnel':False})
        c.driver.switch_to.new_window('tab')
        try:
            navigate('/register')
            text('当前站点已关闭注册','main')
        finally:
            c.driver.close()
            c.driver.switch_to.window(c.driver.window_handles[0])
        check(not kv('site_info')['allow_register'],'管理员关闭注册后游客页面即时更新')
        config_form('站点与注册',{'allow_register':True,'register_policy':2,'register_captcha_policy':1})
        c.driver.switch_to.new_window('tab')
        try:
            navigate('/register')
            invite=wait(lambda:next(iter(c.elements('input[name=invite_code]')),None))
            check(invite.get_attribute('required') is not None,'强制邀请码后注册表单必填')
            click('获取验证码')
            wait(lambda:c.elements('img[alt=点选验证码]'))
            click('换一张图')
            wait(lambda:c.elements('img[alt=点选验证码]'))
            click('重新点选')
            check(True,'后台开启点选验证码后实际获取、刷新和清除选点')
        finally:
            c.driver.close()
            c.driver.switch_to.window(c.driver.window_handles[0])
        config_form('站点与注册',{'raw':json.dumps(site)},advanced=True)
        click('表单',section('站点与注册'))
        check(kv('site_info')==site,'系统设置支持 JSON 表单切换和保存')
        config_form('邀请返佣',{'enable':True,'rate':'12','cycle':True,'force_bind_telegram':False})
        with user_view('/afflog','邀请返佣'):
            text('12%')
        check(str(kv('invite_config')['commission_rate']) in ('.12','0.12'),'返佣配置保存并同步普通用户页')
        navigate('/admin/settings','系统设置')
        config_form('在线支付',{'min_deposit':'0.50'},submit='保存支付设置')
        with user_view('/shop','套餐商城'):
            click('充值')
            text('0.5','dialog[open]')
            cancel()
        check(float(kv('payment_info')['min_deposit'])==.5,'支付配置保存后用户侧最低充值更新')
    finally:
        for key,value in [('site_info',site),('site_notice',announcement),('invite_config',invitation),('payment_info',payment)]:
            admin('/kv/'+key,'PUT',{'value':value} if key=='site_notice' else value)


def push_settings():
    navigate('/admin/push_settings','推送设置')
    bot=kv('telegram-bot-config')
    offline=kv('device-offline-notify-config')
    n=prefix+'-device-admin-edited'
    device=named('/devicegroup',n)
    assert device and device_id
    name=prefix+'-notify-admin'
    account=match_user(name) or admin('/user','PUT',{'username':name})['data']
    admin(f'/user/{account["id"]}','POST',{'admin':True})
    admin(f'/user/{account["id"]}/reset_password','POST',{'new_password':cfg['password2']})
    test_admin=api('/auth/login','POST',{'username':name,'password':cfg['password2']},auth='')['data']
    chat=910000000+account['id']
    def deliveries():
        with urllib.request.urlopen(cfg['fixture_api']+'/fixture-events',timeout=5) as response:
            return [json.loads(line) for line in response if line.strip()]
    def messages():
        return [r['text'] for r in deliveries() if r.get('method') == 'sendMessage' and r.get('chat_id') == chat]
    def node_messages():
        return [text for text in messages() if n in text]
    def receive_mode(mode,checked=True):
        form=section('Telegram 通知范围')+' form'
        field('income',2,form)
        field('updown',mode,form)
        if mode:
            checkbox=wait(lambda:next(iter(c.elements(form+f' input[name=device][value="{device_id}"]')),None))
            if checkbox.is_selected()!=checked:
                checkbox.click()
        click('保存通知范围',form)
        confirm()
        saved=api('/user/notification/settings',auth=test_admin)['data']
        item=next(r for r in saved if r['msg_type']=='updown' and r['channel']==0)
        check(item['mode']==mode and item['list']==(str(device_id) if mode and checked else ''),f'推送范围模式 {mode} 与设备选择保存')
        if mode:
            c.driver.refresh()
            checkbox=wait(lambda:next(iter(c.elements(form+f' input[name=device][value="{device_id}"]')),None))
            check(checkbox.is_selected()==checked,f'刷新后设备勾选保留于模式 {mode}')
    def online():
        return any(item['id']==device_id and item['online'] for item in api('/system/node/status',auth=test_admin)['data'])
    def start_node():
        with open(c.ARTIFACTS+'/admin-probe.log','w') as output:
            return subprocess.Popen(['/opt/hyperrelay/reinit-20261111-d2c79c42/node','-u',c.ROOT,'-t',device['token'],
                                     '-state-dir',c.ARTIFACTS+'/admin-test-node-'+str(device_id)],stdout=output,stderr=output,
                                    env=dict(os.environ,SSL_CERT_FILE='/opt/hyperrelay/security-p0/tls.crt'))
    node=None
    try:
        config_form('Telegram Bot',{'enable':True,'token':cfg['bot_token'],'webhook_secret':cfg['bot_secret'],
            'webhook_url':c.ROOT+'/api/v1/guest/telegram/webhook','api_base_url':cfg['fixture_api']})
        check(kv('telegram-bot-config')==bot and any(r['method']=='setWebhook' for r in deliveries()),
              '管理员保存 Bot 配置并由 Master 注册受控 Webhook')
        groups={**offline.get('groups',{}),str(device_id):{'enable_offline_node_time':True,'offline_node_time':12}}
        config_form('节点离线通知',{'config':json.dumps({**offline,'groups':groups})},advanced=True)
        check(kv('device-offline-notify-config')['groups'][str(device_id)]['offline_node_time']==12,'节点离线阈值实际保存')
        move_session(test_admin,'/userinfo','个人资料')
        if api('/user/info',auth=test_admin)['data']['telegram_id']:
            click('解绑 Telegram')
            confirm()
        click('绑定 Telegram')
        confirm()
        command=wait(lambda:next(iter(c.elements('input[readonly]')),None)).get_attribute('value')
        assert command.startswith('/bind ')
        request=urllib.request.Request(c.ROOT+'/api/v1/guest/telegram/webhook',method='POST',
            headers={'Content-Type':'application/json','X-Telegram-Bot-Api-Secret-Token':cfg['bot_secret']},
            data=json.dumps({'message':{'from':{'id':chat,'is_bot':False},'chat':{'id':chat,'type':'private'},'text':command}}).encode())
        with urllib.request.urlopen(request,context=c.SSL,timeout=10) as response:
            assert json.load(response)['ok']
        wait(lambda:any('关联成功' in text for text in messages()),20)
        check(api('/user/info',auth=test_admin)['data']['telegram_id']==chat,'受控 Webhook 绑定并收到关联确认')
        navigate('/admin/push_settings','推送设置')
        receive_mode(1)
        node=start_node()
        wait(online,25)
        navigate('/nodes','节点探针')
        text('实时更新已连接')
        row(n)
        check(True,'管理设备组的真实节点在探针上线')
        assert not any((button.text.strip() or button.get_attribute('aria-label')) == '权重' for button in row(n).find_elements(By.TAG_NAME, 'button'))
        row_action(n,'断开')
        cancel()
        check(online(),'管理端取消断开节点保持在线')
        assert not any(link.get_attribute('aria-label') == '终端' or link.text.strip() == '终端' for link in row(n).find_elements(By.TAG_NAME, 'a'))
        blocked = api(f'/system/node/terminal/node-{device_id}', 'POST', auth=test_admin, success=False)
        check(blocked['code'] != 0, '未开启远程终端的在线节点无入口且接口拒绝建立会话')
        navigate('/admin/device_group','设备组管理')
        row_action(n,'更多设备组操作')
        click('下发状态','dialog[open]')
        confirm()
        check(bool(wait(lambda:c.elements('.result-text'))),'管理设备组真实在线下发状态')
        node.terminate()
        node.wait(timeout=10)
        wait(lambda:any('离线' in msg for msg in node_messages()),28)
        check(True,'白名单设备离线后 Master 实际投递')
        node=start_node()
        wait(online,25)
        wait(lambda:any('恢复在线' in msg for msg in node_messages()),28)
        check(True,'白名单设备恢复后 Master 实际投递')
        navigate('/admin/push_settings','推送设置')
        receive_mode(2)
        previous=len(node_messages())
        node.terminate()
        node.wait(timeout=10)
        wait(lambda:not online(),28)
        time.sleep(5)
        check(len(node_messages())==previous,'黑名单设备离线时受控 Bot 未收到推送')
        receive_mode(0)
        # Trigger a real settlement on the dedicated test gateway with no external provider.
        with user_view('/shop','套餐商城'):
            click('充值')
            edit({'amount':'1.49','gateway_name':cfg['gateway']},'确认')
        order=next(r for r in user('/user/shop/order?status=OrderStatus_Open')['data'] if r['amount']=='1.49')
        navigate('/admin/orders','订单管理')
        search('搜索订单号',order['order_no'])
        row_action(order['order_no'],'确认收款')
        confirm()
        wait(lambda:any('1.49' in text for text in messages()),20)
        check(True,'收款订阅实际收到受控支付事件')
        move_session(test_admin,'/userinfo','个人资料')
        click('解绑 Telegram')
        confirm()
        check(not api('/user/info',auth=test_admin)['data']['telegram_id'],'Telegram 解绑后数据库解除关联')
    finally:
        if node and node.poll() is None:
            node.terminate()
            node.wait(timeout=10)
        move_session(cfg['admin'],'/admin/push_settings','推送设置')
        admin('/kv/device-offline-notify-config','PUT',offline)
        admin('/kv/telegram-bot-config','PUT',bot)


def captcha_registration():
    original=kv('site_info')
    navigate('/admin/settings','系统设置')
    config_form('站点与注册',{'allow_register':True,'register_policy':2,'register_captcha_policy':1})
    image_path=Path(c.ARTIFACTS)/'captcha-challenge.png'
    solution_path=Path(c.ARTIFACTS)/'captcha-points.json'
    if solution_path.exists():
        solution_path.unlink()
    c.driver.switch_to.new_window('tab')
    try:
        navigate('/register')
        name=prefix+'-captcha'
        invite=user('/user/info')['data']['invite_code']
        for key,value in [('username',name),('password',cfg['password2']),('confirmation',cfg['password2']),('invite_code',invite)]:
            field(key,value,'.login-form')
        click('获取验证码')
        wait(lambda:c.elements('.captcha-image img'))
        image=c.driver.find_element(By.CSS_SELECTOR,'.captcha-image img')
        ActionChains(c.driver).move_to_element(image).click().perform()
        wait(lambda:c.elements('.captcha-image span'))
        click('重新点选')
        check(not c.elements('.captcha-image span'),'注册点选验证码清除已选的坐标')
        ActionChains(c.driver).move_to_element(image).click().perform()
        click('注册','.login-form')
        text('人机验证','[role="alert"]')
        check(not match_user(name),'错误验证码提交后没有创建用户')
        click('获取验证码')
        wait(lambda:c.elements('.captcha-image img'))
        widget=c.driver.find_element(By.CSS_SELECTOR,'.captcha-field')
        image=c.driver.find_element(By.CSS_SELECTOR,'.captcha-image img')
        c.driver.execute_script("arguments[0].scrollIntoView({block:'center',inline:'center'})",widget)
        wait(lambda:c.driver.execute_script('const r=arguments[0].getBoundingClientRect(); return r.top>=0 && r.bottom<=innerHeight;',image))
        prompt=c.driver.find_element(By.CSS_SELECTOR,'.captcha-prompt')
        for displayed,label in [(prompt,'captcha-prompt.png'),(image,'captcha-target.png')]:
            encoded=displayed.get_attribute('src').split(',',1)[1]
            image_path.with_name(label).write_bytes(base64.b64decode(encoded))
        bounds=c.driver.execute_script('const a=arguments[0].getBoundingClientRect(), b=arguments[1].getBoundingClientRect(); return [b.x-a.x,b.y-a.y,b.width,b.height]',widget,image)
        print('CAPTCHA_READY '+json.dumps(bounds),flush=True)
        wait(solution_path.exists,150)
        for x,y in json.loads(solution_path.read_text()):
            ActionChains(c.driver).move_to_element_with_offset(image,round(x-bounds[2]/2),round(y-bounds[3]/2)).click().perform()
        click('注册','.login-form')
        outcome=wait(lambda:next((e.text for e in c.elements('h1') if e.text=='概览'),None)
                     or next((e.text for e in c.elements('.login-form [role="alert"]') if e.text),None))
        if outcome!='概览':
            raise AssertionError('随机验证码注册返回 '+outcome)
        account=match_user(name)
        check(account['inviter']==user('/user/info')['data']['id'],'通过点选验证码和必填邀请码后真实注册与邀约归属生效')
    finally:
        c.driver.close()
        c.driver.switch_to.window(c.driver.window_handles[0])
        admin('/kv/site_info','PUT',original)


def node_probe_controls():
    title=prefix+'-probe-kick'
    device=admin('/devicegroup','PUT',{'name':title,'type':'DeviceGroupType_OutboundBySite'})['data']
    node_id=device['id']
    node_binary = cfg.get('node_path', '/opt/hyperrelay/reinit-20261111-d2c79c42/node')
    with open(c.ARTIFACTS+'/node-controls.log','w') as output:
        process=subprocess.Popen([node_binary,'-u',c.ROOT,'-t',device['token'],
                                  '-state-dir',c.ARTIFACTS+'/node-controls-'+str(node_id)],stdout=output,stderr=output,
                                  env=dict(os.environ,SSL_CERT_FILE='/opt/hyperrelay/security-p0/tls.crt'))
    def status():
        return next((item for item in api('/system/node/status')['data'] if item['id']==node_id),{})
    try:
        wait(lambda:status().get('online'),25)
        navigate('/nodes','节点探针')
        row_action(title,'权重')
        edit({'value':6},'确认')
        check(status()['servers'][0]['weight']==6,'节点权重修改真实同步到 Master 遥测')
        row_action(title,'断开')
        confirm()
        remaining=named('/devicegroup',title)
        check(remaining is None or remaining['hide_status']==1,'实际断开后 Master 更新节点状态')
        click('清理离线节点')
        cancel()
        check(True,'清理离线节点按钮显示确认及取消')
        shared=admin('/devicegroup')['data']
        online={item['id'] for item in api('/system/node/status')['data'] if item['online']}
        other_offline=[item for item in shared if not item['name'].startswith(prefix+'-') and not item['hide_status'] and item['id'] not in online]
        if other_offline:
            print(f'SKIP 全局清理离线设备会影响 {len(other_offline)} 个已有设备组',flush=True)
        else:
            click('清理离线节点')
            confirm()
            check(True,'安全候选范围执行节点清理')
    finally:
        if process.poll() is None:
            process.terminate()
            process.wait(timeout=10)
        admin('/devicegroup','DELETE',{'ids':[node_id]})


def main():
    global user_token,group_id,plan_id,device_id
    assert os.uname().sysname=='Linux'
    options=webdriver.ChromeOptions()
    for value in ('--headless=new','--no-sandbox','--disable-dev-shm-usage','--ignore-certificate-errors','--window-size=1400,960'):
        options.add_argument(value)
    c.driver=webdriver.Chrome(options=options)
    try:
        current=cfg['next_password'] if cfg.get('password_changed') else cfg['password']
        user_token=api('/auth/login','POST',{'username':prefix,'password':current},auth='')['data']
        navigate('/login')
        field('username',cfg['admin_name'],'.login-form')
        field('password',cfg['admin_password'],'.login-form')
        click('登录','.login-form')
        text('概览','h1')
        cfg['admin']=c.driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
        c.token=cfg['admin']
        if value:=named('/usergroup',prefix+'-group-edited'): group_id=value['id']
        if value:=named('/shop/plan',prefix+'-admin-plan'): plan_id=value['id']
        if value:=named('/devicegroup',prefix+'-device-admin-edited'): device_id=value['id']
        phases=[('管理概览',dashboard),('用户组',groups),('用户管理',users),('设备组管理',devices),('套餐管理',plans),
                ('订单管理',orders),('返佣记录',affiliates),('兑换码管理',redeems),('系统设置',settings),
                ('推送设置',push_settings),('补充分页与删除',remaining_list_controls),('验证码注册',captcha_registration),
                ('节点探针控制',node_probe_controls)]
        selected=[int(i) for i in sys.argv[1].split(',')] if len(sys.argv)>1 else (*range(11),12)
        for index in selected:
            c.run(*phases[index])
    finally:
        if c.token:
            api('/auth/logout','POST',auth=c.token,success=False)
        c.driver.quit()
        c.save()
    failed=sum(r['status']=='FAIL' for r in c.results)
    print(json.dumps({'passed':len(c.results)-failed,'failed':failed}),flush=True)
    raise SystemExit(bool(failed))


if __name__=='__main__':
    main()
