import type { DeviceGroup, Rule } from './api'

function readObject(value: unknown): Record<string, unknown> {
  try {
    const obj: unknown = typeof value === 'string' ? JSON.parse(value) : value
    return obj && typeof obj === 'object' && !Array.isArray(obj) ? obj as Record<string, unknown> : {}
  } catch {
    return {}
  }
}

export function ruleConfig(rule: Rule) {
  let config = readObject(rule.config)
  for (let depth = 0; depth < 5 && config.config; depth++) {
    if (config.dest != null || config.dest_policy != null || config.target_host != null) break
    const inner = readObject(config.config)
    if (!Object.keys(inner).length) break
    config = inner
  }

  const splitTargets = (raw: unknown) => {
    const values: unknown[] = Array.isArray(raw) ? raw : typeof raw === 'string' ? raw.split('\n') : []
    return values.filter((value): value is string => typeof value === 'string' && !!value.trim()).map(value => value.trim())
  }
  let targets = splitTargets(config.dest)
  if (!targets.length) targets = splitTargets(config.targets)
  if (!targets.length && typeof config.target_host === 'string' && config.target_port) {
    const host = config.target_host.replace(/^\[|\]$/g, '')
    targets = [`${host.includes(':') ? '[' + host + ']' : host}:${config.target_port}`]
  }
  const rawTls = Array.isArray(config.tls) ? config.tls : (config.tls && typeof config.tls === 'object' ? [config.tls] : [])
  const tls = rawTls
    .filter((item): item is Record<string, unknown> => !!item && typeof item === 'object')
    .map(item => ({
      sni: typeof item.sni === 'string' ? item.sni.trim() : '',
      alpn: Array.isArray(item.alpn) ? item.alpn.filter((v): v is string => typeof v === 'string' && !!v.trim()) : [],
      cert: typeof item.cert === 'string' ? item.cert : '',
      key: typeof item.key === 'string' ? item.key : '',
    }))
  return { protocol: typeof config.protocol === 'string' && config.protocol ? config.protocol : 'tcp', targets, tls, config }
}

export function directPolicy(group?: DeviceGroup) {
  const policy = readObject(group?.config).direct_policy
  return policy === 1 || policy === 2 ? policy : 0
}

export function tlsInboundPolicy(group?: DeviceGroup) {
  const policy = readObject(group?.config).tls_inbound_policy
  return policy === 1 || policy === 2 ? policy : 0
}

export function ruleStatus(rule: Rule) {
  if (rule.paused) return { label: '已暂停', tone: 'muted' }
  if (rule.quota_blocked) return { label: '额度受限', tone: 'warning' }
  if (rule.status === 'ForwardRuleStatus_Failed' || rule.status === 'failed') return { label: '下发异常', tone: 'error' }
  return { label: '已启用', tone: 'success' }
}

export const protocolName = (protocol: string) => protocol === 'all' ? 'TCP + UDP' : protocol.toUpperCase()

export function entryHost(connectHost = '') {
  const raw = connectHost.trim()
  if (!raw) return ''
  if (raw.startsWith('[')) {
    const end = raw.indexOf(']')
    return end > 1 ? raw.slice(0, end + 1) : raw
  }
  const first = raw.indexOf(':')
  const last = raw.lastIndexOf(':')
  if (first !== -1 && first !== last) return `[${raw}]`
  return first > 0 ? raw.slice(0, first) : raw
}

export function entryEndpoint(connectHost: string | undefined, port: number) {
  const host = entryHost(connectHost)
  return host && port > 0 ? `${host}:${port}` : ''
}
