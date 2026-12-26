import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronLeft, ChevronRight, File, Folder, FolderOpen, RefreshCw, Search as SearchIcon, Thermometer } from 'lucide-react'
import { api, type Disk, type HealthReport, type User } from '../api'
import { formatBytes, formatDate, parentOf } from '../lib/format'
import PageHeader from '../components/PageHeader'
import HealthBadge from '../components/HealthBadge'
import CapacityBar from '../components/CapacityBar'
import DiskIcon, { TypeLabel } from '../components/DiskIcon'
import MountControls, { UnknownDisks } from '../components/MountControls'
import { TYPE_LABEL, diskType, groupDisks, isDrive, isFolder, spaceText } from '../lib/disks'
import { BarList, COLORS, LegendKey, LineChart, Treemap, type Tile } from '../components/charts'
import { Button, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { filesUrl } from './Browser'
import { SectorTrends, StorageByType } from '../components/DiskCare'

// ---- overview ----

export function DisksOverview({ user }: { user: User }) {
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks, refetchInterval: 60_000 })
  return (
    <div>
      <PageHeader title="Disk health & space" />
      <div className="mx-auto max-w-5xl p-4 xl:max-w-none xl:px-6">
        {disks.isLoading && <Spinner />}
        {disks.isError && <p className="text-red-400">{errorText(disks.error)}</p>}
        {user.role === 'admin' && <UnknownDisks />}
        {groupDisks(disks.data ?? []).map(([title, list]) => (
          <section key={title} className="mb-6">
            <h2 className="mb-3 text-sm font-medium uppercase tracking-wide text-slate-400">{title}</h2>
            <ul className="grid gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
              {list.map((d) => (
                <li key={d.name}>
                  <Link to={`/disks/${encodeURIComponent(d.name)}`} className="block rounded-xl border border-slate-800 bg-slate-900 p-4 hover:border-slate-600">
                    <div className="flex items-center gap-3">
                      <DiskIcon disk={d} className="h-6 w-6" />
                      <span className="min-w-0 flex-1 truncate font-medium">{d.name}</span>
                      {!isDrive(d) ? (
                        <TypeLabel disk={d} />
                      ) : d.health ? (
                        <HealthBadge status={d.health.status} asleep={d.health.asleep} />
                      ) : (
                        <span className="text-xs text-slate-500">Not checked yet</span>
                      )}
                    </div>
                    {!isFolder(d) && <CapacityBar disk={d} className="mt-3" />}
                    <div className="mt-2 flex items-center gap-3 text-xs text-slate-400">
                      <span className="flex-1">{spaceText(d)}</span>
                      {d.health?.tempC != null && (
                        <span className="inline-flex items-center gap-0.5">
                          <Thermometer className="h-3.5 w-3.5" />
                          {d.health.tempC} °C
                        </span>
                      )}
                    </div>
                    {d.health && d.health.problems.length > 0 && (
                      <ul className="mt-2 list-disc space-y-0.5 pl-5 text-xs text-slate-300">
                        {d.health.problems.slice(0, 3).map((p) => (
                          <li key={p}>{p}</li>
                        ))}
                      </ul>
                    )}
                  </Link>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </div>
  )
}

// An empty folder nothing is mounted at, such as one an old mount in the
// compose file left behind: admins can take it off the list.
function ForgetFolder({ disk }: { disk: string }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const navigate = useNavigate()
  const forget = async () => {
    const ok = await dialogs.confirm({
      title: `Remove “${disk}” from the list?`,
      message: 'Only for an empty folder that nothing is mounted at any more, such as one left behind by an old mount. If a disk is mounted there again, it comes back.',
      confirm: 'Remove',
    })
    if (!ok) return
    try {
      await api.forgetDisk(disk)
      toast(`“${disk}” removed from the list`)
      qc.invalidateQueries({ queryKey: ['disks'] })
      navigate('/disks')
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  return (
    <div className="mx-auto max-w-4xl px-4 pt-4 xl:max-w-none xl:px-6 xl:max-w-none xl:px-6">
      <div className="flex flex-wrap items-center gap-3 rounded-xl border border-slate-800 bg-slate-900 p-4 text-sm">
        <p className="min-w-0 flex-1 text-slate-400">Nothing is mounted here. If this folder is left over from an old mount, you can take it off the list.</p>
        <Button onClick={forget}>Remove from list</Button>
      </div>
    </div>
  )
}

// ---- one disk ----

export function DiskDetail({ user }: { user: User }) {
  const { disk = '' } = useParams()
  const [params, setParams] = useSearchParams()
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const d = disks.data?.find((x) => x.name === disk)
  // A folder's drive is the host's: no health of its own.
  const tabs = d && isFolder(d) ? (['space'] as const) : (['health', 'space'] as const)
  const tab = params.get('tab') === 'space' || tabs.length === 1 ? 'space' : 'health'
  const setTab = (t: string) => setParams(t === 'health' ? {} : { tab: t }, { replace: true })

  return (
    <div>
      <PageHeader title={disk}>
        {d?.mounted && (
          <Link to={filesUrl(disk, '')} className="inline-flex min-h-10 items-center gap-2 rounded-lg bg-slate-800 px-3 text-sm hover:bg-slate-700">
            <FolderOpen className="h-4 w-4" /> <span className="max-sm:hidden">Browse</span>
          </Link>
        )}
      </PageHeader>
      <div className="flex gap-1 border-b border-slate-800 px-4">
        <Link to="/disks" className="-ml-2 mr-1 flex min-w-10 items-center justify-center text-slate-400 hover:text-slate-50" aria-label="All disks">
          <ChevronLeft className="h-5 w-5" />
        </Link>
        {d && (
          <span className="mr-2 flex items-center gap-1.5 text-xs text-slate-400" title={d.source}>
            <DiskIcon disk={d} className="h-4 w-4" /> {TYPE_LABEL[diskType(d)]}
          </span>
        )}
        {tabs.map((t) => (
          <button
            key={t}
            onClick={() => setTab(t)}
            className={cx('border-b-2 px-3 py-2 text-sm', tab === t ? 'border-sky-500 text-slate-50' : 'border-transparent text-slate-400')}
          >
            {t === 'health' ? 'Health' : 'Space'}
          </button>
        ))}
      </div>
      {user.role === 'admin' && <MountControls disk={disk} />}
      {user.role === 'admin' && d && !d.mounted && diskType(d) !== 'space' && <ForgetFolder disk={disk} />}
      {tab === 'health' ? <HealthTab disk={disk} info={d} user={user} /> : <SpaceTab disk={disk} mounted={!!d?.mounted} />}
    </div>
  )
}

const RANGES: [number, string][] = [
  [7, '7 days'],
  [30, '30 days'],
  [90, '90 days'],
  [365, '1 year'],
]

function HealthTab({ disk, info, user }: { disk: string; info?: Disk; user: User }) {
  const [days, setDays] = useState(30)
  const q = useQuery({ queryKey: ['health', disk, days], queryFn: () => api.diskHealth(disk, days), placeholderData: (p) => p })
  const qc = useQueryClient()
  const toast = useToast()
  const [checking, setChecking] = useState(false)
  const isAdmin = user.role === 'admin'

  const checkNow = async () => {
    setChecking(true)
    try {
      await api.checkHealth()
      await Promise.all([qc.invalidateQueries({ queryKey: ['health'] }), qc.invalidateQueries({ queryKey: ['disks'] })])
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setChecking(false)
    }
  }
  const selfTest = async (kind: 'short' | 'long') => {
    try {
      const r = await api.selfTest(disk, kind)
      toast(r.message)
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  const usagePts = useMemo(() => (q.data?.usage ?? []).map((u) => ({ x: Date.parse(u.day + 'T12:00:00Z'), y: u.used })), [q.data])
  // Hourly readings for a week or less; the daily maximum for longer ranges.
  const tempPts = useMemo(() => {
    const raw = (q.data?.health ?? []).filter((h) => h.temp != null).map((h) => ({ x: h.at * 1000, y: h.temp as number }))
    if (days <= 7) return raw
    const byDay = new Map<string, { x: number; y: number }>()
    for (const p of raw) {
      const d = new Date(p.x).toDateString()
      const cur = byDay.get(d)
      if (!cur || p.y > cur.y) byDay.set(d, { x: new Date(d).getTime() + 43200000, y: p.y })
    }
    return [...byDay.values()]
  }, [q.data, days])
  const forecast = useMemo(() => fullIn(q.data?.usage ?? []), [q.data])

  if (q.isLoading) return <Spinner className="m-8" />
  if (q.isError) return <p className="p-4 text-red-400">{errorText(q.error)}</p>
  const r = q.data?.report
  const dayFmt = (x: number) => new Date(x).toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
  const timeFmt = (x: number) => new Date(x).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })

  return (
    <div className={cx('mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6', q.isPlaceholderData && 'opacity-60')}>
      {info && !isDrive(info) ? (
        <section className="rounded-xl border border-slate-800 bg-slate-900 p-4 text-sm text-slate-400">
          This is a network share: its health is up to the machine that serves it. Browsy watches whether it is connected and how full it gets.
          {info.source && <p className="mt-2 text-xs text-slate-500">Share: {info.source}</p>}
        </section>
      ) : (
        <StatusCard report={r} interval={q.data?.interval ?? 60}>
          {isAdmin && (
            <div className="flex flex-wrap gap-2">
              <Button onClick={checkNow} busy={checking}>
                <RefreshCw className="h-4 w-4" /> Check now
              </Button>
              {r && (r.status === 'ok' || r.status === 'warning' || r.status === 'failing') && r.protocol !== 'NVMe' && (
                <>
                  <Button variant="ghost" onClick={() => selfTest('short')}>
                    Short self-test
                  </Button>
                  <Button variant="ghost" onClick={() => selfTest('long')}>
                    Long self-test
                  </Button>
                </>
              )}
            </div>
          )}
        </StatusCard>
      )}

      {r && (r.passed !== undefined || r.attrs?.length || r.nvme) && <Facts r={r} isAdmin={isAdmin} />}

      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm text-slate-400">History</span>
        {RANGES.map(([v, l]) => (
          <button
            key={v}
            onClick={() => setDays(v)}
            className={cx('rounded-full border px-3 py-1 text-sm', days === v ? 'border-sky-500 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-300')}
          >
            {l}
          </button>
        ))}
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card title="Used space" subtitle={forecast ?? (info?.mounted ? `${formatBytes(info.usedBytes)} of ${formatBytes(info.totalBytes)}` : undefined)}>
          <LineChart points={usagePts} label="Used space" yFormat={formatBytes} xFormat={dayFmt} />
        </Card>
        {(!info || isDrive(info)) && (
          <Card title="Temperature" subtitle={tempPts.length ? (days <= 7 ? 'Hourly readings' : 'Daily maximum') : 'No temperature readings yet'}>
            {tempPts.length > 0 && (
              <LineChart points={tempPts} label="Temperature" yFormat={(v) => `${Math.round(v)} °C`} xFormat={days <= 7 ? timeFmt : dayFmt} zeroBased={false} />
            )}
          </Card>
        )}
      </div>

      {(!info || isDrive(info)) && <SectorTrends health={q.data?.health ?? []} trends={q.data?.trends ?? []} days={days} dayFmt={dayFmt} timeFmt={timeFmt} />}

      {r?.attrs && r.attrs.length > 0 && <AttrTable report={r} />}
    </div>
  )
}

function StatusCard({ report: r, interval, children }: { report: HealthReport | null | undefined; interval: number; children?: React.ReactNode }) {
  return (
    <section className="rounded-xl border border-slate-800 bg-slate-900 p-4">
      <div className="flex flex-wrap items-center gap-3">
        {r ? <HealthBadge status={r.status} asleep={r.asleep} className="text-base" /> : <span className="text-slate-400">Not checked yet</span>}
        <span className="flex-1 text-xs text-slate-500">
          {r && `Checked ${formatDate(r.checkedAt)}`}
          {r?.dataFrom && ` · SMART data from ${formatDate(r.dataFrom)}`}
          {interval > 0 ? ` · every ${interval >= 60 ? `${interval / 60} h` : `${interval} min`}` : ' · automatic checks are off'}
        </span>
      </div>
      {r && r.problems.length > 0 && (
        <ul className="mt-3 list-disc space-y-1 pl-5 text-sm text-slate-200">
          {r.problems.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
      {r?.status === 'ok' && <p className="mt-2 text-sm text-slate-400">No warning signs in the SMART data.</p>}
      {r?.note && <p className="mt-2 text-sm text-slate-400">{r.note}</p>}
      {children && <div className="mt-3">{children}</div>}
    </section>
  )
}

function Facts({ r, isAdmin }: { r: HealthReport; isAdmin: boolean }) {
  const facts: [string, string][] = []
  if (r.model) facts.push(['Model', r.model])
  if (isAdmin && r.serial) facts.push(['Serial', r.serial])
  if (r.capacity) facts.push(['Capacity', formatBytes(r.capacity)])
  facts.push(['Type', r.protocol === 'NVMe' ? 'NVMe SSD' : r.rotational ? 'Hard disk' : 'SSD'])
  if (r.tempC != null) facts.push(['Temperature', `${r.tempC} °C`])
  if (r.powerOnHours != null) facts.push(['Powered on', duration(r.powerOnHours)])
  if (r.powerCycles != null) facts.push(['Power cycles', r.powerCycles.toLocaleString()])
  if (r.nvme) {
    facts.push(['Life used', `${r.nvme.percentUsed}%`])
    facts.push(['Spare blocks', `${r.nvme.availableSpare}%`])
    facts.push(['Written', formatBytes(r.nvme.dataUnitsWritten * 512000)])
    facts.push(['Media errors', String(r.nvme.mediaErrors)])
    facts.push(['Unsafe shutdowns', r.nvme.unsafeShutdowns.toLocaleString()])
  }
  if (r.lastSelfTest) facts.push(['Last self-test', r.lastSelfTest])
  if (r.selfTestRunning) facts.push(['Self-test', r.selfTestRunning])
  if (isAdmin && r.firmware) facts.push(['Firmware', r.firmware])
  if (isAdmin && r.device) facts.push(['Device', r.device])
  return (
    <dl className="grid grid-cols-2 overflow-hidden rounded-xl border border-slate-800 bg-slate-900 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-6">
      {facts.map(([k, v]) => (
        <div key={k} className="-mt-px -ml-px border-t border-l border-slate-800 p-3">
          <dt className="text-xs text-slate-400">{k}</dt>
          <dd className="mt-0.5 truncate text-sm font-semibold text-slate-100" title={v}>
            {v}
          </dd>
        </div>
      ))}
    </dl>
  )
}

function AttrTable({ report }: { report: HealthReport }) {
  const [all, setAll] = useState(false)
  const rows = (report.attrs ?? []).filter((a) => all || a.watch)
  return (
    <Card title="SMART attributes" subtitle={all ? 'All attributes' : 'The ones that predict failure'}>
      <div className="overflow-x-auto">
        <table className="w-full text-sm tabular-nums">
          <thead className="text-left text-xs text-slate-400">
            <tr>
              <th className="py-1 pr-2 font-normal">ID</th>
              <th className="py-1 pr-2 font-normal">Attribute</th>
              <th className="py-1 pr-2 text-right font-normal">Raw</th>
              <th className="py-1 pr-2 text-right font-normal" title="Normalized value / worst / failure threshold">Value</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((a) => {
              const bad = (a.thresh > 0 && a.value <= a.thresh) || (a.watch && a.raw > 0 && a.id !== 199)
              return (
                <tr key={a.id} className="border-t border-slate-800">
                  <td className="py-1.5 pr-2 text-slate-500">{a.id}</td>
                  <td className="py-1.5 pr-2">{a.name}</td>
                  <td className={cx('py-1.5 pr-2 text-right', bad ? 'font-semibold text-amber-300' : 'text-slate-200')}>
                    {a.rawText || a.raw}
                    {bad && <span className="sr-only"> (warning)</span>}
                  </td>
                  <td className="py-1.5 pr-2 text-right whitespace-nowrap text-slate-400">
                    {a.value} / {a.worst} / {a.thresh}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <button onClick={() => setAll(!all)} className="mt-2 text-xs text-sky-400 hover:underline">
        {all ? 'Show only the important ones' : `Show all ${report.attrs?.length} attributes`}
      </button>
    </Card>
  )
}

function Card({ title, subtitle, children }: { title: string; subtitle?: string; children?: React.ReactNode }) {
  return (
    <section className="rounded-xl border border-slate-800 bg-slate-900 p-4">
      <h2 className="text-sm font-semibold">{title}</h2>
      {subtitle && <p className="text-xs text-slate-400">{subtitle}</p>}
      {children && <div className="mt-3">{children}</div>}
    </section>
  )
}

function duration(hours: number) {
  const days = hours / 24
  if (days >= 365) return `${(days / 365).toFixed(1)} years`
  if (days >= 2) return `${Math.round(days)} days`
  return `${hours} hours`
}

// "Full in about N months" from a linear fit over the samples, if the disk is filling up.
function fullIn(usage: { day: string; used: number; total: number }[]): string | null {
  if (usage.length < 7) return null
  const xs = usage.map((u) => Date.parse(u.day) / 86400000)
  const ys = usage.map((u) => u.used)
  const n = xs.length
  const mx = xs.reduce((a, b) => a + b) / n
  const my = ys.reduce((a, b) => a + b) / n
  let num = 0
  let den = 0
  for (let i = 0; i < n; i++) {
    num += (xs[i] - mx) * (ys[i] - my)
    den += (xs[i] - mx) ** 2
  }
  const perDay = den ? num / den : 0
  const last = usage[n - 1]
  if (perDay <= 0) return 'Not growing over this period'
  const daysLeft = (last.total - last.used) / perDay
  const rate = `Growing ${formatBytes(perDay * 30)} a month`
  if (daysLeft > 365 * 5) return `${rate}; full in more than 5 years`
  if (daysLeft > 60) return `${rate}; full in about ${Math.round(daysLeft / 30)} months`
  return `${rate}; full in about ${Math.max(1, Math.round(daysLeft))} days`
}

// ---- space ----

function SpaceTab({ disk, mounted }: { disk: string; mounted: boolean }) {
  const [params, setParams] = useSearchParams()
  const path = params.get('path') ?? ''
  const navigate = useNavigate()
  const q = useQuery({ queryKey: ['usage', disk, path], queryFn: () => api.diskUsage(disk, path), placeholderData: (p) => p })
  const go = (p: string) => setParams(p ? { tab: 'space', path: p } : { tab: 'space' })

  const tiles: Tile[] = useMemo(() => {
    const u = q.data
    if (!u) return []
    const t: Tile[] = u.children.map((c) => {
      const full = path ? `${path}/${c.name}` : c.name
      return {
        key: c.name,
        label: c.name,
        value: c.size,
        color: c.isDir ? COLORS.series : COLORS.files,
        detail: c.isDir ? `${formatBytes(c.size)} · ${c.files.toLocaleString()} files` : formatBytes(c.size),
        onClick: c.isDir ? () => go(full) : mounted ? () => navigate(`${filesUrl(disk, path)}?view=${encodeURIComponent(c.name)}`) : undefined,
      }
    })
    if (u.others && u.others.size > 0) {
      t.push({ key: '\u0000others', label: 'Everything else', value: u.others.size, color: COLORS.rest, detail: `${formatBytes(u.others.size)} · ${u.others.files.toLocaleString()} files` })
    }
    return t
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q.data, path, mounted])

  const crumbs = path ? path.split('/') : []
  return (
    <div className={cx('mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6', q.isPlaceholderData && 'opacity-60')}>
      <nav className="flex flex-wrap items-center gap-1 text-sm" aria-label="Folder">
        <button onClick={() => go('')} className={cx('rounded px-1.5 py-0.5 hover:bg-slate-800', !path && 'font-semibold')}>
          {disk}
        </button>
        {crumbs.map((c, i) => (
          <span key={i} className="flex items-center gap-1">
            <ChevronRight className="h-4 w-4 text-slate-600" />
            <button onClick={() => go(crumbs.slice(0, i + 1).join('/'))} className={cx('rounded px-1.5 py-0.5 hover:bg-slate-800', i === crumbs.length - 1 && 'font-semibold')}>
              {c}
            </button>
          </span>
        ))}
      </nav>

      {!path && <StorageByType disk={disk} />}
      {q.isLoading && <Spinner />}
      {q.isError && <p className="text-red-400">{errorText(q.error)}</p>}
      {q.data && (
        <>
          <div className="flex flex-wrap items-end gap-x-6 gap-y-2">
            <div>
              <p className="text-xs text-slate-400">In this folder</p>
              <p className="text-2xl font-semibold">{formatBytes(q.data.total.size)}</p>
            </div>
            <p className="pb-1 text-sm text-slate-400">
              {q.data.total.files.toLocaleString()} files in {q.data.total.dirs.toLocaleString()} folders
            </p>
            <div className="ml-auto flex gap-2">
              {path && (
                <Button variant="ghost" onClick={() => go(parentOf(path))}>
                  <ChevronLeft className="h-4 w-4" /> Up
                </Button>
              )}
              {mounted && (
                <Link to={filesUrl(disk, path)} className="inline-flex min-h-10 items-center gap-2 rounded-lg bg-slate-800 px-3 text-sm hover:bg-slate-700">
                  <FolderOpen className="h-4 w-4" /> Open folder
                </Link>
              )}
            </div>
          </div>
          {!q.data.indexed && <p className="text-sm text-amber-300">The first index scan of this disk has not finished; sizes are still growing.</p>}
          {tiles.length === 0 ? (
            <p className="text-sm text-slate-400">This folder is empty.</p>
          ) : (
            <section className="rounded-xl border border-slate-800 bg-slate-900 p-3">
              <Treemap
                tiles={tiles}
                legend={
                  <>
                    <LegendKey color={COLORS.series} label="Folder (click to open)" />
                    <LegendKey color={COLORS.files} label="File" />
                    {q.data.others && <LegendKey color={COLORS.rest} label="Smaller items" />}
                  </>
                }
              />
            </section>
          )}
          <div className="grid gap-4 lg:grid-cols-2">
            {q.data.kinds.length > 0 && (
              <Card title="By type">
                <BarList
                  rows={q.data.kinds.map((k) => ({
                    key: k.kind,
                    label: KIND_LABEL[k.kind] ?? k.kind,
                    value: k.size,
                    display: formatBytes(k.size),
                    title: `${k.files.toLocaleString()} files`,
                  }))}
                />
              </Card>
            )}
            <Card title="Largest items here">
              <ol className="space-y-1 text-sm">
                {q.data.children.slice(0, 10).map((c) => (
                  <li key={c.name} className="flex items-center gap-2">
                    {c.isDir ? <Folder className="h-4 w-4 shrink-0 text-slate-400" /> : <File className="h-4 w-4 shrink-0 text-slate-500" />}
                    <span className="min-w-0 flex-1 truncate" title={c.name}>
                      {c.name}
                    </span>
                    <span className="shrink-0 text-slate-400 tabular-nums">{formatBytes(c.size)}</span>
                  </li>
                ))}
              </ol>
              <Link to={`/search?disk=${encodeURIComponent(disk)}&sort=-size`} className="mt-3 inline-flex items-center gap-1 text-xs text-sky-400 hover:underline">
                <SearchIcon className="h-3.5 w-3.5" /> Largest files on the whole disk
              </Link>
            </Card>
          </div>
        </>
      )}
    </div>
  )
}

const KIND_LABEL: Record<string, string> = {
  image: 'Images',
  video: 'Videos',
  audio: 'Audio',
  pdf: 'PDFs',
  text: 'Text',
  archive: 'Archives',
  other: 'Other',
}
