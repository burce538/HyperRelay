"""Click the known marks on the loopback integration test's fixture image."""
import os
import sys
import urllib.parse

from selenium import webdriver
from selenium.common.exceptions import TimeoutException
from selenium.webdriver.common.action_chains import ActionChains
from selenium.webdriver.common.by import By
from selenium.webdriver.support.ui import WebDriverWait

base, invite = sys.argv[1:]
assert os.uname().sysname == 'Linux' and urllib.parse.urlsplit(base).hostname == '127.0.0.1'
options = webdriver.ChromeOptions()
for value in ('--headless=new', '--no-sandbox', '--disable-dev-shm-usage', '--window-size=390,844'):
    options.add_argument(value)
with webdriver.Chrome(options=options) as driver:
    wait = WebDriverWait(driver, 18)

    def button(label):
        return wait.until(lambda page: next((item for item in page.find_elements(By.TAG_NAME, 'button')
                                            if item.text.strip() == label and item.is_enabled()), None))

    def fill():
        for key, value in [('username', 'captcha-browser-fixture'), ('password', 'fixture-browser-password'),
                           ('confirmation', 'fixture-browser-password'), ('invite_code', invite)]:
            element = wait.until(lambda page: page.find_element(By.NAME, key))
            element.clear()
            element.send_keys(value)

    def points(*locations):
        challenge = wait.until(lambda page: page.find_element(By.CSS_SELECTOR, '.captcha-image img'))
        wait.until(lambda _: challenge.get_attribute('naturalWidth') == '300')
        driver.execute_script("arguments[0].scrollIntoView({block:'center'})", challenge)
        size = challenge.size
        for x, y in locations:
            dx = round((x / 300 - .5) * size['width'])
            dy = round((y / 240 - .5) * size['height'])
            ActionChains(driver).move_to_element_with_offset(challenge, dx, dy).click().perform()

    driver.get(base + '/console/#/register')
    button('获取验证码').click()
    points((60, 44))
    assert len(driver.find_elements(By.CSS_SELECTOR, '.captcha-image span')) == 1
    button('重新点选').click()
    assert not driver.find_elements(By.CSS_SELECTOR, '.captcha-image span')
    points((134, 129))
    button('换一张图').click()
    wait.until(lambda page: not page.find_elements(By.CSS_SELECTOR, '.captcha-image span'))
    driver.find_element(By.LINK_TEXT, '返回登录').click()
    assert driver.current_url.endswith('/#/login')
    wait.until(lambda page: page.find_elements(By.ID, 'login-title'))
    driver.get(base + '/console/#/register')
    wait.until(lambda page: any(element.text == '注册账号' for element in page.find_elements(By.TAG_NAME, 'h2')))
    assert not driver.find_elements(By.CSS_SELECTOR, '.captcha-image img')
    fill()
    button('获取验证码').click()
    points((134, 129), (60, 44))
    driver.find_element(By.CSS_SELECTOR, '.login-form button.primary').click()
    wait.until(lambda page: '验证' in page.find_element(By.CSS_SELECTOR, '.login-form [role=alert]').text)
    assert driver.current_url.endswith('/#/register')
    button('获取验证码').click()
    fill()
    points((60, 44), (134, 129))
    driver.find_element(By.CSS_SELECTOR, '.login-form button.primary').click()
    try:
        wait.until(lambda page: any(element.text == '概览' for element in page.find_elements(By.TAG_NAME, 'h1')))
    except TimeoutException:
        error = next((el.text for el in driver.find_elements(By.CSS_SELECTOR, '.login-form [role=alert]')), '无注册错误提示')
        raise AssertionError(error) from None
