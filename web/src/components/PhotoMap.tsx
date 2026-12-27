import { useEffect, useMemo, useRef, useState } from 'react'
import { ExternalLink, Maximize2, Minus, Plus } from 'lucide-react'
import { thumbUrl, type TimelinePhoto } from '../api'
import { joinPath } from '../lib/format'
import { clampZ, cluster, dayLabel, degrees, distanceLabel, fit, graticuleStep, project, scaleBar, unproject, type View } from '../lib/photos'
import { IconButton } from './ui'
import { locale, tr } from '../lib/i18n'

// Where the photos were taken, drawn without a map underneath: Browsy
// fetches nothing from map sites, so the photos sit on lines of latitude and
// longitude, with a scale. Photos close together on screen are one marker
// with their number; click it to zoom in.

const CELL = 64 // px: photos closer than this share a marker
const MARK = 46 // px: a marker's thumbnail

type Placed = { p: TimelinePhoto; x: number; y: number }

export default function PhotoMap({ disk, path, photos, total, onOpen }: { disk: string; path: string; photos: TimelinePhoto[]; total: number; onOpen: (name: string) => void }) {
  const box = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  const placed = useMemo<Placed[]>(() => photos.map((p) => ({ p, ...xy(project(p.lat!, p.lon!)) })), [photos])
  const [view, setView] = useState<View | null>(null)
  const viewRef = useRef(view)
  viewRef.current = view

  useEffect(() => {
    const el = box.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setSize({ w: e.contentRect.width, h: e.contentRect.height }))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const showAll = () => setView(fit(placed.map((t) => [t.x, t.y]), size.w, size.h))
  // The first view shows every photo.
  useEffect(() => {
    if (!view && size.w > 0) setView(fit(placed.map((t) => [t.x, t.y]), size.w, size.h))
  }, [size, placed, view])

  // Zoom by `f` keeping the world point under (sx, sy) where it is.
  const zoomAt = (f: number, sx: number, sy: number) =>
    setView((v) => {
      if (!v) return v
      const z = clampZ(v.z * f)
      const wx = v.x + (sx - size.w / 2) / v.z
      const wy = v.y + (sy - size.h / 2) / v.z
      return { x: wx - (sx - size.w / 2) / z, y: wy - (sy - size.h / 2) / z, z }
    })
  const zoomRef = useRef(zoomAt)
  zoomRef.current = zoomAt

  // Wheel: a listener of our own, so the page doesn't scroll as well.
  useEffect(() => {
    const el = box.current
    if (!el) return
    const onWheel = (e: WheelEvent) => {
      e.preventDefault()
      const r = el.getBoundingClientRect()
      zoomRef.current(Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.0025)), e.clientX - r.left, e.clientY - r.top)
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [])

  // Drag to move, two fingers to pinch.
  const pointers = useRef(new Map<number, { x: number; y: number }>())
  const moved = useRef(false)
  const onDown = (e: React.PointerEvent) => {
    if (e.button !== 0 && e.pointerType === 'mouse') return
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pointers.current.size === 1) moved.current = false
  }
  const onMove = (e: React.PointerEvent) => {
    const ps = pointers.current
    const old = ps.get(e.pointerId)
    if (!old) return
    const now = { x: e.clientX, y: e.clientY }
    if (ps.size === 1) {
      const dx = now.x - old.x
      const dy = now.y - old.y
      if (!moved.current && Math.hypot(dx, dy) < 4) return
      if (!moved.current) (e.currentTarget as Element).setPointerCapture(e.pointerId)
      moved.current = true
      ps.set(e.pointerId, now)
      setView((v) => v && { ...v, x: v.x - dx / v.z, y: v.y - dy / v.z })
    } else if (ps.size === 2) {
      const other = [...ps.entries()].find(([id]) => id !== e.pointerId)![1]
      const before = Math.hypot(old.x - other.x, old.y - other.y)
      const after = Math.hypot(now.x - other.x, now.y - other.y)
      ps.set(e.pointerId, now)
      moved.current = true
      if (before > 0) {
        const r = box.current!.getBoundingClientRect()
        zoomAt(after / before, (now.x + other.x) / 2 - r.left, (now.y + other.y) / 2 - r.top)
      }
    }
  }
  const onUp = (e: React.PointerEvent) => pointers.current.delete(e.pointerId)

  const v = view
  const { w, h } = size
  const clusters = useMemo(() => (v && w ? cluster(placed, (t) => [t.x, t.y], v, w, h, CELL) : []), [placed, v, w, h])
  const sx = (x: number) => (x - v!.x) * v!.z + w / 2
  const sy = (y: number) => (y - v!.y) * v!.z + h / 2

  const open = (c: (typeof clusters)[number]) => {
    if (moved.current) return
    if (c.items.length === 1) return onOpen(c.items[0].p.name)
    // Zoom in on the photos of the marker: to fit them, or at least twice.
    const span = Math.max(c.x1 - c.x0, (c.y1 - c.y0) * (w / h), 1e-9)
    const fitZ = (w * 0.6) / span
    const z = clampZ(Math.max(v!.z * 2, Math.min(fitZ, v!.z * 8)))
    if (z === v!.z) return onOpen(c.items[0].p.name) // all in one spot, as close as it goes
    setView({ x: (c.x0 + c.x1) / 2, y: (c.y0 + c.y1) / 2, z })
  }

  // Lines of latitude and longitude, and a scale.
  let grid: React.ReactNode = null
  let scale: { metres: number; px: number } | null = null
  let centre: [number, number] = [0, 0]
  if (v && w) {
    const step = graticuleStep(v.z, 90)
    const [latTop, lonLeft] = unproject(v.x - w / 2 / v.z, v.y - h / 2 / v.z)
    const [latBottom, lonRight] = unproject(v.x + w / 2 / v.z, v.y + h / 2 / v.z)
    centre = unproject(v.x, v.y)
    const lines: React.ReactNode[] = []
    for (let lon = Math.ceil(Math.max(-180, lonLeft) / step) * step; lon <= Math.min(180, lonRight) && lines.length < 200; lon += step) {
      const x = sx(xy(project(0, lon)).x)
      lines.push(
        <g key={`o${lon}`}>
          <line x1={x} x2={x} y1={0} y2={h} />
          <text x={x + 4} y={h - 6} className="fill-edge stroke-none text-tiny">
            {degrees(+lon.toFixed(6), 'E', 'W')}
          </text>
        </g>,
      )
    }
    for (let lat = Math.ceil(Math.max(-85, latBottom) / step) * step; lat <= Math.min(85, latTop) && lines.length < 400; lat += step) {
      const y = sy(xy(project(lat, 0)).y)
      lines.push(
        <g key={`a${lat}`}>
          <line x1={0} x2={w} y1={y} y2={y} />
          <text x={4} y={y - 4} className="fill-edge stroke-none text-tiny">
            {degrees(+lat.toFixed(6), 'N', 'S')}
          </text>
        </g>,
      )
    }
    // The edges of the world.
    const [ex0, ey0] = project(85.05, -180)
    const [ex1, ey1] = project(-85.05, 180)
    grid = (
      <g className="stroke-lift" strokeWidth={1}>
        <rect x={sx(ex0)} y={sy(ey0)} width={(ex1 - ex0) * v.z} height={(ey1 - ey0) * v.z} className="fill-none stroke-edge" />
        {lines}
      </g>
    )
    scale = scaleBar(centre[0], v.z, 120)
  }

  const zoomLevel = v ? Math.round(Math.log2(v.z / 256)) : 2
  const osm = `https://www.openstreetmap.org/#map=${Math.max(1, Math.min(19, zoomLevel))}/${centre[0].toFixed(5)}/${centre[1].toFixed(5)}`

  return (
    <div className="px-3 pb-3">
      <div
        ref={box}
        className="relative h-[calc(100dvh-13rem)] min-h-80 touch-none overflow-hidden rounded-card border border-lift bg-ground select-none md:h-[calc(100dvh-10rem)]"
        onPointerDown={onDown}
        onPointerMove={onMove}
        onPointerUp={onUp}
        onPointerCancel={onUp}
        onDoubleClick={(e) => {
          const r = e.currentTarget.getBoundingClientRect()
          zoomAt(2, e.clientX - r.left, e.clientY - r.top)
        }}
        role="application"
        aria-label={tr('Map of where the photos were taken')}
      >
        {photos.length === 0 ? (
          <p className="absolute inset-0 flex items-center justify-center p-6 text-center text-faint">
            {total ? tr('None of these photos says where it was taken.') : tr('There are no photos here.')}
          </p>
        ) : (
          v &&
          w > 0 && (
            <svg width={w} height={h} className="absolute inset-0">
              {grid}
              <defs>
                <clipPath id="mark-clip">
                  <rect x={-MARK / 2} y={-MARK / 2} width={MARK} height={MARK} rx={8} />
                </clipPath>
              </defs>
              {clusters.map((c) => {
                const first = c.items[0].p
                const n = c.items.length
                const label = n === 1 ? `${first.name}, ${dayLabel(first.taken.slice(0, 10))}` : tr('{n} photos here: zoom in', { n })
                return (
                  <g
                    key={`${first.name}`}
                    transform={`translate(${c.sx},${c.sy})`}
                    className="cursor-pointer outline-none"
                    role="button"
                    tabIndex={0}
                    aria-label={label}
                    onClick={() => open(c)}
                    onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), open(c))}
                  >
                    <title>{label}</title>
                    {n > 1 && <rect x={-MARK / 2 + 4} y={-MARK / 2 - 4} width={MARK} height={MARK} rx={8} className="fill-edge stroke-ground" strokeWidth={2} />}
                    <rect x={-MARK / 2 - 2} y={-MARK / 2 - 2} width={MARK + 4} height={MARK + 4} rx={10} className="fill-soft" />
                    <rect x={-MARK / 2} y={-MARK / 2} width={MARK} height={MARK} rx={8} className="fill-lift" />
                    <image href={thumbUrl(disk, joinPath(path, first.name))} x={-MARK / 2} y={-MARK / 2} width={MARK} height={MARK} preserveAspectRatio="xMidYMid slice" clipPath="url(#mark-clip)" />
                    {n > 1 && (
                      <g transform={`translate(${MARK / 2},${-MARK / 2})`}>
                        <rect x={-14} y={-10} width={Math.max(24, 10 + 7 * String(n).length)} height={20} rx={10} className="fill-main" />
                        <text x={-14 + Math.max(24, 10 + 7 * String(n).length) / 2} y={4} textAnchor="middle" className="fill-white text-tiny font-semibold">
                          {n > 9999 ? '9999+' : n}
                        </text>
                      </g>
                    )}
                  </g>
                )
              })}
              {scale && (
                <g transform={`translate(12,${h - 28})`} className="text-tiny">
                  <line x1={0} x2={scale.px} y1={0} y2={0} className="stroke-faint" strokeWidth={3} />
                  <text x={0} y={-6} className="fill-faint">
                    {distanceLabel(scale.metres)}
                  </text>
                </g>
              )}
            </svg>
          )
        )}
        <div className="absolute top-2 right-2 flex flex-col gap-1 rounded-control bg-raised/90 p-1 shadow">
          <IconButton label={tr('Zoom in')} onClick={() => zoomAt(2, w / 2, h / 2)} className="h-9 w-9">
            <Plus className="h-5 w-5" />
          </IconButton>
          <IconButton label={tr('Zoom out')} onClick={() => zoomAt(0.5, w / 2, h / 2)} className="h-9 w-9">
            <Minus className="h-5 w-5" />
          </IconButton>
          <IconButton label={tr('Show all the photos')} onClick={showAll} className="h-9 w-9">
            <Maximize2 className="h-4 w-4" />
          </IconButton>
        </div>
      </div>
      <p className="mt-2 flex flex-wrap gap-x-4 text-side text-faint">
        <span>
          {tr('{n} of {total} photos say where they were taken. Browsy draws no map underneath (it fetches nothing from other sites).', { n: photos.length.toLocaleString(locale), total: total.toLocaleString(locale) })}
        </span>
        {photos.length > 0 && (
          <a href={osm} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-accent hover:underline">
            {tr('Open this area in OpenStreetMap')} <ExternalLink className="h-3 w-3" />
          </a>
        )}
      </p>
    </div>
  )
}

const xy = ([x, y]: [number, number]) => ({ x, y })
