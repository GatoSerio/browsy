import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeftRight, Check, ExternalLink, Images, Trash2 } from 'lucide-react'
import { api, thumbUrl, type SimilarImage } from '../api'
import { useActivity } from '../lib/activity'
import AutoCheck from '../components/AutoCheck'
import { formatBytes, formatShortDate, parentOf } from '../lib/format'
import { compareUrl } from '../lib/urls'
import { Button, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { filesUrl } from './Browser'

const PAGE = 30
const LEVELS: [number, string, string][] = [
  [2, 'Nearly identical', 'Re-saved or resized copies of the same photo'],
  [5, 'Very similar', 'Also light edits, crops at the edges, filters'],
  [7, 'Similar', 'Also burst shots and near-repeats; check before deleting'],
]
const key = (im: { disk: string; path: string }) => `${im.disk}\u0000${im.path}`
const baseName = (p: string) => p.slice(p.lastIndexOf('/') + 1)

export default function Similar() {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const { jobs } = useActivity()
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const [threshold, setThreshold] = useState(5)
  const [onDisk, setOnDisk] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const job = jobs.find((j) => j.type === 'similar' && (j.status === 'running' || j.status === 'queued'))
  const latest = jobs.find((j) => j.type === 'similar')

  const q = useInfiniteQuery({
    queryKey: ['similar', threshold, onDisk],
    queryFn: ({ pageParam }) => api.similar({ threshold, disk: onDisk, offset: pageParam, limit: PAGE }),
    initialPageParam: 0,
    getNextPageParam: (last, all) => {
      const n = all.reduce((s, p) => s + p.groups.length, 0)
      return n < last.total ? n : undefined
    },
    refetchInterval: job ? 5000 : false,
  })
  const first = q.data?.pages[0]
  const groups = useMemo(() => q.data?.pages.flatMap((p) => p.groups) ?? [], [q.data])
  const writable = useMemo(() => new Set((disks.data ?? []).filter((d) => d.access === 'write' && d.mounted).map((d) => d.name)), [disks.data])
  const selBytes = groups.flatMap((g) => g.images).reduce((n, im) => n + (selected.has(key(im)) ? im.size : 0), 0)

  const toggle = (images: SimilarImage[], im: SimilarImage) => {
    const k = key(im)
    const next = new Set(selected)
    if (next.has(k)) next.delete(k)
    else {
      if (images.every((x) => x === im || next.has(key(x)))) return toast('Keep at least one image of each group', 'error')
      next.add(k)
    }
    setSelected(next)
  }

  const scan = async () => {
    try {
      await api.similarScan(onDisk ? [onDisk] : [])
      qc.invalidateQueries({ queryKey: ['similar'] })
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
      title: `Move ${items.length} image${items.length === 1 ? '' : 's'} to the trash?`,
      message: `Similar is not identical: check the selection first. This frees ${formatBytes(selBytes)} once the trash is emptied.`,
      confirm: 'Move to trash',
      danger: true,
    })
    if (!ok) return
    // The normal delete moves to the trash, one folder at a time.
    const byDir = new Map<string, { disk: string; dir: string; names: string[] }>()
    for (const it of items) {
      const dir = parentOf(it.path)
      const k = `${it.disk}\u0000${dir}`
      if (!byDir.has(k)) byDir.set(k, { disk: it.disk, dir, names: [] })
      byDir.get(k)!.names.push(baseName(it.path))
    }
    let failed = 0
    for (const g of byDir.values()) await api.remove(g.disk, g.dir, g.names).catch(() => (failed += g.names.length))
    toast(failed ? `${failed} could not be moved to the trash` : `Moved ${items.length} to the trash`, failed ? 'error' : undefined)
    setSelected(new Set())
    setTimeout(() => qc.invalidateQueries({ queryKey: ['similar'] }), 500) // after the index refresh
  }

  const pending = first ? first.images - first.hashed - first.unreadable : 0
  return (
    <div className="mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6">
      <section className="rounded-xl border border-slate-800 bg-slate-900 p-4 text-sm">
        <div className="flex flex-wrap items-center gap-3">
          <Images className="h-5 w-5 text-sky-400" />
          <div className="min-w-0 flex-1">
            <p className="font-medium">Find photos that look the same</p>
            <p className="text-slate-400">
              Finds resized, re-saved and lightly edited copies that are not byte-for-byte identical.
              {first && ` ${first.hashed.toLocaleString()} of ${first.images.toLocaleString()} images checked`}
              {first && first.unreadable > 0 && `, ${first.unreadable.toLocaleString()} unreadable`}
              {first && '.'}
            </p>
          </div>
          <select
            aria-label="Disk"
            value={onDisk}
            onChange={(e) => (setOnDisk(e.target.value), setSelected(new Set()))}
            className="rounded-lg border border-slate-700 bg-slate-950 px-2 py-1.5"
          >
            <option value="">All disks</option>
            {(disks.data ?? []).map((d) => (
              <option key={d.name} value={d.name}>
                {d.name}
              </option>
            ))}
          </select>
          <Button variant="primary" onClick={scan} disabled={!!job}>
            {job ? 'Checking…' : pending > 0 ? `Check ${pending.toLocaleString()} new images` : 'Check images'}
          </Button>
        </div>
        <div className="mt-2">
          <AutoCheck kind="similar" lastScan={latest && `${latest.id} ${latest.status}`} />
        </div>
        {job && job.filesTotal > 0 && (
          <div className="mt-3">
            <div className="h-1.5 overflow-hidden rounded bg-slate-800">
              <div className="h-full bg-sky-500" style={{ width: `${(job.filesDone / job.filesTotal) * 100}%` }} />
            </div>
            <p className="mt-1 text-xs text-slate-400">
              {job.filesDone.toLocaleString()} of {job.filesTotal.toLocaleString()} images. Each image needs a thumbnail, so the first check of a big photo library
              takes a while. You can leave this page.
            </p>
          </div>
        )}
      </section>

      <fieldset className="flex flex-wrap items-center gap-2 text-sm">
        <legend className="sr-only">How similar</legend>
        {LEVELS.map(([t, label, hint]) => (
          <button
            key={t}
            aria-pressed={threshold === t}
            title={hint}
            onClick={() => (setThreshold(t), setSelected(new Set()))}
            className={cx('rounded-full border px-3 py-1.5', threshold === t ? 'border-sky-500 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-300')}
          >
            {label}
          </button>
        ))}
        <span className="text-xs text-slate-500">{LEVELS.find((l) => l[0] === threshold)?.[2]}</span>
      </fieldset>

      {q.isLoading && <Spinner />}
      {q.isError && <p className="text-red-400">{errorText(q.error)}</p>}
      {first && groups.length === 0 && (
        <p className="py-8 text-center text-slate-400">{first.hashed === 0 ? 'No images checked yet. Start a check above.' : 'No similar images found at this level.'}</p>
      )}
      {first && first.total > 0 && (
        <p className="text-xs text-slate-500">
          {first.total.toLocaleString()} group{first.total === 1 ? '' : 's'} of similar images, largest first. The first image of each group is the biggest file.
        </p>
      )}

      {groups.map((g) => {
        const picked = g.images.filter((im) => selected.has(key(im)))
        return (
          <section key={key(g.images[0])} className="rounded-xl border border-slate-800 bg-slate-900 p-3">
            <div className="mb-2 flex items-center gap-2 text-xs text-slate-400">
              <span className="flex-1">
                {g.images.length} images · {formatBytes(g.bytes)}
              </span>
              {g.images.length >= 2 && (
                <Link
                  to={compareUrl('file', picked.length === 2 ? picked[0] : g.images[0], picked.length === 2 ? picked[1] : g.images[1])}
                  className="flex items-center gap-1 rounded px-2 py-1 text-sky-400 hover:bg-slate-800"
                >
                  <ArrowLeftRight className="h-3.5 w-3.5" /> {picked.length === 2 ? 'Compare selected' : 'Compare first two'}
                </Link>
              )}
            </div>
            <ul className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 2xl:grid-cols-7">
              {g.images.map((im, i) => {
                const k = key(im)
                const on = selected.has(k)
                const canTrash = writable.has(im.disk)
                return (
                  <li key={k} className={cx('overflow-hidden rounded-lg border bg-slate-950', on ? 'border-red-500' : 'border-slate-800')}>
                    <button
                      onClick={() => canTrash && toggle(g.images, im)}
                      disabled={!canTrash}
                      aria-pressed={on}
                      aria-label={`${on ? 'Keep' : 'Select for trash'}: ${im.path}`}
                      className="relative block aspect-square w-full bg-slate-900"
                    >
                      <img src={thumbUrl(im.disk, im.path)} alt="" loading="lazy" className={cx('h-full w-full object-cover', on && 'opacity-50')} />
                      {on && (
                        <span className="absolute top-1.5 left-1.5 flex items-center gap-1 rounded bg-red-600 px-1.5 py-0.5 text-xs text-white">
                          <Trash2 className="h-3 w-3" /> Trash
                        </span>
                      )}
                      {i === 0 && !on && (
                        <span className="absolute top-1.5 left-1.5 flex items-center gap-1 rounded bg-slate-900/90 px-1.5 py-0.5 text-xs text-emerald-300">
                          <Check className="h-3 w-3" /> Largest
                        </span>
                      )}
                    </button>
                    <div className="p-2 text-xs">
                      <p className="truncate text-slate-200" title={im.path}>
                        {baseName(im.path)}
                      </p>
                      <p className="truncate text-slate-500" title={[im.disk, parentOf(im.path)].filter(Boolean).join('/')}>
                        {[im.disk, parentOf(im.path)].filter(Boolean).join('/')}
                      </p>
                      <p className="flex items-center justify-between text-slate-500">
                        <span>
                          {formatBytes(im.size)} · {formatShortDate(new Date(im.mtime * 1000).toISOString())}
                        </span>
                        <Link to={`${filesUrl(im.disk, parentOf(im.path))}?view=${encodeURIComponent(baseName(im.path))}`} aria-label="Open in folder" className="p-1 hover:text-slate-200">
                          <ExternalLink className="h-3.5 w-3.5" />
                        </Link>
                      </p>
                      {i > 0 && <p className="text-slate-500">{im.distance === 0 ? 'Looks identical' : `${im.distance} of 64 details differ`}</p>}
                    </div>
                  </li>
                )
              })}
            </ul>
          </section>
        )
      })}
      {q.hasNextPage && (
        <div className="flex justify-center">
          <Button busy={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>
            Show more groups
          </Button>
        </div>
      )}

      {selected.size > 0 && (
        <div className="fixed inset-x-0 bottom-[calc(4rem+env(safe-area-inset-bottom)+var(--player-h,0px))] z-30 flex justify-center px-4 md:bottom-[calc(1rem+var(--player-h,0px))] md:pl-60">
          <div className="enter-rise flex items-center gap-3 rounded-xl border border-slate-700 bg-slate-900 px-4 py-2 shadow-xl">
            <span className="text-sm">
              {selected.size} selected · {formatBytes(selBytes)}
            </span>
            <Button variant="ghost" onClick={() => setSelected(new Set())}>
              Clear
            </Button>
            <Button variant="danger" onClick={trash}>
              <Trash2 className="h-4 w-4" /> Move to trash
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}
