import { useEffect, useState, type FormEvent } from 'react'
import {
  ArrowRight, Check, ChevronDown, ChevronLeft, ChevronRight, CirclePause, CirclePlay, Copy, Ellipsis, GitBranch,
  FolderClosed, Pause, Pencil, Play, Plus, RefreshCw, Search, Trash2,
} from 'lucide-react'
import {
  deleteRule, errorText, listGroups, listRules, request, saveRule, SessionExpired,
  type DeviceGroup, type Rule, type RuleChange, type RuleFilter, type RuleSearch,
} from './api'
import { Dialog, RuleEditor } from './RuleEditor'
import { entryEndpoint, protocolName, ruleConfig, ruleStatus } from './ruleConfig'
import { bytes, CopyText, date, IconAction, jsonObject, LoadState, Metrics, numeric, object, string, useOperations, useResource, type Field, type Row } from './PageParts'
import { useFolders } from './FolderActions'
import { listSizes, usePageSize } from './ListQuery'

const emptyPage = { items: [] as Rule[], total: 0 }
const filters: { value: RuleFilter; label: string }[] = [
  { value: '', label: '全部状态' },
  { value: 'unpaused', label: '未暂停' },
  { value: 'paused', label: '已暂停' },
  { value: 'ForwardRuleStatus_Failed', label: '下发异常' },
]
export const ruleTuningFields: Field[] = [
  { key: 'dest_policy', label: '负载均衡策略', options: [
    { value: 'random', label: '随机' }, { value: 'round', label: '轮询' }, { value: 'least_load', label: '最少负载' },
    { value: 'ip_hash', label: 'IP 哈希' }, { value: 'failover', label: '故障转移' },
  ] },
  { key: 'accept_proxy_protocol', label: '接收 Proxy Protocol', type: 'number', options: [{ value: 0, label: '关闭' }, { value: 1, label: '启用' }] },
  { key: 'proxy_protocol', label: '发送 Proxy Protocol', type: 'number', options: [
    { value: 0, label: '关闭' }, { value: 1, label: 'v1（TCP）' }, { value: 2, label: 'v2（TCP 和 UDP）' }, { value: 3, label: 'v2（TCP）' },
  ] },
  { key: 'speed_limit', label: '限速（B/s，0 为不限）', type: 'number' },
  { key: 'ip_limit', label: 'IP 上限（0 为不限）', type: 'number' },
  { key: 'connection_limit', label: '连接上限（0 为不限）', type: 'number' },
]

function RuleDiagnosis({ data }: { data: Row }) {
  const groups = (value: unknown) => {
    const rows = (Array.isArray(value) ? value : [value]).filter(Boolean).map(object)
    return rows.length ? rows.map((group, index) => <section key={index} className="section-stack">
      <h4>{string(group.gn, `设备组 #${string(group.gid)}`)}</h4>
      {Array.isArray(group.result) && group.result.length ? <dl className="details">{group.result.map((item, index) => {
        const result = object(item)
        return <div className="detail-pair" key={index}><dt>{string(result.name)}</dt><dd>{string(result.result)}</dd></div>
      })}</dl> : <p className="muted">暂无节点诊断结果。</p>}
    </section>) : <p className="muted">暂无节点诊断结果。</p>
  }
  return <div className="section-stack">
    <h3>入口诊断</h3>{groups(data.inbound)}
    <h3>出口诊断</h3>{groups(data.outbounds)}
    <h3>面板反馈</h3>{Array.isArray(data.backend) && <pre className="result-text">{data.backend.join('\n')}</pre>}
  </div>
}

