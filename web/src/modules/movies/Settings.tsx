import { useState, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Clock, Folder, FolderPlus, Plus, X } from 'lucide-react'
import FolderPicker from '../../components/FolderPicker'
import Choice from '../../components/Choice'
import { Button, Field, IconButton, Input, LoadError, Modal, Spinner, cx, errorText } from '../../components/ui'
import { locale, rich, tr, trServer, trc } from '../../lib/i18n'
import { Link } from 'react-router'
import { Credit } from './parts'
import { moviesApi, type Hours, type Span, type Watcher } from './api'

// What admins set: the folders, where posters come from, and who may watch when.
export default function SettingsDialog({ onClose }: { onClose: () => void }) {
  const [tab, setTab] = useState<'folders' | 'online' | 'services' | 'hours'>('folders')
  const [picking, setPicking] = useState(false)
  const [error, setError] = useState('')
  const qc = useQueryClient()
  const change = async (f: () => Promise<unknown>) => {
    setError('')
    try {
      await f()
      qc.invalidateQueries({ queryKey: ['movies'] })
      // They are found a moment later.
      setTimeout(() => qc.invalidateQueries({ queryKey: ['movies', 'all'] }), 1500)
      return true
    } catch (e) {
      setError(errorText(e))
      return false
    }
  }
  if (picking)
    return (
      <FolderPicker
        op="choose"
        title={tr('Choose a folder with films or series')}
        count={1}
        initialDisk=""
        initialPath=""
        onClose={() => setPicking(false)}
        onPick={(disk, dir) => {
          setPicking(false)
          void change(() => moviesApi.addFolder(disk, dir))
        }}
      />
    )
  return (
    <Modal title={tr('Movies: settings')} onClose={onClose} wide>
      <Choice fill label={tr('What to set')} value={tab} onChange={(t) => (setError(''), setTab(t))} options={[['folders', tr('Folders')], ['online', tr('Posters')], ['services', tr('Services')], ['hours', tr('Hours')]]} className="mb-4" />
      {tab === 'folders' ? <Folders change={change} onAdd={() => setPicking(true)} /> : tab === 'online' ? <OnlineForm change={change} onClose={onClose} /> : tab === 'services' ? <ServiceForms change={change} /> : <People change={change} />}
      {error && (
        <p role="alert" className="mt-3 text-read text-bad">
          {error}
        </p>
      )}
      <div className="mt-6 flex justify-end">
        <Button variant="primary" onClick={onClose}>
          {tr('Done')}
        </Button>
      </div>
    </Modal>
  )
}

type Change = (f: () => Promise<unknown>) => Promise<boolean>

