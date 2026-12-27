import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, Gauge, MapPin, Save, Timer, Trash2 } from 'lucide-react'
import { api, type SpeedInfo, type SpeedResult, type SpeedRoute, type User } from '../api'
import { formatDate } from '../lib/format'
import PageHeader from '../components/PageHeader'
import { Button, Input, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { digits, locale, tr, trc, trServer } from '../lib/i18n'

// The network test: how fast this browser reaches Browsy, the way it is
// used right now (home network, Tailscale, Cloudflare tunnel), and what both
// sides can tell about the connection. Nothing is kept unless saved.

const PINGS = 20
const DOWN_STREAMS = 4
const UP_STREAMS = 3
const PHASE_MS = 8000
const WARMUP_MS = 1000
const PHASE_BYTES = 2 * 1024 ** 3 // enough for a steady figure, even on a very fast network

export const ROUTE_LABEL: Record<SpeedRoute, string> = {
  cloudflare: tr('Cloudflare tunnel'),
  tailscale: 'Tailscale',
  home: tr('Home network'),
  local: tr('This computer'),
  internet: tr('Internet'),
}

type Phase = 'idle' | 'ping' | 'down' | 'up' | 'done' | 'error'
type Result = { pingMs: number; jitterMs: number; downMbps: number; upMbps: number }
type Place = { text: string; lat?: number; lon?: number; accuracy?: number; source: 'browser' | 'cloudflare' | 'none' }

const mbps = (bytes: number, ms: number) => (ms > 0 ? (bytes * 8) / ms / 1000 : 0)
const fmtMbps = (n: number) => digits(n, n >= 100 ? 0 : n >= 10 ? 1 : 2)
const median = (a: number[]) => {
  const s = [...a].sort((x, y) => x - y)
  return s.length ? (s.length % 2 ? s[(s.length - 1) / 2] : (s[s.length / 2 - 1] + s[s.length / 2]) / 2) : 0
}

function countryName(code?: string) {
  if (!code || code === 'XX' || code === 'T1') return code === 'T1' ? tr('Tor network') : ''
  try {
    return new Intl.DisplayNames([locale], { type: 'region' }).of(code) ?? code
  } catch {
    return code
  }
}

// What the browser can tell about itself and its connection.
function browserDetails(): Record<string, unknown> {
  const n = navigator as Navigator & {
    connection?: { effectiveType?: string; downlink?: number; rtt?: number; type?: string; saveData?: boolean }
    deviceMemory?: number
    userAgentData?: { platform?: string; mobile?: boolean; brands?: { brand: string; version: string }[] }
  }
  const proto = performance
    .getEntriesByType('resource')
    .filter((e) => e.name.includes('/api/speedtest/'))
    .map((e) => (e as PerformanceResourceTiming).nextHopProtocol)
    .filter(Boolean)
    .pop()
  const d: Record<string, unknown> = {
    userAgent: n.userAgent,
    platform: n.userAgentData?.platform || n.platform,
    mobile: n.userAgentData?.mobile,
    browser: n.userAgentData?.brands?.filter((b) => !/not.a.brand/i.test(b.brand)).map((b) => `${b.brand} ${b.version}`).join(', '),
    language: n.language,
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    screen: `${screen.width}×${screen.height} @${window.devicePixelRatio}x`,
    cpuThreads: n.hardwareConcurrency,
    memoryGB: n.deviceMemory,
    httpVersion: proto,
    pageUrl: location.origin,
  }
  if (n.connection) {
    d.connectionType = n.connection.type
    d.effectiveType = n.connection.effectiveType
    d.browserDownlinkMbps = n.connection.downlink
    d.browserRttMs = n.connection.rtt
    d.saveData = n.connection.saveData
  }
  for (const k of Object.keys(d)) if (d[k] === undefined || d[k] === '') delete d[k]
  return d
}

function askLocation(): Promise<GeolocationPosition | null> {
  return new Promise((resolve) => {
    if (!navigator.geolocation || !window.isSecureContext) return resolve(null)
    navigator.geolocation.getCurrentPosition(resolve, () => resolve(null), { enableHighAccuracy: false, timeout: 15000, maximumAge: 10 * 60000 })
  })
}

function placeFrom(pos: GeolocationPosition | null, info?: SpeedInfo): Place {
  if (pos) {
    const { latitude: lat, longitude: lon, accuracy } = pos.coords
    return { text: `${lat.toFixed(4)}, ${lon.toFixed(4)} (±${Math.round(accuracy)} m)`, lat, lon, accuracy, source: 'browser' }
  }
  const c = countryName(info?.cloudflare?.country)
  if (c) return { text: c, source: 'cloudflare' }
  return { text: '', source: 'none' }
}

class Busy extends Error {}

async function check(res: Response) {
  if (res.ok) return
  let msg = tr('Request failed ({status})', { status: res.status })
  try {
    const j = await res.json()
    if (typeof j.error === 'string') msg = trServer(j.error)
  } catch {
    /* not JSON */
  }
  throw res.status === 429 ? new Busy(msg) : new Error(msg)
}

async function runPing(): Promise<{ pingMs: number; jitterMs: number }> {
  const times: number[] = []
  for (let i = 0; i <= PINGS; i++) {
    const t = performance.now()
    const res = await fetch(`/api/speedtest/ping?n=${Date.now()}-${i}`, { cache: 'no-store', credentials: 'same-origin' })
    await check(res)
    if (i > 0) times.push(performance.now() - t) // the first opens the connection
  }
  let jitter = 0
  for (let i = 1; i < times.length; i++) jitter += Math.abs(times[i] - times[i - 1])
  return { pingMs: median(times), jitterMs: times.length > 1 ? jitter / (times.length - 1) : 0 }
}

// Runs streams for PHASE_MS and reports the speed after the warm-up.
async function timed(streams: number, stream: (signal: AbortSignal, add: (n: number) => void) => Promise<void>, live: (m: number) => void) {
  const ctl = new AbortController()
  const start = performance.now()
  let total = 0
  let atWarm = -1
  const add = (n: number) => {
    total += n
    if (total >= PHASE_BYTES) ctl.abort()
  }
  const tick = setInterval(() => {
    const el = performance.now() - start
    if (el >= WARMUP_MS && atWarm < 0) atWarm = total
    if (atWarm >= 0) live(mbps(total - atWarm, el - WARMUP_MS))
    else live(mbps(total, el))
  }, 200)
  const stop = setTimeout(() => ctl.abort(), PHASE_MS)
  let busy: Error | null = null
  await Promise.all(
    Array.from({ length: streams }, async () => {
      while (!ctl.signal.aborted) {
        try {
          await stream(ctl.signal, add)
        } catch (e) {
          if (ctl.signal.aborted) return
          busy = e as Error
          ctl.abort()
        }
      }
    }),
  )
  clearInterval(tick)
  clearTimeout(stop)
  const el = performance.now() - start
  if (busy && total === 0) throw busy
  const result = atWarm >= 0 && el > WARMUP_MS ? mbps(total - atWarm, el - WARMUP_MS) : mbps(total, el)
  live(result)
  return result
}

const download = (live: (m: number) => void) =>
  timed(
    DOWN_STREAMS,
    async (signal, add) => {
      const res = await fetch(`/api/speedtest/down?bytes=${100 << 20}&n=${Math.random()}`, { cache: 'no-store', credentials: 'same-origin', signal })
      await check(res)
      const reader = res.body!.getReader()
      try {
        for (;;) {
          const { done, value } = await reader.read()
          if (done) break
          add(value.byteLength)
        }
      } catch (e) {
        if (!signal.aborted) throw e
      }
    },
    live,
  )

let noise: Uint8Array<ArrayBuffer> | null = null
function randomBlob(size: number) {
  if (!noise) {
    noise = new Uint8Array(4 << 20)
    for (let i = 0; i < noise.length; i += 65536) crypto.getRandomValues(noise.subarray(i, i + 65536))
  }
  const parts: BlobPart[] = []
  for (let left = size; left > 0; left -= noise.length) parts.push(left >= noise.length ? noise : noise.slice(0, left))
  return new Blob(parts, { type: 'application/octet-stream' })
}

const upload = (live: (m: number) => void) =>
  timed(
    UP_STREAMS,
    (() => {
      let size = 1 << 20
      return async (signal: AbortSignal, add: (n: number) => void) => {
        const t = performance.now()
        const res = await fetch(`/api/speedtest/up?n=${Math.random()}`, { method: 'POST', body: randomBlob(size), headers: { 'X-Browsy': '1' }, credentials: 'same-origin', signal })
        await check(res)
        const { bytes } = (await res.json()) as { bytes: number }
        add(bytes)
        if (performance.now() - t < 1500) size = Math.min(size * 2, 32 << 20) // keep each request long enough to measure
      }
    })(),
    live,
  )

export default function SpeedTest({ user }: { user: User }) {
  const admin = user.role === 'admin'
  const info = useQuery({ queryKey: ['speed-info'], queryFn: api.speedInfo, staleTime: 0 })
  const [phase, setPhase] = useState<Phase>('idle')
  const [live, setLive] = useState(0)
  const [res, setRes] = useState<Partial<Result>>({})
  const [err, setErr] = useState('')
  const [place, setPlace] = useState<Place | null>(null)
  const [details, setDetails] = useState<Record<string, unknown>>({})
  const [label, setLabel] = useState('')
  const [saved, setSaved] = useState(false)
  const [saving, setSaving] = useState(false)
  const toast = useToast()
  const qc = useQueryClient()
  const running = phase === 'ping' || phase === 'down' || phase === 'up'
  const runningRef = useRef(false)

  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => {
      if (runningRef.current) e.preventDefault()
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [])

  async function start() {
    runningRef.current = true
    setErr('')
    setRes({})
    setSaved(false)
    setLive(0)
    const where = askLocation()
    try {
      const fresh = await info.refetch()
      setPhase('ping')
      const p = await runPing()
      setRes(p)
      setPhase('down')
      const down = await download(setLive)
      setRes((r) => ({ ...r, downMbps: down }))
      setLive(0)
      setPhase('up')
      const up = await upload(setLive)
      setRes((r) => ({ ...r, upMbps: up }))
      setDetails(browserDetails())
      setPlace(placeFrom(await where, fresh.data))
      setPhase('done')
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
      setPhase('error')
    } finally {
      runningRef.current = false
    }
  }

  async function save() {
    if (phase !== 'done' || !place) return
    setSaving(true)
    try {
      const i = info.data
      await api.saveSpeed({
        label: label.trim(),
        downMbps: res.downMbps ?? 0,
        upMbps: res.upMbps ?? 0,
        pingMs: res.pingMs ?? 0,
        jitterMs: res.jitterMs ?? 0,
        location: place.text,
        details: {
          ...details,
          locationSource: place.source,
          ...(place.lat !== undefined && { latitude: place.lat, longitude: place.lon, accuracyM: place.accuracy }),
          ...(i && { secure: i.secure, host: i.host, serverProto: i.proto, proxied: i.proxied }),
          ...(i?.cloudflare && { cloudflareColo: i.cloudflare.colo, cloudflareCountry: i.cloudflare.country, cloudflareRay: i.cloudflare.ray }),
          ...(i?.tailscale && { tailscaleLogin: i.tailscale.login }),
          serverVersion: i?.server.version,
        },
      })
      setSaved(true)
      qc.invalidateQueries({ queryKey: ['speed-results'] })
      toast(tr('Result saved'))
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setSaving(false)
    }
  }

  const i = info.data
  return (
    <div className="pb-24">
      <PageHeader title={tr('Network test')} />
      <div className="mx-auto max-w-5xl space-y-6 p-4 xl:max-w-none xl:px-6 2xl:grid 2xl:grid-cols-3 2xl:items-start 2xl:gap-4 2xl:space-y-0">
        <section className="rounded-card bg-raised p-4">
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 2xl:grid-cols-2">
            <Meter icon={<Timer className="h-4 w-4" />} label={tr('Ping')} value={res.pingMs} unit="ms" active={phase === 'ping'} fmt={(n) => digits(n, n < 10 ? 1 : 0)} />
            <Meter icon={<Timer className="h-4 w-4" />} label={tr('Jitter')} value={res.jitterMs} unit="ms" active={phase === 'ping'} fmt={(n) => digits(n, n < 10 ? 1 : 0)} />
            <Meter icon={<ArrowDown className="h-4 w-4" />} label={trc('speed', 'Download')} value={phase === 'down' ? live : res.downMbps} unit={tr('Mbps')} active={phase === 'down'} fmt={fmtMbps} />
            <Meter icon={<ArrowUp className="h-4 w-4" />} label={trc('speed', 'Upload')} value={phase === 'up' ? live : res.upMbps} unit={tr('Mbps')} active={phase === 'up'} fmt={fmtMbps} />
          </div>
          <div className="mt-4 flex flex-wrap items-center gap-3">
            <Button variant="primary" onClick={start} busy={running} disabled={running}>
              <Gauge className="h-4 w-4" /> {phase === 'idle' ? tr('Start test') : running ? tr('Testing…') : tr('Test again')}
            </Button>
            <span className="text-read text-faint">
              {phase === 'ping' && tr('Measuring latency…')}
              {phase === 'down' && tr('Measuring download…')}
              {phase === 'up' && tr('Measuring upload…')}
              {phase === 'idle' && tr('Takes about 20 seconds and moves a few hundred MB on a fast connection. Your browser may ask for your location.')}
              {phase === 'done' && tr('Done. Save it to compare places later.')}
            </span>
          </div>
          {err && <p className="mt-3 text-read text-bad">{err}</p>}
          {phase === 'done' && (
            <div className="mt-4 flex flex-wrap items-end gap-2 border-t border-lift pt-4">
              <label className="min-w-0 flex-1">
                <span className="mb-1 block text-side text-faint">{tr('Label (where you are, e.g. “Office wifi”)')}</span>
                <Input value={label} maxLength={80} onChange={(e) => setLabel(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && !saved && save()} disabled={saved} />
              </label>
              <Button onClick={save} busy={saving} disabled={saved}>
                <Save className="h-4 w-4" /> {saved ? tr('Saved') : tr('Save result')}
              </Button>
            </div>
          )}
        </section>

        <div className="grid gap-4 md:grid-cols-2 2xl:contents">
          <Panel title={tr('Connection, as Browsy sees it')}>
            {info.isLoading && <Spinner />}
            {info.isError && <p className="text-bad">{errorText(info.error)}</p>}
            {i && (
              <Rows
                rows={[
                  [tr('Your address'), i.clientIp],
                  [tr('Route'), ROUTE_LABEL[i.route] ?? i.route],
                  [tr('Address used'), i.host],
                  [tr('Encrypted'), i.secure ? tr('Yes (HTTPS)') : tr('No')],
                  [tr('Protocol at Browsy'), i.proto],
                  [tr('Through a proxy'), i.proxied ? tr('Yes') : tr('No')],
                  [tr('Cloudflare data centre'), i.cloudflare?.colo],
                  [tr('Country (Cloudflare)'), i.cloudflare && countryName(i.cloudflare.country)],
                  [tr('Cloudflare ray'), i.cloudflare?.ray],
                  [tr('Tailscale user'), i.tailscale && `${i.tailscale.name || i.tailscale.login} (${i.tailscale.login})`],
                  [tr('Browsy version'), i.server.version],
                  [tr('Server name'), i.server.hostname],
                  [tr('Server time'), formatDate(i.server.time)],
                ]}
              />
            )}
          </Panel>
          <Panel title={tr('This device')}>
            <Rows
              rows={Object.entries(phase === 'done' ? details : browserDetails())
                .filter(([k]) => k !== 'pageUrl')
                .map(([k, v]) => [DETAIL_LABEL[k] ?? k, fmtDetail(k, v)])}
            />
            {place && (
              <p className="mt-3 flex items-center gap-2 text-read">
                <MapPin className="h-4 w-4 text-accent" />
                {place.source === 'none' ? (
                  <span className="text-faint">{tr('Location not available (not allowed, or not over HTTPS)')}</span>
                ) : (
                  <>
                    <PlaceText place={place} />
                    <span className="text-side text-faint">{place.source === 'browser' ? tr('from your browser') : tr('from Cloudflare')}</span>
                  </>
                )}
              </p>
            )}
          </Panel>
        </div>

        <SavedResults admin={admin} />
      </div>
    </div>
  )
}

const DETAIL_LABEL: Record<string, string> = {
  userAgent: tr('Browser (user agent)'),
  platform: tr('System'),
  mobile: tr('Mobile'),
  browser: tr('Browser'),
  language: tr('Language'),
  timeZone: tr('Time zone'),
  screen: tr('Screen'),
  cpuThreads: tr('CPU threads'),
  memoryGB: tr('Memory'),
  httpVersion: tr('HTTP version'),
  connectionType: tr('Connection type'),
  effectiveType: tr('Network quality (browser)'),
  browserDownlinkMbps: tr('Downlink estimate (browser)'),
  browserRttMs: tr('Latency estimate (browser)'),
  saveData: tr('Data saver'),
  locationSource: tr('Location from'),
  latitude: tr('Latitude'),
  longitude: tr('Longitude'),
  accuracyM: tr('Accuracy'),
  secure: tr('Encrypted'),
  host: tr('Address used'),
  serverProto: tr('Protocol at Browsy'),
  proxied: tr('Through a proxy'),
  cloudflareColo: tr('Cloudflare data centre'),
  cloudflareCountry: tr('Country (Cloudflare)'),
  cloudflareRay: tr('Cloudflare ray'),
  tailscaleLogin: tr('Tailscale user'),
  serverVersion: tr('Browsy version'),
  pageUrl: tr('Page'),
}

function fmtDetail(k: string, v: unknown): string {
  if (typeof v === 'boolean') return v ? tr('Yes') : tr('No')
  if (k === 'memoryGB') return tr('{x} GB or more', { x: String(v) })
  if (k === 'browserDownlinkMbps') return `${v} Mbps`
  if (k === 'browserRttMs') return `${v} ms`
  if (k === 'accuracyM') return `±${Math.round(Number(v))} m`
  if (k === 'cloudflareCountry') return countryName(String(v))
  if (k === 'httpVersion') return ({ 'h2': 'HTTP/2', 'h3': 'HTTP/3', 'http/1.1': 'HTTP/1.1' } as Record<string, string>)[String(v)] ?? String(v)
  return String(v)
}

function PlaceText({ place }: { place: Pick<Place, 'text' | 'lat' | 'lon'> }) {
  if (place.lat === undefined || place.lon === undefined) return <span>{place.text}</span>
  return (
    <a className="text-accent hover:underline" target="_blank" rel="noreferrer noopener" href={`https://www.openstreetmap.org/?mlat=${place.lat}&mlon=${place.lon}#map=15/${place.lat}/${place.lon}`}>
      {place.text}
    </a>
  )
}

function Meter({ icon, label, value, unit, active, fmt }: { icon: ReactNode; label: string; value?: number; unit: string; active: boolean; fmt: (n: number) => string }) {
  return (
    <div className={cx('rounded-control border bg-ground/40 p-3', active ? 'border-accent' : 'border-lift')}>
      <div className="flex items-center gap-1.5 text-side text-faint font-medium">
        {icon} {label}
      </div>
      <div className="mt-1 flex items-baseline gap-1">
        <span className="text-2xl font-semibold tabular-nums">{value === undefined ? '–' : fmt(value)}</span>
        <span className="text-read text-faint">{unit}</span>
      </div>
    </div>
  )
}

function Panel({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="rounded-card bg-raised p-4">
      <h2 className="mb-3 text-base font-semibold text-ink">{title}</h2>
      {children}
    </section>
  )
}

function Rows({ rows }: { rows: [string, string | undefined | null | false | 0][] }) {
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-read">
      {rows
        .filter(([, v]) => v)
        .map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-faint">{k}</dt>
            <dd className="min-w-0 break-words">{v}</dd>
          </div>
        ))}
    </dl>
  )
}

