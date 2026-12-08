import { createElement, Fragment, type ReactNode } from 'react'

const formattedTags = new Set([
  'p', 'div', 'span', 'strong', 'b', 'em', 'i', 'u', 's', 'br', 'hr', 'ul', 'ol', 'li',
  'h3', 'h4', 'h5', 'h6', 'blockquote', 'code', 'pre', 'table', 'caption', 'thead', 'tbody', 'tfoot', 'tr', 'th', 'td',
])
const ignoredTags = new Set(['script', 'style', 'template', 'noscript', 'svg', 'math', 'iframe', 'object', 'embed'])

function safeLink(value: string | null) {
  if (!value?.trim()) return undefined
  try {
    const url = new URL(value, location.origin)
    return ['http:', 'https:', 'mailto:'].includes(url.protocol) && !url.username && !url.password ? url.href : undefined
  } catch { return undefined }
}

function renderNoticeNodes(parent: ParentNode, depth = 0): ReactNode[] {
  if (depth >= 32) return []
  return Array.from(parent.childNodes, (node, key) => {
    if (node.nodeType === Node.TEXT_NODE) return node.textContent
    if (!(node instanceof Element)) return null
    const tag = node.localName
    if (ignoredTags.has(tag)) return null
    const children = renderNoticeNodes(node, depth + 1)
    if (tag === 'a') {
      const href = safeLink(node.getAttribute('href'))
      return href ? <a key={key} href={href} rel="noopener noreferrer">{children}</a> : <span key={key}>{children}</span>
    }
    if (tag === 'br' || tag === 'hr') return createElement(tag, { key })
    if (tag === 'h1' || tag === 'h2') return <h3 key={key}>{children}</h3>
    return createElement(formattedTags.has(tag) ? tag : Fragment, { key }, children)
  })
}

export function Announcement({ text }: { text: string }) {
  // The template parses inert markup. Only supported elements and safe links become React nodes.
  if (text.trimStart().startsWith('<')) {
    const template = document.createElement('template')
    template.innerHTML = text
    return <div className="announcement">{renderNoticeNodes(template.content)}</div>
  }
  return <div className="announcement">{text.split('\n').map((line, index) => {
    const title = line.replace(/^#+\s+/, '')
    return title !== line ? <h3 key={index}>{title}</h3> : <p key={index}>{line.replace(/^[-*]\s+/, '• ')}</p>
  })}</div>
}
