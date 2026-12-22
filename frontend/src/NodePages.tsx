import { useEffect, useRef, useState } from 'react'
import {
  Activity, ArrowDown, ArrowUp, ArrowUpCircle, Ellipsis, Info,
  Pencil, Plus, Rocket, RotateCcw, SlidersHorizontal, StickyNote, TerminalSquare, Trash2, Unplug,
} from 'lucide-react'
import { errorText, request, SessionExpired } from './api'
import {
  bytes, CopyText, DataTable, date, IconAction, jsonObject, LoadState, Metrics, numeric, object, PageTitle, string, useOperations, useResource,
  type Column, type Context, type Field, type Row,
} from './PageParts'
import { useFolders } from './FolderActions'
import { Dialog } from './RuleEditor'
import { DeviceRouteFields, readDeviceRoute } from './DeviceRouteFields'
import { probeRefresh, probeSorts, useProbePreferences } from './ProbePreferences'

const types = [
  { value: 'DeviceGroupType_Inbound', label: '站点入口' },
  { value: 'DeviceGroupType_OutboundBySite', label: '站点出口' },
  { value: 'DeviceGroupType_OutboundByUser', label: '单端隧道' },
  { value: 'DeviceGroupType_ChainOutbound', label: '链式出口' },
  { value: 'DeviceGroupType_AgentOnly', label: '仅监控' },
]
const typeLabel = (value: unknown) => types.find(type => type.value === value)?.label || string(value, '—')
const name: Field = { key: 'name', label: '名称', required: true }
const config: Field = { key: 'config', label: '高级配置（JSON）', type: 'json' }
const tunnelProtocols = [
  { value: 'tls_simple', label: 'TLS' }, { value: 'quic', label: 'QUIC' }, { value: 'ws', label: 'WebSocket' }, { value: 'http', label: 'HTTP' },
  { value: 'tls', label: 'TLS（旧配置标识）' },
]

function downloadURL(value: unknown) {
  if (typeof value !== 'string' || !value.trim()) return null
  try {
    const url = new URL(value, location.origin)
    return !url.username && !url.password && (url.origin === location.origin || url.protocol === 'https:') ? url : null
  } catch {
    return null
  }
}

const shellArg = (value: string) => "'" + value.replaceAll("'", "'\"'\"'") + "'"

function isPrivateOrLoopbackIP(hostname: string) {
  const host = hostname.replace(/^\[|\]$/g, '').toLowerCase()
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host)
  if (v4) {
    const octets = v4.slice(1).map(Number)
    if (octets.some(n => n > 255)) return false
    const [a, b] = octets
    return a === 10 || a === 127 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31)
  }
  return host === '::1' || /^f[cd][0-9a-f]{0,2}:/.test(host)
}

function sha256Hex(value: unknown) {
  const s = string(value).trim().toLowerCase()
  return /^[0-9a-f]{64}$/.test(s) ? s : ''
}

function DeviceSetup({ row, context, close }: { row: Row; context: Context; close: () => void }) {
  const [dist, setDist] = useState<Row>({})
  const [showConfig, setShowConfig] = useState(false)
  const token = string(row.token)
  const sys = useResource<Row>('/system/info', { ...context, token: '' })
  const debug = useResource<Row>(showConfig ? '/client/config_v2?' + new URLSearchParams({ token }) : null, { ...context, token: '' })
  useEffect(() => {
    const controller = new AbortController()
    fetch('/download/hyperrelay_config.json', { signal: controller.signal, cache: 'no-store', mode: 'same-origin' })
      .then(response => response.ok ? response.json() : null)
      .then(value => { if (!controller.signal.aborted) setDist(object(value)) })
      .catch(() => { /* The default installer remains available. */ })
    return () => controller.abort()
  }, [])
  const sysInfo = object(sys.data)
  const pubSha256 = sha256Hex(sysInfo.signing_pub_sha256)
  const selfSignedCaSha256 = sha256Hex(sysInfo.self_signed_ca_sha256)
  const isHttps = location.protocol === 'https:'
  const isPrivateIp = isPrivateOrLoopbackIP(location.hostname)
  const isPublicHttp = !isHttps && !isPrivateIp
  const useSelfSignedPin = isHttps && Boolean(selfSignedCaSha256)
  const allowTargets = string(row.allow_targets).trim()
  const args = [
    ...(['DeviceGroupType_Inbound', 'DeviceGroupType_AgentOnly'].includes(string(row.type)) ? [] : ['-o']),
    '-t', shellArg(token), '-u', shellArg(location.origin),
    ...(useSelfSignedPin ? ['--ca-cert', '/etc/hyperrelay/master-ca.crt'] : []),
    ...(pubSha256 ? ['--pub-sha256', shellArg(pubSha256)] : []),
    ...(!isHttps && isPrivateIp ? ['--trust-private-network'] : []),
    ...(allowTargets ? ['--allow-targets', shellArg(allowTargets)] : []),
  ].join(' ')
  const script = downloadURL(dist.clientScript) ?? new URL('/download/hyperrelay-install.sh', location.origin)
  const overseas = downloadURL(dist.clientScriptOverseas)
  const caBootstrap = useSelfSignedPin
    ? `mkdir -p /etc/hyperrelay && curl -fksSL ${shellArg(new URL('/download/master-ca.crt', location.origin).href)} -o /etc/hyperrelay/master-ca.crt && echo ${shellArg(`${selfSignedCaSha256}  /etc/hyperrelay/master-ca.crt`)} | sha256sum -c -`
    : ''
  const command = (url: URL) => useSelfSignedPin
    ? `${caBootstrap} && bash <(curl --cacert /etc/hyperrelay/master-ca.crt -fLSs ${shellArg(url.href)}) rel_nodeclient ${args}`
    : `bash <(curl -fLSs ${shellArg(url.href)}) rel_nodeclient ${args}`
  const offlineCommand = (useSelfSignedPin ? `${caBootstrap} && ` : '')
    + 'work_dir=$(mktemp -d) && tar -xzf offline.tar.gz -C "$work_dir" && bash "$work_dir/offline.sh" ' + args
  const downloads = Object.entries(object(dist.offlinePkgs)).flatMap(([label, value]) => {
    const url = downloadURL(value)
    return url ? [{ label, url }] : []
  })
  const hasOfflineArchive = downloads.some(({ url }) => /\.(tar\.gz|tgz)$/.test(url.pathname))
  return <Dialog title="节点部署" busy={false} onClose={close}>
    <div className="dialog-body section-stack">
      <h3>{string(row.name)}</h3>
      {isPublicHttp && <p className="notice" role="alert">
        当前通过公网 HTTP 访问面板，节点禁止明文连接公网主控（--trust-private-network 仅限内网 IP）。请先在主控运行 hyperrelay cert 启用 HTTPS（无域名也可自动配置 IP 证书），或通过前置 HTTPS 反代的 https:// 域名打开面板后再复制命令。
      </p>}
      {useSelfSignedPin && <p className="notice positive" role="status">
        当前主控使用自签 HTTPS 证书，安装命令已自动内嵌 CA 证书与签名公钥 SHA-256 指纹，直接复制执行即可自动完成严格 TLS 信任，无需手动传输文件。
      </p>}
      {!isHttps && isPrivateIp && <p className="muted">检测到内网 HTTP 访问，安装命令已自动附加 --trust-private-network（仅限局域网测试；公网部署请启用 HTTPS）。</p>}
      {allowTargets && <p className="muted">已根据关联规则目标地址自动附加目标白名单：<code>{allowTargets}</code></p>}
      {sys.loading ? <LoadState {...sys} /> : <>
        <CopyText label="在线安装命令" value={command(script)} multiline />
        {overseas && overseas.href !== script.href && <CopyText label="海外线路安装命令" value={command(overseas)} multiline />}
        {downloads.length > 0 && <>
          <h3>离线下载</h3>
          <div className="page-actions">{downloads.map(({ label, url }) => <a key={label} className="button compact" href={url.href} target="_blank" rel="noopener noreferrer">{label}</a>)}</div>
          {hasOfflineArchive && <>
            <p className="muted">将对应架构的离线包上传到节点并重命名为 offline.tar.gz，在同一目录执行安装命令。</p>
            <CopyText label="离线安装命令" value={offlineCommand} multiline />
          </>}
        </>}
      </>}
      <div><button className="button" type="button" aria-expanded={showConfig} onClick={() => setShowConfig(value => !value)}>
        {showConfig ? '隐藏节点配置' : '查看节点配置'}
      </button></div>
      {showConfig && <><LoadState {...debug} />{debug.data && <pre className="result-text">{JSON.stringify(debug.data, null, 2)}</pre>}</>}
    </div>
  </Dialog>
}

