import { useEffect, useState } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, FolderDown, FolderInput } from 'lucide-react'
import FolderPicker from '../../components/FolderPicker'
import { ActionBar, Button, Input, LoadError, Waiting, cx, errorText, selectCls, useDialogs, useToast } from '../../components/ui'
import { booksApi, type Move, type MoveState } from './api'
import Choice from '../../components/Choice'
import { Going, usePick, useWork } from '../../components/work'
import { locale, tr, trServer, trn } from '../../lib/i18n'
import { count } from '../../lib/counts'

const WHY: Partial<Record<MoveState, string>> = {
  audience: tr('Other people have access to that folder: moving it changes who can open it'),
  taken: tr('Something has that name already: perhaps the same book twice'),
  arriving: tr('Still arriving: wait a minute'),
  denied: tr('You can’t change this file or that folder'),
}
const movable = (m: Move) => m.state === 'ready' || m.state === 'audience'

// Files put in their place by a pattern (admins). Everything that would
// move is listed first.
export default function Tidy({ reading, incoming, onIncoming, onBook }: { reading: boolean; incoming: boolean; onIncoming: (on: boolean) => void; onBook: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [typed, setTyped] = useState<string | null>(null) // null: the one saved
  const [pattern, setPattern] = useState('')
  const [folder, setFolder] = useState(0)
  const [busy, setBusy] = useState(false)
  const [picking, setPicking] = useState(false)
  useEffect(() => {
    if (typed === null) return
    const t = setTimeout(() => setPattern(typed.trim()), 400)
    return () => clearTimeout(t)
  }, [typed])

  const folders = useQuery({ queryKey: ['books', 'folders'], queryFn: booksApi.folders })
  const drops = folders.data?.filter((f) => f.incoming) ?? []
  const homes = folders.data?.filter((f) => !f.incoming) ?? []
  const ask = { pattern, incoming, folder }
  const key = ['books', 'tidy', ask]
  const work = useWork('books', 'tidy', {
    onGone: (ids) => {
      const gone = new Set(ids)
      qc.setQueryData<typeof plan.data>(key, (old) => {
        if (!old) return old
        const moves = old.moves.filter((m) => !gone.has(String(m.id)))
        const n = old.moves.length - moves.length
        const ready = old.moves.filter((m) => m.state === 'ready' && gone.has(String(m.id))).length
        return { ...old, moves, total: old.total - n, inPlace: old.inPlace + n, counts: { ...old.counts, ready: (old.counts.ready ?? 0) - ready } }
      })
    },
  })
  const plan = useQuery({
    queryKey: key,
    queryFn: () => booksApi.tidyPlan(ask),
    placeholderData: keepPreviousData,
    refetchInterval: incoming && !work.job ? 10_000 : false,
    retry: false,
  })
  const waiting = typed !== null && typed.trim() !== pattern
  const p = plan.data
  // Files are moved unless someone else would see them.
  const pick = usePick(p?.moves ?? [], p?.counts.ready ?? 0)
  const { reset } = pick
  useEffect(reset, [incoming, pattern, folder]) // eslint-disable-line react-hooks/exhaustive-deps
  const few = !!work.job && !!p && p.moves.length < 20 && p.total > p.moves.length
  useEffect(() => {
    if (few) qc.invalidateQueries({ queryKey: ['books', 'tidy'] })
  }, [few, qc])
  const off = busy || !!work.job

  const go = async () => {
    const n = count(pick.n, 'file')
    if (!(await dialogs.confirm({ title: tr('Move {n}?', { n }), message: tr('They are moved and renamed on the disk as the list shows. There is no way to undo it at once.{x}', { x: incoming ? '' : tr(' If another program, such as Calibre, manages these folders, it loses track of them.') }), confirm: tr('Move {n}', { n }) }))) return
    setBusy(true)
    try {
      await booksApi.tidyMove({ pattern: p!.pattern, incoming, folder: p!.folder, ...pick.asked })
      work.added(p!.moves.filter(pick.on).map((m) => m.id))
      reset()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
  }

  if (picking)
    return (
      <FolderPicker
        op="choose"
        title={tr('Choose a folder for new books')}
        count={1}
        initialDisk={homes[0]?.disk ?? ''}
        initialPath={homes[0]?.path ?? ''}
        onClose={() => setPicking(false)}
        onPick={async (disk, dir) => {
          setPicking(false)
          try {
            await booksApi.addFolder(disk, dir, true)
          } catch (e) {
            toast(errorText(e), 'error')
          }
          qc.invalidateQueries({ queryKey: ['books'] })
        }}
      />
    )
  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <Choice label={tr('Which files')} value={incoming} onChange={onIncoming} disabled={off} options={[[true, tr('New books')], [false, tr('The whole library')]]} />
        <p className="min-w-60 flex-1 text-read text-faint">
          {incoming ? (drops.length ? tr('Books put in {drops} wait here. Check their details, then move them to the library.', { drops: drops.map((d) => [d.disk, d.path].filter(Boolean).join('/')).join(' or ') }) : tr('A folder to drop new books in, from any program. They wait here until you check them and move them to the library.')) : tr('Renames and moves the files so that they follow the pattern. If Calibre or another program manages these folders, don’t use this: it would lose track of them.')}
        </p>
        {incoming && folders.data && (
          <Button variant={drops.length ? 'ghost' : 'primary'} onClick={() => setPicking(true)}>
            <FolderDown className="h-4 w-4" /> {drops.length ? tr('Another folder') : tr('Choose the folder')}
          </Button>
        )}
      </div>
      {incoming && !drops.length ? null : (
        <>
          <div className="mb-4 flex flex-wrap items-end gap-3">
            <label className="min-w-64 flex-1">
              <span className="mb-1 block text-read text-faint">{tr('Where each file goes, and its name')}</span>
              <Input value={typed ?? p?.pattern ?? ''} disabled={off} spellCheck={false} onChange={(e) => setTyped(e.target.value)} className="font-mono" />
            </label>
            {p && (typed ?? p.pattern) !== p.default && (
              <Button disabled={off} onClick={() => setTyped(p.default)}>
                {tr('Use the default')}
              </Button>
            )}
            {incoming && homes.length > 1 && (
              <label>
                <span className="mb-1 block text-read text-faint">{tr('In')}</span>
                <select className={selectCls} disabled={off} value={folder || p?.folder || ''} onChange={(e) => setFolder(Number(e.target.value))}>
                  {homes.map((h) => (
                    <option key={h.id} value={h.id}>
                      {[h.disk, h.path].filter(Boolean).join('/')}
                    </option>
                  ))}
                </select>
              </label>
            )}
          </div>
          <p className="-mt-2 mb-4 text-side break-words text-faint">
            {tr('{fields}. A / makes a folder. What is between < > is left out when the book doesn’t say it.', { fields: p?.fields.map((f) => `{${f}}`).join(' ') })}
          </p>
          {plan.isLoading && <Waiting className="py-12" label={tr('Working it out…')} />}
          {plan.isError && !waiting && (typed !== null ? <p role="alert" className="mb-4 text-read text-bad">{errorText(plan.error)}</p> : <LoadError query={plan} />)}
          {p && !plan.isError && (
            <div className={cx((waiting || plan.isPlaceholderData) && 'opacity-60')}>
              <ActionBar>
                {work.job ? (
                  <Going work={work} />
                ) : (
                  <>
                    {p.moves.some(movable) && (
                      <label className="flex min-h-10 items-center gap-3 text-read">
                        <input type="checkbox" disabled={off} checked={pick.n > 0} onChange={pick.toggle} />
                        {tr('{n} of {n2} chosen', { n: pick.n.toLocaleString(locale), n2: ((p.counts.ready ?? 0) + (p.counts.audience ?? 0)).toLocaleString(locale) })}
                      </label>
                    )}
                    <span className="text-read text-faint">
                      {p.total === 0 ? (incoming ? tr('No new books are waiting.') : tr('Every file is in its place.')) : tr('{total} to move{x}', { total: p.total.toLocaleString(locale), x: p.total > p.moves.length ? tr(', the first {n} shown', { n: p.moves.length }) : '' })}
                      {!incoming && p.total > 0 && tr(', {inPlace} in place', { inPlace: p.inPlace.toLocaleString(locale) })}
                    </span>
                    {p.total > 0 && (
                      <Button variant="primary" className="ml-auto" busy={busy} disabled={!pick.n || waiting || plan.isPlaceholderData || reading} onClick={go}>
                        <FolderInput className="h-4 w-4" />
                        {trn(pick.n, 'Move {n} file', 'Move {n} files')}
                      </Button>
                    )}
                  </>
                )}
              </ActionBar>
              <ul className="divide-y divide-lift">
                {p.moves.map((m) => (
                  <Row key={m.id} m={m} on={work.job ? work.waits.has(String(m.id)) : pick.on(m)} busy={off} error={work.waits.has(String(m.id)) ? undefined : trServer(work.failed[m.id])} onBook={() => onBook(m.book)} onFlip={() => pick.flip(m)} />
                ))}
              </ul>
            </div>
          )}
        </>
      )}
    </div>
  )
}

function Row({ m, on, busy, error, onFlip, onBook }: { m: Move; on: boolean; busy: boolean; error?: string; onFlip: () => void; onBook: () => void }) {
  const cut = m.to.lastIndexOf('/') + 1
  const why = error || WHY[m.state]
  return (
    <li className="flex gap-3 py-2 text-read">
      <input type="checkbox" aria-label={tr('Move {title}', { title: m.title })} checked={on} disabled={busy || !movable(m)} onChange={onFlip} />
      <div className="min-w-0 flex-1 lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] lg:gap-x-6">
        <div className="min-w-0">
          <button onClick={onBook} className="max-w-full text-left font-medium break-words hover:text-accent" title={tr('See and change its details')}>
            {m.title}
          </button>
          <p className="text-side break-words text-faint">
            {m.disk}/{m.from}
          </p>
        </div>
        <div className={cx('flex min-w-0 gap-2 max-lg:mt-1', !movable(m) && 'opacity-60')}>
          <ArrowRight aria-label={tr('goes to')} className="mt-0.5 h-4 w-4 shrink-0 text-faint max-lg:rotate-90" />
          <div className="min-w-0">
            <p className="break-words">
              <span className="text-faint">
                {m.toDisk}/{m.to.slice(0, cut)}
              </span>
              {m.to.slice(cut)}
            </p>
            {m.tracks && <p className="text-side text-faint">{tr('A folder with its {tracks} MP3s', { tracks: m.tracks })}</p>}
            {m.along > 0 && <p className="text-side text-faint">{m.along === 1 ? tr('With 1 file that goes with it') : tr('With {along} files that go with it', { along: m.along })}</p>}
          </div>
        </div>
        {why && <p className={cx('text-side lg:col-start-2 lg:pl-6', error ? 'text-bad' : 'text-warn')}>{why}</p>}
      </div>
    </li>
  )
}
