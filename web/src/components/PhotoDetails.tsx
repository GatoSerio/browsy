import { useQuery } from '@tanstack/react-query'
import { Aperture, Camera, CalendarClock, ExternalLink, MapPin, Maximize } from 'lucide-react'
import type { PhotoInfo } from '../api'
import { digits, locale, tr } from '../lib/i18n'

// What a photo says about itself (EXIF), read by the server: when it was
// taken, the camera and lens, the exposure, its size, and where it was
// taken. Browsy can't draw a map itself (it fetches nothing from other
// sites), so the place links to OpenStreetMap.
export default function PhotoDetails({ url, className }: { url: string; className?: string }) {
  const q = useQuery({
    queryKey: ['photo', url],
    queryFn: async () => {
      const r = await fetch(url)
      if (!r.ok) throw new Error(String(r.status))
      return (await r.json()) as PhotoInfo
    },
    staleTime: 60_000,
  })
  const p = q.data
  if (!p) return null
  const rows: [React.ReactNode, string, React.ReactNode][] = []
  if (p.taken) rows.push([<CalendarClock />, tr('Taken'), takenText(p.taken, p.offset)])
  const camera = cameraName(p.make, p.model)
  if (camera || p.lens) rows.push([<Camera />, tr('Camera'), [camera, p.lens && <span className="block text-faint">{p.lens}</span>]])
  const shot = exposureText(p)
  if (shot) rows.push([<Aperture />, tr('Exposure'), shot])
  if (p.width && p.height) {
    const [w, h] = p.orientation && p.orientation >= 5 ? [p.height, p.width] : [p.width, p.height] // turned on its side
    const mp = (w * h) / 1e6
    rows.push([<Maximize />, tr('Size'), `${w.toLocaleString(locale)} × ${h.toLocaleString(locale)}${mp >= 0.1 ? ` · ${mp >= 10 ? Math.round(mp) : digits(mp, 1)} MP` : ''}`])
  }
  if (p.latitude !== undefined && p.longitude !== undefined) {
    const { latitude: lat, longitude: lon } = p
    rows.push([
      <MapPin />,
      tr('Place'),
      <>
        {coords(lat, lon)}
        {p.altitude !== undefined && <span className="text-faint"> · {Math.round(p.altitude)} m</span>}
        <span className="mt-0.5 flex flex-wrap gap-x-3">
          <a className="inline-flex items-center gap-1 text-accent hover:underline" target="_blank" rel="noopener noreferrer" href={`https://www.openstreetmap.org/?mlat=${lat}&mlon=${lon}#map=16/${lat}/${lon}`}>
            OpenStreetMap <ExternalLink className="h-3 w-3" />
          </a>
          <a className="inline-flex items-center gap-1 text-accent hover:underline" target="_blank" rel="noopener noreferrer" href={`https://www.google.com/maps/search/?api=1&query=${lat},${lon}`}>
            Google Maps <ExternalLink className="h-3 w-3" />
          </a>
        </span>
      </>,
    ])
  }
  const extra = [p.description && [tr('Caption'), p.description], p.artist && [tr('By'), p.artist], p.copyright && [tr('Copyright'), p.copyright], p.software && [tr('Edited with'), p.software]].filter(Boolean) as [string, string][]
  if (!rows.length && !extra.length) return null
  return (
    <div className={className}>
      <dl className="space-y-2 text-read">
        {rows.map(([icon, label, value]) => (
          <div key={label} className="flex gap-2.5">
            <dt className="mt-0.5 shrink-0 text-faint [&>svg]:h-4 [&>svg]:w-4" title={label} aria-label={label}>
              {icon}
            </dt>
            <dd className="min-w-0 break-words text-soft">{value}</dd>
          </div>
        ))}
      </dl>
      {extra.length > 0 && (
        <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-read">
          {extra.map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="text-faint">{k}</dt>
              <dd className="min-w-0 break-words text-soft">{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  )
}

// "Apple iPhone 15 Pro", but "Canon EOS R6" rather than "Canon Canon EOS R6".
function cameraName(make = '', model = '') {
  const m = make.replace(/\s+(corporation|corp\.?|co\.,? ?ltd\.?|imaging|company|optical)$/i, '').trim()
  if (!model) return m
  return model.toLowerCase().startsWith(m.toLowerCase().split(' ')[0]) ? model : `${m} ${model}`.trim()
}

function exposureText(p: PhotoInfo) {
  const parts: string[] = []
  if (p.fNumber) parts.push(`ƒ/${p.fNumber}`)
  if (p.exposure) parts.push(`${p.exposure} s`)
  if (p.iso) parts.push(`ISO ${p.iso}`)
  if (p.focalLength) parts.push(`${p.focalLength} mm${p.focal35 && Math.abs(p.focal35 - p.focalLength) > 1 ? tr(' ({focal35} mm full frame)', { focal35: p.focal35 }) : ''}`)
  if (p.bias) parts.push(`${p.bias > 0 ? '+' : ''}${p.bias} EV`)
  if (p.flash) parts.push(tr('flash'))
  return parts.join(' · ')
}

// The camera's own clock, as it was where the photo was taken (no time zone conversion).
function takenText(taken: string, offset?: string) {
  const [d, t] = taken.split('T')
  const [y, mo, da] = d.split('-').map(Number)
  const [h, mi] = t.split(':').map(Number)
  const when = new Date(y, mo - 1, da, h, mi)
  const s = when.toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' })
  return offset ? `${s} (UTC${offset})` : s
}

function coords(lat: number, lon: number) {
  const f = (v: number, pos: string, neg: string) => `${Math.abs(v).toFixed(5)}° ${v >= 0 ? pos : neg}`
  return `${f(lat, 'N', 'S')}, ${f(lon, 'E', 'W')}`
}