export function Devices({ context, admin, user }: { context: Context; admin: boolean; user: Row }) {
  const [folder, setFolder] = useState('')
  const [setup, setSetup] = useState<Row | null>(null)
  const [more, setMore] = useState<Row | null>(null)
  const [selection, setSelection] = useState<number[]>([])
  const path = admin ? '/admin/devicegroup' : '/user/devicegroup'
  const groups = useResource<Row[]>(path + (folder ? `?folder_id=${folder}` : ''), context)
  const allGroups = useResource<Row[]>(admin && folder ? path : null, context)
  const userGroups = useResource<Row[]>(admin ? '/admin/usergroup' : null, context)
  const folders = useFolders('/admin/devicegroup/folder', folder, value => { setFolder(value); setSelection([]) }, context, admin)
  const operations = useOperations(context)
  const hasDevicePermission = admin || user.admin === true || user.allow_device === true
  const site = useResource<string>(hasDevicePermission ? null : '/guest/kv/site_info', { ...context, token: '' })
  let siteAllowsCreation = false
  try { siteAllowsCreation = jsonObject(site.data).allow_single_tunnel === true } catch { /* Keep the server's fail-closed default. */ }
  const canCreate = hasDevicePermission || siteAllowsCreation
  const rows = admin ? groups.data : groups.data?.filter(row => row.type === 'DeviceGroupType_OutboundByUser' && row.uid === user.id)
  const catalog = admin && folder ? allGroups.data ?? groups.data : groups.data
  const selected = selection.filter(id => rows?.some(row => row.id === id))
  const note: Field = { key: 'note', label: '备注', type: 'long' }
  const offlineThreshold: Field = { key: 'down_sec', label: '离线阈值（秒）', type: 'number', min: 0, step: 1, fallback: 30 }
  const fields: Field[] = admin ? [
    name,
    { key: 'connect_host', label: '连接地址' }, { key: 'port_range', label: '允许端口范围', placeholder: '如 10000-20000 或 NAT 映射 30001-30050->10001-10050' },
    { key: 'ratio', label: '流量倍率', type: 'number', fallback: 1 },
    offlineThreshold,
    { key: 'hide_status', label: '可见性', type: 'number', fallback: 0, options: [
      { value: 0, label: '正常显示' }, { value: 1, label: '隐藏于探针' }, { value: 2, label: '全部隐藏' },
    ] },
    note,
  ] : [name, { key: 'connect_host', label: '连接地址' }, offlineThreshold, note]
  function edit(row?: Row) {
    const otherGroups = (catalog ?? []).filter(group => group.id !== row?.id)
    const option = (group: Row) => ({ label: `${string(group.name) || '未命名'} (#${string(group.id)})`, value: numeric(group.id) })
    const accessFields: Field[] = admin ? [
      { key: 'enable_for_gid', label: '允许的用户组', type: 'multi', options: [
        { label: '未分组 (#0)', value: 0 }, ...(userGroups.data ?? []).filter(group => group.id !== 0).map(option),
      ] },
      { key: 'allowed_out', label: '允许的出口', type: 'multi', options: [
        { label: '禁止单端', value: '禁止单端' }, ...otherGroups.filter(group => string(group.type).endsWith('Outbound') || string(group.type).includes('OutboundBy')).map(option),
      ] },
      { key: 'allowed_in', label: '允许的入口', type: 'multi', options: otherGroups.filter(group => group.type === 'DeviceGroupType_Inbound').map(option) },
    ] : []
    const backupGroups = (catalog ?? []).filter(group => group.id !== row?.id && ['DeviceGroupType_OutboundBySite', 'DeviceGroupType_OutboundByUser'].includes(string(group.type)))
    const fallbackGroup = numeric(row?.fallback_group)
    const backupOptions = [{ label: '未设置', value: 0 }, ...backupGroups.map(group => ({ label: `${string(group.name)} (#${string(group.id)})`, value: numeric(group.id) }))]
    if (fallbackGroup && !backupOptions.some(group => group.value === fallbackGroup)) backupOptions.push({ label: `原备用组 #${fallbackGroup}`, value: fallbackGroup })
    const protocol = string(row?.display_protocol)
    const protocols = protocol && !tunnelProtocols.some(option => option.value === protocol) ? [...tunnelProtocols, { value: protocol, label: protocol }] : tunnelProtocols
    operations.open({ title: row ? '编辑设备组' : admin ? '新建设备组' : '新建单端隧道', fields: [
      ...fields,
      ...(!admin ? [{ key: 'fallback_group', label: '备用设备组', type: 'number' as const, options: backupOptions, fallback: 0 }] : []),
      ...accessFields,
      ...(!admin ? [{ key: 'tunnel_protocol', label: '隧道协议', options: protocols }] : []), config,
    ], initial: { ...row, ...(!admin ? { tunnel_protocol: protocol } : {}) },
      extraFields: admin ? <DeviceRouteFields current={row} types={types} protocols={tunnelProtocols} groups={otherGroups} /> : undefined,
      readExtra: admin ? (form, values) => readDeviceRoute(form, values, row) : undefined,
      run: async ({ tunnel_protocol, ...data }) => {
        if (string(tunnel_protocol) && tunnel_protocol !== protocol) data.config = { ...jsonObject(data.config), protocol: tunnel_protocol }
        const payload = {
          ...data, ...(!admin ? { type: 'DeviceGroupType_OutboundByUser' } : {}),
          ...(!row && admin && numeric(folder) ? { folder_id: numeric(folder) } : {}),
        }
        await operations.mutate(row ? `${path}/${row.id}` : path, row ? 'POST' : 'PUT', payload)
        groups.refresh()
      },
    })
  }
  const columns: Column[] = [
    { key: 'name', label: '设备组' }, { key: 'type', label: '类型', render: row => {
      if (!admin || row.type !== 'DeviceGroupType_Inbound') return typeLabel(row.type)
      try {
        const policy = numeric(jsonObject(row.config).direct_policy)
        return policy === 2 ? '站点入口 · 强制直出' : policy === 1 ? '站点入口 · 可选直出' : typeLabel(row.type)
      } catch { return typeLabel(row.type) }
    } },
    { key: 'connect_host', label: '连接地址' }, { key: 'display_protocol', label: '协议', render: row => tunnelProtocols.find(option => option.value === row.display_protocol)?.label ?? (string(row.display_protocol) || '—') },
    { key: 'display_num', label: '在线节点' },
    { key: 'traffic_used', label: '流量', render: row => bytes(row.traffic_used) },
    { key: 'down_sec', label: '离线阈值', render: row => numeric(row.down_sec) > 0 ? `${string(row.down_sec)} 秒` : '—' },
    { key: 'fallback_group', label: '备用设备组', render: row => string(row.type).startsWith('DeviceGroupType_Outbound') && numeric(row.fallback_group)
      ? `${string(catalog?.find(group => group.id === row.fallback_group)?.name, '设备组')} (#${string(row.fallback_group)})` : '—' },
    { key: 'note', label: '备注' },
  ]
  columns.unshift({ key: 'selected', label: '选择', render: row => {
    const id = numeric(row.id)
    return <input type="checkbox" aria-label={`选择设备组 ${string(row.name)}`} checked={selected.includes(id)} onChange={event => {
      setSelection(event.target.checked ? [...selected, id] : selected.filter(value => value !== id))
    }} />
  } })
  if (admin) {
    columns.push({ key: 'enable_for_gid', label: '允许的用户组 ID', render: row => string(row.enable_for_gid) || '全部' },
      { key: 'ratio', label: '流量倍率', render: row => `${string(row.ratio, '1')}×` }, { key: 'show_order', label: '全局排序' })
  } else columns.push({ key: 'show_order', label: '排序' })
  function resetTraffic(ids: number[], description: string) {
    operations.open({ title: '重置设备组流量', description, run: async () => {
      await operations.mutate(`${path}/reset_traffic`, 'POST', { ids })
      setSelection(previous => previous.filter(id => !ids.includes(id)))
      groups.refresh()
    } })
  }
  return <><PageTitle title={admin ? '设备组管理' : '设备组与单端隧道'}>
    {canCreate && <button className="button primary" disabled={admin && (!catalog || !userGroups.data)} onClick={() => edit()}><Plus size={17} />{admin ? '新建设备组' : '新建单端隧道'}</button>}
  </PageTitle>
    {admin && <><LoadState {...userGroups} /><LoadState {...allGroups} /></>}
    {setup && <DeviceSetup row={setup} context={context} close={() => setSetup(null)} />}
    {operations.components}{admin && folders.notices}<LoadState {...groups} />{admin && <><LoadState {...folders} /><LoadState {...allGroups} /></>}
    {site.error && <LoadState {...site} />}
    {rows && <DataTable rows={rows} columns={columns} refresh={groups.refresh}
      header={<>{admin && <>{folders.selector}{folders.controls}</>}
        {selected.length > 0 && <>
          {admin && <button type="button" className="button compact" onClick={() => folders.move(selected, () => { setSelection([]); groups.refresh() })}>批量移动</button>}
          <button type="button" className="button compact" onClick={() => resetTraffic(selected, `将清零所选 ${selected.length} 个设备组的累计流量。`)}>批量清零流量</button>
        </>}
      </>}
      actions={row => {
        const owned = admin || row.uid === user.id
        if (!owned) return null
        return <>
          <IconAction label="编辑" icon={<Pencil size={16} />} disabled={admin && (!catalog || !userGroups.data)} onClick={() => edit(row)} />
          {string(row.token) && row.type !== 'DeviceGroupType_ChainOutbound' &&
            <IconAction label="部署" icon={<Rocket size={16} />} onClick={() => setSetup(row)} />}
          <IconAction label="重置令牌" icon={<RotateCcw size={16} />} onClick={() => operations.open({ title: '重置节点令牌', description: '需要用新令牌重新配置该设备组的节点。',
            run: async () => {
              const token = await operations.mutate(`${path}/${row.id}/reset_token`, 'POST')
              operations.setResult(<p>新令牌 <code>{string(token)}</code></p>); groups.refresh()
            },
          })} />
          <IconAction label="更多设备组操作" tooltip="更多操作" icon={<Ellipsis size={16} />} onClick={() => setMore(row)} />
          <IconAction label="删除" icon={<Trash2 size={16} />} danger onClick={() => operations.open({ title: '删除设备组', description: string(row.name),
            run: async () => { await operations.mutate(path, 'DELETE', { ids: [row.id] }); groups.refresh() },
          })} />
        </>
      }} />}
    {more && <Dialog title="设备组操作" busy={false} onClose={() => setMore(null)}>
      <div className="dialog-body"><p>{string(more.name)}</p><div className="page-actions">
        {more.token != null && more.token !== '' && <button type="button" className="button" onClick={() => {
          const row = more
          setMore(null)
          operations.open({ title: '节点令牌', description: string(row.token), submit: '关闭', run: async () => {} })
        }}>查看令牌</button>}
        <button type="button" className="button" onClick={() => {
          const row = more
          setMore(null)
          resetTraffic([numeric(row.id)], `清零「${string(row.name)}」的累计流量。`)
        }}>清零流量</button>
        {admin && <>
          <button type="button" className="button" onClick={() => {
            const row = more
            setMore(null)
            folders.move([numeric(row.id)], groups.refresh)
          }}>移动文件夹</button>
          <button type="button" className="button" onClick={() => {
            const row = more
            setMore(null)
            operations.open({ title: '查看下发状态', run: async () => {
              const { data } = await request(`/admin/devicegroup/${row.id}/rule_status`, { token: context.token })
              operations.setResult(<pre className="result-text">{JSON.stringify(data, null, 2)}</pre>)
            } })
          }}>下发状态</button>
        </>}
        <button type="button" className="button" onClick={() => {
          const row = more
          setMore(null)
          operations.open({ title: '调整设备组排序',
            fields: [{ key: 'show_order', label: '排序值', type: 'number', required: true }], initial: row,
            run: async data => {
              await operations.mutate(path + '/reorder' + (numeric(folder) ? '?folder_id=' + folder : ''), 'POST',
                { ids: [row.id], show_order: [data.show_order] }); groups.refresh()
            },
          })
        }}>调整排序</button>
      </div></div>
    </Dialog>}
  </>
}

