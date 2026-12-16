import { Fragment, useState, type FormEvent, type MouseEvent } from 'react'
import { ArrowUpRight, Ban, CreditCard, Eye, EyeOff, Gift, ShoppingBag } from 'lucide-react'
import { errorText, rememberPassword, request, SessionExpired } from './api'
import {
  bytes, CopyText, DataTable, date, IconAction, jsonObject, LoadState, Metrics, numeric, object, PageTitle, speedLabel, string,
  useOperations, useResource, type Context, type Field, type Row,
} from './PageParts'
import { Dialog } from './RuleEditor'
import { useListQuery } from './ListQuery'
import { affColumns, isOpenOrder, ledgerQuery, orderColumns } from './LedgerLists'
import { Announcement } from './Announcement'

type Captcha = { captcha_key: string; image_base64: string; thumb_base64: string }
const notificationEvents = [
  { label: '订单支付', value: 'order_paid' }, { label: '余额/续费', value: 'balance' }, { label: '节点离线', value: 'device_offline' },
]

function notificationMode(row: Row) {
  if (row.mode === 0) return '关闭'
  if (row.msg_type === 'updown' && row.channel === 0) return row.mode === 1 ? '白名单' : '黑名单'
  if (row.msg_type === 'device_offline' && row.mode === 2) return '指定列表'
  return '接收'
}

export function Register({ inviter, onLogin, site }: {
  inviter: string; onLogin: (token: string) => void; site: ReturnType<typeof useResource<string>>
}) {
  let policy: Row = {}
  let policyError = false
  try { policy = jsonObject(site.data) } catch { policyError = true }
  const [captcha, setCaptcha] = useState<Captcha | null>(null)
  const [points, setPoints] = useState<{ x: number; y: number; left: number; top: number }[]>([])
  const [error, setError] = useState('')
  const [working, setWorking] = useState(false)
  const [showPassword, setShowPassword] = useState(false)
  const [showConfirmation, setShowConfirmation] = useState(false)
  const needsCaptcha = policy.register_captcha_policy === 1
  const needsInvite = policy.register_policy === 2
  const mayInvite = policy.register_policy !== 1
  const image = (value: string) => value.startsWith('data:image/') ? value : `data:image/png;base64,${value}`

  async function loadCaptcha() {
    setWorking(true)
    setError('')
    setPoints([])
    try { setCaptcha(await request<never, Captcha>('/auth/captcha/get')) }
    catch (error) { setError(errorText(error)) }
    finally { setWorking(false) }
  }

  function selectPoint(event: MouseEvent<HTMLImageElement>) {
    const image = event.currentTarget
    const rect = image.getBoundingClientRect()
    const left = (event.clientX - rect.left) / rect.width
    const top = (event.clientY - rect.top) / rect.height
    setPoints(previous => [...previous, { x: Math.round(left * image.naturalWidth), y: Math.round(top * image.naturalHeight), left, top }])
  }

  async function register(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const fields = new FormData(event.currentTarget)
    const password = string(fields.get('password'))
    setError('')
    if (password !== fields.get('confirmation')) { setError('两次输入的密码不同'); return }
    if (needsCaptcha && (!captcha || !points.length)) { setError('请先完成点选验证'); return }
    setWorking(true)
    try {
      if (needsCaptcha && captcha) {
        await request('/auth/captcha/check', {
          method: 'POST', body: { key: captcha.captcha_key, dots: points.flatMap(point => [point.x, point.y]).join(',') },
        })
      }
      const username = string(fields.get('username')).trim()
      const reply = await request<string>('/auth/register', { method: 'POST', body: {
        username, password,
        invite_code: mayInvite ? string(fields.get('invite_code')).trim() : '',
        captcha_key: captcha?.captcha_key ?? '',
      } })
      if (!reply.data) throw new Error('注册完成，请返回登录')
      rememberPassword(username, password)
      setShowPassword(false)
      setShowConfirmation(false)
      onLogin(reply.data)
      window.location.hash = '/'
    } catch (error) {
      setError(errorText(error))
      setCaptcha(null)
      setPoints([])
    } finally { setWorking(false) }
  }

  return <div className="login-card register-card">
    <h2>注册账号</h2>
    <LoadState {...site} error={site.error ?? (policyError ? '无法读取注册配置' : undefined)} />
    {!site.loading && !site.error && !policyError && policy.allow_register !== true && <p className="notice">当前站点已关闭注册。</p>}
    {!site.loading && !site.error && !policyError && policy.allow_register === true && <form className="login-form" method="post" action="#/" autoComplete="on" onSubmit={register}>
      {error && <p className="notice" role="alert">{error}</p>}
      <label className="field">用户名<input name="username" type="text" autoComplete="username" maxLength={255} required /></label>
      <label className="field">密码<span className="password-field">
        <input name="password" type={showPassword ? 'text' : 'password'} autoComplete="new-password" maxLength={72} required />
        <button type="button" className="icon-button" aria-label={showPassword ? '隐藏密码' : '显示密码'} data-tooltip={showPassword ? '隐藏密码' : '显示密码'} onClick={() => setShowPassword(!showPassword)}>
          {showPassword ? <EyeOff size={18} /> : <Eye size={18} />}
        </button>
      </span></label>
      <label className="field">确认密码<span className="password-field">
        <input name="confirmation" type={showConfirmation ? 'text' : 'password'} autoComplete="new-password" maxLength={72} required />
        <button type="button" className="icon-button" aria-label={showConfirmation ? '隐藏确认密码' : '显示确认密码'} data-tooltip={showConfirmation ? '隐藏确认密码' : '显示确认密码'} onClick={() => setShowConfirmation(!showConfirmation)}>
          {showConfirmation ? <EyeOff size={18} /> : <Eye size={18} />}
        </button>
      </span></label>
      {mayInvite && <label className="field">邀请码<input name="invite_code" defaultValue={inviter} required={needsInvite} /></label>}
      {needsCaptcha && <div className="captcha-field">
        <div className="page-actions"><button className="button" type="button" disabled={working} onClick={loadCaptcha}>{captcha ? '换一张图' : '获取验证码'}</button>
          {captcha && <button className="button" type="button" onClick={() => setPoints([])}>重新点选</button>}</div>
        {captcha && <><p>请按提示顺序点选</p><img className="captcha-prompt" src={image(captcha.thumb_base64)} alt="点选顺序" />
          <div className="captcha-image"><img src={image(captcha.image_base64)} alt="点选验证码" onClick={selectPoint} />
            {points.map((point, index) => <span key={index} style={{ left: `${point.left * 100}%`, top: `${point.top * 100}%` }}>{index + 1}</span>)}
          </div></>}
      </div>}
      <button className="button primary" disabled={working}>{working ? '处理中…' : '注册'}</button>
    </form>}
    <a className="text-link legacy-login" href="#/login">返回登录</a>
  </div>
}

