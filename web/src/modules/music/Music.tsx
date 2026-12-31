import { useEffect, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { Hand, Import, ListPlus, Pencil, Plus, RefreshCw, Search, Settings2, Shuffle, SlidersHorizontal, Smartphone, Sparkles, Trash2, Users } from 'lucide-react'
import type { User } from '../../api'
import Artwork from '../../components/Artwork'
import { PlayersButton, PlayersFirst } from '../../components/PlayersDialog'
import PageHeader from '../../components/PageHeader'
import ViewBar from '../../components/ViewBar'
import { Empty, TidyButton } from '../../components/Listing'
import { Button, IconButton, Input, LoadError, Spinner, Waiting, cx, useDialogs } from '../../components/ui'
import { fold } from '../../lib/fold'
import { artistLink, coverUrl, lasts, musicApi } from './api'
import BringDialog from './BringDialog'
import { AppsDialog, FoldersDialog } from './Dialogs'
import ArtistPage from './Artist'
import { Albums, Songs } from './Find'
import { Top } from './Top'
import Listening from './Listening'
import { unreachable, useKept } from './device'
import { KeepButton } from './Keep'
import { ShareButton } from './Share'
import OnDevice from './OnDevice'
import SmartDialog, { described, useSmart } from './Smart'
import Tidy from './Tidy'
import EditDialog, { useEdits } from './Edit'
import { AddToPlaylist, AlbumGrid, ArtistGrid, PlayBoth, RadioButton, Section, SongList, Star, playAnything, source, useRun, useStarred } from './parts'
import { locale, tr } from '../../lib/i18n'
import { count } from '../../lib/counts'

const VIEWS = [
  ['', tr('Albums')],
  ['artists', tr('Artists')],
  ['songs', tr('Songs')],
  ['genres', tr('Genres')],
  ['playlists', tr('Playlists')],
  ['favourites', tr('Favourites')],
  ['listening', tr('My listening')],
  ['device', tr('On this device')],
] as const
export default function Music({ user }: { user: User }) {
  const [params, setParams] = useSearchParams()
  const [folders, setFolders] = useState(false)
  const [apps, setApps] = useState(false)
  const [bring, setBring] = useState(false)
  const status = useQuery({ queryKey: ['music', 'status'], queryFn: musicApi.status, refetchInterval: (q) => (q.state.data?.reading ? 2000 : 30_000) })
  const kept = useKept()
  // Without the server: what is here.
  const away = kept.sets.length > 0 && (status.fetchStatus === 'paused' || (status.isError && unreachable(status.error)))
  const qc = useQueryClient()
  const run = useRun()
  const edits = !!useEdits()?.edits
  const reading = !!status.data?.reading
  const done = status.data?.done ?? 0
  // What is found shows as it goes, some seconds apart.
  const shown = useRef({ at: 0, reading: false })
  useEffect(() => {
    if (!status.data || (reading && shown.current.reading && Date.now() - shown.current.at < 6000)) return
    shown.current = { at: Date.now(), reading }
    // These two go through the whole library: at the end only.
    const later = reading ? ['status', 'copies', 'inside'] : ['status']
    qc.invalidateQueries({ queryKey: ['music'], predicate: (q) => !later.includes(q.queryKey[1] as string) })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reading, done])

  const p = (k: string) => params.get(k) ?? ''
  const view = p('view')
  const q = p('q')
  const inside = (['album', 'artist', 'playlist', 'genre'] as const).find((k) => p(k))
  const tidying = view === 'tidy' && !inside && !q // a page of its own
  const state = useLocation().state as { begun?: boolean } | null
  const navigate = useNavigate()
  const [text, setText] = useState(q)
  useEffect(() => setText(q), [q])
  useEffect(() => {
    if (text.trim() === q) return
    // Searching is one step back to where it was begun from, also when the
    // words are taken out again.
    const t = setTimeout(() => {
      if (text.trim()) setParams({ q: text.trim() }, q ? { replace: true, state } : { state: { begun: true } })
      else if (state?.begun) navigate(-1)
      else setParams({}, { replace: true })
    }, 250)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text])

  return (
    <div>
      <PageHeader title={tr('Music')}>
        <Button onClick={() => setApps(true)}>
          <Smartphone className="h-4 w-4" /> <span className="max-sm:sr-only">{tr('Apps')}</span>
        </Button>
        {status.data?.setUp && <PlayersButton className="max-sm:hidden" />}
        {status.data?.setUp && (
          <IconButton label={tr('Bring from Spotify or another server')} onClick={() => setBring(true)}>
            <Import className="h-5 w-5" />
          </IconButton>
        )}
        {edits && status.data?.setUp && <TidyButton to="/music?view=tidy" />}
        <IconButton label={tr('Music folders')} onClick={() => setFolders(true)}>
          <Settings2 className="h-5 w-5" />
        </IconButton>
      </PageHeader>
      <div className="p-4">
        <div className="mb-4 flex flex-wrap items-center gap-2 empty:hidden">
          {!tidying && <ViewBar views={VIEWS.map(([v, label]) => ({ to: v ? `/music?view=${v}` : '/music', label, on: !inside && !q && view === v }))} />}
          {status.data?.setUp && !tidying && (
            <>
              <div className="relative min-w-36 flex-1 sm:max-w-sm sm:min-w-52">
                <Search className="pointer-events-none absolute top-3.5 left-3 h-4 w-4 text-faint" />
                <Input type="search" aria-label={tr('Search music')} placeholder={tr('Song, album or artist')} value={text} onChange={(e) => setText(e.target.value)} className="pl-9" />
              </div>
              <Button onClick={() => run(() => playAnything())} title={tr('Everything, in no order')}>
                <Shuffle className="h-4 w-4" /> <span>{tr('Shuffle all')}</span>
              </Button>
              <PlayersFirst />
            </>
          )}
          {reading && (
            <span role="status" className="flex items-center gap-2 text-read text-faint max-sm:w-full">
              <Spinner className="h-4 w-4" />
              {status.data!.todo > 0 ? tr('Reading songs, {done} of {todo}', { done: done.toLocaleString(locale), todo: status.data!.todo.toLocaleString(locale) }) : tr('Looking for songs')}
            </span>
          )}
        </div>
        {away ? (
          <>
            <p role="status" className="mb-4 text-read text-warn">
              {tr('No connection to Browsy. This is the music on this device.')}
            </p>
            <OnDevice />
          </>
        ) : status.isError && !status.data ? (
          <LoadError query={status} />
        ) : status.data && !status.data.setUp ? (
          <div className="mx-auto max-w-md py-16 text-center">
            <p className="mb-2 font-medium">{tr('No library yet')}</p>
            {user.role === 'admin' ? (
              <>
                <p className="mb-4 text-read text-faint">{tr('Choose the folders with your music. The songs show here and in your music apps; the files stay where they are.')}</p>
                <Button variant="primary" onClick={() => setFolders(true)}>
                  {tr('Choose folders')}
                </Button>
              </>
            ) : (
              <p className="text-read text-faint">{tr('An admin still has to choose the folders with the music.')}</p>
            )}
          </div>
        ) : p('album') ? (
          <AlbumPage key={p('album')} id={p('album')} />
        ) : p('artist') ? (
          <ArtistPage key={p('artist')} id={p('artist')} admin={user.role === 'admin'} />
        ) : p('playlist') ? (
          <PlaylistPage key={p('playlist')} id={p('playlist')} user={user} onGone={() => setParams({ view: 'playlists' }, { replace: true })} />
        ) : p('genre') ? (
          <Albums key={p('genre')} genre={p('genre')} />
        ) : q ? (
          <Found q={q} />
        ) : view === 'artists' ? (
          <Artists />
        ) : view === 'songs' ? (
          <Songs />
        ) : view === 'genres' ? (
          <Genres />
        ) : view === 'playlists' ? (
          <Playlists user={user} onOpen={(id) => setParams({ playlist: id })} />
        ) : view === 'favourites' ? (
          <Favourites />
        ) : view === 'listening' ? (
          <Listening />
        ) : view === 'device' ? (
          <OnDevice source={source} />
        ) : view === 'tidy' ? (
          <Tidy />
        ) : (
          <Albums />
        )}
      </div>
      {folders && <FoldersDialog user={user} onClose={() => setFolders(false)} />}
      {bring && <BringDialog user={user} onClose={() => setBring(false)} />}
      {apps && <AppsDialog user={user} onClose={() => setApps(false)} />}
    </div>
  )
}

function Artists() {
  const list = useQuery({ queryKey: ['music', 'artists'], queryFn: musicApi.artists })
  const [filter, setFilter] = useState('')
  if (list.isLoading) return <Waiting className="py-12" label={tr('Loading artists…')} />
  if (list.isError || !list.data) return <LoadError query={list} />
  const f = fold(filter.trim())
  const shown = list.data.filter((a) => fold(a.name).includes(f))
  return (
    <>
      <Input type="search" aria-label={tr('Find an artist')} placeholder={tr('Find among {n} artists', { n: list.data.length.toLocaleString(locale) })} value={filter} onChange={(e) => setFilter(e.target.value)} className="mb-4 sm:max-w-sm" />
      {!shown.length && <Empty>{f ? tr('Nothing matches.') : tr('No artists here.')}</Empty>}
      <ArtistGrid artists={shown} />
    </>
  )
}

function Genres() {
  const list = useQuery({ queryKey: ['music', 'genres'], queryFn: musicApi.genres })
  if (list.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (list.isError || !list.data) return <LoadError query={list} />
  if (!list.data.length) return <Empty>{tr('None of the songs says its genre.')}</Empty>
  return (
    <ul className="grid gap-x-6 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
      {list.data.map((g) => (
        <li key={g.value}>
          <Link to={`/music?genre=${encodeURIComponent(g.value)}`} className="flex min-h-12 items-center gap-3 border-b border-lift px-1 text-read hover:text-accent">
            <span className="min-w-0 flex-1 truncate">{g.value}</span>
            <span className="text-side text-faint">{g.songCount.toLocaleString(locale)}</span>
          </Link>
        </li>
      ))}
    </ul>
  )
}

function Found({ q }: { q: string }) {
  const r = useQuery({ queryKey: ['music', 'search', q], queryFn: () => musicApi.search(q), placeholderData: keepPreviousData })
  if (r.isLoading) return <Waiting className="py-12" label={tr('Searching…')} />
  if (r.isError || !r.data) return <LoadError query={r} />
  const { artists, albums, songs } = r.data
  if (!artists.length && !albums.length && !songs.length) return <Empty>{tr('Nothing matches “{x}”.', { x: q })}</Empty>
  return (
    <div className={cx(r.isPlaceholderData && 'opacity-60')}>
      {songs.length > 0 && (
        <Section title={tr('Songs')}>
          <SongList songs={songs} id={`search:${q}`} />
        </Section>
      )}
      {artists.length > 0 && (
        <Section title={tr('Artists')}>
          <ArtistGrid artists={artists} />
        </Section>
      )}
      {albums.length > 0 && (
        <Section title={tr('Albums')}>
          <AlbumGrid albums={albums} />
        </Section>
      )}
    </div>
  )
}

function Favourites() {
  const r = useStarred()
  if (r.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (r.isError || !r.data) return <LoadError query={r} />
  const { artists, albums, songs } = r.data
  if (!artists.length && !albums.length && !songs.length) return <Empty>{tr('Press the heart of a song, an album or an artist to find it here.')}</Empty>
  return (
    <>
      {songs.length > 0 && (
        <Section title={tr('Songs')}>
          <div className="mb-3">
            <PlayBoth id="favourites" get={() => songs} />
          </div>
          <SongList songs={songs} id="favourites" />
        </Section>
      )}
      {albums.length > 0 && (
        <Section title={tr('Albums')}>
          <AlbumGrid albums={albums} />
        </Section>
      )}
      {artists.length > 0 && (
        <Section title={tr('Artists')}>
          <ArtistGrid artists={artists} />
        </Section>
      )}
    </>
  )
}

function AlbumPage({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['music', 'album', id], queryFn: () => musicApi.album(id) })
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState(false)
  const edits = !!useEdits()?.edits
  const [, setParams] = useSearchParams()
  if (q.isLoading) return <Waiting className="py-12" label={tr('Loading the album…')} />
  if (q.isError || !q.data) return <LoadError query={q} />
  const a = q.data
  const songs = a.song ?? []
  // An album is known by its name and artist: with others, it is elsewhere.
  const moved = (albums: string[]) => albums.length === 1 && albums[0] !== id && setParams({ album: albums[0] }, { replace: true })
  return (
    <>
      <Top
        cover={coverUrl(a.coverArt)}
        fly={`album:${a.id}`}
        title={a.name}
        lines={[
          a.artist && (
            <Link to={artistLink(a.artistId)} className="text-base text-accent hover:underline">
              {a.artist}
            </Link>
          ),
          [a.year, a.genre, count(a.songCount, 'song'), lasts(a.duration)].filter(Boolean).join(' · '),
        ]}
      >
        <PlayBoth id={id} get={() => songs}>
          <RadioButton id={id} />
          <Star id={id} />
          <IconButton label={tr('Add to a playlist')} onClick={() => setAdding(true)}>
            <ListPlus className="h-5 w-5" />
          </IconButton>
          <KeepButton set={{ id, kind: 'album', name: a.name, by: a.artist, cover: a.coverArt }} songs={songs} />
          <ShareButton id={id} name={a.name} />
          {edits && (
            <IconButton label={tr('Edit the album')} onClick={() => setEditing(true)}>
              <Pencil className="h-5 w-5" />
            </IconButton>
          )}
        </PlayBoth>
      </Top>
      <SongList songs={songs} id={id} numbers onEdited={moved} />
      {editing && <EditDialog album={id} onClose={() => setEditing(false)} onDone={moved} />}
      {adding && <AddToPlaylist songs={songs} onClose={() => setAdding(false)} />}
    </>
  )
}

function Playlists({ user, onOpen }: { user: User; onOpen: (id: string) => void }) {
  const list = useQuery({ queryKey: ['music', 'playlists'], queryFn: musicApi.playlists })
  const smart = useSmart()
  const [making, setMaking] = useState(false)
  const dialogs = useDialogs()
  const qc = useQueryClient()
  const run = useRun()
  const create = async () => {
    const name = await dialogs.prompt({ title: tr('New playlist'), label: tr('Name'), confirm: tr('Create') })
    if (name?.trim())
      run(async () => {
        const p = await musicApi.createPlaylist(name.trim())
        qc.invalidateQueries({ queryKey: ['music', 'playlists'] })
        onOpen(p.id)
      })
  }
  if (list.isLoading) return <Waiting className="py-12" label={tr('Loading playlists…')} />
  if (list.isError || !list.data) return <LoadError query={list} />
  return (
    <>
      <div className="mb-4 flex flex-wrap gap-2">
        <Button onClick={create}>
          <Plus className="h-4 w-4" /> {tr('New playlist')}
        </Button>
        <Button onClick={() => setMaking(true)} title={tr('You say what songs it has, and it keeps itself up to date')}>
          <Sparkles className="h-4 w-4" /> {tr('New smart playlist')}
        </Button>
      </div>
      {making && <SmartDialog onClose={() => setMaking(false)} onDone={onOpen} />}
      {!list.data.length && <Empty>{tr('No playlists yet. Those you make in a music app show here too.')}</Empty>}
      <ul className="grid gap-x-6 sm:grid-cols-2 xl:grid-cols-3">
        {list.data.map((p) => (
          <li key={p.id}>
            <button onClick={() => onOpen(p.id)} className="flex w-full items-center gap-3 rounded-control p-2 text-left hover:bg-raised">
              <Artwork src={p.songCount ? coverUrl(p.coverArt, 256) : undefined} lazy className="h-14 w-14 shrink-0 rounded-mark" />
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-1.5 text-read font-medium">
                  <span className="truncate">{p.name}</span>
                  {smart.has(p.id) && <Sparkles className="h-3.5 w-3.5 shrink-0 text-warn" aria-label={tr('Smart')} />}
                </span>
                <span className="block truncate text-side text-faint">
                  {count(p.songCount, 'song')}
                  {p.songCount > 0 && ` · ${lasts(p.duration)}`}
                  {p.owner !== user.username ? tr(' · by {owner}', { owner: p.owner }) : p.public ? tr(' · everyone sees it') : ''}
                </span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </>
  )
}

function PlaylistPage({ id, user, onGone }: { id: string; user: User; onGone: () => void }) {
  const q = useQuery({ queryKey: ['music', 'playlist', id], queryFn: () => musicApi.playlist(id) })
  const smart = useSmart()
  const [ruling, setRuling] = useState(false)
  const dialogs = useDialogs()
  const qc = useQueryClient()
  const run = useRun()
  if (q.isLoading) return <Waiting className="py-12" label={tr('Loading the playlist…')} />
  if (q.isError || !q.data) return <LoadError query={q} />
  const p = q.data
  const songs = p.entry ?? []
  const own = p.owner === user.username
  const rules = smart.get(id)
  const made = own && !!p.readonly && smart.ready && rules === undefined // by ListenBrainz
  const change = (f: () => Promise<unknown>) =>
    run(async () => {
      await f()
      await Promise.all([qc.invalidateQueries({ queryKey: ['music', 'playlist', id] }), qc.invalidateQueries({ queryKey: ['music', 'playlists'] })])
    })
  return (
    <>
      <Top cover={songs.length ? coverUrl(p.coverArt) : undefined} title={p.name} lines={[!own && tr('By {owner}', { owner: p.owner }), rules !== undefined && described(rules), made && tr('Made for you by ListenBrainz, with the songs that are here'), [count(p.songCount, 'song'), p.songCount > 0 && lasts(p.duration), own && p.public && tr('everyone sees it')].filter(Boolean).join(' · ')]}>
        <PlayBoth id={id} get={() => songs}>
          <KeepButton set={{ id, kind: 'playlist', name: p.name }} songs={songs} />
          {songs.length > 0 && <ShareButton id={id} name={p.name} />}
          {own && (
            <>
              {rules !== undefined && (
                <>
                  <IconButton label={tr('Edit rules')} onClick={() => setRuling(true)}>
                    <SlidersHorizontal className="h-5 w-5" />
                  </IconButton>
                  {rules.includes('sort=random') && (
                    <IconButton label={tr('Other songs now')} onClick={() => change(() => musicApi.smartAgain(id))}>
                      <RefreshCw className="h-5 w-5" />
                    </IconButton>
                  )}
                </>
              )}
              {made && (
                <IconButton
                  label={tr('Make it a normal playlist')}
                  onClick={async () => {
                    if (await dialogs.confirm({ title: tr('Make it a normal playlist?'), message: tr('It keeps the songs it has now, and you change them by hand. No other of its kind comes from ListenBrainz.'), confirm: tr('Make it normal') })) change(() => musicApi.smartStop(id))
                  }}
                >
                  <Hand className="h-5 w-5" />
                </IconButton>
              )}
              <IconButton
                label={tr('Rename')}
                onClick={async () => {
                  const name = await dialogs.prompt({ title: tr('Rename the playlist'), label: tr('Name'), value: p.name, confirm: tr('Rename') })
                  if (name?.trim()) change(() => musicApi.changePlaylist(id, { name: name.trim() }))
                }}
              >
                <Pencil className="h-5 w-5" />
              </IconButton>
              <IconButton label={tr('Everyone sees it')} aria-pressed={!!p.public} className={p.public ? 'text-accent' : undefined} onClick={() => change(() => musicApi.changePlaylist(id, { public: !p.public }))}>
                <Users className="h-5 w-5" />
              </IconButton>
              <IconButton
                label={tr('Delete the playlist')}
                onClick={async () => {
                  if (!(await dialogs.confirm({ title: tr('Delete “{name}”?', { name: p.name }), message: tr('The songs themselves stay.'), confirm: tr('Delete'), danger: true }))) return
                  run(async () => {
                    await musicApi.deletePlaylist(id)
                    onGone()
                    qc.invalidateQueries({ queryKey: ['music', 'playlists'] })
                  })
                }}
              >
                <Trash2 className="h-5 w-5" />
              </IconButton>
            </>
          )}
        </PlayBoth>
      </Top>
      {!songs.length && <Empty>{rules !== undefined ? tr('No songs match yet.') : tr('Empty. Add songs with the menu beside each one.')}</Empty>}
      {ruling && <SmartDialog list={{ id, name: p.name, rules: rules ?? '' }} onClose={() => setRuling(false)} />}
      <SongList songs={songs} id={id} onTakeOut={p.readonly ? undefined : (i) => change(() => musicApi.takeOut(id, i))} />
    </>
  )
}