const serverOf = (row: Row) => object(Array.isArray(row.servers) ? row.servers[0] : null)
const regionNames = new Intl.DisplayNames(['zh-CN'], { type: 'region', fallback: 'none' })
const networkScopes: Record<string, string> = { private: '内网', loopback: '回环地址', link_local: '链路本地', public: '公网（地区未知）' }

function nodeRegion(server: Row) {
  const code = string(server.ip4_geo || server.ip6_geo).toUpperCase()
  if (/^[A-Z]{2}$/.test(code)) return regionNames.of(code) ?? code
  return networkScopes[string(server.ip4_scope || server.ip6_scope)] ?? '—'
}

function connections(value: unknown) {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value.toLocaleString('zh-CN') : '—'
}

type UpdateJob = { id: string; node_id: number; state: 'queued' | 'restarting' | 'succeeded' | 'failed'; error?: string }
const updateLabels = { queued: '等待节点确认', restarting: '节点已验签，等待重新上线', succeeded: '更新完成，节点已上线', failed: '更新失败' }

function UpdateStatus({ job, context }: { job: UpdateJob; context: Context }) {
  const [current, setCurrent] = useState(job)
  const [error, setError] = useState('')
  const { token, onExpired } = context
  useEffect(() => {
    const controller = new AbortController()
    let timer = 0
    async function refresh() {
      try {
        const { data } = await request<UpdateJob>(`/system/node/update/${job.id}`, { token, signal: controller.signal })
        if (controller.signal.aborted) return
        if (!data) throw new Error('主控未返回更新状态')
        setCurrent(data)
        if (data.state === 'queued' || data.state === 'restarting') timer = window.setTimeout(refresh, 1500)
      } catch (error) {
        if (controller.signal.aborted) return
        if (error instanceof SessionExpired) onExpired(error.message)
        else setError(errorText(error))
      }
    }
    if (job.state === 'queued' || job.state === 'restarting') void refresh()
    return () => { controller.abort(); window.clearTimeout(timer) }
  }, [job, token, onExpired])
  return <div role="status" className="section-stack">
    <strong>节点 #{current.node_id} · {updateLabels[current.state]}</strong>
    {(current.error || error) && <p>{current.error || error}</p>}
  </div>
}

