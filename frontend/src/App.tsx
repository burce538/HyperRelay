import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { ArrowRight, ArrowUpRight, BookMarked, BookOpen, Eye, EyeOff, LogOut, Menu, Radio, Waypoints } from 'lucide-react'
import { account, authenticate, errorText, logout, rememberPassword, request, SessionExpired, TOTPRequiredError, type Account } from './api'
import { LocaleButton, LocaleProvider, useI18n } from './i18n'
import { adminRoutes, pageFor, userRoutes } from './routes'
import { ThemeButton, useSiteBackground, useSiteStyle, type UiStyle } from './theme'
import { Register } from './UserPages'
import { jsonObject, useResource, type Row } from './PageParts'

const sessionKey = 'hyperrelay.console.session'

function Brand() {
  return <span className="brand"><span className="brand-mark"><Waypoints size={22} /></span>HyperRelay</span>
}

function ForgotPassword() {
  const { t } = useI18n()
  const [step, setStep] = useState<'request' | 'confirm'>('request')
  const [username, setUsername] = useState('')
  const [code, setCode] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  async function requestCode(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError('')
    setNotice('')
    setPending(true)
    try {
      const reply = await request('/auth/password/reset-request', { method: 'POST', body: { username: username.trim() } })
      setNotice(reply.msg || '验证码已发送')
      setStep('confirm')
    } catch (e) {
      setError(errorText(e))
    } finally {
      setPending(false)
    }
  }

  async function confirmReset(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError('')
    setNotice('')
    if (newPassword !== confirmPassword) {
      setError('两次输入的新密码不一致')
      return
    }
    setPending(true)
    try {
      const reply = await request('/auth/password/reset-confirm', {
        method: 'POST',
        body: { username: username.trim(), code: code.trim(), new_password: newPassword },
      })
      setNotice(reply.msg || '密码已重置，请返回登录')
      setCode('')
      setNewPassword('')
      setConfirmPassword('')
    } catch (e) {
      setError(errorText(e))
    } finally {
      setPending(false)
    }
  }

  return <div className="login-card">
    <h2>{t('通过 Telegram 找回密码')}</h2>
    <p className="muted login-description">{step === 'request' ? '向账号已绑定的 Telegram 发送一次性 6 位验证码。' : '输入 Telegram 收到的 6 位验证码并设置新密码。'}</p>
    {error && <p className="notice" role="alert">{error}</p>}
    {notice && <p className="notice" role="status">{notice}</p>}
    {step === 'request' ? (
      <form className="login-form" onSubmit={requestCode}>
        <label className="field">{t('用户名')}
          <input name="username" type="text" required maxLength={255} value={username} onChange={e => setUsername(e.target.value)} placeholder={t('输入用户名')} />
        </label>
        <button className="button primary login-submit" disabled={pending} type="submit">
          {pending ? t('发送中…') : t('发送验证码')}<ArrowRight size={17} />
        </button>
      </form>
    ) : (
      <form className="login-form" onSubmit={confirmReset}>
        <label className="field">{t('用户名')}
          <input name="username" type="text" required maxLength={255} value={username} onChange={e => setUsername(e.target.value)} />
        </label>
        <label className="field">6 位验证码
          <input name="code" type="text" required maxLength={16} value={code} onChange={e => setCode(e.target.value)} placeholder="输入 Telegram 收到的 6 位数字" />
        </label>
        <label className="field">新密码
          <input name="new_password" type="password" required minLength={6} maxLength={72} value={newPassword} onChange={e => setNewPassword(e.target.value)} placeholder="6-72 位新密码" />
        </label>
        <label className="field">确认新密码
          <input name="confirm_password" type="password" required minLength={6} maxLength={72} value={confirmPassword} onChange={e => setConfirmPassword(e.target.value)} placeholder="再次输入新密码" />
        </label>
        <button className="button primary login-submit" disabled={pending} type="submit">
          {pending ? t('提交中…') : t('重置密码')}<ArrowRight size={17} />
        </button>
      </form>
    )}
    <div className="page-actions legacy-login">
      <a className="text-link" href="#/login">{t('返回登录')}</a>
    </div>
  </div>
}

