import { useEffect, useMemo, useState } from 'react'
import { hunks, type DiffLine } from '../lib/diff'
import { cx } from './ui'

// A line diff (lib/diff.ts) shown unified (one column, two line numbers) or
// side by side (before on the left, after on the right). Unchanged stretches
// are folded; click to show them. Used by Compare and by file versions.

type Pair = { l?: DiffLine; r?: DiffLine }

// sideBySide lines up removed lines with the added lines that replace them.
export function sideBySide(lines: DiffLine[]): Pair[] {
  const out: Pair[] = []
  let i = 0
  while (i < lines.length) {
    if (lines[i].op === ' ') {
      out.push({ l: lines[i], r: lines[i] })
      i++
      continue
    }
    const del: DiffLine[] = []
    const add: DiffLine[] = []
    while (i < lines.length && lines[i].op === '-') del.push(lines[i++])
    while (i < lines.length && lines[i].op === '+') add.push(lines[i++])
    for (let k = 0; k < Math.max(del.length, add.length); k++) out.push({ l: del[k], r: add[k] })
  }
  return out
}

const MODE_KEY = 'browsy.diffMode'

export default function TextDiffView({ lines, before = 'A', after = 'B' }: { lines: DiffLine[]; before?: string; after?: string }) {
  const [mode, setModeState] = useState<'unified' | 'split'>(() => {
    try {
      const m = localStorage.getItem(MODE_KEY)
      if (m === 'unified' || m === 'split') return m
    } catch {
      /* no storage */
    }
    return window.matchMedia('(min-width: 48rem)').matches ? 'split' : 'unified'
  })
  const setMode = (m: 'unified' | 'split') => {
    setModeState(m)
    try {
      localStorage.setItem(MODE_KEY, m)
    } catch {
      /* no storage */
    }
  }
  const [open, setOpen] = useState<Set<number>>(new Set())
  useEffect(() => setOpen(new Set()), [lines])
  const parts = useMemo(() => hunks(lines), [lines])
  const added = lines.filter((l) => l.op === '+').length
  const removed = lines.filter((l) => l.op === '-').length
  const shown = (ls: DiffLine[], key: string) =>
    mode === 'unified' ? ls.map((l, j) => <Row key={`${key}-${j}`} l={l} />) : sideBySide(ls).map((p, j) => <SplitRow key={`${key}-${j}`} p={p} />)
  return (
    <section className="overflow-hidden rounded-xl border border-slate-800 bg-slate-900">
      <div className="flex flex-wrap items-center gap-2 border-b border-slate-800 px-3 py-2 text-xs text-slate-400">
        <span className="flex-1">
          <span className="text-emerald-300">+{added}</span> lines only in {after} · <span className="text-red-300">−{removed}</span> lines only in {before}
        </span>
        <div role="radiogroup" aria-label="Diff layout" className="flex rounded-lg border border-slate-700 p-0.5">
          {(
            [
              ['split', 'Side by side'],
              ['unified', 'Unified'],
            ] as const
          ).map(([m, label]) => (
            <button key={m} role="radio" aria-checked={mode === m} onClick={() => setMode(m)} className={cx('rounded-md px-2 py-1', mode === m ? 'bg-sky-900 text-sky-100' : 'hover:text-slate-200')}>
              {label}
            </button>
          ))}
        </div>
      </div>
      {mode === 'split' && (
        <div className="grid grid-cols-2 border-b border-slate-800 text-xs text-slate-400">
          <span className="truncate px-3 py-1">{before}</span>
          <span className="truncate border-l border-slate-800 px-3 py-1">{after}</span>
        </div>
      )}
      <div className="overflow-x-auto font-mono text-xs leading-5">
        {parts.map((h, i) =>
          'lines' in h ? (
            shown(h.lines, String(i))
          ) : open.has(i) ? (
            shown(lines.slice(h.from, h.from + h.skipped), String(i))
          ) : (
            <button key={i} onClick={() => setOpen(new Set(open).add(i))} className="block w-full bg-slate-950/60 px-3 py-1 text-left text-sky-400 hover:bg-slate-800">
              ⋯ Show {h.skipped.toLocaleString()} unchanged lines
            </button>
          ),
        )}
      </div>
    </section>
  )
}

function Row({ l }: { l: DiffLine }) {
  return (
    <div className={cx('flex whitespace-pre', l.op === '+' ? 'bg-emerald-950/70' : l.op === '-' ? 'bg-red-950/70' : '')}>
      <span className="w-12 shrink-0 pr-2 text-right text-slate-600 select-none">{l.a ?? ''}</span>
      <span className="w-12 shrink-0 pr-2 text-right text-slate-600 select-none">{l.b ?? ''}</span>
      <span className={cx('w-4 shrink-0 select-none', l.op === '+' ? 'text-emerald-300' : l.op === '-' ? 'text-red-300' : 'text-slate-600')}>{l.op === ' ' ? '' : l.op === '-' ? '−' : '+'}</span>
      <span className="pr-4 text-slate-200">{l.text || ' '}</span>
    </div>
  )
}

function Half({ l, side }: { l?: DiffLine; side: 'l' | 'r' }) {
  const changed = l && l.op !== ' '
  return (
    <div className={cx('flex min-w-0 whitespace-pre-wrap break-all', !l ? 'bg-slate-950/50' : changed ? (side === 'l' ? 'bg-red-950/70' : 'bg-emerald-950/70') : '', side === 'r' && 'border-l border-slate-800')}>
      <span className="w-10 shrink-0 pr-2 text-right text-slate-600 select-none">{l ? (side === 'l' ? l.a : l.b) : ''}</span>
      <span className="min-w-0 flex-1 pr-2 text-slate-200">{l ? l.text || ' ' : ''}</span>
    </div>
  )
}

function SplitRow({ p }: { p: Pair }) {
  return (
    <div className="grid grid-cols-2">
      <Half l={p.l} side="l" />
      <Half l={p.r} side="r" />
    </div>
  )
}