function NodeDetails({ row, close }: { row: Row; close: () => void }) {
  const server = serverOf(row)
  const info = object(server.system_info)
  const state = object(server.system_state)
  const measured = (value: unknown) => typeof value === 'number' ? bytes(value) : '—'
  const hasTelemetry = row.online === true
  const optional = (value: unknown) => hasTelemetry ? measured(value) : '—'
  const runtime = numeric(state.uptime)
  const uptime = !hasTelemetry || runtime <= 0 ? '—' : `${Math.floor(runtime / 86400)} 天 ${Math.floor(runtime % 86400 / 3600)} 小时 ${Math.floor(runtime % 3600 / 60)} 分 ${runtime % 60} 秒`
  const system = [info.platform, info.platform_version].map(value => string(value)).filter(Boolean).join(' ')
  const load = ['load1', 'load5', 'load15'].map(key => typeof state[key] === 'number' ? numeric(state[key]).toFixed(2) : '—').join(' / ')
  const data: [string, string][] = [
    ['出口 IPv4', string(server.ip4) || '—'], ['出口 IPv6', string(server.ip6) || '—'],
    ['设备组 ID', string(row.gid ?? row.id, '—')], ['主机名', string(info.hostname) || '—'],
    ['节点权重', string(server.weight, '1')],
    ['运行时长', uptime], ['启动时间', date(info.boot_time)], ['最近在线', date(server.last_seen)], ['最近规则同步', date(server.last_sync)],
    ['操作系统', system || '—'], ['架构', string(info.arch) || '—'],
    ['节点版本', string(info.version) || '—'], ['CPU 型号', Array.isArray(info.cpu) ? info.cpu.filter(Boolean).join('、') || '—' : '—'],
    ['内存（已用 / 总量）', `${optional(state.mem_used)} / ${measured(info.mem_total)}`],
    ['Swap（已用 / 总量）', `${optional(state.swap_used)} / ${measured(info.swap_total)}`],
    ['硬盘（已用 / 总量）', `${optional(state.disk_used)} / ${measured(info.disk_total)}`],
    ['平均负载（1 / 5 / 15 分钟）', hasTelemetry ? load : '—'], ['进程数', hasTelemetry ? string(state.process_count, '—') : '—'],
    ['累计入站 / 出站流量', hasTelemetry ? `${measured(state.net_in_transfer)} / ${measured(state.net_out_transfer)}` : '—'],
    ['地区', `${nodeRegion(server)}${server.ip_source === 'configured' ? '（按配置地址）' : ''}`],
    ['TCP 连接数', connections(state.tcp_conn_count)], ['UDP 连接数', connections(state.udp_conn_count)],
  ]
  if (string(server.configured_address)) data.push(['配置地址', string(server.configured_address)])
  return <Dialog title={`探针详情 · ${string(row.name)}`} busy={false} onClose={close}>
    <div className="dialog-body"><dl className="details">{data.map(([name, value]) => <div key={name} className="detail-pair"><dt>{name}</dt><dd>{value}</dd></div>)}</dl>
      <p className="muted">连接数统计节点网络命名空间内的在用套接字，含监听端口。</p>
    </div>
    <footer className="dialog-footer"><button className="button" onClick={close}>关闭</button></footer>
  </Dialog>
}

