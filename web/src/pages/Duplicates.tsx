import { useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeftRight, Copy as CopyIcon, ExternalLink, Trash2 } from 'lucide-react'
import { api, type DupeGroup } from '../api'
import { useActivity } from '../lib/activity'
import { formatBytes, formatShortDate, parentOf } from '../lib/format'
import PageHeader from '../components/PageHeader'
import AutoCheck from '../components/AutoCheck'
import Similar from './Similar'
import { Thumb } from '../components/FileViews'
import { ActionBar, Button, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { filesUrl } from './Browser'
import Choice, { chip } from '../components/Choice'
import { Chosen } from '../components/Dock'
import { Going, useWork, type Work } from '../components/work'
import { count } from '../lib/counts'
import { locale, tr, trServer, trn } from '../lib/i18n'

const PAGE = 50
const MIN_SIZES: [number, string][] = [
  [1, tr('Any size')],
  [100 * 1024, tr('Over 100 KB')],
  [1024 * 1024, tr('Over 1 MB')],
  [10 * 1024 * 1024, tr('Over 10 MB')],
  [100 * 1024 * 1024, tr('Over 100 MB')],
]
const key = (disk: string, path: string) => `${disk}\u0000${path}`

// The groups without some copies; one copy left alone is no group.
const without = (groups: DupeGroup[], gone: Set<string>) =>
  groups.map((g) => (g.copies.some((c) => gone.has(key(c.disk, c.path))) ? { ...g, copies: g.copies.filter((c) => !gone.has(key(c.disk, c.path))) } : g)).filter((g) => g.copies.length > 1)

type Rule = 'oldest' | 'newest' | 'shortest' | `disk:${string}`

export default function Duplicates() {
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') === 'similar' ? 'similar' : 'exact'
  return (
    <div className="pb-24">
      <PageHeader title={tr('Duplicates')} />
      <div className="mx-auto max-w-5xl px-4 pt-4 xl:max-w-none xl:px-6">
        <Choice tabs label={tr('Which kind')} value={tab} onChange={(t) => setParams(t === 'exact' ? {} : { tab: t }, { replace: true })} options={[['exact', tr('Identical files')], ['similar', tr('Similar images')]]} />
      </div>
      {tab === 'exact' ? <Exact /> : <Similar />}
    </div>
  )
}

function Exact() {
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const [sort, setSort] = useState('wasted')
  const [onDisk, setOnDisk] = useState('')
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const navigate = useNavigate()
  const { jobs } = useActivity()

  const q = useInfiniteQuery({
    queryKey: ['dupes', sort, onDisk],
    queryFn: ({ pageParam }) => api.dupes({ sort, disk: onDisk, offset: pageParam, limit: PAGE }),
    initialPageParam: 0,
    getNextPageParam: (last) => {
      const next = last.result.offset + last.result.groups.length
      return next < last.result.total ? next : undefined
    },
    refetchInterval: (query) => (query.state.data?.pages[0]?.scan?.status === 'running' ? 2000 : false),
  })
  const first = q.data?.pages[0]
  const scan = first?.scan
  const running = scan?.status === 'running'
  const job = running ? jobs.find((j) => j.id === scan?.jobId) : undefined
  const groups = useMemo(() => q.data?.pages.flatMap((p) => p.result.groups) ?? [], [q.data])
  const writable = useMemo(() => new Set((disks.data ?? []).filter((d) => d.access === 'write' && d.mounted).map((d) => d.name)), [disks.data])

  const [selected, setSelected] = useState<Set<string>>(new Set())
  const toggle = (g: DupeGroup, disk: string, path: string) => {
    const k = key(disk, path)
    const next = new Set(selected)
    if (next.has(k)) next.delete(k)
    else {
      const left = g.copies.filter((c) => !next.has(key(c.disk, c.path)) && !work.waits.has(key(c.disk, c.path)) && key(c.disk, c.path) !== k)
      if (left.length === 0) return toast(tr('Keep at least one copy'), 'error')
      next.add(k)
    }
    setSelected(next)
  }
  const applyRule = (rule: Rule) => {
    const next = new Set<string>()
    for (const x of groups) {
      const g = { ...x, copies: x.copies.filter((c) => !work.waits.has(key(c.disk, c.path))) }
      if (g.copies.length < 2) continue
      let keep = g.copies[0]
      if (rule === 'oldest') keep = g.copies.reduce((a, b) => (b.mtime < a.mtime ? b : a))
      else if (rule === 'newest') keep = g.copies.reduce((a, b) => (b.mtime > a.mtime ? b : a))
      else if (rule === 'shortest') keep = g.copies.reduce((a, b) => (b.path.length < a.path.length ? b : a))
      else {
        const d = rule.slice(5)
        const onIt = g.copies.filter((c) => c.disk === d)
        if (onIt.length === 0) continue // nothing to keep there: leave this group alone
        keep = onIt.reduce((a, b) => (b.mtime < a.mtime ? b : a))
      }
      for (const c of g.copies) if (c !== keep && writable.has(c.disk)) next.add(key(c.disk, c.path))
    }
    setSelected(next)
  }
  const work = useWork('files', 'dupes', {
    onGone: (keys) => {
      const gone = new Set(keys)
      qc.setQueriesData<typeof q.data>({ queryKey: ['dupes'] }, (old) => old && { ...old, pages: old.pages.map((p) => ({ ...p, result: { ...p.result, groups: without(p.result.groups, gone) } })) })
    },
  })
  const selBytes = groups.reduce((n, g) => n + g.copies.filter((c) => selected.has(key(c.disk, c.path))).length * g.size, 0)

  const startScan = async (diskNames: string[], minSize: number) => {
    try {
      await api.dupesScan(diskNames, minSize)
      setSelected(new Set())
      await qc.invalidateQueries({ queryKey: ['dupes'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  const trash = async () => {
    const items = [...selected].map((k) => {
      const [disk, path] = k.split('\u0000')
      return { disk, path }
    })
    const ok = await dialogs.confirm({
      title: trn(items.length, 'Move {n} duplicate to the trash?', 'Move {n} duplicates to the trash?'),
      message: tr('This frees {size} once the trash is emptied. One copy of each file is always kept.', { size: formatBytes(selBytes) }),
      confirm: tr('Move to trash'),
      danger: true,
    })
    if (!ok) return
    try {
      await api.dupesTrash(items)
      setSelected(new Set())
      work.added(items.map((i) => key(i.disk, i.path)))
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  return (
    <div>
      <div className="mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6">
        <ScanPanel key={scan?.id ?? 0} disks={(disks.data ?? []).filter((d) => d.mounted).map((d) => d.name)} last={scan?.disks} lastMin={scan?.minSize} running={running} lastScan={scan ? `${scan.id} ${scan.status}` : undefined} onStart={startScan} />

        {running && (
          <section className="rounded-card border border-accent bg-wash p-4 text-read">
            <p className="font-medium">{tr('Looking for duplicates…')}</p>
            {job && job.bytesTotal > 0 && (
              <>
                <div className="mt-2 h-1.5 overflow-hidden rounded-mark bg-lift">
                  <div className="h-full bg-accent" style={{ width: `${(job.bytesDone / job.bytesTotal) * 100}%` }} />
                </div>
                <p className="mt-1 text-side text-faint">
                  {tr('{size} of {size2} read · {filesDone} of {filesTotal} files', { size: formatBytes(job.bytesDone), size2: formatBytes(job.bytesTotal), filesDone: job.filesDone.toLocaleString(locale), filesTotal: job.filesTotal.toLocaleString(locale) })}
                </p>
              </>
            )}
            <p className="mt-1 text-side text-faint">{tr('Only files that share their size with another file are read. You can leave this page; it keeps going.')}</p>
          </section>
        )}
        {scan?.status === 'failed' && <p className="text-read text-bad">{tr('The last scan failed: {error}', { error: trServer(scan.error) })}</p>}

        {q.isLoading && <Spinner />}
        {q.isError && <p className="text-bad">{errorText(q.error)}</p>}
        {first && !scan && <p className="text-read text-faint">{tr('No scan yet. Choose the disks and press Find duplicates.')}</p>}

        {first && first.result.total > 0 && (
          <>
            <div className="flex flex-wrap items-end gap-x-8 gap-y-2">
              <div>
                <p className="text-side text-faint">{tr('Space used by extra copies')}</p>
                <p className="text-2xl font-semibold">{formatBytes(first.result.wasted)}</p>
              </div>
              <p className="pb-1 text-read text-faint">
                {tr('{total} files with copies · {files} files in all', { total: first.result.total.toLocaleString(locale), files: first.result.files.toLocaleString(locale) })}
                {scan?.finishedAt && tr(' · scanned {date}', { date: formatShortDate(scan.finishedAt) })}
              </p>
            </div>

            {first.result.folders.length > 0 && (
              <section className="rounded-card bg-raised p-4">
                <h2 className="text-read font-semibold">{tr('Folders with the same files')}</h2>
                <p className="text-side text-faint">{tr('Often a backup or a copy made long ago. Compare them to see what differs.')}</p>
                <ul className="mt-3 divide-y divide-lift">
                  {first.result.folders.slice(0, 8).map((f) => (
                    <li key={f.a + f.b} className="flex items-center gap-3 py-2 text-read">
                      <div className="min-w-0 flex-1">
                        <p className="truncate" title={f.a}>
                          {f.a || '/'}
                        </p>
                        <p className="truncate text-faint" title={f.b}>
                          {f.b || '/'}
                        </p>
                      </div>
                      <span className="shrink-0 text-right text-side text-faint tabular-nums">
                        {count(f.files, 'file')}
                        <br />
                        {formatBytes(f.bytes)}
                      </span>
                      <Button
                        variant="ghost"
                        onClick={() => {
                          const [ad, ...ap] = f.a.split('/')
                          const [bd, ...bp] = f.b.split('/')
                          navigate(`/compare?${new URLSearchParams({ a: `${ad}:${ap.join('/')}`, b: `${bd}:${bp.join('/')}` })}`)
                        }}
                      >
                        <ArrowLeftRight className="h-4 w-4" /> <span className="max-sm:hidden">{tr('Compare')}</span>
                      </Button>
                    </li>
                  ))}
                </ul>
              </section>
            )}

            <div className="flex flex-wrap items-center gap-2">
              <select value={sort} onChange={(e) => setSort(e.target.value)} className="field" aria-label={tr('Sort')}>
                <option value="wasted">{tr('Most space wasted')}</option>
                <option value="size">{tr('Largest files')}</option>
                <option value="copies">{tr('Most copies')}</option>
                <option value="name">{tr('Name')}</option>
              </select>
              <select value={onDisk} onChange={(e) => setOnDisk(e.target.value)} className="field" aria-label={tr('Disk')}>
                <option value="">{tr('All disks')}</option>
                {(disks.data ?? []).map((d) => (
                  <option key={d.name} value={d.name}>
                    {tr('With a copy on {name}', { name: d.name })}
                  </option>
                ))}
              </select>
              <select
                value=""
                onChange={(e) => e.target.value && applyRule(e.target.value as Rule)}
                className="field"
                aria-label={tr('Select copies automatically')}
              >
                <option value="">{tr('Select automatically…')}</option>
                <option value="oldest">{tr('Keep the oldest copy')}</option>
                <option value="newest">{tr('Keep the newest copy')}</option>
                <option value="shortest">{tr('Keep the copy with the shortest path')}</option>
                {(disks.data ?? []).map((d) => (
                  <option key={d.name} value={`disk:${d.name}`}>
                    {tr('Keep the copy on {name}', { name: d.name })}
                  </option>
                ))}
              </select>
            </div>
            <p className="-mt-2 text-side text-faint">{tr('Automatic selection applies to the {n} groups loaded below. Checked copies go to the trash.', { n: groups.length.toLocaleString(locale) })}</p>

            {work.job && (
              <ActionBar>
                <Going work={work} />
              </ActionBar>
            )}
            <ul className="space-y-3 2xl:grid 2xl:grid-cols-2 2xl:items-start 2xl:gap-3 2xl:space-y-0">
              {groups.map((g) => (
                <GroupCard key={g.hash} g={g} selected={selected} writable={writable} work={work} onToggle={toggle} />
              ))}
            </ul>
            {q.hasNextPage && (
              <div className="flex justify-center">
                <Button busy={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>
                  {tr('Show more')}
                </Button>
              </div>
            )}
          </>
        )}
        {first && scan?.status === 'done' && first.result.total === 0 && <p className="text-read text-faint">{tr('No duplicates found.')}</p>}
      </div>

      {selected.size > 0 && (
        <Chosen count={selected.size} what={tr('Frees {size}', { size: formatBytes(selBytes) })} onClear={() => setSelected(new Set())}>
          <Button variant="danger" onClick={trash}>
            <Trash2 className="h-4 w-4" /> {tr('Move to trash')}
          </Button>
        </Chosen>
      )}
    </div>
  )
}

function ScanPanel({
  disks,
  last,
  lastMin,
  running,
  lastScan,
  onStart,
}: {
  disks: string[]
  last?: string[]
  lastMin?: number
  running: boolean
  lastScan?: string
  onStart: (disks: string[], minSize: number) => void
}) {
  const [chosen, setChosen] = useState<Set<string>>(new Set(last?.length ? last.filter((d) => disks.includes(d)) : disks))
  const [minSize, setMinSize] = useState(lastMin && MIN_SIZES.some(([v]) => v === lastMin) ? lastMin : 1024 * 1024)
  const set = chosen.size ? chosen : new Set(disks)
  return (
    <section className="rounded-card bg-raised p-4">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-read text-faint">{tr('Disks')}</span>
        {disks.map((d) => (
          <label key={d} className={cx(chip(set.has(d)), 'cursor-pointer has-focus-visible:outline-2')}>
            <input
              type="checkbox"
              className="sr-only"
             checked={set.has(d)}
              onChange={() => {
                const next = new Set(set)
                if (next.has(d)) next.delete(d)
                else next.add(d)
                setChosen(next)
              }}
            />
            {d}
          </label>
        ))}
        <select value={minSize} onChange={(e) => setMinSize(Number(e.target.value))} className="field" aria-label={tr('Minimum size')}>
          {MIN_SIZES.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        <Button variant="primary" className="ml-auto" busy={running} disabled={set.size === 0} onClick={() => onStart([...set], minSize)}>
          <CopyIcon className="h-4 w-4" /> {tr('Find duplicates')}
        </Button>
      </div>
      <p className="mt-2 text-side text-faint">{tr('Files are compared by content, not by name. Hashes are remembered, so later scans only read new or changed files.')}</p>
      <div className="mt-2">
        <AutoCheck kind="dupes" lastScan={lastScan} />
      </div>
    </section>
  )
}

function GroupCard({ g, selected, writable, work, onToggle }: { g: DupeGroup; selected: Set<string>; writable: Set<string>; work: Work; onToggle: (g: DupeGroup, disk: string, path: string) => void }) {
  const first = g.copies[0]
  return (
    <li className="rounded-card bg-raised">
      <div className="flex items-center gap-3 border-b border-lift p-3">
        <div className="flex h-12 w-12 shrink-0 items-center justify-center overflow-hidden rounded-mark bg-ground">
          <Thumb disk={first.disk} path={first.path} name={g.name} isDir={false} className="h-12 w-12 object-cover" />
        </div>
        <div className="min-w-0 flex-1">
          <p className="truncate font-medium">{g.name}</p>
          <p className="text-side text-faint">
            {tr('{size} × {n} copies · {size2} extra', { size: formatBytes(g.size), n: g.copies.length, size2: formatBytes(g.size * (g.copies.length - 1)) })}
          </p>
        </div>
      </div>
      <ul>
        {g.copies.map((c) => {
          const k = key(c.disk, c.path)
          const can = writable.has(c.disk)
          const waits = work.waits.has(k)
          return (
            <li key={k} className="flex items-center gap-3 px-3 py-2 text-read">
              <input
                type="checkbox"
                className="h-5 w-5 accent-bad"
                checked={selected.has(k) || waits}
                disabled={!can || waits}
                title={can ? tr('Move this copy to the trash') : tr('You have read-only access to this disk')}
                aria-label={tr('Trash {disk}/{path}', { disk: c.disk, path: c.path })}
                onChange={() => onToggle(g, c.disk, c.path)}
              />
              <div className={cx('min-w-0 flex-1', (selected.has(k) || waits) && 'text-faint line-through')}>
                <p className="truncate" title={`${c.disk}/${c.path}`}>
                  <span className="text-faint">{c.disk}/</span>
                  {c.path}
                </p>
                {!waits && work.failed[k] && <p className="text-side text-bad">{trServer(work.failed[k])}</p>}
              </div>
              <span className="shrink-0 text-side text-faint max-sm:hidden">{formatShortDate(new Date(c.mtime * 1000).toISOString())}</span>
              <Link to={`${filesUrl(c.disk, parentOf(c.path))}?view=${encodeURIComponent(c.path.split('/').pop()!)}`} className="shrink-0 p-1 text-faint hover:text-ink" aria-label={tr('Open')}>
                <ExternalLink className="h-4 w-4" />
              </Link>
            </li>
          )
        })}
      </ul>
    </li>
  )
}
