import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, FolderInput } from 'lucide-react'
import Choice from '../../components/Choice'
import { Going, usePick, useWork } from '../../components/work'
import { Heading } from '../../components/Listing'
import { ActionBar, Button, Input, LoadError, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { count } from '../../lib/counts'
import { locale, tr, trServer, trc, trn } from '../../lib/i18n'
import { moviesApi, type Move, type MoveState, type Which } from './api'
import { itemLink } from './parts'

const WHY: Partial<Record<MoveState, string>> = {
  audience: tr('Other people have access to that folder: moving it changes who can open it'),
  taken: tr('Something has that name already: perhaps the same film twice'),
  unsure: tr('The Movie Database doesn’t know it: choose the right one first'),
  number: tr('Its name doesn’t say which episode it is'),
  odd: tr('With that name Browsy wouldn’t know what it is'),
  arriving: tr('Still arriving: wait a minute'),
  denied: tr('You can’t change this file or that folder'),
}
const movable = (m: Move) => m.state === 'ready' || m.state === 'audience'

// Films and episodes put in their place by a pattern, with what goes with
// them. Everything that would move is listed first.
export default function Order() {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [kind, setKind] = useState<Which>('films')
  const [typed, setTyped] = useState<string | null>(null) // null: the one saved
  const [pattern, setPattern] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (typed === null) return
    const t = setTimeout(() => setPattern(typed.trim()), 400)
    return () => clearTimeout(t)
  }, [typed])
  const key = ['movies', 'order', kind, pattern]
  const work = useWork('movies', 'order', {
    onGone: (ids) => {
      const gone = new Set(ids)
      qc.setQueryData<typeof plan.data>(key, (old) => {
        if (!old) return old
        const moves = old.moves.filter((m) => !gone.has(m.id))
        const n = old.moves.length - moves.length
        const ready = old.moves.filter((m) => m.state === 'ready' && gone.has(m.id)).length
        return { ...old, moves, total: old.total - n, inPlace: old.inPlace + n, counts: { ...old.counts, ready: (old.counts.ready ?? 0) - ready } }
      })
    },
  })
  const plan = useQuery({ queryKey: key, queryFn: () => moviesApi.order(kind, pattern), placeholderData: (was, q) => (q?.queryKey[2] === kind ? keepPreviousData(was) : undefined), retry: false })
  const waiting = typed !== null && typed.trim() !== pattern
  const p = plan.data
  // Files move unless someone else would see them.
  const pick = usePick(p?.moves ?? [], p?.counts.ready ?? 0)
  const { reset } = pick
  useEffect(reset, [kind, pattern]) // eslint-disable-line react-hooks/exhaustive-deps
  const few = !!work.job && !!p && p.moves.length < 20 && p.total > p.moves.length
  useEffect(() => {
    if (few) qc.invalidateQueries({ queryKey: ['movies', 'order'] })
  }, [few, qc])
  const off = busy || !!work.job

  const go = async () => {
    const n = count(pick.n, 'file')
    if (!(await dialogs.confirm({ title: tr('Move {n}?', { n }), message: tr('They are moved and renamed on the disk as the list shows, with their subtitles, posters and other files. There is no way to undo it at once. If another program, such as Radarr or Sonarr, manages these folders, it loses track of them.'), confirm: tr('Move {n}', { n }) }))) return
    setBusy(true)
    try {
      await moviesApi.putInOrder(kind, p!.pattern, pick.asked)
      work.added(p!.moves.filter(pick.on).map((m) => m.id))
      reset()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
  }

  return (
    <>
      <Heading back="/movies/tidy">{tr('Put in order')}</Heading>
      <p className="mt-1 mb-4 max-w-3xl text-read text-faint">{tr('Each film in a folder of its own, and each episode in that of its season, with the right names. Subtitles, posters and other files go along. Films and series don’t change place on the TV, nor does what people saw.')}</p>
      <div className="mb-4 flex flex-wrap items-end gap-3">
        <Choice label={tr('Which files')} value={kind} disabled={off} onChange={(k) => (setKind(k), setTyped(null), setPattern(''))} options={[['films', tr('Films')], ['episodes', tr('Episodes')]]} />
        <label className="min-w-64 flex-1">
          <span className="mb-1 block text-read text-faint">{tr('Where each file goes, and its name')}</span>
          <Input value={typed ?? p?.pattern ?? ''} disabled={off} spellCheck={false} onChange={(e) => setTyped(e.target.value)} className="font-mono" />
        </label>
        {p && (typed ?? p.pattern) !== p.default && (
          <Button disabled={off} onClick={() => setTyped(p.default)}>
            {tr('Use the default')}
          </Button>
        )}
      </div>
      {p && <p className="-mt-2 mb-4 text-side break-words text-faint">{tr('{fields}. A / makes a folder. What is between < > is left out when nothing says it.', { fields: p.fields.map((f) => `{${f}}`).join(' ') })}</p>}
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
                  {p.total === 0 ? tr('Every file is in its place.') : tr('{total} to move{x}', { total: p.total.toLocaleString(locale), x: p.total > p.moves.length ? tr(', the first {n} shown', { n: p.moves.length }) : '' })}
                  {p.total > 0 && tr(', {inPlace} in place', { inPlace: p.inPlace.toLocaleString(locale) })}
                </span>
                {p.total > 0 && (
                  <Button variant="primary" className="ml-auto" busy={busy} disabled={!pick.n || waiting || plan.isPlaceholderData} onClick={go}>
                    <FolderInput className="h-4 w-4" />
                    {trn(pick.n, 'Move {n} file', 'Move {n} files')}
                  </Button>
                )}
              </>
            )}
          </ActionBar>
          {!!p.counts.unsure && (
            <p className="py-2 text-read">
              <Link to="/movies/tidy?lacks=found" className="text-accent hover:underline">
                {trc('films', 'Choose the right ones first')}
              </Link>
            </p>
          )}
          <ul className="divide-y divide-lift">
            {p.moves.map((m) => (
              <Row key={m.id} m={m} on={work.job ? work.waits.has(m.id) : pick.on(m)} busy={off} error={work.waits.has(m.id) ? undefined : trServer(work.failed[m.id])} onFlip={() => pick.flip(m)} />
            ))}
          </ul>
        </div>
      )}
    </>
  )
}

