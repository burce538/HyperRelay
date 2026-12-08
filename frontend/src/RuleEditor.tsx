import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ChevronDown, X } from 'lucide-react'
import { errorText, type DeviceGroup, type Rule, type RuleChange } from './api'
import { directPolicy, entryHost, protocolName, ruleConfig } from './ruleConfig'

export function Dialog({ title, busy, children, onClose }: {
  title: string; busy: boolean; children: ReactNode; onClose: () => void
}) {
  const element = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = element.current!
    dialog.showModal()
    return () => { if (dialog.open) dialog.close() }
  }, [])

  return (
    <dialog ref={element} className="dialog" aria-labelledby="dialog-title" onCancel={event => {
      event.preventDefault()
      if (!busy) onClose()
    }}>
      <header className="dialog-header">
        <h2 id="dialog-title">{title}</h2>
        <button className="icon-button" type="button" aria-label="关闭" data-tooltip="关闭" onClick={onClose} disabled={busy}><X size={20} /></button>
      </header>
      {children}
    </dialog>
  )
}

export function RuleEditor({ rule, copy, groups, onSave, onClose }: {
  rule?: Rule
  copy?: Rule
  groups: DeviceGroup[]
  onSave: (change: RuleChange) => Promise<void>
  onClose: () => void
}) {
  const template = rule ?? copy
  const initial = template ? ruleConfig(template) : { protocol: 'tcp', targets: [] }
  const inbounds = groups.filter(group => group.type === 'DeviceGroupType_Inbound')
  const outbounds = groups.filter(group => group.type.startsWith('DeviceGroupType_Outbound') || group.type === 'DeviceGroupType_ChainOutbound')
  const [ingress, setIngress] = useState(() => template?.device_group_in || 0)
  const [egress, setEgress] = useState(() => template ? String(template.device_group_out) : '')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const inbound = inbounds.find(group => group.id === ingress)
  const policy = directPolicy(inbound)
  const canDirect = !!ingress && (policy !== 0 || (!inbound && rule?.device_group_out === 0))
  const permittedOutbounds = outbounds.filter(group => permittedPair(inbound, group))
  const outlet = policy === 2 ? '0' : egress

  function changeIngress(id: number) {
    const selected = inbounds.find(group => group.id === id)
    const policy = directPolicy(selected)
    setIngress(id)
    const existing = outbounds.find(group => String(group.id) === egress)
    if (policy === 2) setEgress('0')
    else if (existing && permittedPair(selected, existing)) setEgress(egress)
    else setEgress(policy === 1 ? '0' : '')
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const fields = new FormData(event.currentTarget)
    const name = String(fields.get('name')).trim()
    const port = Number(fields.get('port'))
    const protocol = String(fields.get('protocol'))
    const targets = String(fields.get('targets')).split('\n').map(target => target.trim()).filter(Boolean)
    if (!name || !targets.length) {
      setError('请输入规则名称和至少一个目标地址')
      return
    }
    const change: RuleChange = {}
    if (!rule || name !== rule.name) change.name = name
    if (port && port !== rule?.listen_port) change.listen_port = port
    if (ingress !== rule?.device_group_in) change.device_group_in = ingress
    if (outlet !== '' && Number(outlet) !== rule?.device_group_out) change.device_group_out = Number(outlet)
    if (!rule || protocol !== initial.protocol) change.protocol = protocol
    if (!rule || targets.join('\n') !== initial.targets.join('\n')) change.dest = targets
    if (!Object.keys(change).length) {
      onClose()
      return
    }
    setError('')
    setBusy(true)
    try {
      await onSave(change)
    } catch (error) {
      setError(errorText(error))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog title={rule ? '编辑规则' : copy ? '复制规则' : '新建规则'} busy={busy} onClose={onClose}>
      <form onSubmit={submit}>
        <div className="dialog-body">
          {error && <p className="notice" role="alert">{error}</p>}
          <label className="field">规则名称<input name="name" autoFocus required maxLength={160} defaultValue={rule?.name ?? (copy ? `${copy.name.slice(0, 156)} 副本` : undefined)} placeholder="例如：办公网关" /></label>
          <div className="field-grid">
            <label className="field">入口设备组
              <span className="select-wrap">
                <select value={ingress || ''} required onChange={event => changeIngress(Number(event.target.value))}>
                  <option value="" disabled>选择入口</option>
                  {rule && rule.device_group_in > 0 && !inbounds.some(group => group.id === rule.device_group_in) &&
                    <option value={rule.device_group_in}>原入口 #{rule.device_group_in}</option>}
                  {inbounds.map(group => <option key={group.id} value={group.id}>{group.name}</option>)}
                </select>
                <ChevronDown size={16} />
              </span>
              {entryHost(inbound?.connect_host) && <small className="muted">入口地址 {entryHost(inbound?.connect_host)}</small>}
            </label>
            <label className="field">出口设备组
              <span className="select-wrap">
                <select aria-label="出口设备组" value={outlet} required disabled={!ingress || policy === 2} onChange={event => setEgress(event.target.value)}>
                  <option value="" disabled>选择出口</option>
                  {canDirect && <option value="0">直接转发</option>}
                  {rule && ingress === rule.device_group_in && rule.device_group_out > 0 && !permittedOutbounds.some(group => group.id === rule.device_group_out) &&
                    <option value={rule.device_group_out}>原出口 #{rule.device_group_out}</option>}
                  {policy !== 2 && permittedOutbounds.map(group => <option key={group.id} value={group.id}>{group.name}</option>)}
                </select>
                <ChevronDown size={16} />
              </span>
            </label>
          </div>
          {!inbounds.length && !ingress && <p className="muted field-help">暂无可用入口，请联系管理员配置设备组。</p>}
          {inbound && permittedOutbounds.length < outbounds.length && <p className="muted field-help">出口列表已按出入口配对限制筛选。</p>}
          <div className="field-grid">
            <label className="field">监听端口
              <input name="port" type="number" min={1} max={65535} defaultValue={rule?.listen_port || ''} required={!!rule} placeholder="留空自动分配" />
              {inbound?.port_range && <small className="muted">允许范围 {inbound.port_range}</small>}
            </label>
            <label className="field">协议
              <span className="select-wrap"><select name="protocol" defaultValue={initial.protocol}>
                {!['tcp', 'udp', 'all'].includes(initial.protocol) && <option value={initial.protocol}>{protocolName(initial.protocol)}</option>}
                <option value="tcp">TCP</option><option value="udp">UDP</option><option value="all">TCP + UDP</option>
              </select><ChevronDown size={16} /></span>
            </label>
          </div>
          <label className="field">目标地址
            <textarea name="targets" rows={3} required defaultValue={initial.targets.join('\n')} placeholder="service.example.com:443" />
            <small className="muted">每行一个主机和端口，IPv6 地址使用方括号。</small>
          </label>
        </div>
        <footer className="dialog-footer">
          <button className="button" type="button" onClick={onClose} disabled={busy}>取消</button>
          <button className="button primary" type="submit" disabled={busy}>{busy ? '保存中…' : rule ? '保存修改' : '创建规则'}</button>
        </footer>
      </form>
    </Dialog>
  )
}

function permittedPair(inbound: DeviceGroup | undefined, outbound: DeviceGroup) {
  if (!inbound) return true
  const ids = (value = '') => value.split(',').map(item => item.trim()).filter(item => /^-?\d+$/.test(item)).map(Number)
  const exits = ids(inbound.allowed_out)
  const entries = ids(outbound.allowed_in)
  if (inbound.allowed_out?.includes('禁止单端') && outbound.type === 'DeviceGroupType_OutboundByUser') return false
  return (!exits.length || exits.includes(outbound.id)) && (!entries.length || entries.includes(inbound.id))
}