export function Nodes({ context, admin, compact, userId }: { context: Context; admin: boolean; compact: boolean; userId: number }) {
  const initial = useResource<Row[]>('/system/node/status', context)
  const [live, setLive] = useState<Row[] | null>(null)
  const [streaming, setStreaming] = useState(false)
  const [details, setDetails] = useState<unknown>(null)
  const [selected, setSelected] = useState<string[]>([])
  const [group, setGroup] = useState('')
  const { prefs, update, reset } = useProbePreferences(userId)
  const adminView = admin && !prefs.userView
  const foreground = prefs.refresh?.foreground ?? 4000
  const background = prefs.refresh?.background ?? 15000
  const pull = compact || prefs.refresh !== null
  const operations = useOperations(context)
  useEffect(() => {
    let disposed = false
    let timer = 0
    let reconnect = 0
    let socket: WebSocket
    setLive(null)
    const schedulePull = () => {
      window.clearTimeout(timer)
      if (!pull || socket?.readyState !== WebSocket.OPEN) return
      socket.send('pull')
      timer = window.setTimeout(schedulePull, document.hidden ? background : foreground)
    }
    function connect() {
      if (disposed) return
      const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:'
      socket = new WebSocket(
        `${scheme}//${location.host}/api/v1/system/node/${pull ? 'status_ws_pull' : 'status_ws'}`,
        ['hyperrelay-status', `session.${context.token}`],
      )
      socket.onopen = () => {
        setStreaming(true)
        schedulePull()
      }
      socket.onmessage = event => {
        try {
          const snapshot: unknown = JSON.parse(String(event.data))
          if (Array.isArray(snapshot)) setLive(snapshot)
        } catch { /* Keep the last complete snapshot. */ }
      }
      socket.onclose = () => {
        window.clearTimeout(timer)
        if (!disposed) { setStreaming(false); reconnect = window.setTimeout(connect, 5000) }
      }
    }
    connect()
    document.addEventListener('visibilitychange', schedulePull)
    return () => {
      disposed = true; document.removeEventListener('visibilitychange', schedulePull)
      window.clearTimeout(timer); window.clearTimeout(reconnect); socket?.close()
    }
  }, [context.token, pull, foreground, background])
  const rawRows = live ?? initial.data ?? []
  const rows: Row[] = rawRows.flatMap((groupRow): Row[] => {
    const servers = Array.isArray(groupRow.servers) && groupRow.servers.length ? groupRow.servers.map(object) : []
    if (servers.length <= 1) {
      return [{ ...groupRow, gid: groupRow.gid ?? groupRow.id, group_name: string(groupRow.name) }]
    }
    return servers.map((server, idx) => ({
      ...groupRow,
      id: string(server.handle, `${groupRow.id}-${idx + 1}`),
      gid: groupRow.gid ?? groupRow.id,
      group_name: string(groupRow.name),
      name: string(server.name, `${string(groupRow.name)} #${idx + 1}`),
      online: server.online ?? groupRow.online,
      servers: [server],
    }))
  })
  const groupId = (row: Row) => string(row.gid ?? row.id)
  const rowId = (row: Row) => string(row.id)
  const groupRows = rows.filter(row => !group || groupId(row) === group)
  const order = new Map(prefs.order.map((id, index) => [id, index]))
  const sortValue = (row: Row) => {
    const server = serverOf(row)
    const info = object(server.system_info)
    switch (prefs.sort) {
      case 'name': return string(row.name)
      case 'hostname': return string(info.hostname)
      case 'ip4': case 'ip6': return string(server[prefs.sort])
      case 'boot': return numeric(info.boot_time)
      default: return order.get(rowId(row)) ?? prefs.order.length
    }
  }
  const visibleRows = prefs.sort === 'default' ? (prefs.descend ? [...groupRows].reverse() : groupRows) : [...groupRows].sort((a, b) => {
    const left = sortValue(a), right = sortValue(b)
    const difference = typeof left === 'number' && typeof right === 'number' ? left - right
      : String(left).localeCompare(String(right), 'zh-CN', { numeric: true })
    return prefs.descend && prefs.sort !== 'manual' ? -difference : difference
  })
  const name = (row: Row) => (prefs.notesFirst ? prefs.notes[rowId(row)] : '') || string(row.name)
  const online = rows.filter(row => row.online).length
  const updatable = rows.filter(row => serverOf(row).remote_update === true)
  const eligible = new Set(updatable.map(row => string(serverOf(row).handle)))
  const targets = selected.filter(handle => eligible.has(handle))
  const detail = rows.find(row => row.id === details)
  function updateNodes(nodes: string[], title: string, description: string, all = false) {
    operations.open({ title, description, run: async () => {
      const jobs: UpdateJob[] = []
      const failed: { node: string; error: string }[] = []
      for (const target of all ? nodes.map(node => [node]) : [nodes]) {
        try {
          const { data } = await request<UpdateJob[]>('/system/node/update', { token: context.token, method: 'POST', body: { target } })
          if (!data?.length) throw new Error('主控未返回更新任务')
          jobs.push(...data)
        } catch (error) {
          if (!all || error instanceof SessionExpired) throw error
          failed.push({ node: target[0], error: errorText(error) })
        }
      }
      operations.setResult(<div className="section-stack">{jobs.map(job => <UpdateStatus key={job.id} job={job} context={context} />)}
        {failed.map(item => <p key={item.node} className="notice">{string(rows.find(row => serverOf(row).handle === item.node)?.name, item.node)} · {item.error}</p>)}</div>)
      setSelected(previous => previous.filter(handle => !nodes.includes(handle)))
    } })
  }
  function move(row: Row, offset: number) {
    const index = visibleRows.indexOf(row)
    const other = visibleRows[index + offset]
    if (!other) return
    const local = visibleRows.map(rowId)
    local[index] = rowId(other)
    local[index + offset] = rowId(row)
    const known = new Set(local)
    update({ order: [...local, ...prefs.order.filter(id => !known.has(id))], sort: 'manual', descend: false })
  }
  function editNote(row: Row) {
    operations.open({ title: '本地备注', description: '备注保存在当前浏览器的账号偏好。', initial: { note: prefs.notes[rowId(row)] ?? '' },
      fields: [{ key: 'note', label: '备注' }], run: async ({ note }) => { update({ notes: { ...prefs.notes, [rowId(row)]: string(note).trim().slice(0, 160) } }) },
    })
  }
  const columns: Column[] = [
    { key: 'name', label: '节点', render: row => name(row) },
    { key: 'gType', label: '类型', render: row => typeLabel(row.gType) },
    { key: 'online', label: '状态', render: row => <span className={`status-badge ${row.online ? 'success' : 'muted'}`}><i />{row.online ? '在线' : '离线'}</span> },
  ]
  if (adminView && !compact) columns.push(
    { key: 'region', label: '地区', render: row => nodeRegion(serverOf(row)) },
    { key: 'cpu', label: 'CPU', render: row => row.online ? `${numeric(object(serverOf(row).system_state).cpu).toFixed(1)}%` : '—' },
    { key: 'mem', label: '内存', render: row => row.online ? bytes(object(serverOf(row).system_state).mem_used) : '—' },
    { key: 'disk', label: '硬盘', render: row => {
      if (!row.online) return '—'
      const server = serverOf(row)
      const used = object(server.system_state).disk_used
      const total = object(server.system_info).disk_total
      if (typeof used !== 'number' || typeof total !== 'number' || total <= 0 || used < 0 || used > total) return '—'
      return <div className="probe-disk-usage digits">
        <div>{(100 * used / total).toFixed(1)}%</div>
        <small className="muted">{bytes(used)} / {bytes(total)}</small>
      </div>
    } },
    { key: 'net', label: '入站 / 出站', render: row => {
      const state = object(serverOf(row).system_state)
      return row.online ? `${bytes(state.net_in_speed)}/s / ${bytes(state.net_out_speed)}/s` : '—'
    } }, { key: 'connections', label: 'TCP / UDP 连接', render: row => {
      const state = object(serverOf(row).system_state)
      return <span className="digits">{connections(state.tcp_conn_count)} / {connections(state.udp_conn_count)}</span>
    } }, { key: 'last_seen', label: '最后在线', render: row => date(serverOf(row).last_seen) },
  )
  if (adminView) columns.unshift({ key: 'select', label: '选择', render: row => {
    const server = serverOf(row)
    const handle = string(server.handle)
    const checked = targets.includes(handle)
    return <input type="checkbox" aria-label={`选择节点 ${string(row.name)}`} checked={checked}
      disabled={server.remote_update !== true || (!checked && targets.length >= 16)} onChange={event => {
        setSelected(event.target.checked ? [...targets, handle] : targets.filter(node => node !== handle))
      }} />
  } })
  const actions = (row: Row) => {
      const server = serverOf(row)
      const handle = encodeURIComponent(string(server.handle))
      return <>
        <IconAction label="本地备注" icon={<StickyNote size={16} />} onClick={() => editNote(row)} />
        {prefs.sort === 'manual' && <>
          <IconAction label="上移" icon={<ArrowUp size={16} />} disabled={row === visibleRows[0]} onClick={() => move(row, -1)} />
          <IconAction label="下移" icon={<ArrowDown size={16} />} disabled={row === visibleRows.at(-1)} onClick={() => move(row, 1)} />
        </>}
        {adminView && <>
        <IconAction label="详情" icon={<Info size={16} />} onClick={() => setDetails(row.id)} />
        {server.remote_terminal === true && <IconAction label="终端" href={`#/terminal/${handle}`} icon={<TerminalSquare size={16} />} />}
        <IconAction label="更新" tooltip="更新节点" icon={<ArrowUpCircle size={16} />} disabled={server.remote_update !== true} onClick={() => updateNodes([string(server.handle)],
          '更新节点', `「${string(row.name)}」将安装主控发布的签名版本并重启。`)} />
        {['DeviceGroupType_OutboundBySite', 'DeviceGroupType_OutboundByUser'].includes(string(row.gType)) && <IconAction label="权重" tooltip="调整权重" icon={<SlidersHorizontal size={16} />} onClick={() => operations.open({ title: '调整节点权重', initial: { value: server.weight },
          fields: [{ key: 'value', label: '权重', type: 'number', min: 0, max: 10, step: 1, required: true }],
          run: async data => { await operations.mutate(`/system/node/weight/${row.gid ?? row.id}/${handle}`, 'PUT', data); initial.refresh() },
        })} />}
        <IconAction label={row.online ? '断开' : '删除离线'} tooltip={row.online ? '断开节点' : '删除离线节点'} icon={row.online ? <Unplug size={16} /> : <Trash2 size={16} />} danger
          onClick={() => operations.open({ title: row.online ? '断开节点' : '删除离线节点', description: string(row.name),
            run: async () => { await operations.mutate(`/system/node/kick/${handle}`, 'POST'); initial.refresh() },
          })} />
        </>}
      </>
  }
  const totals = (group: Row[]) => group.reduce(([down, up], row) => {
    const servers = Array.isArray(row.servers) ? row.servers.map(object) : []
    for (const server of servers) if (server.online) {
      const state = object(server.system_state)
      down += numeric(state.net_in_speed)
      up += numeric(state.net_out_speed)
    }
    return [down, up]
  }, [0, 0])
  const groups = [...new Map(rows.map(row => [groupId(row), string(row.group_name ?? row.name)])).entries()]
  return <><PageTitle title="节点探针" description={streaming ? '实时更新已连接' : '使用最近一次节点快照'}>
    <a className="button" href={compact ? '#/nodes' : '#/nodes/compact'}>{compact ? '详细视图' : '紧凑视图'}</a>
    {adminView && <button className="button" disabled={!targets.length} onClick={() => updateNodes(targets, '批量更新节点',
      `选中的 ${targets.length} 台节点将安装主控发布的签名版本并重启。`)}>批量更新{targets.length ? `（${targets.length}）` : ''}</button>}
    {adminView && <button className="button" disabled={!eligible.size} onClick={() => updateNodes([...eligible], '更新所有可升级节点',
      `逐台提交 ${eligible.size} 个更新请求，结果按节点显示。`, true)}>更新全部可升级节点</button>}
    {adminView && <button className="button" onClick={() => operations.open({ title: '清理离线节点',
      run: async () => { await operations.mutate('/system/node/kick/offline', 'POST'); initial.refresh() },
    })}>清理离线节点</button>}
  </PageTitle>{operations.components}{!live && <LoadState {...initial} />}
    {adminView && detail && <NodeDetails row={detail} close={() => setDetails(null)} />}
    <Metrics items={[[ '节点总数', rows.length ], [ '在线', online ], [ '离线', rows.length - online ]]} />
    <section className="panel-block section-stack">
      <div className="page-actions">
        <label className="field">设备组<select value={group} onChange={event => setGroup(event.target.value)}><option value="">全部设备组</option>
          {groups.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
        </select></label>
        <label className="field">节点排序<select value={prefs.sort} onChange={event => {
          const sort = probeSorts.find(option => option.value === event.target.value)?.value ?? 'default'
          update({ sort })
        }}>{probeSorts.filter(option => adminView || ['default', 'manual', 'name'].includes(option.value)).map(option =>
          <option key={option.value} value={option.value}>{option.label}</option>)}</select></label>
        <button type="button" className="button" disabled={prefs.sort === 'manual'} onClick={() => update({ descend: !prefs.descend })}>{prefs.descend ? '降序' : '升序'}</button>
        <button type="button" className="button" onClick={() => update({ view: prefs.view === 'table' ? 'cards' : 'table' })}>{prefs.view === 'table' ? '卡片视图' : '表格视图'}</button>
        {admin && <button type="button" className="button" onClick={() => { setSelected([]); update({ userView: adminView, sort: 'default' }) }}>{adminView ? '切换到用户视角' : '切换到管理员视角'}</button>}
      </div>
      <details><summary>探针偏好</summary><div className="page-actions">
        <button className="button compact" onClick={() => update({ notesFirst: !prefs.notesFirst })}>{prefs.notesFirst ? '使用设备名称作为标题' : '优先显示本地备注'}</button>
        <button className="button compact" onClick={() => operations.open({ title: '刷新间隔设置', initial: { foreground, background },
          fields: [{ key: 'foreground', label: '前台间隔（毫秒）', type: 'number', required: true, min: 2000, max: 300000, step: 1 },
            { key: 'background', label: '后台间隔（毫秒）', type: 'number', required: true, min: 2000, max: 300000, step: 1 }],
          run: async values => { update({ refresh: probeRefresh(values.foreground, values.background) }) },
        })}>刷新间隔</button>
        <button className="button compact" onClick={() => operations.open({ title: '重置探针偏好', description: '清除当前账号在本浏览器的备注、排序和显示设置。',
          run: async () => { reset(); setGroup('') },
        })}>重置探针偏好</button>
      </div></details>
      {adminView && <details><summary>设备组流量汇总</summary><dl className="details">
        {groups.filter(([id]) => !group || id === group).map(([id, label]) => {
          const [down, up] = totals(rows.filter(row => groupId(row) === id))
          return <div className="detail-pair" key={id}><dt>{label}</dt><dd>{bytes(down)}/s 入站 · {bytes(up)}/s 出站</dd></div>
        })}
      </dl></details>}
    </section>
    {prefs.view === 'table' ? <DataTable rows={visibleRows} columns={columns} refresh={initial.refresh} actions={actions} />
      : <div className="section-stack"><div><button className="button compact" onClick={initial.refresh}>刷新节点</button></div>
        <div className="content-grid">{visibleRows.map(row => <section className="panel-block section-stack probe-card" key={rowId(row)}>
          <h3>{name(row)}</h3>
          <dl className="details">{columns.filter(column => column.key !== 'name').map(column => <div className="detail-pair" key={column.key}>
            <dt>{column.label}</dt><dd>{column.render ? column.render(row) : string(row[column.key], '—')}</dd></div>)}</dl>
          <div className="row-actions">{actions(row)}</div>
        </section>)}</div>{!visibleRows.length && <p className="muted">暂无节点</p>}</div>}
    {adminView && <p className="muted probe-attribution"><a href="https://db-ip.com" target="_blank" rel="noopener noreferrer">IP 地区数据来自 DB-IP</a></p>}
  </>
}

export function LookingGlass({ context }: { context: Context }) {
  const nodes = useResource<Row[]>('/system/node/status', context)
  const operations = useOperations(context)
  const groupList = useRef<HTMLDivElement>(null)
  const members = (row: Row): Row[] => Array.isArray(row.servers) ? row.servers.map(server => ({ ...object(server), online: object(server).online ?? row.online })) : []
  const online = (nodes.data ?? []).flatMap(members).filter(server => server.online && string(server.handle))
  function ping(server?: Row) {
    operations.open({ title: '发起拨测', description: server ? `从「${string(server.name)}」执行 Ping。` : undefined,
      fields: [
        ...(!server ? [{ key: 'handle', label: '节点', required: true, options: online.map(item => ({ label: string(item.name), value: string(item.handle) })) }] : []),
        { key: 'target', label: '目标主机或 IP', required: true },
      ], run: async data => {
        const { data: output } = await request<string>('/user/devicegroup/looking_glass', {
          method: 'POST', body: { ...data, handle: server?.handle ?? data.handle, method: 'ping' }, token: context.token,
        })
        operations.setResult(<pre className="result-text">{output}</pre>)
      },
    })
  }
  function expandGroups(expanded: boolean) {
    groupList.current?.querySelectorAll('details').forEach(group => { group.open = expanded })
  }
  return <><PageTitle title="网络拨测" description="从指定的在线节点执行 Ping。">
    <button type="button" className="button" onClick={nodes.refresh} disabled={nodes.loading}>刷新节点</button>
  </PageTitle>
    {operations.components}<LoadState {...nodes} />
    <section className="panel-block section-stack">
      <Activity size={24} className="accent" />
      <h2>Ping 连通性</h2>
      {nodes.data && !online.length && <p className="muted">暂无可用的在线节点。</p>}
      <div className="page-actions"><button className="button primary" disabled={!online.length} onClick={() => ping()}>开始拨测</button>
        {!!nodes.data?.length && <><button className="button" onClick={() => expandGroups(true)}>展开全部</button>
          <button className="button" onClick={() => expandGroups(false)}>折叠全部</button></>}
      </div>
      <div className="section-stack" ref={groupList}>{nodes.data?.map(group => {
        const list = members(group)
        return <details key={string(group.id)} className="probe-group" open>
          <summary>{string(group.name)} <span className={`status-badge ${group.online ? 'success' : 'muted'}`}>{group.online ? '在线' : '离线'}</span>
            <span className="muted probe-group-meta">{typeLabel(group.gType ?? group.type)} · {list.filter(server => server.online).length} 台在线</span></summary>
          <div className="probe-node-list">
            {list.map((row, index) => <div className="probe-node-row" key={string(row.handle, String(index))}>
              <span className="probe-node-name">{string(row.name, '—')}</span>
              <span className="probe-node-status">{row.online ? '在线' : '离线'}</span>
              <span className="probe-node-action">
                <IconAction label="Ping" icon={<Activity size={16} />} disabled={!row.online || !string(row.handle)} onClick={() => ping(row)} />
              </span>
            </div>)}
            {!list.length && <div className="probe-node-empty muted">暂无节点</div>}
          </div>
        </details>
      })}</div>
    </section>
  </>
}

export function Terminal({ handle, context }: { handle: string; context: Context }) {
  const [session, setSession] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function connect() {
    setBusy(true)
    setError('')
    try {
      const { data } = await request<string>(`/system/node/terminal/${encodeURIComponent(handle)}`, { token: context.token, method: 'POST' })
      if (!data || !/^[a-f0-9]{48}$/.test(data)) throw new Error('主控未返回有效的终端会话')
      setSession(data)
    } catch (error) {
      if (error instanceof SessionExpired) context.onExpired(error.message)
      else setError(errorText(error))
    } finally { setBusy(false) }
  }
  return <><PageTitle title="节点终端"><a className="button" href="#/nodes">返回节点探针</a></PageTitle>
    <section className="panel-block section-stack"><TerminalSquare size={23} className="accent" />
      <h2>远程终端</h2><p className="muted">节点 {handle}</p>
      <div>{session ? <button type="button" className="button" onClick={() => setSession('')}>断开终端</button> :
        <button type="button" className="button primary" disabled={busy} onClick={connect}>{busy ? '正在连接…' : '连接终端'}</button>}</div>
      {error && <p className="notice" role="alert">{error}</p>}
      {session && <iframe className="node-terminal-frame" title="节点交互终端" src={`/terminal.html?console=1#${encodeURIComponent(session)}`} />}
    </section>
  </>
}
