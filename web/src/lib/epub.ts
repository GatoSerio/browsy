import { tr } from './i18n'
import { unzipSync, strFromU8 } from 'fflate'

// EPUB books: a zip of XHTML chapters, with a package file (OPF) listing
// them in reading order and a table of contents.

export type TocItem = { label: string; href: string; depth: number }
export type Book = {
  title: string
  author?: string
  language?: string
  chapters: string[] // zip paths, in reading order
  toc: TocItem[]
  cover?: string // zip path of the cover image
  file: (path: string) => Uint8Array | undefined
}

const dirOf = (p: string) => p.slice(0, p.lastIndexOf('/') + 1)

// resolveHref turns href, relative to the file at base, into a zip path
// and an optional #anchor.
export function resolveHref(base: string, href: string): [string, string] {
  const [p, hash = ''] = href.split('#')
  if (!p) return [base, hash]
  const parts = (dirOf(base) + decodeURIComponent(p)).split('/')
  const out: string[] = []
  for (const s of parts) {
    if (s === '..') out.pop()
    else if (s !== '.' && s !== '') out.push(s)
  }
  return [out.join('/'), hash]
}

const xml = (text: string) => new DOMParser().parseFromString(text, 'application/xml')
const byLocal = (doc: Document | Element, name: string) => Array.from(doc.getElementsByTagNameNS('*', name))

export function openEpub(data: Uint8Array): Book {
  const files = unzipSync(data, { filter: (f) => !f.name.endsWith('/') })
  // Names are matched without regard to case: some books get it wrong.
  const lower = new Map(Object.keys(files).map((k) => [k.toLowerCase(), k]))
  const file = (p: string) => files[p] ?? files[lower.get(p.toLowerCase()) ?? '']
  const text = (p: string) => {
    const f = file(p)
    return f ? strFromU8(f) : ''
  }

  const container = xml(text('META-INF/container.xml'))
  const opfPath = byLocal(container, 'rootfile')[0]?.getAttribute('full-path')
  if (!opfPath) throw new Error(tr('This isn’t an EPUB book (no package file).'))
  const opf = xml(text(opfPath))
  const meta = (name: string) => byLocal(opf, name)[0]?.textContent?.trim() || undefined

  const manifest = new Map<string, { href: string; type: string; props: string }>()
  for (const it of byLocal(opf, 'item')) {
    const id = it.getAttribute('id')
    const href = it.getAttribute('href')
    if (id && href) manifest.set(id, { href: resolveHref(opfPath, href)[0], type: it.getAttribute('media-type') ?? '', props: it.getAttribute('properties') ?? '' })
  }
  const chapters = byLocal(opf, 'itemref')
    .filter((r) => r.getAttribute('linear') !== 'no')
    .map((r) => manifest.get(r.getAttribute('idref') ?? '')?.href)
    .filter((h): h is string => !!h && !!file(h))

  // The cover: EPUB 3 marks it, EPUB 2 names it in a <meta>.
  let cover = [...manifest.values()].find((m) => m.props.split(/\s+/).includes('cover-image'))?.href
  if (!cover) {
    const id = byLocal(opf, 'meta').find((m) => m.getAttribute('name') === 'cover')?.getAttribute('content')
    const m = id ? manifest.get(id) : undefined
    if (m && m.type.startsWith('image/')) cover = m.href
  }

  // The table of contents: the EPUB 3 nav document, or EPUB 2's NCX.
  const toc: TocItem[] = []
  const nav = [...manifest.values()].find((m) => m.props.split(/\s+/).includes('nav'))
  if (nav) {
    const doc = new DOMParser().parseFromString(text(nav.href), 'application/xhtml+xml')
    const tocNav = byLocal(doc, 'nav').find((n) => (n.getAttributeNS('http://www.idpf.org/2007/ops', 'type') ?? n.getAttribute('epub:type')) === 'toc') ?? byLocal(doc, 'nav')[0]
    const walk = (ol: Element, depth: number) => {
      for (const li of Array.from(ol.children)) {
        const a = li.querySelector('a, span')
        const href = a?.getAttribute('href')
        if (a && href) toc.push({ label: a.textContent?.replace(/\s+/g, ' ').trim() ?? '', href: resolveHref(nav.href, href).join('#'), depth })
        const sub = Array.from(li.children).find((c) => c.localName === 'ol')
        if (sub) walk(sub, depth + 1)
      }
    }
    const ol = tocNav && Array.from(tocNav.children).find((c) => c.localName === 'ol')
    if (ol) walk(ol, 0)
  }
  if (!toc.length) {
    const ncx = [...manifest.values()].find((m) => m.type === 'application/x-dtbncx+xml')
    if (ncx) {
      const doc = xml(text(ncx.href))
      const walk = (parent: Element, depth: number) => {
        for (const p of Array.from(parent.children).filter((c) => c.localName === 'navPoint')) {
          const label = byLocal(p, 'text')[0]?.textContent?.trim() ?? ''
          const src = byLocal(p, 'content')[0]?.getAttribute('src')
          if (src) toc.push({ label, href: resolveHref(ncx.href, src).join('#'), depth })
          walk(p, depth + 1)
        }
      }
      const map = byLocal(doc, 'navMap')[0]
      if (map) walk(map, 0)
    }
  }

  return {
    title: meta('title') ?? tr('Untitled'),
    author: meta('creator'),
    language: meta('language'),
    chapters,
    toc,
    cover,
    file,
  }
}
