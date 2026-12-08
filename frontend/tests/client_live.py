"""Ordinary-user acceptance against the existing Linux test deployment."""
import hashlib
import json
import os
import secrets
import socket
import ssl
import subprocess
import sys
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request

from selenium import webdriver
from selenium.webdriver.common.by import By
from selenium.webdriver.common.keys import Keys
from selenium.webdriver.support.ui import Select, WebDriverWait
from selenium.common.exceptions import NoSuchElementException, StaleElementReferenceException

ARTIFACTS = os.environ.get("HYPERRELAY_CLIENT_TEST_DIR", "/opt/hyperrelay/client-acceptance-20261125")
with open(ARTIFACTS + "/config.json") as source:
    cfg = json.load(source)
ROOT = cfg["root"]
PREFIX = cfg["prefix"]
SSL = ssl.create_default_context(cafile="/opt/hyperrelay/security-p0/tls.crt")
results = []
driver = None
token = ""
uid = 0
rule_id = 0
rule_port = 0


def isolated_fixture():
    endpoint = urllib.parse.urlsplit(ROOT)
    return (sys.platform == 'linux' and __debug__ and cfg.get('isolated') is True and
            endpoint.scheme in ('http', 'https') and endpoint.port not in (None, 18888))


def api(path, method="GET", data=None, auth=None, success=True):
    request = urllib.request.Request(
        ROOT + "/api/v1" + path,
        data=json.dumps(data).encode() if data is not None else None,
        headers={"Content-Type": "application/json", "Authorization": auth or token},
        method=method,
    )
    try:
        response = urllib.request.urlopen(request, context=SSL, timeout=15)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        value = json.load(response)
    if success:
        assert value.get("code") == 0, path.partition('?')[0] + " " + value.get("msg", "")
    return value


def admin(path, method="GET", data=None):
    return api("/admin" + path, method, data, cfg["admin"])


def check(condition, label):
    assert condition, label
    results.append({"status": "PASS", "check": label})
    print("PASS " + label, flush=True)
    save()


def save():
    result_path = os.environ.get('HYPERRELAY_CLIENT_TEST_RESULT', ARTIFACTS + '/results.json')
    with open(result_path, "w") as output:
        json.dump(results, output, ensure_ascii=False, indent=2)


def wait(predicate, timeout=15):
    return WebDriverWait(driver, timeout, ignored_exceptions=(StaleElementReferenceException,)).until(lambda _: predicate())


def elements(selector):
    return [element for element in driver.find_elements(By.CSS_SELECTOR, selector) if element.is_displayed()]


def click(label, scope="body"):
    def find():
        for element in elements(scope + " button"):
            if element.is_enabled() and (element.text.strip() == label or element.get_attribute("aria-label") == label):
                return element
    button = wait(find)
    driver.execute_script("arguments[0].scrollIntoView({block:'center'})", button)
    button.click()


def field(name, value, scope="dialog[open]"):
    element = wait(lambda: next(iter(elements(scope + ' [name="' + name + '"]')), None))
    if element.tag_name == "select":
        Select(element).select_by_value(str(value))
    elif element.get_attribute("type") == "checkbox":
        if element.is_selected() != bool(value):
            element.click()
    else:
        element.send_keys(Keys.CONTROL, "a")
        element.send_keys(str(value) if str(value) else Keys.BACKSPACE)
    return element


def select(selector, value):
    def choose():
        Select(next(iter(elements(selector)))).select_by_value(str(value))
        return True
    wait(choose)


def text(value, selector="main"):
    return wait(lambda: any(value in element.text for element in elements(selector)))


def navigate(route, heading=None):
    driver.get(ROOT + "/console/#" + route)
    if heading:
        text(heading, "h1")
    wait(lambda: not elements('[role="status"]') or all("加载" not in e.text for e in elements('[role="status"]')))


def confirm(label="确认", timeout=15):
    click(label, "dialog[open]")
    def outcome():
        alerts = elements('dialog[open] [role="alert"]')
        if alerts and alerts[0].text:
            raise AssertionError(alerts[0].text)
        return not elements("dialog[open]")
    wait(outcome, timeout=timeout)


def row(name):
    return wait(lambda: next((r for r in elements("tbody tr") if name in r.text), None))


def row_action(name, label):
    element = row(name)
    button = next(b for b in element.find_elements(By.CSS_SELECTOR, "button")
                  if b.text.strip() == label or b.get_attribute("aria-label") == label)
    driver.execute_script("arguments[0].scrollIntoView({block:'center'})", button)
    button.click()


def reload_page(heading):
    driver.refresh()
    text(heading, "h1")
    time.sleep(.3)


def run(name, action):
    try:
        action()
    except Exception as error:
        frames = traceback.extract_tb(error.__traceback__)
        frame = next((entry for entry in reversed(frames) if entry.name == action.__name__), frames[-1])
        detail = f"{type(error).__name__} at {frame.name}:{frame.lineno} " + str(error).split("Stacktrace:")[0][:400]
        results.append({"status": "FAIL", "check": name, "detail": detail})
        print("FAIL " + name + " " + detail, flush=True)
        save()
        try:
            driver.execute_script("""
                for (const e of document.querySelectorAll('dialog,pre,code,input[type=password],input[readonly]'))
                    e.style.visibility='hidden';
            """)
            driver.save_screenshot(ARTIFACTS + "/failure-" + str(len(results)) + ".png")
            driver.refresh()
        except Exception:
            pass