function Row({ m, on, busy, error, onFlip }: { m: Move; on: boolean; busy: boolean; error?: string; onFlip: () => void }) {
  const cut = m.to.lastIndexOf('/') + 1
  const why = error || WHY[m.state]
  return (
    <li className="flex gap-3 py-2 text-read">
      <input type="checkbox" aria-label={tr('Move {title}', { title: m.title })} checked={on} disabled={busy || !movable(m)} onChange={onFlip} />
      <div className="min-w-0 flex-1 lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] lg:gap-x-6">
        <div className="min-w-0">
          <Link to={itemLink(m.id)} className="font-medium break-words hover:text-accent">
            {m.title}
          </Link>
          <p className="text-side break-words text-faint">
            {m.disk}/{m.from}
          </p>
        </div>
        <div className={cx('flex min-w-0 gap-2 max-lg:mt-1', !movable(m) && 'opacity-60')}>
          <ArrowRight aria-label={tr('goes to')} className="mt-0.5 h-4 w-4 shrink-0 text-faint max-lg:rotate-90" />
          <p className="min-w-0 break-words">
            <span className="text-faint">{m.to.slice(0, cut)}</span>
            {m.to.slice(cut)}
          </p>
        </div>
        {why && <p className={cx('text-side lg:col-start-2 lg:pl-6', error ? 'text-bad' : 'text-warn')}>{why}</p>}
      </div>
    </li>
  )
}