export function Dashboard({ context, user }: { context: Context; user: Row }) {
  const site = useResource<string>('/guest/kv/site_info', { ...context, token: '' })
  const system = useResource<Row>('/system/info', { ...context, token: '' })
  const announcement = useResource<string>('/user/kv/site_notice', context)
  const stats = useResource<Row>('/user/statistic', context)
  const subscription = useResource<Row>('/user/info', context)
  const data = stats.data
  let siteInfo: Row = {}
  try { siteInfo = jsonObject(site.data) } catch { /* Leave unavailable metadata blank. */ }
  const title = string(siteInfo.title) || 'HyperRelay'
  return <>
    <PageTitle title="概览" description={`${title} · 欢迎，${string(user.username)}`}>
      <a className="button primary" href="#/forward_rules">管理转发规则<ArrowUpRight size={16} /></a>
    </PageTitle>
    {data && <Metrics items={[
      ['转发规则', `${numeric(data.rule_count)} / ${numeric(data.max_rules) || '不限'}`],
      ['已用额度', bytes(data.traffic_used)],
      ['今日转发量', data.traffic_today == null ? '—' : bytes(data.traffic_today)],
      ['昨日转发量', data.traffic_yesterday == null ? '—' : bytes(data.traffic_yesterday)],
      ['累计转发量', bytes(data.forwarded_bytes)],
      ['流量额度', bytes(data.traffic_enable)],
    ]} />}
    <LoadState {...stats} />
    <div className="content-grid">
      <section className="panel-block section-stack"><h2>订阅与余额</h2>
        <LoadState {...subscription} />
        {subscription.data && <dl className="details"><dt>当前套餐</dt><dd>{string(subscription.data.plan_name) || '暂无订阅'}</dd>
          <dt>到期时间</dt><dd>{date(subscription.data.expire)}</dd><dt>账户余额</dt><dd>¥{string(subscription.data.balance, '0.00')}</dd></dl>}
        <a href="#/shop" className="text-link">查看套餐 <ArrowUpRight size={14} /></a>
      </section>
      <section className="panel-block section-stack"><h2>站点公告</h2>
        <LoadState {...announcement} />
        {announcement.data ? <Announcement text={announcement.data} /> : !announcement.loading && !announcement.error && <p className="muted">暂无公告</p>}
      </section>
      <details className="panel-block site-details"><summary>站点信息</summary>
        <LoadState {...site} />
        {site.data && <dl className="details"><dt>站点名称</dt><dd>{title}</dd>
          <dt>注册</dt><dd>{siteInfo.allow_register ? '已开放' : '已关闭'}</dd>
          <dt>开放单端隧道</dt><dd>{siteInfo.allow_single_tunnel ? '是' : '否'}</dd>
          <dt>网络拨测</dt><dd>{siteInfo.allow_looking_glass ? '已开启' : '已关闭'}</dd></dl>}
      </details>
      <details className="panel-block site-details"><summary>后端信息</summary>
        <LoadState {...system} />
        {system.data && <dl className="details"><dt>服务</dt><dd>{string(system.data.name, 'HyperRelay')}</dd>
          <dt>Master 版本</dt><dd>{string(system.data.version, '—')}</dd>
          {user.admin === true && <><dt>授权到期</dt><dd>{date(system.data.license_expire)}</dd>
            <dt>文档</dt><dd><a className="text-link" href="https://hyperrelay.pages.dev" target="_blank" rel="noopener noreferrer">HyperRelay 文档</a></dd></>}
        </dl>}
      </details>
    </div>
  </>
}

