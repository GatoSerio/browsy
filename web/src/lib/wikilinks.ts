// [[Wiki links]] between Markdown notes. Resolution follows the server's
// (internal/notes/notes.go); keep the two in step.

export type WikiLink = { target: string; heading: string; label: string }

export const isNote = (name: string) => /\.(md|markdown)$/i.test(name)
export const stem = (name: string) => name.replace(/\.(md|markdown)$/i, '')

// parseInner reads "target#heading|label", the text between [[ and ]].
export function parseInner(inner: string): WikiLink | null {
  if (/[[\]\n]/.test(inner)) return null
  inner = inner.replaceAll('\\|', '|') // escaped inside tables
  const bar = inner.indexOf('|')
  const label = bar >= 0 ? inner.slice(bar + 1).trim() : ''
  let target = bar >= 0 ? inner.slice(0, bar) : inner
  const hash = target.indexOf('#')
  const heading = hash >= 0 ? target.slice(hash + 1).trim() : ''
  target = (hash >= 0 ? target.slice(0, hash) : target).trim()
  if (!target && !heading) return null
  return { target, heading, label }
}

const dirOf = (p: string) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '')
const depth = (p: string) => p.split('/').length - 1

// "/a/../b/c" -> "b/c": like path.Clean, without leaving the root.
function clean(p: string): string {
  const out: string[] = []
  for (const s of p.split('/')) {
    if (!s || s === '.') continue
    if (s === '..') out.pop()
    else out.push(s)
  }
  return out.join('/')
}

// resolve finds the note a link target points to among notes (paths
// relative to the notes root), seen from the note at from. Names match
// without regard to case or the .md extension; "folder/Note" matches a note
// whose path ends that way and "/folder/Note" only from the root. When
// several match: the one in from's folder, then nearest the root, then by name.
export function resolve(target: string, from: string, notes: string[]): string | null {
  let t = target.trim().replaceAll('\\', '/')
  if (!t) return from || null
  const anchored = t.startsWith('/')
  t = stem(clean(t)).toLowerCase()
  if (!t) return null
  const cands = notes.filter((n) => {
    if (!isNote(n)) return false
    const s = stem(n).toLowerCase()
    return s === t || (!anchored && s.endsWith('/' + t))
  })
  if (!cands.length) return null
  const dir = dirOf(from)
  cands.sort((a, b) => {
    const sa = dirOf(a) === dir,
      sb = dirOf(b) === dir
    if (sa !== sb) return sa ? -1 : 1
    if (depth(a) !== depth(b)) return depth(a) - depth(b)
    const la = a.toLowerCase(),
      lb = b.toLowerCase()
    return la < lb ? -1 : la > lb ? 1 : 0
  })
  return cands[0]
}

// The text shown for a link without a label.
export function linkText(l: WikiLink): string {
  const name = l.target.split('/').pop() ?? ''
  return l.label || (name ? stem(name) + (l.heading ? ` › ${l.heading}` : '') : l.heading)
}

// fuzzy scores how well a query matches a note's path (higher is better),
// or -1. Letters must appear in order; runs, word starts and the name
// (rather than its folder) count more.
export function fuzzy(query: string, path: string): number {
  const q = query.toLowerCase().replace(/\s+/g, ' ').trim()
  if (!q) return 0
  const s = stem(path).toLowerCase()
  const nameStart = s.lastIndexOf('/') + 1
  if (s.slice(nameStart) === q) return 1000
  let score = 0
  let si = 0
  let run = 0
  for (const ch of q) {
    if (ch === ' ') {
      run = 0
      continue
    }
    const at = s.indexOf(ch, si)
    if (at < 0) return -1
    const wordStart = at === 0 || /[\s/_\-.]/.test(s[at - 1])
    run = at === si ? run + 1 : 1
    score += 1 + run * 2 + (wordStart ? 6 : 0) + (at >= nameStart ? 3 : 0)
    si = at + 1
  }
  if (s.slice(nameStart).startsWith(q)) score += 50
  return score - s.length * 0.05
}

// A heading to scroll to once the note opened from a link has rendered.
let pending: { path: string; heading: string } | null = null
export const setPendingHeading = (path: string, heading: string) => (pending = heading ? { path, heading } : null)
export function takePendingHeading(path: string): string {
  if (!pending || pending.path !== path) return ''
  const h = pending.heading
  pending = null
  return h
}

// scrollToHeading finds a heading by its text (ignoring case) inside el.
export function scrollToHeading(el: HTMLElement | null, heading: string): boolean {
  if (!el || !heading) return false
  const want = heading.trim().toLowerCase()
  for (const h of el.querySelectorAll('h1, h2, h3, h4, h5, h6')) {
    if ((h.textContent ?? '').trim().toLowerCase() === want) {
      h.scrollIntoView({ block: 'start' })
      return true
    }
  }
  return false
}
