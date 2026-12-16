import { useState, type FormEvent, type ReactNode } from 'react'
import {
  ArrowUpDown, BadgePercent, CheckCircle2, Ellipsis, KeyRound, Package, Pencil, Plus, RefreshCw, ShieldOff, Trash2,
} from 'lucide-react'
import { request } from './api'
import {
  bytes, CopyText, DataTable, date, FieldInputs, IconAction, jsonObject, LoadState, Metrics, numeric, object, PageTitle, readFields, speedLabel, string,
  useOperations, useResource, type Column, type Context, type Field, type FormSpec, type Row,
} from './PageParts'
import { affColumns, isOpenOrder, ledgerOwnerColumn, ledgerQuery, orderColumns } from './LedgerLists'
import { BackupSettings, MetricsSettings, OfflineNotificationSettings, PaymentSettings } from './ManagementSettings'
import { useListQuery, type ListQuerySpec } from './ListQuery'
import { Announcement } from './Announcement'
import { ruleTuningFields } from './Rules'
import { ruleStatus } from './ruleConfig'
import type { Rule } from './api'

const number = (key: string, label: string, required = false): Field => ({ key, label, type: 'number', required })
const check = (key: string, label: string): Field => ({ key, label, type: 'check' })
const name: Field = { key: 'name', label: '名称', required: true }
const note: Field = { key: 'note', label: '备注', type: 'long' }
const orderFields = [
  number('uid', '用户 ID', true), number('amount', '调整金额（元）', true),
  { key: 'message', label: '说明', required: true },
]
const nonnegativeInteger = (key: string, label: string): Field => ({ ...number(key, label), min: 0, step: 1 })
const limits = [nonnegativeInteger('max_rules', '规则上限'), nonnegativeInteger('speed_limit', '限速（B/s）'),
  nonnegativeInteger('ip_limit', 'IP 上限'), nonnegativeInteger('connection_limit', '连接上限')]
const GIB = 1024 ** 3
const bytesToGB = (value: unknown) => {
  const n = numeric(value)
  return n > 0 ? Number((n / GIB).toFixed(10)) : 0
}
function resolveQuotaBytes(input: unknown, originalBytes?: unknown): number {
  if (input === '' || input === undefined || input === null) return 0
  if (typeof input !== 'number' || !Number.isFinite(input) || input < 0) throw new Error('流量额度必须是非负数字')
  if (originalBytes !== undefined && input === bytesToGB(originalBytes)) return Math.max(0, Math.round(numeric(originalBytes)))
  return Math.round(input * GIB)
}
const quotaGB = (key: string, label: string): Field => ({ ...number(key, label), min: 0 })

const commissionPercent: Field = { ...number('rate', '返佣比例（%）', true), min: 0, max: 100 }
const asCommissionPercent = (value: unknown) => Number((numeric(value) * 100).toFixed(8))

function commissionRate(value: unknown): string {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0 || value > 100) throw new Error('返佣比例必须在 0% 至 100% 之间')
  return String(value / 100)
}

export function AdminDashboard({ context }: { context: Context }) {
  const [day, setDay] = useState('all')
  const stats = useResource<Row>('/admin/statistic', context)
  const system = useResource<Row>('/system/info', context)
  const queue = useResource<Row>('/system/info/queue', context)
  const relVer = string(system.data?.release_version)
  const verLabel = system.data
    ? `Master ${relVer && relVer !== 'dev' ? `${relVer} (${string(system.data.version)})` : string(system.data.version)}`
    : undefined
  return <><PageTitle title="管理概览" description={verLabel}>
    <button type="button" className="button" onClick={() => { stats.refresh(); system.refresh(); queue.refresh() }}>刷新数据</button>
    <a className="button" href="#/nodes">查看节点探针</a>
    <a className="button" href="#/admin/audit_logs">查看审计日志</a>
  </PageTitle>
    <LoadState {...stats} /><LoadState {...system} />
    {stats.data && <>
      <Metrics items={[
        ['用户总数', numeric(stats.data.total_users)], ['节点总数', numeric(stats.data.total_nodes)], ['转发规则', numeric(stats.data.total_rules)],
        ['今日汇总流量', bytes(stats.data.total_traffic_today)], ['昨日汇总流量', bytes(stats.data.total_traffic_yesterday)],
        ['今日收入', `¥${numeric(stats.data.income_today).toFixed(2)}`], ['昨日充值', `¥${numeric(stats.data.income_yesterday).toFixed(2)}`],
        ['本月收入', `¥${numeric(stats.data.income_this_month).toFixed(2)}`],
        ['上月收入', `¥${numeric(stats.data.income_last_month).toFixed(2)}`],
      ]} />
      <label className="field rank-period">流量排行时段
        <select value={day} onChange={event => setDay(event.target.value)}><option value="all">今日与昨日</option>
          <option value="today">今日</option><option value="yesterday">昨日</option></select>
      </label>
      <div className="content-grid">
        {(day === 'all' ? ['today', 'yesterday'] : [day]).flatMap(period => ['user', 'node'].map(kind => {
          const rows = (stats.data?.[`${kind}_traffic_rank_${period}`] ?? []) as Row[]
          const peak = Math.max(1, ...rows.map(row => numeric(row.traffic)))
          return <section className="panel-block section-stack" key={`${period}-${kind}`}>
            <h2>{`${kind === 'user' ? '用户' : '节点'}${period === 'today' ? '今日' : '昨日'}${kind === 'user' ? '计费' : '实测'}流量排行`}</h2>
            <DataTable rows={rows} columns={[
              { key: 'name', label: '名称', render: row => string(row.username ?? row.name ?? row.uid ?? row.gid, '—') },
              { key: 'traffic', label: '流量', render: row => <div className="traffic-rank-value"><span>{bytes(row.traffic)}</span>
                <meter value={Math.max(0, numeric(row.traffic))} max={peak} aria-label={`流量 ${bytes(row.traffic)}`} /></div> },
            ]} />
          </section>
        }))}
      </div>
    </>}
    <section className="panel-block section-stack"><h2>任务队列</h2><LoadState {...queue} />
      {queue.data && (queue.data.disabled ? <p className="muted">队列已关闭</p>
        : <dl className="details">{Object.entries(queue.data).filter(([key]) => key !== 'disabled')
          .map(([key, value]) => <div className="detail-pair" key={key}><dt>{key}</dt><dd>{string(value, '—')}</dd></div>)}</dl>)}
    </section>
  </>
}

