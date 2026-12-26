import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ChevronRight, Sparkles } from 'lucide-react'
import { api, type StatRecord, type StatRecords, type SystemInfo, type User } from '../api'
import PageHeader from '../components/PageHeader'
import { formatBytes, formatDate } from '../lib/format'
import { cx, Spinner } from '../components/ui'

// About Browsy: the app and how it was built for everyone; the machine, the
// process, the traffic records and what Browsy keeps, for admins.

const num = (n: number) => n.toLocaleString()
const pct = (n: number) => `${n < 10 ? n.toFixed(1) : Math.round(n)}%`
const speed = (bps: number) => `${formatBytes(bps)}/s`
const shortFmt = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
const unixShort = (s?: number) => (s ? shortFmt.format(new Date(s * 1000)) : '')
const plural = (n: number, one: string, many: string) => `${num(n)} ${n === 1 ? one : many}`

function duration(seconds: number) {
  if (seconds < 60) return `${seconds < 10 ? seconds.toFixed(1) : Math.floor(seconds)} s`
  const s = Math.floor(seconds)
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d > 0) return `${d} d ${h} h`
  if (h > 0) return `${h} h ${m} min`
  return `${m} min`
}

export default function About({ user }: { user: User }) {
  const about = useQuery({ queryKey: ['about'], queryFn: api.about, staleTime: 60_000 })
  // Live while the page is open (react-query pauses it in background tabs).
  const sys = useQuery({ queryKey: ['system'], queryFn: api.system, enabled: user.role === 'admin', refetchInterval: 5_000 })
  const a = about.data

  return (
    <div>
      <PageHeader title="About Browsy" />
      <div className="mx-auto max-w-4xl space-y-4 p-4 xl:grid xl:max-w-none xl:grid-cols-2 xl:items-start xl:gap-4 xl:space-y-0 xl:px-6 2xl:grid-cols-3">
        <Card>
          <div className="flex items-center gap-4">
            <img src="/icon.svg" alt="" className="h-14 w-14 rounded-xl" />
            <div className="min-w-0 flex-1">
              <h2 className="text-xl font-semibold">Browsy</h2>
              <p className="text-sm text-slate-400">A file manager for your home server and its disks.</p>
            </div>
          </div>
          {a ? (
            <Rows
              className="mt-4"
              rows={[
                ['Version', a.version.split('+')[0]],
                ['Commit', a.commit && <code className="text-sky-300">{a.commit}</code>],
                ['Built', a.built && formatDate(a.built)],
                ['Running for', `${duration((Date.now() - new Date(a.started).getTime()) / 1000)}, since ${formatDate(a.started)}`],
                ['Server', `Go ${a.goVersion.replace(/^go/, '')} · ${a.platform}`],
                ['Web app', `React ${webVersion('react')} · built with Vite`],
                ['Contact', <a href="mailto:ola@gatoserio.com" className="text-sky-400 hover:underline">ola@gatoserio.com</a>],
              ]}
            />
          ) : (
            <Spinner className="mt-4" />
          )}
          <Link to="/whats-new" className="mt-4 flex items-center gap-3 rounded-lg border border-slate-800 p-3 hover:border-slate-600">
            <Sparkles className="h-4 w-4 text-sky-400" />
            <span className="flex-1 text-sm">What’s new: every release and what changed</span>
            <ChevronRight className="h-4 w-4 text-slate-500" />
          </Link>
        </Card>

        {user.role === 'admin' && (sys.data ? <SystemCards s={sys.data} /> : sys.isError ? <Card>Couldn’t read the system information.</Card> : <Spinner />)}

        {a && (
          <Card title="Made with">
            <p className="mb-3 text-sm text-slate-400">
              Browsy stands on these open-source libraries. Thumbnails and previews also use libvips, ffmpeg and poppler, and disk health uses smartmontools.
            </p>
            <details className="group">
              <summary className="cursor-pointer text-sm text-sky-400">Server: {a.deps.length} Go modules</summary>
              <DepList deps={a.deps.map((d) => ({ name: d.path, version: d.version }))} />
            </details>
            <details className="group mt-2">
              <summary className="cursor-pointer text-sm text-sky-400">Web app: {__WEB_DEPS__.length} packages</summary>
              <DepList deps={__WEB_DEPS__} />
            </details>
          </Card>
        )}
      </div>
    </div>
  )
}

const webVersion = (name: string) => __WEB_DEPS__.find((d) => d.name === name)?.version ?? ''

