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
import { Chips } from '../components/Choice'
import { count } from '../lib/counts'
import { digits, locale, tr, trServer, trn } from '../lib/i18n'

// ---- overview ----

export function DisksOverview({ user }: { user: User }) {
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks, refetchInterval: 60_000 })
  return (
    <div>
      <PageHeader title={tr('Disk health & space')} />
      <div className="mx-auto max-w-5xl p-4 xl:max-w-none xl:px-6">
        {disks.isLoading && <Spinner />}
        {disks.isError && <p className="text-bad">{errorText(disks.error)}</p>}
        {user.role === 'admin' && <UnknownDisks />}
        {groupDisks(disks.data ?? []).map(([title, list]) => (
          <section key={title} className="mb-6">
            <h2 className="mb-3 text-base font-semibold text-ink">{title}</h2>
            <ul className="grid gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
              {list.map((d) => (
                <li key={d.name}>
                  <Link to={`/disks/${encodeURIComponent(d.name)}`} className="block rounded-card bg-raised p-4 hover:bg-lift">
                    <div className="flex items-center gap-3">
                      <DiskIcon disk={d} className="h-6 w-6" />
                      <span className="min-w-0 flex-1 truncate font-medium">{d.name}</span>
                      {!isDrive(d) ? (
                        <TypeLabel disk={d} />
                      ) : d.health ? (
                        <HealthBadge status={d.health.status} asleep={d.health.asleep} />
                      ) : (
                        <span className="text-side text-faint">{tr('Not checked yet')}</span>
                      )}
                    </div>
                    {!isFolder(d) && <CapacityBar disk={d} className="mt-3" />}
                    <div className="mt-2 flex items-center gap-3 text-side text-faint">
                      <span className="flex-1">{spaceText(d)}</span>
                      {d.health?.tempC != null && (
                        <span className="inline-flex items-center gap-0.5">
                          <Thermometer className="h-3.5 w-3.5" />
                          {d.health.tempC} °C
                        </span>
                      )}
                    </div>
                    {d.health && d.health.problems.length > 0 && (
                      <ul className="mt-2 list-disc space-y-0.5 pl-5 text-side text-soft">
                        {d.health.problems.slice(0, 3).map((p) => (
                          <li key={p}>{trServer(p)}</li>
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
      title: tr('Remove “{disk}” from the list?', { disk }),
      message: tr('Only for an empty folder that nothing is mounted at any more, such as one left behind by an old mount. If a disk is mounted there again, it comes back.'),
      confirm: tr('Remove'),
    })
    if (!ok) return
    try {
      await api.forgetDisk(disk)
      toast(tr('“{disk}” removed from the list', { disk }))
      qc.invalidateQueries({ queryKey: ['disks'] })
      navigate('/disks')
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  return (
    <div className="mx-auto max-w-4xl px-4 pt-4 xl:max-w-none xl:px-6">
      <div className="flex flex-wrap items-center gap-3 rounded-card bg-raised p-4 text-read">
        <p className="min-w-0 flex-1 text-faint">{tr('Nothing is mounted here. If this folder is left over from an old mount, you can take it off the list.')}</p>
        <Button onClick={forget}>{tr('Remove from list')}</Button>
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
          <Link to={filesUrl(disk, '')} className="inline-flex min-h-10 items-center gap-2 rounded-control bg-lift px-3 text-read hover:bg-edge">
            <FolderOpen className="h-4 w-4" /> <span className="max-sm:hidden">{tr('Browse')}</span>
          </Link>
        )}
      </PageHeader>
      <div className="flex gap-1 border-b border-lift px-4">
        <Link to="/disks" className="-ml-2 mr-1 flex min-w-10 items-center justify-center text-faint hover:text-ink" aria-label={tr('All disks')}>
          <ChevronLeft className="h-5 w-5" />
        </Link>
        {d && (
          <span className="mr-2 flex items-center gap-1.5 text-side text-faint" title={d.source}>
            <DiskIcon disk={d} className="h-4 w-4" /> {TYPE_LABEL[diskType(d)]}
          </span>
        )}
        {tabs.map((t) => (
          <button
            key={t}
            onClick={() => setTab(t)}
            className={cx('border-b-2 px-3 py-2 text-read', tab === t ? 'border-accent text-ink' : 'border-transparent text-faint')}
          >
            {t === 'health' ? tr('Health') : tr('Space')}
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
  [7, tr('7 days')],
  [30, tr('30 days')],
  [90, tr('90 days')],
  [365, tr('1 year')],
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
      toast(trServer(r.message))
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
  if (q.isError) return <p className="p-4 text-bad">{errorText(q.error)}</p>
  const r = q.data?.report
  const dayFmt = (x: number) => new Date(x).toLocaleDateString(locale, { day: 'numeric', month: 'short' })
  const timeFmt = (x: number) => new Date(x).toLocaleString(locale, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })

  return (
    <div className={cx('mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6', q.isPlaceholderData && 'opacity-60')}>
      {info && !isDrive(info) ? (
        <section className="rounded-card bg-raised p-4 text-read text-faint">
          {tr('This is a network share: its health is up to the machine that serves it. Browsy watches whether it is connected and how full it gets.')}
          {info.source && <p className="mt-2 text-side text-faint">{tr('Share: {source}', { source: info.source })}</p>}
        </section>
      ) : (
        <StatusCard report={r} interval={q.data?.interval ?? 60}>
          {isAdmin && (
            <div className="flex flex-wrap gap-2">
              <Button onClick={checkNow} busy={checking}>
                <RefreshCw className="h-4 w-4" /> {tr('Check now')}
              </Button>
              {r && (r.status === 'ok' || r.status === 'warning' || r.status === 'failing') && r.protocol !== 'NVMe' && (
                <>
                  <Button variant="ghost" onClick={() => selfTest('short')}>
                    {tr('Short self-test')}
                  </Button>
                  <Button variant="ghost" onClick={() => selfTest('long')}>
                    {tr('Long self-test')}
                  </Button>
                </>
              )}
            </div>
          )}
        </StatusCard>
      )}

      {r && (r.passed !== undefined || r.attrs?.length || r.nvme) && <Facts r={r} isAdmin={isAdmin} />}

      <div className="flex flex-wrap items-center gap-2">
        <span className="text-read text-faint">{tr('History')}</span>
        <Chips label={tr('History')} value={days} onChange={setDays} options={RANGES} />
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card title={tr('Used space')} subtitle={forecast ?? (info?.mounted ? tr('{size} of {size2}', { size: formatBytes(info.usedBytes), size2: formatBytes(info.totalBytes) }) : undefined)}>
          <LineChart points={usagePts} label={tr('Used space')} yFormat={formatBytes} xFormat={dayFmt} />
        </Card>
        {(!info || isDrive(info)) && (
          <Card title={tr('Temperature')} subtitle={tempPts.length ? (days <= 7 ? tr('Hourly readings') : tr('Daily maximum')) : tr('No temperature readings yet')}>
            {tempPts.length > 0 && (
              <LineChart points={tempPts} label={tr('Temperature')} yFormat={(v) => `${Math.round(v)} °C`} xFormat={days <= 7 ? timeFmt : dayFmt} zeroBased={false} />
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
    <section className="rounded-card bg-raised p-4">
      <div className="flex flex-wrap items-center gap-3">
        {r ? <HealthBadge status={r.status} asleep={r.asleep} className="text-base" /> : <span className="text-faint">{tr('Not checked yet')}</span>}
        <span className="flex-1 text-side text-faint">
          {r && tr('Checked {date}', { date: formatDate(r.checkedAt) })}
          {r?.dataFrom && tr(' · SMART data from {date}', { date: formatDate(r.dataFrom) })}
          {interval > 0 ? tr(' · every {x}', { x: interval >= 60 ? `${interval / 60} h` : tr('{interval} min', { interval }) }) : tr(' · automatic checks are off')}
        </span>
      </div>
      {r && r.problems.length > 0 && (
        <ul className="mt-3 list-disc space-y-1 pl-5 text-read text-soft">
          {r.problems.map((p) => (
            <li key={p}>{trServer(p)}</li>
          ))}
        </ul>
      )}
      {r?.status === 'ok' && <p className="mt-2 text-read text-faint">{tr('No warning signs in the SMART data.')}</p>}
      {r?.note && <p className="mt-2 text-read text-faint">{trServer(r.note)}</p>}
      {children && <div className="mt-3">{children}</div>}
    </section>
  )
}

function Facts({ r, isAdmin }: { r: HealthReport; isAdmin: boolean }) {
  const facts: [string, string][] = []
  if (r.model) facts.push([tr('Model'), r.model])
  if (isAdmin && r.serial) facts.push([tr('Serial'), r.serial])
  if (r.capacity) facts.push([tr('Capacity'), formatBytes(r.capacity)])
  facts.push([tr('Type'), r.protocol === 'NVMe' ? 'NVMe SSD' : r.rotational ? tr('Hard disk') : 'SSD'])
  if (r.tempC != null) facts.push([tr('Temperature'), `${r.tempC} °C`])
  if (r.powerOnHours != null) facts.push([tr('Powered on'), duration(r.powerOnHours)])
  if (r.powerCycles != null) facts.push([tr('Power cycles'), r.powerCycles.toLocaleString(locale)])
  if (r.nvme) {
    facts.push([tr('Life used'), `${r.nvme.percentUsed}%`])
    facts.push([tr('Spare blocks'), `${r.nvme.availableSpare}%`])
    facts.push([tr('Written'), formatBytes(r.nvme.dataUnitsWritten * 512000)])
    facts.push([tr('Media errors'), String(r.nvme.mediaErrors)])
    facts.push([tr('Unsafe shutdowns'), r.nvme.unsafeShutdowns.toLocaleString(locale)])
  }
  if (r.lastSelfTest) facts.push([tr('Last self-test'), r.lastSelfTest])
  if (r.selfTestRunning) facts.push([tr('Self-test'), r.selfTestRunning])
  if (isAdmin && r.firmware) facts.push([tr('Firmware'), r.firmware])
  if (isAdmin && r.device) facts.push([tr('Device'), r.device])
  return (
    <dl className="grid grid-cols-2 overflow-hidden rounded-card bg-raised sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-6">
      {facts.map(([k, v]) => (
        <div key={k} className="-mt-px -ml-px border-t border-l border-lift p-3">
          <dt className="text-side text-faint">{k}</dt>
          <dd className="mt-0.5 truncate text-read font-semibold text-ink" title={v}>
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
    <Card title={tr('SMART attributes')} subtitle={all ? tr('All attributes') : tr('The ones that predict failure')}>
      <div className="overflow-x-auto">
        <table className="w-full text-read tabular-nums">
          <thead className="text-left text-side text-faint">
            <tr>
              <th className="py-1 pr-2 font-normal">{tr('ID')}</th>
              <th className="py-1 pr-2 font-normal">{tr('Attribute')}</th>
              <th className="py-1 pr-2 text-right font-normal">{tr('Raw')}</th>
              <th className="py-1 pr-2 text-right font-normal" title={tr('Normalized value / worst / failure threshold')}>{tr('Value')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((a) => {
              const bad = (a.thresh > 0 && a.value <= a.thresh) || (a.watch && a.raw > 0 && a.id !== 199)
              return (
                <tr key={a.id} className="border-t border-lift">
                  <td className="py-1.5 pr-2 text-faint">{a.id}</td>
                  <td className="py-1.5 pr-2">{a.name}</td>
                  <td className={cx('py-1.5 pr-2 text-right', bad ? 'font-semibold text-warn' : 'text-soft')}>
                    {a.rawText || a.raw}
                    {bad && <span className="sr-only"> {tr('(warning)')}</span>}
                  </td>
                  <td className="py-1.5 pr-2 text-right whitespace-nowrap text-faint">
                    {a.value} / {a.worst} / {a.thresh}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <button onClick={() => setAll(!all)} className="mt-2 text-side text-accent hover:underline">
        {all ? tr('Show only the important ones') : tr('Show all {n} attributes', { n: report.attrs?.length })}
      </button>
    </Card>
  )
}

function Card({ title, subtitle, children }: { title: string; subtitle?: string; children?: React.ReactNode }) {
  return (
    <section className="rounded-card bg-raised p-4">
      <h2 className="text-read font-semibold">{title}</h2>
      {subtitle && <p className="text-side text-faint">{subtitle}</p>}
      {children && <div className="mt-3">{children}</div>}
    </section>
  )
}

function duration(hours: number) {
  const days = hours / 24
  if (days >= 365) return tr('{days} years', { days: digits(days / 365, 1) })
  if (days >= 2) return tr('{days} days', { days: Math.round(days) })
  return tr('{hours} hours', { hours })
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
  if (perDay <= 0) return tr('Not growing over this period')
  const daysLeft = (last.total - last.used) / perDay
  const rate = tr('Growing {size} a month', { size: formatBytes(perDay * 30) })
  if (daysLeft > 365 * 5) return tr('{rate}; full in more than 5 years', { rate })
  if (daysLeft > 60) return tr('{rate}; full in about {daysLeft} months', { rate, daysLeft: Math.round(daysLeft / 30) })
  return trn(Math.max(1, Math.round(daysLeft)), '{rate}; full in about {n} day', '{rate}; full in about {n} days', { rate })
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
        detail: c.isDir ? `${formatBytes(c.size)} · ${count(c.files, 'file')}` : formatBytes(c.size),
        onClick: c.isDir ? () => go(full) : mounted ? () => navigate(`${filesUrl(disk, path)}?view=${encodeURIComponent(c.name)}`) : undefined,
      }
    })
    if (u.others && u.others.size > 0) {
      t.push({ key: '\u0000others', label: tr('Everything else'), value: u.others.size, color: COLORS.rest, detail: `${formatBytes(u.others.size)} · ${count(u.others.files, 'file')}` })
    }
    return t
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q.data, path, mounted])

  const crumbs = path ? path.split('/') : []
  return (
    <div className={cx('mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6', q.isPlaceholderData && 'opacity-60')}>
      <nav className="flex flex-wrap items-center gap-1 text-read" aria-label={tr('Folder')}>
        <button onClick={() => go('')} className={cx('rounded-mark px-1.5 py-0.5 hover:bg-lift', !path && 'font-semibold')}>
          {disk}
        </button>
        {crumbs.map((c, i) => (
          <span key={i} className="flex items-center gap-1">
            <ChevronRight className="h-4 w-4 text-faint" />
            <button onClick={() => go(crumbs.slice(0, i + 1).join('/'))} className={cx('rounded-mark px-1.5 py-0.5 hover:bg-lift', i === crumbs.length - 1 && 'font-semibold')}>
              {c}
            </button>
          </span>
        ))}
      </nav>

      {!path && <StorageByType disk={disk} />}
      {q.isLoading && <Spinner />}
      {q.isError && <p className="text-bad">{errorText(q.error)}</p>}
      {q.data && (
        <>
          <div className="flex flex-wrap items-end gap-x-6 gap-y-2">
            <div>
              <p className="text-side text-faint">{tr('In this folder')}</p>
              <p className="text-2xl font-semibold">{formatBytes(q.data.total.size)}</p>
            </div>
            <p className="pb-1 text-read text-faint">
              {tr('{files} in {dirs}', { files: count(q.data.total.files, 'file'), dirs: count(q.data.total.dirs, 'folder') })}
            </p>
            <div className="ml-auto flex gap-2">
              {path && (
                <Button variant="ghost" onClick={() => go(parentOf(path))}>
                  <ChevronLeft className="h-4 w-4" /> {tr('Up')}
                </Button>
              )}
              {mounted && (
                <Link to={filesUrl(disk, path)} className="inline-flex min-h-10 items-center gap-2 rounded-control bg-lift px-3 text-read hover:bg-edge">
                  <FolderOpen className="h-4 w-4" /> {tr('Open folder')}
                </Link>
              )}
            </div>
          </div>
          {!q.data.indexed && <p className="text-read text-warn">{tr('The first index scan of this disk has not finished; sizes are still growing.')}</p>}
          {tiles.length === 0 ? (
            <p className="text-read text-faint">{tr('This folder is empty.')}</p>
          ) : (
            <section className="rounded-card bg-raised p-3">
              <Treemap
                tiles={tiles}
                legend={
                  <>
                    <LegendKey color={COLORS.series} label={tr('Folder (click to open)')} />
                    <LegendKey color={COLORS.files} label={tr('File')} />
                    {q.data.others && <LegendKey color={COLORS.rest} label={tr('Smaller items')} />}
                  </>
                }
              />
            </section>
          )}
          <div className="grid gap-4 lg:grid-cols-2">
            {q.data.kinds.length > 0 && (
              <Card title={tr('By type')}>
                <BarList
                  rows={q.data.kinds.map((k) => ({
                    key: k.kind,
                    label: KIND_LABEL[k.kind] ?? k.kind,
                    value: k.size,
                    display: formatBytes(k.size),
                    title: count(k.files, 'file'),
                  }))}
                />
              </Card>
            )}
            <Card title={tr('Largest items here')}>
              <ol className="space-y-1 text-read">
                {q.data.children.slice(0, 10).map((c) => (
                  <li key={c.name} className="flex items-center gap-2">
                    {c.isDir ? <Folder className="h-4 w-4 shrink-0 text-faint" /> : <File className="h-4 w-4 shrink-0 text-faint" />}
                    <span className="min-w-0 flex-1 truncate" title={c.name}>
                      {c.name}
                    </span>
                    <span className="shrink-0 text-faint tabular-nums">{formatBytes(c.size)}</span>
                  </li>
                ))}
              </ol>
              <Link to={`/search?disk=${encodeURIComponent(disk)}&sort=-size`} className="mt-3 inline-flex items-center gap-1 text-side text-accent hover:underline">
                <SearchIcon className="h-3.5 w-3.5" /> {tr('Largest files on the whole disk')}
              </Link>
            </Card>
          </div>
        </>
      )}
    </div>
  )
}

const KIND_LABEL: Record<string, string> = {
  image: tr('Images'),
  video: tr('Videos'),
  audio: tr('Audio'),
  pdf: tr('PDFs'),
  text: tr('Text'),
  archive: tr('Archives'),
  other: tr('Other'),
}
