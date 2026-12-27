import { textNodes } from './bookText'

// Searching a book: each chapter as one line of text, and where in the
// chapter each of its letters is.

export type ChapterText = {
  text: string // as shown in a result
  plain: string // the same without accents or capitals, letter for letter
  at: Uint32Array // the offset of each letter, as BookText counts them
  length: number // of the whole chapter, as BookText counts it
  blocks: number[] // where in text each paragraph starts
}
export type Hit = { chapter: number; from: number; to: number; before: string; match: string; after: string }

const BLOCK = 'p, div, h1, h2, h3, h4, h5, h6, li, blockquote, td, th, pre, dt, dd, figcaption, section'

const plainOf = new Map<string, string>()
function plain(c: string) {
  if (c < '\u0080') return c.toLowerCase()
  let p = plainOf.get(c)
  if (p === undefined) {
    const l = c.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
    // As long as it was, and quotes as a keyboard types them.
    p = /[‘’]/.test(c) ? "'" : /[“”]/.test(c) ? '"' : l.length === 1 ? l : c
    plainOf.set(c, p)
  }
  return p
}

export function chapterText(root: Node): ChapterText {
  const nodes = textNodes(root)
  const length = nodes.reduce((n, t) => n + t.length, 0)
  const at = new Uint32Array(length + nodes.length)
  const text: string[] = []
  const low: string[] = []
  const blocks: number[] = []
  let offset = 0
  let last: Element | null | undefined
  const put = (c: string, o: number) => {
    at[text.length] = o
    text.push(c)
    low.push(plain(c))
  }
  for (const t of nodes) {
    // A new paragraph is a new word.
    const block = t.parentElement?.closest(BLOCK) ?? null
    if (text.length && block !== last && text.at(-1) !== ' ') put(' ', offset)
    if (block !== last || !text.length) blocks.push(text.length)
    last = block
    for (let i = 0; i < t.length; i++) {
      const c = t.data[i]
      if (c === '\u00ad' || (c >= '\u0300' && c <= '\u036f')) continue // hyphens that don't show, and loose accents
      if (/\s/.test(c)) {
        if (text.length && text.at(-1) !== ' ') put(' ', offset + i)
      } else put(c, offset + i)
    }
    offset += t.length
  }
  return { text: text.join(''), plain: low.join(''), at: at.slice(0, text.length), length, blocks }
}

export const wanted = (query: string) => Array.from(query.trim().replace(/\s+/g, ' ').normalize('NFC'), plain).join('')

export function findIn(c: ChapterText, chapter: number, query: string, most: number): Hit[] {
  const out: Hit[] = []
  if (!query) return out
  for (let i = c.plain.indexOf(query); i >= 0 && out.length < most; i = c.plain.indexOf(query, i + query.length)) {
    const end = i + query.length
    out.push({
      chapter,
      from: c.at[i],
      to: c.at[end - 1] + 1,
      before: (i > 40 ? '…' : '') + c.text.slice(Math.max(0, i - 40), i).replace(i > 40 ? /^\S*\s/ : /^/, ''),
      match: c.text.slice(i, end),
      after: c.text.slice(end, end + 70).replace(/\s\S*$/, '') + (end + 70 < c.text.length ? '…' : ''),
    })
  }
  return out
}