function SystemCards({ s }: { s: SystemInfo }) {
  const used = s.memory.total - s.memory.available
  const t = s.traffic
  return (
    <>
      <div className="grid gap-4 md:grid-cols-2 xl:contents">
        <Card title="The machine">
          <Rows
            rows={[
              ['CPU', s.cpu.model || 'Unknown'],
              ['Cores', s.cpu.threads && s.cpu.threads !== s.cpu.cores ? `${s.cpu.cores} of ${s.cpu.threads}` : String(s.cpu.cores)],
              ['Clock', [s.cpu.mhz && `${Math.round(s.cpu.mhz)} MHz now`, s.cpu.maxMhz && `${(s.cpu.maxMhz / 1000).toFixed(2)} GHz max`].filter(Boolean).join(' · ')],
              ['CPU use', <Meter key="cpu" value={s.cpu.usage} label={pct(s.cpu.usage)} />],
              ['Load', s.cpu.load.map((l) => l.toFixed(2)).join(' · ') + ' (1, 5, 15 min)'],
              ['Temperature', s.cpu.temp ? `${Math.round(s.cpu.temp)} °C` : ''],
              ['Memory', <Meter key="mem" value={(100 * used) / s.memory.total} label={`${formatBytes(used)} of ${formatBytes(s.memory.total)}`} />],
              ['Cache', formatBytes(s.memory.cached)],
              ['Swap', s.memory.swapTotal ? `${formatBytes(s.memory.swapTotal - s.memory.swapFree)} of ${formatBytes(s.memory.swapTotal)}` : 'None'],
              ['Memory limit', s.memory.limit ? `${formatBytes(s.memory.limit)} for Browsy's container` : ''],
              ['Kernel', `Linux ${s.host.kernel} · ${s.host.arch}`],
              ['Container', s.host.container ? `Docker${s.host.imageOs ? ` · ${s.host.imageOs}` : ''}` : 'No'],
              ['Up for', duration(s.host.uptime)],
            ]}
          />
        </Card>
        <Card title="Browsy right now">
          <Rows
            rows={[
              ['Memory', `${formatBytes(s.process.rss)} · peak ${formatBytes(s.process.peakRss)}`],
              ['CPU', `${pct(s.process.cpu)} of one core · ${duration(s.process.cpuSeconds)} in all`],
              ['Requests open', num(t.now)],
              ['Threads', num(s.process.threads)],
              ['Goroutines', num(s.process.goroutines)],
              ['Open files', num(s.process.openFiles)],
              ['Go heap', formatBytes(s.process.heap)],
              ['Go runtime holds', formatBytes(s.process.goSys)],
              ['Garbage collections', `${num(s.process.gcRuns)} · ${(s.process.gcPauseNs / 1e6).toFixed(1)} ms paused in all`],
              ['GOMAXPROCS', String(s.process.maxProcs)],
              ['Process', `PID ${s.process.pid}`],
            ]}
          />
        </Card>
      </div>

      <Card title="Records">
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-2 pr-4 font-medium" />
                <th className="py-2 pr-4 font-medium">Since start</th>
                <th className="py-2 font-medium">All time, since {unixShort(t.all.since)}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800">
              <RecordRow label="Fastest download" pick={(r) => r.download} fmt={(r) => `${speed(r.value)} · ${formatBytes(r.size ?? 0)}`} s={t} />
              <RecordRow label="Fastest upload" pick={(r) => r.upload} fmt={(r) => `${speed(r.value)} · ${formatBytes(r.size ?? 0)}`} s={t} />
              <RecordRow label="Busiest second" pick={(r) => r.perSecond} fmt={(r) => `${num(r.value)} requests`} s={t} />
              <RecordRow label="Most at once" pick={(r) => r.concurrent} fmt={(r) => num(r.value)} s={t} />
              <RecordRow label="Highest memory" pick={(r) => r.memory} fmt={(r) => formatBytes(r.value)} s={t} />
              <TotalRow label="Requests" v={(x) => num(x.requests)} s={t} />
              <TotalRow label="Sent" v={(x) => formatBytes(x.sent)} s={t} />
              <TotalRow label="Received" v={(x) => formatBytes(x.received)} s={t} />
            </tbody>
          </table>
        </div>
        <p className="mt-3 text-xs text-slate-500">
          Speeds count transfers of 4 MB or more, from the first byte to the last, as Browsy sees them. The container’s network has received{' '}
          {formatBytes(s.network.received)} and sent {formatBytes(s.network.sent)} since it started.
        </p>
      </Card>

      <Card title="What Browsy keeps">
        <Rows
          rows={[
            ['Indexed', `${plural(s.data.files, 'file', 'files')} and ${plural(s.data.folders, 'folder', 'folders')} · ${formatBytes(s.data.indexed)}`],
            ['Database', formatBytes(s.data.database)],
            ['Thumbnails', `${num(s.data.thumbFiles)} · ${formatBytes(s.data.thumbnails)}`],
          ]}
        />
        {s.data.disks.length > 0 && (
          <table className="mt-3 w-full text-sm">
            <thead>
              <tr className="text-left text-xs uppercase tracking-wide text-slate-500">
                <th className="py-2 pr-4 font-medium">Disk</th>
                <th className="py-2 pr-4 text-right font-medium">Files</th>
                <th className="py-2 text-right font-medium">Size</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800">
              {s.data.disks.map((d) => (
                <tr key={d.disk}>
                  <td className="py-1.5 pr-4">{d.disk}</td>
                  <td className="py-1.5 pr-4 text-right tabular-nums">{num(d.files)}</td>
                  <td className="py-1.5 text-right tabular-nums">{formatBytes(d.bytes)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <div className="mt-4 grid grid-cols-2 gap-2 sm:grid-cols-4">
          {COUNTS.map(([key, label]) => (
            <div key={key} className="rounded-lg bg-slate-950 p-3">
              <div className="text-lg font-semibold tabular-nums">{num(s.data.counts[key] ?? 0)}</div>
              <div className="text-xs text-slate-400">{label}</div>
            </div>
          ))}
        </div>
      </Card>
    </>
  )
}

const COUNTS: [string, string][] = [
  ['users', 'People'],
  ['groups', 'Groups'],
  ['shares', 'Share links'],
  ['appPasswords', 'App passwords'],
  ['favorites', 'Favorites'],
  ['versions', 'File versions'],
  ['trash', 'Items in trash'],
  ['hashes', 'Files hashed'],
  ['imageHashes', 'Photos compared'],
  ['contentDocs', 'Documents read for search'],
  ['jobs', 'Jobs run'],
  ['auditEntries', 'Admin log entries'],
]

function RecordRow({ label, pick, fmt, s }: { label: string; pick: (r: StatRecords) => StatRecord; fmt: (r: StatRecord) => string; s: SystemInfo['traffic'] }) {
  const cell = (r: StatRecord) =>
    r.value > 0 ? (
      <>
        <span className="tabular-nums">{fmt(r)}</span>
        {r.at && <span className="block text-xs text-slate-500">{unixShort(r.at)}</span>}
      </>
    ) : (
      <span className="text-slate-600">None yet</span>
    )
  return (
    <tr>
      <td className="py-2 pr-4 text-slate-400">{label}</td>
      <td className="py-2 pr-4">{cell(pick(s.sinceStartRecords))}</td>
      <td className="py-2">{cell(pick(s.all.records))}</td>
    </tr>
  )
}

function TotalRow({ label, v, s }: { label: string; v: (t: SystemInfo['traffic']['sinceStart']) => string; s: SystemInfo['traffic'] }) {
  return (
    <tr>
      <td className="py-2 pr-4 text-slate-400">{label}</td>
      <td className="py-2 pr-4 tabular-nums">{v(s.sinceStart)}</td>
      <td className="py-2 tabular-nums">{v(s.all.totals)}</td>
    </tr>
  )
}

function Card({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="rounded-xl border border-slate-800 bg-slate-900 p-4">
      {title && <h2 className="mb-3 text-sm font-medium uppercase tracking-wide text-slate-400">{title}</h2>}
      {children}
    </section>
  )
}

function Rows({ rows, className }: { rows: [string, ReactNode][]; className?: string }) {
  return (
    <dl className={cx('grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-4 gap-y-1.5 text-sm', className)}>
      {rows
        .filter(([, v]) => v !== '' && v !== undefined && v !== null && v !== false)
        .map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-slate-400">{k}</dt>
            <dd className="min-w-0 break-words">{v}</dd>
          </div>
        ))}
    </dl>
  )
}

function Meter({ value, label }: { value: number; label: string }) {
  const v = Math.max(0, Math.min(100, value))
  return (
    <span className="flex items-center gap-2">
      <span className="h-2 w-24 shrink-0 overflow-hidden rounded-full bg-slate-800">
        <span className={cx('block h-full rounded-full', v > 85 ? 'bg-red-500' : v > 60 ? 'bg-amber-400' : 'bg-sky-500')} style={{ width: `${v}%` }} />
      </span>
      <span className="tabular-nums">{label}</span>
    </span>
  )
}

function DepList({ deps }: { deps: { name: string; version: string }[] }) {
  return (
    <ul className="mt-2 grid gap-x-4 gap-y-0.5 text-xs sm:grid-cols-2">
      {[...deps]
        .sort((a, b) => a.name.localeCompare(b.name))
        .map((d) => (
          <li key={d.name} className="flex min-w-0 gap-2">
            <span className="truncate text-slate-300">{d.name}</span>
            <span className="shrink-0 text-slate-500">{d.version}</span>
          </li>
        ))}
    </ul>
  )
}
