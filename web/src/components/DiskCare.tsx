// Home-server care on the Disks page: how the SMART sector counters move,
// and what a disk holds by type of file.
import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, type HealthPoint, type HealthTrend, type StorageCategory } from '../api'
import { formatBytes } from '../lib/format'
import { LineChart, type Point } from './charts'
import { cx } from './ui'
import { digits, locale, tr } from '../lib/i18n'
import { count } from '../lib/counts'

// ---- SMART sector counters ----

const COUNTERS: { key: 'reallocated' | 'pending' | 'uncorrectable'; title: string; hint: string }[] = [
  { key: 'reallocated', title: tr('Reallocated sectors'), hint: tr('Bad areas the disk has replaced with spares.') },
  { key: 'pending', title: tr('Pending sectors'), hint: tr('Unreadable areas waiting to be replaced.') },
  { key: 'uncorrectable', title: tr('Uncorrectable sectors'), hint: tr('Areas that could not be read at all (on SSDs: media errors).') },
]

// "Up 16 in 60 days (about 8 a month)", "No change in 30 days".
function trendText(t: HealthTrend | undefined): { text: string; rising: boolean } {
  if (!t) return { text: tr('No readings yet'), rising: false }
  const span = t.days >= 1 ? tr('in {days}', { days: count(Math.round(t.days), 'day') }) : tr('so far')
  if (t.change === 0) return { text: tr('No change {span}', { span }), rising: false }
  const perMonth = Math.abs(t.perMonth)
  const rate = t.days >= 7 && perMonth > 0 ? tr(' (about {x} a month)', { x: perMonth < 10 ? digits(perMonth, 1, 0) : Math.round(perMonth) }) : ''
  return t.change > 0
    ? { text: tr('Up {change} {span}{rate}', { change: t.change.toLocaleString(locale), span, rate }), rising: true }
    : { text: tr('Down {change} {span}', { change: Math.abs(t.change).toLocaleString(locale), span }), rising: false }
}

// Readings as they are for a week or less; the day's highest for longer ranges.
function series(health: HealthPoint[], key: 'reallocated' | 'pending' | 'uncorrectable', days: number): Point[] {
  const raw = health.filter((h) => h[key] != null).map((h) => ({ x: h.at * 1000, y: h[key] as number }))
  if (days <= 7) return raw
  const byDay = new Map<string, Point>()
  for (const p of raw) {
    const d = new Date(p.x).toDateString()
    const cur = byDay.get(d)
    if (!cur || p.y > cur.y) byDay.set(d, { x: new Date(d).getTime() + 43200000, y: p.y })
  }
  return [...byDay.values()]
}

export function SectorTrends({
  health,
  trends,
  days,
  dayFmt,
  timeFmt,
}: {
  health: HealthPoint[]
  trends: HealthTrend[]
  days: number
  dayFmt: (x: number) => string
  timeFmt: (x: number) => string
}) {
  const charts = useMemo(() => COUNTERS.map((c) => ({ ...c, points: series(health, c.key, days), trend: trends.find((t) => t.counter === c.key) })), [health, trends, days])
  const shown = charts.filter((c) => c.points.length > 0)
  if (shown.length === 0) return null
  return (
    <section className="rounded-card bg-raised p-4">
      <h2 className="text-read font-semibold">{tr('Bad sectors over time')}</h2>
      <p className="text-side text-faint">
        {tr('A few bad sectors that stay the same can be fine for years. Numbers that keep growing mean the disk is wearing out: keep your backups current.')}
      </p>
      <div className="mt-3 grid gap-4 lg:grid-cols-3">
        {shown.map((c) => {
          const { text, rising } = trendText(c.trend)
          const max = Math.max(...c.points.map((p) => p.y))
          return (
            <div key={c.key} className="min-w-0">
              <h3 className="text-read">{c.title}</h3>
              <p className={cx('text-side', rising ? 'font-medium text-warn' : 'text-faint')} title={c.hint}>
                {c.trend ? tr('{last} now · ', { last: c.trend.last.toLocaleString(locale) }) : ''}
                {text}
              </p>
              <div className="mt-2">
                <LineChart
                  points={c.points}
                  label={c.title}
                  height={150}
                  yMax={Math.max(4, max)}
                  yFormat={(v) => Math.round(v).toLocaleString(locale)}
                  xFormat={days <= 7 ? timeFmt : dayFmt}
                />
              </div>
            </div>
          )
        })}
      </div>
    </section>
  )
}

