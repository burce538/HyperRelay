import { useState } from 'react'
import { numeric, object, string, type Row } from './PageParts'

export const probeSorts = [
  { value: 'default', label: '默认顺序' }, { value: 'manual', label: '手动顺序' },
  { value: 'name', label: '设备组名称' }, { value: 'hostname', label: '主机名' },
  { value: 'ip4', label: 'IPv4 地址' }, { value: 'ip6', label: 'IPv6 地址' }, { value: 'boot', label: '启动时间' },
] as const
type Sort = typeof probeSorts[number]['value']

type Preferences = {
  view: 'table' | 'cards'; sort: Sort; descend: boolean; userView: boolean; notesFirst: boolean;
  order: string[]; notes: Record<string, string>; refresh: { foreground: number; background: number } | null;
}

const defaults: Preferences = {
  view: 'table', sort: 'default', descend: false, userView: false, notesFirst: false, order: [], notes: {}, refresh: null,
}
const minRefresh = 2000
const maxRefresh = 300_000

export function probeRefresh(foreground: unknown, background: unknown) {
  const intervals = [numeric(foreground), numeric(background)]
  if (intervals.some(value => !Number.isInteger(value) || value < minRefresh || value > maxRefresh)) {
    throw new Error('刷新间隔应为 2000 至 300000 毫秒的整数')
  }
  return { foreground: intervals[0], background: intervals[1] }
}

export function useProbePreferences(userId: number) {
  const key = `hyperrelay.console.probe.${userId}`
  const [prefs, setPrefs] = useState<Preferences>(() => {
    try {
      const saved = object(JSON.parse(localStorage.getItem(key) ?? '{}'))
      const refresh = object(saved.refresh)
      return {
        ...defaults, view: saved.view === 'cards' ? 'cards' : 'table', sort: probeSorts.find(option => option.value === saved.sort)?.value ?? 'default',
        descend: saved.descend === true, userView: saved.userView === true, notesFirst: saved.notesFirst === true,
        order: Array.isArray(saved.order) ? saved.order.filter((id): id is string => typeof id === 'string') : [],
        notes: Object.fromEntries(Object.entries(object(saved.notes)).map(([id, note]) => [id, string(note).slice(0, 160)])),
        refresh: saved.refresh ? probeRefresh(refresh.foreground, refresh.background) : null,
      } satisfies Preferences
    } catch { return defaults }
  })

  function update(values: Partial<Preferences>) {
    const next = { ...prefs, ...values }
    setPrefs(next)
    try { localStorage.setItem(key, JSON.stringify(next)) } catch { /* Preferences still work in this tab. */ }
  }

  function reset() {
    setPrefs(defaults)
    try { localStorage.removeItem(key) } catch { /* Preferences still work in this tab. */ }
  }

  return { prefs, update, reset }
}
