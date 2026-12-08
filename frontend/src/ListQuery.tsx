import { useState } from 'react'
import type { Field } from './PageParts'

type Choice = { value: string; label: string }
type SearchField = Pick<Field, 'key' | 'label' | 'options'> & { digits?: boolean }
export type ListQuerySpec = {
  search?: SearchField[]
  selects?: { key: string; label: string; options: Choice[]; multiple?: boolean }[]
  sorts?: Choice[]
  sortLabel?: string
  sortKeys?: [string, string]
  encodedFilters?: boolean
  pageSizeKey?: string
}

export const listSizes = [10, 15, 20, 50, 100, 200, 500, 1000]

export function usePageSize(key: string | undefined, fallback = 20) {
  const [size, setSize] = useState(() => {
    if (key) {
      try {
        const stored = Number(localStorage.getItem('hyperrelay.console.page-size.' + key))
        if (listSizes.includes(stored)) return stored
      } catch { /* Storage is optional. */ }
    }
    return fallback
  })
  return [size, (value: number) => {
    setSize(value)
    if (key) {
      try { localStorage.setItem('hyperrelay.console.page-size.' + key, String(value)) } catch { /* Storage is optional. */ }
    }
  }] as const
}

export function useListQuery(paged: boolean, spec: ListQuerySpec = {}, onChange?: () => void) {
  const [page, setPage] = useState(1)
  const [size, setSize] = usePageSize(spec.pageSizeKey)
  const [draft, setDraft] = useState<Record<string, string>>({})
  const [filters, setFilters] = useState<Record<string, string>>({})
  const [checked, setChecked] = useState<Record<string, string[]>>({})
  const [sort, setSort] = useState(spec.sorts?.[0]?.value ?? '')
  const fields = spec.search ?? []
  const params = new URLSearchParams()
  if (paged) { params.set('page', String(page)); params.set('size', String(size)) }
  const active = Object.entries(filters).filter(([, value]) => value !== '')
  const filtered = { ...Object.fromEntries(active.map(([key, value]) => [key, [value]])), ...Object.fromEntries(Object.entries(checked).filter(([, values]) => values.length > 0)) }
  if (spec.encodedFilters && Object.keys(filtered).length) params.set('filter', JSON.stringify(filtered))
  else for (const [key, value] of active) params.set(key, value)
  if (sort) {
    const [key, direction] = sort.split(':')
    const [orderKey, directionKey] = spec.sortKeys ?? ['order', 'desc']
    params.set(orderKey, key)
    params.set(directionKey, direction)
  }

  function resetPage() { setPage(1); onChange?.() }
  function changePage(value: number) { setPage(value); onChange?.() }
  function changeFilter(key: string, value: string) {
    setFilters(current => ({ ...current, [key]: value }))
    resetPage()
  }
  const controls = (fields.length || spec.selects?.length || spec.sorts?.length || paged) ? <div className="list-query">
    {fields.length > 0 && <form className="list-query-search" onSubmit={event => {
      event.preventDefault()
      setFilters(current => ({ ...current, ...Object.fromEntries(fields.map(field => [field.key, (draft[field.key] ?? '').trim()])) }))
      resetPage()
    }}>
      {fields.map(({ key, label, options, digits }) => <label className="query-field" key={key}>
        <span className="sr-only">{label}</span>
        {options ? <select name={key} value={draft[key] ?? ''} onChange={event => setDraft(current => ({ ...current, [key]: event.target.value }))}>
          <option value="">{label}</option>{options.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
        </select> : <input type="search" name={key} aria-label={label} placeholder={label} value={draft[key] ?? ''}
          inputMode={digits ? 'numeric' : undefined} pattern={digits ? '[0-9]+' : undefined} onChange={event => {
          const value = event.target.value
          setDraft(current => ({ ...current, [key]: value }))
          if (!value && filters[key]) changeFilter(key, '')
        }} />}
      </label>)}
      <button className="button compact" type="submit">搜索</button>
    </form>}
    <div className="page-actions">
      {spec.selects?.map(field => {
        const values = checked[field.key] ?? []
        const setChoices = (next: string[]) => { setChecked(current => ({ ...current, [field.key]: next })); resetPage() }
        return <div className="list-query-choice" key={field.key}>
          <select name={field.key} aria-label={field.label} value={field.multiple ? values.length > 1 ? '__multiple' : values[0] ?? '' : filters[field.key] ?? ''}
            onChange={event => field.multiple ? setChoices(event.target.value ? [event.target.value] : []) : changeFilter(field.key, event.target.value)}>
            {field.options.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
            {field.multiple && values.length > 1 && <option value="__multiple" disabled>{field.label} · 已选 {values.length} 项</option>}
          </select>
          {field.multiple && <details className="list-query-multiple"><summary>多选{field.label}</summary>
            <div className="section-stack">{field.options.filter(option => option.value).map(option => <label key={option.value}>
              <input type="checkbox" checked={values.includes(option.value)} onChange={event => setChoices(event.target.checked
                ? [...values, option.value] : values.filter(value => value !== option.value))} /> {option.label}
            </label>)}</div>
          </details>}
        </div>
      })}
      {spec.sorts && <select aria-label={spec.sortLabel ?? '排序'} value={sort} onChange={event => { setSort(event.target.value); resetPage() }}>
        {spec.sorts.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
      </select>}
      {paged && <select aria-label="每页条数" value={size} onChange={event => { setSize(Number(event.target.value)); resetPage() }}>
        {listSizes.filter(value => value !== 15).map(value => <option key={value} value={value}>每页 {value} 条</option>)}
      </select>}
      {Object.keys(filtered).length > 0 && <button type="button" className="button compact" onClick={() => { setDraft({}); setFilters({}); setChecked({}); resetPage() }}>清除筛选</button>}
    </div>
  </div> : null

  return { page, size, controls, changePage, suffix: params.size ? `?${params}` : '' }
}
