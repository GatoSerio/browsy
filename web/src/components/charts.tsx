// Small, dependency-free charts for the disk pages. Colors are validated for
// the dark slate surface.
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { cx } from './ui'
import { tr } from '../lib/i18n'

export const COLORS = {
  series: '#338ced', // blue: the one series in line charts, folders in the treemap
  files: '#e76624', // orange: files in the treemap
  rest: 'var(--color-edge)', // the "everything else" tile
  grid: 'var(--color-lift)',
  axis: 'var(--color-edge)',
  ink2: 'var(--color-faint)',
  surface: 'var(--color-raised)', // the card the charts sit on
  good: '#0aac23',
  warning: '#fbb315',
  critical: '#dc3c3d',
}

function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setWidth(Math.floor(e.contentRect.width)))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return [ref, width] as const
}

// Round tick values: 1, 2 or 5 times a power of ten.
function niceTicks(min: number, max: number, count = 4): number[] {
  if (max <= min) max = min + 1
  const raw = (max - min) / count
  const pow = 10 ** Math.floor(Math.log10(raw))
  const step = [1, 2, 5, 10].map((m) => m * pow).find((s) => s >= raw) ?? raw
  const out: number[] = []
  for (let v = Math.floor(min / step) * step; v <= max + step * 0.001; v += step) out.push(v)
  if (out[out.length - 1] < max) out.push(out[out.length - 1] + step)
  return out
}

export type Point = { x: number; y: number }

