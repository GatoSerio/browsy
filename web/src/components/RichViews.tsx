import { fold } from '../lib/fold'
import { lazy, Suspense, useMemo, useState } from 'react'
import { Cake, ChevronDown, ChevronRight, ExternalLink, Globe, Mail, MapPin, Phone, Repeat, Search } from 'lucide-react'
import { parseVCards, type Contact } from '../lib/vcard'
import { parseICS, type CalEvent } from '../lib/ical'
import { parseGeo, stats, type Geo, type Point } from '../lib/track'
import { parsePatch, type FilePatch } from '../lib/unifiedDiff'
import { cleanHtml } from '../lib/sanitize'
import { cx } from './ui'

const Markdown = lazy(() => import('./Markdown'))
const StaticCode = lazy(() => import('./CodeEditor').then((m) => ({ default: m.StaticCode })))


function SearchBox({ value, onChange, placeholder }: { value: string; onChange: (v: string) => void; placeholder: string }) {
  return (
    <label className="flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-sm">
      <Search className="h-4 w-4 text-slate-500" />
      <input value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} aria-label={placeholder} className="min-w-0 flex-1 bg-transparent outline-none" />
    </label>
  )
}

function Problem({ children }: { children: React.ReactNode }) {
  return <p className="p-6 text-center text-slate-400">{children}</p>
}

function useParsed<T>(fn: () => T, deps: unknown[]): { value?: T; error?: string } {
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return useMemo(() => {
    try {
      return { value: fn() }
    } catch (e) {
      return { error: e instanceof Error ? e.message : String(e) }
    }
  }, deps)
}

// ---- Contacts ----

export function ContactsView({ text }: { text: string }) {
  const contacts = useMemo(() => parseVCards(text).sort((a, b) => a.name.localeCompare(b.name)), [text])
  const [q, setQ] = useState('')
  const shown = useMemo(() => {
    const f = fold(q.trim())
    if (!f) return contacts
    return contacts.filter((c) => fold([c.name, c.org, c.nickname, ...c.emails.map((e) => e.value), ...c.phones.map((p) => p.value)].join(' ')).includes(f) || c.phones.some((p) => p.value.replace(/\D/g, '').includes(q.replace(/\D/g, '') || '\u0000')))
  }, [contacts, q])
  if (!contacts.length) return <Problem>There are no contacts in this file.</Problem>
  return (
    <div className="h-full w-full overflow-y-auto bg-slate-950 p-4">
      <div className="mx-auto max-w-3xl space-y-3">
        <div className="flex items-center gap-3">
          <div className="flex-1">
            <SearchBox value={q} onChange={setQ} placeholder="Search contacts" />
          </div>
          <span className="text-xs text-slate-400">{shown.length === contacts.length ? `${contacts.length} contacts` : `${shown.length} of ${contacts.length}`}</span>
        </div>
        <ul className="space-y-2">
          {shown.slice(0, 1000).map((c, i) => (
            <ContactCard key={i} c={c} />
          ))}
        </ul>
      </div>
    </div>
  )
}