type ListAction = {
  label: string; icon?: ReactNode; danger?: boolean
  form: (row?: Row) => { path: string; method: 'GET' | 'POST' | 'PUT' | 'DELETE'; fields?: Field[]; initial?: Row
    description?: string; body?: (data: Row, row?: Row) => unknown; preview?: FormSpec['preview']
    renderResult?: (data: unknown) => ReactNode }
  show?: (row: Row) => boolean
  disabled?: boolean
}
type ListSpec = {
  title: string; path: string; columns: Column[]; fields?: Field[]; createFields?: Field[]; createLabel?: string
  paged?: boolean; query?: ListQuerySpec; delete?: boolean; sort?: boolean; loadingOptions?: boolean
  optionalColumns?: string[]; description?: string; deleteHelp?: string
  toInitial?: (row?: Row) => Row | undefined
  toBody?: (data: Row, row?: Row) => Row
  rowActions?: ListAction[]; actions?: ListAction[]
}

function ManagedList({ context, spec, extraActions }: { context: Context; spec: ListSpec; extraActions?: ReactNode }) {
  const [selected, setSelected] = useState<number[]>([])
  const [hidden, setHidden] = useState(() => spec.optionalColumns ?? [])
  const query = useListQuery(!!spec.paged, spec.query, () => setSelected([]))
  const operations = useOperations(context)
  const resource = useResource<Row[]>(spec.path + query.suffix, context)
  const deleteRows = (ids: number[], description: string) => operations.open({
    title: '删除记录', description: spec.deleteHelp ? `${description} ${spec.deleteHelp}` : description,
    run: async () => {
      await operations.mutate(spec.path, 'DELETE', { ids })
      setSelected(current => current.filter(id => !ids.includes(id)))
      if (query.page > 1 && resource.data?.every(row => ids.includes(numeric(row.id)))) query.changePage(query.page - 1)
      resource.refresh()
    },
  })
  const submit = (fields: Field[], row?: Row) => operations.open({
    title: row ? `编辑${spec.title}` : spec.createLabel ?? `新建${spec.title}`,
    fields, initial: spec.toInitial ? spec.toInitial(row) : row, submit: '保存',
    run: async data => {
      const payload = spec.toBody ? spec.toBody(data, row) : data
      await operations.mutate(row ? `${spec.path}/${row.id}` : spec.path, row ? 'POST' : 'PUT', payload)
      resource.refresh()
    },
  })
  function runAction(action: ListAction, row?: Row) {
    const form = action.form(row)
    operations.open({ title: action.label, fields: form.fields, initial: form.initial, description: form.description, preview: form.preview,
      run: async values => {
        const result = await operations.mutate(form.path, form.method, form.method === 'GET' ? undefined : form.body?.(values, row) ?? values)
        if (form.renderResult) operations.setResult(form.renderResult(result))
        else if (form.method === 'GET') operations.setResult(<div className="section-stack"><h2>{action.label}</h2><pre className="result-text">{JSON.stringify(result, null, 2)}</pre></div>)
        else resource.refresh()
      },
    })
  }
  const creates = spec.createFields ?? spec.fields
  const visible = spec.columns.filter(column => !hidden.includes(column.key))
  const columns = spec.delete ? [{
    key: 'select', label: '选择', render: (row: Row) => {
      const id = numeric(row.id)
      return <input type="checkbox" aria-label={`选择记录 ${id}`} checked={selected.includes(id)}
        onChange={event => setSelected(current => event.target.checked ? [...current, id] : current.filter(value => value !== id))} />
    },
  }, ...visible] : visible
  return <><PageTitle title={spec.title} description={spec.description}>
    {extraActions}
    {spec.actions?.map(action => <button key={action.label} className="button" disabled={action.disabled} onClick={() => runAction(action)}>{action.label}</button>)}
    {creates && <button className="button primary" disabled={spec.loadingOptions && !spec.createFields} onClick={() => submit(creates)}><Plus size={17} />{spec.createLabel ?? '新建'}</button>}
    {spec.delete && <button className="button danger" disabled={!selected.length}
      onClick={() => deleteRows(selected, `确认删除选中的 ${selected.length} 条记录？`)}>删除选中</button>}
  </PageTitle>
    {operations.components}{query.controls}
    {spec.optionalColumns && <details className="panel-block column-options"><summary>显示列</summary><fieldset>
      <legend>选择表格字段</legend>
      {spec.columns.filter(column => !['id', 'username', 'forward'].includes(column.key)).map(column => <label key={column.key}>
        <input type="checkbox" checked={!hidden.includes(column.key)} onChange={event => {
          setHidden(current => event.target.checked ? current.filter(key => key !== column.key) : [...current, column.key])
        }} />{column.label}
      </label>)}
    </fieldset></details>}
    <LoadState {...resource} />
    {resource.data && <DataTable rows={resource.data} columns={columns} total={resource.count} refresh={resource.refresh}
      page={spec.paged ? query.page : undefined} size={query.size} onPage={query.changePage}
      actions={row => <>
        {spec.fields && <IconAction label="编辑" icon={<Pencil size={16} />} disabled={spec.loadingOptions} onClick={() => submit(spec.fields!, row)} />}
        {spec.sort && <IconAction label="排序" tooltip="调整排序" icon={<ArrowUpDown size={16} />} onClick={() => operations.open({
          title: '调整排序', fields: [number('show_order', '排序值', true)], initial: row,
          run: async data => { await operations.mutate(spec.path + '/reorder', 'POST', { ids: [row.id], show_order: [data.show_order] }); resource.refresh() },
        })} />}
        {spec.rowActions?.filter(action => !action.show || action.show(row)).map(action =>
          <IconAction key={action.label} label={action.label} icon={action.icon ?? <Ellipsis size={16} />} danger={action.danger} onClick={() => runAction(action, row)} />)}
        {spec.delete && <IconAction label="删除" icon={<Trash2 size={16} />} danger
          onClick={() => deleteRows([numeric(row.id)], `确认删除「${string(row.username ?? row.name ?? row.order_no ?? row.code ?? row.id)}」？`)} />}
      </>} />}
  </>
}