// One series over time: 2px line, a faint area wash, a dot and label at the
// latest value, and a crosshair tooltip that snaps to the nearest point
// (pointer or arrow keys). A table view sits under the chart.
export function LineChart({
  points,
  yFormat,
  xFormat,
  label,
  height = 180,
  zeroBased = true,
  yMin,
  yMax,
}: {
  points: Point[]
  yFormat: (v: number) => string
  xFormat: (x: number) => string
  label: string
  height?: number
  zeroBased?: boolean
  yMin?: number
  yMax?: number
}) {
  const [ref, width] = useWidth<HTMLDivElement>()
  const [hover, setHover] = useState<number | null>(null)
  const pad = { top: 12, right: 56, bottom: 22, left: 52 }
  const w = Math.max(0, width - pad.left - pad.right)
  const h = height - pad.top - pad.bottom

  const { ticks, sx, sy } = useMemo(() => {
    const ys = points.map((p) => p.y)
    let lo = yMin ?? (zeroBased ? 0 : Math.min(...ys))
    let hi = yMax ?? Math.max(...ys)
    if (!zeroBased && yMin === undefined) {
      const span = hi - lo || Math.abs(hi) * 0.1 || 1
      lo -= span * 0.15
      hi += span * 0.15
    }
    const ticks = niceTicks(lo, hi)
    const t0 = ticks[0]
    const t1 = ticks[ticks.length - 1]
    const x0 = points[0]?.x ?? 0
    const x1 = points[points.length - 1]?.x ?? 1
    return {
      ticks,
      sx: (x: number) => (x1 === x0 ? w / 2 : ((x - x0) / (x1 - x0)) * w),
      sy: (y: number) => h - ((y - t0) / (t1 - t0 || 1)) * h,
    }
  }, [points, w, h, zeroBased, yMin, yMax])

  if (points.length === 0) return <p className="py-6 text-center text-read text-faint">{tr('No data yet.')}</p>

  const line = points.map((p, i) => `${i ? 'L' : 'M'}${sx(p.x).toFixed(1)},${sy(p.y).toFixed(1)}`).join('')
  const area = `${line}L${sx(points[points.length - 1].x).toFixed(1)},${h}L${sx(points[0].x).toFixed(1)},${h}Z`
  const last = points[points.length - 1]
  const hp = hover !== null ? points[hover] : null

  const nearest = (clientX: number, el: Element) => {
    const x = clientX - el.getBoundingClientRect().left - pad.left
    let best = 0
    points.forEach((p, i) => {
      if (Math.abs(sx(p.x) - x) < Math.abs(sx(points[best].x) - x)) best = i
    })
    return best
  }

  // X labels: first and last, plus the middle when there is room.
  const xLabels = points.length > 1 ? (w > 300 ? [0, Math.floor((points.length - 1) / 2), points.length - 1] : [0, points.length - 1]) : [0]

  return (
    <figure className="m-0">
      <div ref={ref} className="relative" style={{ height }}>
        {width > 0 && (
          <svg
            width={width}
            height={height}
            role="img"
            aria-label={tr('{label}: latest {y}', { label, y: yFormat(last.y) })}
            tabIndex={0}
            className="touch-pan-y outline-none focus-visible:ring-2 focus-visible:ring-accent"
            onPointerMove={(e) => setHover(nearest(e.clientX, e.currentTarget))}
            onPointerLeave={() => setHover(null)}
            onBlur={() => setHover(null)}
            onKeyDown={(e) => {
              if (e.key === 'ArrowLeft') setHover((v) => Math.max(0, (v ?? points.length) - 1))
              else if (e.key === 'ArrowRight') setHover((v) => Math.min(points.length - 1, (v ?? -1) + 1))
              else return
              e.preventDefault()
            }}
          >
            <g transform={`translate(${pad.left},${pad.top})`}>
              {ticks.map((t) => (
                <g key={t}>
                  <line x1={0} x2={w} y1={sy(t)} y2={sy(t)} stroke={COLORS.grid} strokeWidth={1} />
                  <text x={-8} y={sy(t)} dy="0.32em" textAnchor="end" fontSize={11} fill={COLORS.ink2} className="tabular-nums">
                    {yFormat(t)}
                  </text>
                </g>
              ))}
              <line x1={0} x2={w} y1={h} y2={h} stroke={COLORS.axis} strokeWidth={1} />
              {xLabels.map((i, k) => (
                <text
                  key={i}
                  x={sx(points[i].x)}
                  y={h + 16}
                  fontSize={11}
                  fill={COLORS.ink2}
                  textAnchor={k === 0 && xLabels.length > 1 ? 'start' : k === xLabels.length - 1 && xLabels.length > 1 ? 'end' : 'middle'}
                >
                  {xFormat(points[i].x)}
                </text>
              ))}
              <path d={area} fill={COLORS.series} opacity={0.1} />
              <path d={line} fill="none" stroke={COLORS.series} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
              <circle cx={sx(last.x)} cy={sy(last.y)} r={4} fill={COLORS.series} stroke={COLORS.surface} strokeWidth={2} />
              <text x={sx(last.x) + 8} y={sy(last.y)} dy="0.32em" fontSize={12} fill="var(--color-soft)" className="tabular-nums">
                {yFormat(last.y)}
              </text>
              {hp && (
                <g pointerEvents="none">
                  <line x1={sx(hp.x)} x2={sx(hp.x)} y1={0} y2={h} stroke={COLORS.ink2} strokeWidth={1} />
                  <circle cx={sx(hp.x)} cy={sy(hp.y)} r={4} fill={COLORS.series} stroke={COLORS.surface} strokeWidth={2} />
                </g>
              )}
            </g>
          </svg>
        )}
        {hp && (
          <div
            className="pointer-events-none absolute top-0 z-10 rounded-mark border border-edge bg-ground/95 px-2.5 py-1.5 text-side shadow-lg"
            style={{ left: Math.min(Math.max(pad.left + sx(hp.x) - 60, 0), Math.max(0, width - 130)) }}
          >
            <div className="flex items-center gap-1.5">
              <span className="inline-block h-0.5 w-3 rounded-mark" style={{ background: COLORS.series }} />
              <span className="font-semibold text-ink tabular-nums">{yFormat(hp.y)}</span>
            </div>
            <div className="text-faint">{xFormat(hp.x)}</div>
          </div>
        )}
      </div>
      <details className="mt-1 text-side text-faint">
        <summary className="cursor-pointer select-none">{tr('Show as table')}</summary>
        <div className="mt-2 max-h-48 overflow-y-auto">
          <table className="w-full tabular-nums">
            <tbody>
              {[...points].reverse().map((p) => (
                <tr key={p.x} className="border-b border-lift">
                  <td className="py-1">{xFormat(p.x)}</td>
                  <td className="py-1 text-right text-soft">{yFormat(p.y)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </figure>
  )
}

// ---- treemap ----

export type Tile = { key: string; label: string; value: number; color: string; detail: string; onClick?: () => void }

type Rect = { x: number; y: number; w: number; h: number }

// Squarified treemap layout (Bruls, Huizing, van Wijk): fills rows along the
// shorter side while that keeps tiles closer to square.
function squarify(values: number[], box: Rect): Rect[] {
  const total = values.reduce((a, b) => a + b, 0)
  if (!total || box.w <= 0 || box.h <= 0) return values.map(() => ({ x: 0, y: 0, w: 0, h: 0 }))
  const scale = (box.w * box.h) / total
  const areas = values.map((v) => v * scale)
  const out: Rect[] = []
  let { x, y, w, h } = box
  let i = 0
  const worst = (row: number[], side: number) => {
    const s = row.reduce((a, b) => a + b, 0)
    const mx = Math.max(...row)
    const mn = Math.min(...row)
    return Math.max((side * side * mx) / (s * s), (s * s) / (side * side * mn))
  }
  while (i < areas.length) {
    const side = Math.min(w, h)
    const row = [areas[i]]
    let j = i + 1
    while (j < areas.length && worst([...row, areas[j]], side) <= worst(row, side)) row.push(areas[j++])
    const s = row.reduce((a, b) => a + b, 0)
    if (w >= h) {
      const rw = s / h
      let yy = y
      for (const a of row) {
        out.push({ x, y: yy, w: rw, h: a / rw })
        yy += a / rw
      }
      x += rw
      w -= rw
    } else {
      const rh = s / w
      let xx = x
      for (const a of row) {
        out.push({ x: xx, y, w: a / rh, h: rh })
        xx += a / rh
      }
      y += rh
      h -= rh
    }
    i = j
  }
  return out
}

export function Treemap({ tiles, height = 340, legend }: { tiles: Tile[]; height?: number; legend: ReactNode }) {
  const [ref, width] = useWidth<HTMLDivElement>()
  const [hover, setHover] = useState<{ t: Tile; x: number; y: number } | null>(null)
  useEffect(() => setHover(null), [tiles]) // new folder: drop the old tooltip
  const shown = tiles.filter((t) => t.value > 0)
  const rects = squarify(
    shown.map((t) => t.value),
    { x: 0, y: 0, w: width, h: height },
  )
  const gap = 2 // surface gap between tiles
  return (
    <figure className="m-0">
      <div ref={ref} className="relative overflow-hidden rounded-control" style={{ height }} onPointerLeave={() => setHover(null)}>
        {width > 0 &&
          shown.map((t, i) => {
            const r = rects[i]
            const w = Math.max(0, r.w - gap)
            const h = Math.max(0, r.h - gap)
            const fits = w > 64 && h > 34
            const Tag = t.onClick ? 'button' : 'div'
            return (
              <Tag
                key={t.key}
                onClick={t.onClick}
                aria-label={`${t.label}: ${t.detail}`}
                onPointerMove={(e: React.PointerEvent) => {
                  const box = (e.currentTarget.parentElement as HTMLElement).getBoundingClientRect()
                  setHover({ t, x: e.clientX - box.left, y: e.clientY - box.top })
                }}
                onFocus={() => setHover({ t, x: r.x + w / 2, y: r.y + h / 2 })}
                onBlur={() => setHover(null)}
                className={cx(
                  'absolute overflow-hidden rounded-[4px] p-1.5 text-left text-white outline-none transition-[filter]',
                  t.onClick ? 'cursor-pointer hover:brightness-115 focus-visible:ring-2 focus-visible:ring-white' : 'hover:brightness-110',
                )}
                style={{ left: r.x, top: r.y, width: w, height: h, background: t.color }}
              >
                {fits && (
                  <>
                    <span className="block truncate text-side font-medium">{t.label}</span>
                    {h > 50 && <span className="block truncate text-tiny opacity-85">{t.detail}</span>}
                  </>
                )}
              </Tag>
            )
          })}
        {hover && (
          <div
            className="pointer-events-none absolute z-10 max-w-64 rounded-mark border border-edge bg-ground/95 px-2.5 py-1.5 text-side shadow-lg"
            style={{ left: Math.min(hover.x + 12, Math.max(0, width - 200)), top: Math.min(hover.y + 12, height - 50) }}
          >
            <div className="font-semibold text-ink">{hover.t.detail}</div>
            <div className="truncate text-faint">{hover.t.label}</div>
          </div>
        )}
      </div>
      <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-side text-faint">{legend}</div>
    </figure>
  )
}

export function LegendKey({ color, label }: { color: string; label: string }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className="inline-block h-2.5 w-2.5 rounded-mark" style={{ background: color }} />
      {label}
    </span>
  )
}

// Columns, one series: the highest says its value, the others when pointed
// at, pressed or reached with the arrow keys. A table sits under them.
export function Columns({ label, rows, format, height = 120, every = 1 }: { label: string; rows: { label: string; long: string; value: number }[]; format: (v: number) => string; height?: number; every?: number }) {
  const [on, setOn] = useState<number | null>(null)
  const max = Math.max(1, ...rows.map((r) => r.value))
  const top = rows.findIndex((r) => r.value === max)
  const said = on ?? (top < 0 ? null : top)
  return (
    <figure className="m-0">
      <div
        role="img"
        aria-label={top < 0 ? label : tr('{label}. Most: {long}, {max}', { label, long: rows[top].long, max: format(max) })}
        tabIndex={0}
        className="rounded-mark outline-none focus-visible:ring-2 focus-visible:ring-accent"
        onPointerLeave={() => setOn(null)}
        onBlur={() => setOn(null)}
        onKeyDown={(e) => {
          const by = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
          if (!by) return
          e.preventDefault()
          setOn((v) => Math.min(rows.length - 1, Math.max(0, (v ?? (by > 0 ? -1 : rows.length)) + by)))
        }}
      >
        <p className="mb-2 h-4 text-side text-faint tabular-nums">
          {said !== null && (
            <>
              <span className="font-semibold text-ink">{format(rows[said].value)}</span> {rows[said].long}
            </>
          )}
        </p>
        <div className="flex border-b" style={{ height, borderColor: COLORS.axis }}>
          {rows.map((r, i) => (
            <span key={i} className="flex min-w-0 flex-1 items-end justify-center px-px" onPointerEnter={() => setOn(i)} onPointerDown={() => setOn(i)}>
              <span className="block w-full max-w-6 rounded-t-[4px] transition-[opacity]" style={{ height: r.value ? `max(2px, ${(r.value / max) * 100}%)` : 0, background: COLORS.series, opacity: on === null || on === i ? 1 : 0.55 }} />
            </span>
          ))}
        </div>
        <div aria-hidden className="flex pt-1 text-tiny text-faint">
          {rows.map((r, i) => (
            <span key={i} className="min-w-0 flex-1 text-center whitespace-nowrap">
              {i % every === 0 && r.label}
            </span>
          ))}
        </div>
      </div>
      <details className="mt-1 text-side text-faint">
        <summary className="cursor-pointer select-none">{tr('Show as table')}</summary>
        <table className="mt-2 w-full tabular-nums">
          <tbody>
            {rows.map((r, i) => (
              <tr key={i} className="border-b border-lift">
                <td className="py-1">{r.long}</td>
                <td className="py-1 text-right text-soft">{format(r.value)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </details>
    </figure>
  )
}

// Horizontal bars, one series, value at the tip. The row label names each bar.
export function BarList({ rows }: { rows: { key: string; label: string; value: number; display: string; title?: string }[] }) {
  const max = Math.max(1, ...rows.map((r) => r.value))
  return (
    <ul className="space-y-1.5">
      {rows.map((r) => (
        <li key={r.key} className="group flex items-center gap-3 text-read" title={r.title}>
          <span className="w-20 shrink-0 truncate text-soft">{r.label}</span>
          <span className="flex h-6 flex-1 items-center">
            <span
              className="block h-3.5 rounded-r-[4px] transition-[filter] group-hover:brightness-125"
              style={{ width: `${Math.max(0.5, (r.value / max) * 100)}%`, background: COLORS.series }}
            />
          </span>
          <span className="w-16 shrink-0 text-right text-side text-soft tabular-nums">{r.display}</span>
        </li>
      ))}
    </ul>
  )
}
