// CSV and TSV: reading (quotes, line breaks in quotes, "" for a quote), the
// delimiter a file uses, which columns hold numbers, and the text encoding.
// Pure: no React, no DOM.

export const isCsv = (name: string) => /\.(csv|tsv)$/i.test(name)

const CANDIDATES = [',', ';', '\t', '|']

// The delimiter: .tsv uses tabs; otherwise the candidate that splits the
// first lines into the same number of fields, most fields winning. Excel in
// countries that write 1,5 for one and a half uses semicolons.
export function detectDelimiter(text: string, name = ''): string {
  if (/\.tsv$/i.test(name)) return '\t'
  const sample = text.slice(0, 64 * 1024)
  let best = ','
  let bestScore = 0
  for (const d of CANDIDATES) {
    const rows = parseCsv(sample, d, 20).filter((r) => r.length > 1 || r[0] !== '')
    if (rows.length === 0) continue
    const counts = rows.slice(0, rows.length > 1 && sample.length === 64 * 1024 ? -1 : undefined).map((r) => r.length)
    const first = counts[0]
    if (first < 2) continue
    const same = counts.filter((c) => c === first).length / counts.length
    const score = same * 10 + Math.min(first, 50) / 10
    if (score > bestScore) {
      bestScore = score
      best = d
    }
  }
  return best
}

// Rows of fields. maxRows stops early (for sampling).
export function parseCsv(text: string, d: string, maxRows = Infinity): string[][] {
  const rows: string[][] = []
  let row: string[] = []
  let field = ''
  let quoted = false
  let i = 0
  const n = text.length
  if (text.charCodeAt(0) === 0xfeff) i = 1 // byte order mark
  while (i < n) {
    const c = text[i]
    if (quoted) {
      if (c === '"') {
        if (text[i + 1] === '"') {
          field += '"'
          i += 2
          continue
        }
        quoted = false
        i++
        continue
      }
      field += c
      i++
      continue
    }
    if (c === '"' && field === '') {
      quoted = true
      i++
    } else if (c === d) {
      row.push(field)
      field = ''
      i++
    } else if (c === '\n' || c === '\r') {
      row.push(field)
      rows.push(row)
      if (rows.length >= maxRows) return rows
      row = []
      field = ''
      i += c === '\r' && text[i + 1] === '\n' ? 2 : 1
    } else {
      field += c
      i++
    }
  }
  if (field !== '' || row.length) {
    row.push(field)
    rows.push(row)
  }
  return rows
}

// A cell as a number, or null: "1234", "-1.5", "1 234,56" (with decimalComma),
// "12%", "€ 3.50", "$1,200.00".
export function cellNumber(s: string, decimalComma: boolean): number | null {
  let v = s.trim().replace(/^[€$£¥]\s*|\s*[€$£¥%]$/g, '')
  if (!v || !/^[-+(]?[\d\s.,']+\)?$/.test(v)) return null
  const neg = /^\(.*\)$/.test(v) || v.startsWith('-')
  v = v.replace(/[()\s'+-]/g, '')
  if (decimalComma) v = v.replace(/\./g, '').replace(',', '.')
  else v = v.replace(/,/g, '')
  if (!/^\d*\.?\d+$|^\d+\.$/.test(v)) return null
  const x = parseFloat(v)
  return Number.isFinite(x) ? (neg ? -x : x) : null
}

// Whether most of a column's cells are numbers.
export function numericColumns(rows: string[][], cols: number, decimalComma: boolean): boolean[] {
  const out: boolean[] = []
  const sample = rows.length > 2000 ? rows.filter((_, i) => i % Math.ceil(rows.length / 2000) === 0) : rows
  for (let c = 0; c < cols; c++) {
    let nums = 0
    let filled = 0
    for (const r of sample) {
      const v = r[c]
      if (v === undefined || v.trim() === '') continue
      filled++
      if (cellNumber(v, decimalComma) !== null) nums++
    }
    out.push(filled > 0 && nums / filled >= 0.8)
  }
  return out
}

// Whether the first row looks like headings: text over columns of numbers,
// or no repeated or empty names where the rest differ.
export function looksLikeHeader(rows: string[][], numeric: boolean[], decimalComma: boolean): boolean {
  if (rows.length < 2) return true
  const first = rows[0]
  if (numeric.some((isNum, c) => isNum && first[c] !== undefined && first[c].trim() !== '' && cellNumber(first[c], decimalComma) === null)) return true
  const names = first.map((s) => s.trim().toLowerCase())
  return names.every((s) => s !== '') && new Set(names).size === names.length && !first.every((s) => cellNumber(s, decimalComma) !== null)
}

// Text from bytes: UTF-8 when it is, else Windows-1252 (what Excel and older
// Windows programs write). A file cut short may end mid-character; that is
// not a reason to think it isn't UTF-8.
export function decodeText(buf: ArrayBuffer, truncated: boolean): { text: string; encoding: 'utf-8' | 'windows-1252' } {
  const bytes = new Uint8Array(buf)
  for (let cut = 0; cut <= (truncated ? 3 : 0); cut++) {
    try {
      return { text: new TextDecoder('utf-8', { fatal: true }).decode(bytes.subarray(0, bytes.length - cut)), encoding: 'utf-8' }
    } catch {
      /* try a shorter end, then the older encoding */
    }
  }
  return { text: new TextDecoder('windows-1252').decode(bytes), encoding: 'windows-1252' }
}
