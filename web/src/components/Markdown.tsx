import { useMemo } from 'react'
import { Marked } from 'marked'
import { cleanHtml } from '../lib/sanitize'
import { linkText, parseInner } from '../lib/wikilinks'
import { tr } from '../lib/i18n'

// Markdown shown inside Browsy's own pages, so the HTML is sanitized
// (lib/sanitize.ts): no scripts, event handlers, iframes, forms or styling.
// Links open in a new tab.

// Notes: [[wiki links]] become links; exists says whether the target is a
// note (others are shown as missing), onOpen is called when one is clicked.
export type WikiOptions = { exists: (target: string) => boolean; onOpen: (target: string, heading: string) => void }

const escapeHtml = (s: string) => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`)

type WikiToken = { type: 'wikilink'; raw: string; target: string; heading: string; label: string }

function wikiExtension(exists: (target: string) => boolean) {
  return {
    name: 'wikilink',
    level: 'inline' as const,
    start: (src: string) => {
      const i = src.indexOf('[[')
      return i < 0 ? undefined : i > 0 && src[i - 1] === '!' ? i - 1 : i
    },
    tokenizer(src: string): WikiToken | undefined {
      const m = /^!?\[\[([^[\]\n]+?)\]\]/.exec(src)
      const l = m && parseInner(m[1])
      if (!m || !l) return undefined
      return { type: 'wikilink', raw: m[0], ...l }
    },
    renderer(t: unknown) {
      const w = t as WikiToken
      const missing = !!w.target && !exists(w.target)
      return `<a class="wikilink${missing ? ' missing' : ''}" data-wiki="${escapeHtml(w.target)}" data-heading="${escapeHtml(w.heading)}" role="link" tabindex="0" title="${missing ? tr('No note called this yet') : escapeHtml(w.target || '#' + w.heading)}">${escapeHtml(linkText(w))}</a>`
    },
  }
}

const isRelative = (href: string) => !!href && !/^([a-z][a-z0-9+.-]*:|\/\/|#|\/)/i.test(href)

// resolve maps a relative link or image ("pics/a.png") to a URL Browsy serves.
export default function Markdown({ text, className, resolve, wiki }: { text: string; className?: string; resolve?: (href: string) => string; wiki?: WikiOptions }) {
  const html = useMemo(() => {
    const md = new Marked({
      extensions: wiki ? [wikiExtension(wiki.exists)] : [],
      gfm: true,
      async: false,
      walkTokens: (t) => {
        if (resolve && (t.type === 'image' || t.type === 'link') && isRelative(t.href)) t.href = resolve(t.href)
      },
    })
    const raw = md.parse(text) as string
    return cleanHtml(raw)
  }, [text, resolve, wiki])
  const follow = (e: React.SyntheticEvent) => {
    const a = wiki && e.target instanceof Element ? e.target.closest('a.wikilink') : null
    if (!a || !wiki) return
    e.preventDefault()
    wiki.onOpen(a.getAttribute('data-wiki') ?? '', a.getAttribute('data-heading') ?? '')
  }
  return (
    <div
      className={'md ' + (className ?? '')}
      dangerouslySetInnerHTML={{ __html: html }}
      onClick={wiki ? follow : undefined}
      onKeyDown={wiki ? (e) => e.key === 'Enter' && follow(e) : undefined}
    />
  )
}