function RuleRow({ rule, groups, pending, selected, onSelect, onEdit, onToggle, onDelete, onMore }: {
  rule: Rule; groups: Map<number, DeviceGroup>; pending: boolean; selected: boolean
  onSelect: () => void; onEdit: () => void; onToggle: () => void; onDelete: () => void; onMore: () => void
}) {
  const [copied, setCopied] = useState(false)
  const { protocol, targets, tls, config } = ruleConfig(rule)
  const status = ruleStatus(rule)
  const inbound = groups.get(rule.device_group_in)
  const inName = inbound?.name ?? `#${rule.device_group_in}`
  const outbound = groups.get(rule.device_group_out)
  const outName = rule.device_group_out ? outbound?.name ?? `#${rule.device_group_out}` : '直连'
  const endpoint = entryEndpoint(inbound?.connect_host, rule.listen_port)
  const transport = string(config.tunnel_type) || (outbound?.type === 'DeviceGroupType_ChainOutbound' ? '链式出口' : outbound ? outbound.display_protocol || 'tls_simple' : '')
  const transportName = ['tls_simple', 'tls', 'smux'].includes(transport) ? 'TLS' : transport.toUpperCase()
  const toggle = rule.paused ? '恢复' : '暂停'
  const copyEndpoint = async () => {
    if (!endpoint) return
    try {
      await navigator.clipboard?.writeText(endpoint)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1500)
    } catch { /* Fallback to manual selection when clipboard is unavailable. */ }
  }
  return (
    <tr className="rule-row" role="row">
      <td className="rule-name-cell" role="cell"><div className="rule-selection">
        <input type="checkbox" checked={selected} onChange={onSelect} aria-label={`选择 ${rule.name || '#' + rule.id}`} />
        <div><button type="button" className="rule-title" onClick={onEdit} disabled={pending}>{rule.name || `规则 #${rule.id}`}</button><span className="cell-meta">#{rule.id}</span></div>
      </div></td>
      <td className="rule-path-cell" role="cell">
        <div className="rule-path"><span>{inName}</span><ArrowRight size={14} /><span>{outName}</span></div>
        <div className="cell-meta rule-target" title={targets.join('\n')}>{targets[0] ?? '—'}{targets.length > 1 && ` +${targets.length - 1}`}</div>
      </td>
      <td className="rule-port-cell" role="cell">
        <span className="mobile-label" aria-hidden="true">入口地址 / 端口</span>
        <div className="entry-endpoint">
          <span className="digits">{endpoint || rule.listen_port}</span>
          {endpoint && <button type="button" className="icon-button entry-copy" aria-label={`复制连接地址 ${endpoint}`}
            data-tooltip={copied ? '已复制' : '复制连接地址'} onClick={copyEndpoint}>
            {copied ? <Check size={14} /> : <Copy size={14} />}
          </button>}
        </div>
        <span className="cell-meta">
          {protocolName(protocol)}{transportName ? ` · ${transportName}` : ''}
          {rule.local_listen_port && rule.local_listen_port !== rule.listen_port ? ` · 本机 :${rule.local_listen_port}` : ''}
          {tls.length > 0 ? ` · TLS 入站 (${tls.map(item => item.sni || '*').join(', ')})` : ''}
        </span>
      </td>
      <td className="rule-status-cell" role="cell"><span className={`status-badge ${status.tone}`} title={rule.display_updated_at ? `最近更新 ${rule.display_updated_at}` : undefined}><i />{status.label}</span></td>
      <td className="rule-traffic-cell digits" role="cell"><span className="mobile-label" aria-hidden="true">流量</span>{rule.display_traffic ?? '—'}</td>
      <td className="rule-actions-cell" role="cell"><div className="row-actions">
        <IconAction label="编辑规则" icon={<Pencil size={16} />} onClick={onEdit} disabled={pending} />
        <IconAction label={`${toggle}规则`} icon={rule.paused ? <Play size={16} /> : <Pause size={16} />} onClick={onToggle} disabled={pending} />
        <IconAction label="删除规则" icon={<Trash2 size={16} />} onClick={onDelete} disabled={pending} danger />
        <IconAction label="更多规则操作" tooltip="更多操作" icon={<Ellipsis size={16} />} onClick={onMore} disabled={pending} />
      </div></td>
    </tr>
  )
}

