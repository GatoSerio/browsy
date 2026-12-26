// Page ranges typed by people ("1-3, 5, 8-"), for splitting PDFs.

export type Range = { from: number; to: number } // 1-based, inclusive

// parseRanges reads ranges of pages 1..count. An open end ("8-") runs to the
// last page; a range written backwards is turned round. Answers an error to
// show when the text can't be read.
export function parseRanges(text: string, count: number): Range[] | string {
  const out: Range[] = []
  const parts = text
    .split(/[,;]/)
    .map((s) => s.trim())
    .filter(Boolean)
  if (!parts.length) return 'Type the pages for each file, like 1-3, 4, 5-'
  for (const p of parts) {
    const m = /^(\d+)?\s*(?:(-|–|to)\s*(\d+)?)?$/i.exec(p)
    if (!m || (!m[1] && !m[3])) return `“${p}” isn’t a page or a range of pages`
    const a = m[1] ? +m[1] : 1
    const b = m[2] ? (m[3] ? +m[3] : count) : a
    const from = Math.min(a, b),
      to = Math.max(a, b)
    if (from < 1 || to > count) return `There ${count === 1 ? 'is 1 page' : `are ${count} pages`}; “${p}” is outside them`
    out.push({ from, to })
  }
  return out
}

export const rangeLabel = (r: Range) => (r.from === r.to ? `page ${r.from}` : `pages ${r.from}-${r.to}`)

// The name of a PDF made from another: "Report.pdf" -> "Report (edited).pdf".
export function derivedName(name: string, what: string): string {
  const stem = name.replace(/\.pdf$/i, '')
  return `${stem} (${what}).pdf`
}