export function Profile({ context }: { context: Context }) {
  const info = useResource<Row>('/user/info', context)
  const botInfo = useResource<string>('/user/kv/telegram_bot', context)
  const notification = useResource<Row[]>('/user/notification/settings', context)
  const operations = useOperations(context)
  const [bindingCommand, setBindingCommand] = useState('')
  const [copyMessage, setCopyMessage] = useState('')
  const [editingNotification, setEditingNotification] = useState(false)
  const [totpSetup, setTotpSetup] = useState<{ secret: string; otpauth_uri: string } | null>(null)
  const [totpRecoveryCodes, setTotpRecoveryCodes] = useState<string[]>([])
  const user = info.data
  let rawBotName = ''
  try { rawBotName = string(jsonObject(botInfo.data).bot_username).trim().replace(/^@+/, '') } catch { /* Optional bot handle. */ }
  const botUsername = /^[A-Za-z0-9_]{3,64}$/.test(rawBotName) ? rawBotName : ''
  const botURL = botUsername ? `https://t.me/${botUsername}` : ''
  const update = (column: string, value: unknown) => operations.mutate('/user/update_column', 'POST', { column, value }).then(() => info.refresh())
  async function copyBinding(command: string) {
    try {
      await navigator.clipboard.writeText(command)
      setCopyMessage('绑定指令已复制')
    } catch {
      setCopyMessage('请选中并复制绑定指令')
    }
  }
  return <>
    <PageTitle title="个人资料" description="管理账户、套餐和消息通知。" />
    {operations.components}
    <LoadState {...info} />
    {user && <div className="content-grid">
      <section className="panel-block section-stack"><h2>账户设置</h2>
        <dl className="details"><dt>用户名</dt><dd>{string(user.username)}</dd><dt>账号类型</dt><dd>{user.admin ? '管理员' : '普通用户'}</dd><dt>用户组</dt><dd>{string(user.group_name, '—')}</dd>
          <dt>账户余额</dt><dd>¥{string(user.balance, '0.00')}</dd><dt>邀请码</dt><dd>{string(user.invite_code, '—')}</dd></dl>
        <div className="page-actions">
          <a className="button" href="#/shop">充值</a>
          <button className="button" onClick={() => operations.open({ title: '修改密码', fields: [
            { key: 'old_password', label: '当前密码', type: 'secret', showSecret: true, autoComplete: 'current-password', required: true },
            { key: 'new_password', label: '新密码（两项留空则自动生成）', type: 'secret', showSecret: true },
            { key: 'confirmation', label: '确认新密码', type: 'secret', showSecret: true },
          ], run: async ({ confirmation, ...fields }) => {
            if (fields.new_password !== confirmation) throw new Error('两次输入的密码不同')
            const result = object(await operations.mutate('/user/reset_password', 'POST', fields))
            operations.setResult(result.password ? <CopyText label="新密码" value={string(result.password)} /> : null)
          } })}>修改密码</button>
          <button className="button" onClick={() => operations.open({ title: '修改邀请码', initial: user,
            fields: [{ key: 'invite_code', label: '邀请码', required: true }], run: data => update('invite_code', data.invite_code) })}>修改邀请码</button>
          <button className="button" onClick={() => operations.open({ title: '生成新邀请码', description: '生成后，原邀请码与邀请链接将失效。',
            run: () => update('invite_code', Array.from(crypto.getRandomValues(new Uint8Array(8)), byte => byte.toString(16).padStart(2, '0')).join('')),
          })}>生成邀请码</button>
          <a className="button" href="#/afflog">邀请返佣</a>
        </div>
      </section>
      <section className="panel-block section-stack"><h2>套餐与续费</h2>
        <dl className="details"><dt>当前套餐</dt><dd>{string(user.plan_name) || '暂无订阅'}</dd>
          <dt>到期时间</dt><dd>{date(user.expire)}</dd><dt>流量</dt><dd>{bytes(user.traffic_used)} / {bytes(user.traffic_enable)}</dd>
          <dt>规则上限</dt><dd>{numeric(user.max_rules) || '不限'}</dd>
          <dt>限速</dt><dd>{speedLabel(user.speed_limit)}</dd>
          <dt>IP 上限</dt><dd>{numeric(user.ip_limit) || '不限'}</dd>
          <dt>连接上限</dt><dd>{numeric(user.connection_limit) || '不限'}</dd>
          <dt>续费价格</dt><dd>{user.renew_price == null || user.renew_price === '' ? '—' : `¥${string(user.renew_price)}`}</dd>
          <dt>自动续费</dt><dd>{user.auto_renew ? '已开启' : '已关闭'}</dd></dl>
        <p className="muted">开启自动续费后，套餐到期或流量耗尽时会尝试从余额扣款续订。</p>
        <div className="page-actions">
          <button className="button" onClick={() => operations.open({ title: user.auto_renew ? '关闭自动续费' : '开启自动续费',
            run: () => update('auto_renew', !user.auto_renew) })}>{user.auto_renew ? '关闭自动续费' : '开启自动续费'}</button>
          {numeric(user.plan_id) > 0 && <button className="button primary" onClick={() => operations.open({
            title: '续费套餐', description: <div className="section-stack">
              <dl className="details"><dt>当前套餐</dt><dd>{string(user.plan_name) || '—'}</dd>
                <dt>当前到期时间</dt><dd>{date(user.expire)}</dd>
                <dt>续费金额</dt><dd>¥{string(user.renew_price, '—')}</dd></dl>
              <p>续费会重置本周期已用流量。日付和月付套餐从当前到期时间与续费时间中较晚的一刻延长。</p>
              <p>隐藏套餐可继续续费。套餐删除后可前往商城选择其他套餐。</p>
            </div>,
            run: async () => { await operations.mutate('/user/renew', 'POST'); info.refresh() },
          })}>续费</button>}
        </div>
      </section>
      <section className="panel-block section-stack full-span"><h2>两步验证 (2FA)</h2>
        <p className="muted">{user.totp_enabled ? '已开启两步验证（TOTP 动态口令），登录时需输入 6 位动态码或备用恢复码。' : '尚未开启两步验证。建议管理员及高权限账号启用 Google Authenticator / Authy 动态口令保护。'}</p>
        <div className="page-actions">
          {!user.totp_enabled ? (
            <button className="button" onClick={() => operations.open({
              title: '生成两步验证密钥',
              run: async () => {
                const res = object(await operations.mutate('/user/2fa/setup', 'POST'))
                setTotpSetup({ secret: string(res.secret), otpauth_uri: string(res.otpauth_uri) })
                setTotpRecoveryCodes([])
              },
            })}>开启两步验证</button>
          ) : (
            <button className="button danger" onClick={() => operations.open({
              title: '关闭两步验证',
              fields: [
                { key: 'password', label: '当前密码', type: 'secret', required: true },
                { key: 'code', label: '6 位动态码或恢复码', required: true },
              ],
              run: async values => {
                await operations.mutate('/user/2fa/disable', 'POST', values)
                setTotpSetup(null)
                setTotpRecoveryCodes([])
                info.refresh()
              },
            })}>关闭两步验证</button>
          )}
        </div>
        {!user.totp_enabled && totpSetup && <div className="section-stack">
          <CopyText label="TOTP 密钥 (Base32)" value={totpSetup.secret} />
          <CopyText label="OTPAuth URI" value={totpSetup.otpauth_uri} />
          <div className="page-actions">
            <button className="button primary" onClick={() => operations.open({
              title: '验证并启用两步验证',
              fields: [{ key: 'code', label: '验证器 6 位动态码', required: true }],
              run: async values => {
                const res = object(await operations.mutate('/user/2fa/enable', 'POST', { code: string(values.code).trim() }))
                setTotpSetup(null)
                setTotpRecoveryCodes(Array.isArray(res.recovery_codes) ? res.recovery_codes.map(item => string(item)) : [])
                info.refresh()
              },
            })}>输入动态码完成启用</button>
          </div>
        </div>}
        {totpRecoveryCodes.length > 0 && <div className="section-stack">
          <p className="notice" role="status">请妥善保存以下一次性备用恢复码（关闭页面后不再显示）：</p>
          <CopyText label="备用恢复码" value={totpRecoveryCodes.join('\n')} multiline />
        </div>}
      </section>
      <section className="panel-block section-stack full-span"><h2>Telegram 与通知</h2>
        <p className="muted">{user.telegram_id ? `已绑定 Telegram #${string(user.telegram_id)}` : '尚未绑定 Telegram'}</p>
        {botURL && <p className="muted">通知机器人：<a className="text-link" href={botURL} target="_blank" rel="noopener noreferrer">@{botUsername} <ArrowUpRight size={14} /></a></p>}
        <div className="page-actions">
          <button className="button" onClick={() => operations.open({ title: user.telegram_id ? '解绑 Telegram' : '生成绑定指令', run: async () => {
            const { msg } = await request(`/user/telegram/bind${user.telegram_id ? '?unbind=1' : ''}`, { token: context.token, method: 'POST' })
            const command = msg?.split('\n').find(line => line.startsWith('/bind ')) ?? ''
            setBindingCommand(command)
            setCopyMessage(command ? '' : (msg ?? ''))
            if (command) await copyBinding(command)
            info.refresh()
          } })}>{user.telegram_id ? '解绑 Telegram' : '绑定 Telegram'}</button>
          <button className="button" disabled={!notification.data} onClick={() => setEditingNotification(true)}>编辑通知</button>
        </div>
        {!user.telegram_id && bindingCommand && <div className="section-stack">
          <label className="field">一次性绑定指令
            <input readOnly value={bindingCommand} onFocus={event => event.target.select()} />
          </label>
          <p className="muted">请在 5 分钟内私聊发送给 {botUsername ? `@${botUsername}` : 'Telegram Bot'}；每次重新生成都会覆盖旧指令，旧指令被拒绝时 Bot 不会回复。</p>
          <div className="page-actions">
            <button className="button compact" onClick={() => copyBinding(bindingCommand)}>复制指令</button>
            {botURL && <a className="button compact" href={botURL} target="_blank" rel="noopener noreferrer">打开 @{botUsername}<ArrowUpRight size={14} /></a>}
          </div>
        </div>}
        {copyMessage && <p className="notice" role="status">{copyMessage}</p>}
        <LoadState {...notification} />
        {editingNotification && notification.data && <NotificationEditor context={context} settings={notification.data}
          onClose={() => setEditingNotification(false)} onSaved={notification.refresh} />}
        {notification.data && <DataTable rows={notification.data} columns={[
          { key: 'msg_type', label: '事件', render: row => notificationEvents.find(event => event.value === row.msg_type)?.label ??
            (row.msg_type === 'income' ? '收款信息' : row.msg_type === 'updown' ? '设备离线与恢复' : string(row.msg_type)) },
          { key: 'channel', label: '渠道', render: row => row.channel === 1 ? 'Telegram' : row.channel === 0 ? 'Telegram（管理）' : string(row.channel) },
          { key: 'mode', label: '模式', render: notificationMode },
          { key: 'list', label: '指定列表', render: row => ['指定列表', '白名单', '黑名单'].includes(notificationMode(row)) ? string(row.list) || '—' : '—' },
        ]} />}
      </section>
    </div>}
  </>
}