def registration():
    global token, uid
    navigate("/login")
    click("登录", ".login-form")
    check(driver.find_element(By.NAME, "username").get_attribute("validationMessage") != "", "登录空表单必填校验")
    click("显示密码")
    check(driver.find_element(By.NAME, "password").get_attribute("type") == "text", "登录密码显示")
    click("隐藏密码")
    field("username", PREFIX, ".login-form")
    field("password", "wrong-credentials", ".login-form")
    click("登录", ".login-form")
    text("密码", '[role="alert"]')
    check(not driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')"), "错误登录未创建浏览器会话")
    navigate("/register")
    field("username", PREFIX, ".login-form")
    field("password", cfg["password"], ".login-form")
    field("confirmation", "different", ".login-form")
    click("注册", ".login-form")
    text("两次输入", '[role="alert"]')
    check(True, "注册两次密码不一致提示")
    field("confirmation", cfg["password"], ".login-form")
    click("注册", ".login-form")
    text("概览", "h1")
    token = driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
    account = api("/user/info")["data"]
    uid = account["id"]
    cfg["uid"] = uid
    with open(ARTIFACTS + "/config.json", "w") as output:
        json.dump(cfg, output)
    check(account["username"] == PREFIX and not account["admin"], "真实浏览器注册普通用户并登录")
    check(not any("/admin/" in a.get_attribute("href") for a in elements("nav a")), "普通用户导航未展示管理员入口")
    navigate("/admin/users", "访问受限")
    check(api("/admin/user", success=False)["code"] == 403, "前后端管理员权限拦截")
    navigate("/", "概览")
    check(api("/user/statistic")["data"]["rule_count"] == 0, "概览规则计数与后端一致")
    theme = driver.find_element(By.TAG_NAME, "html").get_attribute("data-theme")
    click("切换浅色主题" if theme == "dark" else "切换深色主题")
    chosen = driver.find_element(By.TAG_NAME, "html").get_attribute("data-theme")
    reload_page("概览")
    check(chosen != theme and driver.find_element(By.TAG_NAME, "html").get_attribute("data-theme") == chosen, "主题切换及刷新记忆")


def profile():
    navigate("/userinfo", "个人资料")
    text(PREFIX)
    click("修改密码")
    field("old_password", "incorrect")
    field("new_password", cfg["next_password"])
    field("confirmation", cfg["next_password"])
    click("确认", "dialog[open]")
    text("原密码", 'dialog[open] [role="alert"]')
    check(True, "修改密码拒绝错误旧密码")
    click("取消", "dialog[open]")
    click("修改邀请码")
    field("invite_code", "x")
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "邀请码长度校验")
    field("invite_code", PREFIX.replace("-", "") + "invite")
    confirm()
    cfg["invite"] = api("/user/info")["data"]["invite_code"]
    reload_page("个人资料")
    text(cfg["invite"])
    check(True, "修改邀请码保存刷新生效")
    click("开启自动续费")
    click("取消", "dialog[open]")
    check(not api("/user/info")["data"]["auto_renew"], "自动续费取消不生效")
    click("开启自动续费")
    confirm()
    check(api("/user/info")["data"]["auto_renew"], "自动续费开启保存")
    click("关闭自动续费")
    confirm()
    check(not api("/user/info")["data"]["auto_renew"], "自动续费关闭保存")
    click("绑定 Telegram")
    confirm()
    text("绑定指令已复制", '[role="status"]')
    verify_binding_clipboard()
    for event in ["order_paid", "balance", "device_offline"]:
        click("编辑通知")
        field("msg_type", event)
        field("mode", "1")
        confirm("保存")
        check(any(r["msg_type"] == event and r["mode"] == 1 for r in api("/user/notification/settings")["data"]),
              "通知保存 " + event)
    reload_page("个人资料")
    check(len(api("/user/notification/settings")["data"]) == 3, "三类通知刷新持久化")


def shop():
    navigate("/shop", "套餐商城")
    initial_balance = float(api("/user/info")["data"]["balance"])
    section = wait(lambda: next((e for e in elements("section.panel-block") if PREFIX + "-plan" in e.text), None))
    section.find_element(By.TAG_NAME, "button").click()
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(float(api("/user/info")["data"]["balance"]) == initial_balance, "余额不足购买拒绝且余额不变")
    click("取消", "dialog[open]")
    admin("/shop/order/accounting", "POST", {"uid": uid, "amount": "50.00", "message": PREFIX})
    section.find_element(By.TAG_NAME, "button").click()
    click("取消", "dialog[open]")
    check(api("/user/info")["data"]["plan_id"] == 0, "套餐购买取消未产生权益")
    section.find_element(By.TAG_NAME, "button").click()
    confirm()
    current = api("/user/info")["data"]
    check(current["plan_id"] == cfg["plan"] and float(current["balance"]) == round(initial_balance + 48.75, 2)
          and current["traffic_enable"] == 3*1024**3,
          "浏览器购买套餐扣费与权益一致")
    navigate("/userinfo", "个人资料")
    before = api("/user/info")["data"]
    click("续费")
    click("取消", "dialog[open]")
    check(api("/user/info")["data"]["expire"] == before["expire"], "续费取消不延长时间")
    click("续费")
    confirm()
    after = api("/user/info")["data"]
    check(after["expire"] > before["expire"] and float(after["balance"]) == round(initial_balance + 47.5, 2), "续费扣费延长有效期")
    navigate("/shop", "套餐商城")
    click("卡密兑换")
    field("code", "invalid-" + PREFIX)
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "无效兑换码拒绝")
    field("code", cfg["redeem"])
    confirm()
    text("实付金额")
    click("确认兑换")
    confirm()
    check(api("/user/shop/redeem?code=" + cfg["redeem"], success=False)["code"] != 0, "兑换码真实消费一次")
    click("充值")
    field("amount", "-1")
    field("gateway_name", cfg["gateway"])
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "充值负数拒绝")
    field("amount", "2.50")
    confirm()
    text("打开付款页面", "main")
    check(True, "余额充值生成付款链接")
    navigate("/orders", "我的订单")
    select('[aria-label="订单状态"]', "OrderStatus_Open")
    wait(lambda: elements("tbody tr.resource-row"))
    check(all("待支付" in r.text for r in elements("tbody tr.resource-row")), "订单待支付筛选")
    click("继续支付", "tbody")
    confirm()
    text("打开付款页面", "main")
    click("取消订单", "tbody")
    click("取消", "dialog[open]")
    check(len(api('/user/shop/order?filter=' + urllib.parse.quote(json.dumps({"status":["OrderStatus_Open"]})))["data"]) == 1,
          "取消订单确认框取消不关闭订单")
    click("取消订单", "tbody")
    confirm()
    select('[aria-label="订单状态"]', "OrderStatus_Closed")
    wait(lambda: elements("tbody tr.resource-row"))
    check(all("已关闭" in r.text for r in elements("tbody tr.resource-row")), "取消订单保存与状态筛选")
    select('[aria-label="订单状态"]', "")
    click("刷新列表")
    wait(lambda: len(elements("tbody tr.resource-row")) >= 4)
    check(True, "订单刷新与购买续费记录显示")


