import { tr } from './i18n'
// GPS tracks and places: GPX (from watches, bikes, phone apps), KML (Google
// Earth, My Maps) and GeoJSON, with the distance, climbing and time.

export type Point = { lat: number; lon: number; ele?: number; time?: number }
export type Track = { name?: string; points: Point[] }
export type Place = { lat: number; lon: number; name?: string }
export type Geo = { name?: string; tracks: Track[]; places: Place[] }

const num = (s: string | null | undefined) => (s == null || s.trim() === '' ? undefined : Number(s))
const ok = (p: Point) => Number.isFinite(p.lat) && Number.isFinite(p.lon) && Math.abs(p.lat) <= 90 && Math.abs(p.lon) <= 180
const local = (el: Element | Document, n: string) => Array.from(el.getElementsByTagNameNS('*', n))
const child = (el: Element, n: string) => Array.from(el.children).find((c) => c.localName === n)

export function parseGeo(name: string, text: string): Geo {
  if (/\.(geo)?json$/i.test(name)) return parseGeoJSON(text)
  const doc = new DOMParser().parseFromString(text, 'application/xml')
  if (doc.querySelector('parsererror')) throw new Error(tr('This file couldn’t be read.'))
  return /\.kml$/i.test(name) ? parseKML(doc) : parseGPX(doc)
}

function parseGPX(doc: Document): Geo {
  const pt = (el: Element): Point => {
    const t = child(el, 'time')?.textContent
    return { lat: Number(el.getAttribute('lat')), lon: Number(el.getAttribute('lon')), ele: num(child(el, 'ele')?.textContent), time: t ? Date.parse(t) || undefined : undefined }
  }
  const tracks: Track[] = []
  for (const trk of local(doc, 'trk')) {
    const points = local(trk, 'trkpt').map(pt).filter(ok)
    if (points.length) tracks.push({ name: child(trk, 'name')?.textContent ?? undefined, points })
  }
  for (const rte of local(doc, 'rte')) {
    const points = local(rte, 'rtept').map(pt).filter(ok)
    if (points.length) tracks.push({ name: child(rte, 'name')?.textContent ?? undefined, points })
  }
  const places = local(doc, 'wpt')
    .map((w) => ({ ...pt(w), name: child(w, 'name')?.textContent ?? undefined }))
    .filter(ok)
  const meta = local(doc, 'metadata')[0]
  return { name: (meta && child(meta, 'name')?.textContent) || tracks[0]?.name, tracks, places }
}

function parseKML(doc: Document): Geo {
  const coords = (s: string): Point[] =>
    s
      .trim()
      .split(/\s+/)
      .map((c) => {
        const [lon, lat, ele] = c.split(',').map(Number)
        return { lat, lon, ele: Number.isFinite(ele) ? ele : undefined }
      })
      .filter(ok)
  const tracks: Track[] = []
  const places: Place[] = []
  for (const pm of local(doc, 'Placemark')) {
    const name = child(pm, 'name')?.textContent ?? undefined
    for (const ls of local(pm, 'LineString')) {
      const points = coords(local(ls, 'coordinates')[0]?.textContent ?? '')
      if (points.length) tracks.push({ name, points })
    }
    // Google's tracks with times: <when> and <gx:coord> in pairs.
    for (const track of local(pm, 'Track')) {
      const whens = local(track, 'when').map((w) => Date.parse(w.textContent ?? ''))
      const points = local(track, 'coord')
        .map((c, i) => {
          const [lon, lat, ele] = (c.textContent ?? '').trim().split(/\s+/).map(Number)
          return { lat, lon, ele: Number.isFinite(ele) ? ele : undefined, time: whens[i] || undefined }
        })
        .filter(ok)
      if (points.length) tracks.push({ name, points })
    }
    for (const p of local(pm, 'Point')) {
      const [pt] = coords(local(p, 'coordinates')[0]?.textContent ?? '')
      if (pt) places.push({ lat: pt.lat, lon: pt.lon, name })
    }
  }
  const docName = local(doc, 'Document')[0]
  return { name: (docName && child(docName, 'name')?.textContent) || undefined, tracks, places }
}

