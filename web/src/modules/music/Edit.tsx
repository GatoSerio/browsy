import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Check, Globe, ImageUp, Search, Undo2 } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { Button, Field, IconButton, Input, LoadError, Modal, Spinner, Waiting, cx, errorText, useToast } from '../../components/ui'
import { clock } from '../../lib/subtitles'
import { coverUrl, musicApi, offeredCover, type EditSong, type FieldName, type Fields, type Offer, type Place } from './api'
import { writeInside } from './inside'
import { knows, matchTracks, numbersFor } from './match'
import { listed, locale, rich, tr, trn } from '../../lib/i18n'
import { count } from '../../lib/counts'

// Putting right what one song, some, or an album say. What is written is
// kept by song: a field of many shows what they have in common.

export const LABELS: Record<FieldName, string> = {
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
}
const KINDS = [
  ['', tr('Not said')],
  ['album', tr('Album')],
  ['single', tr('Single')],
  ['ep', 'EP'],
  ['album; compilation', tr('Compilation')],
  ['album; live', tr('Live album')],
  ['album; soundtrack', tr('Soundtrack')],
]
const ONE: FieldName[] = ['title', 'artist', 'album', 'albumArtist', 'genre', 'year', 'track', 'disc', 'bpm', 'kind']
const MANY: FieldName[] = ['album', 'albumArtist', 'artist', 'genre', 'year', 'kind']
const half = (f: FieldName) => ['genre', 'year', 'track', 'disc', 'bpm', 'kind'].includes(f)

// Whether there is something in the library the person can put right, and
// who is asked about songs.
export function useEdits() {
  return useQuery({ queryKey: ['music', 'places'], queryFn: musicApi.places, staleTime: 5 * 60_000 }).data
}

const INSIDE = 'browsy.music.inside'
const lower = (s: string) => s[0].toLowerCase() + s.slice(1)

type Rows = Record<string, Fields>
type Form = { rows: Rows; cover: string } // cover: '' as it is, 'file', or a picture's id

export default function EditDialog({ songs, album, onClose, onDone }: { songs?: string[]; album?: string; onClose: () => void; onDone?: (albums: string[]) => void }) {
  const q = useQuery({ queryKey: ['music', 'edit', songs, album], queryFn: () => musicApi.editLook({ songs, album }), gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false })
  if (q.data) return <Editor all={q.data} onClose={onClose} onDone={onDone} />
  return (
    <Modal title={tr('Edit details')} onClose={onClose}>
      {q.isError ? <LoadError query={q} /> : <Waiting className="py-8" label={tr('Loading the details…')} />}
    </Modal>
  )
}