function NotificationEditor({ context, settings, onClose, onSaved }: { context: Context; settings: Row[]; onClose: () => void; onSaved: () => void }) {
  const [event, setEvent] = useState(notificationEvents[0].value)
  const [drafts, setDrafts] = useState<Record<string, { mode: number; list: string }>>({})
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const saved = settings.find(row => row.channel === 1 && row.msg_type === event)
  const supportsList = event === 'device_offline'
  const draft = drafts[event] ?? { mode: !supportsList && saved?.mode === 2 ? 1 : numeric(saved?.mode), list: string(saved?.list) }
  const change = (values: Partial<typeof draft>) => setDrafts(previous => ({ ...previous, [event]: { ...draft, ...values } }))

  async function save(form: FormEvent<HTMLFormElement>) {
    form.preventDefault()
    setBusy(true)
    setError('')
    try {
      const path = '/user/notification/settings'
      const { data = [] } = await request<Row[]>(path, { token: context.token })
      const current = data.filter(row => row.msg_type !== event || row.channel !== 1)
      await request(path, { method: 'PUT', token: context.token, body: [...current, { msg_type: event, channel: 1, mode: draft.mode,
        list: supportsList && draft.mode === 2 ? draft.list.trim() : '' }] })
      onClose()
      onSaved()
    } catch (error) {
      if (error instanceof SessionExpired) context.onExpired(error.message)
      else setError(errorText(error))
    } finally { setBusy(false) }
  }

  return <Dialog title="消息通知设置" busy={busy} onClose={onClose}>
    <form onSubmit={save}>
      <div className="dialog-body form-fields">
        {error && <p role="alert" className="notice wide">{error}</p>}
        <label className="field">事件<select name="msg_type" value={event} disabled={busy} onChange={change => setEvent(change.target.value)}>
          {notificationEvents.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
        </select></label>
        <label className="field">通知范围<select name="mode" value={draft.mode} disabled={busy} onChange={event => change({ mode: Number(event.target.value) })}>
          <option value={0}>关闭</option><option value={1}>{supportsList ? '全部' : '接收'}</option>{supportsList && <option value={2}>指定列表</option>}
        </select></label>
        {supportsList && draft.mode === 2 && <label className="field">指定列表<input name="list" value={draft.list} disabled={busy}
          onChange={event => change({ list: event.target.value })} placeholder="设备组 ID，多个用逗号分隔" /></label>}
      </div>
      <footer className="dialog-footer"><button type="button" className="button" disabled={busy} onClick={onClose}>取消</button>
        <button className="button primary" disabled={busy}>保存</button></footer>
    </form>
  </Dialog>
}

const moneyInput: Field = { key: 'amount', label: '金额（元）', type: 'number', required: true }
const codeInput: Field = { key: 'code', label: '兑换码', required: true }

function PlanEntitlements({ plan }: { plan: Row }) {
  const multiple = Math.max(1, numeric(plan.multiple))
  const duration = plan.type === 'PlanType_Month' ? `月付 · ${multiple * 30} 天`
    : plan.type === 'PlanType_Day' ? `日付 · ${multiple} 天`
    : plan.type === 'PlanType_TrafficPack_CanStacked' ? '叠加流量包 · 无到期时间' : '流量包 · 无到期时间'
  return <dl className="details"><dt>套餐与时长</dt><dd>{duration}</dd>
    <dt>流量额度</dt><dd>{bytes(plan.traffic)}</dd><dt>规则上限</dt><dd>{numeric(plan.max_rules) || '不限'}</dd>
    <dt>限速</dt><dd>{speedLabel(plan.speed_limit)}</dd><dt>IP 上限</dt><dd>{numeric(plan.ip_limit) || '不限'}</dd>
    <dt>连接上限</dt><dd>{numeric(plan.connection_limit) || '不限'}</dd>
  </dl>
}

function PurchasePreview({ plan }: { plan: Row }) {
  const stacked = plan.type === 'PlanType_TrafficPack_CanStacked'
  const expiring = plan.type === 'PlanType_Month' || plan.type === 'PlanType_Day'
  return <div className="section-stack">
    <h3>{string(plan.name)}</h3>
    <dl className="details"><dt>实付金额</dt><dd><strong>¥{string(plan.price)}</strong></dd></dl>
    <PlanEntitlements plan={plan} />
    <p>{stacked ? '将流量包额度加到现有额度，并保留已用流量。' : '将应用新套餐的额度并清零已用流量。'}
      {expiring ? '有效期从当前有效到期时间或今天起延长。' : ' 新套餐无到期时间。'}</p>
    <p>用户组、规则上限及限速等权益将按新套餐更新。</p>
  </div>
}

export function paymentLink(value: unknown) {
  const href = string(object(value).url)
  const url = new URL(href)
  if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password) throw new Error('支付链接无效')
  const returnsHere = url.searchParams.get('return_url') === location.origin + '/console/#/orders'
  return <a className="button primary" href={url.href} target={returnsHere ? '_self' : '_blank'} rel="noopener noreferrer">打开付款页面<ArrowUpRight size={15} /></a>
}

