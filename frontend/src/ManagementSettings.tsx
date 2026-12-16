import { useState, type FormEvent, type ReactNode } from 'react'
import { ArrowDown, ArrowUp, Pencil, Trash2 } from 'lucide-react'
import {
  bytes, DataTable, date, IconAction, jsonObject, LoadState, numeric, object, string, useOperations, useResource,
  type Context, type Field, type Row,
} from './PageParts'

type ConfigEditorProps = { context: Context; initial: Row; save: (values: Row) => void }

function StructuredConfig({ context, name, title, editor }: {
  context: Context; name: string; title: string; editor: (props: ConfigEditorProps) => ReactNode
}) {
  const path = `/admin/kv/${name}`
  const config = useResource<string>(path, context)
  const operations = useOperations(context)
  const [advanced, setAdvanced] = useState(false)
  let initial: Row | undefined
  try { initial = jsonObject(config.data) } catch { /* Offer the raw editor so legacy JSON can be corrected. */ }
  function save(values: Row) {
    operations.open({ title: `保存${title}`, run: async () => {
      await operations.mutate(path, 'PUT', values)
      config.refresh()
    } })
  }
  function saveJSON(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const raw = string(new FormData(event.currentTarget).get('config'))
    operations.open({ title: `保存${title}`, run: async () => {
      await operations.mutate(path, 'PUT', jsonObject(raw))
      config.refresh()
    } })
  }
  return <section className="panel-block section-stack">
    <div className="section-heading"><h2>{title}</h2>
      {initial && <button type="button" className="button compact" onClick={() => setAdvanced(!advanced)}>{advanced ? '表单' : '编辑 JSON'}</button>}
    </div>
    {operations.components}<LoadState {...config} />
    {!config.loading && !config.error && (advanced || !initial
      ? <form className="section-stack" onSubmit={saveJSON}>
        <label className="field">配置 JSON<textarea name="config" rows={8} defaultValue={string(config.data, '{}')} required /></label>
        <div><button className="button primary">保存</button></div>
      </form>
      : editor({ context, initial, save }))}
  </section>
}

const gatewayTypes = [
  { value: 'epay', label: 'ePay' }, { value: 'epusdt', label: 'EPUSDT' }, { value: 'cyber', label: 'Cyber' },
]
const fee = (value: unknown) => numeric(value).toLocaleString('zh-CN', { style: 'percent', maximumFractionDigits: 4 })

