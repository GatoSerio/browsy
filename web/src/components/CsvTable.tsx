import { fold } from '../lib/fold'
import { useMemo, useRef, useState } from 'react'
import { useVirtualizer } from '@tanstack/react-virtual'
import { ArrowDown, ArrowUp, Search } from 'lucide-react'
import { cellNumber, detectDelimiter, looksLikeHeader, numericColumns, parseCsv } from '../lib/csv'
import { cx } from './ui'
import { locale, tr } from '../lib/i18n'

// A CSV or TSV file as a table: headings that stay in view, columns sorted
// by a click (numbers as numbers), a filter, and only the rows on screen
// drawn, so files with tens of thousands of rows scroll smoothly.

const ROW_H = 32
const DELIMITERS: Record<string, string> = { ',': tr('commas'), ';': tr('semicolons'), '\t': tr('tabs'), '|': tr('bars') }

export default function CsvTable({ text, name, truncated }: { text: string; name: string; truncated?: boolean }) {
  const delim = useMemo(() => detectDelimiter(text, name), [text, name])
  const parsed = useMemo(() => {
    const rows = parseCsv(text, delim)
    if (truncated && rows.length > 1) rows.pop() // the last row may be cut off
    while (rows.length && rows[rows.length - 1].every((c) => c === '')) rows.pop()
    return rows
  }, [text, delim, truncated])
  const cols = useMemo(() => parsed.reduce((m, r) => Math.max(m, r.length), 0), [parsed])
  // Decimal commas: with semicolons always; with tabs when the numbers say so.
  const decimalComma = useMemo(() => {
    if (delim === ';') return true
    if (delim === ',') return false
    let comma = 0
    let dot = 0
    for (const r of parsed.slice(0, 500))
      for (const c of r) {
        if (/^-?\d+,\d+$/.test(c.trim())) comma++
        else if (/^-?\d+\.\d+$/.test(c.trim())) dot++
      }
    return comma > dot
  }, [parsed, delim])
  const numeric = useMemo(() => numericColumns(parsed.slice(1), cols, decimalComma), [parsed, cols, decimalComma])
  const [header, setHeader] = useState(() => looksLikeHeader(parsed, numeric, decimalComma))
  const [sort, setSort] = useState<{ col: number; dir: 1 | -1 } | null>(null)
  const [filter, setFilter] = useState('')

  const heads = header && parsed.length ? parsed[0] : []
  const body = useMemo(() => (header ? parsed.slice(1) : parsed).map((cells, i) => ({ n: i + 1, cells })), [parsed, header])
  const shown = useMemo(() => {
    let out = body
    const f = fold(filter.trim())
    if (f) out = out.filter((r) => r.cells.some((c) => fold(c).includes(f)))
    if (sort) {
      const { col, dir } = sort
      const coll = new Intl.Collator(locale, { numeric: true, sensitivity: 'base' })
      const key = (r: (typeof body)[number]) => r.cells[col] ?? ''
      out = [...out].sort((a, b) => {
        const x = key(a)
        const y = key(b)
        // Empty cells go last whichever way.
        if (!x.trim() || !y.trim()) return !x.trim() === !y.trim() ? 0 : !x.trim() ? 1 : -1
        if (numeric[col]) {
          const nx = cellNumber(x, decimalComma)
          const ny = cellNumber(y, decimalComma)
          if (nx !== null && ny !== null) return (nx - ny) * dir
        }
        return coll.compare(x, y) * dir
      })
    }
    return out
  }, [body, filter, sort, numeric, decimalComma])

  // Column widths from what they hold, in characters, within reason.
  const widths = useMemo(() => {
    const w: number[] = Array(cols).fill(4)
    for (const [n, r] of parsed.slice(0, 300).entries())
      r.forEach((c, i) => {
        // Headings also need room for the sort arrow.
        const len = c.split('\n')[0].length + (n === 0 && header ? 3 : 0)
        if (len > w[i]) w[i] = len
      })
    return w.map((x) => Math.min(Math.max(x, 4), 40) + 3)
  }, [parsed, cols, header])
  const numW = String(body.length).length + 2
  const totalCh = numW + widths.reduce((a, b) => a + b, 0)

  const scroller = useRef<HTMLDivElement>(null)
  const virt = useVirtualizer({ count: shown.length, getScrollElement: () => scroller.current, estimateSize: () => ROW_H, overscan: 15 })

  const toggleSort = (col: number) => setSort((s) => (!s || s.col !== col ? { col, dir: 1 } : s.dir === 1 ? { col, dir: -1 } : null))
  const label = (i: number) => (header && heads[i]?.trim()) || columnLetter(i)

  if (!parsed.length) return <p className="p-6 text-faint">{tr('This file is empty.')}</p>

  return (
    <div className="flex h-full min-h-0 w-full flex-col bg-ground text-read">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-lift px-3 py-1.5 text-side text-faint">
        <label className="field flex items-center gap-1.5 focus-within:border-accent">
          <Search className="h-3.5 w-3.5" />
          <input
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder={tr('Filter rows')}
            aria-label={tr('Filter rows')}
            className="w-40 bg-transparent text-read text-ink outline-none placeholder:text-faint"
          />
        </label>
        <label className="flex items-center gap-1">
          <input type="checkbox" checked={header} onChange={(e) => setHeader(e.target.checked)} /> {tr('First row is headings')}
        </label>
        <span>
          {filter.trim() ? tr('{n} of ', { n: shown.length.toLocaleString(locale) }) : ''}
          {tr('{n} rows × {cols} columns{x} · separated by {DELIMITERS}', { n: body.length.toLocaleString(locale), cols, x: truncated ? tr(' (the start of the file)') : '', DELIMITERS: DELIMITERS[delim] })}
        </span>
      </div>
      <div ref={scroller} className="min-h-0 flex-1 overflow-auto" role="table" aria-label={name} aria-rowcount={shown.length + 1}>
        <div style={{ width: `${totalCh}ch`, minWidth: '100%' }} className="font-mono text-tiny">
          <div role="row" className="sticky top-0 z-10 flex border-b border-edge bg-raised font-sans font-medium text-soft">
            <div role="columnheader" style={{ width: `${numW}ch` }} className="shrink-0 px-2 py-1.5 text-right text-side text-faint">
              #
            </div>
            {widths.map((w, i) => (
              <button
                key={i}
                role="columnheader"
                aria-sort={sort?.col === i ? (sort.dir === 1 ? 'ascending' : 'descending') : 'none'}
                onClick={() => toggleSort(i)}
                title={tr('Sort by {x}', { x: label(i) })}
                style={{ width: `${w}ch` }}
                className={cx('flex shrink-0 items-center gap-1 border-l border-lift px-2 py-1.5 hover:bg-lift', numeric[i] && 'flex-row-reverse text-right')}
              >
                <span className="min-w-0 truncate">{label(i)}</span>
                {sort?.col === i && (sort.dir === 1 ? <ArrowUp className="h-3.5 w-3.5 shrink-0 text-accent" /> : <ArrowDown className="h-3.5 w-3.5 shrink-0 text-accent" />)}
              </button>
            ))}
          </div>
          <div style={{ height: virt.getTotalSize() }} className="relative">
            {virt.getVirtualItems().map((v) => {
              const r = shown[v.index]
              return (
                <div
                  key={v.key}
                  role="row"
                  style={{ transform: `translateY(${v.start}px)`, height: ROW_H }}
                  className={cx('absolute top-0 left-0 flex w-full items-center border-b border-raised hover:bg-raised', v.index % 2 === 1 && 'bg-raised/40')}
                >
                  <div role="cell" style={{ width: `${numW}ch` }} className="shrink-0 px-2 text-right text-side text-faint">
                    {r.n}
                  </div>
                  {widths.map((w, i) => {
                    const c = r.cells[i] ?? ''
                    return (
                      <div
                        key={i}
                        role="cell"
                        title={c.length > w - 3 || c.includes('\n') ? c : undefined}
                        style={{ width: `${w}ch` }}
                        className={cx('shrink-0 truncate border-l border-raised px-2 text-soft', numeric[i] && 'text-right tabular-nums')}
                      >
                        {c.replace(/\s*\n\s*/g, ' ⏎ ')}
                      </div>
                    )
                  })}
                </div>
              )
            })}
          </div>
          {shown.length === 0 && <p className="p-6 font-sans text-faint">{tr('No rows match “{filter}”.', { filter })}</p>}
        </div>
      </div>
    </div>
  )
}

// A, B, … Z, AA, AB, as in a spreadsheet.
function columnLetter(i: number) {
  let s = ''
  for (i++; i > 0; i = Math.floor((i - 1) / 26)) s = String.fromCharCode(65 + ((i - 1) % 26)) + s
  return s
}
