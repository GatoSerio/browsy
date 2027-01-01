import { Suspense, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Lightbulb, Undo2, X } from 'lucide-react'
import { api, type SuggestedItem, type Suggestion } from '../api'
import PageHeader from '../components/PageHeader'
import { Chips } from '../components/Choice'
import { Empty, Heading } from '../components/Listing'
import { Going, useWork } from '../components/work'
import { ActionBar, Button, LoadError, Waiting, errorText, useDialogs, useToast } from '../components/ui'
import { formatDate, parentOf } from '../lib/format'
import { useSuggested } from '../lib/suggested'
import { kindText } from '../lib/people'
import { AREAS } from '../modules'
import { filesUrl } from './Browser'
import { locale, tr, trServer, trc, trn } from '../lib/i18n'

// What an AI agent would change, for the person to say yes or no to: what
// each thing says now and would say, and a way to hear or see it first.

const FIELD: Record<string, string> = {
  title: tr('Title'),
  artist: tr('Artist'),
  album: tr('Album'),
  albumArtist: tr('Album artist'),
  genre: tr('Genre'),
  year: tr('Year'),
  track: tr('Number'),
  disc: tr('Disc'),
  bpm: tr('Speed (BPM)'),
  kind: tr('Kind of album'),
  author: tr('Author'),
  authors: tr('Authors'),
  series: tr('Series'),
  seriesIndex: tr('Number in the series'),
  language: tr('Language'),
  publisher: tr('Publisher'),
  isbn: 'ISBN',
  description: tr('Description'),
  movie: 'The Movie Database',
  tv: 'The Movie Database',
  file: trc('one', 'File'),
  episode: tr('Episode'),
  name: tr('Name'),
  folder: tr('Folder'),
  start: tr('Starts'),
  end: tr('Ends'),
  place: tr('Place'),
  notes: tr('Notes'),
  event: tr('Event'),
  text: tr('Text'),
  task: tr('Task'),
  due: tr('Due'),
  priority: tr('Priority'),
  contact: tr('Contact'),
  merge: tr('Merge'),
  org: tr('Company'),
  phones: tr('Phones'),
  emails: tr('E-mail'),
  links: tr('Links'),
  addresses: tr('Addresses'),
  birthday: tr('Birthday'),
  groups: tr('Groups'),
}

// What the server names in English: the kinds of numbers and addresses, and priorities.
const PRIORITY: Record<string, string> = { high: tr('High'), medium: tr('Medium'), low: tr('Low') }
const said = (field: string, text: string) => (field === 'priority' ? (PRIORITY[text] ?? text) : ['phones', 'emails', 'links', 'addresses', 'merge'].includes(field) ? text.replace(/ · (\w+)$/gm, (_, k: string) => ` · ${kindText(k)}`) : text)

const number = (n: number) => n.toLocaleString(locale)

export default function Suggestions() {
  const [params] = useSearchParams()
  const id = Number(params.get('id'))
  return (
    <div>
      <PageHeader title={tr('Suggestions')} />
      <div className="p-4 xl:px-6">{id ? <One key={id} id={id} /> : <All />}</div>
    </div>
  )
}

