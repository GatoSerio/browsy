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
import { Button, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { filesUrl } from './Browser'

const PAGE = 50
const MIN_SIZES: [number, string][] = [
  [1, 'Any size'],
  [100 * 1024, 'Over 100 KB'],
  [1024 * 1024, 'Over 1 MB'],
  [10 * 1024 * 1024, 'Over 10 MB'],
  [100 * 1024 * 1024, 'Over 100 MB'],
]
const key = (disk: string, path: string) => `${disk}\u0000${path}`

type Rule = 'oldest' | 'newest' | 'shortest' | `disk:${string}`

export default function Duplicates() {
  const [params, setParams] = useSearchParams()
  const tab = params.get('tab') === 'similar' ? 'similar' : 'exact'
  return (
    <div className="pb-24">
      <PageHeader title="Duplicates" />
      <div role="tablist" className="mx-auto flex max-w-5xl gap-1 px-4 pt-4 xl:max-w-none xl:px-6 xl:max-w-none xl:px-6">
        {(
          [
            ['exact', 'Identical files'],
            ['similar', 'Similar images'],
          ] as const
        ).map(([t, label]) => (
          <button
            key={t}
            role="tab"
            aria-selected={tab === t}
            onClick={() => setParams(t === 'exact' ? {} : { tab: t }, { replace: true })}
            className={cx('rounded-lg px-3 py-1.5 text-sm', tab === t ? 'bg-slate-800 text-slate-50' : 'text-slate-400 hover:text-slate-200')}
          >
            {label}
          </button>
        ))}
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
      const left = g.copies.filter((c) => !next.has(key(c.disk, c.path)) && key(c.disk, c.path) !== k)
      if (left.length === 0) return toast('Keep at least one copy', 'error')
      next.add(k)
    }
    setSelected(next)
  }
  const applyRule = (rule: Rule) => {
    const next = new Set<string>()
    for (const g of groups) {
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
      title: `Move ${items.length} duplicate${items.length === 1 ? '' : 's'} to the trash?`,
      message: `This frees ${formatBytes(selBytes)} once the trash is emptied. One copy of each file is always kept.`,
      confirm: 'Move to trash',
      danger: true,
    })
    if (!ok) return
    try {
      const r = await api.dupesTrash(items)
      toast(`Moved ${r.trashed} file${r.trashed === 1 ? '' : 's'} to the trash`)
      if (r.problems?.length) toast(r.problems.join('\n'), 'error')
      setSelected(new Set())
      await qc.invalidateQueries({ queryKey: ['dupes'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  return (
    <div>
      <div className="mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6">
        <ScanPanel key={scan?.id ?? 0} disks={(disks.data ?? []).filter((d) => d.mounted).map((d) => d.name)} last={scan?.disks} lastMin={scan?.minSize} running={running} lastScan={scan ? `${scan.id} ${scan.status}` : undefined} onStart={startScan} />

        {running && (
          <section className="rounded-xl border border-sky-900 bg-sky-950/40 p-4 text-sm">
            <p className="font-medium">Looking for duplicates…</p>
            {job && job.bytesTotal > 0 && (
              <>
                <div className="mt-2 h-1.5 overflow-hidden rounded bg-slate-800">
                  <div className="h-full bg-sky-500" style={{ width: `${(job.bytesDone / job.bytesTotal) * 100}%` }} />
                </div>
                <p className="mt-1 text-xs text-slate-400">
                  {formatBytes(job.bytesDone)} of {formatBytes(job.bytesTotal)} read · {job.filesDone.toLocaleString()} of {job.filesTotal.toLocaleString()} files
                </p>
              </>
            )}
            <p className="mt-1 text-xs text-slate-400">Only files that share their size with another file are read. You can leave this page; it keeps going.</p>
          </section>
        )}
        {scan?.status === 'failed' && <p className="text-sm text-red-400">The last scan failed: {scan.error}</p>}

        {q.isLoading && <Spinner />}
        {q.isError && <p className="text-red-400">{errorText(q.error)}</p>}
        {first && !scan && <p className="text-sm text-slate-400">No scan yet. Choose the disks and press Find duplicates.</p>}

        {first && first.result.total > 0 && (
          <>
            <div className="flex flex-wrap items-end gap-x-8 gap-y-2">
              <div>
                <p className="text-xs text-slate-400">Space used by extra copies</p>
                <p className="text-2xl font-semibold">{formatBytes(first.result.wasted)}</p>
              </div>
              <p className="pb-1 text-sm text-slate-400">
                {first.result.total.toLocaleString()} files with copies · {first.result.files.toLocaleString()} files in all
                {scan?.finishedAt && ` · scanned ${formatShortDate(scan.finishedAt)}`}
              </p>
            </div>

            {first.result.folders.length > 0 && (
              <section className="rounded-xl border border-slate-800 bg-slate-900 p-4">
                <h2 className="text-sm font-semibold">Folders with the same files</h2>
                <p className="text-xs text-slate-400">Often a backup or a copy made long ago. Compare them to see what differs.</p>
                <ul className="mt-3 divide-y divide-slate-800">
                  {first.result.folders.slice(0, 8).map((f) => (
                    <li key={f.a + f.b} className="flex items-center gap-3 py-2 text-sm">
                      <div className="min-w-0 flex-1">
                        <p className="truncate" title={f.a}>
                          {f.a || '/'}
                        </p>
                        <p className="truncate text-slate-400" title={f.b}>
                          {f.b || '/'}
                        </p>
                      </div>
                      <span className="shrink-0 text-right text-xs text-slate-400 tabular-nums">
                        {f.files.toLocaleString()} files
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
                        <ArrowLeftRight className="h-4 w-4" /> <span className="max-sm:hidden">Compare</span>
                      </Button>
                    </li>
                  ))}
                </ul>
              </section>
            )}

            <div className="flex flex-wrap items-center gap-2">
              <select value={sort} onChange={(e) => setSort(e.target.value)} className="h-10 rounded-lg border border-slate-700 bg-slate-900 px-2 text-sm" aria-label="Sort">
                <option value="wasted">Most space wasted</option>
                <option value="size">Largest files</option>
                <option value="copies">Most copies</option>
                <option value="name">Name</option>
              </select>
              <select value={onDisk} onChange={(e) => setOnDisk(e.target.value)} className="h-10 rounded-lg border border-slate-700 bg-slate-900 px-2 text-sm" aria-label="Disk">
                <option value="">All disks</option>
                {(disks.data ?? []).map((d) => (
                  <option key={d.name} value={d.name}>
                    With a copy on {d.name}
                  </option>
                ))}
              </select>
              <select
                value=""
                onChange={(e) => e.target.value && applyRule(e.target.value as Rule)}
                className="h-10 rounded-lg border border-slate-700 bg-slate-900 px-2 text-sm"
                aria-label="Select copies automatically"
              >
                <option value="">Select automatically…</option>
                <option value="oldest">Keep the oldest copy</option>
                <option value="newest">Keep the newest copy</option>
                <option value="shortest">Keep the copy with the shortest path</option>
                {(disks.data ?? []).map((d) => (
                  <option key={d.name} value={`disk:${d.name}`}>
                    Keep the copy on {d.name}
                  </option>
                ))}
              </select>
              {selected.size > 0 && (
                <Button variant="ghost" onClick={() => setSelected(new Set())}>
                  Clear selection
                </Button>
              )}
            </div>
            <p className="-mt-2 text-xs text-slate-500">Automatic selection applies to the {groups.length.toLocaleString()} groups loaded below. Checked copies go to the trash.</p>

            <ul className="space-y-3 2xl:grid 2xl:grid-cols-2 2xl:items-start 2xl:gap-3 2xl:space-y-0">
              {groups.map((g) => (
                <GroupCard key={g.hash} g={g} selected={selected} writable={writable} onToggle={toggle} />
              ))}
            </ul>
            {q.hasNextPage && (
              <div className="flex justify-center">
                <Button busy={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>
                  Show more
                </Button>
              </div>
            )}
          </>
        )}
        {first && scan?.status === 'done' && first.result.total === 0 && <p className="text-sm text-slate-400">No duplicates found.</p>}
      </div>

      {selected.size > 0 && (
        <div className="fixed inset-x-0 bottom-[calc(4rem+env(safe-area-inset-bottom)+var(--player-h,0px))] z-30 border-t border-slate-800 bg-slate-950/95 backdrop-blur md:bottom-[var(--player-h,0px)] md:left-60">
          <div className="mx-auto flex max-w-5xl items-center gap-3 px-4 py-3 xl:max-w-none xl:px-6 xl:max-w-none xl:px-6">
            <p className="flex-1 text-sm">
              <span className="font-semibold">{selected.size.toLocaleString()}</span> selected · frees {formatBytes(selBytes)}
            </p>
            <Button variant="danger" onClick={trash}>
              <Trash2 className="h-4 w-4" /> Move to trash
            </Button>
          </div>
        </div>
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
    <section className="rounded-xl border border-slate-800 bg-slate-900 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm text-slate-400">Disks</span>
        {disks.map((d) => (
          <label key={d} className={cx('flex cursor-pointer items-center gap-2 rounded-full border px-3 py-1.5 text-sm', set.has(d) ? 'border-sky-500 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-300')}>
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
        <select value={minSize} onChange={(e) => setMinSize(Number(e.target.value))} className="h-9 rounded-lg border border-slate-700 bg-slate-950 px-2 text-sm" aria-label="Minimum size">
          {MIN_SIZES.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        <Button variant="primary" className="ml-auto" busy={running} disabled={set.size === 0} onClick={() => onStart([...set], minSize)}>
          <CopyIcon className="h-4 w-4" /> Find duplicates
        </Button>
      </div>
      <p className="mt-2 text-xs text-slate-500">Files are compared by content, not by name. Hashes are remembered, so later scans only read new or changed files.</p>
      <div className="mt-2">
        <AutoCheck kind="dupes" lastScan={lastScan} />
      </div>
    </section>
  )
}

function GroupCard({ g, selected, writable, onToggle }: { g: DupeGroup; selected: Set<string>; writable: Set<string>; onToggle: (g: DupeGroup, disk: string, path: string) => void }) {
  const first = g.copies[0]
  return (
    <li className="rounded-xl border border-slate-800 bg-slate-900">
      <div className="flex items-center gap-3 border-b border-slate-800 p-3">
        <div className="flex h-12 w-12 shrink-0 items-center justify-center overflow-hidden rounded bg-slate-950">
          <Thumb disk={first.disk} path={first.path} name={g.name} isDir={false} className="h-12 w-12 object-cover" />
        </div>
        <div className="min-w-0 flex-1">
          <p className="truncate font-medium">{g.name}</p>
          <p className="text-xs text-slate-400">
            {formatBytes(g.size)} × {g.copies.length} copies · {formatBytes(g.size * (g.copies.length - 1))} extra
          </p>
        </div>
      </div>
      <ul>
        {g.copies.map((c) => {
          const k = key(c.disk, c.path)
          const can = writable.has(c.disk)
          return (
            <li key={k} className="flex items-center gap-3 px-3 py-2 text-sm">
              <input
                type="checkbox"
                className="h-5 w-5 shrink-0 accent-red-500 disabled:opacity-30"
                checked={selected.has(k)}
                disabled={!can}
                title={can ? 'Move this copy to the trash' : 'You have read-only access to this disk'}
                aria-label={`Trash ${c.disk}/${c.path}`}
                onChange={() => onToggle(g, c.disk, c.path)}
              />
              <div className={cx('min-w-0 flex-1', selected.has(k) && 'text-slate-500 line-through')}>
                <p className="truncate" title={`${c.disk}/${c.path}`}>
                  <span className="text-slate-400">{c.disk}/</span>
                  {c.path}
                </p>
              </div>
              <span className="shrink-0 text-xs text-slate-500 max-sm:hidden">{formatShortDate(new Date(c.mtime * 1000).toISOString())}</span>
              <Link to={`${filesUrl(c.disk, parentOf(c.path))}?view=${encodeURIComponent(c.path.split('/').pop()!)}`} className="shrink-0 p-1 text-slate-400 hover:text-slate-50" aria-label="Open">
                <ExternalLink className="h-4 w-4" />
              </Link>
            </li>
          )
        })}
      </ul>
    </li>
  )
}
