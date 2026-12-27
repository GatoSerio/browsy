import { locale } from './i18n'

// Pure helpers for the photo timeline and map.

// ---- Dates ----

// "2024-05-01T12:30:05" read as that local time.
export function localDate(s: string): Date {
  const [d, t = '00:00:00'] = s.split('T')
  const [y, m, day] = d.split('-').map(Number)
  const [h, mi, sec] = t.split(':').map(Number)
  return new Date(y, (m || 1) - 1, day || 1, h || 0, mi || 0, sec || 0)
}

const thisYear = new Date().getFullYear()

// "Thursday 2 May" this year, "Thursday 2 May 2023" before.
export function dayLabel(date: string): string {
  const d = localDate(date)
  return d.toLocaleDateString(locale, { weekday: 'long', day: 'numeric', month: 'long', year: d.getFullYear() === thisYear ? undefined : 'numeric' })
}

// An event's dates: "2 May 2024", or "1–4 May 2024".
export function spanLabel(from: string, to: string): string {
  const a = localDate(from)
  const b = localDate(to)
  const f = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'long', year: 'numeric' })
  if (a.toDateString() === b.toDateString()) return f.format(a)
  try {
    return f.formatRange(a, b)
  } catch {
    return `${f.format(a)} – ${f.format(b)}`
  }
}

export const timeLabel = (s: string) => localDate(s).toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' })

// ---- The map: Web Mercator, as map sites use, in world units 0…1 ----

const MAX_LAT = 85.05112878

export function project(lat: number, lon: number): [number, number] {
  const la = (Math.max(-MAX_LAT, Math.min(MAX_LAT, lat)) * Math.PI) / 180
  return [(lon + 180) / 360, (1 - Math.log(Math.tan(la) + 1 / Math.cos(la)) / Math.PI) / 2]
}

export function unproject(x: number, y: number): [number, number] {
  const lon = x * 360 - 180
  const lat = (Math.atan(Math.sinh(Math.PI * (1 - 2 * y))) * 180) / Math.PI
  return [lat, lon]
}

// The view: the world point at the middle of the map, and the world's
// width in pixels (256 at the most zoomed out, ×2 per zoom level).
export type View = { x: number; y: number; z: number }
export const MIN_Z = 128
export const MAX_Z = 256 * 2 ** 20

export const clampZ = (z: number) => Math.max(MIN_Z, Math.min(MAX_Z, z))

// The view that shows every point in a w×h map, with a margin.
export function fit(points: [number, number][], w: number, h: number): View {
  if (!points.length) return { x: 0.5, y: 0.5, z: Math.max(MIN_Z, Math.min(w, h)) }
  let [x0, y0, x1, y1] = [1, 1, 0, 0]
  for (const [x, y] of points) {
    x0 = Math.min(x0, x)
    x1 = Math.max(x1, x)
    y0 = Math.min(y0, y)
    y1 = Math.max(y1, y)
  }
  const span = Math.max(x1 - x0, (y1 - y0) * (w / Math.max(h, 1)), 1e-6)
  // A lone place (or a few close together) is shown at street level, not closer.
  const z = clampZ(Math.min((w * 0.8) / span, 256 * 2 ** 16))
  return { x: (x0 + x1) / 2, y: (y0 + y1) / 2, z }
}

export type Cluster<T> = { sx: number; sy: number; items: T[]; x0: number; y0: number; x1: number; y1: number }

// Grid clustering on the screen: points within the same cell of `cell`
// pixels are one marker, drawn where they are on average.
export function cluster<T>(items: T[], at: (t: T) => [number, number], view: View, w: number, h: number, cell: number): Cluster<T>[] {
  const cells = new Map<string, Cluster<T> & { n: number; ax: number; ay: number }>()
  // Cells are fixed to the world, not the screen, so markers don't jump while panning.
  for (const it of items) {
    const [x, y] = at(it)
    const px = x * view.z
    const py = y * view.z
    const sx = (x - view.x) * view.z + w / 2
    const sy = (y - view.y) * view.z + h / 2
    if (sx < -cell || sy < -cell || sx > w + cell || sy > h + cell) continue
    const key = `${Math.floor(px / cell)},${Math.floor(py / cell)}`
    let c = cells.get(key)
    if (!c) {
      c = { sx: 0, sy: 0, items: [], n: 0, ax: 0, ay: 0, x0: x, y0: y, x1: x, y1: y }
      cells.set(key, c)
    }
    c.items.push(it)
    c.n++
    c.ax += sx
    c.ay += sy
    c.x0 = Math.min(c.x0, x)
    c.x1 = Math.max(c.x1, x)
    c.y0 = Math.min(c.y0, y)
    c.y1 = Math.max(c.y1, y)
  }
  // Markers of neighbouring cells can still overlap: the smaller joins the bigger.
  const out: Cluster<T>[] = []
  for (const c of [...cells.values()].sort((a, b) => b.n - a.n)) {
    const sx = c.ax / c.n
    const sy = c.ay / c.n
    const near = out.find((o) => Math.abs(o.sx - sx) < cell * 0.85 && Math.abs(o.sy - sy) < cell * 0.85)
    if (!near) {
      out.push({ sx, sy, items: c.items, x0: c.x0, y0: c.y0, x1: c.x1, y1: c.y1 })
      continue
    }
    const n = near.items.length
    near.sx = (near.sx * n + sx * c.n) / (n + c.n)
    near.sy = (near.sy * n + sy * c.n) / (n + c.n)
    near.items = near.items.concat(c.items)
    near.x0 = Math.min(near.x0, c.x0)
    near.x1 = Math.max(near.x1, c.x1)
    near.y0 = Math.min(near.y0, c.y0)
    near.y1 = Math.max(near.y1, c.y1)
  }
  return out
}

// A round step for the lines of latitude and longitude: at least `minPx` apart.
export function graticuleStep(z: number, minPx: number): number {
  const steps = [90, 45, 30, 15, 10, 5, 2, 1, 0.5, 0.25, 0.1, 0.05, 0.02, 0.01, 0.005, 0.002, 0.001, 0.0005, 0.0002, 0.0001]
  let best = steps[0]
  for (const s of steps) if ((s / 360) * z >= minPx) best = s
  return best
}

// A scale bar of a round length no longer than maxPx, at latitude lat.
export function scaleBar(lat: number, z: number, maxPx: number): { metres: number; px: number } {
  const perPx = (40075016.686 * Math.cos((lat * Math.PI) / 180)) / z
  const nice = [1, 2, 5].flatMap((m) => [1, 10, 100, 1000, 10000, 100000, 1000000].map((p) => m * p)).sort((a, b) => a - b)
  const metres = nice.filter((m) => m / perPx <= maxPx).pop() ?? 1
  return { metres, px: metres / perPx }
}

export const distanceLabel = (m: number) => (m >= 1000 ? `${m / 1000} km` : `${m} m`)

export function degrees(v: number, pos: string, neg: string): string {
  const a = Math.abs(v)
  const s = a >= 1 || a === 0 ? String(+a.toFixed(2)) : String(+a.toFixed(4))
  return `${s}°${v === 0 ? '' : v > 0 ? pos : neg}`
}