def verify_binding_clipboard():
    command = driver.find_element(By.CSS_SELECTOR, 'input[readonly]').get_attribute('value')
    clipboard = driver.execute_async_script("const done=arguments[0]; navigator.clipboard.readText().then(done, () => done(null))")
    check(command.startswith('/bind ') and clipboard == command, "Telegram 一次性绑定指令显示并自动写入剪贴板")
    driver.execute_async_script("navigator.clipboard.writeText('').then(arguments[0])")
    click("复制指令")
    clipboard = driver.execute_async_script("const done=arguments[0]; navigator.clipboard.readText().then(done, () => done(null))")
    check(clipboard == command, "Telegram 手动复制可重复写入剪贴板")


def order_details_and_payment():
    navigate("/orders", "我的订单")
    orders = api('/user/shop/order?size=100')["data"]
    before = orders[0]
    row_action(before["order_no"], "详情")
    wait(lambda: any(value.get_attribute('value') == before['order_no']
                     for value in elements('dialog[open] input[readonly]')))
    text(before["amount"], "dialog[open]")
    text("支付时间", "dialog[open]")
    click("关闭", "dialog[open]")
    check(not elements("dialog[open]"), "订单详情内容与实际订单一致")
    select('[aria-label="订单排序"]', "amount:0")
    expected = api('/user/shop/order?size=20&order=amount&desc=0')["data"]
    wait(lambda: len(elements("tbody tr.resource-row")) == len(expected))
    first_page = [e.find_elements(By.TAG_NAME, "td")[0].text for e in elements("tbody tr.resource-row")]
    check(first_page == [r["order_no"] for r in expected], "订单金额排序与服务端一致")
    navigate("/shop", "套餐商城")
    balance = float(api('/user/info')["data"]["balance"])
    click("充值")
    field("amount", "2.50")
    field("gateway_name", cfg["gateway"])
    confirm()
    link = wait(lambda: next((a for a in elements("a") if "打开付款页面" in a.text), None))
    url = urllib.parse.urlparse(link.get_attribute("href"))
    checkout = urllib.parse.urlparse(cfg.get('checkout_origin', 'http://192.168.0.107:27093'))
    assert (url.scheme, url.hostname, url.port) == (checkout.scheme, checkout.hostname, checkout.port)
    params = dict(urllib.parse.parse_qsl(url.query))
    same_tab = link.get_attribute("target") == "_self"
    if same_tab:
        assert params["return_url"] == ROOT + "/console/#/orders"
    window = driver.current_window_handle
    link.click()
    if not same_tab:
        wait(lambda: len(driver.window_handles) == 2)
        driver.switch_to.window(next(w for w in driver.window_handles if w != window))
    text("HyperRelay checkout fixture", "body")
    if not same_tab:
        driver.close()
        driver.switch_to.window(window)
    check(True, "充值跳转打开 Linux 受控收银台")
    callback = {key: params[key] for key in ("pid", "out_trade_no", "money", "type")}
    callback.update(trade_no="fixture-" + params["out_trade_no"], trade_status="TRADE_SUCCESS")
    signing_input = "&".join(f"{key}={callback[key]}" for key in sorted(callback)) + cfg["pay_secret"]
    callback.update(sign_type="MD5", sign=hashlib.md5(signing_input.encode()).hexdigest())
    for attempt in range(2):
        with urllib.request.urlopen(ROOT + "/api/v1/payment/epay/notify?" + urllib.parse.urlencode(callback), context=SSL) as response:
            assert response.read().strip() == b"success"
        check(round(float(api('/user/info')["data"]["balance"]) - balance, 2) == 2.50,
              "签名回调后的实际充值对账" if not attempt else "重复支付回调未重复入账")
    navigate("/orders", "我的订单")
    check("已完成" in row(params["out_trade_no"]).text, "充值完成后订单页同步")
    navigate("/", "概览")
    text(f"¥{balance + 2.50:.2f}")
    check(True, "充值完成后概览余额同步")
    for _ in range(20):
        admin('/shop/order/accounting', 'POST', {'uid': uid, 'amount': '0.01', 'message': PREFIX + '-pagination'})
    navigate("/orders", "我的订单")
    click("下一页", ".pagination")
    expected = api('/user/shop/order?size=20&page=2')["data"]
    row(expected[0]["order_no"])
    check(len(elements("tbody tr.resource-row")) == len(expected), "我的订单第二页与后端一致")
    click("上一页", ".pagination")
    wait(lambda: len(elements("tbody tr.resource-row")) == 20)
    check(True, "订单返回第一页")


