import { useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight, Eye, EyeOff, RefreshCw } from 'lucide-react'
import { errorText, request, SessionExpired, type Method } from './api'
import { useI18n } from './i18n'
import { Dialog } from './RuleEditor'

export type Context = { token: string; onExpired: (message: string) => void; refreshSiteInfo?: () => void }
export type Row = Record<string, unknown>
export type Column = { key: string; label: string; render?: (row: Row) => ReactNode }
export type Field = {
  key: string; label: string; type?: 'text' | 'secret' | 'number' | 'check' | 'long' | 'json' | 'lines' | 'multi'
  required?: boolean; options?: { label: string; value: string | number }[]; fallback?: unknown
  min?: number; max?: number; step?: number
  placeholder?: string
  showSecret?: boolean; autoComplete?: string
  showWhen?: { key: string; values: string[] }
}

/**
 * Icon-only action trigger used in table rows and toolbars with accessible label and hover tooltip.
 */
export function IconAction({ label, tooltip, icon, danger, disabled, href, onClick }: {
  label: string; tooltip?: string; icon: ReactNode; danger?: boolean; disabled?: boolean; href?: string; onClick?: () => void
}) {
  const tip = tooltip ?? label
  const cls = `icon-button${danger ? ' delete-action' : ''}`
  if (href) return <a className={cls} href={href} aria-label={label} data-tooltip={tip}>{icon}</a>
  return <button type="button" className={cls} disabled={disabled} aria-label={label} data-tooltip={tip} onClick={onClick}>{icon}</button>
}
export type FormSpec = {
  title: string
  fields?: Field[]
  initial?: Row
  description?: ReactNode
  submit?: string
  preview?: (data: Row) => Promise<ReactNode>
  extraFields?: ReactNode
  readExtra?: (form: FormData, values: Row) => Row
  run: (data: Row) => Promise<void>
}

export function string(value: unknown, fallback = '') {
  return typeof value === 'string' || typeof value === 'number' ? String(value) : fallback
}

export function numeric(value: unknown) {
  const number = Number(value)
  return Number.isFinite(number) ? number : 0
}

export function object(value: unknown): Row {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Row : {}
}

export function jsonObject(value: unknown): Row {
  if (typeof value !== 'string' || !value.trim()) return object(value)
  const parsed: unknown = JSON.parse(value)
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) throw new Error('请输入 JSON 对象')
  return parsed as Row
}

export function CopyText({ label, value, multiline = false }: { label: string; value: string; multiline?: boolean }) {
  const [status, setStatus] = useState('')
  return <div className="section-stack">
    <label className="field">{label}
      {multiline
        ? <textarea rows={5} readOnly value={value} onFocus={event => event.target.select()} />
        : <input readOnly value={value} onFocus={event => event.target.select()} />}
    </label>
    <div className="page-actions"><button type="button" className="button compact" onClick={async () => {
      try {
        await navigator.clipboard.writeText(value)
        setStatus('已复制')
      } catch {
        setStatus('请选择文本并手动复制')
      }
    }}>复制{label}</button></div>
    {status && <p role="status" className="muted">{status}</p>}
  </div>
}

export function bytes(value: unknown) {
  const number = numeric(value)
  const unit = number >= 2 ** 40 ? 4 : number >= 2 ** 30 ? 3 : number >= 2 ** 20 ? 2 : number >= 1024 ? 1 : 0
  return `${(number / 1024 ** unit).toLocaleString('zh-CN', { maximumFractionDigits: 2 })} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][unit]}`
}

export function speedLabel(value: unknown) {
  const rate = numeric(value)
  return rate > 0 ? `${(rate * 8 / 1_000_000).toLocaleString('zh-CN', { maximumFractionDigits: 6 })} Mbps` : '不限'
}

export function date(value: unknown) {
  if (!value) return '—'
  const time = new Date(typeof value === 'number' ? value * 1000 : string(value))
  return Number.isNaN(time.valueOf()) ? '—' : time.toLocaleString('zh-CN', { hour12: false })
}

export function useResource<T>(path: string | null, { token, onExpired }: Context) {
  const [sequence, setSequence] = useState(0)
  const [result, setResult] = useState<{ key: string; data?: T; count?: number; error?: string } | null>(null)
  const key = JSON.stringify([path, sequence])
  useEffect(() => {
    if (!path) return
    const requestScope = new AbortController()
    request<T>(path, { token, signal: requestScope.signal }).then(reply => {
      if (!requestScope.signal.aborted) setResult({ key, data: reply.data, count: reply.count })
    }).catch(error => {
      if (requestScope.signal.aborted) return
      if (error instanceof SessionExpired) onExpired(error.message)
      else setResult({ key, error: errorText(error) })
    })
    return () => requestScope.abort()
  }, [path, token, key, onExpired])
  return { ...(result?.key === key ? result : {}), loading: !!path && result?.key !== key, refresh: () => setSequence(value => value + 1) }
}

