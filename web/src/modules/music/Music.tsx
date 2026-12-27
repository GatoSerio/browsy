import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { Import, ListPlus, Pencil, Plus, RefreshCw, Search, Settings2, Shuffle, SlidersHorizontal, Smartphone, Sparkles, Trash2, Users } from 'lucide-react'
import type { User } from '../../api'
import Artwork from '../../components/Artwork'
import PageHeader from '../../components/PageHeader'
import { Button, IconButton, Input, LoadError, Spinner, Waiting, cx, useDialogs } from '../../components/ui'
import { fold } from '../../lib/fold'
import { artistLink, coverUrl, lasts, musicApi } from './api'
import BringDialog from './BringDialog'
import { AppsDialog, FoldersDialog } from './Dialogs'
import ArtistPage from './Artist'
import { Albums, Songs } from './Find'
import { Top, count } from './Top'
import Listening from './Listening'
import SmartDialog, { described, useSmart } from './Smart'
import Tidy from './Tidy'
import EditDialog, { useEdits } from './Edit'
import { AddToPlaylist, AlbumGrid, ArtistGrid, Empty, PlayBoth, RadioButton, Section, SongList, Star, playAnything, useRun, useStarred } from './parts'

const VIEWS = [
  ['', 'Albums'],
  ['artists', 'Artists'],
  ['songs', 'Songs'],
  ['genres', 'Genres'],
  ['playlists', 'Playlists'],
  ['favourites', 'Favourites'],
  ['listening', 'Listening'],
  ['tidy', 'Tidy up'],
] as const
// On a phone the bar of views is wider than the screen: the chosen one is
// scrolled into it, without moving the page.
const inSight = (el: HTMLElement | null) => {
  const bar = el?.parentElement
  if (!el || !bar) return
  const a = el.getBoundingClientRect()
  const b = bar.getBoundingClientRect()
  if (a.right > b.right) bar.scrollLeft += a.right - b.right + 4
  else if (a.left < b.left) bar.scrollLeft -= b.left - a.left + 4
}