export function Rules({ token, onExpired, owner }: { token: string; onExpired: (message: string) => void; owner?: number }) {
  const [listResult, setListResult] = useState<{ key: string; rows?: typeof emptyPage; error?: string } | null>(null)
  const [groups, setGroups] = useState<DeviceGroup[]>([])
  const [counts, setCounts] = useState<number[] | null>(null)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = usePageSize(owner ? 'managed-rules' : 'rules', 15)
  const [folder, setFolder] = useState('')
  const [status, setStatus] = useState<RuleFilter>('')
  const [search, setSearch] = useState('')
  const [name, setName] = useState('')
  const [advancedSearch, setAdvancedSearch] = useState<RuleSearch>({})
  const [sort, setSort] = useState('')
  const [reload, setReload] = useState(0)
  const [lookupsReload, setLookupsReload] = useState(0)
  const [lookupError, setLookupError] = useState('')
  const [actionError, setActionError] = useState('')
  const [notification, setNotification] = useState('')
  const [editor, setEditor] = useState<Rule | 'new' | { copy: Rule } | null>(null)
  const [removal, setRemoval] = useState<Rule | null>(null)
  const [pending, setPending] = useState<number | null>(null)
  const [selection, setSelection] = useState<Map<number, Rule>>(() => new Map())
  const [exportText, setExportText] = useState('')
  const [more, setMore] = useState<Rule | null>(null)
  const scope = owner ? `/admin/user/${owner}/forward` : '/user/forward'
  const context = { token, onExpired }
  const allowance = useResource<Row>(owner ? null : '/user/statistic', context)
  const operations = useOperations(context)
  const selected = [...selection.keys()]
  const clearSelection = () => setSelection(new Map())
  const setRuleFolder = (value: string) => { setFolder(value); setPage(1); clearSelection() }
  const folderOps = useFolders(scope + '/folder', folder, setRuleFolder, context)
  const queryKey = JSON.stringify([page, pageSize, status, name, folder, advancedSearch, sort, reload])
  const loading = listResult?.key !== queryKey
  const rows = loading ? emptyPage : listResult.rows ?? emptyPage
  const listError = loading ? '' : listResult.error

  useEffect(() => {
    const request = new AbortController()
    listRules(token, page, pageSize, { status, name, folder, search: advancedSearch, sort }, request.signal, scope).then(result => {
      if (request.signal.aborted) return
      const lastPage = Math.max(1, Math.ceil(result.total / pageSize))
      if (page > lastPage) setPage(lastPage)
      else {
        setListResult({ key: queryKey, rows: result })
        setSelection(previous => {
          if (!previous.size) return previous
          const updated = new Map(previous)
          for (const rule of result.items) if (updated.has(rule.id)) updated.set(rule.id, rule)
          return updated
        })
      }
    }).catch(error => {
      if (request.signal.aborted) return
      if (error instanceof SessionExpired) onExpired(error.message)
      else setListResult({ key: queryKey, error: errorText(error) })
    })
    return () => request.abort()
  }, [token, page, pageSize, status, name, folder, advancedSearch, sort, queryKey, onExpired, scope])

  useEffect(() => {
    const request = new AbortController()
    setLookupError('')
    listGroups(token, request.signal, owner).then(setGroups).catch(error => {
      if (request.signal.aborted) return
      if (error instanceof SessionExpired) onExpired(error.message)
      else setLookupError(errorText(error))
    })
    return () => request.abort()
  }, [token, lookupsReload, onExpired, owner])

  useEffect(() => {
    const request = new AbortController()
    Promise.all(filters.slice(0, 3).map(filter => listRules(token, 1, 1, { status: filter.value }, request.signal, scope)))
      .then(results => setCounts(results.map(result => result.total)))
      .catch(error => {
        if (request.signal.aborted) return
        if (error instanceof SessionExpired) onExpired(error.message)
        else setCounts(null)
      })
    return () => request.abort()
  }, [token, reload, onExpired, scope])

  const groupsById = new Map(groups.map(group => [group.id, group]))
  const canBatch = groups.some(group => group.type === 'DeviceGroupType_Inbound')
  const pageCount = Math.max(1, Math.ceil(rows.total / pageSize))

  function searchRules(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setName(search.trim())
    setPage(1)
    clearSelection()
  }

  async function changeRule(change: RuleChange, rule?: Rule) {
    try {
      await saveRule(token, change, rule, folder, scope)
      setNotification(rule ? '规则已保存' : '规则已创建')
      setEditor(null)
      refresh()
    } catch (error) {
      if (error instanceof SessionExpired) onExpired(error.message)
      throw error
    }
  }

  async function runAction(rule: Rule, action: 'toggle' | 'delete') {
    setPending(rule.id)
    setActionError('')
    setNotification('')
    try {
      if (action === 'delete') {
        await deleteRule(token, rule, scope)
        setSelection(previous => {
          const updated = new Map(previous)
          updated.delete(rule.id)
          return updated
        })
        setRemoval(null)
        setNotification('规则已删除')
      } else {
        await saveRule(token, { paused: !rule.paused }, rule, undefined, scope)
        setNotification(rule.paused ? '规则已恢复' : '规则已暂停')
      }
      refresh()
    } catch (error) {
      if (error instanceof SessionExpired) onExpired(error.message)
      else setActionError(errorText(error))
    } finally {
      setPending(null)
    }
  }

  function openEditor(rule: Rule | 'new') {
    setActionError('')
    setNotification('')
    setEditor(rule)
  }

  const refresh = () => { setReload(value => value + 1); allowance.refresh() }
  function exportSelected() {
    try {
      setExportText([...selection.values()].sort((a, b) => a.id - b.id).map(rule =>
        JSON.stringify({ ...jsonObject(rule.config), name: rule.name, listen_port: rule.listen_port })
      ).join('\n'))
      setActionError('')
    } catch {
      setActionError('选中的规则包含无效配置。请修正配置后再导出。')
    }
  }
  const groupField = (egress: boolean, required = true): Field => ({
    key: egress ? 'device_group_out' : 'device_group_in',
    label: egress ? '出口设备组' : '入口设备组', type: 'number', required,
    options: [
      ...(egress ? [{ label: '直接转发', value: 0 }] : []),
      ...groups.filter(group => egress ? group.type.endsWith('Outbound') || group.type.startsWith('DeviceGroupType_Outbound')
        : group.type === 'DeviceGroupType_Inbound').map(group => ({ label: group.name, value: group.id })),
    ],
  })
  function batch(edit: boolean) {
    operations.open({
      title: edit ? '按端口批量更新' : '批量导入规则',
      fields: [groupField(false), ...(!edit ? [groupField(true)] : []),
        { key: 'content', label: edit ? '每行「监听端口,目标地址」或 JSON' : '每行「名称,目标地址」或 JSON', type: 'long', required: true },
        { key: 'config', label: '默认配置（JSON）', type: 'json' }],
      run: async ({ config, ...data }) => {
        const target = edit ? 'batch_change' : 'batch_create'
        const query = !edit && Number(folder) > 0 ? '?folder_id=' + folder : ''
        const configKey = edit ? 'json_settings' : 'config'
        const reply = await request(`${scope}/${target}${query}`, {
          token, method: 'POST', body: { ...data, [configKey]: config === undefined ? '' : JSON.stringify(jsonObject(config)) },
        })
        operations.setResult(<p>{reply.msg}。拒绝 {reply.rejected_count ?? 0} 条。</p>)
        if (edit) clearSelection()
        refresh()
      },
    })
  }

  function updateSelected(column: string, value: unknown) {
    return operations.mutate(scope + '/batch_update', 'POST', [{ ids: selected, column, value }]).then(refresh)
  }

  function filterByPath() {
    operations.open({ title: '组合搜索规则', initial: { ...advancedSearch, name }, submit: '搜索', fields: [
      { key: 'name', label: '规则名称' }, { ...groupField(false, false), key: 'gid_in' }, { ...groupField(true, false), key: 'gid_out' },
      { key: 'listen_port', label: '监听端口', type: 'number' }, { key: 'dest', label: '目标地址或端口' },
    ], run: async data => {
      if (data.listen_port !== undefined && (!Number.isInteger(data.listen_port) || Number(data.listen_port) < 1 || Number(data.listen_port) > 65535)) {
        throw new Error('监听端口须为 1 至 65535 的整数')
      }
      const ruleName = string(data.name).trim()
      setSearch(ruleName); setName(ruleName); setPage(1); clearSelection()
      setAdvancedSearch({ gid_in: string(data.gid_in), gid_out: string(data.gid_out), listen_port: string(data.listen_port), dest: string(data.dest).trim() })
    } })
  }

  function changePath() {
    operations.open({ title: '批量更换设备组', description: '留空的设备组沿用原配置，两个位置可一起更换。',
      fields: [groupField(false, false), groupField(true, false)], run: async data => {
        const entries = Object.entries(data).map(([column, value]) => ({ ids: selected, column, value }))
        if (!entries.length) throw new Error('请至少选择一个设备组')
        await operations.mutate(scope + '/batch_update', 'POST', entries)
        refresh()
      },
    })
  }

  function resetTraffic(ids: number[]) {
    operations.open({ title: '重置规则流量', description: `清零选定的 ${ids.length} 条规则流量。`, run: async () => {
      await operations.mutate(scope + '/reset_traffic', 'POST', { ids }); refresh()
    } })
  }

  function tune(rule?: Rule) {
    const config = rule ? ruleConfig(rule).config : {}
    operations.open({ title: rule ? '编辑高级配置' : '批量修改高级配置',
      description: rule ? undefined : '未填写的参数保留各规则原值。', fields: ruleTuningFields,
      initial: rule ? { dest_policy: 'random', accept_proxy_protocol: 0, proxy_protocol: 0, speed_limit: 0, ip_limit: 0, connection_limit: 0, ...config } : {},
      run: async data => {
        const patch = Object.fromEntries(Object.entries(data).filter(([, value]) => value !== ''))
        if (!Object.keys(patch).length) throw new Error('请至少填写一项参数')
        if (Object.values(patch).some(value => typeof value === 'number' && (!Number.isSafeInteger(value) || value < 0 || value > 9e15))) {
          throw new Error('限速及上限必须是有效的非负整数')
        }
        if (rule) { await saveRule(token, { config: patch }, rule, undefined, scope); refresh() }
        else await updateSelected('config_patch', patch)
      },
    })
  }

  function tuneJSON(rule: Rule) {
    let config: Row = {}
    try { config = jsonObject(rule.config) } catch { /* The user can replace malformed legacy JSON. */ }
    operations.open({ title: '编辑配置 JSON', initial: { config }, fields: [
      { key: 'config', label: '转发配置（JSON）', type: 'json', required: true },
    ], run: async data => {
      const next = jsonObject(data.config)
      const clearTls = Boolean(config.tls) && !('tls' in next)
      await saveRule(token, { config: next, ...(clearTls ? { tls: false } : {}) }, rule, undefined, scope)
      refresh()
    } })
  }

  const filterActive = Object.values(advancedSearch).some(Boolean)
  const editingRule = editor && editor !== 'new' && !('copy' in editor) ? editor : undefined
  const copyingRule = editor && editor !== 'new' && 'copy' in editor ? editor.copy : undefined

  return (
    <>
      <div className="page-heading">
        <div><h1>{owner ? '代管规则' : '转发规则'}</h1><p>{owner ? `用户 #${owner} · 管理该账号的转发规则。` : '管理入口、出口与目标地址，查看规则状态及流量。'}</p></div>
        <div className="page-actions">
          <button className="button" disabled={!canBatch} onClick={() => batch(true)}>按端口更新</button>
          <button className="button" disabled={!canBatch} onClick={() => batch(false)}>批量导入</button>
          <button className="button primary" type="button" onClick={() => openEditor('new')}><Plus size={19} />新建规则</button>
        </div>
      </div>
      <section className="summary" aria-label="规则概览">
        {[
          { Icon: GitBranch, label: '全部规则', tone: 'blue' },
          { Icon: CirclePlay, label: '未暂停', tone: 'green' },
          { Icon: CirclePause, label: '已暂停', tone: 'amber' },
        ].map(({ Icon, label, tone }, index) => (
          <div className="metric" key={label}>
            <span className={`metric-icon ${tone}`}><Icon size={20} /></span>
            <div><span className="metric-label">{label}</span><strong className="digits">{counts?.[index]?.toLocaleString() ?? '—'}</strong></div>
          </div>
        ))}
      </section>
      {allowance.data && <Metrics items={[
        ['流量（已用 / 额度）', `${bytes(allowance.data.traffic_used)} / ${numeric(allowance.data.traffic_enable) > 0 ? bytes(allowance.data.traffic_enable) : '不限'}`],
        ['规则配额', `${numeric(allowance.data.rule_count)} / ${numeric(allowance.data.max_rules) || '不限'}`],
        ['到期时间', date(allowance.data.expire)],
        ['今日转发量（未计倍率）', allowance.data.traffic_today == null ? '—' : bytes(allowance.data.traffic_today)],
        ['昨日转发量（未计倍率）', allowance.data.traffic_yesterday == null ? '—' : bytes(allowance.data.traffic_yesterday)],
      ]} />}
      {notification && <p className="notice positive" role="status">{notification}</p>}
      {actionError && !removal && <p className="notice" role="alert">{actionError}</p>}
      {exportText && <Dialog title="批量导出规则" busy={false} onClose={() => setExportText('')}>
        <div className="dialog-body"><CopyText label="规则 JSON" value={exportText} multiline /></div>
      </Dialog>}
      {operations.components}{folderOps.notices}<LoadState {...folderOps} />
      {lookupError && <div className="notice lookup-error" role="alert">
        <span>设备组或文件夹加载失败。{lookupError}</span>
        <button className="button compact" onClick={() => setLookupsReload(value => value + 1)}>重试</button>
      </div>}
      <section className="rules-panel" aria-label="规则列表">
        <div className="panel-toolbar">
          <form className="search" onSubmit={searchRules}>
            <Search size={17} />
            <input type="search" aria-label="按规则名称搜索" placeholder="搜索规则名称…" maxLength={160} value={search} onChange={event => {
              setSearch(event.target.value)
              if (!event.target.value) { setName(''); setPage(1); clearSelection() }
            }} />
            <button className="button compact" type="submit">搜索</button>
          </form>
          <div className="toolbar-filters">
            <button type="button" className="button compact" onClick={filterByPath}>组合搜索{filterActive ? '（已启用）' : ''}</button>
            {filterActive && <button type="button" className="button compact" onClick={() => { setAdvancedSearch({}); setPage(1); clearSelection() }}>清除组合条件</button>}
            <span className="select-wrap filter-select folder-select">
              <FolderClosed size={16} />
                <select aria-label="按文件夹筛选" value={folder} onChange={event => setRuleFolder(event.target.value)}>
                <option value="">全部文件夹</option><option value="unbound">未分类</option>
                  {folderOps.folders.map(folder => <option key={folder.id} value={folder.id}>{folder.name}</option>)}
              </select><ChevronDown size={15} />
            </span>
            <select aria-label="规则排序" value={sort} onChange={event => { setSort(event.target.value); setPage(1) }}>
              <option value="">最新规则优先</option><option value="id:0">最早规则优先</option>
              {Object.entries({ name: '名称', listen_port: '监听端口', traffic_used: '累计流量', device_group_in: '入口设备组', device_group_out: '出口设备组' }).map(([key, label]) =>
                <optgroup key={key} label={label}><option value={`${key}:0`}>{label}升序</option><option value={`${key}:1`}>{label}降序</option></optgroup>)}
            </select>
            <select aria-label="规则每页条数" value={pageSize} onChange={event => { setPageSize(Number(event.target.value)); setPage(1) }}>
              {listSizes.map(size => <option key={size} value={size}>每页 {size} 条</option>)}
            </select>
            <span className="select-wrap filter-select">
              <select aria-label="按状态筛选" value={status} onChange={event => { setStatus(event.target.value as RuleFilter); setPage(1); clearSelection() }}>
                {filters.map(filter => <option key={filter.value} value={filter.value}>{filter.label}</option>)}
              </select><ChevronDown size={15} />
            </span>
            <button className="icon-button bordered" type="button" aria-label="刷新规则" data-tooltip="刷新规则" onClick={refresh} disabled={loading}><RefreshCw size={17} /></button>
          </div>
        </div>
        <div className="rules-tools">
          {folderOps.controls}
          {selected.length > 0 && <div className="page-actions">
            <span className="muted">已选 {selected.length} 条</span>
            <button className="button compact" onClick={exportSelected} disabled={loading || !!listError}>批量导出</button>
            <button className="button compact" onClick={() => folderOps.move(selected, refresh)}>移动</button>
            <button className="button compact" onClick={() => operations.open({ title: '批量修改状态',
              fields: [{ key: 'paused', label: '勾选为暂停', type: 'check' }],
              run: data => updateSelected('paused', data.paused),
            })}>修改状态</button>
            <button className="button compact" onClick={changePath}>更换设备组</button>
            <button className="button compact" onClick={() => tune()}>批量高级配置</button>
            <button className="button compact" onClick={() => resetTraffic(selected)}>清零流量</button>
            <button className="button compact danger" onClick={() => operations.open({
              title: '批量删除规则', description: `确认删除选定的 ${selected.length} 条规则？`,
              run: async () => { await operations.mutate(scope, 'DELETE', { ids: selected }); clearSelection(); refresh() },
            })}>批量删除</button>
          </div>}
        </div>
        <div className="table-wrap" aria-busy={loading} tabIndex={0} role="region" aria-label="转发规则表格">
          <table role="table">
            <thead role="rowgroup"><tr role="row"><th scope="col" role="columnheader">规则名称</th><th scope="col" role="columnheader">转发路径</th><th scope="col" role="columnheader">入口地址 / 端口</th><th scope="col" role="columnheader">状态</th><th scope="col" role="columnheader">累计流量</th><th scope="col" role="columnheader" className="align-right">操作</th></tr></thead>
            <tbody role="rowgroup">
              {!loading && !listError && rows.items.map(rule => (
                <RuleRow key={rule.id} rule={rule} groups={groupsById} pending={pending !== null} selected={selection.has(rule.id)}
                  onSelect={() => setSelection(previous => {
                    const updated = new Map(previous)
                    if (updated.has(rule.id)) updated.delete(rule.id)
                    else updated.set(rule.id, rule)
                    return updated
                  })}
                  onEdit={() => openEditor(rule)} onToggle={() => runAction(rule, 'toggle')}
                  onDelete={() => { setActionError(''); setRemoval(rule) }} onMore={() => setMore(rule)} />
              ))}
              {(loading || listError || rows.items.length === 0) && <tr className="message-row" role="row"><td colSpan={6} role="cell">
                <div className="empty-state">
                  <span className="metric-icon blue"><GitBranch size={23} /></span>
                  {loading ? <p role="status">正在加载规则…</p> : listError ? <>
                    <p role="alert">{listError}</p>
                    <button className="button" onClick={() => setReload(value => value + 1)}>重试</button>
                  </> : <><p>{name || status || folder || filterActive ? '没有符合条件的规则' : '暂无转发规则'}</p>
                    {!name && !status && !folder && !filterActive && <button className="button" onClick={() => openEditor('new')}><Plus size={17} />新建规则</button>}
                  </>}
                </div>
              </td></tr>}
            </tbody>
          </table>
        </div>
        {!loading && !listError && <footer className="table-footer">
          <span>共 <strong>{rows.total.toLocaleString()}</strong> 条规则</span>
          <div className="pagination">
            <button className="icon-button bordered" aria-label="上一页" data-tooltip="上一页" disabled={page <= 1} onClick={() => setPage(page - 1)}><ChevronLeft size={17} /></button>
            <span className="digits">{page} / {pageCount}</span>
            <button className="icon-button bordered" aria-label="下一页" data-tooltip="下一页" disabled={page >= pageCount} onClick={() => setPage(page + 1)}><ChevronRight size={17} /></button>
          </div>
        </footer>}
      </section>
      {editor && <RuleEditor rule={editingRule} copy={copyingRule} groups={groups}
        onSave={change => changeRule(copyingRule ? { ...change, config: jsonObject(copyingRule.config), paused: copyingRule.paused } : change, editingRule)} onClose={() => setEditor(null)} />}
      {removal && <Dialog title="删除规则" busy={pending !== null} onClose={() => setRemoval(null)}>
        <div className="dialog-body">
          {actionError && <p className="notice" role="alert">{actionError}</p>}
          <p>删除「{removal.name}」后，此规则将停止转发。</p>
        </div>
        <footer className="dialog-footer">
          <button className="button" type="button" autoFocus disabled={pending !== null} onClick={() => setRemoval(null)}>取消</button>
          <button className="button danger" type="button" disabled={pending !== null} onClick={() => runAction(removal, 'delete')}>{pending !== null ? '删除中…' : '确认删除'}</button>
        </footer>
      </Dialog>}
      {more && <Dialog title="规则操作" busy={false} onClose={() => setMore(null)}>
        <div className="dialog-body"><p>{more.name}</p>
          {(() => {
            const endpoint = entryEndpoint(groupsById.get(more.device_group_in)?.connect_host, more.listen_port)
            return endpoint ? <CopyText label="入口连接地址" value={endpoint} /> : null
          })()}
          <div className="page-actions">
          <button className="button" onClick={() => { setMore(null); tune(more) }}>高级配置</button>
          <button className="button" onClick={() => { setMore(null); tuneJSON(more) }}>编辑配置 JSON</button>
          <button className="button" onClick={() => { setMore(null); setEditor({ copy: more }) }}>复制为新规则</button>
          <button className="button" onClick={() => { setMore(null); folderOps.move([more.id], refresh) }}>移动文件夹</button>
          <button className="button" onClick={() => { setMore(null); resetTraffic([more.id]) }}>清零流量</button>
          <button className="button" onClick={() => {
            setMore(null)
            operations.open({ title: '规则诊断', run: async () => {
              const reply = await request(`${scope}/${more.id}/diagnose`, { token })
              operations.setResult(<RuleDiagnosis data={object(reply.data)} />)
            } })
          }}>运行诊断</button>
        </div></div>
      </Dialog>}
    </>
  )
}
