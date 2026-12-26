import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Download } from 'lucide-react'
import { api, type OfficeDoc, type OfficeRun } from '../api'
import { Button, Spinner, cx, errorText } from './ui'

// A readable view of an Office document: text, headings, lists and tables
// for documents; one table per sheet; slide text for presentations. Layout,
// images and formulas are not reproduced.
export default function OfficeView({ url, onDownload }: { url: string; onDownload: () => void }) {
  const doc = useQuery({ queryKey: ['office', url], queryFn: () => api.office(url), retry: false })
  if (doc.isLoading) return <Spinner className="h-8 w-8" />
  if (doc.isError)
    return (
      <div className="flex flex-col items-center gap-4 p-6 text-center">
        <p className="text-slate-300">{errorText(doc.error)}</p>
        <Button variant="primary" onClick={onDownload}>
          <Download className="h-4 w-4" /> Download
        </Button>
      </div>
    )
  const d = doc.data!
  return (
    <div className="flex h-full w-full flex-col bg-slate-950">
      <div className="flex items-center gap-3 border-b border-slate-800 px-3 py-1.5 text-xs text-slate-400">
        <span>Simplified preview: layout, images and formulas are not shown.</span>
        {d.truncated && <span className="text-amber-300">Long document: only the start is shown.</span>}
      </div>
      <div className="min-h-0 flex-1 overflow-auto">
        {d.sheets ? <Sheets doc={d} /> : d.slides ? <Slides doc={d} /> : <Document doc={d} />}
      </div>
    </div>
  )
}

function Runs({ runs }: { runs?: OfficeRun[] }) {
  if (!runs?.length) return <br />
  return (
    <>
      {runs.map((r, i) => (
        <span key={i} className={cx(r.b && 'font-semibold', r.i && 'italic', r.u && 'underline')}>
          {r.t}
        </span>
      ))}
    </>
  )
}

const heading: Record<string, string> = {
  h1: 'text-2xl font-semibold mt-6 mb-3',
  h2: 'text-xl font-semibold mt-5 mb-2',
  h3: 'text-lg font-semibold mt-4 mb-2',
  h4: 'font-semibold mt-3 mb-1',
  h5: 'font-semibold mt-3 mb-1',
  h6: 'font-semibold mt-3 mb-1',
}

function Document({ doc }: { doc: OfficeDoc }) {
  const blocks = doc.blocks ?? []
  if (blocks.length === 0) return <p className="p-6 text-slate-400">This document has no text.</p>
  return (
    <article className="mx-auto max-w-3xl px-5 py-6 text-[15px] leading-relaxed whitespace-pre-wrap text-slate-200">
      {blocks.map((b, i) => {
        if (b.kind === 'table') return <Table key={i} rows={b.rows ?? []} className="my-4" />
        if (b.kind === 'li')
          return (
            <div key={i} className="flex gap-2 pl-2">
              <span aria-hidden className="text-slate-500">•</span>
              <span>
                <Runs runs={b.runs} />
              </span>
            </div>
          )
        const H = heading[b.kind]
        return (
          <p key={i} className={H ?? 'mb-2'} role={H ? 'heading' : undefined} aria-level={H ? Number(b.kind[1]) : undefined}>
            <Runs runs={b.runs} />
          </p>
        )
      })}
    </article>
  )
}

function Table({ rows, className, header = true }: { rows: string[][]; className?: string; header?: boolean }) {
  const cols = Math.max(0, ...rows.map((r) => r.length))
  if (cols === 0) return null
  return (
    <div className={cx('overflow-x-auto', className)}>
      <table className="border-collapse text-sm">
        <tbody>
          {rows.map((r, i) => (
            <tr key={i} className={cx(header && i === 0 && 'bg-slate-800/60 font-medium')}>
              {Array.from({ length: cols }, (_, j) => (
                <td key={j} className="border border-slate-700 px-2 py-1 align-top whitespace-pre-wrap">
                  {r[j] ?? ''}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

const colName = (i: number) => {
  let s = ''
  for (i++; i > 0; i = Math.floor((i - 1) / 26)) s = String.fromCharCode(65 + ((i - 1) % 26)) + s
  return s
}

function Sheets({ doc }: { doc: OfficeDoc }) {
  const sheets = doc.sheets ?? []
  const [at, setAt] = useState(0)
  const sheet = sheets[at]
  if (!sheet) return <p className="p-6 text-slate-400">This workbook is empty.</p>
  const cols = Math.max(1, ...sheet.rows.map((r) => r.length))
  return (
    <div className="flex h-full flex-col">
      <div className="min-h-0 flex-1 overflow-auto">
        {sheet.rows.length === 0 ? (
          <p className="p-6 text-slate-400">This sheet is empty.</p>
        ) : (
          <table className="border-collapse font-mono text-xs sm:text-sm">
            <thead className="sticky top-0 bg-slate-900 text-slate-500">
              <tr>
                <th className="border border-slate-800 px-2" />
                {Array.from({ length: cols }, (_, j) => (
                  <th key={j} scope="col" className="border border-slate-800 px-2 py-0.5 font-normal">
                    {colName(j)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {sheet.rows.map((r, i) => (
                <tr key={i}>
                  <th scope="row" className="sticky left-0 border border-slate-800 bg-slate-900 px-2 text-right font-normal text-slate-500">
                    {i + 1}
                  </th>
                  {Array.from({ length: cols }, (_, j) => (
                    <td
                      key={j}
                      className={cx(
                        'border border-slate-800 px-2 py-0.5 whitespace-nowrap text-slate-200',
                        r[j] && /^-?[\d.,]+(e[+-]?\d+)?%?$/i.test(r[j]) && 'text-right tabular-nums',
                      )}
                    >
                      {r[j] ?? ''}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {sheet.truncated && <p className="p-3 text-xs text-amber-300">Only the first rows of this sheet are shown.</p>}
      </div>
      {sheets.length > 1 && (
        <div role="tablist" className="flex gap-1 overflow-x-auto border-t border-slate-800 bg-slate-900 px-2 py-1">
          {sheets.map((s, i) => (
            <button
              key={i}
              role="tab"
              aria-selected={i === at}
              onClick={() => setAt(i)}
              className={cx('rounded px-3 py-1 text-sm whitespace-nowrap', i === at ? 'bg-slate-700 text-slate-50' : 'text-slate-400 hover:bg-slate-800')}
            >
              {s.name || `Sheet ${i + 1}`}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function Slides({ doc }: { doc: OfficeDoc }) {
  const slides = doc.slides ?? []
  if (slides.length === 0) return <p className="p-6 text-slate-400">This presentation has no slides.</p>
  return (
    <ol className="mx-auto flex max-w-3xl flex-col gap-4 px-4 py-6">
      {slides.map((s, i) => (
        <li key={i} className="rounded-xl border border-slate-800 bg-slate-900 p-5">
          <p className="mb-2 text-xs text-slate-500">Slide {i + 1}</p>
          {s.paragraphs.length === 0 ? (
            <p className="text-sm text-slate-500">No text on this slide.</p>
          ) : (
            <>
              <h3 className="text-lg font-semibold text-slate-100">{s.paragraphs[0]}</h3>
              {s.paragraphs.slice(1).map((p, j) => (
                <p key={j} className="mt-1 whitespace-pre-wrap text-slate-300">
                  {p}
                </p>
              ))}
            </>
          )}
        </li>
      ))}
    </ol>
  )
}
