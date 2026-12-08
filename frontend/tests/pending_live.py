"""Linux acceptance for imports, personal Telegram notifications and offline cleanup."""
import contextlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import urllib.parse
import urllib.request

import client_live as c
from selenium import webdriver
from selenium.webdriver.common.by import By

cfg = c.cfg
driver = None
admin_token = ''
owner_token = ''
other_token = ''
owner_id = 0
plan_id = 0
run_suffix = secrets.token_hex(3)


def admin(path, method='GET', data=None):
    return c.api('/admin' + path, method, data, admin_token)


def user(path, method='GET', data=None, token=None):
    return c.api('/user' + path, method, data, token or owner_token)


def login(username, password):
    return c.api('/auth/login', 'POST', {'username': username, 'password': password}, auth='')['data']


def show(token, route, title):
    driver.execute_script("sessionStorage.setItem('hyperrelay.console.session', arguments[0])", token)
    driver.get(c.ROOT + '/console/#' + route)
    driver.refresh()
    c.text(title, 'h1')


def configure():
    global admin_token, owner_token, other_token, owner_id, plan_id
    admin_token = login(cfg['admin'], cfg['password'])
    site = json.loads(admin('/kv/site_info')['data'])
    admin('/kv/site_info','PUT',{**site, 'allow_register': True, 'allow_single_tunnel': True})
    admin('/kv/payment_info','PUT',{'min_deposit':.01,'gateways':[
        {'name':'fixture-pay','url':cfg['fixture_api'],'secret':cfg['merchant_secret'],'pid':'105','fee_ratio':0,
         'type':'epay','enable':True,'callback_host':c.ROOT},
    ]})
    admin('/kv/telegram-bot-config','PUT',{
        'enable':True,'token':cfg['bot_token'],'api_base_url':cfg['fixture_api'],
        'webhook_url':c.ROOT+'/api/v1/guest/telegram/webhook','webhook_secret':cfg['bot_secret'],
    })
    plan_id=admin('/shop/plan','PUT',{'name':'pending-plan-'+run_suffix,'type':'PlanType_Month','price':'1.25','multiple':1,
                                   'group_id':1,'traffic':1073741824,'max_rules':12})['data']['id']
    tokens=[]
    for name in ('pending-buyer','pending-observer'):
        name += '-' + run_suffix
        account=admin('/user','PUT',{'username':name})['data']
        admin(f'/user/{account["id"]}/reset_password','POST',{'new_password':cfg['buyer_password']})
        tokens.append(login(name,cfg['buyer_password']))
    owner_token,other_token=tokens
    owner_id=user('/info')['data']['id']
    driver.get(c.ROOT+'/console/')


def import_codes():
    show(admin_token,'/admin/redeem','兑换码管理')
    codes=[f'pending-{run_suffix}-{index:02d}' for index in range(21)]
    c.click('导入兑换码')
    c.field('plan_id',plan_id)
    c.field('discount_ratio','0')
    c.field('count',1)
    serialized='\n'.join(codes)
    value=c.field('codes',serialized).get_attribute('value')
    c.check(value==serialized,'兑换码文本框一次保留全部 21 行')
    c.confirm()
    c.text('成功导入 21 条兑换码','[role="status"]')
    reply=admin(f'/shop/redeem?code=pending-{run_suffix}-&size=50')
    c.check(reply['count']==21 and {row['code'] for row in reply['data']}==set(codes),
            '一次提交 21 个兑换码，全部落库')
    c.field('code',f'pending-{run_suffix}-','main')
    c.click('搜索','main')
    c.wait(lambda:len(c.elements('tbody tr.resource-row'))==20)
    c.click('下一页','.pagination')
    c.wait(lambda:len(c.elements('tbody tr.resource-row'))==1)
    c.check(True,'兑换码单批导入后第二页展示第 21 条')
    show(owner_token,'/shop','套餐商城')
    c.click('卡密兑换')
    c.field('code',codes[-1])
    c.confirm()
    c.click('确认兑换')
    c.confirm()
    c.check(user('/info')['data']['plan_id']==plan_id,'单次导入的最后一条兑换码可实际兑换')


def deliveries():
    with urllib.request.urlopen(cfg['fixture_api']+'/fixture-events',timeout=5) as response:
        return [event for line in response if line.strip()
                if 'chat_id' in (event := json.loads(line)) and 'text' in event]


