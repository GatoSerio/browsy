import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeftRight, Check, ExternalLink, Images, Trash2 } from 'lucide-react'
import { api, thumbUrl, type SimilarImage } from '../api'
import { useActivity } from '../lib/activity'
import AutoCheck from '../components/AutoCheck'
import { formatBytes, formatShortDate, parentOf } from '../lib/format'
import { compareUrl } from '../lib/urls'
import { ActionBar, Button, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { filesUrl } from './Browser'
import { Chips } from '../components/Choice'
import { Chosen } from '../components/Dock'
import { Going, useWork } from '../components/work'
import { locale, tr, trServer, trn } from '../lib/i18n'

const PAGE = 30
const LEVELS: [number, string, string][] = [
  [2, tr('Nearly identical'), tr('Re-saved or resized copies of the same photo')],
  [5, tr('Very similar'), tr('Also light edits, crops at the edges, filters')],
  [7, tr('Similar'), tr('Also burst shots and near-repeats; check before deleting')],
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
      if (images.every((x) => x === im || next.has(key(x)) || work.waits.has(key(x)))) return toast(tr('Keep at least one image of each group'), 'error')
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
      title: trn(items.length, 'Move {n} image to the trash?', 'Move {n} images to the trash?'),
      message: tr('Similar is not identical: check the selection first. This frees {size} once the trash is emptied.', { size: formatBytes(selBytes) }),
      confirm: tr('Move to trash'),
      danger: true,
    })
    if (!ok) return
    try {
      await api.similarTrash(items)
      setSelected(new Set())
      work.added(items.map(key))
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  const work = useWork('files', 'similar', {
    onGone: (keys) => {
      const gone = new Set(keys)
      qc.setQueriesData<typeof q.data>({ queryKey: ['similar'] }, (old) =>
        old && { ...old, pages: old.pages.map((p) => ({ ...p, groups: p.groups.map((g) => ({ ...g, images: g.images.filter((im) => !gone.has(key(im))) })).filter((g) => g.images.length > 1) })) })
    },
  })

  const pending = first ? first.images - first.hashed - first.unreadable : 0
  return (
    <div className="mx-auto max-w-5xl space-y-4 p-4 xl:max-w-none xl:px-6">
      <section className="rounded-card bg-raised p-4 text-read">
        <div className="flex flex-wrap items-center gap-3">
          <Images className="h-5 w-5 text-accent" />
          <div className="min-w-60 flex-1">
            <p className="font-medium">{tr('Find photos that look the same')}</p>
            <p className="text-faint">
              {tr('Finds resized, re-saved and lightly edited copies that are not byte-for-byte identical.')}
              {first && tr(' {hashed} of {images} images checked', { hashed: first.hashed.toLocaleString(locale), images: first.images.toLocaleString(locale) })}
              {first && first.unreadable > 0 && tr(', {unreadable} unreadable', { unreadable: first.unreadable.toLocaleString(locale) })}
              {first && '.'}
            </p>
          </div>
          <select
            aria-label={tr('Disk')}
            value={onDisk}
            onChange={(e) => (setOnDisk(e.target.value), setSelected(new Set()))}
            className="field"
          >
            <option value="">{tr('All disks')}</option>
            {(disks.data ?? []).map((d) => (
              <option key={d.name} value={d.name}>
                {d.name}
              </option>
            ))}
          </select>
          <Button variant="primary" onClick={scan} disabled={!!job}>
            {job ? tr('Checking…') : pending > 0 ? tr('Check {pending} new images', { pending: pending.toLocaleString(locale) }) : tr('Check images')}
          </Button>
        </div>
        <div className="mt-2">
          <AutoCheck kind="similar" lastScan={latest && `${latest.id} ${latest.status}`} />
        </div>
        {job && job.filesTotal > 0 && (
          <div className="mt-3">
            <div className="h-1.5 overflow-hidden rounded-mark bg-lift">
              <div className="h-full bg-accent" style={{ width: `${(job.filesDone / job.filesTotal) * 100}%` }} />
            </div>
            <p className="mt-1 text-side text-faint">
              {tr('{filesDone} of {filesTotal} images. Each image needs a thumbnail, so the first check of a big photo library takes a while. You can leave this page.', { filesDone: job.filesDone.toLocaleString(locale), filesTotal: job.filesTotal.toLocaleString(locale) })}
            </p>
          </div>
        )}
      </section>

      <div className="flex flex-wrap items-center gap-2">
        <Chips label={tr('How similar')} value={threshold} onChange={(t) => (setThreshold(t), setSelected(new Set()))} options={LEVELS.map(([t, label]) => [t, label] as const)} />
        <span className="text-side text-faint">{LEVELS.find((l) => l[0] === threshold)?.[2]}</span>
      </div>

      {q.isLoading && <Spinner />}
      {q.isError && <p className="text-bad">{errorText(q.error)}</p>}
      {first && groups.length === 0 && (
        <p className="py-8 text-center text-faint">{first.hashed === 0 ? tr('No images checked yet. Start a check above.') : tr('No similar images found at this level.')}</p>
      )}
      {first && first.total > 0 && (
        <p className="text-side text-faint">
          {trn(first.total, '{n} group of similar images, largest first. The first image of each group is the biggest file.', '{n} groups of similar images, largest first. The first image of each group is the biggest file.')}
        </p>
      )}

      {work.job && (
        <ActionBar>
          <Going work={work} />
        </ActionBar>
      )}
      {groups.map((g) => {
        const picked = g.images.filter((im) => selected.has(key(im)))
        return (
          <section key={key(g.images[0])} className="rounded-card bg-raised p-3">
            <div className="mb-2 flex items-center gap-2 text-side text-faint">
              <span className="flex-1">
                {tr('{n} images · {size}', { n: g.images.length, size: formatBytes(g.bytes) })}
              </span>
              {g.images.length >= 2 && (
                <Link
                  to={compareUrl('file', picked.length === 2 ? picked[0] : g.images[0], picked.length === 2 ? picked[1] : g.images[1])}
                  className="flex items-center gap-1 rounded-mark px-2 py-1 text-accent hover:bg-lift"
                >
                  <ArrowLeftRight className="h-3.5 w-3.5" /> {picked.length === 2 ? tr('Compare selected') : tr('Compare first two')}
                </Link>
              )}
            </div>
            <ul className="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 2xl:grid-cols-7">
              {g.images.map((im, i) => {
                const k = key(im)
                const on = selected.has(k)
                const waits = work.waits.has(k)
                const canTrash = writable.has(im.disk) && !waits
                return (
                  <li key={k} className={cx('overflow-hidden rounded-control border bg-ground', on ? 'border-bad' : 'border-lift')}>
                    <button
                      onClick={() => canTrash && toggle(g.images, im)}
                      disabled={!canTrash}
                      aria-pressed={on}
                      aria-label={`${on ? tr('Keep') : tr('Select for trash')}: ${im.path}`}
                      className="relative block aspect-square w-full bg-raised"
                    >
                      <img src={thumbUrl(im.disk, im.path)} alt="" loading="lazy" className={cx('h-full w-full object-cover', (on || waits) && 'opacity-50')} />
                      {on && (
                        <span className="absolute top-1.5 left-1.5 flex items-center gap-1 rounded-mark bg-bad-main px-1.5 py-0.5 text-side text-white">
                          <Trash2 className="h-3 w-3" /> {tr('Trash')}
                        </span>
                      )}
                      {i === 0 && !on && (
                        <span className="absolute top-1.5 left-1.5 flex items-center gap-1 rounded-mark bg-raised/90 px-1.5 py-0.5 text-side text-good">
                          <Check className="h-3 w-3" /> {tr('Largest')}
                        </span>
                      )}
                    </button>
                    <div className="p-2 text-side">
                      <p className="truncate text-soft" title={im.path}>
                        {baseName(im.path)}
                      </p>
                      {waits ? <p className="text-faint">{tr('Waiting its turn')}</p> : work.failed[k] && <p className="text-bad">{trServer(work.failed[k])}</p>}
                      <p className="truncate text-faint" title={[im.disk, parentOf(im.path)].filter(Boolean).join('/')}>
                        {[im.disk, parentOf(im.path)].filter(Boolean).join('/')}
                      </p>
                      <p className="flex items-center justify-between text-faint">
                        <span>
                          {formatBytes(im.size)} · {formatShortDate(new Date(im.mtime * 1000).toISOString())}
                        </span>
                        <Link to={`${filesUrl(im.disk, parentOf(im.path))}?view=${encodeURIComponent(baseName(im.path))}`} aria-label={tr('Open in folder')} className="p-1 hover:text-soft">
                          <ExternalLink className="h-3.5 w-3.5" />
                        </Link>
                      </p>
                      {i > 0 && <p className="text-faint">{im.distance === 0 ? tr('Looks identical') : tr('{distance} of 64 details differ', { distance: im.distance })}</p>}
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
            {tr('Show more groups')}
          </Button>
        </div>
      )}

      {selected.size > 0 && (
        <Chosen count={selected.size} what={formatBytes(selBytes)} onClear={() => setSelected(new Set())}>
          <Button variant="danger" onClick={trash}>
            <Trash2 className="h-4 w-4" /> {tr('Move to trash')}
          </Button>
        </Chosen>
      )}
    </div>
  )
}
