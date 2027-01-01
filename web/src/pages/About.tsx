import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ChevronRight, Sparkles } from 'lucide-react'
import { api, type StatRecord, type StatRecords, type SystemInfo, type User } from '../api'
import PageHeader from '../components/PageHeader'
import { formatBytes, formatDate } from '../lib/format'
import { cx, Spinner } from '../components/ui'
import { digits, locale, tr } from '../lib/i18n'
import { count } from '../lib/counts'
import { partOf } from '../lib/app'
import { LICENCE, SOURCE } from '../lib/source'

// About Browsy: the app and how it was built for everyone; the machine, the
// process, the traffic records and what Browsy keeps, for admins.

const num = (n: number) => n.toLocaleString(locale)
const pct = (n: number) => `${n < 10 ? digits(n, 1) : Math.round(n)}%`
const speed = (bps: number) => `${formatBytes(bps)}/s`
const shortFmt = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
const unixShort = (s?: number) => (s ? shortFmt.format(new Date(s * 1000)) : '')

function duration(seconds: number) {
  if (seconds < 60) return `${seconds < 10 ? digits(seconds, 1) : Math.floor(seconds)} s`
  const s = Math.floor(seconds)
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d > 0) return `${d} d ${h} h`
  if (h > 0) return tr('{x} h {x2} min', { x: h, x2: m })
  return tr('{x} min', { x: m })
}