def rule_form(name, port, target=None, outlet=None):
    field("name", name)
    def choose(index, value):
        selectors = elements("dialog[open] select")
        if len(selectors) <= index:
            return False
        try:
            Select(selectors[index]).select_by_value(str(value))
        except NoSuchElementException:
            return False
        return True
    wait(lambda: choose(0, cfg["ingress"]))
    wait(lambda: choose(1, cfg.get('egress', 5) if outlet is None else outlet))
    field("port", port)
    field("protocol", "all")
    field("targets", target or cfg["target"])


def rules():
    global rule_id, rule_port
    navigate("/forward_rules", "转发规则")
    for existing in api("/user/forward?size=100")["data"]:
        if existing["name"].startswith(PREFIX + "-"):
            api("/user/forward/" + str(existing["id"]), "DELETE")
    folders = api("/user/forward/folder")["data"]["folders"] or []
    own_folders = [f["id"] for f in folders if f["name"].startswith(PREFIX + "-")]
    if own_folders:
        api("/user/forward/folder", "DELETE", {"ids": own_folders})
    click("刷新规则")
    click("新建规则", ".page-actions")
    click("创建规则", "dialog[open]")
    check(elements("dialog[open] input[name=name]")[0].get_attribute("validationMessage") != "", "规则必填校验")
    rule_form(PREFIX + "-rule", 19020, "invalid-target")
    click("创建规则", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "规则非法目标拒绝")
    field("targets", cfg["target"])
    confirm("创建规则")
    row(PREFIX + "-rule")
    data = api("/user/forward?size=100")["data"]
    r = next(r for r in data if r["name"] == PREFIX + "-rule")
    rule_id, rule_port = r["id"], r["listen_port"]
    cfg["rule_id"] = rule_id
    check(r["device_group_in"] == 6 and r["device_group_out"] == 5, "创建规则实际保存到指定节点")
    verify_echo(True, "新建规则")
    row_action(PREFIX + "-rule", "编辑规则")
    field("name", PREFIX + "-edited")
    confirm("保存修改")
    reload_page("转发规则")
    row(PREFIX + "-edited")
    check(api("/user/forward?size=100")["data"][0]["name"] == PREFIX + "-edited", "编辑规则保存刷新")
    row_action(PREFIX + "-edited", "暂停规则")
    wait(lambda: api("/user/forward?size=100")["data"][0]["paused"])
    verify_echo(False, "暂停规则")
    select('[aria-label="按状态筛选"]', "paused")
    row(PREFIX + "-edited")
    check(True, "规则暂停筛选")
    select('[aria-label="按状态筛选"]', "")
    row_action(PREFIX + "-edited", "恢复规则")
    verify_echo(True, "恢复规则")
    search = driver.find_element(By.CSS_SELECTOR, '[aria-label="按规则名称搜索"]')
    search.send_keys("no-match-" + PREFIX)
    click("搜索")
    text("没有符合条件")
    check(True, "规则搜索无结果")
    search.send_keys(Keys.CONTROL, "a")
    search.send_keys(PREFIX)
    click("搜索")
    row(PREFIX + "-edited")
    check(True, "规则搜索命中")
    search.send_keys(Keys.CONTROL, "a")
    search.send_keys(Keys.BACKSPACE)
    click("新建文件夹")
    field("name", PREFIX + "-folder")
    confirm()
    folders = api("/user/forward/folder")["data"]["folders"]
    folder = next(f for f in folders if f["name"] == PREFIX + "-folder")
    row_action(PREFIX + "-edited", "更多规则操作")
    click("移动文件夹", "dialog[open]")
    field("folder_id", folder["id"])
    confirm()
    select('[aria-label="按文件夹筛选"]', folder["id"])
    row(PREFIX + "-edited")
    check(True, "规则移动文件夹后筛选")
    click("重命名")
    field("name", PREFIX + "-renamed-folder")
    confirm()
    check(any(f["name"].endswith("-renamed-folder") for f in api("/user/forward/folder")["data"]["folders"]), "文件夹重命名持久化")
    row_action(PREFIX + "-edited", "更多规则操作")
    click("运行诊断", "dialog[open]")
    confirm()
    text("[Master]", ".result-text")
    text("入口诊断", "main h3")
    text("出口诊断", "main h3")
    text("面板反馈", "main h3")
    diagnosis = api(f'/user/forward/{rule_id}/diagnose')['data']
    check(diagnosis["inbound"]["gid"] == cfg["ingress"] and diagnosis["outbounds"][0]["gid"] == cfg["egress"],
          "规则诊断真实后端返回")
    row_action(PREFIX + "-edited", "更多规则操作")
    click("编辑配置 JSON", "dialog[open]")
    original = api("/user/forward?size=100")["data"][0]["config"]
    field("config", "{invalid")
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "高级配置无效 JSON 拦截")
    field("config", original)
    confirm()
    verify_echo(True, "高级配置保存")
    click("删除文件夹")
    click("取消", "dialog[open]")
    check(any(f["id"] == folder["id"] for f in api("/user/forward/folder")["data"]["folders"]), "删除文件夹取消")
    click("删除文件夹")
    confirm()
    row(PREFIX + "-edited")
    check(not any(f["id"] == folder["id"] for f in api("/user/forward/folder")["data"]["folders"] or []), "删除文件夹后规则保留")
    row_action(PREFIX + "-edited", "暂停规则")
    wait(lambda: api('/user/forward?size=100')['data'][0]['paused'])
    # Let the node deliver the final traffic receipt before resetting the counter.
    time.sleep(12)
    row_action(PREFIX + "-edited", "更多规则操作")
    click("清零流量", "dialog[open]")
    confirm()
    check(api("/user/forward?size=100")["data"][0]["traffic_used"] == 0, "规则清零保存生效")
    row_action(PREFIX + "-edited", "恢复规则")
    verify_echo(True, "清零后")
    row_action(PREFIX + "-edited", "删除规则")
    click("取消", "dialog[open]")
    check(len(api("/user/forward?size=100")["data"]) == 1, "删除规则取消")
    row_action(PREFIX + "-edited", "删除规则")
    confirm("确认删除")
    check(not api("/user/forward?size=100")["data"], "删除规则后列表与后端同步")
    verify_echo(False, "删除规则")


