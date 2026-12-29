import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { Check, Globe, Square } from 'lucide-react'
import { ApiError } from '../../api'
import Artwork from '../../components/Artwork'
import { ActionBar, Button, Waiting, cx, errorText, useToast } from '../../components/ui'
import { albumLink, musicApi, offeredCover, type Lack, type Offer, type Song } from './api'
import { WordsDialog, useEdits } from './Edit'
import { surelyAlbum, surelyWords } from './match'
import { listed, locale, tr, trn } from '../../lib/i18n'

// Looking up all that lacks a cover, year, genre or lyrics, one after the
// other: the places asked are free and shared. Only what is surely the same
// album or song is offered, and only for what is missing.

type Field = 'cover' | 'year' | 'genre' | 'lyrics'
type Found = { field: Field; value: string; source: string; timed?: boolean }
type Thing = { id: string; title: string; artist: string; song?: Song }
// away: not the person's to change. silent: nobody answered.
type Answer = { found: Found[]; not?: Field[]; error?: string; away?: boolean; silent?: 'busy' | 'quiet' }
type Row = Thing & Answer & { saved?: boolean }

const ALBUM_FIELDS = ['cover', 'year', 'genre'] as const
const FIELD: Record<Field, string> = { cover: tr('Cover'), year: tr('Year'), genre: tr('Genre'), lyrics: tr('Lyrics') }
const SILENT = 3 // in a row, and it stops

// What wasn't found is left out for a while, or each visit would begin with
// the same ones.
const NOT_FOUND = 'browsy.music.notfound'
const DAYS = 30
const today = () => Math.floor(Date.now() / 86_400_000)
function notFound(): Record<string, number> {
  try {
    return Object.fromEntries(Object.entries(JSON.parse(localStorage.getItem(NOT_FOUND) ?? '{}') as Record<string, number>).filter(([, day]) => today() - day < DAYS))
  } catch {
    return {}
  }
}
function noteNotFound(keys: string[]) {
  if (!keys.length) return
  try {
    localStorage.setItem(NOT_FOUND, JSON.stringify({ ...notFound(), ...Object.fromEntries(keys.map((k) => [k, today()])) }))
  } catch {
    // Full: they are asked about again.
  }
}

async function everything(lack: Lack): Promise<Thing[]> {
  const out: Thing[] = []
  const size = lack === 'lyrics' ? 2000 : 500
  for (;;) {
    const page: Thing[] =
      lack === 'lyrics'
        ? (await musicApi.findSongs({ lacks: lack, sort: 'artist' }, out.length, size)).map((s) => ({ id: s.id, title: s.title, artist: s.artist ?? '', song: s }))
        : (await musicApi.findAlbums({ lacks: lack, sort: 'alphabeticalByArtist' }, out.length, size)).map((a) => ({ id: a.id, title: a.name, artist: a.artist ?? '' }))
    out.push(...page)
    if (page.length < size) return out
  }
}

// Whether a cover on offer is really there.
const loads = (src: string) =>
  new Promise<boolean>((done) => {
    const img = new Image()
    img.onload = () => done(true)
    img.onerror = () => done(false)
    img.src = src
  })

