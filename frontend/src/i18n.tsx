import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { Languages } from 'lucide-react'

export type Locale = 'zh-CN' | 'en-US'

const localeKey = 'hyperrelay.console.locale'

const zhToEn: Record<string, string> = {
  '概览': 'Overview',
  '转发规则': 'Forward Rules',
  '单端隧道': 'Single Tunnel',
  '设备组与单端隧道': 'Device Groups & Tunnels',
  '节点探针': 'Node Probe',
  '网络拨测': 'Looking Glass',
  '套餐商城': 'Shop & Plans',
  '我的订单': 'My Orders',
  '邀请返佣': 'Affiliate',
  '个人资料': 'Profile',
  '用户手册': 'User Manual',
  '管理': 'Admin',
  '管理概览': 'Admin Overview',
  '用户管理': 'Users',
  '用户组': 'User Groups',
  '设备组管理': 'Device Groups',
  '套餐管理': 'Plans',
  '订单管理': 'Orders',
  '返佣记录': 'Affiliate Logs',
  '兑换码管理': 'Redeem Codes',
  '系统设置': 'System Settings',
  '推送设置': 'Push Settings',
  '审计日志': 'Audit Logs',
  '管理员手册': 'Admin Manual',
  '控制台': 'Console',
  '管理员': 'Admin',
  '用户': 'User',
  '退出登录': 'Sign Out',
  '打开导航': 'Open Navigation',
  '登录控制台': 'Sign In',
  '使用现有 HyperRelay 账号登录。': 'Sign in with your HyperRelay account.',
  '转发控制台': 'Relay Console',
  '管理跨节点的 TCP 与 UDP 转发。': 'Manage TCP & UDP forwarding across nodes.',
  '用户名': 'Username',
  '输入用户名': 'Enter username',
  '密码': 'Password',
  '输入密码': 'Enter password',
  '登录': 'Sign In',
  '登录中…': 'Signing in…',
  '注册账号': 'Register',
  '忘记密码？': 'Forgot password?',
  '通过 Telegram 找回密码': 'Reset Password via Telegram',
  '返回登录': 'Back to Sign In',
  '发送验证码': 'Send Code',
  '发送中…': 'Sending…',
  '重置密码': 'Reset Password',
  '提交中…': 'Submitting…',
  '两步验证码 / 恢复码': '2FA Code / Recovery Code',
  '输入 6 位动态码或恢复码': 'Enter 6-digit code or recovery code',
  '刷新数据': 'Refresh',
  '查看节点探针': 'Node Probe',
  '查看审计日志': 'Audit Logs',
  '管理账户、套餐和消息通知。': 'Manage account, subscription, 2FA, and notifications.',
  '账户设置': 'Account Settings',
  '两步验证 (2FA)': 'Two-Factor Auth (2FA)',
  '开启两步验证': 'Enable 2FA',
  '关闭两步验证': 'Disable 2FA',
  '自动定时备份': 'Scheduled Auto-Backup',
  '立即热备': 'Backup Now',
  'Prometheus 监控指标': 'Prometheus Metrics',
  '页面不存在': 'Page Not Found',
  '访问受限': 'Access Denied',
  '返回概览': 'Back to Overview',
  '代管规则': 'Managed Rules',
  '节点终端': 'Node Terminal',
}

type I18nContextValue = {
  locale: Locale
  setLocale: (next: Locale) => void
  t: (zh: string, en?: string) => string
}

const I18nContext = createContext<I18nContextValue>({
  locale: 'zh-CN',
  setLocale: () => {},
  t: (zh: string) => zh,
})

function readInitialLocale(): Locale {
  try {
    const saved = window.localStorage.getItem(localeKey)
    if (saved === 'en-US' || saved === 'zh-CN') return saved
  } catch { /* ignore storage restrictions */ }
  return 'zh-CN'
}

export function LocaleProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(readInitialLocale)

  useEffect(() => {
    document.documentElement.lang = locale
    document.documentElement.dataset.locale = locale
  }, [locale])

  function setLocale(next: Locale) {
    setLocaleState(next)
    try { window.localStorage.setItem(localeKey, next) } catch { /* ignore */ }
  }

  function t(zh: string, en?: string) {
    if (locale === 'zh-CN') return zh
    return en ?? zhToEn[zh] ?? zh
  }

  return <I18nContext.Provider value={{ locale, setLocale, t }}>{children}</I18nContext.Provider>
}

export function useI18n() {
  return useContext(I18nContext)
}

export function LocaleButton() {
  const { locale, setLocale } = useI18n()
  const next: Locale = locale === 'zh-CN' ? 'en-US' : 'zh-CN'
  const label = locale === 'zh-CN' ? 'Switch to English' : '切换为简体中文'
  return (
    <button
      type="button"
      className="button compact"
      aria-label={label}
      data-tooltip={label}
      onClick={() => setLocale(next)}
    >
      <Languages size={15} />{locale === 'zh-CN' ? 'EN' : '中文'}
    </button>
  )
}