export function Shop({ context }: { context: Context }) {
  const plans = useResource<Row[]>('/user/shop/plan', context)
  const profile = useResource<Row>('/user/info', context)
  const payment = useResource<{ gateways: Row[]; min_deposit: number }>('/user/shop/payment_info', context)
  const operations = useOperations(context)
  const gateways = (payment.data?.gateways ?? []).filter(gateway => gateway.enable)
  function redeem() {
    operations.open({ title: '查看兑换信息', fields: [codeInput], run: async ({ code }) => {
      const { data } = await request<Row>(`/user/shop/redeem?code=${encodeURIComponent(string(code))}`, { token: context.token })
      if (!data || !string(data.price)) throw new Error('无法读取兑换金额')
      operations.setResult(<div className="section-stack"><PurchasePreview plan={data} />
        <button type="button" className="button primary" onClick={() => operations.open({
          title: '确认兑换', description: <PurchasePreview plan={data} />, run: async () => {
            await operations.mutate('/user/shop/redeem', 'POST', { code, expected_price: string(data.price) }); operations.setResult(null); profile.refresh()
          },
        })}>确认兑换</button></div>)
    } })
  }
  return <>
    <PageTitle title="套餐商城" description={profile.data ? `账户余额 ¥${string(profile.data.balance, '0.00')}` : undefined}>
      <button className="button" onClick={() => { plans.refresh(); profile.refresh(); payment.refresh() }}>刷新商城</button>
      <button className="button" onClick={redeem}><Gift size={17} />卡密兑换</button>
      <button className="button" disabled={!gateways.length} onClick={() => operations.open({
        title: '余额充值', description: `最低充值 ¥${payment.data?.min_deposit ?? 0}`, fields: [moneyInput, {
          key: 'gateway_name', label: '支付通道', required: true, options: gateways.map(gateway => ({
            label: `${string(gateway.name)}（手续费 ${numeric(gateway.fee_ratio).toLocaleString('zh-CN', { style: 'percent', maximumFractionDigits: 4 })}）`,
            value: string(gateway.name),
          })),
        }],
        run: async data => operations.setResult(paymentLink(await operations.mutate('/user/shop/deposit?return_to=console', 'POST', data))),
      })}>充值</button>
    </PageTitle>
    {operations.components}
    <LoadState {...plans} />
    {payment.error && <LoadState {...payment} />}
    {payment.data && !gateways.length && <p className="muted">当前没有启用的在线充值通道。</p>}
    {plans.data && <div className="content-grid plan-grid">
      {plans.data.map(plan => <section className="panel-block section-stack" key={string(plan.id)}>
        <ShoppingBag size={23} className="accent" /><h2>{string(plan.name)}</h2><strong className="plan-price">¥{string(plan.price)}</strong>
        {plan.desc != null && <p className="muted announcement">{string(plan.desc)}</p>}
        <PlanEntitlements plan={plan} />
        <button className="button primary" onClick={() => operations.open({ title: '购买套餐',
          description: <PurchasePreview plan={plan} />,
          run: async () => { await operations.mutate('/user/shop/purchase', 'POST', { plan_id: plan.id }); profile.refresh() },
        })}>购买套餐</button>
      </section>)}
      {!plans.data.length && <p className="panel-block muted full-span">暂无上架套餐</p>}
    </div>}
  </>
}