function Login({ message, onLogin, inviter, forgot, site, allowRegistration, siteStyle }: {
  message: string; onLogin: (token: string) => void; inviter: string | null; forgot: boolean
  site: ReturnType<typeof useResource<string>>; allowRegistration: boolean; siteStyle: UiStyle
}) {
  const { t } = useI18n()
  const [visible, setVisible] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [needsTOTP, setNeedsTOTP] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError('')
    const form = new FormData(event.currentTarget)
    const username = String(form.get('username') ?? '').trim()
    const password = String(form.get('password') ?? '')
    const totpCode = String(form.get('totp_code') ?? '').trim()
    setPending(true)
    try {
      const token = await authenticate(username, password, totpCode)
      rememberPassword(username, password)
      setVisible(false)
      setNeedsTOTP(false)
      onLogin(token)
    } catch (error) {
      if (error instanceof TOTPRequiredError) {
        setNeedsTOTP(true)
      }
      setError(errorText(error))
    } finally {
      setPending(false)
    }
  }

  return (
    <div className="login-page">
      <header className="login-top"><Brand /><div className="session-actions"><LocaleButton /><ThemeButton siteStyle={siteStyle} /></div></header>
      <main className="login-main">
        <section className="login-illustration">
          <div className="illustration-copy">
            <div className="illustration-mark"><Waypoints size={30} strokeWidth={1.7} /></div>
            <h1>{t('转发控制台')}</h1>
            <p>{t('管理跨节点的 TCP 与 UDP 转发。')}</p>
          </div>
          <div className="diagram" aria-hidden="true">
            <div className="diagram-track" />
            <div className="diagram-track diagram-track-alt" />
            <div className="diagram-node diagram-node-start"><Radio size={23} /></div>
            <div className="diagram-node diagram-node-mid"><Waypoints size={30} /></div>
            <div className="diagram-node diagram-node-end"><ArrowRight size={23} /></div>
            <div className="diagram-node diagram-node-alt"><ArrowUpRight size={21} /></div>
          </div>
        </section>
        <section className="login-panel" aria-label={forgot ? t('通过 Telegram 找回密码') : inviter === null ? t('登录控制台') : t('注册账号')}>
          {forgot ? <ForgotPassword /> : inviter !== null ? <Register key={inviter} inviter={inviter} onLogin={onLogin} site={site} /> : <div className="login-card">
            <h2 id="login-title">{t('登录控制台')}</h2>
            <p className="muted login-description">{t('使用现有 HyperRelay 账号登录。')}</p>
            <form className="login-form" method="post" action="#/" autoComplete="on" onSubmit={submit}>
              {(error || message) && <p className="notice" role="alert">{error || message}</p>}
              <label className="field">{t('用户名')}
                <input name="username" type="text" autoComplete="username" required maxLength={255} placeholder={t('输入用户名')} />
              </label>
              <label className="field">{t('密码')}
                <span className="password-field">
                  <input name="password" type={visible ? 'text' : 'password'} autoComplete="current-password" required maxLength={1024} placeholder={t('输入密码')} />
                  <button type="button" className="icon-button" aria-label={visible ? '隐藏密码' : '显示密码'} data-tooltip={visible ? '隐藏密码' : '显示密码'} onClick={() => setVisible(!visible)}>
                    {visible ? <EyeOff size={18} /> : <Eye size={18} />}
                  </button>
                </span>
              </label>
              {needsTOTP && <label className="field">{t('两步验证码 / 恢复码')}
                <input name="totp_code" type="text" autoComplete="one-time-code" required maxLength={16} placeholder={t('输入 6 位动态码或恢复码')} autoFocus />
              </label>}
              <button className="button primary login-submit" disabled={pending} type="submit">
                {pending ? t('登录中…') : t('登录')}<ArrowRight size={17} />
              </button>
            </form>
            <div className="page-actions legacy-login">
              {allowRegistration && <a className="text-link" href="#/register">{t('注册账号')} <ArrowRight size={15} /></a>}
              <a className="text-link" href="#/forgot-password">{t('忘记密码？')}</a>
            </div>
          </div>}
        </section>
      </main>
    </div>
  )
}