// ---- storage by type ----

// Validated as a categorical set on the dark slate surface (charts.tsx COLORS).
const CATEGORY: Record<StorageCategory, { label: string; color: string }> = {
  videos: { label: tr('Videos'), color: '#338ced' },
  photos: { label: tr('Photos'), color: '#e76624' },
  music: { label: tr('Music'), color: '#00a888' },
  documents: { label: tr('Documents'), color: '#d28e05' },
  archives: { label: tr('Archives'), color: '#e24d8b' },
  backups: { label: tr('Backups'), color: '#9887ef' },
  other: { label: tr('Other'), color: '#475569' },
}

const pct = (part: number, whole: number) => {
  if (!whole) return '0%'
  const p = (part / whole) * 100
  return p > 0 && p < 1 ? '<1%' : `${Math.round(p)}%`
}

export function StorageByType({ disk }: { disk: string }) {
  const q = useQuery({ queryKey: ['categories', disk], queryFn: () => api.diskCategories(disk), retry: false })
  const [hover, setHover] = useState<StorageCategory | null>(null)
  if (!q.data) return null // loading, or not allowed to see the whole disk
  const { size, categories, indexed } = q.data
  const shown = categories.filter((c) => c.size > 0)
  const hc = hover ? categories.find((c) => c.name === hover) : undefined
  return (
    <section className="rounded-card bg-raised p-4" aria-labelledby="by-type-title">
      <div className="flex flex-wrap items-baseline gap-x-3">
        <h2 id="by-type-title" className="text-read font-semibold">
          {tr('What’s on this disk')}
        </h2>
        <span className="text-side text-faint">
          {tr('{size} in {files}', { size: formatBytes(size), files: count(q.data.files, 'file') })}{!indexed && tr(' · still counting (first index scan)')}
        </span>
      </div>
      {shown.length === 0 ? (
        <p className="mt-2 text-read text-faint">{tr('No files indexed yet.')}</p>
      ) : (
        <>
          <div className="relative mt-3">
            <div className="flex h-5 gap-[2px] overflow-hidden rounded-[4px]" role="img" aria-label={shown.map((c) => `${CATEGORY[c.name].label} ${pct(c.size, size)}`).join(', ')}>
              {shown.map((c) => (
                <div
                  key={c.name}
                  className={cx('h-full min-w-[3px] transition-[filter]', hover && hover !== c.name && 'brightness-50')}
                  style={{ flexGrow: c.size, flexBasis: 0, background: CATEGORY[c.name].color }}
                  onPointerEnter={() => setHover(c.name)}
                  onPointerLeave={() => setHover(null)}
                />
              ))}
            </div>
            <p className="mt-1 h-4 text-side text-soft tabular-nums" aria-live="polite">
              {hc && `${CATEGORY[hc.name].label}: ${formatBytes(hc.size)} · ${pct(hc.size, size)} · ${count(hc.files, 'file')}`}
            </p>
          </div>
          <ul className="mt-1 grid grid-cols-1 gap-x-6 gap-y-1 text-read min-[420px]:grid-cols-2 lg:grid-cols-4">
            {shown.map((c) => (
              <li
                key={c.name}
                className={cx('flex items-center gap-2 rounded-mark px-1 py-0.5', hover === c.name && 'bg-lift')}
                onPointerEnter={() => setHover(c.name)}
                onPointerLeave={() => setHover(null)}
                title={`${count(c.files, 'file')}${c.name === 'backups' ? tr(': scheduled copies, backup folders and backup files') : ''}`}
              >
                <span className="inline-block h-2.5 w-2.5 shrink-0 rounded-mark" style={{ background: CATEGORY[c.name].color }} />
                <span className="min-w-0 flex-1 truncate text-soft">{CATEGORY[c.name].label}</span>
                <span className="shrink-0 text-soft tabular-nums">{formatBytes(c.size)}</span>
                <span className="w-10 shrink-0 text-right text-side text-faint tabular-nums">{pct(c.size, size)}</span>
              </li>
            ))}
          </ul>
          {categories.some((c) => c.name === 'backups' && c.size > 0) && (
            <p className="mt-2 text-side text-faint">{tr('Backups are scheduled copies, folders named Backup or Time Machine, and backup files (.bak and the like); they’re not counted again as videos or photos.')}</p>
          )}
        </>
      )}
    </section>
  )
}