const deleteUnused = (context: Context, what: string, path: string): ListAction[] => [{
  label: `查看无效${what}`, form: () => ({ path, method: 'GET' }),
}, {
  label: `清理无效${what}`, form: () => ({ path, method: 'DELETE', description: `先查看待清理的${what}。`, preview: async () => {
    const { data = [] } = await request<Row[]>(path, { token: context.token })
    if (!data.length) throw new Error(`没有待清理的${what}`)
    return <div className="section-stack"><p>当前有 {data.length} 条符合清理条件。请核对后确认。</p>
      <DataTable rows={data} columns={[{ key: 'id', label: 'ID' }, { key: 'name', label: '名称', render: row => string(row.username ?? row.name) }]} />
    </div>
  } }),
}]

export function Users({ context }: { context: Context }) {
  const searches = useOperations(context)
  const groups = useResource<Row[]>('/admin/usergroup', context)
  const plans = useResource<Row[]>('/admin/shop/plan', context)
  const devices = useResource<Row[]>('/admin/devicegroup', context)
  const siteInvite = useResource<string>('/admin/kv/invite_config', context)
  const options = (rows: Row[] = []) => [{ label: '无', value: 0 }, ...rows.map(row => ({ label: string(row.name), value: numeric(row.id) }))]
  const availableGroups = options(groups.data)
  const availablePlans = options(plans.data)
  const spec: ListSpec = {
    title: '用户管理', path: '/admin/user', paged: true, delete: true, createLabel: '新建用户',
    query: {
      encodedFilters: true,
      search: [
        { key: 'username', label: '搜索用户名' }, { key: 'id', label: '用户 ID', digits: true },
        { key: 'plan_id', label: '全部套餐', options: availablePlans }, { key: 'group_id', label: '全部用户组', options: availableGroups },
        { key: 'inviter', label: '邀请人 ID', digits: true }, { key: 'telegram_id', label: 'Telegram ID', digits: true },
      ],
      sorts: [
        { value: 'id:1', label: '用户 ID 从高到低' }, { value: 'id:0', label: '用户 ID 从低到高' },
        { value: 'username:0', label: '按用户名' }, { value: 'expire:0', label: '按到期时间' }, { value: 'traffic_used:1', label: '流量从高到低' },
      ],
    },
    optionalColumns: ['aff_balance', 'inviter', 'telegram_id', 'admin', 'note', 'speed_limit', 'ip_limit', 'connection_limit', 'auto_renew', 'allow_device', 'invite_code', 'invite_config'],
    loadingOptions: groups.loading || plans.loading,
    columns: [
      { key: 'id', label: '用户 ID' }, { key: 'username', label: '用户名' }, { key: 'balance', label: '余额' },
      { key: 'group_id', label: '用户组', render: row => availableGroups.find(group => group.value === row.group_id)?.label ?? `#${string(row.group_id)}` },
      { key: 'plan_id', label: '套餐', render: row => availablePlans.find(plan => plan.value === row.plan_id)?.label ?? `#${string(row.plan_id)}` },
      { key: 'expire', label: '到期时间', render: row => date(row.expire) },
      { key: 'traffic_used', label: '流量（已用 / 额度）', render: row => `${bytes(row.traffic_used)} / ${bytes(row.traffic_enable)}` },
      { key: 'max_rules', label: '规则上限', render: row => numeric(row.max_rules) || '不限' },
      { key: 'banned', label: '状态', render: row => row.banned ? '已禁用' : '正常' },
      { key: 'aff_balance', label: '佣金' }, { key: 'inviter', label: '邀请人 ID', render: row => numeric(row.inviter) || '—' },
      { key: 'telegram_id', label: 'Telegram ID', render: row => numeric(row.telegram_id) ? string(row.telegram_id) : '—' },
      { key: 'admin', label: '管理员' }, { key: 'note', label: '备注' }, { key: 'invite_code', label: '邀请码' },
      { key: 'speed_limit', label: '限速', render: row => speedLabel(row.speed_limit) },
      { key: 'ip_limit', label: 'IP 上限', render: row => numeric(row.ip_limit) || '不限' },
      { key: 'connection_limit', label: '连接上限', render: row => numeric(row.connection_limit) || '不限' },
      { key: 'auto_renew', label: '自动续费' }, { key: 'allow_device', label: '允许单端设备' },
      { key: 'invite_config', label: '邀请策略', render: row => string(row.invite_config).trim() ? '自定义' : '跟随站点' },
    ],
    createFields: [{ key: 'username', label: '用户名', required: true }],
    toInitial: row => row ? { ...row, traffic_enable: bytesToGB(row.traffic_enable) } : undefined,
    toBody: (data, row) => row ? { ...data, traffic_enable: resolveQuotaBytes(data.traffic_enable, row.traffic_enable) } : data,
    fields: [
      { key: 'username', label: '用户名', required: true }, number('balance', '余额（元）'), number('aff_balance', '佣金（元）'),
      { ...number('group_id', '用户组'), options: availableGroups }, { ...number('plan_id', '套餐'), options: availablePlans },
      quotaGB('traffic_enable', '流量额度（GB）'), nonnegativeInteger('traffic_used', '已用流量（字节）'),
      nonnegativeInteger('expire', '到期时间（Unix 秒）'),
      ...limits, number('inviter', '邀请人 ID'), { key: 'invite_code', label: '邀请码' }, { key: 'invite_config', label: '返佣配置', type: 'long' },
      check('allow_device', '允许单端设备'), check('auto_renew', '自动续费'), check('banned', '禁用账号'), check('admin', '管理员'), note,
    ],
    actions: [...deleteUnused(context, '用户', '/admin/user/delete_unused'), ...deleteUnused(context, '规则', '/admin/user/delete_unused_rules')],
    rowActions: [{
      label: '邀请返佣设置', icon: <BadgePercent size={16} />, form: row => {
        let global: Row = {}
        let personal: Row = {}
        try { global = jsonObject(siteInvite.data) } catch { /* Use the platform defaults. */ }
        try { personal = jsonObject(row?.invite_config) } catch { /* The form replaces invalid legacy data. */ }
        const effective = { enable: true, cycle: false, force_bind_telegram: false, commission_rate: '0.10', ...global, ...personal }
        return { path: `/admin/user/${row?.id}`, method: 'POST', description: `邀请人 UID ${numeric(row?.inviter) || '—'}。勾选跟随站点时，使用站点的返佣策略。`,
          initial: { ...effective, follow_site: !Object.keys(personal).length, rate: asCommissionPercent(effective.commission_rate) },
          fields: [check('follow_site', '跟随站点设置'), check('enable', '启用返佣'), check('cycle', '循环返佣'),
            check('force_bind_telegram', '首次购买要求绑定 Telegram'), commissionPercent],
          body: data => ({ invite_config: data.follow_site ? '' : JSON.stringify({ ...personal, enable: data.enable,
            cycle: data.cycle, force_bind_telegram: data.force_bind_telegram, commission_rate: commissionRate(data.rate) }) }),
        }
      },
    }, {
      label: '编辑用户套餐', icon: <Package size={16} />, show: () => !!plans.data?.length, form: row => ({
        path: `/admin/user/${row?.id}`, method: 'POST', initial: row,
        description: '选择要从套餐同步的权益。同步流量会清零已用量，更新到期时间会按所选套餐计算。',
        fields: [
          { ...number('plan_id', '套餐', true), options: availablePlans.slice(1) },
          check('sync_traffic', '同步流量额度并清零已用量'), check('sync_group', '同步用户组'),
          check('sync_rules', '同步规则上限'), check('sync_limits', '同步限速、IP 和连接上限'), check('calc_expire', '更新到期时间'),
        ],
        body: data => {
          const plan = plans.data?.find(plan => plan.id === data.plan_id)
          if (!plan) throw new Error('请选择一个有效套餐')
          return {
            plan_id: plan.id, calc_expire: data.calc_expire,
            ...(data.sync_traffic ? { traffic_used: 0, traffic_enable: plan.traffic } : {}),
            ...(data.sync_group ? { group_id: plan.group_id } : {}),
            ...(data.sync_rules ? { max_rules: plan.max_rules } : {}),
            ...(data.sync_limits ? { speed_limit: plan.speed_limit, ip_limit: plan.ip_limit, connection_limit: plan.connection_limit } : {}),
          }
        },
      }),
    }, {
      label: '重置密码', icon: <KeyRound size={16} />, form: row => ({
        path: `/admin/user/${row?.id}/reset_password?return_to=console`, method: 'POST',
        fields: [{ key: 'new_password', label: '新密码（留空自动生成）', type: 'secret' }],
        renderResult: result => {
          const password = string(object(result).password)
          return password ? <CopyText label="新密码" value={password} /> : null
        },
      }),
    }, {
      label: '重置 2FA', icon: <ShieldOff size={16} />, show: row => row.totp_enabled === true, form: row => ({
        path: `/admin/user/${row?.id}/reset_2fa`, method: 'POST',
        description: `确定要强制解除用户 ${string(row?.username)} (#${string(row?.id)}) 的两步验证吗？`,
      }),
    }],
  }
  spec.columns.push({ key: 'forward', label: '规则', render: row => <a className="text-link" href={`#/admin/users/${row.id}/rules`}>代管规则</a> })
  const searchRules = () => searches.open({
    title: '搜索用户规则', submit: '搜索',
    fields: [
      { key: 'name', label: '规则名称' }, { key: 'dest', label: '目标地址或端口' },
      number('listen_port', '监听端口'), number('gid_in', '入口设备组 ID'), number('gid_out', '出口设备组 ID'),
    ],
    run: async filters => {
      const body = {
        name: string(filters.name).trim(), dest: string(filters.dest).trim(),
        listen_port: numeric(filters.listen_port), gid_in: numeric(filters.gid_in), gid_out: numeric(filters.gid_out),
      }
      if (body.listen_port < 0 || body.listen_port > 65535 || body.gid_in < 0 || body.gid_out < 0) throw new Error('请检查端口或设备组 ID')
      if (!Object.values(body).some(Boolean)) throw new Error('请至少填写一个搜索条件')
      const load = async () => (await request<Row[]>('/user/forward/search_rules', { token: context.token, method: 'POST', body })).data ?? []
      searches.setResult(<CrossUserRules key={JSON.stringify(body)} context={context} initial={await load()} load={load}
        devices={devices.data ?? []} onClose={() => searches.setResult(null)} />)
    },
  })
  return <>{searches.components}<LoadState {...groups} /><LoadState {...plans} />
    <ManagedList context={context} spec={spec} extraActions={<button className="button" onClick={searchRules}>搜索用户规则</button>} /></>
}