function Editor({ all, onClose, onDone }: { all: EditSong[]; onClose: () => void; onDone?: (albums: string[]) => void }) {
  const songs = all.filter((s) => !s.locked)
  const locked = all.length - songs.length
  const one = songs.length === 1 ? songs[0] : null
  const [first] = useState<Form>(() => ({ rows: Object.fromEntries(songs.map((s) => [s.id, s.now])), cover: '' }))
  const [v, setV] = useState(first)
  const [finding, setFinding] = useState(false)
  const [offer, setOffer] = useState<{ found: Offer; before: Form } | null>(null)
  const [own, setOwn] = useState('') // the picture from this device, to show it
  const [busy, setBusy] = useState(false)
  const [progress, setProgress] = useState('')
  const [error, setError] = useState('')
  const bar = useRef<HTMLDivElement>(null)
  const pick = useRef<HTMLInputElement>(null)
  const qc = useQueryClient()
  const toast = useToast()
  const admin = useEdits()?.admin
  const [inside, setInside] = useState(() => localStorage.getItem(INSIDE) === '1')
  const genres = useQuery({ queryKey: ['music', 'genres'], queryFn: musicApi.genres }).data
  useEffect(() => void bar.current?.scrollIntoView({ block: 'center' }), [offer?.before])
  useEffect(() => () => URL.revokeObjectURL(own), [own])

  if (!songs.length)
    return (
      <Modal title={tr('Edit details')} onClose={onClose}>
        <p className="text-read text-soft">{tr('Only people who can change the files can change their details.')}</p>
      </Modal>
    )

  // What they all have, or null.
  const shared = (f: FieldName, form = v) => {
    const x = form.rows[songs[0].id][f]
    return songs.every((s) => form.rows[s.id][f] === x) ? x : null
  }
  const put = (ch: (id: string) => Partial<Fields>, cover?: string) => setV((x) => ({ rows: Object.fromEntries(Object.entries(x.rows).map(([id, r]) => [id, { ...r, ...ch(id) }])), cover: cover ?? x.cover }))
  const got = offer?.found
  const tracks = got?.tracks && !one ? matchTracks(songs, got.tracks) : null
  const offered = (f: FieldName) => {
    if (f === 'artist' && tracks) {
      const names = new Set(got!.tracks!.map((t) => t.artist))
      return names.size === 1 ? [...names][0] : ''
    }
    return got?.[f] ?? ''
  }
  const names = one ? ONE : MANY
  const track = (id: string): Partial<Fields> => {
    const t = tracks?.get(id)
    return t ? { title: t.title, track: String(t.track || ''), disc: t.disc > 1 || v.rows[id].disc ? String(t.disc) : (got!.tracks!.some((x) => x.disc > 1) ? String(t.disc) : ''), ...(t.artist ? { artist: t.artist } : {}) } : {}
  }
  const takeAll = (missing: boolean) =>
    put(
      (id) => {
        const r = v.rows[id]
        const next: Partial<Fields> = {}
        for (const f of names) if (offered(f)) next[f] = offered(f)
        Object.assign(next, track(id))
        return missing ? Object.fromEntries(Object.entries(next).filter(([f]) => !r[f as FieldName])) : next
      },
      got?.cover && (!missing || songs.some((s) => !s.cover)) ? got.cover : undefined,
    )

  const beside = (key: string, label: string, now: ReactNode, what: { offered: ReactNode; has: boolean; same: boolean; taken: boolean; take: () => void; back: () => void }) =>
    !offer ? (
      now
    ) : (
      <div key={key} role="group" aria-label={label} className="grid grid-cols-[2.5rem_1fr] gap-x-2 gap-y-1 lg:grid-cols-[minmax(0,1fr)_2.5rem_minmax(0,1fr)]">
        <div className="col-span-2 min-w-0 lg:col-span-1">{now}</div>
        <div className="lg:pt-6">
          {!what.has ? null : !what.same ? (
            <IconButton type="button" label={tr('Use this {label}', { label: label.toLowerCase() })} onClick={what.take} className="text-accent!">
              <ArrowLeft className="h-5 w-5 max-lg:rotate-90" />
            </IconButton>
          ) : what.taken ? (
            <IconButton type="button" label={tr('Put back the {label}', { label: label.toLowerCase() })} onClick={what.back}>
              <Undo2 className="h-5 w-5" />
            </IconButton>
          ) : (
            <Check aria-label={tr('The same')} className="m-2.5 h-5 w-5 text-faint" />
          )}
        </div>
        <div className="min-w-0 lg:pt-6">{what.offered}</div>
      </div>
    )
  const said = (text: string, bright: boolean) => <p className={cx('min-h-11 rounded-control bg-lift/50 px-3 py-2.5 text-read break-words', bright ? 'text-ink' : 'text-faint')}>{text || tr('Not given')}</p>

  const kindName = (k: string) => KINDS.find(([x]) => x === k)?.[1] ?? k
  const field = (f: FieldName) => {
    const now = shared(f)
    const fixed = songs.filter((s) => s.fixed[f] !== undefined && s.fixed[f] !== v.rows[s.id][f])
    const props = { value: now ?? '', placeholder: now === null ? tr('Several; leave empty to keep them') : undefined, onChange: (e: { target: { value: string } }) => put((id) => ({ [f]: e.target.value || shared(f, first) !== null ? e.target.value : first.rows[id][f] })) }
    const input = (
      <div>
        <Field label={LABELS[f] + (f === 'artist' || f === 'genre' ? tr(' (put ; between several)') : '')}>
          {f === 'kind' ? (
            <select {...props} className="field w-full">
              {now === null && <option value="">{tr('Several; as they are')}</option>}
              {[...KINDS.filter(([k]) => now !== null || k), ...(now && !KINDS.some(([k]) => k === now) ? [[now, now]] : [])].map(([k, l]) => (
                <option key={k} value={k}>
                  {l}
                </option>
              ))}
            </select>
          ) : (
            <Input {...props} required={f === 'title'} inputMode={f === 'year' || f === 'track' || f === 'disc' ? 'numeric' : f === 'bpm' ? 'decimal' : undefined} list={f === 'genre' ? 'music-genres' : undefined} />
          )}
        </Field>
        {fixed.length > 0 && (
          <p className="mt-1 text-side break-words text-faint">
            {one ? (one.fixed[f] ? tr('The file says {x}. ', { x: f === 'kind' ? kindName(one.fixed[f]!) : one.fixed[f] }) : tr('The file doesn’t say it. ')) : tr('Changed here. ')}
            <button type="button" className="text-accent hover:underline" onClick={() => put((id) => ({ [f]: songs.find((s) => s.id === id)!.fixed[f] ?? v.rows[id][f] }))}>
              {one ? tr('Go by the file') : tr('Go by the files')}
            </button>
          </p>
        )}
      </div>
    )
    const o = offered(f)
    const was = offer ? shared(f, offer.before) : null
    return (
      <div key={f} className={cx(!offer && !half(f) && 'sm:col-span-2')}>
        {beside(f, LABELS[f], input, {
          offered: said(f === 'kind' && o ? kindName(o) : o, !!o && now !== o),
          has: !!o,
          same: now === o,
          taken: now === o && was !== o,
          take: () => put(() => ({ [f]: o })),
          back: () => put((id) => ({ [f]: offer!.before.rows[id][f] })),
        })}
      </div>
    )
  }

  const covers = [...new Set(songs.map((s) => s.cover ?? ''))]
  const shownCover = v.cover.startsWith('own:') ? own : v.cover && v.cover !== 'file' ? offeredCover(v.cover, true) : v.cover === 'file' ? undefined : covers.length === 1 ? coverUrl(covers[0] || undefined) : undefined
  const cover = (
    <div className="flex items-end gap-3">
      <Artwork src={shownCover} className="aspect-square w-28 shrink-0 rounded-control lg:w-40" />
      <div className="flex min-w-0 flex-col items-start gap-2 text-read">
        {v.cover === 'file' ? <p className="text-faint">{tr('The one in the file, or beside it.')}</p> : !v.cover && covers.length > 1 && <p className="text-faint">{tr('They have several covers.')}</p>}
        <Button type="button" onClick={() => pick.current?.click()}>
          <ImageUp className="h-4 w-4" /> {tr('From this device')}
        </Button>
        {v.cover ? (
          <Button type="button" onClick={() => setV({ ...v, cover: '' })}>
            {tr('Keep the old cover')}
          </Button>
        ) : (
          songs.some((s) => s.ownCover) && (
            <Button type="button" onClick={() => setV({ ...v, cover: 'file' })}>
              {one ? tr('Use the file’s cover') : tr('Use the files’ cover')}
            </Button>
          )
        )}
      </div>
    </div>
  )
  const upload = async (file?: File) => {
    if (!file) return
    setError('')
    setBusy(true)
    try {
      const { id } = await musicApi.ownCover(songs[0].id, file)
      setOwn(URL.createObjectURL(file))
      setV((x) => ({ ...x, cover: id }))
    } catch (e) {
      setError(errorText(e))
    }
    setBusy(false)
  }

  const changes = songs
    .map((s) => ({
      id: s.id,
      brainz: got && numbersFor(v.rows[s.id], got, tracks?.get(s.id)),
      had: s.brainz,
      set: Object.fromEntries(
        ONE.filter((f) => v.rows[s.id][f].trim() !== s.now[f]).map((f) => [f, v.rows[s.id][f].trim() === s.fixed[f] ? null : v.rows[s.id][f]]),
      ),
    }))
    .filter((c) => v.cover || (c.brainz && !knows(c.had, c.brainz)) || Object.keys(c.set).length)
  const numbered = changes.filter((c) => c.brainz && !knows(c.had, c.brainz)).length
  const save = async () => {
    if (!changes.length) return onClose()
    setBusy(true)
    setError('')
    try {
      const done = await musicApi.edit(changes.map(({ id, set, brainz }) => ({ id, set, brainz })), v.cover || undefined)
      // Saved in Browsy by now: what goes wrong in a file is said, and waits in Tidy up.
      let not = ''
      if (admin && inside) {
        const r = await writeInside((await musicApi.insideLook(changes.map((c) => c.id))).songs, (n, of) => setProgress(of > 1 ? tr('{n} of {of}', { n, of }) : '')).catch((e) => ({ failed: [errorText(e)] }))
        if (r.failed.length) not = r.failed.length === 1 ? tr('Saved in Browsy, but not inside the file: {failed}', { failed: lower(r.failed[0]) }) : tr('Saved in Browsy, but not inside {n} files. See Tidy up.', { n: r.failed.length })
      }
      await qc.invalidateQueries({ queryKey: ['music'], predicate: (x) => x.queryKey[1] !== 'edit' })
      toast(not || (done.songs === 1 ? tr('Saved') : tr('Saved in {songs} songs', { songs: done.songs.toLocaleString(locale) })), not ? 'error' : undefined)
      onClose()
      onDone?.(done.albums)
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  const start = { title: one?.now.title ?? '', artist: shared('albumArtist') || shared('artist') || songs[0].now.artist, album: shared('album') ?? songs[0].now.album }

  return (
    <Modal title={one ? tr('Edit details') : tr('Edit {n} songs', { n: songs.length.toLocaleString(locale) })} onClose={onClose} wide="full" dirty={!!v.cover || changes.some((c) => Object.keys(c.set).length)}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          save()
        }}
        className="space-y-3"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="min-w-0 flex-1 basis-60 text-read text-faint">
            {tr('Everyone sees these details, here and in music apps.')} {!(admin && inside) && (one ? tr('The file isn’t changed.') : tr('The files aren’t changed.'))}
            {locked > 0 && tr(' {locked} more you may not change stay as they are.', { locked: locked.toLocaleString(locale) })}
          </p>
          {!offer && (
            <Button type="button" aria-expanded={finding} onClick={() => setFinding(!finding)}>
              <Globe className="h-4 w-4" /> {tr('Find online')}
            </Button>
          )}
        </div>
        {offer && (
          <div ref={bar} className="flex flex-wrap items-center gap-2 rounded-control bg-lift/50 p-3">
            <p role="status" className="mr-auto text-read">
              {tr('Beside what {source} has. Take what you want, then save.', { source: offer.found.source })}
            </p>
            <Button type="button" onClick={() => takeAll(false)}>
              {tr('Use all')}
            </Button>
            <Button type="button" onClick={() => takeAll(true)}>
              {tr('Only what’s missing')}
            </Button>
            <Button type="button" variant="ghost" onClick={() => setV(offer.before)}>
              {tr('Put all back')}
            </Button>
            <Button type="button" variant="ghost" onClick={() => setOffer(null)}>
              {tr('Other results')}
            </Button>
          </div>
        )}
        <div className={cx(!offer && 'grid gap-4 lg:grid-cols-[22rem_minmax(0,1fr)] lg:gap-8')}>
          <div className={cx('space-y-3', offer && 'hidden')}>
            {finding && <Find one={one} songs={songs} start={start} onChoose={(found) => setOffer({ found, before: v })} />}
            {!offer && cover}
          </div>
          <div className="space-y-4">
            {offer &&
              beside('cover', tr('Cover'), <div className="lg:pt-6">{cover}</div>, {
                offered: got?.cover ? (
                  <img
                    src={offeredCover(got.cover)}
                    alt={tr('Cover from {source}', { source: got.source })}
                    className="w-28 rounded-control lg:w-40"
                    onError={() => {
                      // One that can't be had isn't on offer.
                      setOffer({ ...offer, found: { ...offer.found, cover: undefined } })
                      setV((x) => (x.cover === got.cover ? { ...x, cover: offer.before.cover } : x))
                    }}
                  />
                ) : (
                  said('', false)
                ),
                has: !!got?.cover,
                same: v.cover === got?.cover,
                taken: v.cover === got?.cover,
                take: () => setV({ ...v, cover: got!.cover! }),
                back: () => setV({ ...v, cover: offer.before.cover }),
              })}
            <div className={cx('grid gap-3', !offer && 'sm:grid-cols-2')}>{names.map(field)}</div>
            {!one && songs.length <= 200 && (
              <section aria-label={tr('Songs')}>
                <h3 className="mb-2 text-read font-medium">{tr('Songs')}</h3>
                {offer && tracks && (
                  <p className="mb-2 text-read text-faint">
                    {tr('{size} of {n} found in what {source} has.', { size: tracks.size, n: songs.length, source: offer.found.source })}
                  </p>
                )}
                <ul className={cx('space-y-2', offer && 'space-y-4')}>
                  {songs.map((s) => {
                    const r = v.rows[s.id]
                    const t = tracks?.get(s.id)
                    const next = track(s.id)
                    const keys = Object.keys(next) as FieldName[]
                    const same = keys.every((k) => r[k] === next[k])
                    const own = (k: 'disc' | 'track' | 'title', label: string, cls: string, numeric = false) => <Input aria-label={`${label}, ${s.file}`} value={r[k]} required={k === 'title'} inputMode={numeric ? 'numeric' : undefined} onChange={(e) => put((id) => (id === s.id ? { [k]: e.target.value } : {}))} className={cls} />
                    return (
                      <li key={s.id}>
                        {beside(
                          s.id,
                          tr('Song'),
                          <div className={cx(offer && 'lg:pt-6')}>
                            <div className="flex gap-2">
                              {songs.some((x) => v.rows[x.id].disc) && own('disc', tr('Disc'), 'w-12! shrink-0 px-1! text-center', true)}
                              {own('track', tr('Number'), 'w-14! shrink-0 px-1! text-center', true)}
                              {own('title', tr('Title'), 'min-w-0 flex-1')}
                            </div>
                            {shared('artist') === null && <p className="mt-0.5 truncate text-side text-faint">{r.artist}</p>}
                          </div>,
                          {
                            offered: said(t ? [[t.disc > 1 && t.disc, t.track].filter(Boolean).join('-') + '.', t.title, t.seconds && `(${clock(t.seconds)})`, t.artist && t.artist !== offered('albumArtist') && `· ${t.artist}`].filter(Boolean).join(' ') : tr('Not found there'), !!t && !same),
                            has: !!t,
                            same,
                            taken: same && !!offer && keys.some((k) => offer.before.rows[s.id][k] !== next[k]),
                            take: () => put((id) => (id === s.id ? next : {})),
                            back: () => put((id) => (id === s.id ? Object.fromEntries(keys.map((k) => [k, offer!.before.rows[id][k]])) : {})),
                          },
                        )}
                      </li>
                    )
                  })}
                </ul>
              </section>
            )}
          </div>
        </div>
        <datalist id="music-genres">{genres?.map((g) => <option key={g.value} value={g.value} />)}</datalist>
        <input ref={pick} type="file" accept="image/*" hidden onChange={(e) => (upload(e.target.files?.[0]), (e.target.value = ''))} aria-label={tr('A picture for the cover')} />
        {numbered > 0 && (
          <p role="status" className="text-read text-faint">
            {one ? tr('What MusicBrainz calls it is saved too, so that ListenBrainz knows the song.') : trn(numbered, 'What MusicBrainz calls {n} song is saved too, so that ListenBrainz knows it.', 'What MusicBrainz calls {n} songs is saved too, so that ListenBrainz knows them.')}
          </p>
        )}
        {error && (
          <p role="alert" className="text-read text-bad">
            {error}
          </p>
        )}
        <div className="flex flex-wrap items-center justify-end gap-2 pt-2">
          {admin && (
            <label className="mr-auto flex min-h-10 items-center gap-3 text-read">
              <input
                type="checkbox"
                
               checked={inside}
                onChange={(e) => {
                  setInside(e.target.checked)
                  localStorage.setItem(INSIDE, e.target.checked ? '1' : '')
                }}
              />
              <span>
                {rich(one ? 'Save inside the file too <s>(the old one is kept among its versions)</s>' : 'Save inside the files too <s>(the old ones are kept among their versions)</s>', { s: (x) => <span className="text-faint">{x}</span> })}
              </span>
            </label>
          )}
          <Button type="button" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!changes.length}>
            {progress || tr('Save')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

// Looking a song or an album up in the places that know music.
function Find({ one, songs, start, onChoose }: { one: EditSong | null; songs: EditSong[]; start: { title: string; artist: string; album: string }; onChoose: (o: Offer) => void }) {
  const [q, setQ] = useState(start)
  const [using, setUsing] = useState(-1)
  const toast = useToast()
  const places = useEdits()?.places.filter((p) => p.on && p.for === 'details and covers')
  const song = songs[0].id
  const find = useMutation({
    mutationFn: () => (one ? musicApi.findSongOnline({ song, title: q.title, artist: q.artist, album: q.album, seconds: one.seconds }) : musicApi.findAlbumOnline({ song, artist: q.artist, album: q.album, songs: songs.length })),
  })
  const use = async (o: Offer, i: number) => {
    if (o.id) {
      setUsing(i)
      const more = await musicApi.more(song, o.id).catch(() => null)
      setUsing(-1)
      if (!more) toast(tr('{source} didn’t give the rest of the details', { source: o.source }), 'error')
      // For a song, MusicBrainz gives its album: only what that adds.
      else if (one && o.id.startsWith('mb:')) o = { ...o, genre: more.genre }
      else o = { ...o, ...Object.fromEntries(Object.entries(more).filter(([, x]) => x)) }
    }
    onChoose(o)
  }
  const input = (k: keyof typeof q, label: string) => (
    <Field label={label}>
      <Input
        value={q[k]}
        onChange={(e) => setQ({ ...q, [k]: e.target.value })}
        onKeyDown={(e) => {
          if (e.key !== 'Enter') return
          e.preventDefault() // it is inside the form
          find.mutate()
        }}
      />
    </Field>
  )
  return (
    <section aria-label={tr('Find online')} className="space-y-3 rounded-control bg-lift/50 p-3">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-1">
        {one && input('title', tr('Title to find'))}
        {input('artist', tr('Artist to find'))}
        {!one && input('album', tr('Album to find'))}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="min-w-0 flex-1 basis-40 text-side text-faint">{places && (places.length ? tr('Sends only this to {x}.', { x: listed(places.map((p) => p.name)) }) : tr('An admin has turned off every place to look.'))}</p>
        <Button type="button" onClick={() => find.mutate()} busy={find.isPending} disabled={!places?.length}>
          <Search className="h-4 w-4" /> {tr('Search')}
        </Button>
      </div>
      {find.isPending && <Waiting className="py-4" label={tr('Searching…')} hint={tr('MusicBrainz is often busy, and is asked again')} />}
      {find.isError && (
        <p role="alert" className="text-read text-bad">
          {errorText(find.error)}
        </p>
      )}
      {find.data?.failed.map((f) => (
        <p key={f.source} role="status" className="text-read text-warn">
          {f.busy ? tr('{source} takes no more questions for now. Try again in a minute.', { source: f.source }) : tr('{source} didn’t answer. Try again in a moment.', { source: f.source })}
        </p>
      ))}
      {find.data && !find.data.results.length && <p className="text-read text-faint">{one ? tr('Nothing found. Try fewer words, or only the title.') : tr('Nothing found. Try fewer words, or only the album.')}</p>}
      {!!find.data?.results.length && (
        <ul className="max-h-112 divide-y divide-lift overflow-y-auto">
          {find.data.results.map((o, i) => (
            <li key={i} className="flex gap-3 py-3 text-read">
              <Artwork src={o.cover && offeredCover(o.cover)} lazy className="h-16 w-16 shrink-0 rounded-mark" />
              <div className="min-w-0 flex-1">
                <p className="font-medium break-words">{one ? o.title : o.album}</p>
                <p className="break-words text-soft">{(one ? o.artist : o.albumArtist)?.replace(/; /g, ', ')}</p>
                <p className="text-side break-words text-faint">
                  {[one && o.album, o.year, o.kind && KINDS.find(([k]) => k === o.kind)?.[1], !one && o.songs && count(o.songs, 'song'), o.seconds && clock(o.seconds)].filter(Boolean).join(' · ')}
                </p>
                {o.edition && <p className="text-side break-words text-faint">{o.edition}</p>}
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <Button type="button" small busy={using === i} disabled={using >= 0} onClick={() => use(o, i)}>
                    {tr('Compare')}
                  </Button>
                  <span className="text-side text-faint">{o.source}</span>
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

// A song's words: written, pasted, or found. They go to a file beside it.
export function WordsDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const song = useQuery({ queryKey: ['music', 'edit', [id]], queryFn: () => musicApi.editLook({ songs: [id] }), gcTime: 0 }).data?.[0]
  const q = useQuery({ queryKey: ['music', 'words', id], queryFn: () => musicApi.words(id), gcTime: 0, refetchOnWindowFocus: false })
  const on = useEdits()?.places.some((p) => p.id === 'lrclib' && p.on)
  const [typed, setTyped] = useState<string | null>(null)
  const [chosen, setChosen] = useState(-1)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const qc = useQueryClient()
  const toast = useToast()
  const find = useMutation({ mutationFn: () => musicApi.findWords({ song: id, title: song!.now.title, artist: song!.now.artist, seconds: song!.seconds }) })
  const text = typed ?? q.data?.text ?? ''
  const dirty = typed !== null && typed.trim() !== (q.data?.text ?? '').trim()
  return (
    <Modal title={tr('Lyrics')} onClose={onClose} wide dirty={dirty}>
      {q.isError ? (
        <LoadError query={q} />
      ) : !q.data || !song ? (
        <Waiting className="py-8" label={tr('Loading…')} />
      ) : (
        <div className="space-y-3 text-read">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="min-w-0 flex-1 basis-60 text-faint">
              {song.now.title}, {song.now.artist.replace(/; /g, ', ')} ({clock(song.seconds)})
            </p>
            {on && (
              <Button onClick={() => find.mutate()} busy={find.isPending} title={tr('Sends the title and artist to LRCLIB')}>
                <Globe className="h-4 w-4" /> {tr('Find on LRCLIB')}
              </Button>
            )}
          </div>
          {find.isError && (
            <p role="alert" className="text-bad">
              {errorText(find.error)}
            </p>
          )}
          {find.data && !find.data.results.length && <p className="text-faint">{tr('LRCLIB hasn’t got them.')}</p>}
          {!!find.data?.results.length && (
            <ul aria-label={tr('Found')} className="max-h-56 space-y-1 overflow-y-auto rounded-control bg-lift/50 p-1">
              {find.data.results.map((w, i) => (
                <li key={i}>
                  <button aria-pressed={chosen === i} onClick={() => (setTyped(w.text), setChosen(i))} className={cx('w-full rounded-control px-3 py-2 text-left', chosen === i ? 'bg-wash' : 'hover:bg-lift')}>
                    <span className="block break-words">
                      {w.title}, {w.artist}
                    </span>
                    <span className={cx('text-side', Math.abs(w.seconds - song.seconds) <= 3 ? 'text-good' : 'text-faint')}>{[w.album, w.seconds && clock(w.seconds), w.timed ? tr('follows the singing') : tr('without times')].filter(Boolean).join(' · ')}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
          <textarea aria-label={tr('Lyrics')} rows={14} value={text} onChange={(e) => (setTyped(e.target.value), setChosen(-1))} placeholder={tr('Write or paste them here')} className="field w-full" />
          <p className="text-side text-faint">{tr('Saved in a file beside the song, as {x}{beside}. The song itself isn’t changed.', { x: q.data.beside ? q.data.file : song.file.replace(/\.[^.]*$/, '.lrc'), beside: q.data.beside && tr('. The one there now is kept among its versions') })}</p>
          {error && (
            <p role="alert" className="text-bad">
              {error}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button onClick={onClose}>{tr('Cancel')}</Button>
            <Button
              variant="primary"
              busy={busy}
              disabled={!dirty || !text.trim()}
              onClick={async () => {
                setBusy(true)
                setError('')
                try {
                  await musicApi.saveWords(id, text)
                  qc.invalidateQueries({ queryKey: ['music'], predicate: (x) => x.queryKey[1] !== 'edit' && x.queryKey[1] !== 'words' })
                  toast(tr('Lyrics saved'))
                  onClose()
                } catch (e) {
                  setError(errorText(e))
                  setBusy(false)
                }
              }}
            >
              {tr('Save')}
            </Button>
          </div>
        </div>
      )}
    </Modal>
  )
}

// Which places may be asked, for an admin.
export function PlacesSettings() {
  const q = useQuery({ queryKey: ['music', 'all-places'], queryFn: musicApi.allPlaces })
  const qc = useQueryClient()
  const toast = useToast()
  if (q.isError) return <LoadError query={q} />
  if (!q.data) return <Spinner className="m-3" />
  const box = (p: Place, label: ReactNode) => (
    <label key={p.id} className="flex min-h-10 items-center gap-3 text-read">
      <input
        type="checkbox"
        checked={p.on}
        onChange={async () => {
          try {
            qc.setQueryData(['music', 'all-places'], await musicApi.setPlace(p.id, !p.on))
            qc.invalidateQueries({ queryKey: ['music', 'places'] })
            qc.invalidateQueries({ queryKey: ['music', 'listening'] })
          } catch (e) {
            toast(errorText(e), 'error')
          }
        }}
      />
      <span>{label}</span>
    </label>
  )
  const made = q.data.find((p) => p.id === 'listenbrainz')
  return (
    <>
    <section aria-labelledby="places" className="mt-6">
      <h3 id="places" className="mb-1 font-medium">
        {tr('Find online')}
      </h3>
      <p className="mb-2 text-read text-faint">{tr('Asked only when someone who edits a song presses the button. Only the title, artist and album they look for are sent.')}</p>
      {q.data
        .filter((p) => p !== made)
        .map((p) =>
          box(
            p,
            <>
              {p.name} <span className="text-faint">{tr('for {for}', { for: p.for })}</span>
            </>,
          ),
        )}
    </section>
    {made && (
      <section aria-labelledby="made" className="mt-6">
        <h3 id="made" className="mb-1 font-medium">
          {tr('Playlists from ListenBrainz')}
        </h3>
        <p className="mb-2 text-read text-faint">{tr('ListenBrainz makes playlists for people from what they play. Those who connected it can have them here, and Browsy asks for new ones some times a day. Only the person’s name there and their token are sent.')}</p>
        {box(made, tr('Let people have them here'))}
      </section>
    )}
    </>
  )
}