function Folders({ change, onAdd }: { change: Change; onAdd: () => void }) {
  const list = useQuery({ queryKey: ['movies', 'folders'], queryFn: moviesApi.folders })
  const asks = useQuery({ queryKey: ['movies', 'unknown'], queryFn: moviesApi.unknown })
  return (
    <>
      <p className="mb-3 text-read text-faint">{tr('The films and series in these folders, and the folders inside them, are the library. Each folder shows as a library of its own on the TV. Each person sees what they can open in Files.')}</p>
      <p className="mb-3 text-read text-faint">{tr('A folder called TV, Series or Shows holds one folder for each series. Elsewhere, Browsy knows an episode by its name, such as “Name S01E02”.')}</p>
      {list.isLoading && <Spinner className="m-3" />}
      {list.isError && <LoadError query={list} />}
      <ul className="mb-3">
        {list.data?.map((f) => (
          <li key={f.id} className="flex items-center gap-3 border-b border-lift py-1 text-read">
            <Folder className="h-5 w-5 shrink-0 text-accent" />
            <span className="min-w-0 flex-1 break-words">{[f.disk, f.path].filter(Boolean).join('/')}</span>
            <IconButton label={tr('Take {path} out of the library', { path: f.path || f.disk })} title={tr('Take out of the library; its files are not touched')} onClick={() => change(() => moviesApi.removeFolder(f.id))}>
              <X className="h-4 w-4" />
            </IconButton>
          </li>
        ))}
      </ul>
      <Button onClick={onAdd}>
        <FolderPlus className="h-4 w-4" /> {tr('Add folder')}
      </Button>
      {!!asks.data?.length && (
        <details className="mt-6 text-read">
          <summary className="cursor-pointer text-soft">{tr('What the TV asked for and Browsy doesn’t know')}</summary>
          <p className="my-2 text-faint">{tr('If something doesn’t work on the TV, this helps to find out why. It goes when Browsy restarts.')}</p>
          <ul className="font-mono text-label break-all">
            {asks.data.map((a) => (
              <li key={a.what}>
                {a.what} × {a.times}
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  )
}

const TONGUES = ['pt-PT', 'pt-BR', 'en-US', 'es-ES', 'fr-FR', 'de-DE', 'it-IT', 'nl-NL']
const tongue = (code: string) => {
  const s = new Intl.DisplayNames([locale], { type: 'language' }).of(code) ?? code
  return s.charAt(0).toLocaleUpperCase() + s.slice(1)
}

function OnlineForm({ change, onClose }: { change: Change; onClose: () => void }) {
  const q = useQuery({ queryKey: ['movies', 'online'], queryFn: moviesApi.online, refetchInterval: (s) => (s.state.data?.left ? 3000 : false) })
  const [key, setKey] = useState('')
  const [lang, setLang] = useState('')
  const [busy, setBusy] = useState(false)
  if (!q.data) return q.isError ? <LoadError query={q} /> : <Spinner className="m-3" />
  const o = q.data
  const language = lang || (o.on ? o.language : TONGUES.find((t) => t === locale || t.startsWith(locale.slice(0, 2))) ?? 'en-US')
  const save = async (b: { key?: string; language?: string }) => {
    setBusy(true)
    if (await change(() => moviesApi.setOnline(b))) setKey('')
    setBusy(false)
  }
  return (
    <div className="space-y-4 text-read">
      <p className="text-faint">{tr('Browsy uses the posters and descriptions beside your files first. With a free key for The Movie Database (TMDB), it looks up what is missing there, once for each film and series, and keeps it here.')}</p>
      {!o.on && (
        <p className="text-faint">
          {rich('Make an account at <a>themoviedb.org</a>, ask for a key under Settings, API, and paste it here. Only titles and years are sent there.', { a: (x) => <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noreferrer" className="text-accent underline">{x}</a> })}
        </p>
      )}
      <Field label={tr('Language of titles and descriptions')}>
        <select className="field w-full" value={language} onChange={(e) => (setLang(e.target.value), o.on && void save({ language: e.target.value }))}>
          {[...new Set([...TONGUES, language])].map((t) => (
            <option key={t} value={t}>
              {tongue(t)}
            </option>
          ))}
        </select>
      </Field>
      {o.on ? (
        <>
          <p role="status" className="flex items-center gap-2">
            {o.left > 0 && <Spinner className="h-4 w-4" />}
            {o.left > 0 ? tr('Looking up, {left} to go', { left: o.left.toLocaleString(locale) }) : tr('Found: {known}. Not found: {unknown}.', { known: o.known.toLocaleString(locale), unknown: o.unknown.toLocaleString(locale) })}
          </p>
          {o.unknown > 0 && (
            <Link to="/movies/tidy?lacks=found" onClick={onClose} className="text-accent hover:underline">
              {tr('See which weren’t found')}
            </Link>
          )}
          {o.trouble && <p className="text-warn">{trServer(o.trouble)}</p>}
          <Button busy={busy} onClick={() => save({ key: '' })}>
            {tr('Take the key out')}
          </Button>
        </>
      ) : (
        <form className="space-y-3" onSubmit={(e) => (e.preventDefault(), void save({ key: key.trim(), language }))}>
          <Field label={tr('API key or access token')}>
            <Input type="password" autoComplete="off" value={key} onChange={(e) => setKey(e.target.value)} />
          </Field>
          <Button type="submit" variant="primary" busy={busy} disabled={!key.trim()}>
            {tr('Turn on')}
          </Button>
        </form>
      )}
      <Credit />
    </div>
  )
}

// ---- services ----

const Out = ({ to, children }: { to: string; children: ReactNode }) => (
  <a href={to} target="_blank" rel="noreferrer" className="text-accent underline">
    {children}
  </a>
)

function ServiceForms({ change }: { change: Change }) {
  const words = useQuery({ queryKey: ['movies', 'words-account'], queryFn: moviesApi.words })
  const trakt = useQuery({ queryKey: ['movies', 'trakt-app'], queryFn: moviesApi.traktApp })
  if (!words.data || !trakt.data) return words.isError || trakt.isError ? <LoadError query={words.isError ? words : trakt} /> : <Spinner className="m-3" />
  return (
    <div className="space-y-8 text-read">
      <section aria-label="OpenSubtitles">
        <h3 className="mb-1 text-base font-semibold">OpenSubtitles</h3>
        <p className="mb-3 text-faint">
          {rich('To look for subtitles in a film’s page. Make an account at <a>opensubtitles.com</a>, ask for an API key there (API consumers), and put it here with the username and password: without them it lets very few be taken. What the film is and a number made from its file are sent there, only when someone looks.', { a: (x) => <Out to="https://www.opensubtitles.com/consumers">{x}</Out> })}
        </p>
        <KeyForm
          on={words.data.on && (words.data.name ? tr('Connected as {name}.', { name: words.data.name }) : tr('Connected.'))}
          fields={[['key', tr('API key'), true], ['name', tr('Username'), false], ['password', tr('Password'), true]]}
          needed={['key']}
          onSave={(v) => change(() => moviesApi.setWords({ key: v.key ?? '', name: v.name ?? '', password: v.password ?? '' }))}
        />
      </section>
      <section aria-label="Trakt">
        <h3 className="mb-1 text-base font-semibold">Trakt</h3>
        <p className="mb-3 text-faint">
          {rich('For each person to connect their own account, in Movies. Make an app at <a>trakt.tv</a> with {address} as its redirect address, and put its client ID here. Newer apps have no secret: leave it empty.', { a: (x) => <Out to="https://app.trakt.tv/settings/apps">{x}</Out>, address: <code className="font-mono select-all">urn:ietf:wg:oauth:2.0:oob</code> })}
        </p>
        <KeyForm
          on={trakt.data.on && tr('Set up. Each person connects under Trakt and Letterboxd, in Movies.')}
          fields={[['id', tr('Client ID'), false], ['secret', tr('Client secret, if it has one'), true]]}
          needed={['id']}
          onSave={(v) => change(() => moviesApi.setTraktApp({ id: v.id ?? '', secret: v.secret ?? '' }))}
        />
      </section>
    </div>
  )
}

function KeyForm({ on, fields, needed, onSave }: { on: string | false; fields: [string, string, boolean][]; needed: string[]; onSave: (v: Record<string, string>) => Promise<boolean> }) {
  const [v, setV] = useState<Record<string, string>>({})
  const [busy, setBusy] = useState(false)
  const save = async (x: Record<string, string>) => {
    setBusy(true)
    if (await onSave(x)) setV({})
    setBusy(false)
  }
  if (on)
    return (
      <div className="flex flex-wrap items-center gap-3">
        <span role="status" className="min-w-48 flex-1">
          {on}
        </span>
        <Button busy={busy} onClick={() => save({})}>
          {tr('Take the key out')}
        </Button>
      </div>
    )
  return (
    <form className="space-y-3" onSubmit={(e) => (e.preventDefault(), void save(v))}>
      {fields.map(([k, label, hidden]) => (
        <Field key={k} label={label}>
          <Input type={hidden ? 'password' : 'text'} autoComplete="off" autoCapitalize="none" spellCheck={false} value={v[k] ?? ''} onChange={(e) => setV({ ...v, [k]: e.target.value })} />
        </Field>
      ))}
      <Button type="submit" variant="primary" busy={busy} disabled={needed.some((k) => !v[k]?.trim())}>
        {tr('Turn on')}
      </Button>
    </form>
  )
}

// ---- hours ----

const dayName = (d: number, weekday: 'short' | 'long' = 'short') => new Date(2023, 0, 1 + d).toLocaleDateString(locale, { weekday }) // the 1st was a Sunday
const WEEK = [1, 2, 3, 4, 5, 6, 0]
const timeOf = (m: number) => `${String(Math.floor(m / 60) % 24).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`
const minutesOf = (t: string) => {
  const [h, m] = t.split(':').map(Number)
  return h * 60 + m
}

function said(h: Hours) {
  return h.spans
    .map((s) => {
      const days = WEEK.filter((d) => s.days.includes(d))
      const which = days.length === 7 ? tr('Every day') : days.map((d) => dayName(d)).join(', ')
      return s.from === s.to ? which : tr('{days}: {from} to {to}', { days: which, from: timeOf(s.from), to: timeOf(s.to) })
    })
    .join(' · ')
}

function People({ change }: { change: Change }) {
  const q = useQuery({ queryKey: ['movies', 'people'], queryFn: moviesApi.people })
  const [editing, setEditing] = useState<number>()
  if (!q.data) return q.isError ? <LoadError query={q} /> : <Spinner className="m-3" />
  return (
    <div className="space-y-3 text-read">
      <p className="text-faint">{tr('When each person may watch, here and in the apps. What is playing stops when the time is over. Admins can always watch.')}</p>
      <p className="text-faint">{tr('Someone who also has Files can still open a video there. To keep to the hours, let them use only Movies: Admin, Users.')}</p>
      <ul>
        {q.data.map((p) =>
          editing === p.id ? (
            <li key={p.id} className="border-b border-lift py-3">
              <HoursForm p={p} change={change} onClose={() => setEditing(undefined)} />
            </li>
          ) : (
            <li key={p.id} className="flex items-center gap-3 border-b border-lift py-1">
              <Clock className={cx('h-5 w-5 shrink-0', p.hours ? 'text-accent' : 'text-faint')} />
              <span className="min-w-0 flex-1">
                <span className="block break-words">{p.name}</span>
                <span className="block text-side text-faint">{p.hours ? said(p.hours) : tr('At any hour')}</span>
              </span>
              <Button small aria-label={tr('Change the hours of {name}', { name: p.name })} onClick={() => setEditing(p.id)}>
                {tr('Change')}
              </Button>
            </li>
          ),
        )}
      </ul>
      {!q.data.length && <p className="text-faint">{tr('There is nobody here besides admins.')}</p>}
    </div>
  )
}

function HoursForm({ p, change, onClose }: { p: Watcher; change: Change; onClose: () => void }) {
  const fresh: Span = { days: [...WEEK], from: 18 * 60, to: 21 * 60 }
  const [spans, setSpans] = useState<Span[]>(p.hours?.spans ?? [fresh])
  const [busy, setBusy] = useState(false)
  const zone = p.hours?.zone ?? Intl.DateTimeFormat().resolvedOptions().timeZone
  const set = (i: number, s: Partial<Span>) => setSpans(spans.map((x, n) => (n === i ? { ...x, ...s } : x)))
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true)
    if (await change(f)) onClose()
    else setBusy(false)
  }
  const good = spans.every((s) => s.days.length > 0 && !Number.isNaN(s.from) && !Number.isNaN(s.to))
  return (
    <form className="space-y-3" onSubmit={(e) => (e.preventDefault(), void act(() => moviesApi.setHours(p.id, { spans, zone })))}>
      <p className="font-medium">{p.name}</p>
      {spans.map((s, i) => (
        <fieldset key={i} className="space-y-2 rounded-control bg-ground p-3">
          <legend className="sr-only">{tr('Hours {n}', { n: i + 1 })}</legend>
          <div className="flex flex-wrap gap-1">
            {WEEK.map((d) => {
              const on = s.days.includes(d)
              return (
                <button key={d} type="button" aria-label={dayName(d, 'long')} aria-pressed={on} className={cx('press min-h-9 rounded-control px-2.5 text-side', on ? 'bg-main text-white' : 'bg-lift text-soft')} onClick={() => set(i, { days: on ? s.days.filter((x) => x !== d) : [...s.days, d] })}>
                  {dayName(d)}
                </button>
              )
            })}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <label className="flex items-center gap-2">
              {tr('From')} <input type="time" required className="field" value={timeOf(s.from)} onChange={(e) => e.target.value && set(i, { from: minutesOf(e.target.value) })} />
            </label>
            <label className="flex items-center gap-2">
              {trc('hour', 'to')} <input type="time" required className="field" value={timeOf(s.to)} onChange={(e) => e.target.value && set(i, { to: minutesOf(e.target.value) })} />
            </label>
            {s.to < s.from && <span className="text-side text-faint">{tr('of the next day')}</span>}
            <span className="flex-1" />
            {spans.length > 1 && (
              <IconButton type="button" label={tr('Take these hours out')} onClick={() => setSpans(spans.filter((_, n) => n !== i))}>
                <X className="h-4 w-4" />
              </IconButton>
            )}
          </div>
        </fieldset>
      ))}
      <Button type="button" small variant="ghost" onClick={() => setSpans([...spans, { ...fresh, days: [6, 0] }])}>
        <Plus className="h-4 w-4" /> {tr('Other hours on other days')}
      </Button>
      <p className="text-side text-faint">{tr('Time zone: {zone}', { zone })}</p>
      <div className="flex flex-wrap justify-end gap-2">
        <Button type="button" onClick={onClose}>
          {tr('Cancel')}
        </Button>
        {p.hours && (
          <Button type="button" busy={busy} onClick={() => act(() => moviesApi.clearHours(p.id))}>
            {tr('At any hour')}
          </Button>
        )}
        <Button type="submit" variant="primary" busy={busy} disabled={!good}>
          {tr('Save')}
        </Button>
      </div>
    </form>
  )
}
