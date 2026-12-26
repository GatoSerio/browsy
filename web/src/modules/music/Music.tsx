import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Import, ListPlus, Pencil, Plus, Search, Settings2, Shuffle, Smartphone, Trash2, Users } from 'lucide-react'
import type { User } from '../../api'
import Artwork from '../../components/Artwork'
import PageHeader from '../../components/PageHeader'
import { Button, IconButton, Input, LoadError, Spinner, Waiting, cx, useDialogs } from '../../components/ui'
import { fold } from '../../lib/fold'
import { ALBUMS, SONGS, coverUrl, lasts, musicApi, type Song } from './api'
import BringDialog from './BringDialog'
import { AppsDialog, FoldersDialog } from './Dialogs'
import { AddToPlaylist, AlbumGrid, ArtistGrid, PlayBoth, SongList, Star, artistLink, playAnything, useRun, useStarred } from './parts'

const VIEWS = [
  ['', 'Albums'],
  ['artists', 'Artists'],
  ['songs', 'Songs'],
  ['genres', 'Genres'],
  ['playlists', 'Playlists'],
  ['favourites', 'Favourites'],
] as const
const SORTS = [
  ['newest', 'Newest'],
  ['alphabeticalByName', 'Title'],
  ['alphabeticalByArtist', 'Artist'],
  ['recent', 'Played lately'],
  ['frequent', 'Most played'],
] as const
const selectCls = 'min-h-11 rounded-lg border border-slate-700 bg-slate-900 px-3 text-sm'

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
            {VIEWS.map(([v, label]) => {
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
          <ArtistPage key={p('artist')} id={p('artist')} />
        ) : p('playlist') ? (
          <PlaylistPage key={p('playlist')} id={p('playlist')} user={user} onGone={() => setParams({ view: 'playlists' }, { replace: true })} />
        ) : p('genre') ? (
          <Albums key={p('genre')} genre={p('genre')} sort="byGenre" />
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
        ) : (
          <Albums sort={p('sort') || 'newest'} onSort={(sort) => setParams(sort === 'newest' ? {} : { sort }, { replace: true })} />
        )}
      </div>
      {folders && <FoldersDialog user={user} onClose={() => setFolders(false)} />}
      {bring && <BringDialog user={user} onClose={() => setBring(false)} />}
      {apps && <AppsDialog user={user} onClose={() => setApps(false)} />}
    </div>
  )
}

const Empty = ({ children }: { children: ReactNode }) => <p className="py-12 text-center text-sm text-slate-400">{children}</p>

// The next page loads as its end comes near.
function End({ list }: { list: { hasNextPage: boolean; isFetchingNextPage: boolean; fetchNextPage: () => unknown } }) {
  const end = useRef<HTMLDivElement>(null)
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = list
  useEffect(() => {
    if (!end.current || !hasNextPage || isFetchingNextPage) return
    const io = new IntersectionObserver((es) => es[0].isIntersecting && fetchNextPage(), { rootMargin: '800px' })
    io.observe(end.current)
    return () => io.disconnect()
  }, [hasNextPage, isFetchingNextPage, fetchNextPage])
  return (
    <div ref={end} className="flex h-16 items-center justify-center">
      {isFetchingNextPage && <Spinner />}
    </div>
  )
}

function Albums({ sort, genre, onSort }: { sort: string; genre?: string; onSort?: (s: string) => void }) {
  const run = useRun()
  const list = useInfiniteQuery({
    queryKey: ['music', 'albums', sort, genre],
    queryFn: ({ pageParam }) => musicApi.albums(sort, pageParam, { genre }),
    initialPageParam: 0,
    getNextPageParam: (last, all) => (last.length < ALBUMS ? undefined : all.length * ALBUMS),
    placeholderData: keepPreviousData,
  })
  const albums = list.data?.pages.flat() ?? []
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-2">
        {genre && <Heading back="/music?view=genres">{genre}</Heading>}
        {genre && (
          <Button onClick={() => run(() => playAnything(genre))}>
            <Shuffle className="h-4 w-4" /> Shuffle
          </Button>
        )}
        {onSort && (
          <select aria-label="Sort by" className={selectCls} value={sort} onChange={(e) => onSort(e.target.value)}>
            {SORTS.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        )}
      </div>
      {list.isLoading && <Waiting className="py-12" label="Loading albums…" />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !albums.length && <Empty>{sort === 'recent' || sort === 'frequent' ? 'Nothing played yet.' : 'No albums here.'}</Empty>}
      <AlbumGrid albums={albums} />
      <End list={list} />
    </>
  )
}