function parseGeoJSON(text: string): Geo {
  const g = JSON.parse(text)
  const tracks: Track[] = []
  const places: Place[] = []
  const line = (cs: number[][], name?: string) => {
    const points = cs.map(([lon, lat, ele]) => ({ lat, lon, ele })).filter(ok)
    if (points.length) tracks.push({ name, points })
  }
  const geom = (geo: { type: string; coordinates?: unknown; geometries?: unknown[] } | null, name?: string) => {
    if (!geo) return
    const c = geo.coordinates as never
    switch (geo.type) {
      case 'Point':
        places.push({ lon: (c as number[])[0], lat: (c as number[])[1], name })
        break
      case 'MultiPoint':
        for (const [lon, lat] of c as number[][]) places.push({ lon, lat, name })
        break
      case 'LineString':
        line(c, name)
        break
      case 'MultiLineString':
      case 'Polygon':
        for (const l of c as number[][][]) line(l, name)
        break
      case 'MultiPolygon':
        for (const p of c as number[][][][]) for (const l of p) line(l, name)
        break
      case 'GeometryCollection':
        for (const x of (geo.geometries ?? []) as never[]) geom(x, name)
    }
  }
  const feature = (f: { geometry: never; properties?: Record<string, unknown> }) => geom(f.geometry, (f.properties?.name ?? f.properties?.title) as string | undefined)
  if (g.type === 'FeatureCollection') for (const f of g.features ?? []) feature(f)
  else if (g.type === 'Feature') feature(g)
  else geom(g)
  return { name: g.name, tracks, places: places.filter((p) => ok(p as Point)) }
}

// Metres between two points on the Earth.
export function distance(a: Point, b: Point): number {
  const R = 6371008.8
  const r = Math.PI / 180
  const dLat = (b.lat - a.lat) * r
  const dLon = (b.lon - a.lon) * r
  const h = Math.sin(dLat / 2) ** 2 + Math.cos(a.lat * r) * Math.cos(b.lat * r) * Math.sin(dLon / 2) ** 2
  return 2 * R * Math.asin(Math.min(1, Math.sqrt(h)))
}

export type Stats = { distance: number; gain?: number; loss?: number; minEle?: number; maxEle?: number; start?: number; end?: number; moving?: number }

export function stats(points: Point[]): Stats {
  let dist = 0
  let moving = 0
  let gain = 0
  let loss = 0
  let ref: number | undefined
  let minEle: number | undefined
  let maxEle: number | undefined
  for (let i = 0; i < points.length; i++) {
    const p = points[i]
    if (i > 0) {
      const d = distance(points[i - 1], p)
      dist += d
      const t0 = points[i - 1].time
      // Moving: faster than a slow walk (0.5 m/s) between the two points.
      if (p.time && t0 && p.time > t0 && d / ((p.time - t0) / 1000) > 0.5) moving += p.time - t0
    }
    if (p.ele !== undefined && Number.isFinite(p.ele)) {
      minEle = minEle === undefined ? p.ele : Math.min(minEle, p.ele)
      maxEle = maxEle === undefined ? p.ele : Math.max(maxEle, p.ele)
      // Climbing counts changes of 3 m or more, so GPS jitter isn't added up.
      if (ref === undefined) ref = p.ele
      else if (p.ele - ref >= 3) {
        gain += p.ele - ref
        ref = p.ele
      } else if (ref - p.ele >= 3) {
        loss += ref - p.ele
        ref = p.ele
      }
    }
  }
  const times = points.map((p) => p.time).filter((t): t is number => !!t)
  return {
    distance: dist,
    gain: minEle !== undefined ? gain : undefined,
    loss: minEle !== undefined ? loss : undefined,
    minEle,
    maxEle,
    start: times[0],
    end: times[times.length - 1],
    moving: moving || undefined,
  }
}
