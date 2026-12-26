import { useState } from 'react'
import type { SpaceUse } from '../api'
import { formatBytes } from '../lib/format'
import { cx } from './ui'

// How full someone's own files are, against their space limit.
export function SpaceBar({ space, className, compact }: { space: SpaceUse; className?: string; compact?: boolean }) {
  const pct = space.limit > 0 ? Math.min(100, (space.used / space.limit) * 100) : 0
  const color = pct >= 95 ? 'bg-red-500' : pct >= 80 ? 'bg-amber-500' : 'bg-sky-500'
  return (
    <div className={className}>
      <div className={cx('flex justify-between gap-2 text-slate-400', compact ? 'text-xs' : 'text-sm')}>
        <span>
          {formatBytes(space.used)} used{space.limit > 0 ? ` of ${formatBytes(space.limit)}` : ''}
        </span>
        <span>{space.limit > 0 ? (space.used >= space.limit ? 'Full' : `${formatBytes(space.limit - space.used)} free`) : 'No limit'}</span>
      </div>
      {space.limit > 0 && (
        <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-slate-800" role="progressbar" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100} aria-label="Space used">
          <div className={cx('h-full rounded-full', color)} style={{ width: `${Math.max(pct, 1)}%` }} />
        </div>
      )}
    </div>
  )
}

const UNITS = [
  ['MB', 1024 ** 2],
  ['GB', 1024 ** 3],
  ['TB', 1024 ** 4],
] as const

function split(bytes: number): [string, number] {
  if (bytes <= 0) return ['', 1024 ** 3]
  const [, u] = [...UNITS].reverse().find(([, u]) => bytes >= u) ?? UNITS[0]
  return [String(+(bytes / u).toFixed(2)), u]
}

// A space limit: any amount in MB, GB or TB, or none (0).
export function QuotaInput({ value, onChange, id }: { value: number; onChange: (bytes: number) => void; id?: string }) {
  const [initial, initialUnit] = split(value)
  const [text, setText] = useState(initial)
  const [unit, setUnit] = useState<number>(initialUnit)
  const update = (t: string, u: number) => {
    setText(t)
    setUnit(u)
    const n = parseFloat(t.replace(',', '.'))
    onChange(t.trim() === '' || !(n > 0) ? 0 : Math.round(n * u))
  }
  return (
    <div className="flex items-center gap-2">
      <input
        id={id}
        inputMode="decimal"
        placeholder="No limit"
        value={text}
        onChange={(e) => update(e.target.value, unit)}
        className="w-28 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm outline-none focus:border-sky-500"
      />
      <select value={unit} onChange={(e) => update(text, Number(e.target.value))} className="rounded-lg border border-slate-700 bg-slate-950 px-2 py-2 text-sm" aria-label="Unit">
        {UNITS.map(([l, u]) => (
          <option key={l} value={u}>
            {l}
          </option>
        ))}
      </select>
      <span className="text-xs text-slate-500">{text.trim() === '' ? 'empty = no limit' : ''}</span>
    </div>
  )
}