async function lookAlbum(id: string): Promise<Answer> {
  const all = await musicApi.editLook({ album: id })
  const songs = all.filter((s) => !s.locked)
  if (!songs.length) return { found: [], away: true }
  const lacks = ALBUM_FIELDS.filter((f) => songs.some((s) => (f === 'cover' ? !s.cover : !s.now[f])))
  const { album, albumArtist, artist } = songs[0].now
  const by = albumArtist || artist
  if (!album || !by) return { found: [], not: lacks }
  const { results, failed } = await musicApi.findAlbumOnline({ song: songs[0].id, artist: by, album, songs: all.length })
  if (failed.length && !results.length) return { found: [], silent: failed.some((f) => f.busy) ? 'busy' : 'quiet' }
  const sure = results.filter((o) => surelyAlbum(o, album, by, all.length))
  const found: Found[] = []
  let whole = !failed.length
  if (lacks.includes('cover'))
    for (const o of sure.filter((o) => o.cover).slice(0, 4))
      if (await loads(offeredCover(o.cover!))) {
        found.push({ field: 'cover', value: o.cover!, source: o.source })
        break
      }
  // MusicBrainz first: it knows when an album first came out, not only this edition.
  const rest = lacks.filter((f) => f !== 'cover')
  const first = (o: Offer) => (o.id.startsWith('mb:') ? 0 : 1)
  for (const o of sure.filter((o) => o.id).sort((a, b) => first(a) - first(b)).slice(0, 3)) {
    const left = rest.filter((f) => !found.some((x) => x.field === f))
    if (!left.length) break
    const more = await musicApi.more(songs[0].id, o.id).catch(() => null)
    if (!more) whole = false
    for (const f of left) if (more?.[f]) found.push({ field: f, value: more[f], source: more.source })
  }
  return { found, not: whole ? lacks.filter((f) => !found.some((x) => x.field === f)) : [] }
}

async function lookWords(s: Song): Promise<Answer> {
  const artist = s.artists?.[0]?.name ?? s.artist ?? ''
  const { results } = await musicApi.findWords({ song: s.id, title: s.title, artist, seconds: s.duration })
  const w = surelyWords(results, s.title, artist, s.duration)
  return w ? { found: [{ field: 'lyrics', value: w.text, source: 'LRCLIB', timed: w.timed }] } : { found: [], not: ['lyrics'] }
}

async function look(x: Thing): Promise<Answer> {
  try {
    return await (x.song ? lookWords(x.song) : lookAlbum(x.id))
  } catch (e) {
    if (!(e instanceof ApiError) || e.status >= 500) return { found: [], silent: 'quiet' }
    if (e.status === 403 || e.status === 404) return { found: [], away: true }
    return { found: [], error: errorText(e) }
  }
}

// Fills in what is still missing: someone may have been here meanwhile.
async function keep(x: Thing, found: Found[]) {
  if (x.song) {
    if (!(await musicApi.words(x.id)).text.trim()) await musicApi.saveWords(x.id, found[0].value)
    return
  }
  const of = (f: Field) => found.find((c) => c.field === f)?.value
  const cover = of('cover')
  const songs = (await musicApi.editLook({ album: x.id }))
    .filter((s) => !s.locked)
    .map((s) => ({ bare: !!cover && !s.cover, edit: { id: s.id, set: Object.fromEntries((['year', 'genre'] as const).filter((f) => of(f) && !s.now[f]).map((f) => [f, of(f)!])) } }))
  const bare = songs.filter((s) => s.bare).map((s) => s.edit)
  const others = songs.filter((s) => !s.bare && Object.keys(s.edit.set).length).map((s) => s.edit)
  if (bare.length) await musicApi.edit(bare, cover)
  if (others.length) await musicApi.edit(others)
}