function CrossUserRules({ context, initial, devices, load, onClose }: {
  context: Context; initial: Row[]; devices: Row[]; load: () => Promise<Row[]>; onClose: () => void
}) {
  const [result, setResult] = useState<{ source: Row[]; rows: Row[] } | null>(null)
  const [selection, setSelection] = useState<number[]>([])
  const operations = useOperations(context)
  const rows = result?.source === initial ? result.rows : initial
  const selected = selection.filter(id => rows.some(row => row.id === id))
  async function changed() { setSelection([]); setResult({ source: initial, rows: await load() }) }
  function update(title: string, fields: Field[], changes: (values: Row) => Row) {
    operations.open({ title, fields, description: `将更新选中的 ${selected.length} 条规则。`, run: async values => {
      const payload = Object.entries(changes(values)).filter(([, value]) => value !== '')
        .map(([column, value]) => ({ ids: selected, column, value }))
      if (!payload.length || payload.some(item => item.column === 'config_patch' && !Object.keys(item.value as Row).length)) throw new Error('请选择至少一项修改')
      await operations.mutate('/admin/forward/batch_update', 'POST', payload)
      await changed()
    } })
  }
  const choice = (row: Row) => ({ label: `${string(row.name)} (#${string(row.id)})`, value: numeric(row.id) })
  return <section className="section-stack" aria-label="用户规则搜索结果">
    <div className="page-heading"><h2>规则搜索结果（{rows.length}）</h2>
      <button className="button compact" onClick={onClose}>清除搜索结果</button></div>
    {operations.components}
    <DataTable rows={rows} header={selected.length > 0 && <>
      <span>已选 {selected.length} 条</span>
      <button className="button compact" onClick={() => update('批量暂停规则', [], () => ({ paused: true }))}>批量暂停</button>
      <button className="button compact" onClick={() => update('批量恢复规则', [], () => ({ paused: false }))}>批量恢复</button>
      <button className="button compact" onClick={() => update('批量更换设备组', [
        { ...number('device_group_in', '入口（留空保留）'), options: devices.filter(row => row.type === 'DeviceGroupType_Inbound').map(choice) },
        { ...number('device_group_out', '出口（留空保留）'), options: [{ label: '直接转发', value: 0 }, ...devices.filter(row => /Outbound/.test(string(row.type))).map(choice)] },
      ], values => values)}>更换设备组</button>
      <button className="button compact" onClick={() => update('批量高级配置', ruleTuningFields, values => ({
        config_patch: Object.fromEntries(Object.entries(values).filter(([, value]) => value !== '')),
      }))}>批量高级配置</button>
      <button className="button compact danger" onClick={() => operations.open({ title: '批量删除规则', description: `删除选中的 ${selected.length} 条规则？`, run: async () => {
        await operations.mutate('/admin/forward', 'DELETE', { ids: selected }); await changed()
      } })}>批量删除</button>
    </>} columns={[
      { key: 'pick', label: '选择', render: row => <input type="checkbox" aria-label={`选择规则 ${string(row.name)} #${string(row.id)}`} checked={selected.includes(numeric(row.id))}
        onChange={event => setSelection(event.target.checked ? [...selected, numeric(row.id)] : selected.filter(id => id !== row.id))} /> },
      { key: 'display_username', label: '用户' }, { key: 'name', label: '规则名称' }, { key: 'listen_port', label: '监听端口' },
      ...(['device_group_in', 'device_group_out'] as const).map((key, index): Column => ({ key, label: index ? '出口设备组' : '入口设备组',
        render: row => row[key] === 0 ? '直连' : string(devices.find(device => device.id === row[key])?.name, `#${string(row[key])}`) })),
      { key: 'traffic_used', label: '已用流量', render: row => bytes(row.traffic_used) },
      { key: 'status', label: '状态', render: row => <span title={string(row.display_updated_at) || undefined}>{ruleStatus(row as Rule).label}</span> },
    ]} actions={row => numeric(row.uid) > 0 && <a className="text-link" href={`#/admin/users/${numeric(row.uid)}/rules`}>代管规则</a>} />
  </section>
}

