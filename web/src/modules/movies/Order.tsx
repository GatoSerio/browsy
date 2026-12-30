import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, FolderInput } from 'lucide-react'
import Choice from '../../components/Choice'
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
const AT_ONCE = 20

// Films and episodes put in their place by a pattern, with what goes with
// them. Everything that would move is listed first.
export default function Order() {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [kind, setKind] = useState<Which>('films')
  const [typed, setTyped] = useState<string | null>(null) // null: the one saved
  const [pattern, setPattern] = useState('')
  // Changed by hand: files move unless someone else would see them.
  const [flipped, setFlipped] = useState<Set<string>>(new Set())
  const [progress, setProgress] = useState<{ done: number; of: number } | null>(null)
  const [failed, setFailed] = useState<Record<string, string>>({})
  useEffect(() => {
    if (typed === null) return
    const t = setTimeout(() => setPattern(typed.trim()), 400)
    return () => clearTimeout(t)
  }, [typed])
  useEffect(() => {
    setFlipped(new Set())
    setFailed({})
  }, [kind, pattern])
  const plan = useQuery({ queryKey: ['movies', 'order', kind, pattern], queryFn: () => moviesApi.order(kind, pattern), placeholderData: (was, q) => (q?.queryKey[2] === kind ? keepPreviousData(was) : undefined), retry: false })
  const waiting = typed !== null && typed.trim() !== pattern
  const p = plan.data
  const chosen = (m: Move) => movable(m) && (m.state === 'ready') !== flipped.has(m.id)
  const picked = p?.moves.filter(chosen) ?? []

  const go = async () => {
    const list = picked // what is on the screen, whatever changes meanwhile
    const n = count(list.length, 'file')
    if (!(await dialogs.confirm({ title: tr('Move {n}?', { n }), message: tr('They are moved and renamed on the disk as the list shows, with their subtitles, posters and other files. There is no way to undo it at once. If another program, such as Radarr or Sonarr, manages these folders, it loses track of them.'), confirm: tr('Move {n}', { n }) }))) return
    const errors: Record<string, string> = {}
    let moved = 0
    setProgress({ done: 0, of: list.length })
    try {
      for (let i = 0; i < list.length; i += AT_ONCE) {
        const r = await moviesApi.putInOrder(kind, p!.pattern, list.slice(i, i + AT_ONCE))
        moved += r.moved
        r.failed.forEach((f) => (errors[f.id] = trServer(f.error)))
        setProgress({ done: Math.min(i + AT_ONCE, list.length), of: list.length })
      }
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await qc.invalidateQueries({ queryKey: ['movies'] })
    setProgress(null)
    setFlipped(new Set())
    setFailed(errors)
    const bad = Object.keys(errors).length
    toast(trn(moved, '{n} file moved{x}', '{n} files moved{x}', { x: bad ? tr(', {bad} not', { bad }) : '' }), bad ? 'error' : undefined)
  }

  return (
    <>
      <Heading back="/movies/tidy">{tr('Put in order')}</Heading>
      <p className="mt-1 mb-4 max-w-3xl text-read text-faint">{tr('Each film in a folder of its own, and each episode in that of its season, with the right names. Subtitles, posters and other files go along. Films and series don’t change place on the TV, nor does what people saw.')}</p>
      <div className="mb-4 flex flex-wrap items-end gap-3">
        <Choice label={tr('Which files')} value={kind} disabled={!!progress} onChange={(k) => (setKind(k), setTyped(null), setPattern(''))} options={[['films', tr('Films')], ['episodes', tr('Episodes')]]} />
        <label className="min-w-64 flex-1">
          <span className="mb-1 block text-read text-faint">{tr('Where each file goes, and its name')}</span>
          <Input value={typed ?? p?.pattern ?? ''} disabled={!!progress} spellCheck={false} onChange={(e) => setTyped(e.target.value)} className="font-mono" />
        </label>
        {p && (typed ?? p.pattern) !== p.default && (
          <Button disabled={!!progress} onClick={() => setTyped(p.default)}>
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
            {p.moves.some(movable) && (
              <label className="flex min-h-10 items-center gap-3 text-read">
                <input type="checkbox" disabled={!!progress} checked={picked.length > 0} onChange={() => setFlipped(new Set(picked.length ? p.moves.filter((m) => m.state === 'ready').map((m) => m.id) : []))} />
                {tr('{n} of {n2} chosen', { n: picked.length, n2: p.moves.filter(movable).length })}
              </label>
            )}
            <span className="text-read text-faint">
              {p.total === 0 ? tr('Every file is in its place.') : tr('{total} to move{x}', { total: p.total.toLocaleString(locale), x: p.total > p.moves.length ? tr(', the first {n} shown', { n: p.moves.length }) : '' })}
              {p.total > 0 && tr(', {inPlace} in place', { inPlace: p.inPlace.toLocaleString(locale) })}
            </span>
            {p.total > 0 && (
              <Button variant="primary" className="ml-auto" busy={!!progress} disabled={!picked.length || waiting || plan.isPlaceholderData} onClick={go}>
                <FolderInput className="h-4 w-4" />
                {progress ? tr('{done} of {of}', { done: progress.done, of: progress.of }) : trn(picked.length, 'Move {n} file', 'Move {n} files')}
              </Button>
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
              <Row key={m.id} m={m} on={chosen(m)} busy={!!progress} error={failed[m.id]} onFlip={() => setFlipped((s) => (s.has(m.id) ? new Set([...s].filter((x) => x !== m.id)) : new Set(s).add(m.id)))} />
            ))}
          </ul>
        </div>
      )}
    </>
  )
}

function Row({ m, on, busy, error, onFlip }: { m: Move; on: boolean; busy: boolean; error?: string; onFlip: () => void }) {
  const cut = m.to.lastIndexOf('/') + 1
  const why = error ?? WHY[m.state]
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