export function PageTitle({ title, description, children }: { title: string; description?: string; children?: ReactNode }) {
  const { t } = useI18n()
  return <div className="page-heading">
    <div><h1>{t(title)}</h1>{description && <p>{t(description)}</p>}</div>
    {children && <div className="page-actions">{children}</div>}
  </div>
}

export function LoadState({ loading, error, refresh }: { loading: boolean; error?: string; refresh: () => void }) {
  if (loading) return <p className="panel-block muted" role="status">正在加载…</p>
  if (!error) return null
  return <div className="notice lookup-error" role="alert"><span>{error}</span><button className="button compact" onClick={refresh}>重试</button></div>
}

function RevealablePassword({ field, value, disabled }: { field: Field; value: unknown; disabled: boolean }) {
  const [visible, setVisible] = useState(false)
  const action = `${visible ? '隐藏' : '显示'}${field.label}`
  return <span className="password-field">
    <input name={field.key} type={visible ? 'text' : 'password'} disabled={disabled}
      defaultValue={string(value)} autoComplete={field.autoComplete ?? 'new-password'} required={field.required} />
    <button className="icon-button" type="button" disabled={disabled} aria-label={action} data-tooltip={action}
      onClick={event => { event.preventDefault(); setVisible(!visible) }}>
      {visible ? <EyeOff size={17} /> : <Eye size={17} />}
    </button>
  </span>
}

export function FieldInputs({ fields, initial = {} }: { fields: Field[]; initial?: Row }) {
  const [changes, setChanges] = useState<Record<string, string>>({})
  return <div className="form-fields">{fields.map(field => {
    const { key, label, required, options, type, fallback, showWhen } = field
    const value = initial[key] ?? fallback
    const source = showWhen && fields.find(item => item.key === showWhen.key)
    const hidden = !!(showWhen && source && !showWhen.values.includes(changes[source.key] ?? string(initial[source.key] ?? source.fallback)))
    if (type === 'multi') {
      const selected = string(value).split(',').map(item => item.trim()).filter(Boolean)
      const choices = [...(options ?? [])]
      for (const item of selected) if (!choices.some(option => String(option.value) === item)) choices.push({ label: item, value: item })
      return <fieldset className="wide option-list" key={key}><legend>{label}</legend>{choices.map(choice => <label key={choice.value}>
        <input type="checkbox" name={key} value={choice.value} defaultChecked={selected.includes(String(choice.value))} />{choice.label}
      </label>)}</fieldset>
    }
    return <label key={key} className={`field ${['json', 'long', 'lines'].includes(type ?? '') ? 'wide' : ''}`} style={hidden ? { display: 'none' } : undefined}>
      <span>{label}</span>
      {options ? <select name={key} disabled={hidden} required={required} defaultValue={string(value)} onChange={event => {
        if (fields.some(item => item.showWhen?.key === key)) {
          const value = event.target.value
          setChanges(previous => ({ ...previous, [key]: value }))
        }
      }}>
        <option value="">请选择</option>
        {options.map(({ label, value }) => <option value={value} key={value}>{label}</option>)}
      </select> : type === 'check' ? <input name={key} type="checkbox" defaultChecked={value === true || value === 1} />
        : type === 'long' || type === 'json' || type === 'lines' ? <textarea name={key} rows={type === 'json' ? 6 : 3}
          defaultValue={type === 'json' && typeof value === 'object' ? JSON.stringify(value, null, 2) : Array.isArray(value) ? value.join('\n') : string(value)} required={required} />
        : type === 'secret' && field.showSecret ? <RevealablePassword field={field} value={value} disabled={hidden} />
        : <input name={key} disabled={hidden} type={type === 'secret' ? 'password' : type === 'number' ? 'number' : 'text'}
          step={type === 'number' ? field.step ?? 'any' : undefined} min={field.min} max={field.max} placeholder={field.placeholder}
          defaultValue={string(value)} autoComplete={type === 'secret' ? 'new-password' : undefined} required={required} />}
    </label>
  })}</div>
}

export function readFields(form: FormData, fields: Field[]) {
  const values: Row = {}
  for (const { key, type } of fields) {
    const value = string(form.get(key))
    if (type === 'multi') values[key] = form.getAll(key).join(',')
    else if (type === 'check') values[key] = form.has(key)
    else if (type === 'number' && value !== '') values[key] = Number(value)
    else if (type === 'lines') values[key] = value.split('\n').map(line => line.trim()).filter(Boolean)
    else if (type === 'json' && value.trim()) {
      try { values[key] = JSON.parse(value) } catch { throw new Error('配置内容必须是有效的 JSON') }
    } else if (type !== 'number') values[key] = value
  }
  return values
}