function PaymentEditor({ context, initial, save }: ConfigEditorProps) {
  const [gateways, setGateways] = useState<Row[]>(() => Array.isArray(initial.gateways) ? initial.gateways.map(object) : [])
  const operations = useOperations(context)
  const saveGateways = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const minimum = Number(new FormData(event.currentTarget).get('min_deposit'))
    save({ ...initial, min_deposit: minimum, gateways })
  }
  function edit(index: number) {
    const gateway = gateways[index] ?? { type: 'epay', enable: false, fee_ratio: 0 }
    const type = string(gateway.type)
    const fields: Field[] = [
      { key: 'name', label: '通道名称', required: true }, { key: 'enable', label: '启用', type: 'check' },
      { key: 'type', label: '通道类型', required: true, options: gatewayTypes.some(item => item.value === type) || !type
        ? gatewayTypes : [...gatewayTypes, { value: type, label: type }] },
      { key: 'url', label: '支付网关 URL' }, { key: 'pid', label: '商户 ID（ePay 必填，EPUSDT 留空）' },
      { key: 'secret', label: '商户密钥 / API Token', type: 'secret' }, { key: 'callback_host', label: '回调站点 URL' },
      { key: 'fee_ratio', label: '手续费比例（0.02 表示 2%）', type: 'number', required: true },
    ]
    operations.open({ title: index < 0 ? '添加支付通道' : '编辑支付通道', initial: gateway, fields, submit: '应用', run: async values => {
      const name = string(values.name).trim()
      if (!name) throw new Error('请输入通道名称')
      if (gateways.some((gateway, i) => i !== index && gateway.name === name)) throw new Error('通道名称已存在')
      if (numeric(values.fee_ratio) < 0 || !Number.isFinite(values.fee_ratio)) throw new Error('手续费比例必须为非负数')
      if (values.enable && !['epay', 'epusdt'].includes(string(values.type))) throw new Error('当前收单服务支持启用 ePay 或 EPUSDT 通道')
      if (values.enable) {
        if (values.type === 'epay' && !string(values.pid).trim()) throw new Error('ePay 通道请输入商户 ID（PID）')
        if (!string(values.secret).trim()) throw new Error('请输入商户密钥 / API Token')
        for (const value of [values.url, values.callback_host]) {
          let url: URL
          try { url = new URL(string(value)) } catch { throw new Error('请输入有效的网关及回调站点 URL') }
          if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) throw new Error('网关及回调站点须使用不带参数的 HTTP(S) URL')
        }
        if (new URL(string(values.url)).pathname.startsWith('/api/')) throw new Error('请填写支付站点地址或收银台入口')
      }
      const updated = { ...gateway, ...values, name }
      setGateways(current => index < 0 ? [...current, updated] : current.map((row, i) => i === index ? updated : row))
    } })
  }
  function move(index: number, offset: number) {
    setGateways(current => {
      const next = [...current]
      const [value] = next.splice(index, 1)
      next.splice(index + offset, 0, value)
      return next
    })
  }
  return <>
    {operations.components}
    <form className="section-stack" onSubmit={saveGateways}>
      <label className="field">最低充值（元）<input name="min_deposit" type="number" min={0} step="0.01" defaultValue={numeric(initial.min_deposit)} required /></label>
      <div><button type="button" className="button" onClick={() => edit(-1)}>添加支付通道</button></div>
      <DataTable rows={gateways.map((gateway, index) => ({ ...gateway, index }))} columns={[
        { key: 'name', label: '通道名称' }, { key: 'type', label: '类型' }, { key: 'enable', label: '启用' },
        { key: 'fee_ratio', label: '手续费', render: row => fee(row.fee_ratio) },
      ]} actions={row => {
        const index = numeric(row.index)
        return <>
          <IconAction label="编辑" icon={<Pencil size={16} />} onClick={() => edit(index)} />
          <IconAction label="上移" icon={<ArrowUp size={16} />} disabled={!index} onClick={() => move(index, -1)} />
          <IconAction label="下移" icon={<ArrowDown size={16} />} disabled={index === gateways.length - 1} onClick={() => move(index, 1)} />
          <IconAction label="删除" tooltip="移除通道" icon={<Trash2 size={16} />} danger onClick={() => operations.open({ title: '移除支付通道', description: string(row.name),
            run: async () => setGateways(current => current.filter((_, i) => i !== index)),
          })} />
        </>
      }} />
      <div><button className="button primary">保存支付设置</button></div>
    </form>
  </>
}

export function PaymentSettings({ context }: { context: Context }) {
  return <StructuredConfig context={context} name="payment_info" title="在线支付" editor={props => <PaymentEditor {...props} />} />
}

const durationFields = [
  { enable: 'enable_offline_node_time', key: 'offline_node_time', label: '离线宽限期', fallback: 20 },
  { enable: 'enable_offline_node_retention_time', key: 'offline_node_retention_time', label: '离线保留期', fallback: 86400 },
]

function PolicyFields({ policy, change }: { policy: Row; change: (values: Row) => void }) {
  return <div className="form-fields">{durationFields.map(field => <div className="section-stack" key={field.key}>
    <label className="field"><span>启用{field.label}</span><input type="checkbox" checked={policy[field.enable] === true}
      onChange={event => change({ [field.enable]: event.target.checked })} /></label>
    <label className="field">{field.label}（秒）<input type="number" min={1} max={9_223_372_035} step={1} required={policy[field.enable] === true}
      disabled={policy[field.enable] !== true} value={string(policy[field.key], String(field.fallback))}
      onChange={event => change({ [field.key]: event.target.value === '' ? '' : Number(event.target.value) })} /></label>
  </div>)}</div>
}

