export type Account = { id: number; username: string; admin: boolean; allow_device?: boolean; totp_enabled?: boolean }

export type Rule = {
  id: number
  name: string
  paused: boolean
  listen_port: number
  local_listen_port?: number
  device_group_in: number
  device_group_out: number
  config: string
  status: string
  display_traffic?: string
  display_updated_at?: string
  quota_blocked?: boolean
}

export type DeviceGroup = {
  id: number
  name: string
  type: string
  connect_host?: string
  port_range: string
  config: string
  display_protocol?: string
  allowed_in?: string
  allowed_out?: string
}

export type Folder = { id: number; name: string }
export type RuleFilter = '' | 'unpaused' | 'paused' | 'ForwardRuleStatus_Failed'
export type RuleSearch = { gid_in?: string; gid_out?: string; listen_port?: string; dest?: string }

export type RuleChange = {
  name?: string
  listen_port?: number
  device_group_in?: number
  device_group_out?: number
  protocol?: string
  dest?: string[]
  paused?: boolean
  tls?: unknown
  config?: Record<string, unknown>
}

type Reply<T> = { code: number; msg?: string; data?: T; count?: number; rejected_count?: number; logout?: boolean }
export type Method = 'GET' | 'POST' | 'PUT' | 'DELETE'

export class SessionExpired extends Error {}
export class TOTPRequiredError extends Error {}

export function errorText(error: unknown) {
  return error instanceof Error ? error.message : '请求失败，请稍后重试'
}

export async function request<T, Extra = object>(
  path: string,
  { token, method = 'GET', body, signal }: {
    token?: string
    method?: Method
    body?: unknown
    signal?: AbortSignal
  } = {},
) {
  const headers = new Headers({ Accept: 'application/json' })
  if (token) headers.set('Authorization', `Bearer ${token}`)
  if (body !== undefined) headers.set('Content-Type', 'application/json')

  let response: Response
  try {
    response = await fetch(`/api/v1${path}`, {
      method, headers, body: JSON.stringify(body), signal,
      mode: 'same-origin', redirect: 'error', cache: 'no-store',
    })
  } catch (error) {
    if (signal?.aborted) throw error
    throw new Error('无法连接到控制端，请稍后重试')
  }
  if (response.status === 401 && token) throw new SessionExpired('会话已过期，请重新登录')

  const reply = await response.json().catch(() => null) as (Reply<T> & Extra) | null
  if (token && (reply?.logout || reply?.code === 401)) {
    throw new SessionExpired('会话已过期，请重新登录')
  }
  if (!response.ok || reply?.code !== 0) {
    throw new Error(reply?.msg || `请求失败（${response.status}）`)
  }
  return reply
}

export async function authenticate(username: string, password: string, totpCode = '') {
  const headers = new Headers({ Accept: 'application/json', 'Content-Type': 'application/json' })
  let response: Response
  try {
    response = await fetch('/api/v1/auth/login', {
      method: 'POST',
      headers,
      body: JSON.stringify({ username, password, ...(totpCode ? { totp_code: totpCode } : {}) }),
      mode: 'same-origin',
      redirect: 'error',
      cache: 'no-store',
    })
  } catch {
    throw new Error('无法连接到控制端，请稍后重试')
  }
  const reply = await response.json().catch(() => null) as (Reply<string | { totp_required?: boolean }> | null)
  if (reply?.code === 4020 || (reply?.data && typeof reply.data === 'object' && reply.data.totp_required)) {
    throw new TOTPRequiredError(reply?.msg || '请输入两步验证码 (2FA)')
  }
  if (!response.ok || reply?.code !== 0) {
    throw new Error(reply?.msg || `请求失败（${response.status}）`)
  }
  if (typeof reply.data !== 'string' || !reply.data) throw new Error('控制端未返回有效会话')
  return reply.data
}

type BrowserPasswordCredentialCtor = new (data: { id: string; password: string }) => Credential

export function rememberPassword(username: string, password: string) {
  try {
    const Ctor = (window as Window & { PasswordCredential?: BrowserPasswordCredentialCtor }).PasswordCredential
    if (Ctor && navigator.credentials?.store && username && password) {
      void navigator.credentials.store(new Ctor({ id: username, password })).catch(() => {})
    }
  } catch {
    // Ignore unsupported browsers or contexts that reject credential storage.
  }
}

export async function account(token: string, signal?: AbortSignal) {
  const { data } = await request<Account>('/user/info', { token, signal })
  if (!data?.id) throw new Error('无法读取当前账号')
  return data
}

export const logout = (token: string) => request('/auth/logout', { token, method: 'POST' })

export async function listRules(
  token: string, page: number, size: number,
  { status = '', name = '', folder = '', search = {}, sort = '' }: { status?: RuleFilter; name?: string; folder?: string; search?: RuleSearch; sort?: string },
  signal: AbortSignal,
  scope = '/user/forward',
) {
  const query = new URLSearchParams({ page: String(page), size: String(size) })
  const filter: Record<string, string[]> = {}
  if (status) filter.status = [status]
  if (name) filter.name = [name]
  for (const [key, value] of Object.entries(search)) if (value) filter[key] = [value]
  if (Object.keys(filter).length) query.set('filter', JSON.stringify(filter))
  if (folder) query.set('folder_id', folder)
  if (sort) {
    const [order, desc] = sort.split(':')
    query.set('order', order)
    query.set('desc', desc)
  }
  const result = await request<Rule[]>(`${scope}?${query}`, { token, signal })
  return { items: result.data ?? [], total: result.count ?? 0 }
}

export async function listGroups(token: string, signal: AbortSignal, owner?: number) {
  const { data } = await request<DeviceGroup[]>(owner ? `/admin/devicegroup?uid=${owner}` : '/user/devicegroup', { token, signal })
  return data ?? []
}

export const saveRule = (token: string, changes: RuleChange, rule?: Rule, folder?: string, scope = '/user/forward') => {
  const query = folder && folder !== 'unbound' ? `?folder_id=${encodeURIComponent(folder)}` : ''
  const path = rule ? `${scope}/${rule.id}` : `${scope}${query}`
  return request(path, { token, method: 'POST', body: changes })
}

export const deleteRule = (token: string, rule: Rule, scope = '/user/forward') =>
  request(`${scope}/${rule.id}`, { token, method: 'DELETE' })