export function OperationDialog({ spec, onClose, onExpired }: { spec: FormSpec; onClose: () => void; onExpired: Context['onExpired'] }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [preview, setPreview] = useState<{ values: Row; content: ReactNode } | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      const form = new FormData(event.currentTarget)
      const fields = preview ? {} : readFields(form, spec.fields ?? [])
      const values = preview?.values ?? (spec.readExtra ? spec.readExtra(form, fields) : fields)
      if (spec.preview && !preview) {
        setPreview({ values, content: await spec.preview(values) })
        return
      }
      await spec.run(values)
      onClose()
    } catch (error) {
      if (error instanceof SessionExpired) onExpired(error.message)
      else setError(errorText(error))
    } finally {
      setBusy(false)
    }
  }

  return <Dialog title={spec.title} busy={busy} onClose={onClose}>
    <form onSubmit={submit}>
      <div className="dialog-body">
        {typeof spec.description === 'string' ? <p>{spec.description}</p> : spec.description}
        {error && <p className="notice" role="alert">{error}</p>}
        {preview?.content}
        {spec.fields && <div hidden={!!preview}><FieldInputs fields={spec.fields} initial={spec.initial} /></div>}
        {spec.extraFields && <div hidden={!!preview}>{spec.extraFields}</div>}
      </div>
      <footer className="dialog-footer">
        <button className="button" type="button" disabled={busy} onClick={onClose}>取消</button>
        {preview && <button className="button" type="button" disabled={busy} onClick={() => { setPreview(null); setError('') }}>返回修改</button>}
        <button className="button primary" disabled={busy}>{busy ? '提交中…' : spec.preview && !preview ? '预览' : spec.submit ?? '确认'}</button>
      </footer>
    </form>
  </Dialog>
}

export function useOperations(context: Context) {
  const [active, open] = useState<FormSpec | null>(null)
  const [notice, setNotice] = useState('')
  const [result, setResult] = useState<ReactNode>(null)
  const mutate = async (path: string, method: Method, body?: unknown) => {
    const reply = await request<unknown>(path, { token: context.token, method, body })
    setNotice(reply.msg && reply.msg !== 'ok' ? reply.msg : '操作成功')
    return reply.data
  }
  const components = <>
    {notice && <p className="notice positive" role="status">{notice}</p>}
    {result && <div className="panel-block">{result}</div>}
    {active && <OperationDialog spec={active} onClose={() => open(null)} onExpired={context.onExpired} />}
  </>
  return { open, mutate, setResult, components }
}

function display(value: unknown): string {
  if (typeof value === 'boolean') return value ? '是' : '否'
  return string(value, '—') || '—'
}

export function DataTable({ columns, rows, actions, refresh, total, page, size = 20, onPage, header }: {
  columns: Column[]; rows: Row[]; actions?: (row: Row) => ReactNode
  refresh?: () => void; total?: number; page?: number; size?: number; onPage?: (page: number) => void
  header?: ReactNode
}) {
  const pageCount = Math.max(1, Math.ceil((total ?? rows.length) / size))
  return <section className="rules-panel resource-table">
    {(header || refresh) && <div className="panel-toolbar">
      <div className="page-actions">{header}</div>
      {refresh && <button type="button" className="icon-button bordered" aria-label="刷新列表" data-tooltip="刷新列表" onClick={refresh}><RefreshCw size={17} /></button>}
    </div>}
    <div className="table-wrap" tabIndex={0} role="region" aria-label="数据列表">
      <table role="table">
        <thead role="rowgroup"><tr role="row">{columns.map(column => <th key={column.key} role="columnheader" scope="col">{column.label}</th>)}
          {actions && <th className="align-right" role="columnheader" scope="col">操作</th>}</tr></thead>
        <tbody role="rowgroup">{rows.map((row, index) => <tr className="resource-row" role="row" key={string(row.id ?? row.order_no, String(index))}>
          {columns.map(column => <td key={column.key} role="cell" data-label={column.label}>{column.render ? column.render(row) : display(row[column.key])}</td>)}
          {actions && <td className="resource-actions" role="cell"><div className="row-actions">{actions(row)}</div></td>}</tr>)}
          {rows.length === 0 && <tr className="message-row" role="row"><td role="cell" colSpan={columns.length + Number(!!actions)} className="resource-empty">暂无记录</td></tr>}
        </tbody>
      </table>
    </div>
    <footer className="table-footer"><span>共 <strong>{total ?? rows.length}</strong> 条记录</span>
      {page !== undefined && onPage && <div className="pagination">
        <button type="button" className="icon-button bordered" aria-label="上一页" data-tooltip="上一页" disabled={page <= 1} onClick={() => onPage(page - 1)}><ChevronLeft size={17} /></button>
        <span>{page} / {pageCount}</span>
        <button type="button" className="icon-button bordered" aria-label="下一页" data-tooltip="下一页" disabled={page >= pageCount} onClick={() => onPage(page + 1)}><ChevronRight size={17} /></button>
      </div>}
    </footer>
  </section>
}

export function Metrics({ items }: { items: [string, ReactNode][] }) {
  return <div className="summary page-metrics">{items.map(([label, value]) => <div className="metric" key={label}>
    <div><span className="metric-label">{label}</span><strong className="digits">{value}</strong></div>
  </div>)}</div>
}