export function Orders({ context }: { context: Context }) {
  const [details, setDetails] = useState<Row | null>(null)
  const query = useListQuery(true, ledgerQuery('order'))
  const data = useResource<Row[]>(`/user/shop/order${query.suffix}`, context)
  const operations = useOperations(context)
  const action = (row: Row, cancel: boolean) => operations.open({
    title: cancel ? '取消订单' : '继续支付', description: `订单 ${string(row.order_no)}`, run: async () => {
      const suffix = encodeURIComponent(string(row.order_no))
      if (cancel) { await operations.mutate(`/user/shop/order/${suffix}/cancel`, 'POST'); data.refresh() }
      else {
        const { data: link } = await request(`/user/shop/get_deposit/${suffix}?return_to=console`, { token: context.token })
        operations.setResult(paymentLink(link))
      }
    },
  })
  return <><PageTitle title="我的订单" description="查看购买、充值与续费记录。" />{operations.components}{query.controls}<LoadState {...data} />
    {details && <Dialog title="订单详情" busy={false} onClose={() => setDetails(null)}>
      <div className="dialog-body"><dl className="details">
        {orderColumns.filter(column => column.key !== 'order_no').map(column => <Fragment key={column.key}>
          <dt>{column.label}</dt><dd>{column.render ? column.render(details) : string(details[column.key]) || '—'}</dd>
        </Fragment>)}
      </dl><CopyText label="订单号" value={string(details.order_no)} /></div>
    </Dialog>}
    {data.data && <DataTable rows={data.data} columns={orderColumns} refresh={data.refresh} page={query.page} size={query.size} total={data.count} onPage={query.changePage}
      actions={row => <><IconAction label="详情" tooltip="订单详情" icon={<Eye size={16} />} onClick={() => setDetails(row)} />
        {isOpenOrder(row) && <><IconAction label="继续支付" icon={<CreditCard size={16} />} onClick={() => action(row, false)} />
          <IconAction label="取消订单" icon={<Ban size={16} />} danger onClick={() => action(row, true)} /></>}</>} />}
  </>
}