// `children` is the list as it is, shown until there are answers.
export default function Batch({ lack, some, children }: { lack: Lack; some: boolean; children: ReactNode }) {
  const words = lack === 'lyrics'
  const qc = useQueryClient()
  const toast = useToast()
  const edits = useEdits()
  const places = edits?.places.filter((p) => p.on && p.for === (words ? 'lyrics' : 'details and covers'))
  const [all, setAll] = useState<Thing[] | null>(null)
  const [rows, setRows] = useState<Row[]>([]) // in the order they were asked about
  const [left, setLeft] = useState<Set<string>>(new Set()) // unticked: "id field"
  const [running, setRunning] = useState(false)
  const [saving, setSaving] = useState('')
  const [past, setPast] = useState(notFound)
  const [again, setAgain] = useState(false)
  const [writing, setWriting] = useState('')
  const stop = useRef(false)
  // Away from here nobody would see the answers.
  useEffect(
    () => () => {
      stop.current = true
    },
    [],
  )
  if (!edits?.edits || (lack !== 'lyrics' && !ALBUM_FIELDS.some((f) => f === lack))) return children

  const had = new Set(rows.map((r) => r.id))
  const toAsk = (list: Thing[]) => list.filter((x) => !had.has(x.id) && (again || past[`${lack} ${x.id}`] === undefined))
  const todo = toAsk(all ?? [])
  const ticked = (r: Row) => (r.saved ? [] : r.found.filter((c) => !left.has(`${r.id} ${c.field}`)))
  const chosen = rows.filter((r) => ticked(r).length)
  const shown = rows.filter((r) => r.found.length || r.error)
  const none = rows.filter((r) => !r.found.length && !r.error && !r.away)
  const done = shown.length + none.length
  const some30 = Object.keys(past).some((k) => k.startsWith(`${lack} `))

  const start = async () => {
    stop.current = false
    setRunning(true)
    try {
      const list = all ?? (await everything(lack))
      setAll(list)
      const ask = toAsk(list)
      if (!ask.length && list.length) toast(tr('All of them were looked up lately. Tick the box to look again.'))
      let silent = 0
      for (const x of ask) {
        if (stop.current) break
        const a = await look(x)
        if (stop.current) break
        if (a.silent) {
          // Asking on would only make it worse.
          if (++silent < SILENT) continue
          toast(a.silent === 'busy' ? tr('They take no more questions for now. Go on later.') : tr('Nobody answers. Try again later.'), 'error')
          break
        }
        silent = 0
        noteNotFound((a.not ?? []).map((f) => `${f} ${x.id}`))
        setRows((r) => [...r, { ...x, ...a }])
      }
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setRunning(false)
  }

  const save = async () => {
    let n = 0
    let bad = 0
    for (const [i, r] of chosen.entries()) {
      setSaving(tr('{n} of {of}', { n: i + 1, of: chosen.length }))
      const found = ticked(r)
      let now: Partial<Row>
      try {
        await keep(r, found)
        n++
        now = { found, saved: true, error: undefined }
      } catch (e) {
        bad++
        now = { error: errorText(e) }
      }
      setRows((all) => all.map((x) => (x.id === r.id ? { ...x, ...now } : x)))
    }
    await qc.invalidateQueries({ queryKey: ['music'] })
    setSaving('')
    const x = bad ? tr(', {bad} not', { bad }) : ''
    toast(words ? trn(n, '{n} song saved{x}', '{n} songs saved{x}', { x }) : trn(n, '{n} album saved{x}', '{n} albums saved{x}', { x }), bad ? 'error' : undefined)
  }

  const name = (r: Row) => {
    const cls = 'max-w-full text-left font-medium break-words hover:text-accent'
    return r.song ? (
      <button onClick={() => setWriting(r.id)} className={cls} title={tr('See and change its lyrics')}>
        {r.title}
      </button>
    ) : (
      <Link to={albumLink(r.id)} className={cls}>
        {r.title}
      </Link>
    )
  }
  return (
    <>
      {(some || rows.length > 0) && (
        <>
          <p className="mb-4 max-w-2xl text-read text-faint">
            {!places?.length
              ? tr('An admin has turned off every place to look.')
              : words
                ? tr('For all: sends the title and artist of one song after the other to {x}. Only lyrics of the same song and length are taken, and nothing is saved until you press Save.', { x: listed(places.map((p) => p.name)) })
                : tr('For all: sends the title and artist of one album after the other to {x}. Only what is missing is filled in, cover, year and genre at once, and nothing is saved until you press Save.', { x: listed(places.map((p) => p.name)) })}
          </p>
          <ActionBar>
            {some30 && (
              <label className="flex min-h-10 items-center gap-3">
                <input type="checkbox" disabled={running} checked={again} onChange={(e) => (setPast(notFound()), setAgain(e.target.checked))} />
                {tr('Also those not found in the last {n} days', { n: DAYS })}
              </label>
            )}
            <span role="status" className="text-faint">
              {running
                ? all && tr('{done} looked up, {n} to go. Keep this page open.', { done: done.toLocaleString(locale), n: todo.length.toLocaleString(locale) })
                : all && tr('{n} to look up{x}', { n: todo.length.toLocaleString(locale), x: done ? tr(', {done} done', { done: done.toLocaleString(locale) }) : '' })}
            </span>
            <div className="ml-auto flex flex-wrap gap-2">
              {running ? (
                <Button onClick={() => (stop.current = true)}>
                  <Square className="h-4 w-4" /> {tr('Stop')}
                </Button>
              ) : (
                <Button variant={chosen.length ? undefined : 'primary'} disabled={!!saving || !places?.length || (!!all && !todo.length)} onClick={start}>
                  <Globe className="h-4 w-4" /> {done ? tr('Go on') : tr('Look them all up')}
                </Button>
              )}
              {chosen.length > 0 && (
                <Button variant="primary" busy={!!saving} disabled={running} onClick={save}>
                  <Check className="h-4 w-4" /> {saving || (words ? trn(chosen.length, 'Save {n} song', 'Save {n} songs') : trn(chosen.length, 'Save {n} album', 'Save {n} albums'))}
                </Button>
              )}
            </div>
          </ActionBar>
        </>
      )}
      {!rows.length && !running && children}
      <ul className="divide-y divide-lift">
        {shown.map((r) => (
          <li key={r.id} className={cx('enter-fade py-3 text-read lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] lg:gap-x-6', r.saved && 'opacity-60')}>
            <div className="min-w-0">
              {name(r)}
              <p className="text-side break-words text-faint">{r.artist}</p>
              {r.saved ? <p className="text-side text-good">{tr('Saved')}</p> : r.error && <p className="text-side text-bad">{r.error}</p>}
            </div>
            <ul className="space-y-1 max-lg:mt-2">
              {r.found.map((c) => {
                const key = `${r.id} ${c.field}`
                return (
                  <li key={c.field}>
                    <label className="flex gap-3 rounded-mark py-1 hover:bg-raised">
                      <input type="checkbox" disabled={r.saved || !!saving} checked={r.saved || !left.has(key)} onChange={() => setLeft((s) => (s.has(key) ? new Set([...s].filter((k) => k !== key)) : new Set(s).add(key)))} />
                      <span className="w-14 shrink-0 text-side leading-5 text-faint">{FIELD[c.field]}</span>
                      <span className="min-w-0 flex-1 break-words">
                        {c.field === 'cover' ? <Artwork src={offeredCover(c.value)} className="h-28 w-28 rounded-mark" /> : c.field === 'lyrics' ? <span className="line-clamp-3 whitespace-pre-line text-soft">{c.value.replace(/^\[[^\]]*\] ?/gm, '').trim()}</span> : c.value}
                      </span>
                      <span className="shrink-0 text-side leading-5 text-faint max-sm:hidden">{c.field === 'lyrics' ? (c.timed ? tr('follows the singing') : tr('without times')) : c.source}</span>
                    </label>
                  </li>
                )
              })}
            </ul>
          </li>
        ))}
      </ul>
      {running && <Waiting className="my-4" label={tr('Looking them up…')} />}
      {none.length > 0 && (
        <details className="mt-4 text-read">
          <summary className="cursor-pointer text-faint">{trn(none.length, '{n} not found with certainty. Open it to search yourself', '{n} not found with certainty. Open them to search yourself')}</summary>
          <ul className="mt-2 space-y-1">
            {none.map((r) => (
              <li key={r.id} className="break-words">
                {name(r)} <span className="text-side text-faint">{r.artist}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
      {writing && <WordsDialog id={writing} onClose={() => setWriting('')} />}
    </>
  )
}
