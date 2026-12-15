import { useEffect, useState, type CSSProperties } from 'react'
import { Image, Moon, Sun } from 'lucide-react'
import type { Row } from './PageParts'

const themeKey = 'hyperrelay.console.theme'
const preference = window.matchMedia('(prefers-color-scheme: dark)')
type Theme = 'light' | 'dark'
export type UiStyle = 'obsidian' | 'infra' | 'emerald' | 'swiss'
const validUiStyles = new Set<UiStyle>(['obsidian', 'infra', 'emerald', 'swiss'])

function storedTheme(): Theme | null {
  const theme = window.localStorage.getItem(themeKey)
  return theme === 'light' || theme === 'dark' ? theme : null
}

function applyTheme(theme: Theme) {
  document.documentElement.dataset.theme = theme
}

export function normalizeUiStyle(value: unknown): UiStyle {
  const raw = typeof value === 'string' ? value.trim() : ''
  return validUiStyles.has(raw as UiStyle) ? (raw as UiStyle) : 'obsidian'
}

function applySiteStyle(style: UiStyle) {
  document.documentElement.dataset.style = style
}

function defaultThemeFor(style: UiStyle, prefersDark: boolean): Theme {
  return style === 'swiss' ? 'light' : prefersDark ? 'dark' : 'light'
}

applyTheme(storedTheme() ?? (preference.matches ? 'dark' : 'light'))
applySiteStyle('obsidian')

export function useSiteStyle(siteInfo: { ui_style?: unknown }) {
  const style = normalizeUiStyle(siteInfo.ui_style)
  useEffect(() => {
    applySiteStyle(style)
    if (!storedTheme()) {
      applyTheme(defaultThemeFor(style, preference.matches))
    }
  }, [style])
  return style
}

export function ThemeButton({ siteStyle = 'obsidian' }: { siteStyle?: UiStyle }) {
  const [chosen, setChosen] = useState(storedTheme)
  const [system, setSystem] = useState(() => preference.matches)
  const theme = chosen ?? defaultThemeFor(siteStyle, system)

  useEffect(() => {
    const follow = (event: MediaQueryListEvent) => setSystem(event.matches)
    preference.addEventListener('change', follow)
    return () => preference.removeEventListener('change', follow)
  }, [])

  useEffect(() => applyTheme(theme), [theme])

  const next = theme === 'dark' ? 'light' : 'dark'
  const label = theme === 'dark' ? '切换浅色主题' : '切换深色主题'
  return (
    <button
      className="icon-button" type="button" aria-label={label} data-tooltip={label}
      onClick={() => {
        window.localStorage.setItem(themeKey, next)
        setChosen(next)
        applyTheme(next)
      }}
    >
      {theme === 'dark' ? <Sun size={19} /> : <Moon size={18} />}
    </button>
  )
}

function backgroundImage(value: unknown) {
  if (typeof value !== 'string' || !value.trim()) return undefined
  try {
    const url = new URL(value, location.origin)
    if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password) return undefined
    return `url(${JSON.stringify(url.href)})`
  } catch {
    return undefined
  }
}

export function useSiteBackground(site: Row) {
  const [chosen, setChosen] = useState(() => sessionStorage.getItem('hyperrelay.console.background'))
  const policy = site.theme_policy
  const desktop = backgroundImage(site.transparent_theme_bg_desktop)
  const mobile = backgroundImage(site.transparent_theme_bg_mobile)
  const configurable = policy === 2 || policy === 3
  const enabled = policy === 1 || (configurable && (chosen === null ? policy === 3 : chosen === 'transparent'))
  const style = {
    '--site-image-desktop': desktop ?? mobile,
    '--site-image-mobile': mobile ?? desktop,
  } as CSSProperties
  const label = enabled ? '切换经典主题' : '切换透明主题'
  return {
    enabled: enabled && !!(desktop || mobile),
    style,
    control: configurable && (desktop || mobile) && <button className="icon-button" type="button" data-tooltip={label} aria-label={label} onClick={() => {
      const next = enabled ? 'classic' : 'transparent'
      sessionStorage.setItem('hyperrelay.console.background', next)
      setChosen(next)
    }}><Image size={18} /></button>,
  }
}