export function UserGroups({ context }: { context: Context }) {
  return <ManagedList context={context} spec={{
    title: '用户组', path: '/admin/usergroup', fields: [name], createFields: [name, number('id', '指定 ID（可选）')],
    description: '组 0 表示未分组，组 1 为系统默认组。', deleteHelp: '被删除组的现有用户将迁移至默认组 #1。',
    delete: true, sort: true, columns: [
      { key: 'id', label: '组 ID' }, { key: 'name', label: '名称', render: row => string(row.name) || '未命名用户组' },
      { key: 'user_count', label: '用户数量' }, { key: 'show_order', label: '排序' },
    ],
  }} />
}

export function Plans({ context }: { context: Context }) {
  const groups = useResource<Row[]>('/admin/usergroup', context)
  const types = [
    { label: '按月', value: 'PlanType_Month' }, { label: '按日', value: 'PlanType_Day' },
    { label: '流量包', value: 'PlanType_TrafficPack' }, { label: '可叠加流量包', value: 'PlanType_TrafficPack_CanStacked' },
  ]
  return <><LoadState {...groups} /><ManagedList context={context} spec={{
    title: '套餐管理', path: '/admin/shop/plan', delete: true, sort: true, loadingOptions: groups.loading,
    columns: [{ key: 'id', label: '套餐 ID' }, { key: 'name', label: '名称' }, { key: 'price', label: '价格（元）' },
      { key: 'type', label: '类型', render: row => types.find(type => type.value === row.type)?.label ?? string(row.type) },
      { key: 'multiple', label: '有效期', render: row => row.type === 'PlanType_Month' ? `${Math.max(1, numeric(row.multiple)) * 30} 天` :
        row.type === 'PlanType_Day' ? `${Math.max(1, numeric(row.multiple))} 天` : '无固定到期' },
      { key: 'group_id', label: '用户组', render: row => string(groups.data?.find(group => group.id === row.group_id)?.name ?? row.group_id) },
      { key: 'traffic', label: '流量', render: row => bytes(row.traffic) },
      { key: 'max_rules', label: '规则上限', render: row => numeric(row.max_rules) || '不限' },
      { key: 'speed_limit', label: '限速', render: row => speedLabel(row.speed_limit) },
      { key: 'show_order', label: '排序' },
      { key: 'hide', label: '隐藏' }],
    fields: [name, number('price', '价格（元）', true), {
      key: 'type', label: '周期', required: true, fallback: 'PlanType_Month', options: types,
    }, { ...number('multiple', '有效期倍率（日付按天，月付每单位 30 天）'), min: 0, step: 1,
      showWhen: { key: 'type', values: ['PlanType_Month', 'PlanType_Day'] } }, {
      ...number('group_id', '用户组', true), fallback: 1,
      options: (groups.data ?? []).map(row => ({ label: string(row.name), value: numeric(row.id) })),
    }, quotaGB('traffic', '流量额度（GB）'), ...limits, check('hide', '隐藏套餐'), { key: 'desc', label: '套餐描述', type: 'long' }],
    toInitial: row => row ? { ...row, traffic: bytesToGB(row.traffic) } : undefined,
    toBody: (data, row) => ({ ...data, traffic: resolveQuotaBytes(data.traffic, row?.traffic) }),
    rowActions: [{ label: '同步订阅', icon: <RefreshCw size={16} />, form: row => ({
      path: `/admin/shop/plan/${row?.id}/push`, method: 'POST', description: '将所选配置同步给使用此套餐的用户。',
      fields: [check('update_traffic', '流量额度'), check('update_group', '用户组'), check('update_max_rules', '规则上限'), check('update_limits', '连接与速率限制')],
    }) }],
  }} /></>
}