def verify_echo(expected, label):
    probe = b"refactored-client-acceptance\n"
    host = cfg.get('echo_ingress_host', '192.168.0.235')
    expected_reply = cfg.get('echo_reply_prefix', '192.168.0.206|').encode() + probe
    for network in ("tcp", "udp"):
        passed = False
        for attempt in range(15):
            try:
                with socket.socket(socket.AF_INET, socket.SOCK_STREAM if network == "tcp" else socket.SOCK_DGRAM) as sock:
                    sock.settimeout(.8)
                    sock.connect((host, rule_port))
                    sock.sendall(probe)
                    if network == "tcp":
                        with sock.makefile("rb") as response:
                            reply = response.readline(200)
                    else:
                        reply = sock.recv(200)
                    received = reply == expected_reply
            except OSError:
                received = False
            if received == expected:
                passed = True
                break
            time.sleep(.4)
        check(passed, label + " " + network.upper() + ("双向实流" if expected else "停止转发"))


def batch_rules():
    navigate("/forward_rules", "转发规则")
    names = [f"{PREFIX}-batch-{i:02d}" for i in range(16)]
    leftover = [r['id'] for r in api('/user/forward?size=100')['data'] if r['name'].startswith(PREFIX + '-batch-')]
    if leftover:
        api('/user/forward', 'DELETE', {'ids': leftover})
    folders = api('/user/forward/folder')['data']['folders'] or []
    for folder in folders:
        if folder['name'] == PREFIX + '-batch':
            api('/user/forward/folder', 'DELETE', {'ids': [folder['id']]})
    click("新建文件夹")
    field("name", PREFIX + "-batch")
    confirm()
    folder = next(f["id"] for f in api("/user/forward/folder")["data"]["folders"] if f["name"] == PREFIX + "-batch")
    select('[aria-label="按文件夹筛选"]', folder)
    click("批量导入")
    field("device_group_in", cfg["ingress"])
    field("device_group_out", cfg["egress"])
    data = [json.dumps({"name": name, "dest": [cfg["target"]]}) for name in names]
    field("content", "\n".join(data + ["invalid-target"]))
    confirm(timeout=55)
    text("拒绝 1 条")
    created = api(f'/user/forward?folder_id={folder}&size=100')["data"]
    check({r["name"] for r in created} == set(names), "批量导入有效行入库且非法行拒绝")
    click("下一页", ".pagination")
    text("2 / 2", ".pagination")
    wait(lambda: len(elements("tbody tr.rule-row")) == 1)
    check(True, "规则第二页行数与后端一致")
    click("上一页", ".pagination")
    wait(lambda: len(elements("tbody tr.rule-row")) == 15)
    first = created[0]
    second = created[1]
    click("按端口更新")
    field("device_group_in", cfg["ingress"])
    changed_name = first["name"] + "-updated"
    field("content", json.dumps({"listen_port": first["listen_port"], "name": changed_name}))
    field("config", '{"protocol":"all"}')
    confirm()
    row(changed_name)
    check(any(r["name"] == changed_name and r["listen_port"] == first["listen_port"] and json.loads(r["config"])["protocol"] == "all"
              for r in api('/user/forward?size=100')["data"]),
          "按端口批量更新持久化")
    for name in (changed_name, second["name"]):
        row(name).find_element(By.CSS_SELECTOR, 'input[type="checkbox"]').click()
    click("修改状态")
    field("paused", True)
    confirm()
    picked = {first["id"], second["id"]}
    get_picked = lambda: [r for r in api('/user/forward?size=100')["data"] if r["id"] in picked]
    check(len(get_picked()) == 2 and all(r["paused"] for r in get_picked()), "批量暂停仅影响勾选规则")
    click("更换设备组")
    field("device_group_out", 0)
    confirm()
    check(all(r["device_group_out"] == 0 for r in get_picked()), "批量更换为直连出口持久化")
    click("清零流量")
    confirm()
    check(all(r["traffic_used"] == 0 for r in get_picked()), "批量清零规则流量")
    click("移动")
    field("folder_id", 0)
    confirm()
    left = api(f'/user/forward?folder_id={folder}&size=100')["data"]
    check(len(left) == 14 and all(r["id"] not in picked for r in left), "批量移动到未分类更新规则归属")
    select('[aria-label="按文件夹筛选"]', 'unbound')
    for name in (changed_name, second["name"]):
        row(name).find_element(By.CSS_SELECTOR, 'input[type="checkbox"]').click()
    click("批量删除")
    click("取消", "dialog[open]")
    check(len(get_picked()) == 2, "取消批量删除未改动规则")
    click("批量删除")
    confirm()
    check(not get_picked(), "批量删除只移除勾选规则")
    api('/user/forward', 'DELETE', {'ids': [r['id'] for r in left]})
    api('/user/forward/folder', 'DELETE', {'ids': [folder]})