def bind(token, chat):
    show(token,'/userinfo','个人资料')
    c.click('绑定 Telegram')
    c.confirm()
    command=c.wait(lambda:next(iter(c.elements('input[readonly]')),None)).get_attribute('value')
    assert command.startswith('/bind ')
    payload={'message':{'from':{'id':chat,'is_bot':False},'chat':{'id':chat,'type':'private'},'text':command}}
    webhook=urllib.request.Request(c.ROOT+'/api/v1/guest/telegram/webhook',method='POST',data=json.dumps(payload).encode(),
        headers={'Content-Type':'application/json','X-Telegram-Bot-Api-Secret-Token':cfg['bot_secret']})
    with urllib.request.urlopen(webhook,context=c.SSL,timeout=10) as response:
        assert json.load(response)['ok']
    c.wait(lambda:any(item['chat_id']==chat and '关联成功' in item['text'] for item in deliveries()))
    c.check(user('/info',token=token)['data']['telegram_id']==chat,'普通用户绑定受控 Bot '+str(chat))


def preference(kind, mode=1, groups=''):
    c.click('编辑通知')
    c.field('msg_type',kind)
    c.field('mode',mode)
    if groups:
        c.field('list',groups)
    c.confirm('保存')


def own_event(chat, other, phrase):
    c.wait(lambda:any(item['chat_id']==chat and phrase in item['text'] for item in deliveries()),24)
    selected=[item['chat_id'] for item in deliveries() if phrase in item['text']]
    c.check(selected==[chat] and other not in selected,'仅本人收到且去重 '+phrase)


def group_status(group_id):
    return next((row for row in c.api('/system/node/status',auth=admin_token)['data'] if row['id']==group_id),{})


@contextlib.contextmanager
def node(group, outbound=False):
    path=cfg.get('node_path','/opt/hyperrelay/reinit-20261111-d2c79c42/node')
    args=[path,'-u',c.ROOT,'-t',group['token'],'-state-dir',c.ARTIFACTS+'/node-'+str(group['id'])]
    if outbound:
        args+=['-o','-ws-port','28993']
    with open(Path(c.ARTIFACTS)/('node-'+str(group['id'])+'.log'),'w') as output:
        process=subprocess.Popen(args,stdout=output,stderr=output,env=dict(os.environ,SSL_CERT_FILE='/opt/hyperrelay/security-p0/tls.crt'))
    try:
        c.wait(lambda:group_status(group['id']).get('online'),30)
        yield
    finally:
        process.terminate()
        process.wait(timeout=10)


def personal_notices():
    buyer = 100000000 + int(run_suffix, 16) * 2
    observer = buyer + 1
    for token, chat in ((owner_token,buyer),(other_token,observer)):
        bind(token,chat)
        for kind in ('order_paid','balance','device_offline'):
            preference(kind)
    show(owner_token,'/shop','套餐商城')
    c.click('充值')
    c.field('amount',2.17)
    c.field('gateway_name','fixture-pay')
    c.confirm()
    c.text('打开付款页面')
    order=user('/shop/order?status=OrderStatus_Open')['data'][0]
    admin(f'/shop/order/{order["id"]}/manual_callback','POST')
    admin(f'/shop/order/{order["id"]}/manual_callback','POST')
    own_event(buyer,observer,order['order_no'])
    c.check(user('/info')['data']['balance']=='2.17','普通用户受控充值重复确认只入账一次')
    show(owner_token,'/userinfo','个人资料')
    c.click('续费')
    c.confirm()
    own_event(buyer,observer,'套餐续费: pending-plan-'+run_suffix)
    c.check(user('/info')['data']['balance']=='0.92','续费通知与钱包扣款一致')
    show(owner_token,'/device_group','设备组与单端隧道')
    c.click('新建单端隧道')
    name = 'pending-personal-tunnel-' + run_suffix
    c.field('name', name)
    c.field('config','{"protocol":"quic"}')
    c.confirm()
    tunnel=next(item for item in user('/devicegroup')['data'] if item['name']==name)
    admin('/kv/device-offline-notify-config','PUT',{'groups':{str(tunnel['id']):{
        'enable_offline_node_time':True,'offline_node_time':12,
    }}})
    with node(tunnel,outbound=True):
        c.check(True,'普通用户单端隧道实际在线')
    own_event(buyer,observer,f'设备组 {name} (#{tunnel["id"]}) 离线')
    with node(tunnel,outbound=True):
        own_event(buyer,observer,f'设备组 {name} (#{tunnel["id"]}) 恢复在线')