function SavedResults({ admin }: { admin: boolean }) {
  const [all, setAll] = useState(false)
  const [open, setOpen] = useState<number | null>(null)
  const list = useQuery({ queryKey: ['speed-results', all], queryFn: () => api.speedResults(all) })
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()

  async function remove(r: SpeedResult) {
    if (!(await confirm({ title: tr('Delete this result?'), message: r.label || formatDate(r.createdAt), confirm: tr('Delete'), danger: true }))) return
    try {
      await api.deleteSpeed(r.id)
      qc.invalidateQueries({ queryKey: ['speed-results'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  return (
    <section className="2xl:col-span-full">
      <div className="mb-3 flex items-center gap-3">
        <h2 className="text-base font-semibold text-ink">{tr('Saved results')}</h2>
        {admin && (
          <label className="ml-auto flex items-center gap-2 text-read text-soft">
            <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> {tr('Everyone’s')}
          </label>
        )}
      </div>
      {list.isLoading && <Spinner />}
      {list.isError && <p className="text-bad">{errorText(list.error)}</p>}
      {list.data?.length === 0 && <p className="text-read text-faint">{tr('No saved results yet. Run a test and save it, in each place you use Browsy from.')}</p>}
      {!!list.data?.length && (
        <div className="overflow-x-auto rounded-card border border-lift">
          <table className="w-full text-read">
            <thead className="bg-raised text-left text-side text-faint">
              <tr>
                <th className="w-6 p-2" />
                <th className="p-2">{tr('When')}</th>
                {all && <th className="p-2">{tr('Who')}</th>}
                <th className="p-2">{tr('Label')}</th>
                <th className="p-2 text-right">{trc('speed', 'Down')}</th>
                <th className="p-2 text-right">{trc('speed', 'Up')}</th>
                <th className="p-2 text-right">{tr('Ping')}</th>
                <th className="p-2">{tr('Route')}</th>
                <th className="p-2">{tr('Address')}</th>
                <th className="w-8 p-2" />
              </tr>
            </thead>
            <tbody>
              {list.data.map((r) => (
                <ResultRow key={r.id} r={r} all={all} open={open === r.id} toggle={() => setOpen(open === r.id ? null : r.id)} remove={() => remove(r)} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function ResultRow({ r, all, open, toggle, remove }: { r: SpeedResult; all: boolean; open: boolean; toggle: () => void; remove: () => void }) {
  const d = r.details as Record<string, unknown>
  const lat = typeof d.latitude === 'number' ? d.latitude : undefined
  const lon = typeof d.longitude === 'number' ? d.longitude : undefined
  return (
    <>
      <tr className="cursor-pointer border-t border-lift hover:bg-raised/60" onClick={toggle}>
        <td className="p-2 text-faint">{open ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}</td>
        <td className="whitespace-nowrap p-2">{formatDate(r.createdAt)}</td>
        {all && <td className="p-2">{r.user}</td>}
        <td className="p-2">{r.label || <span className="text-faint">—</span>}</td>
        <td className="whitespace-nowrap p-2 text-right tabular-nums">{tr('{downMbps} Mbps', { downMbps: fmtMbps(r.downMbps) })}</td>
        <td className="whitespace-nowrap p-2 text-right tabular-nums">{tr('{upMbps} Mbps', { upMbps: fmtMbps(r.upMbps) })}</td>
        <td className="whitespace-nowrap p-2 text-right tabular-nums">{tr('{pingMs} ms', { pingMs: digits(r.pingMs, r.pingMs < 10 ? 1 : 0) })}</td>
        <td className="whitespace-nowrap p-2">{ROUTE_LABEL[r.route] ?? r.route}</td>
        <td className="p-2 font-mono text-side">{r.clientIp}</td>
        <td className="p-2">
          <button
            type="button"
            aria-label={tr('Delete result')}
            className="rounded-mark p-1 text-faint hover:bg-lift hover:text-bad"
            onClick={(e) => {
              e.stopPropagation()
              remove()
            }}
          >
            <Trash2 className="h-4 w-4" />
          </button>
        </td>
      </tr>
      {open && (
        <tr className="border-t border-lift bg-ground/40">
          <td />
          <td colSpan={all ? 9 : 8} className="p-3">
            <Rows
              rows={[
                [tr('Jitter'), `${digits(r.jitterMs, 1)} ms`],
                [tr('Location'), r.location],
                ...Object.entries(d)
                  .filter(([k]) => !['latitude', 'longitude', 'pageUrl'].includes(k))
                  .map(([k, v]) => [DETAIL_LABEL[k] ?? k, fmtDetail(k, v)] as [string, string]),
              ]}
            />
            {lat !== undefined && lon !== undefined && (
              <p className="mt-2 text-read">
                <PlaceText place={{ text: tr('Show on a map'), lat, lon }} />
              </p>
            )}
          </td>
        </tr>
      )}
    </>
  )
}