function OfflineEditor({ context, initial, save }: ConfigEditorProps) {
  const devices = useResource<Row[]>('/admin/devicegroup', context)
  const [defaults, setDefaults] = useState<Row>(() => object(initial.default))
  const [overrides, setOverrides] = useState<Row>(() => object(initial.groups))
  const [group, setGroup] = useState('')
  const [selectGroup, setSelectGroup] = useState('')
  const [error, setError] = useState('')
  const groupIds = Object.keys(overrides)
  const choices = (devices.data ?? []).filter(device => !(string(device.id) in overrides))
  const groupName = (id: string) => `${string(devices.data?.find(device => string(device.id) === id)?.name, '设备组')} #${id}`

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    for (const [id, policy] of [['', defaults] as const, ...Object.entries(overrides)]) {
      for (const field of durationFields) {
        const entry = object(policy)
        const seconds = entry[field.key] ?? field.fallback
        if (entry[field.enable] === true && (typeof seconds !== 'number' || !Number.isInteger(seconds) || seconds < 1 || seconds > 9_223_372_035)) {
          setError(`请检查${id ? groupName(id) : '全局默认'}的${field.label}`)
          if (id) setGroup(id)
          return
        }
      }
    }
    if (defaults.enable_offline_node_time === true && defaults.enable_offline_node_retention_time === true &&
      numeric(defaults.offline_node_retention_time ?? durationFields[1].fallback) <= numeric(defaults.offline_node_time ?? durationFields[0].fallback)) {
      setError('全局离线保留期必须大于离线宽限期')
      return
    }
    setError('')
    const complete = (policy: Row) => {
      const values = { ...policy }
      for (const field of durationFields) {
        values[field.enable] = values[field.enable] === true
        values[field.key] = typeof values[field.key] === 'number' ? values[field.key] : field.fallback
      }
      return values
    }
    save({ ...initial, default: complete(defaults), groups: Object.fromEntries(Object.entries(overrides).map(([id, policy]) => [id, complete(object(policy))])) })
  }
  return <form className="section-stack" onSubmit={submit}>
    <p className="muted">设备组未启用的项目继承全局设置。全局未启用时，使用服务端配置。</p>
    <h3>全局默认设置</h3><PolicyFields policy={defaults} change={values => setDefaults(current => ({ ...current, ...values }))} />
    <h3>设备组覆盖设置</h3><LoadState {...devices} />
    <div className="page-actions">
      <label className="field">选择设备组<select value={selectGroup} onChange={event => setSelectGroup(event.target.value)}><option value="">请选择</option>
        {choices.map(device => <option key={string(device.id)} value={string(device.id)}>{groupName(string(device.id))}</option>)}
      </select></label>
      <button type="button" className="button" disabled={!selectGroup} onClick={() => {
        setOverrides(current => ({ ...current, [selectGroup]: {} })); setGroup(selectGroup); setSelectGroup('')
      }}>添加覆盖</button>
    </div>
    {!!groupIds.length && <label className="field">编辑覆盖<select value={group} onChange={event => setGroup(event.target.value)}><option value="">请选择</option>
      {groupIds.map(id => <option key={id} value={id}>{groupName(id)}</option>)}
    </select></label>}
    {group && <>
      <PolicyFields policy={object(overrides[group])} change={values => setOverrides(current => ({ ...current, [group]: { ...object(current[group]), ...values } }))} />
      <div><button type="button" className="button danger" onClick={() => {
        setOverrides(current => Object.fromEntries(Object.entries(current).filter(([id]) => id !== group))); setGroup('')
      }}>移除覆盖</button></div>
    </>}
    {error && <p role="alert" className="notice">{error}</p>}
    <div><button className="button primary">保存离线设置</button></div>
  </form>
}

export function OfflineNotificationSettings({ context }: { context: Context }) {
  return <StructuredConfig context={context} name="device-offline-notify-config" title="节点离线通知" editor={props => <OfflineEditor {...props} />} />
}

