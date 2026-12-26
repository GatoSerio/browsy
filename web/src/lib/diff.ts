// Line diff (Myers' O(ND) algorithm) for the file compare view.

export type DiffLine = { op: ' ' | '-' | '+'; text: string; a?: number; b?: number }

// diffLines returns the edit script from a to b, or null when the files
// differ in more than maxEdits lines (too slow, and not useful to read).
export function diffLines(a: string[], b: string[], maxEdits = 4000): DiffLine[] | null {
  // Trim the common start and end: most diffs are small changes in big files.
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) start++
  let endA = a.length
  let endB = b.length
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--
    endB--
  }
  const A = a.slice(start, endA)
  const B = b.slice(start, endB)
  const n = A.length
  const m = B.length
  const max = n + m
  const off = max + 1
  const trace: Int32Array[] = []
  let v: Int32Array = new Int32Array(2 * max + 3)
  let found = n === 0 && m === 0
  for (let d = 0; d <= max && !found; d++) {
    if (d > maxEdits) return null
    trace.push(v.slice())
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[off + k - 1] < v[off + k + 1]) ? v[off + k + 1] : v[off + k - 1] + 1
      let y = x - k
      while (x < n && y < m && A[x] === B[y]) {
        x++
        y++
      }
      v[off + k] = x
      if (x >= n && y >= m) {
        found = true
        break
      }
    }
  }
  if (!found) return null
  trace.push(v.slice())

  // Walk back through the saved states.
  const mid: DiffLine[] = []
  let x = n
  let y = m
  for (let d = trace.length - 2; d >= 0 && (x > 0 || y > 0); d--) {
    v = trace[d]
    const k = x - y
    const prevK = k === -d || (k !== d && v[off + k - 1] < v[off + k + 1]) ? k + 1 : k - 1
    const prevX = v[off + prevK]
    const prevY = prevX - prevK
    while (x > prevX && y > prevY) {
      mid.push({ op: ' ', text: A[x - 1] })
      x--
      y--
    }
    if (d === 0) break
    if (x === prevX) mid.push({ op: '+', text: B[y - 1] })
    else mid.push({ op: '-', text: A[x - 1] })
    x = prevX
    y = prevY
  }
  while (x > 0 && y > 0) {
    mid.push({ op: ' ', text: A[x - 1] })
    x--
    y--
  }
  mid.reverse()

  const out: DiffLine[] = a.slice(0, start).map((text) => ({ op: ' ', text }))
  out.push(...mid)
  out.push(...a.slice(endA).map((text) => ({ op: ' ' as const, text })))
  // Number the lines on each side.
  let la = 0
  let lb = 0
  for (const l of out) {
    if (l.op !== '+') l.a = ++la
    if (l.op !== '-') l.b = ++lb
  }
  return out
}

export type Hunk = { lines: DiffLine[] } | { skipped: number; from: number }

// hunks keeps changed lines with `context` lines around them and folds the rest.
export function hunks(lines: DiffLine[], context = 3): Hunk[] {
  const keep = new Array(lines.length).fill(false)
  lines.forEach((l, i) => {
    if (l.op !== ' ') for (let j = Math.max(0, i - context); j <= Math.min(lines.length - 1, i + context); j++) keep[j] = true
  })
  const out: Hunk[] = []
  let i = 0
  while (i < lines.length) {
    if (keep[i]) {
      const cur: DiffLine[] = []
      while (i < lines.length && keep[i]) cur.push(lines[i++])
      out.push({ lines: cur })
    } else {
      const from = i
      while (i < lines.length && !keep[i]) i++
      out.push({ skipped: i - from, from })
    }
  }
  return out
}