function All() {
  const q = useQuery({ queryKey: ['suggestions'], queryFn: api.suggestions })
  if (q.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (q.isError || !q.data) return <LoadError query={q} />
  if (!q.data.length)
    return (
      <Empty>
        {tr('An AI agent you let in can suggest better names and details here. Nothing changes until you accept it.')}{' '}
        <Link to="/account#agents" className="text-accent hover:underline">
          {tr('Agents, in Account')}
        </Link>
      </Empty>
    )
  return (
    <>
      <p className="mb-4 max-w-prose text-read text-faint">{tr('What your AI agents would change. Nothing changes until you accept it, and what you accepted can be undone.')}</p>
      <ul className="grid gap-3 lg:grid-cols-2 2xl:grid-cols-3">
        {q.data.map((s) => (
          <li key={s.id}>
            <Link to={`/suggestions?id=${s.id}`} className="flex h-full items-start gap-3 rounded-card bg-raised p-4 hover:bg-lift">
              <Lightbulb className={s.waiting ? 'h-5 w-5 shrink-0 text-accent' : 'h-5 w-5 shrink-0 text-faint'} />
              <span className="min-w-0 flex-1">
                <span className="block text-read font-medium break-words">{s.title}</span>
                <span className="line-clamp-2 text-read break-words text-soft">{s.why}</span>
                <span className="mt-1 block text-side text-faint">{[about(s), ...counts(s)].join(' · ')}</span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </>
  )
}

const about = (s: Suggestion) => [s.agent, AREAS.find((m) => m.id === s.module)?.label ?? s.module, formatDate(s.createdAt)].join(' · ')
const counts = (s: Suggestion) =>
  [
    s.waiting && trn(s.waiting, '{n} waits for you', '{n} wait for you'),
    s.accepted && trn(s.accepted, '{n} accepted', '{n} accepted'),
    s.refused && trn(s.refused, '{n} refused', '{n} refused'),
    s.undone && trn(s.undone, '{n} undone', '{n} undone'),
  ].filter(Boolean) as string[]

type State = SuggestedItem['state']
const STATES: [State, string][] = [
  ['new', tr('Waiting for you')],
  ['done', trc('suggestions', 'Accepted')],
  ['no', trc('suggestions', 'Refused')],
  ['undone', trc('suggestions', 'Undone')],
]

function One({ id }: { id: number }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()
  const { suggested } = useSuggested()
  const s = suggested.find((x) => x.id === id)
  const q = useQuery({ queryKey: ['suggestions', id], queryFn: () => api.suggestion(id) })
  const again = () => void qc.invalidateQueries({ queryKey: ['suggestions'] })
  const doing = useWork('files', 'suggestions', { onStep: again })
  const undoing = useWork('files', 'suggestions-undo', { onStep: again })
  const [chosen, setChosen] = useState<State>()
  const [out, setOut] = useState(new Set<number>()) // not ticked
  const [busy, setBusy] = useState('')
  if (q.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (q.isError || !q.data) return <LoadError query={q} />

  const by = (st: State) => q.data.filter((x) => x.state === st)
  const states = STATES.filter(([st]) => by(st).length)
  const state = states.some(([st]) => st === chosen) ? chosen! : (states[0]?.[0] ?? 'new')
  const rows = by(state)
  const waits = (x: SuggestedItem) => doing.waits.has(String(x.id)) || undoing.waits.has(String(x.id))
  const free = rows.filter((x) => !waits(x))
  const picked = free.filter((x) => !out.has(x.id))

  const answer = async (items: SuggestedItem[], what: 'yes' | 'no' | 'undo' | 'wait') => {
    setBusy(what)
    try {
      const ids = items.map((x) => x.id)
      await api.answerSuggestions(ids, what)
      if (what === 'yes') doing.added(ids)
      if (what === 'undo') undoing.added(ids)
      setChosen(state)
      await qc.invalidateQueries({ queryKey: ['suggestions'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy('')
  }
  const undoAll = async () => {
    if (await confirm({ title: tr('Undo what you accepted?'), message: trn(picked.length, '{n} thing goes back to what it said before. What was changed since stays.', '{n} things go back to what they said before. What was changed since stays.'), confirm: tr('Undo') })) await answer(picked, 'undo')
  }
  const tick = (x: SuggestedItem) =>
    setOut((o) => {
      const n = new Set(o)
      if (!n.delete(x.id)) n.add(x.id)
      return n
    })

  return (
    <>
      <Heading back="/suggestions">{s?.title ?? tr('Suggestion')}</Heading>
      {s && (
        <div className="mt-1 mb-4 max-w-prose space-y-1 text-read">
          <p className="break-words whitespace-pre-line text-soft">{s.why}</p>
          <p className="text-side text-faint">{about(s)}</p>
        </div>
      )}
      {(states.length > 1 || (rows.length > 0 && state !== 'new')) && <Chips label={tr('Which')} className="mb-2" value={state} onChange={(v) => (setChosen(v), setOut(new Set()))} options={states.map(([st, label]) => [st, `${label} ${number(by(st).length)}`] as const)} />}
      {rows.length > 0 && (
        <ActionBar>
          <label className="flex min-h-10 items-center gap-2">
            <input type="checkbox" disabled={!free.length} checked={!!free.length && picked.length === free.length} onChange={(e) => setOut(new Set(e.target.checked ? [] : free.map((x) => x.id)))} />
            {tr('{n} of {of} selected', { n: number(picked.length), of: number(rows.length) })}
          </label>
          {doing.job && <Going work={doing} />}
          {undoing.job && <Going work={undoing} />}
          <div className="ml-auto flex flex-wrap gap-2">
            {state === 'new' && (
              <>
                <Button variant="ghost" busy={busy === 'no'} disabled={!!busy || !picked.length} onClick={() => answer(picked, 'no')}>
                  <X className="h-4 w-4" /> {trc('suggestions', 'Refuse')}
                </Button>
                <Button variant="primary" busy={busy === 'yes'} disabled={!!busy || !picked.length} onClick={() => answer(picked, 'yes')}>
                  <Check className="h-4 w-4" /> {tr('Accept {n}', { n: number(picked.length) })}
                </Button>
              </>
            )}
            {state === 'done' && (
              <Button busy={busy === 'undo'} disabled={!!busy || !picked.length} onClick={undoAll}>
                <Undo2 className="h-4 w-4" /> {tr('Undo')}
              </Button>
            )}
            {(state === 'no' || state === 'undone') && (
              <Button busy={busy === 'wait'} disabled={!!busy || !picked.length} onClick={() => answer(picked, 'wait')}>
                {tr('Think again')}
              </Button>
            )}
          </div>
        </ActionBar>
      )}
      {!rows.length && <Empty>{tr('Nothing here that you can see.')}</Empty>}
      <ul className="divide-y divide-lift">
        {rows.map((x) => (
          <Row key={x.id} x={x} of={s} on={!waits(x) && !out.has(x.id)} waits={waits(x)} onTick={() => tick(x)} />
        ))}
      </ul>
    </>
  )
}

function Row({ x, of, on, waits, onTick }: { x: SuggestedItem; of?: Suggestion; on: boolean; waits: boolean; onTick: () => void }) {
  const m = AREAS.find((y) => y.id === of?.module)
  const one = of?.kind !== 'name' // else a name, on many songs or books
  return (
    <li className="flex items-start gap-2 py-3" aria-label={x.name}>
      <input type="checkbox" className="mt-3" aria-label={tr('Select {name}', { name: x.name })} disabled={waits} checked={on} onChange={onTick} />
      <span className="flex shrink-0 max-sm:flex-col">{m?.Check && of && <Suspense>{<m.Check kind={of.kind} item={x} />}</Suspense>}</span>
      <div className="min-w-0 flex-1 text-read lg:grid lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:gap-x-6">
        <div className="min-w-0 pt-2">
          <p className="font-medium break-words">{x.name}</p>
          <p className="text-side break-words text-faint">{of?.module === 'files' ? trServer(x.by) : one ? x.by : of.module === 'books' ? trn(Number(x.by), '{n} book', '{n} books') : trn(Number(x.by), 'On {n} song', 'On {n} songs')}</p>
          {one && x.disk && (
            <Link to={filesUrl(x.disk, parentOf(x.path))} className="block text-side break-words text-faint hover:text-accent" title={tr('Open its folder in Files')}>
              {x.disk}/{x.path}
            </Link>
          )}
          {x.why && <p className="text-side break-words text-soft">{x.why}</p>}
          {waits && <p className="text-side text-faint">{tr('Waiting its turn')}</p>}
          {!waits && x.failed && <p className="text-side text-bad">{trServer(x.failed)}</p>}
        </div>
        <dl className="grid grid-cols-[6rem_minmax(0,1fr)] gap-x-3 gap-y-1 pt-2">
          {x.changes.map((c) => (
            <div key={c.field} className="contents">
              <dt className="text-side leading-6 text-faint">{FIELD[c.field] ?? c.field}</dt>
              <dd className="min-w-0 break-words whitespace-pre-line">
                {c.from && <del className={`mr-2 text-faint ${/\n/.test(c.from + c.to) ? 'mb-1 block' : ''}`}>{said(c.field, c.from)}</del>}
                {c.to ? <ins className="font-medium no-underline">{said(c.field, c.to)}</ins> : <span className="text-faint">{tr('nothing')}</span>}
              </dd>
            </div>
          ))}
        </dl>
      </div>
    </li>
  )
}
