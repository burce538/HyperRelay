import { useState } from 'react'
import { jsonObject, numeric, object, string, type Row } from './PageParts'

type Choice = { label: string; value: string }
const chainType = 'DeviceGroupType_ChainOutbound'
const inboundType = 'DeviceGroupType_Inbound'
const isOutbound = (type: string) => type.startsWith('DeviceGroupType_Outbound')

export function DeviceRouteFields({ current, types, protocols, groups }: { current?: Row; types: Choice[]; protocols: Choice[]; groups: Row[] }) {
  const [type, setType] = useState(string(current?.type))
  let config: Row = {}
  try { config = jsonObject(current?.config) } catch { /* The JSON field can repair invalid legacy data. */ }
  const [chain, setChain] = useState(() => {
    const hops = Array.isArray(config.chain) ? config.chain : []
    return hops.map((hop, key) => ({ key, gid: string(object(hop).gid), mux: object(hop).mux === true }))
  })
  const [nextKey, setNextKey] = useState(chain.length)
  const outbounds = groups.filter(group => isOutbound(string(group.type)))
  const savedProtocol = string(config.protocol)

  return <div className="section-stack">
    <label className="field">设备类型<select name="type" value={type} required onChange={event => setType(event.target.value)}>
      <option value="">请选择</option>{types.map(item => <option value={item.value} key={item.value}>{item.label}</option>)}
    </select></label>
    {type === inboundType && <><label className="field">入口直出策略<select name="direct_policy" defaultValue={numeric(config.direct_policy)}>
      <option value={0}>禁止直出</option><option value={1}>允许直出</option><option value={2}>强制直出</option>
    </select></label>
      <label className="field">TLS 入站策略<select name="tls_inbound_policy" defaultValue={numeric(config.tls_inbound_policy)}>
        <option value={0}>关闭 TLS 入站</option><option value={1}>允许 TLS 入站（支持同端口 SNI 复用）</option><option value={2}>强制仅允许 TLS 入站</option>
      </select></label>
      <label className="probe-checkbox"><span>UDP 源进源出</span><input type="checkbox" name="udp_smart_bind" defaultChecked={config.udp_smart_bind === true} /></label>
      <p className="muted">开启后，已支持此功能的 Linux 入口使用请求抵达的本地地址回复 UDP。</p>
    </>}
    {isOutbound(type) && <>
      <label className="field">备用设备组<select name="fallback_group" defaultValue={numeric(current?.fallback_group)}>
        <option value={0}>未设置</option>
        {numeric(current?.fallback_group) > 0 && !outbounds.some(group => numeric(group.id) === numeric(current?.fallback_group)) &&
          <option value={numeric(current?.fallback_group)}>原备用组 #{string(current?.fallback_group)}</option>}
        {outbounds.map(group => <option key={string(group.id)} value={string(group.id)}>
          {string(group.name)} (#{string(group.id)})</option>)}
      </select></label>
      <label className="field">出口协议<select name="admin_protocol" defaultValue={savedProtocol}>
        <option value="">默认协议</option>
        {savedProtocol && !protocols.some(item => item.value === savedProtocol) && <option value={savedProtocol}>{savedProtocol}</option>}
        {protocols.map(item => <option value={item.value} key={item.value}>{item.label}</option>)}
      </select></label>
    </>}
    {type === chainType && <fieldset className="section-stack"><legend>链式出口节点</legend>
      {chain.map((hop, index) => <div key={hop.key} className="section-stack">
        <label className="field">第 {index + 1} 跳<select name="chain_gid" required value={hop.gid}
          onChange={event => setChain(items => items.map(item => item.key === hop.key ? { ...item, gid: event.target.value } : item))}>
          <option value="">选择出口</option>
          {hop.gid && !outbounds.some(group => string(group.id) === hop.gid) && <option value={hop.gid}>原出口 #{hop.gid}</option>}
          {outbounds.map(group => <option key={string(group.id)} value={string(group.id)} disabled={chain.some(item => item.key !== hop.key && item.gid === string(group.id))}>
            {string(group.name)} (#{string(group.id)})</option>)}
        </select></label>
        <label className="field">连接复用<select name="chain_mux" value={String(hop.mux)} onChange={event => {
          const mux = event.target.value === 'true'
          setChain(items => items.map(item => item.key === hop.key ? { ...item, mux } : item))
        }}><option value="false">关闭</option><option value="true">启用</option></select></label>
        <div className="page-actions">{[-1, 1].map(offset => <button type="button" className="button compact" key={offset}
          disabled={index + offset < 0 || index + offset >= chain.length} onClick={() => setChain(items => {
            const next = [...items]; const other = index + offset
            const item = next[index]; next[index] = next[other]; next[other] = item
            return next
          })}>{offset < 0 ? '上移' : '下移'}</button>)}
          <button type="button" className="button compact danger" onClick={() => setChain(items => items.filter(item => item.key !== hop.key))}>移除节点</button>
        </div>
      </div>)}
      <div><button type="button" className="button compact" disabled={chain.length >= 16} onClick={() => {
        setChain(items => [...items, { key: nextKey, gid: '', mux: false }]); setNextKey(nextKey + 1)
      }}>添加链路节点</button></div>
    </fieldset>}
  </div>
}

export function readDeviceRoute(form: FormData, values: Row, current?: Row): Row {
  const type = string(form.get('type'))
  const config = jsonObject(values.config)
  let original: Row = {}
  try { original = jsonObject(current?.config) } catch { /* Preserve the replacement JSON below. */ }
  if (form.has('direct_policy') && numeric(form.get('direct_policy')) !== numeric(original.direct_policy)) config.direct_policy = numeric(form.get('direct_policy'))
  if (form.has('tls_inbound_policy') && numeric(form.get('tls_inbound_policy')) !== numeric(original.tls_inbound_policy)) config.tls_inbound_policy = numeric(form.get('tls_inbound_policy'))
  if (type === inboundType && form.has('udp_smart_bind') !== (original.udp_smart_bind === true)) {
    config.udp_smart_bind = form.has('udp_smart_bind')
  }
  if (form.has('admin_protocol') && string(form.get('admin_protocol')) !== string(original.protocol)) {
    const value = string(form.get('admin_protocol'))
    if (value) config.protocol = value
    else delete config.protocol
  }
  if (type === chainType) {
    const mux = form.getAll('chain_mux')
    const chain = form.getAll('chain_gid').map((id, index) => ({ gid: Number(id), mux: mux[index] === 'true' }))
    const previous = (Array.isArray(original.chain) ? original.chain : []).map(hop => ({ gid: numeric(object(hop).gid), mux: object(hop).mux === true }))
    if (JSON.stringify(chain) !== JSON.stringify(previous)) config.chain = chain
    if ((!current || current.type !== chainType) && (!Array.isArray(config.chain) || !config.chain.length)) throw new Error('请为链式出口添加至少一个节点')
  }
  let fallbackGroup: number | undefined
  if (isOutbound(type)) {
    if (form.has('fallback_group')) fallbackGroup = numeric(form.get('fallback_group'))
  } else if (numeric(current?.fallback_group) > 0) {
    fallbackGroup = 0
  }
  const { config: raw, ...fields } = values
  const configChanged = JSON.stringify(config) !== JSON.stringify(original) || (typeof current?.config === 'string' && !!current.config && raw !== undefined && !Object.keys(original).length && current.config.trim() !== '{}')
  return {
    ...fields,
    type,
    ...(fallbackGroup !== undefined ? { fallback_group: fallbackGroup } : {}),
    ...(configChanged || !current ? { config } : {}),
  }
}