function Songs() {
  const list = useInfiniteQuery({
    queryKey: ['music', 'songs'],
    queryFn: ({ pageParam }) => musicApi.songs(pageParam),
    initialPageParam: 0,
    getNextPageParam: (last, all) => (last.length < SONGS ? undefined : all.length * SONGS),
  })
  const songs = list.data?.pages.flat() ?? []
  return (
    <>
      {list.isLoading && <Waiting className="py-12" label="Loading songs…" />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !songs.length && <Empty>No songs here.</Empty>}
      <SongList songs={songs} id="songs" />
      <End list={list} />
    </>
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

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="mb-8" aria-label={title}>
      <h2 className="mb-3 text-sm font-medium tracking-wide text-slate-400 uppercase">{title}</h2>
      {children}
    </section>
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

function Heading({ back, children }: { back: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 items-center gap-1">
      <Link to={back} aria-label="Back to all" className="rounded-lg p-2 text-slate-300 hover:bg-slate-800">
        <ArrowLeft className="h-5 w-5" />
      </Link>
      <h2 className="min-w-0 text-lg font-semibold break-words">{children}</h2>
    </div>
  )
}

function Top({ cover, round, title, lines, children }: { cover?: string; round?: boolean; title: string; lines: ReactNode[]; children: ReactNode }) {
  return (
    <div className="mb-6 flex gap-4 max-sm:flex-col sm:items-end sm:gap-6">
      <Artwork src={cover} className={cx('aspect-square w-44 shrink-0 shadow-xl sm:w-52', round ? 'rounded-full' : 'rounded-lg')} />
      <div className="min-w-0 space-y-2">
        <h2 className="text-2xl font-semibold break-words">{title}</h2>
        {lines.filter(Boolean).map((l, i) => (
          <p key={i} className="text-sm text-slate-400">
            {l}
          </p>
        ))}
        <div className="pt-1">{children}</div>
      </div>
    </div>
  )
}

const count = (n: number, one: string) => `${n.toLocaleString()} ${n === 1 ? one : `${one}s`}`

function AlbumPage({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['music', 'album', id], queryFn: () => musicApi.album(id) })
  const [adding, setAdding] = useState(false)
  if (q.isLoading) return <Waiting className="py-12" label="Loading the album…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const a = q.data
  const songs = a.song ?? []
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
          <Star id={id} />
          <IconButton label="Add to a playlist" onClick={() => setAdding(true)}>
            <ListPlus className="h-5 w-5" />
          </IconButton>
        </PlayBoth>
      </Top>
      <SongList songs={songs} id={id} numbers />
      {adding && <AddToPlaylist songs={songs} onClose={() => setAdding(false)} />}
    </>
  )
}

function ArtistPage({ id }: { id: string }) {
  const q = useQuery({ queryKey: ['music', 'artist', id], queryFn: () => musicApi.artist(id) })
  if (q.isLoading) return <Waiting className="py-12" label="Loading the artist…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const a = q.data
  const albums = a.album ?? []
  // On other people's albums, only the songs they are in.
  const songs = async (): Promise<Song[]> => {
    const all = await Promise.all(albums.map((x) => musicApi.album(x.id)))
    return all.flatMap((x) => (x.artistId === id ? (x.song ?? []) : (x.song ?? []).filter((s) => s.artistId === id || s.artists?.some((y) => y.id === id))))
  }
  return (
    <>
      <Top round cover={coverUrl(a.coverArt)} title={a.name} lines={[count(a.albumCount, 'album')]}>
        <PlayBoth id={id} get={songs}>
          <Star id={id} />
        </PlayBoth>
      </Top>
      <AlbumGrid albums={albums} />
    </>
  )
}

function Playlists({ user, onOpen }: { user: User; onOpen: (id: string) => void }) {
  const list = useQuery({ queryKey: ['music', 'playlists'], queryFn: musicApi.playlists })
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
      <Button onClick={create} className="mb-4">
        <Plus className="h-4 w-4" /> New playlist
      </Button>
      {!list.data.length && <Empty>No playlists yet. Those you make in a music app show here too.</Empty>}
      <ul className="grid gap-x-6 sm:grid-cols-2 xl:grid-cols-3">
        {list.data.map((p) => (
          <li key={p.id}>
            <button onClick={() => onOpen(p.id)} className="flex w-full items-center gap-3 rounded-lg p-2 text-left hover:bg-slate-900">
              <Artwork src={p.songCount ? coverUrl(p.coverArt, 256) : undefined} lazy className="h-14 w-14 shrink-0 rounded" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm font-medium">{p.name}</span>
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
  const dialogs = useDialogs()
  const qc = useQueryClient()
  const run = useRun()
  if (q.isLoading) return <Waiting className="py-12" label="Loading the playlist…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const p = q.data
  const songs = p.entry ?? []
  const change = (f: () => Promise<unknown>) =>
    run(async () => {
      await f()
      await Promise.all([qc.invalidateQueries({ queryKey: ['music', 'playlist', id] }), qc.invalidateQueries({ queryKey: ['music', 'playlists'] })])
    })
  return (
    <>
      <Top cover={songs.length ? coverUrl(p.coverArt) : undefined} title={p.name} lines={[p.owner !== user.username && `By ${p.owner}`, [count(p.songCount, 'song'), p.songCount > 0 && lasts(p.duration), p.owner === user.username && p.public && 'everyone sees it'].filter(Boolean).join(' · ')]}>
        <PlayBoth id={id} get={() => songs}>
          {!p.readonly && (
            <>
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
      {!songs.length && <Empty>Empty. Add songs with the menu beside each one.</Empty>}
      <SongList songs={songs} id={id} onTakeOut={p.readonly ? undefined : (i) => change(() => musicApi.takeOut(id, i))} />
    </>
  )
}