function AppShell() {
  const { locale, t } = useI18n()
  const [token, setToken] = useState(() => window.sessionStorage.getItem(sessionKey) ?? '')
  const [user, setUser] = useState<Account | null>(null)
  const [message, setMessage] = useState('')
  const [accountError, setAccountError] = useState('')
  const [accountRetry, setAccountRetry] = useState(0)
  const [leaving, setLeaving] = useState(false)
  const [logoutError, setLogoutError] = useState('')
  const readPath = () => {
    const hash = location.hash.slice(1)
    try { return hash.startsWith('/') ? decodeURI(hash).split('?')[0] : '/' }
    catch { return '/' }
  }
  const [path, setPath] = useState(readPath)
  const [menuOpen, setMenuOpen] = useState(false)

  useEffect(() => {
    const follow = () => { setPath(readPath()); setMenuOpen(false); window.scrollTo(0, 0) }
    window.addEventListener('hashchange', follow)
    return () => window.removeEventListener('hashchange', follow)
  }, [])

  const clearSession = useCallback((message = '') => {
    window.sessionStorage.removeItem(sessionKey)
    setToken('')
    setUser(null)
    setAccountError('')
    setLogoutError('')
    setMessage(message)
  }, [])

  const site = useResource<string>('/guest/kv/site_info', { token: '', onExpired: clearSession })
  let siteInfo: Row = {}
  try { siteInfo = jsonObject(site.data) } catch { /* Invalid site policy leaves optional features disabled. */ }
  const siteStyle = useSiteStyle(siteInfo)
  const background = useSiteBackground(siteInfo)

  useEffect(() => {
    if (!token) return
    const request = new AbortController()
    setAccountError('')
    account(token, request.signal).then(setUser).catch(error => {
      if (request.signal.aborted) return
      if (error instanceof SessionExpired) clearSession(error.message)
      else setAccountError(errorText(error))
    })
    return () => request.abort()
  }, [token, clearSession, accountRetry])

  function beginSession(newToken: string) {
    window.sessionStorage.setItem(sessionKey, newToken)
    setMessage('')
    setToken(newToken)
    if (!location.hash || location.hash === '#/login' || location.hash === '#/forgot-password' || location.hash.startsWith('#/register')) {
      window.location.hash = '/'
    }
  }

  async function signOut() {
    setLeaving(true)
    setLogoutError('')
    try {
      await logout(token)
      clearSession()
    } catch (error) {
      if (error instanceof SessionExpired) clearSession()
      else setLogoutError(errorText(error))
    } finally {
      setLeaving(false)
    }
  }

  const registration = /^\/register(?:\/([^/]+))?$/.exec(path)
  const forgot = path === '/forgot-password'
  if (!token) return <Login message={message} onLogin={beginSession} inviter={registration ? registration[1] ?? '' : null}
    forgot={forgot} site={site} allowRegistration={siteInfo.allow_register === true} siteStyle={siteStyle} />
  if (!user) {
    return (
      <div className="session-page">
        <Brand />
        {accountError ? (
          <>
            <p className="notice" role="alert">{accountError}</p>
            <div className="button-row">
              <button className="button primary" onClick={() => setAccountRetry(value => value + 1)}>{t('重试')}</button>
              <button className="button" onClick={signOut} disabled={leaving}>{t('退出登录')}</button>
            </div>
            {logoutError && <p className="notice" role="alert">{logoutError}</p>}
          </>
        ) : <p role="status">{t('正在加载账号…')}</p>}
      </div>
    )
  }

  const context = { token, onExpired: clearSession, refreshSiteInfo: site.refresh }
  const currentPath = path === '/login' || registration ? '/' : path
  const page = pageFor(currentPath, context, user, siteInfo, site)
  const nav = (routes: typeof userRoutes) => routes.map(({ route, label, Icon }) => {
    const selected = currentPath === route || route !== '/' && currentPath.startsWith(route + '/')
    return <a className={`nav-item ${selected ? 'selected' : ''}`} href={`#${route}`} key={route} aria-current={selected ? 'page' : undefined}>
      <Icon size={17} />{t(label)}
    </a>
  })
  return (
    <div className={background.enabled ? 'workspace site-background' : 'workspace'} style={background.style}>
      <aside className="side multi-side">
        <div className="side-top"><a href="#/" aria-label="HyperRelay 概览"><Brand /></a>
          <button className="icon-button mobile-menu" type="button" aria-label={t('打开导航')} aria-expanded={menuOpen} aria-controls="console-nav"
            onClick={() => setMenuOpen(!menuOpen)}><Menu size={21} /></button></div>
        <nav aria-label={t('控制台')} id="console-nav" className={menuOpen ? 'open' : ''}>
          <div className="nav-section">
            {nav(userRoutes.filter(item => {
              if (item.route === '/looking_glass') return siteInfo.allow_looking_glass === true
              if (item.route === '/device_group') return !!user.admin || user.allow_device === true || siteInfo.allow_single_tunnel === true
              return true
            }))}
            <a className="nav-item" href={locale === 'en-US' ? '/docs/en/user/' : '/docs/user/'} target="_blank" rel="noopener noreferrer"><BookOpen size={17} />{t('用户手册')}</a>
          </div>
          {user.admin && <div className="nav-section">
            <p className="nav-caption">{t('管理')}</p>
            {nav(adminRoutes)}
            <a className="nav-item" href={locale === 'en-US' ? '/docs/en/admin/' : '/docs/admin/'} target="_blank" rel="noopener noreferrer"><BookMarked size={17} />{t('管理员手册')}</a>
          </div>}
        </nav>
      </aside>
      <div className="workspace-main">
        <header className="workspace-top">
          <div className="breadcrumb"><span>{t('控制台')}</span><span aria-hidden="true">/</span><strong>{t(page.label)}</strong></div>
          <div className="session-actions">
            <LocaleButton />
            <ThemeButton siteStyle={siteStyle} />
            {background.control}
            <span className="top-divider" aria-hidden="true" />
            <div className="account">
              <span className="avatar" aria-hidden="true">{Array.from(user.username)[0]?.toUpperCase()}</span>
              <div><strong>{user.username}</strong><small>{user.admin ? t('管理员') : t('用户')}</small></div>
            </div>
            <button className="icon-button" type="button" aria-label={t('退出登录')} data-tooltip={t('退出登录')} onClick={signOut} disabled={leaving}>
              <LogOut size={18} />
            </button>
          </div>
        </header>
        <main className="workspace-content">
          {logoutError && <p className="notice" role="alert">{logoutError}</p>}
          <div className="page-body" key={currentPath}>{page.content}</div>
        </main>
      </div>
    </div>
  )
}

export function App() {
  return <LocaleProvider><AppShell /></LocaleProvider>
}