export default function Music({ user }: { user: User }) {
  const [params, setParams] = useSearchParams()
  const [folders, setFolders] = useState(false)
  const [apps, setApps] = useState(false)
  const [bring, setBring] = useState(false)
  const status = useQuery({ queryKey: ['music', 'status'], queryFn: musicApi.status, refetchInterval: (q) => (q.state.data?.reading ? 2000 : 30_000) })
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
    qc.invalidateQueries({ queryKey: ['music'], predicate: (q) => q.queryKey[1] !== 'status' })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reading, done])

  const p = (k: string) => params.get(k) ?? ''
  const view = p('view')
  const q = p('q')
  const inside = (['album', 'artist', 'playlist', 'genre'] as const).find((k) => p(k))
  const [text, setText] = useState(q)
  useEffect(() => setText(q), [q])
  useEffect(() => {
    if (text.trim() === q) return
    const t = setTimeout(() => setParams(text.trim() ? { q: text.trim() } : {}, { replace: true }), 250)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text])

  return (
    <div>
      <PageHeader title="Music">
        <Button onClick={() => setApps(true)}>
          <Smartphone className="h-4 w-4" /> Apps
        </Button>
        {status.data?.setUp && (
          <IconButton label="Bring from another server" onClick={() => setBring(true)}>
            <Import className="h-5 w-5" />
          </IconButton>
        )}
        <IconButton label="Music folders" onClick={() => setFolders(true)}>
          <Settings2 className="h-5 w-5" />
        </IconButton>
      </PageHeader>
      <div className="p-4">
        <div className="mb-4 flex flex-wrap items-center gap-2">
          <nav aria-label="Library" className="flex max-w-full overflow-x-auto rounded-lg border border-slate-700 p-0.5 text-sm">
            {VIEWS.filter(([v]) => v !== 'tidy' || edits).map(([v, label]) => {
              const on = !inside && !q && view === v
              return (
                <button key={v} ref={on ? inSight : undefined} aria-current={on ? 'page' : undefined} onClick={() => setParams(v ? { view: v } : {})} className={cx('min-h-10 shrink-0 rounded-md px-3', on ? 'bg-slate-700 text-slate-50' : 'text-slate-300 hover:text-slate-50')}>
                  {label}
                </button>
              )
            })}
          </nav>
          {status.data?.setUp && (
            <>
              <div className="relative min-w-36 flex-1 sm:max-w-sm sm:min-w-52">
                <Search className="pointer-events-none absolute top-3.5 left-3 h-4 w-4 text-slate-500" />
                <Input type="search" aria-label="Search music" placeholder="Song, album or artist" value={text} onChange={(e) => setText(e.target.value)} className="pl-9" />
              </div>
              <Button onClick={() => run(() => playAnything())} title="Everything, in no order">
                <Shuffle className="h-4 w-4" /> <span>Shuffle all</span>
              </Button>
            </>
          )}
          {reading && (
            <span role="status" className="flex items-center gap-2 text-sm text-slate-400 max-sm:w-full">
              <Spinner className="h-4 w-4" />
              {status.data!.todo > 0 ? `Reading songs, ${done.toLocaleString()} of ${status.data!.todo.toLocaleString()}` : 'Looking for songs'}
            </span>
          )}
        </div>
        {status.isError && !status.data ? (
          <LoadError query={status} />
        ) : status.data && !status.data.setUp ? (
          <div className="mx-auto max-w-md py-16 text-center">
            <p className="mb-2 font-medium">No library yet</p>
            {user.role === 'admin' ? (
              <>
                <p className="mb-4 text-sm text-slate-400">Choose the folders with your music. The songs show here and in your music apps; the files stay where they are.</p>
                <Button variant="primary" onClick={() => setFolders(true)}>
                  Choose folders
                </Button>
              </>
            ) : (
              <p className="text-sm text-slate-400">An admin still has to choose the folders with the music.</p>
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
  if (list.isLoading) return <Waiting className="py-12" label="Loading artists…" />
  if (list.isError || !list.data) return <LoadError query={list} />
  const f = fold(filter.trim())
  const shown = list.data.filter((a) => fold(a.name).includes(f))
  return (
    <>
      <Input type="search" aria-label="Find an artist" placeholder={`Find among ${list.data.length.toLocaleString()} artists`} value={filter} onChange={(e) => setFilter(e.target.value)} className="mb-4 sm:max-w-sm" />
      {!shown.length && <Empty>{f ? 'Nothing matches.' : 'No artists here.'}</Empty>}
      <ArtistGrid artists={shown} />
    </>
  )
}

function Genres() {
  const list = useQuery({ queryKey: ['music', 'genres'], queryFn: musicApi.genres })
  if (list.isLoading) return <Waiting className="py-12" label="Loading…" />
  if (list.isError || !list.data) return <LoadError query={list} />
  if (!list.data.length) return <Empty>None of the songs says its genre.</Empty>
  return (
    <ul className="grid gap-x-6 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
      {list.data.map((g) => (
        <li key={g.value}>
          <Link to={`/music?genre=${encodeURIComponent(g.value)}`} className="flex min-h-12 items-center gap-3 border-b border-slate-800 px-1 text-sm hover:text-sky-300">
            <span className="min-w-0 flex-1 truncate">{g.value}</span>
            <span className="text-xs text-slate-500">{g.songCount.toLocaleString()}</span>
          </Link>
        </li>
      ))}
    </ul>
  )
}

function Found({ q }: { q: string }) {
  const r = useQuery({ queryKey: ['music', 'search', q], queryFn: () => musicApi.search(q), placeholderData: keepPreviousData })
  if (r.isLoading) return <Waiting className="py-12" label="Searching…" />
  if (r.isError || !r.data) return <LoadError query={r} />
  const { artists, albums, songs } = r.data
  if (!artists.length && !albums.length && !songs.length) return <Empty>Nothing matches “{q}”.</Empty>
  return (
    <div className={cx(r.isPlaceholderData && 'opacity-60')}>
      {songs.length > 0 && (
        <Section title="Songs">
          <SongList songs={songs} id={`search:${q}`} />
        </Section>
      )}
      {artists.length > 0 && (
        <Section title="Artists">
          <ArtistGrid artists={artists} />
        </Section>
      )}
      {albums.length > 0 && (
        <Section title="Albums">
          <AlbumGrid albums={albums} />
        </Section>
      )}
    </div>
  )
}

function Favourites() {
  const r = useStarred()
  if (r.isLoading) return <Waiting className="py-12" label="Loading…" />
  if (r.isError || !r.data) return <LoadError query={r} />
  const { artists, albums, songs } = r.data
  if (!artists.length && !albums.length && !songs.length) return <Empty>Press the heart of a song, an album or an artist to find it here.</Empty>
  return (
    <>
      {songs.length > 0 && (
        <Section title="Songs">
          <div className="mb-3">
            <PlayBoth id="favourites" get={() => songs} />
          </div>
          <SongList songs={songs} id="favourites" />
        </Section>
      )}
      {albums.length > 0 && (
        <Section title="Albums">
          <AlbumGrid albums={albums} />
        </Section>
      )}
      {artists.length > 0 && (
        <Section title="Artists">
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
  if (q.isLoading) return <Waiting className="py-12" label="Loading the album…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const a = q.data
  const songs = a.song ?? []
  // An album is known by its name and artist: with others, it is elsewhere.
  const moved = (albums: string[]) => albums.length === 1 && albums[0] !== id && setParams({ album: albums[0] }, { replace: true })
  return (
    <>
      <Top
        cover={coverUrl(a.coverArt)}
        title={a.name}
        lines={[
          a.artist && (
            <Link to={artistLink(a.artistId)} className="text-base text-sky-300 hover:underline">
              {a.artist}
            </Link>
          ),
          [a.year, a.genre, count(a.songCount, 'song'), lasts(a.duration)].filter(Boolean).join(' · '),
        ]}
      >
        <PlayBoth id={id} get={() => songs}>
          <RadioButton id={id} />
          <Star id={id} />
          <IconButton label="Add to a playlist" onClick={() => setAdding(true)}>
            <ListPlus className="h-5 w-5" />
          </IconButton>
          {edits && (
            <IconButton label="Edit the album" onClick={() => setEditing(true)}>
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
    const name = await dialogs.prompt({ title: 'New playlist', label: 'Name', confirm: 'Create' })
    if (name?.trim())
      run(async () => {
        const p = await musicApi.createPlaylist(name.trim())
        qc.invalidateQueries({ queryKey: ['music', 'playlists'] })
        onOpen(p.id)
      })
  }
  if (list.isLoading) return <Waiting className="py-12" label="Loading playlists…" />
  if (list.isError || !list.data) return <LoadError query={list} />
  return (
    <>
      <div className="mb-4 flex flex-wrap gap-2">
        <Button onClick={create}>
          <Plus className="h-4 w-4" /> New playlist
        </Button>
        <Button onClick={() => setMaking(true)} title="You say what songs it has, and it keeps itself up to date">
          <Sparkles className="h-4 w-4" /> New smart playlist
        </Button>
      </div>
      {making && <SmartDialog onClose={() => setMaking(false)} onDone={onOpen} />}
      {!list.data.length && <Empty>No playlists yet. Those you make in a music app show here too.</Empty>}
      <ul className="grid gap-x-6 sm:grid-cols-2 xl:grid-cols-3">
        {list.data.map((p) => (
          <li key={p.id}>
            <button onClick={() => onOpen(p.id)} className="flex w-full items-center gap-3 rounded-lg p-2 text-left hover:bg-slate-900">
              <Artwork src={p.songCount ? coverUrl(p.coverArt, 256) : undefined} lazy className="h-14 w-14 shrink-0 rounded" />
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-1.5 text-sm font-medium">
                  <span className="truncate">{p.name}</span>
                  {smart.has(p.id) && <Sparkles className="h-3.5 w-3.5 shrink-0 text-amber-300" aria-label="Smart" />}
                </span>
                <span className="block truncate text-xs text-slate-400">
                  {count(p.songCount, 'song')}
                  {p.songCount > 0 && ` · ${lasts(p.duration)}`}
                  {p.owner !== user.username ? ` · by ${p.owner}` : p.public ? ' · everyone sees it' : ''}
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
  if (q.isLoading) return <Waiting className="py-12" label="Loading the playlist…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const p = q.data
  const songs = p.entry ?? []
  const own = p.owner === user.username
  const rules = smart.get(id)
  const change = (f: () => Promise<unknown>) =>
    run(async () => {
      await f()
      await Promise.all([qc.invalidateQueries({ queryKey: ['music', 'playlist', id] }), qc.invalidateQueries({ queryKey: ['music', 'playlists'] })])
    })
  return (
    <>
      <Top cover={songs.length ? coverUrl(p.coverArt) : undefined} title={p.name} lines={[!own && `By ${p.owner}`, rules !== undefined && described(rules), [count(p.songCount, 'song'), p.songCount > 0 && lasts(p.duration), own && p.public && 'everyone sees it'].filter(Boolean).join(' · ')]}>
        <PlayBoth id={id} get={() => songs}>
          {own && (
            <>
              {rules !== undefined && (
                <>
                  <IconButton label="What songs it has" onClick={() => setRuling(true)}>
                    <SlidersHorizontal className="h-5 w-5" />
                  </IconButton>
                  {rules.includes('sort=random') && (
                    <IconButton label="Other songs now" onClick={() => change(() => musicApi.smartAgain(id))}>
                      <RefreshCw className="h-5 w-5" />
                    </IconButton>
                  )}
                </>
              )}
              <IconButton
                label="Rename"
                onClick={async () => {
                  const name = await dialogs.prompt({ title: 'Rename the playlist', label: 'Name', value: p.name, confirm: 'Rename' })
                  if (name?.trim()) change(() => musicApi.changePlaylist(id, { name: name.trim() }))
                }}
              >
                <Pencil className="h-5 w-5" />
              </IconButton>
              <IconButton label={p.public ? 'Keep it to yourself' : 'Show it to everyone'} aria-pressed={p.public} className={p.public ? 'text-sky-400' : undefined} onClick={() => change(() => musicApi.changePlaylist(id, { public: !p.public }))}>
                <Users className="h-5 w-5" />
              </IconButton>
              <IconButton
                label="Delete the playlist"
                onClick={async () => {
                  if (!(await dialogs.confirm({ title: `Delete “${p.name}”?`, message: 'The songs themselves stay.', confirm: 'Delete', danger: true }))) return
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
      {!songs.length && <Empty>{rules !== undefined ? 'No song is as it asks now. Those that come to be will show here.' : 'Empty. Add songs with the menu beside each one.'}</Empty>}
      {ruling && <SmartDialog list={{ id, name: p.name, rules: rules ?? '' }} onClose={() => setRuling(false)} />}
      <SongList songs={songs} id={id} onTakeOut={p.readonly ? undefined : (i) => change(() => musicApi.takeOut(id, i))} />
    </>
  )
}