function BackupEditor({ context, initial, save }: ConfigEditorProps) {
  const backups = useResource<{ backup_dir?: string; files?: Row[]; last_backup_time?: number; last_backup_file?: string; last_error?: string }>('/admin/backup/list', context)
  const operations = useOperations(context)
  const [enable, setEnable] = useState(initial.enable === true)
  const [intervalHours, setIntervalHours] = useState(numeric(initial.interval_hours) || 24)
  const [keepCount, setKeepCount] = useState(numeric(initial.keep_count) || 7)
  const [backupDir, setBackupDir] = useState(string(initial.backup_dir))

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    save({ ...initial, enable, interval_hours: Math.max(1, Math.round(intervalHours)), keep_count: Math.max(1, Math.round(keepCount)), backup_dir: backupDir.trim() })
  }

  return <>
    {operations.components}
    <form className="section-stack" onSubmit={submit}>
      <label className="field"><span>启用定时自动热备（SQLite）</span><input type="checkbox" checked={enable} onChange={e => setEnable(e.target.checked)} /></label>
      <div className="form-fields">
        <label className="field">备份间隔（小时）<input type="number" min={1} max={720} value={intervalHours} onChange={e => setIntervalHours(Number(e.target.value))} required /></label>
        <label className="field">保留份数<input type="number" min={1} max={100} value={keepCount} onChange={e => setKeepCount(Number(e.target.value))} required /></label>
      </div>
      <label className="field">备份目录（留空则使用数据库同级 backups/ 目录）<input value={backupDir} onChange={e => setBackupDir(e.target.value)} placeholder="/opt/hyperrelay/data/backups" /></label>
      <div className="page-actions">
        <button className="button primary">保存备份设置</button>
        <button type="button" className="button" onClick={() => operations.open({
          title: '立即执行数据库热备',
          description: '使用 SQLite VACUUM INTO 执行一致性在线热备，不会中断转发业务。',
          run: async () => {
            await operations.mutate('/admin/backup/now', 'POST')
            backups.refresh()
          },
        })}>立即热备</button>
      </div>
    </form>
    <LoadState {...backups} />
    {backups.data && <div className="section-stack">
      <p className="muted">备份目录：{string(backups.data.backup_dir, '—')}{backups.data.last_backup_file ? ` · 最近备份：${string(backups.data.last_backup_file)} (${date(backups.data.last_backup_time)})` : ''}</p>
      {backups.data.last_error && <p className="notice" role="alert">{string(backups.data.last_error)}</p>}
      <DataTable rows={backups.data.files ?? []} columns={[
        { key: 'name', label: '备份文件' },
        { key: 'size', label: '大小', render: row => bytes(row.size) },
        { key: 'modified_at', label: '备份时间', render: row => date(row.modified_at) },
      ]} />
    </div>}
  </>
}

export function BackupSettings({ context }: { context: Context }) {
  return <StructuredConfig context={context} name="auto_backup_config" title="自动定时备份" editor={props => <BackupEditor {...props} />} />
}

function MetricsEditor({ initial, save }: ConfigEditorProps) {
  const [enable, setEnable] = useState(initial.enable === true)
  const [token, setToken] = useState(string(initial.token))

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    save({ ...initial, enable, token: token.trim() })
  }

  function genToken() {
    const raw = Array.from(crypto.getRandomValues(new Uint8Array(24)), b => b.toString(16).padStart(2, '0')).join('')
    setToken(raw)
  }

  return <form className="section-stack" onSubmit={submit}>
    <label className="field"><span>启用 Prometheus /metrics 导出</span><input type="checkbox" checked={enable} onChange={e => setEnable(e.target.checked)} /></label>
    <label className="field">访问令牌（Bearer Token，必填）<input value={token} onChange={e => setToken(e.target.value)} placeholder="点击下方按钮生成强随机令牌" /></label>
    <p className="muted">开启后可通过 <code>GET {location.origin}/metrics</code>（携带请求头 <code>Authorization: Bearer &lt;token&gt;</code>）接入 Prometheus / Grafana。</p>
    <div className="page-actions">
      <button type="button" className="button" onClick={genToken}>生成随机令牌</button>
      <button className="button primary">保存监控设置</button>
    </div>
  </form>
}

export function MetricsSettings({ context }: { context: Context }) {
  return <StructuredConfig context={context} name="metrics_config" title="Prometheus 监控指标" editor={props => <MetricsEditor {...props} />} />
}
