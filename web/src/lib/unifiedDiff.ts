// Patches and diffs (git diff, diff -u): the files changed, each with its
// parts (hunks) and the line numbers before and after.

export type PatchLine = { op: ' ' | '+' | '-' | '\\'; text: string; a?: number; b?: number }
export type Hunk = { header: string; lines: PatchLine[]; wantA: number; wantB: number; gotA: number; gotB: number }
export type FilePatch = { from: string; to: string; status: 'changed' | 'added' | 'deleted' | 'renamed' | 'binary'; added: number; removed: number; hunks: Hunk[] }
export type Patch = { files: FilePatch[]; preamble: string[] }

const strip = (p: string) => p.replace(/\t.*$/, '').replace(/^"(.*)"$/, '$1').replace(/^[ab]\//, '')
const open = (h: Hunk | null): h is Hunk => !!h && (h.gotA < h.wantA || h.gotB < h.wantB)

export function parsePatch(text: string): Patch {
  const files: FilePatch[] = []
  const preamble: string[] = []
  let f: FilePatch | null = null
  let h: Hunk | null = null
  let a = 0
  let b = 0
  let sawFrom = false
  const start = (from = '', to = '') => {
    f = { from, to, status: 'changed', added: 0, removed: 0, hunks: [] }
    files.push(f)
    h = null
    sawFrom = false
    return f
  }
  for (const l of text.replace(/\r\n/g, '\n').split('\n')) {
    // Inside a hunk until it has the lines its header counts.
    if (open(h) && f) {
      const hunk: Hunk = h
      const file: FilePatch = f
      const op = l[0] ?? ' '
      if (op === '+') {
        hunk.lines.push({ op, text: l.slice(1), b: b++ })
        hunk.gotB++
        file.added++
        continue
      }
      if (op === '-') {
        hunk.lines.push({ op, text: l.slice(1), a: a++ })
        hunk.gotA++
        file.removed++
        continue
      }
      if (op === ' ') {
        hunk.lines.push({ op, text: l.slice(1), a: a++, b: b++ })
        hunk.gotA++
        hunk.gotB++
        continue
      }
      if (op === '\\') {
        hunk.lines.push({ op, text: l.slice(2) })
        continue
      }
    }
    if (l.startsWith('\\') && h) {
      ;(h as Hunk).lines.push({ op: '\\', text: l.slice(2) })
      continue
    }
    if (l.startsWith('diff --git ')) {
      const m = l.match(/^diff --git "?a\/(.+?)"? "?b\/(.+?)"?$/)
      start(m?.[1] ?? '', m?.[2] ?? '')
      continue
    }
    if (l.startsWith('--- ')) {
      const file: FilePatch = !f || sawFrom || (f as FilePatch).hunks.length ? start() : f
      const p = strip(l.slice(4))
      if (p === '/dev/null') file.status = 'added'
      else file.from = p
      sawFrom = true
      h = null
      continue
    }
    if (l.startsWith('+++ ') && f) {
      const file: FilePatch = f
      const p = strip(l.slice(4))
      if (p === '/dev/null') file.status = 'deleted'
      else file.to = p
      h = null
      continue
    }
    const hm = l.match(/^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@/)
    if (hm && f) {
      a = +hm[1]
      b = +hm[3]
      h = { header: l, lines: [], wantA: hm[2] === undefined ? 1 : +hm[2], wantB: hm[4] === undefined ? 1 : +hm[4], gotA: 0, gotB: 0 }
      ;(f as FilePatch).hunks.push(h)
      continue
    }
    h = null
    if (!f) {
      preamble.push(l)
      continue
    }
    const file: FilePatch = f
    if (/^new file mode/.test(l)) file.status = 'added'
    else if (/^deleted file mode/.test(l)) file.status = 'deleted'
    else if (/^rename from /.test(l)) {
      file.status = 'renamed'
      file.from = l.slice(12)
    } else if (/^rename to /.test(l)) file.to = l.slice(10)
    else if (/^Binary files /.test(l) || l === 'GIT binary patch') file.status = 'binary'
  }
  return { files, preamble: preamble.join('\n').trim() ? preamble : [] }
}