def traffic_quota():
    global rule_id, rule_port
    if api('/user/info')['data']['plan_id'] != cfg['plan']:
        navigate('/shop', '套餐商城')
        card = wait(lambda: next((e for e in elements('section.panel-block') if PREFIX + '-plan' in e.text), None))
        card.find_element(By.TAG_NAME, 'button').click()
        confirm()
    navigate('/forward_rules', '转发规则')
    name = PREFIX + '-quota'
    for previous in api('/user/forward?size=100')['data']:
        if previous['name'] == name:
            api(f'/user/forward/{previous["id"]}', 'DELETE')
    click('新建规则', '.page-actions')
    rule_form(name, cfg.get('quota_port', ''))
    confirm('创建规则')
    rule = next(r for r in api('/user/forward?size=100')['data'] if r['name'] == name)
    rule_id, rule_port = rule['id'], rule['listen_port']
    before = api('/user/info')['data']
    limit = before['traffic_used'] + 1
    admin(f'/user/{uid}', 'POST', {'traffic_enable': limit, 'auto_renew': False})
    verify_echo(True, '额度未用尽')
    account = wait(lambda: (u if (u := api('/user/info')['data'])['traffic_used'] >= limit else None), timeout=55)
    stats = api('/user/statistic')['data']
    check(stats['traffic_used'] == account['traffic_used'] and stats['traffic_enable'] == limit, '真实流量上报后个人资料与概览统计一致')
    wait(lambda: any(r['id'] == rule_id and r['quota_blocked'] for r in api('/user/forward?size=100')['data']))
    time.sleep(2)
    verify_echo(False, '实际用完流量')
    navigate('/userinfo', '个人资料')
    before_renewal = api('/user/info')['data']
    orders_before = {order['id'] for order in api('/user/shop/order?size=100')['data'] or []}
    click('续费')
    confirm()
    current = api('/user/info')['data']
    check(current['traffic_enable'] == 3*1024**3 and current['traffic_used'] == 0 and current['expire'] > before['expire'],
          '续费后额度重置且有效期延长')
    renewal_orders = [order for order in api('/user/shop/order?size=100')['data'] if order['id'] not in orders_before]
    debit = round(float(before_renewal['balance']) - float(current['balance']), 2)
    check(len(renewal_orders) == 1 and renewal_orders[0]['status'] == 'OrderStatus_Finished' and
          debit == abs(float(renewal_orders[0]['amount'])) == float(before_renewal['renew_price']),
          '续费扣款与唯一完成订单实际记账金额一致')
    verify_echo(True, '续费后恢复')
    larger_name = PREFIX + '-larger-plan'
    plan = admin('/shop/plan', 'PUT', {'name': larger_name, 'type': 'PlanType_Month', 'price': '2.00',
                                       'multiple': 1, 'group_id': current['group_id'], 'max_rules': 25, 'traffic': 5*1024**3})['data']
    navigate('/shop', '套餐商城')
    large = wait(lambda: next((e for e in elements('section.panel-block') if larger_name in e.text), None))
    large.find_element(By.TAG_NAME, 'button').click()
    confirm()
    current = api('/user/info')['data']
    check(current['plan_id'] == plan['id'] and current['traffic_enable'] == plan['traffic'], '换大流量套餐后权益切换')
    navigate('/', '概览')
    text('5 GiB')
    navigate('/userinfo', '个人资料')
    text('5 GiB')
    check(True, '换套餐后概览和个人资料同步')
    verify_echo(True, '换套餐后继续转发')
    api(f'/user/forward/{rule_id}', 'DELETE')


def automatic_renewal_and_affiliate_page():
    global rule_port
    navigate('/forward_rules', '转发规则')
    name = PREFIX + '-automatic'
    for previous in api('/user/forward?size=100')['data']:
        if previous['name'] == name:
            api(f'/user/forward/{previous["id"]}', 'DELETE')
    click('新建规则', '.page-actions')
    rule_form(name, '')
    confirm('创建规则')
    rule = next(r for r in api('/user/forward?size=100')['data'] if r['name'] == name)
    rule_port = rule['listen_port']
    row_action(name, '暂停规则')
    wait(lambda: any(r['id'] == rule['id'] and r['paused'] for r in api('/user/forward?size=100')['data']))
    navigate('/userinfo', '个人资料')
    if api('/user/info')['data']['auto_renew']:
        click('关闭自动续费')
        confirm()
    click('开启自动续费')
    confirm()
    before = api('/user/info')['data']
    check(before['auto_renew'], '浏览器开启自动续费')
    admin(f'/user/{uid}', 'POST', {'expire': int(time.time()) - 1})
    after = wait(lambda: u if (u := api('/user/info')['data'])['expire'] > time.time() else None, timeout=45)
    check(round(float(before['balance']) - float(after['balance']), 2) == float(after['renew_price'])
          and after['plan_id'] == before['plan_id'] and after['traffic_enable'] == before['traffic_enable'], '后台自动续费实际扣费和权益对账')
    check(any(r['id'] == rule['id'] and r['paused'] and not r.get('quota_blocked') for r in api('/user/forward?size=100')['data']),
          '自动续费解除额度限制并保留手动暂停')
    verify_echo(False, '自动续费后手动暂停')
    click('关闭自动续费')
    confirm()
    api(f'/user/forward/{rule["id"]}', 'DELETE')
    for _ in range(21):
        admin('/aff/log/accounting', 'POST', {'uid': uid, 'amount': '0.01', 'message': PREFIX + '-affiliate-page'})
    navigate('/afflog', '邀请返佣')
    click('下一页', '.pagination')
    expected = api('/user/aff/log?size=20&page=2')['data']
    wait(lambda: len(elements('tbody tr.resource-row')) == len(expected))
    present = [int(e.find_elements(By.TAG_NAME, 'td')[0].text) for e in elements('tbody tr.resource-row')]
    check(present == [r['id'] for r in expected], '返佣流水第二页与后端一致')
    click('上一页', '.pagination')
    wait(lambda: len(elements('tbody tr.resource-row')) == 20)
    check(True, '返佣流水返回第一页')