function moneyCents(value: unknown) {
  const text = string(value, '0.00')
  const match = /^(-?)(\d+)(?:\.(\d{1,2}))?$/.exec(text)
  if (!match) throw new Error('请输入有效的金额，最多两位小数')
  const [, sign, whole, fraction = ''] = match
  return (sign ? -1n : 1n) * (BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0')))
}

const moneyDisplay = (cents: bigint) => {
  const absolute = cents < 0n ? -cents : cents
  return `${cents < 0n ? '−' : ''}¥${absolute / 100n}.${String(absolute % 100n).padStart(2, '0')}`
}

function accounting(context: Context, path: string, balance: 'balance' | 'aff_balance'): ListAction {
  const label = balance === 'balance' ? '余额' : '佣金'
  return { label: '手工记账', form: () => ({ path, method: 'POST', fields: orderFields, preview: async values => {
    const id = numeric(values.uid)
    if (!Number.isSafeInteger(id) || id <= 0) throw new Error('请输入有效的用户 ID')
    const change = moneyCents(values.amount)
    if (change === 0n) throw new Error('记账金额不能为 0')
    const { data } = await request<Row[]>(`/admin/user?id=${id}&page=1&size=1`, { token: context.token })
    const user = data?.[0]
    if (user?.id !== id) throw new Error('用户不存在')
    const previous = moneyCents(string(user[balance]).trim() || '0.00')
    return <dl className="details"><dt>账号</dt><dd>{string(user.username)} (#{id})</dd>
      <dt>调整金额</dt><dd>{moneyDisplay(change)}</dd><dt>当前{label}</dt><dd>{moneyDisplay(previous)}</dd>
      <dt>预计{label}</dt><dd>{moneyDisplay(previous + change)}</dd><dt>记账说明</dt><dd>{string(values.message)}</dd></dl>
  } }) }
}

export function AdminOrders({ context }: { context: Context }) {
  return <ManagedList context={context} spec={{
    title: '订单管理', path: '/admin/shop/order', paged: true, delete: true, query: ledgerQuery('order', true),
    columns: [ledgerOwnerColumn, ...orderColumns],
    actions: [accounting(context, '/admin/shop/order/accounting', 'balance')],
    rowActions: [{ label: '确认收款', icon: <CheckCircle2 size={16} />, show: row => row.type === 'OrderType_DepositToBalance' && isOpenOrder(row), form: row => ({
      path: `/admin/shop/order/${row?.id}/manual_callback`, method: 'POST', description: `确认已收到订单 ${string(row?.order_no)} 的付款？`,
    }) }],
  }} />
}

export function AdminAffiliate({ context }: { context: Context }) {
  return <ManagedList context={context} spec={{
    title: '返佣记录', path: '/admin/aff/log', paged: true, delete: true, query: ledgerQuery('affiliate', true),
    columns: [ledgerOwnerColumn, ...affColumns],
    actions: [accounting(context, '/admin/aff/log/accounting', 'aff_balance')],
  }} />
}

export function RedeemCodes({ context }: { context: Context }) {
  const plans = useResource<Row[]>('/admin/shop/plan', context)
  return <><LoadState {...plans} /><ManagedList context={context} spec={{
    title: '兑换码管理', path: '/admin/shop/redeem', paged: true, delete: true, query: {
      pageSizeKey: 'redeem-codes',
      search: [{ key: 'code', label: '搜索兑换码' }, { key: 'plan_id', label: '全部套餐', options: (plans.data ?? []).map(plan => ({ label: string(plan.name), value: numeric(plan.id) })) }],
      sortKeys: ['sort_field', 'sort_type'],
      sorts: [{ value: 'id:1', label: '最新兑换码优先' }, { value: 'id:0', label: '最早兑换码优先' }, { value: 'code:0', label: '按兑换码' },
        { value: 'plan_id:0', label: '按套餐 ID' }, { value: 'discount_ratio:0', label: '折扣从低到高' }, { value: 'count:0', label: '剩余次数从少到多' }],
    },
    columns: [{ key: 'id', label: '编号' }, { key: 'code', label: '兑换码' }, { key: 'plan_id', label: '套餐', render: row => {
      const plan = plans.data?.find(item => item.id === row.plan_id)
      return `${string(plan?.name, '未找到套餐')} (#${string(row.plan_id)})`
    } }, { key: 'discount_ratio', label: '折扣' }, { key: 'count', label: '剩余次数' }],
    actions: [{ label: '导入兑换码', disabled: plans.loading, form: () => ({
      path: '/admin/shop/redeem/import', method: 'POST', fields: [
        { ...number('plan_id', '套餐', true), options: (plans.data ?? []).map(plan => ({ label: string(plan.name), value: numeric(plan.id) })) },
        { ...number('discount_ratio', '折扣倍率（0–1，0 表示免费）', true), min: 0, max: 1, fallback: 1 },
        { ...number('count', '每码可用次数', true), min: 1, step: 1, fallback: 1 },
        { key: 'codes', label: '兑换码（每行一个）', type: 'lines', required: true },
      ],
    }) }],
  }} /></>
}

const configuration = {
  site_info: { title: '站点与注册', fields: [
    { key: 'title', label: '站点名称', required: true }, check('allow_register', '开放注册'),
    check('allow_single_tunnel', '开放单端隧道'), check('allow_looking_glass', '开放网络拨测'),
    { ...number('register_policy', '注册方式'), fallback: 0, options: [
      { value: 0, label: '可选邀请码' }, { value: 1, label: '禁止使用邀请码' }, { value: 2, label: '必须使用邀请码' },
    ] },
    { ...number('register_captcha_policy', '注册验证码'), fallback: 0, options: [{ value: 0, label: '关闭' }, { value: 1, label: '点选验证' }] },
    { ...number('diagnose_hide_ip', '诊断 IP 可见性'), fallback: 0, options: [
      { value: 0, label: '不隐藏' }, { value: 1, label: '对非管理员隐藏' }, { value: 2, label: '对所有用户隐藏' },
    ] },
    { ...number('theme_policy', '背景主题策略'), fallback: 0, options: [
      { value: 0, label: '仅经典主题' }, { value: 1, label: '仅透明主题' },
      { value: 2, label: '优先经典主题' }, { value: 3, label: '优先透明主题' },
    ] },
    { key: 'ui_style', label: '界面风格', fallback: 'obsidian', options: [
      { value: 'obsidian', label: 'Obsidian 极简碳灰（默认）' },
      { value: 'infra', label: 'Infra 工程橙灰（Cloudflare 风）' },
      { value: 'emerald', label: 'Terminal 翠绿石墨（Supabase 风）' },
      { value: 'swiss', label: 'Swiss 工业亮灰（Tailscale 风）' },
    ] },
    { key: 'transparent_theme_bg_desktop', label: '透明主题桌面背景 URL' },
    { key: 'transparent_theme_bg_mobile', label: '透明主题移动端背景 URL' },
  ] },
  site_notice: { title: '站点公告', fields: [{ key: 'value', label: '公告内容', type: 'long' }] },
  invite_config: { title: '邀请返佣', fields: [
    check('enable', '启用返佣'), commissionPercent, check('cycle', '循环返佣'), check('force_bind_telegram', '要求绑定 Telegram'),
  ] },
  'telegram-bot-config': { title: 'Telegram Bot', fields: [
    check('enable', '启用 Telegram Bot'), { key: 'token', label: 'Bot Token', type: 'secret' },
    { key: 'bot_username', label: 'Bot 用户名（如 @OurHyperRelayBot）' },
    { key: 'webhook_url', label: 'Webhook 地址' }, { key: 'webhook_secret', label: 'Webhook 密钥', type: 'secret' },
    { key: 'api_base_url', label: 'API 地址' },
  ] },
} satisfies Record<string, { title: string; fields: Field[] }>

function ConfigPanel({ context, configKey }: { context: Context; configKey: keyof typeof configuration }) {
  const item = configuration[configKey]
  const path = '/admin/kv/' + configKey
  const data = useResource<string>(path, context)
  const operations = useOperations(context)
  const [advanced, setAdvanced] = useState(false)
  let fields: Field[] = item.fields
  let initial: Row = {}
  const isText = configKey === 'site_notice'
  const isInvite = configKey === 'invite_config'
  if (!isText && (advanced || !fields.length)) {
    fields = [{ key: 'raw', label: '配置 JSON', type: 'json', required: true }]
    initial = { raw: data.data || '{}' }
  } else {
    try {
      initial = isText ? { value: data.data ?? '' } : jsonObject(data.data)
      if (isInvite) initial.rate = asCommissionPercent(initial.commission_rate ?? '0.10')
    }
    catch { fields = [{ key: 'raw', label: '修正配置 JSON', type: 'json', required: true }]; initial = { raw: data.data } }
  }
  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    operations.open({ title: `保存${item.title}`,
      description: isText && string(form.get('value')) ? <Announcement text={string(form.get('value'))} /> : undefined, run: async () => {
      const values = readFields(form, fields)
      const { rate, ...rest } = { ...initial, ...values }
      const payload = values.raw !== undefined ? jsonObject(values.raw) : isInvite ? { ...rest, commission_rate: commissionRate(rate) } : { ...initial, ...values }
      if (configKey === 'site_info' && values.raw === undefined) {
        const style = string(values.ui_style).trim()
        if (!style || style === 'obsidian') delete payload.ui_style
        else payload.ui_style = style
      }
      if (configKey === 'telegram-bot-config' && values.raw === undefined) {
        let name = string(values.bot_username).trim()
        for (const prefix of ['https://t.me/', 'http://t.me/', 't.me/']) {
          if (name.toLowerCase().startsWith(prefix)) { name = name.slice(prefix.length); break }
        }
        name = name.split(/[?#/]/)[0].trim().replace(/^@+/, '')
        if (name && !/^[A-Za-z0-9_]{3,64}$/.test(name)) throw new Error('Telegram Bot 用户名格式无效，请填写如 @OurHyperRelayBot')
        if (name) payload.bot_username = name
        else delete payload.bot_username
      }
      await operations.mutate(path, 'PUT', payload)
      data.refresh()
      if (configKey === 'site_info') context.refreshSiteInfo?.()
    } })
  }
  return <section className="panel-block section-stack"><div className="section-heading"><h2>{item.title}</h2>
    {!isText && item.fields.length > 0 && <button className="button compact" onClick={() => setAdvanced(!advanced)}>{advanced ? '表单' : '编辑 JSON'}</button>}</div>
    {operations.components}<LoadState {...data} />
    {!data.loading && !data.error && <form key={String(advanced)} className="section-stack" onSubmit={save}>
      <FieldInputs fields={fields} initial={initial} />
      {configKey === 'telegram-bot-config' && !advanced && fields === item.fields && <p className="muted">Webhook 地址留空时，Bot 通过轮询接收消息。</p>}
      {configKey === 'telegram-bot-config' && !advanced && fields === item.fields && <p className="muted">向 Bot 发送 /bind 可检查是否有回复。关联账号时请发送个人资料中的完整指令。</p>}
      <div className="page-actions">
        {configKey === 'telegram-bot-config' && !advanced && fields === item.fields && <button type="button" className="button" onClick={event => {
          const webhook = event.currentTarget.form?.elements.namedItem('webhook_url')
          if (webhook instanceof HTMLInputElement) webhook.value = new URL('/api/v1/guest/telegram/webhook', location.origin).href
        }}>自动填充 Webhook</button>}
        <button className="button primary">保存</button>
      </div>
    </form>}
  </section>
}

function PushSubscriptions({ context }: { context: Context }) {
  const path = '/user/notification/settings'
  const settings = useResource<Row[]>(path, context)
  const devices = useResource<Row[]>('/admin/devicegroup', context)
  const operations = useOperations(context)
  const [mode, setMode] = useState<number | null>(null)
  const [search, setSearch] = useState('')
  const [draftDevices, setDraftDevices] = useState<Set<string> | null>(null)
  const event = (type: string) => settings.data?.find(row => row.channel === 0 && row.msg_type === type)
  const offline = event('updown')
  const offlineMode = mode ?? numeric(offline?.mode)
  const selected = draftDevices ?? new Set(string(offline?.list).split(',').map(id => id.trim()).filter(Boolean))
  const match = search.trim().toLowerCase().replace(/^#/, '')
  const visibleDevices = (devices.data ?? []).filter(device => !match || string(device.name).toLowerCase().includes(match) || string(device.id).includes(match))
  const loaded = settings.data != null && devices.data != null

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const deviceIds = offlineMode ? (devices.data ?? []).map(row => string(row.id)).filter(id => selected.has(id)) : []
    operations.open({ title: '保存 Telegram 通知范围', run: async () => {
      const current = (settings.data ?? []).filter(row => row.channel !== 0 || !['income', 'updown'].includes(string(row.msg_type)))
      await operations.mutate(path, 'PUT', [...current,
        { channel: 0, msg_type: 'income', mode: Number(form.get('income')), list: '' },
        { channel: 0, msg_type: 'updown', mode: offlineMode, list: deviceIds.join(',') },
      ])
      setMode(null)
      setDraftDevices(null)
      settings.refresh()
    } })
  }

  return <section className="panel-block section-stack"><h2>Telegram 通知范围</h2>
    {operations.components}<LoadState {...settings} /><LoadState {...devices} />
    {loaded && <form className="section-stack" onSubmit={save}>
      <label className="field">收款信息<select name="income" defaultValue={numeric(event('income')?.mode) === 2 ? 2 : 0}>
        <option value={0}>不接收</option><option value={2}>接收</option>
      </select></label>
      <label className="field">设备离线与恢复<select name="updown" value={offlineMode} onChange={change => setMode(Number(change.target.value))}>
        <option value={0}>不接收</option><option value={1}>白名单</option><option value={2}>黑名单</option>
      </select></label>
      {offlineMode !== 0 && <fieldset className="form-fields"><legend>设备组</legend>
        <label className="field wide">搜索设备组<input type="search" placeholder="名称或 ID" value={search} onChange={event => setSearch(event.target.value)} /></label>
        {visibleDevices.map(device => <label key={string(device.id)} className="field"><span>{string(device.name)} (#{string(device.id)})</span>
          <input type="checkbox" name="device" value={string(device.id)} checked={selected.has(string(device.id))} onChange={event => {
            const next = new Set(selected)
            if (event.target.checked) next.add(event.target.value)
            else next.delete(event.target.value)
            setDraftDevices(next)
          }} />
        </label>)}
        {!visibleDevices.length && <p className="muted">{match ? '没有匹配的设备组' : '暂无可选设备组'}</p>}
      </fieldset>}
      <div><button className="button primary">保存通知范围</button></div>
    </form>}
  </section>
}

export function Settings({ context, push = false }: { context: Context; push?: boolean }) {
  const keys: (keyof typeof configuration)[] = push ? ['telegram-bot-config'] : ['site_info', 'site_notice', 'invite_config']
  return <><PageTitle title={push ? '推送设置' : '系统设置'}>
    {!push && <a className="button" href="#/admin/audit_logs">查看审计日志</a>}
  </PageTitle>
    <div className="content-grid">{keys.map(key => <ConfigPanel context={context} configKey={key} key={key} />)}
      {push
        ? <><OfflineNotificationSettings context={context} /><PushSubscriptions context={context} /></>
        : <><PaymentSettings context={context} /><BackupSettings context={context} /><MetricsSettings context={context} /></>}
    </div>
  </>
}

export function AuditLogs({ context }: { context: Context }) {
  const [page, setPage] = useState(1)
  const [admin, setAdmin] = useState('')
  const [keyword, setKeyword] = useState('')
  const [applied, setApplied] = useState({ admin: '', keyword: '' })
  const qs = new URLSearchParams({ page: String(page), size: '20' })
  if (applied.admin) qs.set('admin', applied.admin)
  if (applied.keyword) qs.set('keyword', applied.keyword)
  const logs = useResource<{ list?: Row[]; total?: number }>(`/admin/audit_logs?${qs.toString()}`, context)
  const rows = logs.data?.list ?? []
  const total = numeric(logs.data?.total)
  const totalPages = Math.max(1, Math.ceil(total / 20))

  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setPage(1)
    setApplied({ admin: admin.trim(), keyword: keyword.trim() })
  }

  return <>
    <PageTitle title="审计日志" description="记录管理员在后台执行的所有写操作、资金记账、设置修改与节点维护。">
      <button type="button" className="button" onClick={logs.refresh}>刷新数据</button>
    </PageTitle>
    <section className="panel-block section-stack">
      <form className="page-actions" onSubmit={search}>
        <label className="field">管理员<input value={admin} onChange={e => setAdmin(e.target.value)} placeholder="按管理员用户名筛选" /></label>
        <label className="field">关键词<input value={keyword} onChange={e => setKeyword(e.target.value)} placeholder="动作 / 目标 / IP / 摘要" /></label>
        <div><button className="button primary">查询</button></div>
      </form>
      <LoadState {...logs} />
      {logs.data && <>
        <DataTable rows={rows} columns={[
          { key: 'created_at', label: '时间', render: row => date(row.created_at) },
          { key: 'admin_username', label: '管理员', render: row => `${string(row.admin_username)} (#${string(row.admin_id)})` },
          { key: 'action', label: '操作动作' },
          { key: 'target', label: '对象', render: row => row.target_id ? `${string(row.target_type)} #${string(row.target_id)}` : string(row.target_type, '—') },
          { key: 'ip', label: '来源 IP', render: row => string(row.ip, '—') },
          { key: 'detail', label: '摘要（已脱敏）', render: row => <code style={{ wordBreak: 'break-all' }}>{string(row.detail, '—')}</code> },
        ]} />
        <div className="page-actions">
          <span className="muted">{`共 ${total} 条 · 第 ${page} / ${totalPages} 页`}</span>
          <button type="button" className="button compact" disabled={page <= 1} onClick={() => setPage(p => Math.max(1, p - 1))}>上一页</button>
          <button type="button" className="button compact" disabled={page >= totalPages} onClick={() => setPage(p => Math.min(totalPages, p + 1))}>下一页</button>
        </div>
      </>}
    </section>
  </>
}