function ContactCard({ c }: { c: Contact }) {
  const [open, setOpen] = useState(false)
  const initials = c.name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((w) => w[0].toUpperCase())
    .join('')
  const row = (icon: React.ReactNode, body: React.ReactNode, label?: string, key?: React.Key) => (
    <li key={key} className="flex items-start gap-2">
      <span className="mt-0.5 text-slate-500 [&>svg]:h-4 [&>svg]:w-4">{icon}</span>
      <span className="min-w-0 flex-1 break-words">{body}</span>
      {label && <span className="text-xs text-slate-500">{label}</span>}
    </li>
  )
  return (
    <li className="rounded-xl border border-slate-800 bg-slate-900/60">
      <button onClick={() => setOpen((o) => !o)} aria-expanded={open} className="flex w-full items-center gap-3 p-3 text-left">
        {c.photo ? <img src={c.photo} alt="" className="h-10 w-10 shrink-0 rounded-full object-cover" /> : <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-sky-900 text-sm font-medium text-sky-200">{initials || '?'}</span>}
        <span className="min-w-0 flex-1">
          <span className="block truncate font-medium text-slate-50">{c.name}</span>
          <span className="block truncate text-xs text-slate-400">{[c.title, c.org].filter(Boolean).join(' · ') || c.phones[0]?.value || c.emails[0]?.value}</span>
        </span>
        {open ? <ChevronDown className="h-4 w-4 text-slate-500" /> : <ChevronRight className="h-4 w-4 text-slate-500" />}
      </button>
      {open && (
        <ul className="space-y-1.5 border-t border-slate-800 p-3 text-sm text-slate-200">
          {c.phones.map((p, i) =>
            row(
              <Phone />,
              <a href={`tel:${p.value.replace(/[^\d+]/g, '')}`} className="text-sky-400 hover:underline">
                {p.value}
              </a>,
              p.type,
              'p' + i,
            ),
          )}
          {c.emails.map((e, i) =>
            row(
              <Mail />,
              <a href={`mailto:${e.value}`} className="text-sky-400 hover:underline">
                {e.value}
              </a>,
              e.type,
              'e' + i,
            ),
          )}
          {c.addresses.map((a, i) =>
            row(
              <MapPin />,
              <>
                <span className="whitespace-pre-line">{a.value}</span>{' '}
                <a href={`https://www.openstreetmap.org/search?query=${encodeURIComponent(a.value.replace(/\n/g, ', '))}`} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-0.5 text-xs text-sky-400 hover:underline">
                  Map <ExternalLink className="h-3 w-3" />
                </a>
              </>,
              a.type,
              'a' + i,
            ),
          )}
          {c.urls.map((u, i) =>
            row(
              <Globe />,
              <a href={/^https?:/i.test(u) ? u : `https://${u}`} target="_blank" rel="noopener noreferrer" className="text-sky-400 hover:underline">
                {u}
              </a>,
              undefined,
              'u' + i,
            ),
          )}
          {c.birthday && row(<Cake />, birthday(c.birthday), undefined, 'b')}
          {c.nickname && <li className="text-slate-400">Also known as {c.nickname}</li>}
          {c.note && <li className="whitespace-pre-line text-slate-400">{c.note}</li>}
        </ul>
      )}
    </li>
  )
}

function birthday(s: string) {
  const m = s.match(/^(\d{4}|--)-?(\d{2})-?(\d{2})$/)
  if (!m) return s
  const d = new Date(m[1] === '--' ? 2000 : +m[1], +m[2] - 1, +m[3])
  return d.toLocaleDateString(undefined, m[1] === '--' ? { day: 'numeric', month: 'long' } : { dateStyle: 'long' })
}

// ---- Calendars ----

export function CalendarView({ text }: { text: string }) {
  const parsed = useParsed(() => parseICS(text), [text])
  const [all, setAll] = useState(false)
  const [q, setQ] = useState('')
  const today = useMemo(() => {
    const d = new Date()
    d.setHours(0, 0, 0, 0)
    return d
  }, [])
  const events = parsed.value?.events ?? []
  const shown = useMemo(() => {
    const f = fold(q.trim())
    return events.filter((e) => (all || (e.end ?? e.start) >= today) && (!f || fold([e.summary, e.location, e.description].join(' ')).includes(f)))
  }, [events, all, q, today])
  if (parsed.error) return <Problem>This calendar couldn’t be read.</Problem>
  if (!events.length) return <Problem>There are no events in this calendar.</Problem>
  const upcoming = events.filter((e) => (e.end ?? e.start) >= today).length
  // Grouped by month, then by day.
  const months: { label: string; days: { date: Date; events: CalEvent[] }[] }[] = []
  for (const e of shown.slice(0, 2000)) {
    const label = e.start.toLocaleDateString(undefined, { month: 'long', year: 'numeric' })
    let m = months[months.length - 1]
    if (!m || m.label !== label) months.push((m = { label, days: [] }))
    const d = m.days[m.days.length - 1]
    if (d && d.date.toDateString() === e.start.toDateString()) d.events.push(e)
    else m.days.push({ date: e.start, events: [e] })
  }
  return (
    <div className="h-full w-full overflow-y-auto bg-slate-950 p-4">
      <div className="mx-auto max-w-3xl space-y-4">
        {parsed.value?.name && <h2 className="text-lg font-semibold text-slate-50">{parsed.value.name}</h2>}
        <div className="flex flex-wrap items-center gap-3">
          <div className="min-w-48 flex-1">
            <SearchBox value={q} onChange={setQ} placeholder="Search events" />
          </div>
          <div className="flex rounded-md border border-slate-700 p-0.5 text-xs" role="tablist">
            {[false, true].map((v) => (
              <button key={String(v)} role="tab" aria-selected={all === v} onClick={() => setAll(v)} className={cx('rounded px-2 py-1', all === v ? 'bg-slate-700 text-slate-50' : 'text-slate-400')}>
                {v ? `All (${events.length})` : `Coming up (${upcoming})`}
              </button>
            ))}
          </div>
        </div>
        {!shown.length && <Problem>{upcoming === 0 && !all ? 'Nothing coming up: every event in this calendar is in the past.' : 'No events match.'}</Problem>}
        {months.map((m) => (
          <section key={m.label}>
            <h3 className="sticky -top-4 z-10 bg-slate-950/95 py-1 text-sm font-semibold text-slate-300 capitalize">{m.label}</h3>
            <ol className="space-y-2">
              {m.days.map((d) => (
                <li key={d.date.toDateString()} className="flex gap-3">
                  <div className={cx('w-12 shrink-0 pt-1 text-center', d.date.toDateString() === today.toDateString() && 'text-sky-400')}>
                    <div className="text-xl leading-none font-semibold">{d.date.getDate()}</div>
                    <div className="text-xs text-slate-500">{d.date.toLocaleDateString(undefined, { weekday: 'short' })}</div>
                  </div>
                  <ul className="min-w-0 flex-1 space-y-1.5">
                    {d.events.map((e, i) => (
                      <EventRow key={i} e={e} />
                    ))}
                  </ul>
                </li>
              ))}
            </ol>
          </section>
        ))}
      </div>
    </div>
  )
}

function EventRow({ e }: { e: CalEvent }) {
  const [open, setOpen] = useState(false)
  const time = (d: Date) => d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
  let when = 'All day'
  if (e.allDay && e.end && e.end.getTime() - e.start.getTime() > 86400000 * 1.5) when = `Until ${new Date(e.end.getTime() - 86400000).toLocaleDateString(undefined, { day: 'numeric', month: 'short' })}`
  else if (!e.allDay) when = e.end ? `${time(e.start)}–${e.end.toDateString() === e.start.toDateString() ? time(e.end) : e.end.toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })}` : time(e.start)
  const more = e.description || e.url
  return (
    <li className={cx('rounded-lg border-l-4 bg-slate-900/70 px-3 py-2 text-sm', e.cancelled ? 'border-slate-600 opacity-60' : 'border-sky-500')}>
      <button className="w-full text-left" onClick={() => more && setOpen((o) => !o)} aria-expanded={more ? open : undefined}>
        <span className={cx('font-medium text-slate-50', e.cancelled && 'line-through')}>{e.summary}</span>
        <span className="mt-0.5 flex flex-wrap gap-x-3 text-xs text-slate-400">
          <span>{when}</span>
          {e.location && (
            <span className="flex items-center gap-1">
              <MapPin className="h-3 w-3" />
              {e.location}
            </span>
          )}
          {e.repeat && (
            <span className="flex items-center gap-1">
              <Repeat className="h-3 w-3" />
              {e.repeat}
            </span>
          )}
        </span>
      </button>
      {open && (
        <div className="mt-2 space-y-1 border-t border-slate-800 pt-2 text-slate-300">
          {e.description && <p className="whitespace-pre-line">{e.description}</p>}
          {e.url && (
            <a href={e.url} target="_blank" rel="noopener noreferrer" className="text-sky-400 hover:underline">
              {e.url}
            </a>
          )}
        </div>
      )}
    </li>
  )
}

// ---- GPS tracks ----

const km = (m: number) => (m >= 1000 ? `${(m / 1000).toLocaleString(undefined, { maximumFractionDigits: m >= 100000 ? 0 : 1 })} km` : `${Math.round(m)} m`)
const hours = (ms: number) => {
  const m = Math.round(ms / 60000)
  return m >= 60 ? `${Math.floor(m / 60)} h ${String(m % 60).padStart(2, '0')} min` : `${m} min`
}

export function TrackView({ text, name }: { text: string; name: string }) {
  const parsed = useParsed(() => parseGeo(name, text), [text, name])
  if (parsed.error) return <Problem>This file couldn’t be read as a track.</Problem>
  const geo = parsed.value!
  if (!geo.tracks.length && !geo.places.length) return <Problem>There are no tracks or places in this file.</Problem>
  return <TrackBody geo={geo} />
}

function TrackBody({ geo }: { geo: Geo }) {
  const points = useMemo(() => geo.tracks.flatMap((t) => t.points), [geo])
  const s = useMemo(() => {
    const per = geo.tracks.map((t) => stats(t.points))
    const sum = (k: 'distance' | 'gain' | 'loss' | 'moving') => (per.some((p) => p[k] !== undefined) ? per.reduce((a, p) => a + (p[k] ?? 0), 0) : undefined)
    const eles = per.flatMap((p) => [p.minEle, p.maxEle]).filter((x): x is number => x !== undefined)
    const starts = per.map((p) => p.start).filter((x): x is number => !!x)
    const ends = per.map((p) => p.end).filter((x): x is number => !!x)
    return { distance: sum('distance') ?? 0, gain: sum('gain'), loss: sum('loss'), moving: sum('moving'), minEle: eles.length ? Math.min(...eles) : undefined, maxEle: eles.length ? Math.max(...eles) : undefined, start: starts.length ? Math.min(...starts) : undefined, end: ends.length ? Math.max(...ends) : undefined }
  }, [geo])
  const [hover, setHover] = useState<number | null>(null)
  const all: Point[] = [...points, ...geo.places]
  const lat = all.map((p) => p.lat)
  const lon = all.map((p) => p.lon)
  const [minLat, maxLat, minLon, maxLon] = [Math.min(...lat), Math.max(...lat), Math.min(...lon), Math.max(...lon)]
  const center = { lat: (minLat + maxLat) / 2, lon: (minLon + maxLon) / 2 }
  const duration = s.start && s.end ? s.end - s.start : undefined
  const facts: [string, string][] = []
  if (points.length > 1) facts.push(['Distance', km(s.distance)])
  if (duration) facts.push(['Time', hours(duration)])
  if (s.moving && duration && s.moving < duration * 0.95) facts.push(['Moving', hours(s.moving)])
  if (duration && s.distance) facts.push(['Speed', `${((s.distance / ((s.moving ?? duration) / 1000)) * 3.6).toFixed(1)} km/h`])
  if (s.gain !== undefined) facts.push(['Climb', `↑${Math.round(s.gain)} ↓${Math.round(s.loss ?? 0)} m`])
  if (s.minEle !== undefined) facts.push(['Height', `${Math.round(s.minEle)}–${Math.round(s.maxEle!)} m`])
  const zoom = Math.max(1, Math.min(17, Math.floor(Math.log2(360 / Math.max(maxLon - minLon, (maxLat - minLat) * 1.5, 0.002)))))
  // The hovered point of the height profile, shown on the map too.
  const at = hover !== null ? points[hover] : null
  return (
    <div className="h-full w-full overflow-y-auto bg-slate-950 p-4">
      <div className="mx-auto max-w-4xl space-y-4">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h2 className="text-lg font-semibold text-slate-50">{geo.name || geo.tracks[0]?.name || 'Track'}</h2>
          {s.start && <span className="text-sm text-slate-400">{new Date(s.start).toLocaleString(undefined, { dateStyle: 'full', timeStyle: 'short' })}</span>}
        </div>
        {facts.length > 0 && (
          <dl className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
            {facts.map(([k, v]) => (
              <div key={k} className="rounded-lg bg-slate-900 px-3 py-2">
                <dt className="text-xs text-slate-500">{k}</dt>
                <dd className="font-medium text-slate-50">{v}</dd>
              </div>
            ))}
          </dl>
        )}
        <TrackMap geo={geo} box={[minLat, maxLat, minLon, maxLon]} at={at} />
        <p className="flex flex-wrap gap-x-4 text-xs text-slate-500">
          <span>Browsy draws no map underneath (it fetches nothing from other sites).</span>
          <a href={`https://www.openstreetmap.org/?mlat=${center.lat.toFixed(5)}&mlon=${center.lon.toFixed(5)}#map=${zoom}/${center.lat.toFixed(5)}/${center.lon.toFixed(5)}`} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-sky-400 hover:underline">
            Open the area in OpenStreetMap <ExternalLink className="h-3 w-3" />
          </a>
        </p>
        {points.some((p) => p.ele !== undefined) && <Profile points={points} onHover={setHover} hover={hover} />}
        {geo.places.length > 0 && (
          <section>
            <h3 className="mb-1 text-sm font-medium text-slate-400">Places</h3>
            <ul className="grid gap-1 text-sm sm:grid-cols-2">
              {geo.places.slice(0, 500).map((p, i) => (
                <li key={i} className="flex items-center gap-2 rounded-md bg-slate-900 px-3 py-1.5">
                  <MapPin className="h-4 w-4 shrink-0 text-amber-400" />
                  <span className="min-w-0 flex-1 truncate text-slate-200">{p.name || `${p.lat.toFixed(5)}, ${p.lon.toFixed(5)}`}</span>
                  <a href={`https://www.openstreetmap.org/?mlat=${p.lat}&mlon=${p.lon}#map=16/${p.lat}/${p.lon}`} target="_blank" rel="noopener noreferrer" className="text-xs text-sky-400 hover:underline">
                    Map
                  </a>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
    </div>
  )
}

const COLORS = ['#38bdf8', '#f472b6', '#a3e635', '#fbbf24', '#c084fc']

function TrackMap({ geo, box, at }: { geo: Geo; box: [number, number, number, number]; at: Point | null }) {
  const [minLat, maxLat, minLon, maxLon] = box
  // A flat projection, the longitude squeezed by the latitude: true to
  // shape for the areas a track covers.
  const k = Math.cos((((minLat + maxLat) / 2) * Math.PI) / 180)
  const w0 = Math.max((maxLon - minLon) * k, 1e-5)
  const h0 = Math.max(maxLat - minLat, 1e-5)
  const W = 1000
  const H = Math.max(260, Math.min(620, (W * h0) / w0))
  const pad = 30
  const top = geo.places.length ? 64 : pad // room for the pins and their names
  const scale = Math.min((W - 2 * pad) / w0, (H - pad - top) / h0)
  const x = (lon: number) => W / 2 + (lon - (minLon + maxLon) / 2) * k * scale
  const y = (lat: number) => (H + top - pad) / 2 - (lat - (minLat + maxLat) / 2) * scale
  // A scale bar of a round length.
  const metresPerUnit = 111320 / scale // metres per SVG unit (one degree of latitude is ~111 km)
  const nice = [1, 2, 5].flatMap((m) => [1, 10, 100, 1000, 10000, 100000].map((p) => m * p)).sort((a, b) => a - b)
  const bar = nice.filter((m) => m / metresPerUnit <= 160).pop() ?? 1
  return (
    <svg viewBox={`0 0 ${W} ${H}`} className="w-full rounded-xl border border-slate-800 bg-slate-950" role="img" aria-label="The track drawn from above">
      <defs>
        <pattern id="grid" width="50" height="50" patternUnits="userSpaceOnUse">
          <path d="M 50 0 L 0 0 0 50" fill="none" stroke="var(--color-slate-800)" strokeWidth="1" />
        </pattern>
      </defs>
      <rect width={W} height={H} fill="url(#grid)" />
      {geo.tracks.map((t, i) => {
        const d = t.points.map((p, j) => `${j ? 'L' : 'M'}${x(p.lon).toFixed(1)},${y(p.lat).toFixed(1)}`).join('')
        const first = t.points[0]
        const last = t.points[t.points.length - 1]
        return (
          <g key={i}>
            <path d={d} fill="none" stroke={COLORS[i % COLORS.length]} strokeWidth="3" strokeLinejoin="round" strokeLinecap="round" />
            <circle cx={x(first.lon)} cy={y(first.lat)} r="7" fill="#22c55e" stroke="var(--color-slate-950)" strokeWidth="2">
              <title>Start</title>
            </circle>
            <circle cx={x(last.lon)} cy={y(last.lat)} r="7" fill="#ef4444" stroke="var(--color-slate-950)" strokeWidth="2">
              <title>End</title>
            </circle>
          </g>
        )
      })}
      {geo.places.map((p, i) => (
        <g key={i} transform={`translate(${x(p.lon)},${y(p.lat)})`}>
          <path d="M0,0 C-6,-10 -9,-14 -9,-18 A9,9 0 1 1 9,-18 C9,-14 6,-10 0,0 Z" fill="#fbbf24" stroke="var(--color-slate-950)" strokeWidth="1.5" />
          {p.name && (
            <text y="-30" textAnchor="middle" fontSize="14" fill="var(--color-slate-200)" stroke="var(--color-slate-950)" strokeWidth="3" paintOrder="stroke">
              {p.name}
            </text>
          )}
        </g>
      ))}
      {at && <circle cx={x(at.lon)} cy={y(at.lat)} r="8" fill="none" stroke="#fff" strokeWidth="3" />}
      <g transform={`translate(${pad},${H - pad})`}>
        <line x1="0" x2={bar / metresPerUnit} y1="0" y2="0" stroke="var(--color-slate-400)" strokeWidth="3" />
        <text x="0" y="-8" fontSize="14" fill="var(--color-slate-400)">
          {km(bar)}
        </text>
      </g>
      <text x={W - pad} y={pad + 4} textAnchor="end" fontSize="16" fill="var(--color-slate-500)">
        N ↑
      </text>
    </svg>
  )
}

function Profile({ points, hover, onHover }: { points: Point[]; hover: number | null; onHover: (i: number | null) => void }) {
  const data = useMemo(() => {
    let d = 0
    const out: { d: number; e: number; i: number }[] = []
    for (let i = 0; i < points.length; i++) {
      if (i) {
        const a = points[i - 1]
        const b = points[i]
        const r = Math.PI / 180
        const h = Math.sin(((b.lat - a.lat) * r) / 2) ** 2 + Math.cos(a.lat * r) * Math.cos(b.lat * r) * Math.sin(((b.lon - a.lon) * r) / 2) ** 2
        d += 2 * 6371008.8 * Math.asin(Math.min(1, Math.sqrt(h)))
      }
      if (points[i].ele !== undefined) out.push({ d, e: points[i].ele!, i })
    }
    return out
  }, [points])
  if (data.length < 2) return null
  const W = 1000
  const H = 180
  const top = Math.max(...data.map((p) => p.e))
  const bottom = Math.min(...data.map((p) => p.e))
  const span = Math.max(top - bottom, 10)
  const total = data[data.length - 1].d || 1
  const x = (d: number) => (d / total) * W
  const y = (e: number) => H - 20 - ((e - bottom) / span) * (H - 40)
  const line = data.map((p, j) => `${j ? 'L' : 'M'}${x(p.d).toFixed(1)},${y(p.e).toFixed(1)}`).join('')
  const cur = hover !== null ? data.find((p) => p.i >= hover) : undefined
  return (
    <figure>
      <figcaption className="mb-1 text-sm font-medium text-slate-400">
        Height
        {cur && (
          <span className="ml-2 font-normal text-slate-300">
            {Math.round(cur.e)} m at {km(cur.d)}
          </span>
        )}
      </figcaption>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        className="w-full rounded-xl border border-slate-800 bg-slate-900"
        onMouseLeave={() => onHover(null)}
        onMouseMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect()
          const d = ((e.clientX - r.left) / r.width) * total
          let best = data[0]
          for (const p of data) if (Math.abs(p.d - d) < Math.abs(best.d - d)) best = p
          onHover(best.i)
        }}
      >
        <path d={`${line}L${W},${H}L0,${H}Z`} fill="#0ea5e9" fillOpacity="0.2" />
        <path d={line} fill="none" stroke="#38bdf8" strokeWidth="2" />
        <text x="6" y="16" fontSize="13" fill="var(--color-slate-400)">
          {Math.round(top)} m
        </text>
        <text x="6" y={H - 6} fontSize="13" fill="var(--color-slate-400)">
          {Math.round(bottom)} m
        </text>
        <text x={W - 6} y={H - 6} fontSize="13" fill="var(--color-slate-400)" textAnchor="end">
          {km(total)}
        </text>
        {cur && <line x1={x(cur.d)} x2={x(cur.d)} y1="0" y2={H} stroke="#fff" strokeOpacity="0.6" />}
      </svg>
    </figure>
  )
}

// ---- Diffs and patches ----

export function DiffView({ text }: { text: string }) {
  const patch = useMemo(() => parsePatch(text), [text])
  const [closed, setClosed] = useState<Set<number>>(new Set())
  if (!patch.files.length) return <Problem>No changes found in this file.</Problem>
  const added = patch.files.reduce((a, f) => a + f.added, 0)
  const removed = patch.files.reduce((a, f) => a + f.removed, 0)
  const toggle = (i: number) =>
    setClosed((s) => {
      const n = new Set(s)
      if (n.has(i)) n.delete(i)
      else n.add(i)
      return n
    })
  return (
    <div className="h-full w-full overflow-y-auto bg-slate-950 p-4">
      <div className="mx-auto max-w-6xl space-y-3">
        {patch.preamble.length > 0 && <pre className="rounded-lg bg-slate-900 p-3 text-xs whitespace-pre-wrap text-slate-400">{patch.preamble.join('\n').trim()}</pre>}
        <p className="text-sm text-slate-300">
          {patch.files.length} {patch.files.length === 1 ? 'file' : 'files'} changed · <span className="text-green-400">+{added}</span> <span className="text-red-400">−{removed}</span>
        </p>
        {patch.files.map((f, i) => (
          <FileDiff key={i} f={f} open={!closed.has(i)} onToggle={() => toggle(i)} />
        ))}
      </div>
    </div>
  )
}

function FileDiff({ f, open, onToggle }: { f: FilePatch; open: boolean; onToggle: () => void }) {
  const name = f.status === 'renamed' ? `${f.from} → ${f.to}` : f.to || f.from
  const badge = { added: ['New', 'bg-green-900 text-green-300'], deleted: ['Deleted', 'bg-red-900 text-red-300'], renamed: ['Renamed', 'bg-amber-900 text-amber-300'], binary: ['Binary', 'bg-slate-700 text-slate-300'], changed: null }[f.status]
  const total = f.added + f.removed
  return (
    <section className="overflow-hidden rounded-xl border border-slate-800">
      <button onClick={onToggle} aria-expanded={open} className="flex w-full items-center gap-2 bg-slate-900 px-3 py-2 text-left text-sm">
        {open ? <ChevronDown className="h-4 w-4 shrink-0 text-slate-500" /> : <ChevronRight className="h-4 w-4 shrink-0 text-slate-500" />}
        <span className="min-w-0 flex-1 truncate font-mono text-slate-100">{name}</span>
        {badge && <span className={cx('rounded px-1.5 py-0.5 text-[11px]', badge[1])}>{badge[0]}</span>}
        <span className="text-xs text-green-400">+{f.added}</span>
        <span className="text-xs text-red-400">−{f.removed}</span>
        {total > 0 && (
          <span className="flex h-2 w-16 overflow-hidden rounded bg-slate-800" aria-hidden>
            <span className="bg-green-500" style={{ width: `${(f.added / total) * 100}%` }} />
            <span className="bg-red-500" style={{ width: `${(f.removed / total) * 100}%` }} />
          </span>
        )}
      </button>
      {open && f.hunks.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse font-mono text-xs leading-5">
            <tbody>
              {f.hunks.map((h, i) => (
                <HunkRows key={i} header={h.header} lines={h.lines} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function HunkRows({ header, lines }: { header: string; lines: FilePatch['hunks'][number]['lines'] }) {
  return (
    <>
      <tr className="bg-sky-950/40 text-sky-300">
        <td colSpan={3} className="px-3 py-1 whitespace-pre">
          {header}
        </td>
      </tr>
      {lines.map((l, i) => (
        <tr key={i} className={l.op === '+' ? 'bg-green-950/50' : l.op === '-' ? 'bg-red-950/50' : ''}>
          <td className="w-12 border-r border-slate-800 px-2 text-right text-slate-600 select-none">{l.a ?? ''}</td>
          <td className="w-12 border-r border-slate-800 px-2 text-right text-slate-600 select-none">{l.b ?? ''}</td>
          <td className={cx('px-3 whitespace-pre', l.op === '+' ? 'text-green-300' : l.op === '-' ? 'text-red-300' : l.op === '\\' ? 'text-slate-500 italic' : 'text-slate-300')}>
            <span className="select-none">{l.op === '\\' ? '' : l.op}</span>
            {l.text}
          </td>
        </tr>
      ))}
    </>
  )
}

// ---- Jupyter notebooks ----

type Output = {
  output_type: string
  name?: string
  text?: string | string[]
  data?: Record<string, string | string[]>
  ename?: string
  evalue?: string
  traceback?: string[]
  execution_count?: number | null
}
type Cell = { cell_type: string; source: string | string[]; outputs?: Output[]; execution_count?: number | null; attachments?: Record<string, Record<string, string>> }

const joined = (s: string | string[] | undefined) => (Array.isArray(s) ? s.join('') : (s ?? ''))
// Terminal colours in error messages are left out.
const noAnsi = (s: string) => s.replace(/\u001b\[[0-9;]*[A-Za-z]/g, '')

const LANG_EXT: Record<string, string> = { python: 'py', r: 'r', julia: 'jl', javascript: 'js', typescript: 'ts', scala: 'scala', ruby: 'rb', go: 'go', rust: 'rs', bash: 'sh', sql: 'sql', 'c++': 'cpp', java: 'java', kotlin: 'kt', haskell: 'hs', lua: 'lua' }

export function NotebookView({ text }: { text: string }) {
  const parsed = useParsed(() => JSON.parse(text) as { cells?: Cell[]; worksheets?: { cells: Cell[] }[]; metadata?: { kernelspec?: { language?: string; display_name?: string }; language_info?: { name?: string } } }, [text])
  if (parsed.error) return <Problem>This notebook couldn’t be read{text.length >= 512 * 1024 ? ' (it may be too big to open whole)' : ''}.</Problem>
  const nb = parsed.value!
  const cells = nb.cells ?? nb.worksheets?.[0]?.cells ?? []
  const lang = (nb.metadata?.language_info?.name ?? nb.metadata?.kernelspec?.language ?? 'python').toLowerCase()
  const codeName = `cell.${LANG_EXT[lang] ?? 'txt'}`
  return (
    <div className="h-full w-full overflow-y-auto bg-slate-950 p-4">
      <div className="mx-auto max-w-4xl space-y-3">
        {nb.metadata?.kernelspec?.display_name && <p className="text-xs text-slate-500">{nb.metadata.kernelspec.display_name}</p>}
        {cells.map((c, i) => (
          <NotebookCell key={i} cell={c} codeName={codeName} />
        ))}
      </div>
    </div>
  )
}

function NotebookCell({ cell, codeName }: { cell: Cell; codeName: string }) {
  const src = joined(cell.source)
  if (cell.cell_type === 'markdown') {
    // Pictures pasted into a cell are kept in it as attachments.
    const md = src.replace(/attachment:([^\s)"']+)/g, (all, name) => {
      const a = cell.attachments?.[decodeURIComponent(name)]
      const type = a && Object.keys(a).find((t) => t.startsWith('image/'))
      return type ? `data:${type};base64,${joined(a[type]).replace(/\s/g, '')}` : all
    })
    return (
      <Suspense fallback={null}>
        <Markdown text={md} className="px-1 text-slate-200" />
      </Suspense>
    )
  }
  if (cell.cell_type !== 'code') return <pre className="rounded-lg bg-slate-900 p-3 text-sm whitespace-pre-wrap text-slate-300">{src}</pre>
  return (
    <div className="space-y-1">
      <div className="flex gap-2">
        <span className="w-12 shrink-0 pt-2 text-right font-mono text-xs text-sky-500">[{cell.execution_count ?? ' '}]</span>
        <Suspense fallback={<pre className="min-w-0 flex-1 rounded-lg bg-slate-900 p-3 font-mono text-[13px]">{src}</pre>}>
          <StaticCode code={src} name={codeName} className="min-w-0 flex-1 overflow-x-auto rounded-lg border border-slate-800 bg-slate-900 p-3 font-mono text-[13px] leading-relaxed text-slate-200" />
        </Suspense>
      </div>
      {cell.outputs?.map((o, i) => (
        <div key={i} className="flex gap-2">
          <span className="w-12 shrink-0 pt-1 text-right font-mono text-xs text-rose-400/70">{o.execution_count != null ? `[${o.execution_count}]` : ''}</span>
          <div className="min-w-0 flex-1 overflow-x-auto">
            <CellOutput o={o} />
          </div>
        </div>
      ))}
    </div>
  )
}

function CellOutput({ o }: { o: Output }) {
  if (o.output_type === 'stream') return <pre className={cx('px-1 font-mono text-[13px] whitespace-pre-wrap', o.name === 'stderr' ? 'bg-red-950/40 text-red-200' : 'text-slate-300')}>{noAnsi(joined(o.text))}</pre>
  if (o.output_type === 'error')
    return (
      <pre className="rounded bg-red-950/40 p-2 font-mono text-[13px] whitespace-pre-wrap text-red-200">
        {o.traceback?.length ? noAnsi(o.traceback.join('\n')) : `${o.ename}: ${o.evalue}`}
      </pre>
    )
  const d = o.data ?? {}
  for (const t of ['image/png', 'image/jpeg', 'image/gif', 'image/webp']) if (d[t]) return <img src={`data:${t};base64,${joined(d[t]).replace(/\s/g, '')}`} alt="" className="max-w-full rounded bg-white" />
  if (d['image/svg+xml']) return <img src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(joined(d['image/svg+xml']))}`} alt="" className="max-w-full rounded bg-white" />
  if (d['text/html']) {
    const html = cleanHtml(joined(d['text/html']), { forbidAttr: ['class'] })
    return <div className="nb-html md text-sm text-slate-200" dangerouslySetInnerHTML={{ __html: html }} />
  }
  if (d['text/markdown'])
    return (
      <Suspense fallback={null}>
        <Markdown text={joined(d['text/markdown'])} className="text-slate-200" />
      </Suspense>
    )
  if (d['text/plain']) return <pre className="px-1 font-mono text-[13px] whitespace-pre-wrap text-slate-300">{noAnsi(joined(d['text/plain']))}</pre>
  if (Object.keys(d).length) return <p className="text-xs text-slate-500">Output Browsy can’t show ({Object.keys(d).join(', ')}).</p>
  return null
}