def devices():
    navigate("/device_group", "设备组与单端隧道")
    click("新建单端隧道")
    field("name", PREFIX + "-device")
    field("connect_host", "192.0.2.30")
    field("config", '{"protocol":"tls_simple"}')
    confirm()
    row(PREFIX + "-device")
    group = next(g for g in api("/user/devicegroup")["data"] if g["name"] == PREFIX + "-device")
    check(group["uid"] == uid, "单端隧道创建归属")
    row_action(PREFIX + "-device", "编辑")
    field("name", PREFIX + "-device-edited")
    field("config", "{broken")
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "设备高级 JSON 校验")
    field("config", '{"protocol":"quic"}')
    confirm()
    reload_page("设备组与单端隧道")
    row(PREFIX + "-device-edited")
    check(True, "单端隧道编辑刷新生效")
    row_action(PREFIX + "-device-edited", "更多设备组操作")
    click("查看令牌", "dialog[open]")
    confirm("关闭")
    check(True, "设备令牌对话框")
    row_action(PREFIX + "-device-edited", "重置令牌")
    click("取消", "dialog[open]")
    check(next(g for g in api("/user/devicegroup")["data"] if g["id"] == group["id"])["token"] == group["token"], "令牌重置取消")
    row_action(PREFIX + "-device-edited", "重置令牌")
    confirm()
    current = next(g for g in api("/user/devicegroup")["data"] if g["id"] == group["id"])
    check(current["token"] != group["token"], "令牌重置持久化")
    env = dict(os.environ, SSL_CERT_FILE="/opt/hyperrelay/security-p0/tls.crt", HYPERRELAY_ALLOW_TARGETS="192.168.0.107/32")
    binary = cfg.get('node_path', '/opt/hyperrelay/reinit-20261111-d2c79c42/node')
    with open(ARTIFACTS + "/probe-node.log", "w") as node_log:
        node = subprocess.Popen(
            [binary, "-u", ROOT, "-t", current["token"], "-o", "-ws-port", "28991",
             "-state-dir", ARTIFACTS + "/probe-node-" + str(group["id"])],
            env=env, stdout=node_log, stderr=node_log,
        )
        try:
            wait(lambda: any(g["id"] == group["id"] and g["online"] for g in api("/system/node/status")["data"]), 25)
            navigate("/looking_glass", "网络拨测")
            click("开始拨测")
            field("handle", "node-" + str(group["id"]))
            field("target", "192.168.0.107")
            confirm()
            text("192.168.0.107", ".result-text")
            check(True, "用户自建节点上线并真实 Ping 指定测试目标")
        finally:
            node.terminate()
            node.wait(timeout=12)
    navigate("/device_group", "设备组与单端隧道")
    row_action(PREFIX + "-device-edited", "更多设备组操作")
    click("清零流量", "dialog[open]")
    confirm()
    check(next(g for g in api("/user/devicegroup")["data"] if g["id"] == group["id"])["traffic_used"] == 0, "设备组清零")
    row_action(PREFIX + "-device-edited", "删除")
    click("取消", "dialog[open]")
    row_action(PREFIX + "-device-edited", "删除")
    confirm()
    check(all(g["id"] != group["id"] for g in api("/user/devicegroup")["data"]), "设备删除确认和取消")


def probes():
    navigate("/nodes", "节点探针")
    text("实时更新已连接")
    check("IP" not in " ".join(e.text for e in elements("th")), "普通用户探针敏感字段隐藏")
    driver.find_element(By.LINK_TEXT, "紧凑视图").click()
    text("实时更新已连接")
    check(driver.current_url.endswith("/nodes/compact"), "紧凑探针 WSS 连接")
    driver.find_element(By.LINK_TEXT, "详细视图").click()
    text("实时更新已连接")
    check(True, "详细探针 WSS 重连")
    navigate("/looking_glass", "网络拨测")
    click("开始拨测")
    field("handle", "node-6")
    field("target", "invalid target")
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "拨测非法输入拒绝")
    field("target", "192.168.0.107")
    click("确认", "dialog[open]")
    text("policy", 'dialog[open] [role="alert"]')
    check(True, "站点节点阻止未授权的私网 Ping")
    click("取消", "dialog[open]")
    navigate("/not-existing", "页面不存在")
    driver.find_element(By.LINK_TEXT, "返回概览").click()
    text("概览", "h1")
    check(True, "未知路由返回概览")
    driver.set_window_size(390, 844)
    click("打开导航")
    driver.find_element(By.CSS_SELECTOR, 'nav a[href="#/userinfo"]').click()
    text("个人资料", "h1")
    check(driver.execute_script("return document.documentElement.scrollWidth <= innerWidth+1"), "390 像素个人资料布局和导航")
    driver.set_window_size(1400, 960)