export default function About({ user }: { user: User }) {
  const about = useQuery({ queryKey: ['about'], queryFn: api.about, staleTime: 60_000 })
  // Live while the page is open (react-query pauses it in background tabs).
  const sys = useQuery({ queryKey: ['system'], queryFn: api.system, enabled: user.role === 'admin', refetchInterval: 5_000 })
  const a = about.data

  return (
    <div>
      <PageHeader title={tr('About Browsy')} />
      <div className="mx-auto max-w-4xl space-y-4 p-4 xl:grid xl:max-w-none xl:grid-cols-2 xl:items-start xl:gap-4 xl:space-y-0 xl:px-6 2xl:grid-cols-3">
        <Card>
          <div className="flex items-center gap-4">
            <img src="/icon.svg" alt="" className="h-14 w-14 rounded-card" />
            <div className="min-w-0 flex-1">
              <h2 className="text-xl font-semibold">{tr('Browsy')}</h2>
              <p className="text-read text-faint">{tr('A file manager for your home server and its disks.')}</p>
            </div>
          </div>
          {a ? (
            <Rows
              className="mt-4"
              rows={[
                [tr('Version'), a.version.split('+')[0]],
                [tr('Commit'), a.commit && <code className="text-accent">{a.commit}</code>],
                [tr('Built'), a.built && formatDate(a.built)],
                [tr('Running for'), tr('{time}, since {date}', { time: duration((Date.now() - new Date(a.started).getTime()) / 1000), date: formatDate(a.started) })],
                [tr('Server'), `Go ${a.goVersion.replace(/^go/, '')} · ${a.platform}`],
                [tr('Web app'), tr('React {webVersion} · built with Vite', { webVersion: webVersion('react') })],
                [tr('Licence'), <a href={LICENCE} target="_blank" rel="noreferrer" className="text-accent hover:underline">{tr('GNU AGPL, version 3 or later')}</a>],
                [tr('Source code'), <a href={SOURCE} target="_blank" rel="noreferrer" className="text-accent hover:underline">{SOURCE.replace('https://github.com/', '')}</a>],
                [tr('Contact'), <a href="mailto:ola@gatoserio.com" className="text-accent hover:underline">ola@gatoserio.com</a>],
              ]}
            />
          ) : (
            <Spinner className="mt-4" />
          )}
          {!partOf(user) && (
            <Link to="/whats-new" className="mt-4 flex items-center gap-3 rounded-control bg-lift/50 p-3 hover:bg-lift">
              <Sparkles className="h-4 w-4 text-accent" />
              <span className="flex-1 text-read">{tr('What’s new: every release and what changed')}</span>
              <ChevronRight className="h-4 w-4 text-faint" />
            </Link>
          )}
        </Card>

        {user.role === 'admin' && (sys.data ? <SystemCards s={sys.data} /> : sys.isError ? <Card>{tr('Couldn’t read the system information.')}</Card> : <Spinner />)}

        {a && (
          <Card title={tr('Made with')}>
            <p className="mb-3 text-read text-faint">
              {tr('Browsy stands on these open-source libraries. Thumbnails and previews also use libvips, ffmpeg and poppler, and disk health uses smartmontools.')}
            </p>
            <details className="group">
              <summary className="cursor-pointer text-read text-accent">{tr('Server: {n} Go modules', { n: a.deps.length })}</summary>
              <DepList deps={a.deps.map((d) => ({ name: d.path, version: d.version }))} />
            </details>
            <details className="group mt-2">
              <summary className="cursor-pointer text-read text-accent">{tr('Web app: {n} packages', { n: __WEB_DEPS__.length })}</summary>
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
        <Card title={tr('The machine')}>
          <Rows
            rows={[
              ['CPU', s.cpu.model || tr('Unknown')],
              [tr('Cores'), s.cpu.threads && s.cpu.threads !== s.cpu.cores ? tr('{part} of {all}', { part: `${s.cpu.cores}`, all: `${s.cpu.threads}` }) : String(s.cpu.cores)],
              [tr('Clock'), [s.cpu.mhz && tr('{mhz} MHz now', { mhz: Math.round(s.cpu.mhz) }), s.cpu.maxMhz && tr('{maxMhz} GHz max', { maxMhz: digits(s.cpu.maxMhz / 1000, 2) })].filter(Boolean).join(' · ')],
              [tr('CPU use'), <Meter key="cpu" value={s.cpu.usage} label={pct(s.cpu.usage)} />],
              [tr('Load'), s.cpu.load.map((l) => digits(l, 2)).join(' · ') + tr(' (1, 5, 15 min)')],
              [tr('Temperature'), s.cpu.temp ? `${Math.round(s.cpu.temp)} °C` : ''],
              [tr('Memory'), <Meter key="mem" value={(100 * used) / s.memory.total} label={tr('{size} of {size2}', { size: formatBytes(used), size2: formatBytes(s.memory.total) })} />],
              [tr('Cache'), formatBytes(s.memory.cached)],
              [tr('Swap'), s.memory.swapTotal ? tr('{part} of {all}', { part: `${formatBytes(s.memory.swapTotal - s.memory.swapFree)}`, all: `${formatBytes(s.memory.swapTotal)}` }) : tr('None')],
              [tr('Memory limit'), s.memory.limit ? tr("{size} for Browsy's container", { size: formatBytes(s.memory.limit) }) : ''],
              [tr('Kernel'), tr('Linux {kernel} · {arch}', { kernel: s.host.kernel, arch: s.host.arch })],
              [tr('Container'), s.host.container ? tr('Docker{x}', { x: s.host.imageOs ? ` · ${s.host.imageOs}` : '' }) : tr('No')],
              [tr('Up for'), duration(s.host.uptime)],
            ]}
          />
        </Card>
        <Card title={tr('Browsy right now')}>
          <Rows
            rows={[
              [tr('Memory'), `${formatBytes(s.process.rss)} · ${tr('peak {size}', { size: formatBytes(s.process.peakRss) })}`],
              ['CPU', tr('{cpu} of one core · {time} in all', { cpu: pct(s.process.cpu), time: duration(s.process.cpuSeconds) })],
              [tr('Requests open'), num(t.now)],
              [tr('Threads'), num(s.process.threads)],
              [tr('Goroutines'), num(s.process.goroutines)],
              [tr('Open files'), num(s.process.openFiles)],
              [tr('Go heap'), formatBytes(s.process.heap)],
              [tr('Go runtime holds'), formatBytes(s.process.goSys)],
              [tr('Garbage collections'), tr('{gcRuns} · {gcPauseNs} ms paused in all', { gcRuns: num(s.process.gcRuns), gcPauseNs: digits(s.process.gcPauseNs / 1e6, 1) })],
              ['GOMAXPROCS', String(s.process.maxProcs)],
              [tr('Process'), `PID ${s.process.pid}`],
            ]}
          />
        </Card>
      </div>

      <Card title={tr('Records')}>
        <div className="overflow-x-auto">
          <table className="w-full text-read">
            <thead>
              <tr className="text-left text-side text-faint">
                <th className="py-2 pr-4 font-medium" />
                <th className="py-2 pr-4 font-medium">{tr('Since start')}</th>
                <th className="py-2 font-medium">{tr('All time, since {since}', { since: unixShort(t.all.since) })}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-lift">
              <RecordRow label={tr('Fastest download')} pick={(r) => r.download} fmt={(r) => `${speed(r.value)} · ${formatBytes(r.size ?? 0)}`} s={t} />
              <RecordRow label={tr('Fastest upload')} pick={(r) => r.upload} fmt={(r) => `${speed(r.value)} · ${formatBytes(r.size ?? 0)}`} s={t} />
              <RecordRow label={tr('Busiest second')} pick={(r) => r.perSecond} fmt={(r) => tr('{value} requests', { value: num(r.value) })} s={t} />
              <RecordRow label={tr('Most at once')} pick={(r) => r.concurrent} fmt={(r) => num(r.value)} s={t} />
              <RecordRow label={tr('Highest memory')} pick={(r) => r.memory} fmt={(r) => formatBytes(r.value)} s={t} />
              <TotalRow label={tr('Requests')} v={(x) => num(x.requests)} s={t} />
              <TotalRow label={tr('Sent')} v={(x) => formatBytes(x.sent)} s={t} />
              <TotalRow label={tr('Received')} v={(x) => formatBytes(x.received)} s={t} />
            </tbody>
          </table>
        </div>
        <p className="mt-3 text-side text-faint">
          {tr('Speeds count transfers of 4 MB or more, from the first byte to the last, as Browsy sees them. The container’s network has received {size} and sent {size2} since it started.', { size: formatBytes(s.network.received), size2: formatBytes(s.network.sent) })}
        </p>
      </Card>

      <Card title={tr('What Browsy keeps')}>
        <Rows
          rows={[
            [tr('Indexed'), tr('{files} and {folders} · {size}', { files: count(s.data.files, 'file'), folders: count(s.data.folders, 'folder'), size: formatBytes(s.data.indexed) })],
            [tr('Database'), formatBytes(s.data.database)],
            [tr('Thumbnails'), `${num(s.data.thumbFiles)} · ${formatBytes(s.data.thumbnails)}`],
          ]}
        />
        {s.data.disks.length > 0 && (
          <table className="mt-3 w-full text-read">
            <thead>
              <tr className="text-left text-side text-faint">
                <th className="py-2 pr-4 font-medium">{tr('Disk')}</th>
                <th className="py-2 pr-4 text-right font-medium">{tr('Files')}</th>
                <th className="py-2 text-right font-medium">{tr('Size')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-lift">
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
            <div key={key} className="rounded-control bg-ground p-3">
              <div className="text-lg font-semibold tabular-nums">{num(s.data.counts[key] ?? 0)}</div>
              <div className="text-side text-faint">{label}</div>
            </div>
          ))}
        </div>
      </Card>
    </>
  )
}

const COUNTS: [string, string][] = [
  ['users', tr('People')],
  ['groups', tr('Groups')],
  ['shares', tr('Share links')],
  ['appPasswords', tr('App passwords')],
  ['favorites', tr('Favorites')],
  ['versions', tr('File versions')],
  ['trash', tr('Items in trash')],
  ['hashes', tr('Files hashed')],
  ['imageHashes', tr('Photos compared')],
  ['contentDocs', tr('Documents read for search')],
  ['jobs', tr('Jobs run')],
  ['auditEntries', tr('Admin log entries')],
]

function RecordRow({ label, pick, fmt, s }: { label: string; pick: (r: StatRecords) => StatRecord; fmt: (r: StatRecord) => string; s: SystemInfo['traffic'] }) {
  const cell = (r: StatRecord) =>
    r.value > 0 ? (
      <>
        <span className="tabular-nums">{fmt(r)}</span>
        {r.at && <span className="block text-side text-faint">{unixShort(r.at)}</span>}
      </>
    ) : (
      <span className="text-faint">{tr('None yet')}</span>
    )
  return (
    <tr>
      <td className="py-2 pr-4 text-faint">{label}</td>
      <td className="py-2 pr-4">{cell(pick(s.sinceStartRecords))}</td>
      <td className="py-2">{cell(pick(s.all.records))}</td>
    </tr>
  )
}

function TotalRow({ label, v, s }: { label: string; v: (t: SystemInfo['traffic']['sinceStart']) => string; s: SystemInfo['traffic'] }) {
  return (
    <tr>
      <td className="py-2 pr-4 text-faint">{label}</td>
      <td className="py-2 pr-4 tabular-nums">{v(s.sinceStart)}</td>
      <td className="py-2 tabular-nums">{v(s.all.totals)}</td>
    </tr>
  )
}

function Card({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="rounded-card bg-raised p-4">
      {title && <h2 className="mb-3 text-base font-semibold text-ink">{title}</h2>}
      {children}
    </section>
  )
}

function Rows({ rows, className }: { rows: [string, ReactNode][]; className?: string }) {
  return (
    <dl className={cx('grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-4 gap-y-1.5 text-read', className)}>
      {rows
        .filter(([, v]) => v !== '' && v !== undefined && v !== null && v !== false)
        .map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-faint">{k}</dt>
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
      <span className="h-2 w-24 shrink-0 overflow-hidden rounded-full bg-lift">
        <span className={cx('block h-full rounded-full', v > 85 ? 'bg-bad' : v > 60 ? 'bg-warn' : 'bg-accent')} style={{ width: `${v}%` }} />
      </span>
      <span className="tabular-nums">{label}</span>
    </span>
  )
}

function DepList({ deps }: { deps: { name: string; version: string }[] }) {
  return (
    <ul className="mt-2 grid gap-x-4 gap-y-0.5 text-side sm:grid-cols-2">
      {[...deps]
        .sort((a, b) => a.name.localeCompare(b.name))
        .map((d) => (
          <li key={d.name} className="flex min-w-0 gap-2">
            <span className="truncate text-soft">{d.name}</span>
            <span className="shrink-0 text-faint">{d.version}</span>
          </li>
        ))}
    </ul>
  )
}
