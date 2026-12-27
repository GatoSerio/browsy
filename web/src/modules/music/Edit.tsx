import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Check, Globe, ImageUp, Search, Undo2 } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { Button, Field, IconButton, Input, LoadError, Modal, Spinner, Waiting, cx, errorText, useToast } from '../../components/ui'
import { clock } from '../../lib/subtitles'
import { coverUrl, musicApi, offeredCover, type EditSong, type FieldName, type Fields, type Offer } from './api'
import { writeInside } from './inside'
import { matchTracks } from './match'

// Putting right what one song, some, or an album say. What is written is
// kept by song: a field of many shows what they have in common.

export const LABELS: Record<FieldName, string> = {
  title: 'Title',
  artist: 'Artist',
  album: 'Album',
  albumArtist: 'Album artist',
  genre: 'Genre',
  year: 'Year',
  track: 'Number',
  disc: 'Disc',
  bpm: 'Speed (BPM)',
  kind: 'Kind of album',
}
const KINDS = [
  ['', 'Not said'],
  ['album', 'Album'],
  ['single', 'Single'],
  ['ep', 'EP'],
  ['album; compilation', 'Compilation'],
  ['album; live', 'Live album'],
  ['album; soundtrack', 'Soundtrack'],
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
    <Modal title="Edit details" onClose={onClose}>
      {q.isError ? <LoadError query={q} /> : <Waiting className="py-8" label="Loading the details…" />}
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
      <Modal title="Edit details" onClose={onClose}>
        <p className="text-sm text-slate-300">Only people who can change the files can change their details.</p>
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
            <IconButton type="button" label={`Use this ${label.toLowerCase()}`} onClick={what.take} className="text-sky-300!">
              <ArrowLeft className="h-5 w-5 max-lg:rotate-90" />
            </IconButton>
          ) : what.taken ? (
            <IconButton type="button" label={`Put back the ${label.toLowerCase()}`} onClick={what.back}>
              <Undo2 className="h-5 w-5" />
            </IconButton>
          ) : (
            <Check aria-label="The same" className="m-2.5 h-5 w-5 text-slate-500" />
          )}
        </div>
        <div className="min-w-0 lg:pt-6">{what.offered}</div>
      </div>
    )
  const said = (text: string, bright: boolean) => <p className={cx('min-h-11 rounded-lg border border-slate-800 px-3 py-2.5 text-sm break-words', bright ? 'text-slate-100' : 'text-slate-500')}>{text || 'Not given'}</p>

  const kindName = (k: string) => KINDS.find(([x]) => x === k)?.[1] ?? k
  const field = (f: FieldName) => {
    const now = shared(f)
    const fixed = songs.filter((s) => s.fixed[f] !== undefined && s.fixed[f] !== v.rows[s.id][f])
    const props = { value: now ?? '', placeholder: now === null ? 'Several; leave empty to keep them' : undefined, onChange: (e: { target: { value: string } }) => put((id) => ({ [f]: e.target.value || shared(f, first) !== null ? e.target.value : first.rows[id][f] })) }
    const input = (
      <div>
        <Field label={LABELS[f] + (f === 'artist' || f === 'genre' ? ' (put ; between several)' : '')}>
          {f === 'kind' ? (
            <select {...props} className="h-11 w-full rounded-lg border border-slate-700 bg-slate-950 px-3 text-base sm:text-sm">
              {now === null && <option value="">Several; as they are</option>}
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
          <p className="mt-1 text-xs break-words text-slate-400">
            {one ? (one.fixed[f] ? `The file says ${f === 'kind' ? kindName(one.fixed[f]!) : one.fixed[f]}. ` : 'The file doesn’t say it. ') : 'Changed here. '}
            <button type="button" className="text-sky-300 hover:underline" onClick={() => put((id) => ({ [f]: songs.find((s) => s.id === id)!.fixed[f] ?? v.rows[id][f] }))}>
              Go by the {one ? 'file' : 'files'}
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
      <Artwork src={shownCover} className="aspect-square w-28 shrink-0 rounded-lg lg:w-40" />
      <div className="flex min-w-0 flex-col items-start gap-2 text-sm">
        {v.cover === 'file' ? <p className="text-slate-400">The one in the file, or beside it.</p> : !v.cover && covers.length > 1 && <p className="text-slate-400">They have several covers.</p>}
        <Button type="button" onClick={() => pick.current?.click()}>
          <ImageUp className="h-4 w-4" /> From this device
        </Button>
        {v.cover ? (
          <Button type="button" onClick={() => setV({ ...v, cover: '' })}>
            Keep the old cover
          </Button>
        ) : (
          songs.some((s) => s.ownCover) && (
            <Button type="button" onClick={() => setV({ ...v, cover: 'file' })}>
              Use the {one ? 'file’s' : 'files’'} cover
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
      set: Object.fromEntries(
        ONE.filter((f) => v.rows[s.id][f].trim() !== s.now[f]).map((f) => [f, v.rows[s.id][f].trim() === s.fixed[f] ? null : v.rows[s.id][f]]),
      ),
    }))
    .filter((c) => v.cover || Object.keys(c.set).length)
  const save = async () => {
    if (!changes.length) return onClose()
    setBusy(true)
    setError('')
    try {
      const done = await musicApi.edit(changes, v.cover || undefined)
      // Saved in Browsy by now: what goes wrong in a file is said, and waits in Tidy up.
      let not = ''
      if (admin && inside) {
        const r = await writeInside((await musicApi.insideLook(changes.map((c) => c.id))).songs, (n, of) => setProgress(of > 1 ? `${n} of ${of}` : '')).catch((e) => ({ failed: [errorText(e)] }))
        if (r.failed.length) not = r.failed.length === 1 ? `Saved in Browsy, but not inside the file: ${lower(r.failed[0])}` : `Saved in Browsy, but not inside ${r.failed.length} files. See Tidy up.`
      }
      await qc.invalidateQueries({ queryKey: ['music'], predicate: (x) => x.queryKey[1] !== 'edit' })
      toast(not || (done.songs === 1 ? 'Saved' : `Saved in ${done.songs.toLocaleString()} songs`), not ? 'error' : undefined)
      onClose()
      onDone?.(done.albums)
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  const start = { title: one?.now.title ?? '', artist: shared('albumArtist') || shared('artist') || songs[0].now.artist, album: shared('album') ?? songs[0].now.album }

  return (
    <Modal title={one ? 'Edit details' : `Edit ${songs.length.toLocaleString()} songs`} onClose={onClose} wide="full" dirty={changes.length > 0}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          save()
        }}
        className="space-y-3"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="min-w-0 flex-1 basis-60 text-sm text-slate-400">
            Everyone sees these details, here and in music apps. {!(admin && inside) && `The ${one ? 'file isn’t' : 'files aren’t'} changed.`}
            {locked > 0 && ` ${locked.toLocaleString()} more you may not change stay as they are.`}
          </p>
          {!offer && (
            <Button type="button" aria-expanded={finding} onClick={() => setFinding(!finding)}>
              <Globe className="h-4 w-4" /> Find online
            </Button>
          )}
        </div>
        {offer && (
          <div ref={bar} className="flex flex-wrap items-center gap-2 rounded-lg border border-slate-700 p-3">
            <p role="status" className="mr-auto text-sm">
              Beside what {offer.found.source} has. Take what you want, then save.
            </p>
            <Button type="button" onClick={() => takeAll(false)}>
              Use all
            </Button>
            <Button type="button" onClick={() => takeAll(true)}>
              Only what’s missing
            </Button>
            <Button type="button" variant="ghost" onClick={() => setV(offer.before)}>
              Put all back
            </Button>
            <Button type="button" variant="ghost" onClick={() => setOffer(null)}>
              Other results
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
              beside('cover', 'Cover', <div className="lg:pt-6">{cover}</div>, {
                offered: got?.cover ? (
                  <img
                    src={offeredCover(got.cover)}
                    alt={`Cover from ${got.source}`}
                    className="w-28 rounded-lg lg:w-40"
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
              <section aria-label="Songs">
                <h3 className="mb-2 text-sm font-medium">Songs</h3>
                {offer && tracks && (
                  <p className="mb-2 text-sm text-slate-400">
                    {tracks.size} of {songs.length} found in what {offer.found.source} has.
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
                          'Song',
                          <div className={cx(offer && 'lg:pt-6')}>
                            <div className="flex gap-2">
                              {songs.some((x) => v.rows[x.id].disc) && own('disc', 'Disc', 'w-12! shrink-0 px-1! text-center', true)}
                              {own('track', 'Number', 'w-14! shrink-0 px-1! text-center', true)}
                              {own('title', 'Title', 'min-w-0 flex-1')}
                            </div>
                            {shared('artist') === null && <p className="mt-0.5 truncate text-xs text-slate-400">{r.artist}</p>}
                          </div>,
                          {
                            offered: said(t ? [[t.disc > 1 && t.disc, t.track].filter(Boolean).join('-') + '.', t.title, t.seconds && `(${clock(t.seconds)})`, t.artist && t.artist !== offered('albumArtist') && `· ${t.artist}`].filter(Boolean).join(' ') : 'Not found there', !!t && !same),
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
        <input ref={pick} type="file" accept="image/*" hidden onChange={(e) => (upload(e.target.files?.[0]), (e.target.value = ''))} aria-label="A picture for the cover" />
        {error && (
          <p role="alert" className="text-sm text-red-400">
            {error}
          </p>
        )}
        <div className="flex flex-wrap items-center justify-end gap-2 pt-2">
          {admin && (
            <label className="mr-auto flex min-h-10 items-center gap-3 text-sm">
              <input
                type="checkbox"
                className="h-4 w-4 shrink-0 accent-sky-500"
                checked={inside}
                onChange={(e) => {
                  setInside(e.target.checked)
                  localStorage.setItem(INSIDE, e.target.checked ? '1' : '')
                }}
              />
              <span>
                Save inside the {one ? 'file' : 'files'} too <span className="text-slate-400">(the old one is kept among its versions)</span>
              </span>
            </label>
          )}
          <Button type="button" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!changes.length}>
            {progress || 'Save'}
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
  const places = useEdits()?.places.filter((p) => p.on && p.for !== 'lyrics')
  const song = songs[0].id
  const find = useMutation({
    mutationFn: () => (one ? musicApi.findSongOnline({ song, title: q.title, artist: q.artist, album: q.album, seconds: one.seconds }) : musicApi.findAlbumOnline({ song, artist: q.artist, album: q.album, songs: songs.length })),
  })
  const use = async (o: Offer, i: number) => {
    if (o.id) {
      setUsing(i)
      const more = await musicApi.more(song, o.id).catch(() => null)
      setUsing(-1)
      if (!more) toast(`${o.source} didn’t give the rest of the details`, 'error')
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
    <section aria-label="Find online" className="space-y-3 rounded-lg border border-slate-700 p-3">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-1">
        {one && input('title', 'Title to find')}
        {input('artist', 'Artist to find')}
        {!one && input('album', 'Album to find')}
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="min-w-0 flex-1 basis-40 text-xs text-slate-400">{places && (places.length ? `Sends only this to ${new Intl.ListFormat('en').format(places.map((p) => p.name))}.` : 'An admin has turned off every place to look.')}</p>
        <Button type="button" onClick={() => find.mutate()} busy={find.isPending} disabled={!places?.length}>
          <Search className="h-4 w-4" /> Search
        </Button>
      </div>
      {find.isPending && <Waiting className="py-4" label="Searching…" hint="MusicBrainz is often busy, and is asked again" />}
      {find.isError && (
        <p role="alert" className="text-sm text-red-400">
          {errorText(find.error)}
        </p>
      )}
      {find.data?.failed.map((f) => (
        <p key={f.source} role="status" className="text-sm text-amber-300">
          {f.busy ? `${f.source} takes no more questions for now. Try again in a minute.` : `${f.source} didn’t answer. Try again in a moment.`}
        </p>
      ))}
      {find.data && !find.data.results.length && <p className="text-sm text-slate-400">Nothing found. Try fewer words, or only {one ? 'the title' : 'the album'}.</p>}
      {!!find.data?.results.length && (
        <ul className="max-h-112 divide-y divide-slate-800 overflow-y-auto">
          {find.data.results.map((o, i) => (
            <li key={i} className="flex gap-3 py-3 text-sm">
              <Artwork src={o.cover && offeredCover(o.cover)} lazy className="h-16 w-16 shrink-0 rounded" />
              <div className="min-w-0 flex-1">
                <p className="font-medium break-words">{one ? o.title : o.album}</p>
                <p className="break-words text-slate-300">{(one ? o.artist : o.albumArtist)?.replace(/; /g, ', ')}</p>
                <p className="text-xs break-words text-slate-400">
                  {[one && o.album, o.year, o.kind && KINDS.find(([k]) => k === o.kind)?.[1], !one && o.songs && `${o.songs} ${o.songs === 1 ? 'song' : 'songs'}`, o.seconds && clock(o.seconds)].filter(Boolean).join(' · ')}
                </p>
                {o.edition && <p className="text-xs break-words text-slate-500">{o.edition}</p>}
                <div className="mt-2 flex flex-wrap items-center gap-2">
                  <Button type="button" className="min-h-9 py-1" busy={using === i} disabled={using >= 0} onClick={() => use(o, i)}>
                    Compare
                  </Button>
                  <span className="text-xs text-slate-500">{o.source}</span>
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
    <Modal title="Lyrics" onClose={onClose} wide dirty={dirty}>
      {q.isError ? (
        <LoadError query={q} />
      ) : !q.data || !song ? (
        <Waiting className="py-8" label="Loading…" />
      ) : (
        <div className="space-y-3 text-sm">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="min-w-0 flex-1 basis-60 text-slate-400">
              {song.now.title}, {song.now.artist.replace(/; /g, ', ')} ({clock(song.seconds)})
            </p>
            {on && (
              <Button onClick={() => find.mutate()} busy={find.isPending} title="Sends the title and artist to LRCLIB">
                <Globe className="h-4 w-4" /> Find on LRCLIB
              </Button>
            )}
          </div>
          {find.isError && (
            <p role="alert" className="text-red-400">
              {errorText(find.error)}
            </p>
          )}
          {find.data && !find.data.results.length && <p className="text-slate-400">LRCLIB hasn’t got them.</p>}
          {!!find.data?.results.length && (
            <ul aria-label="Found" className="max-h-56 space-y-1 overflow-y-auto rounded-lg border border-slate-800 p-1">
              {find.data.results.map((w, i) => (
                <li key={i}>
                  <button aria-pressed={chosen === i} onClick={() => (setTyped(w.text), setChosen(i))} className={cx('w-full rounded-lg px-3 py-2 text-left', chosen === i ? 'bg-sky-600/20' : 'hover:bg-slate-800')}>
                    <span className="block break-words">
                      {w.title}, {w.artist}
                    </span>
                    <span className={cx('text-xs', Math.abs(w.seconds - song.seconds) <= 3 ? 'text-emerald-300' : 'text-slate-400')}>{[w.album, w.seconds && clock(w.seconds), w.timed ? 'follows the singing' : 'without times'].filter(Boolean).join(' · ')}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
          <textarea aria-label="Lyrics" rows={14} value={text} onChange={(e) => (setTyped(e.target.value), setChosen(-1))} placeholder="Write or paste them here" className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-base text-slate-100 outline-none focus:border-sky-500 sm:text-sm" />
          <p className="text-xs text-slate-400">Saved in a file beside the song, as {q.data.beside ? q.data.file : song.file.replace(/\.[^.]*$/, '.lrc')}{q.data.beside && '. The one there now is kept among its versions'}. The song itself isn’t changed.</p>
          {error && (
            <p role="alert" className="text-red-400">
              {error}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button onClick={onClose}>Cancel</Button>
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
                  toast('Lyrics saved')
                  onClose()
                } catch (e) {
                  setError(errorText(e))
                  setBusy(false)
                }
              }}
            >
              Save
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
  return (
    <section aria-labelledby="places" className="mt-6">
      <h3 id="places" className="mb-1 font-medium">
        Find online
      </h3>
      <p className="mb-2 text-sm text-slate-400">Asked only when someone who edits a song presses the button. Only the title, artist and album they look for are sent.</p>
      {q.data.map((p) => (
        <label key={p.id} className="flex min-h-10 items-center gap-3 text-sm">
          <input
            type="checkbox"
            className="h-4 w-4 accent-sky-500"
            checked={p.on}
            onChange={async () => {
              try {
                qc.setQueryData(['music', 'all-places'], await musicApi.setPlace(p.id, !p.on))
                qc.invalidateQueries({ queryKey: ['music', 'places'] })
              } catch (e) {
                toast(errorText(e), 'error')
              }
            }}
          />
          <span>
            {p.name} <span className="text-slate-400">for {p.for}</span>
          </span>
        </label>
      ))}
    </section>
  )
}