def offline_cleanup():
    groups={}
    for name in ('pending-online','pending-offline-site'):
        groups[name]=admin('/devicegroup','PUT',{'name':name,'type':'DeviceGroupType_Inbound',
                                               'port_range':'19400-19402','config':{'direct_policy':1}})['data']
    site_group=groups['pending-offline-site']['id']
    user('/forward','PUT',{'name':'pending-retained-rule','device_group_in':site_group,'listen_port':19400,
                          'dest':['192.168.0.107:27091'],'paused':True})
    show(owner_token,'/device_group','设备组与单端隧道')
    c.click('新建单端隧道')
    c.field('name','pending-unreferenced')
    c.confirm()
    with node(groups['pending-online']):
        show(admin_token,'/nodes','节点探针')
        c.click('清理离线节点')
        c.confirm()
        c.text('已清理所有离线节点','[role="status"]')
        records={row['name']:row for row in admin('/devicegroup')['data']}
        c.check('pending-unreferenced' not in records,'全局清理确实移除无引用的离线用户设备')
        c.check(group_status(groups['pending-online']['id']).get('online') and records['pending-online']['hide_status']==0,
                '全局离线清理保留在线设备')
        offline=records['pending-offline-site']
        rules=user('/forward')['data']
        c.check(offline['hide_status']==1 and any(rule['device_group_in']==site_group for rule in rules),
                '全局清理隐藏已被规则引用的离线设备并保留规则')


def batch_rules():
    entry=admin('/devicegroup','PUT',{'name':'pending-batch-entry','type':'DeviceGroupType_Inbound',
                                       'port_range':'19410-19417','config':{'direct_policy':1}})['data']
    exit_group=admin('/devicegroup','PUT',{'name':'pending-batch-exit','type':'DeviceGroupType_OutboundBySite'})['data']
    show(owner_token,'/forward_rules','转发规则')
    c.click('批量导入')
    c.field('device_group_in',entry['id'])
    c.field('device_group_out',exit_group['id'])
    c.field('content','pending-batch-rule,192.168.0.107:27091')
    c.confirm()
    c.row('pending-batch-rule')
    rule=next(item for item in user('/forward')['data'] if item['name']=='pending-batch-rule')
    c.check(rule['device_group_in']==entry['id'] and rule['device_group_out']==exit_group['id'],'合法组合可批量导入并落库')
    c.click('按端口更新')
    c.field('device_group_in',entry['id'])
    c.field('content',json.dumps({'listen_port':rule['listen_port'],'name':'pending-batch-updated'}))
    c.confirm()
    c.row('pending-batch-updated').find_element(By.CSS_SELECTOR,'input[type=checkbox]').click()
    c.click('更换设备组')
    c.field('device_group_out',0)
    c.confirm()
    changed=next(item for item in user('/forward')['data'] if item['id']==rule['id'])
    c.check(changed['name']=='pending-batch-updated' and changed['device_group_out']==0,
            '按端口更新和批量更换合法出口后刷新一致')


def main():
    global driver, admin_token, owner_token
    assert c.isolated_fixture() or (os.uname().sysname=='Linux' and urllib.parse.urlsplit(c.ROOT).port==18798)
    options=webdriver.ChromeOptions()
    for value in ('--headless=new','--no-sandbox','--disable-dev-shm-usage','--ignore-certificate-errors','--window-size=1400,960'):
        options.add_argument(value)
    driver=c.driver=webdriver.Chrome(options=options)
    try:
        if sys.argv[1:]==['batch']:
            admin_token=login(cfg['admin'],cfg['password'])
            owner_token=login('pending-buyer',cfg['buyer_password'])
            driver.get(c.ROOT+'/console/')
            phases=[('批量规则业务',batch_rules)]
        else:
            configure()
            phases=[('兑换码一次导入',import_codes),('普通用户 Telegram 通知',personal_notices),('全局清理离线节点',offline_cleanup),
                    ('批量规则业务',batch_rules)]
            if sys.argv[1:] == ['notices']:
                import_codes()
                phases = [phases[1]]
        for name, phase in phases:
            c.run(name,phase)
    finally:
        driver.quit()
        c.save()
    failures=sum(item['status']=='FAIL' for item in c.results)
    print(json.dumps({'passed':len(c.results)-failures,'failed':failures}),flush=True)
    raise SystemExit(bool(failures))


if __name__=='__main__':
    main()