def invitation():
    navigate("/afflog", "邀请返佣")
    link = driver.find_element(By.CSS_SELECTOR, "input[readonly]").get_attribute("value")
    check(cfg["invite"] in link and "/console/#/register/" in link, "邀请链接包含更新后的邀请码")
    driver.execute_script("sessionStorage.removeItem('hyperrelay.console.session')")
    driver.get(link)
    driver.refresh()
    field("username", PREFIX + "-invited", ".login-form")
    field("password", cfg["password2"], ".login-form")
    field("confirmation", cfg["password2"], ".login-form")
    check(driver.find_element(By.NAME, "invite_code").get_attribute("value") == cfg["invite"], "邀请注册预填")
    click("注册", ".login-form")
    text("概览", "h1")
    invite_token = driver.execute_script("return sessionStorage.getItem('hyperrelay.console.session')")
    invited = api("/user/info", auth=invite_token)["data"]
    check(invited["inviter"] == uid, "邀请注册上下游用户归属")
    cfg["invited_uid"] = invited["id"]
    admin("/shop/order/accounting", "POST", {"uid": invited["id"], "amount": "5.00", "message": PREFIX})
    api("/user/shop/purchase", "POST", {"plan_id": cfg["plan"]}, invite_token)
    driver.execute_script("sessionStorage.setItem('hyperrelay.console.session',arguments[0])", token)
    navigate("/afflog", "邀请返佣")
    driver.refresh()
    text("邀请返佣", "h1")
    text("¥", ".metrics, .summary")
    click("转入余额")
    field("amount", "-1")
    click("确认", "dialog[open]")
    wait(lambda: elements('dialog[open] [role="alert"]'))
    check(True, "佣金转余额负数拒绝")
    click("取消", "dialog[open]")
    balance = api("/user/info")["data"]
    if float(balance["aff_balance"]) < .01:
        admin("/aff/log/accounting", "POST", {"uid": uid, "amount": "2.00", "message": PREFIX})
    before = api("/user/info")["data"]
    click("转入余额")
    field("amount", ".01")
    confirm()
    after = api("/user/info")["data"]
    check(round(float(after["balance"])-float(before["balance"]),2) == .01 and
          round(float(before["aff_balance"])-float(after["aff_balance"]),2) == .01, "佣金划转双余额对账")
    click("刷新列表")
    check(True, "邀请流水刷新")


def change_password_logout():
    old_password = cfg['next_password'] if cfg.get('password_changed') else cfg['password']
    new_password = secrets.token_urlsafe(20) if cfg.get('password_changed') else cfg['next_password']
    navigate("/userinfo", "个人资料")
    click("修改密码")
    field("old_password", old_password)
    field("new_password", new_password)
    field("confirmation", new_password)
    confirm()
    cfg.update(password_changed=True, next_password=new_password)
    check(api("/auth/login", "POST", {"username": PREFIX, "password": old_password}, auth="", success=False)["code"] != 0,
          "改密后旧密码失效")
    click("退出登录")
    wait(lambda: elements("form.login-form"))
    check(api("/user/info", auth=token, success=False)["code"] == 401, "退出撤销普通用户会话")
    field("username", PREFIX, ".login-form")
    field("password", new_password, ".login-form")
    click("登录", ".login-form")
    text("个人资料", "h1")
    check(True, "新密码浏览器重新登录")
    click("退出登录")
    wait(lambda: elements("form.login-form"))


def main():
    global driver, token, uid, rule_id, rule_port
    assert os.uname().sysname == "Linux"
    options = webdriver.ChromeOptions()
    for arg in ["--headless=new", "--no-sandbox", "--disable-dev-shm-usage", "--ignore-certificate-errors",
                "--no-proxy-server", "--window-size=1400,960"]:
        options.add_argument(arg)
    options.set_capability("goog:loggingPrefs", {"browser": "ALL"})
    driver = webdriver.Chrome(options=options)
    driver.set_script_timeout(20)
    driver.execute_cdp_cmd('Browser.grantPermissions', {'origin': ROOT, 'permissions': ['clipboardReadWrite', 'clipboardSanitizedWrite']})
    try:
        phases = [
            ("登录注册及导航", registration), ("个人资料", profile), ("商城订单及续费", shop),
            ("转发规则及真实流量", rules), ("单端隧道", devices), ("探针拨测及移动端", probes),
            ("邀请返佣", invitation), ("密码与退出", change_password_logout),
            ("订单详情及收银台", order_details_and_payment), ("批量规则", batch_rules), ("流量耗尽及续费换套餐", traffic_quota),
            ("自动续费及返佣分页", automatic_renewal_and_affiliate_page),
        ]
        if len(sys.argv) > 1:
            selected = sys.argv[1].split(",")
            password = cfg["next_password"] if cfg.get("password_changed") else cfg["password"]
            login = api("/auth/login", "POST", {"username": PREFIX, "password": password}, auth="", success=False)
            if login["code"] != 0:
                login = api("/auth/login", "POST", {"username": PREFIX, "password": cfg["next_password"]}, auth="")
                cfg["password_changed"] = True
            token = login["data"]
            uid = api("/user/info")["data"]["id"]
            driver.get(ROOT + "/console/")
            driver.execute_script("sessionStorage.setItem('hyperrelay.console.session',arguments[0])", token)
            driver.refresh()
            text("概览", "h1")
            phases = [phases[int(i)] for i in selected]
        else:
            phases = [phases[i] for i in (0, 1, 2, 3, 4, 5, 6, 8, 9, 10, 11, 7)]
        for name, function in phases:
            run(name, function)
        errors = [entry["message"].split("\n")[0][:250] for entry in driver.get_log("browser")
                  if entry["source"] == "javascript" and entry["level"] == "SEVERE"]
        check(not errors, "浏览器无未捕获 JavaScript 异常")
    finally:
        driver.quit()
        with open(ARTIFACTS + "/config.json", "w") as output:
            json.dump(cfg, output)
        save()
    failed = sum(r["status"] == "FAIL" for r in results)
    print(json.dumps({"passed": len(results)-failed, "failed": failed}), flush=True)
    raise SystemExit(bool(failed))


if __name__ == "__main__":
    main()
