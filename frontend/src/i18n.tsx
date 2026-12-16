import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { Languages } from 'lucide-react'
import { translateZhToEn } from './i18n_en'

export type Locale = 'zh-CN' | 'en-US'

const localeKey = 'hyperrelay.console.locale'
const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'CODE', 'PRE', 'TEXTAREA', 'NOSCRIPT', 'SVG'])
const TRANSLATED_ATTRS = ['placeholder', 'aria-label', 'data-tooltip', 'title'] as const

type TextRecord = { zh: string; en: string }

const textOriginals = new WeakMap<Text, TextRecord>()
const attrOriginals = new WeakMap<Element, Map<string, TextRecord>>()
const translatedTexts = new Set<Text>()
const translatedElements = new Set<Element>()

function isSkippedElement(el: Element | null): boolean {
  let cur: Element | null = el
  while (cur) {
    if (SKIP_TAGS.has(cur.tagName)) return true
    if (cur.classList?.contains('announcement') || cur.classList?.contains('result-text') || cur.getAttribute('data-no-i18n') === 'true') {
      return true
    }
    cur = cur.parentElement
  }
  return false
}

function translateTextNode(node: Text) {
  if (isSkippedElement(node.parentElement)) return
  const cur = node.nodeValue ?? ''
  if (!cur.trim()) return

  const prev = textOriginals.get(node)
  if (prev && cur === prev.en) return

  const translated = translateZhToEn(cur)
  if (translated !== cur) {
    textOriginals.set(node, { zh: cur, en: translated })
    translatedTexts.add(node)
    node.nodeValue = translated
  } else if (prev && cur !== prev.zh) {
    textOriginals.delete(node)
    translatedTexts.delete(node)
  }
}

function translateElementAttrs(el: Element) {
  if (SKIP_TAGS.has(el.tagName) || el.getAttribute('data-no-i18n') === 'true') return
  let map = attrOriginals.get(el)
  for (const attr of TRANSLATED_ATTRS) {
    const val = el.getAttribute(attr)
    if (!val || !val.trim()) continue
    const prev = map?.get(attr)
    if (prev && val === prev.en) continue
    const translated = translateZhToEn(val)
    if (translated !== val) {
      if (!map) {
        map = new Map<string, TextRecord>()
        attrOriginals.set(el, map)
      }
      map.set(attr, { zh: val, en: translated })
      translatedElements.add(el)
      el.setAttribute(attr, translated)
    }
  }
}

function translateSubtree(root: Node) {
  if (root.nodeType === Node.TEXT_NODE) {
    translateTextNode(root as Text)
    return
  }
  if (root.nodeType !== Node.ELEMENT_NODE) return
  const el = root as Element
  if (isSkippedElement(el)) return
  translateElementAttrs(el)
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT)
  let current: Node | null = walker.nextNode()
  while (current) {
    if (current.nodeType === Node.TEXT_NODE) {
      translateTextNode(current as Text)
    } else if (current.nodeType === Node.ELEMENT_NODE) {
      translateElementAttrs(current as Element)
    }
    current = walker.nextNode()
  }
}

function restoreAllZh() {
  for (const node of translatedTexts) {
    const rec = textOriginals.get(node)
    if (rec && node.nodeValue === rec.en) {
      node.nodeValue = rec.zh
    }
    textOriginals.delete(node)
  }
  translatedTexts.clear()

  for (const el of translatedElements) {
    const map = attrOriginals.get(el)
    if (map) {
      for (const [attr, rec] of map) {
        if (el.getAttribute(attr) === rec.en) {
          el.setAttribute(attr, rec.zh)
        }
      }
      attrOriginals.delete(el)
    }
  }
  translatedElements.clear()
}

type I18nContextValue = {
  locale: Locale
  setLocale: (next: Locale) => void
  t: (zh: string, en?: string) => string
}

const I18nContext = createContext<I18nContextValue>({
  locale: 'zh-CN',
  setLocale: () => {},
  t: (zh: string) => zh,
})

function readInitialLocale(): Locale {
  try {
    const saved = window.localStorage.getItem(localeKey)
    if (saved === 'en-US' || saved === 'zh-CN') return saved
  } catch { /* ignore storage restrictions */ }
  return 'zh-CN'
}

export function LocaleProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(readInitialLocale)

  useEffect(() => {
    document.documentElement.lang = locale
    document.documentElement.dataset.locale = locale

    if (locale !== 'en-US') {
      restoreAllZh()
      return
    }

    const root = document.body
    if (!root) return
    translateSubtree(root)

    let paused = false
    const observer = new MutationObserver(mutations => {
      if (paused) return
      paused = true
      try {
        for (const m of mutations) {
          if (m.type === 'characterData' && m.target.nodeType === Node.TEXT_NODE) {
            translateTextNode(m.target as Text)
          } else if (m.type === 'attributes' && m.target.nodeType === Node.ELEMENT_NODE) {
            translateElementAttrs(m.target as Element)
          } else if (m.type === 'childList') {
            m.addedNodes.forEach(node => translateSubtree(node))
          }
        }
      } finally {
        paused = false
      }
    })
    observer.observe(root, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: [...TRANSLATED_ATTRS],
    })
    return () => {
      observer.disconnect()
      restoreAllZh()
    }
  }, [locale])

  function setLocale(next: Locale) {
    setLocaleState(next)
    try { window.localStorage.setItem(localeKey, next) } catch { /* ignore */ }
  }

  function t(zh: string, en?: string) {
    if (locale === 'zh-CN') return zh
    return en ?? translateZhToEn(zh)
  }

  return <I18nContext.Provider value={{ locale, setLocale, t }}>{children}</I18nContext.Provider>
}

export function useI18n() {
  return useContext(I18nContext)
}

export function LocaleButton() {
  const { locale, setLocale } = useI18n()
  const next: Locale = locale === 'zh-CN' ? 'en-US' : 'zh-CN'
  const label = locale === 'zh-CN' ? 'Switch to English' : '切换为简体中文'
  return (
    <button
      type="button"
      className="button compact"
      data-no-i18n="true"
      aria-label={label}
      data-tooltip={label}
      onClick={() => setLocale(next)}
    >
      <Languages size={15} />{locale === 'zh-CN' ? 'EN' : '中文'}
    </button>
  )
}