export function Affiliate({ context }: { context: Context }) {
  const query = useListQuery(true, ledgerQuery('affiliate'))
  const account = useResource<Row>('/user/info', context)
  const config = useResource<Row>('/user/aff/config', context)
  const logs = useResource<Row[]>(`/user/aff/log${query.suffix}`, context)
  const operations = useOperations(context)
  const code = string(account.data?.invite_code)
  const inviteLink = `${location.origin}/console/#/register/${encodeURIComponent(code)}`
  const rate = Number(config.data?.commission_rate)
  const validRate = Number.isFinite(rate) && rate >= 0 && rate <= 1
  return <><PageTitle title="邀请返佣" description="查看邀请码、佣金余额和返佣记录。">
    <button className="button primary" onClick={() => operations.open({ title: '佣金转入余额', fields: [moneyInput],
      run: async values => { await operations.mutate('/user/aff/deposit', 'POST', values); account.refresh(); logs.refresh() },
    })}>转入余额</button>
  </PageTitle>{operations.components}
    <LoadState {...account} /><LoadState {...config} /><LoadState {...logs} />
    <Metrics items={[
      ['佣金余额', `¥${string(account.data?.aff_balance, '0.00')}`],
      ['返佣比例', validRate ? rate.toLocaleString('zh-CN', { style: 'percent', maximumFractionDigits: 6 }) : '—'],
      ['返佣状态', config.data?.enable ? validRate ? '已开启' : '比例无效，暂停发放' : '未开启'],
    ]} />
    {code && <section className="panel-block section-stack"><h2>邀请链接</h2>
      <CopyText label="邀请链接" value={inviteLink} />
      {config.data?.enable === true && <p className="muted">{config.data.cycle ? '循环返佣按受邀用户每次符合条件的套餐消费计算。' : '首购返佣按受邀用户首次符合条件的套餐消费计算。'}</p>}
    </section>}
    {query.controls}
    {logs.data && <DataTable rows={logs.data} columns={affColumns} total={logs.count} page={query.page} size={query.size} onPage={query.changePage} refresh={logs.refresh} />}
  </>
}
