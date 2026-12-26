import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Disc3, Download, EllipsisVertical, Heart, Info, ListEnd, ListPlus, ListStart, Play, Plus, Shuffle, User as Person } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { Button, IconButton, Input, Menu, MenuItem, Modal, Spinner, cx, errorText, useToast } from '../../components/ui'
import { enqueue, nowPlaying, play, usePlayer, type Source, type Track } from '../../lib/player'
import { clock } from '../../lib/subtitles'
import { AlbumName, ArtistNames, overRow } from '../../components/playerParts'
import { albumLink, artistLink, coverUrl, idOf, musicApi, songUrl, trackOf, type Album, type Artist, type Params, type Song } from './api'
import SongInfo from './SongInfo'

// Playing from the library, and the rows and tiles its pages are made of.

const report: Source['report'] = (t, what) => void musicApi.scrobble(idOf(t), what === 'played').catch(() => {})
export const source = (id: string, more?: Source['more']): Source => ({ id: `music:${id}`, more, report, actions: (t) => <Star id={idOf(t)} />, save: (tracks) => <SaveList tracks={tracks} />, about: (t) => <AboutSong t={t} /> })

export const playSongs = (id: string, songs: Song[], opts: { at?: number; shuffle?: boolean } = {}) => play(songs.map(trackOf), { ...opts, source: source(id) })
// All of it, in no order: some hundreds at a time, for as long as it plays.
export async function playAnything(genre?: string) {
  const get = async () => (await musicApi.random(genre)).map(trackOf)
  play(await get(), { source: source(`random:${genre ?? ''}:${Date.now()}`, get), shuffle: true })
}
// The songs that match, in no order.
export async function playFound(by: Params) {
  const get = async () => (await musicApi.findSongs({ ...by, sort: 'random' }, 0, 500)).map(trackOf)
  play(await get(), { source: source(`found:${Date.now()}`, get), shuffle: true })
}
const queue = (songs: Song[], where: 'next' | 'last') => enqueue(songs.map(trackOf), where, source('queue'))

export function useRun() {
  const toast = useToast()
  return async (f: () => Promise<unknown>, done?: string) => {
    try {
      await f()
      if (done) toast(done)
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
}

// The things marked as favourites, asked for once for the whole page.
export function useStarred() {
  return useQuery({ queryKey: ['music', 'starred'], queryFn: musicApi.starred, staleTime: 60_000 })
}
export function Star({ id, className }: { id: string; className?: string }) {
  const all = useStarred().data
  const qc = useQueryClient()
  const run = useRun()
  const on = !!all && [...all.songs, ...all.albums, ...all.artists].some((x) => x.id === id)
  const label = on ? 'Take out of favourites' : 'Add to favourites'
  return (
    <button
      aria-label={label}
      title={label}
      aria-pressed={on}
      data-favourite
      className={cx('shrink-0 rounded-full p-2 hover:bg-slate-800', on ? 'text-rose-400' : 'text-slate-500', className)}
      onClick={() =>
        run(async () => {
          await musicApi.star(id, !on)
          await qc.invalidateQueries({ queryKey: ['music', 'starred'] })
        })
      }
    >
      <Heart className={cx('h-4 w-4', on && 'fill-current')} />
    </button>
  )
}

// Play and Shuffle, for whatever songs get gives.
export function PlayBoth({ get, id, children }: { get: () => Promise<Song[]> | Song[]; id: string; children?: ReactNode }) {
  const run = useRun()
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button variant="primary" onClick={() => run(async () => playSongs(id, await get(), { shuffle: false }))}>
        <Play className="h-4 w-4 fill-current" /> Play
      </Button>
      <Button onClick={() => run(async () => playSongs(id, await get(), { shuffle: true }))}>
        <Shuffle className="h-4 w-4" /> Shuffle
      </Button>
      {children}
    </div>
  )
}

const tiles = 'grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-x-4 gap-y-5 sm:grid-cols-[repeat(auto-fill,minmax(10rem,1fr))]'

export function AlbumTile({ a, by = true }: { a: Album; by?: boolean }) {
  const run = useRun()
  return (
    <div className="group relative">
      <Link to={albumLink(a.id)} className="block rounded-lg outline-offset-4">
        <Artwork src={coverUrl(a.coverArt)} lazy className="aspect-square w-full rounded-md" />
        <span className="mt-2 line-clamp-2 text-sm font-medium group-hover:text-sky-300">{a.name}</span>
        <span className="line-clamp-1 text-xs text-slate-400">{[by && a.artist, a.year].filter(Boolean).join(' · ')}</span>
      </Link>
      <div className="pointer-events-none absolute inset-x-0 top-0 aspect-square">
        <button
          aria-label={`Play ${a.name}`}
          onClick={() => run(async () => playSongs(a.id, (await musicApi.album(a.id)).song ?? [], { shuffle: false }))}
          className="keep-dark pointer-events-auto absolute right-2 bottom-2 rounded-full bg-black/70 p-2.5 text-white transition hover:bg-black focus-visible:opacity-100 pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100"
        >
          <Play className="h-5 w-5 fill-current" />
        </button>
      </div>
    </div>
  )
}
export function AlbumGrid({ albums, by }: { albums: Album[]; by?: boolean }) {
  return (
    <ul className={tiles}>
      {albums.map((a) => (
        <li key={a.id}>
          <AlbumTile a={a} by={by} />
        </li>
      ))}
    </ul>
  )
}
export function ArtistGrid({ artists }: { artists: Artist[] }) {
  return (
    <ul className={tiles}>
      {artists.map((a) => (
        <li key={a.id} className="[contain-intrinsic-size:auto_12rem] [content-visibility:auto]">
          <Link to={artistLink(a.id)} className="group block rounded-lg p-1 text-center outline-offset-2">
            <Artwork src={coverUrl(a.coverArt)} lazy className="aspect-square w-full rounded-full [&>img]:object-[50%_25%]" />
            <span className="mt-2 line-clamp-2 text-sm font-medium group-hover:text-sky-300">{a.name}</span>
            <span className="text-xs text-slate-400">
              {a.albumCount} {a.albumCount === 1 ? 'album' : 'albums'}
            </span>
          </Link>
        </li>
      ))}
    </ul>
  )
}

// Songs in rows. A press on one plays from there.
export function SongList({ songs, id, numbers, onTakeOut }: { songs: Song[]; id: string; numbers?: boolean; onTakeOut?: (i: number) => void }) {
  const s = usePlayer()
  const now = nowPlaying(s)?.key
  const [menu, setMenu] = useState<{ i: number; x: number; y: number } | null>(null)
  const [adding, setAdding] = useState<Song[] | null>(null)
  const [about, setAbout] = useState('')
  const discs = numbers && new Set(songs.map((x) => x.discNumber ?? 1)).size > 1
  const m = menu && songs[menu.i]
  const close = () => setMenu(null)
  return (
    <>
      <ul>
        {songs.map((x, i) => {
          const on = now === `music:${x.id}`
          return (
            <li key={`${i} ${x.id}`} className="[contain-intrinsic-size:auto_3.25rem] [content-visibility:auto]">
              {discs && (i === 0 || songs[i - 1].discNumber !== x.discNumber) && <p className="px-2 pt-4 pb-1 text-xs font-medium tracking-wide text-slate-500 uppercase">Disc {x.discNumber ?? 1}</p>}
              <div className={cx('flex items-center rounded-lg', on ? 'bg-sky-600/15' : 'hover:bg-slate-900')} onContextMenu={(e) => (e.preventDefault(), setMenu({ i, x: e.clientX, y: e.clientY }))}>
                <div className="relative flex min-h-13 min-w-0 flex-1 items-center gap-3 px-2">
                  <button onClick={() => playSongs(id, songs, { at: i })} aria-current={on || undefined} aria-label={`Play ${x.title}`} className="absolute inset-0 rounded-lg" />
                  {numbers ? <span className={cx('w-7 shrink-0 text-right text-sm tabular-nums', on ? 'text-sky-300' : 'text-slate-500')}>{x.track || i + 1}</span> : <Artwork src={coverUrl(x.coverArt, 256)} lazy className="h-10 w-10 shrink-0 rounded" />}
                  <span className="min-w-0 flex-1">
                    <span className={cx('block truncate text-sm font-medium', on && 'text-sky-300')}>{x.title}</span>
                    <span className="block truncate text-xs text-slate-400">
                      <ArtistNames t={trackOf(x)} className={overRow} />
                    </span>
                  </span>
                  {!numbers && (
                    <span className="min-w-0 flex-1 truncate text-sm text-slate-400 max-md:hidden">
                      <AlbumName t={trackOf(x)} className={overRow} />
                    </span>
                  )}
                  <span className="shrink-0 text-xs text-slate-500 tabular-nums">{clock(x.duration)}</span>
                </div>
                <Star id={x.id} className="max-sm:hidden" />
                <IconButton
                  label={`More for ${x.title}`}
                  onClick={(e) => {
                    const r = e.currentTarget.getBoundingClientRect()
                    setMenu({ i, x: r.right, y: r.bottom })
                  }}
                >
                  <EllipsisVertical className="h-4 w-4" />
                </IconButton>
              </div>
            </li>
          )
        })}
      </ul>
      {menu && m && (
        <Menu label={m.title} at={menu} onClose={close} className="w-60">
          <MenuItem icon={<ListStart className="h-4 w-4" />} onClick={() => (queue([m], 'next'), close())}>
            Play next
          </MenuItem>
          <MenuItem icon={<ListEnd className="h-4 w-4" />} onClick={() => (queue([m], 'last'), close())}>
            Play last
          </MenuItem>
          <MenuItem icon={<ListPlus className="h-4 w-4" />} onClick={() => (setAdding([m]), close())}>
            Add to a playlist
          </MenuItem>
          <StarItem id={m.id} onDone={close} />
          <Link role="menuitem" tabIndex={-1} to={albumLink(m.albumId)} onClick={close} className="flex w-full items-center gap-3 rounded px-3 py-2.5 text-sm outline-none hover:bg-slate-800 focus-visible:bg-slate-800">
            <Disc3 className="h-4 w-4" /> Go to the album
          </Link>
          <Link role="menuitem" tabIndex={-1} to={artistLink(m.artistId)} onClick={close} className="flex w-full items-center gap-3 rounded px-3 py-2.5 text-sm outline-none hover:bg-slate-800 focus-visible:bg-slate-800">
            <Person className="h-4 w-4" /> Go to the artist
          </Link>
          <MenuItem icon={<Info className="h-4 w-4" />} onClick={() => (setAbout(m.id), close())}>
            All about this file
          </MenuItem>
          <a role="menuitem" tabIndex={-1} href={songUrl(m.id)} download onClick={close} className="flex w-full items-center gap-3 rounded px-3 py-2.5 text-sm outline-none hover:bg-slate-800 focus-visible:bg-slate-800">
            <Download className="h-4 w-4" /> Download
          </a>
          {onTakeOut && (
            <MenuItem danger icon={<ListPlus className="h-4 w-4" />} onClick={() => (onTakeOut(menu.i), close())}>
              Take out of the playlist
            </MenuItem>
          )}
        </Menu>
      )}
      {adding && <AddToPlaylist songs={adding} onClose={() => setAdding(null)} />}
      {about && <SongInfo id={about} onClose={() => setAbout('')} />}
    </>
  )
}

function AboutSong({ t }: { t: Track }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <IconButton label="All about this file" onClick={() => setOpen(true)}>
        <Info className="h-5 w-5" />
      </IconButton>
      {open && <SongInfo id={idOf(t)} onClose={() => setOpen(false)} />}
    </>
  )
}

function StarItem({ id, onDone }: { id: string; onDone: () => void }) {
  const on = !!useStarred().data?.songs.some((x) => x.id === id)
  const qc = useQueryClient()
  const run = useRun()
  return (
    <MenuItem
      icon={<Heart className={cx('h-4 w-4', on && 'fill-current text-rose-400')} />}
      onClick={() => {
        onDone()
        run(async () => {
          await musicApi.star(id, !on)
          await qc.invalidateQueries({ queryKey: ['music', 'starred'] })
        })
      }}
    >
      {on ? 'Take out of favourites' : 'Add to favourites'}
    </MenuItem>
  )
}

// What is in the player, kept as a playlist.
function SaveList({ tracks }: { tracks: Track[] }) {
  const [open, setOpen] = useState<{ id: string }[] | null>(null)
  return (
    <>
      <IconButton label="Save the list as a playlist" onClick={() => setOpen(tracks.map((t) => ({ id: idOf(t) })))}>
        <ListPlus className="h-5 w-5" />
      </IconButton>
      {open && <AddToPlaylist songs={open} onClose={() => setOpen(null)} />}
    </>
  )
}

export function AddToPlaylist({ songs, onClose }: { songs: { id: string }[]; onClose: () => void }) {
  const lists = useQuery({ queryKey: ['music', 'playlists'], queryFn: musicApi.playlists })
  const [name, setName] = useState('')
  const qc = useQueryClient()
  const run = useRun()
  const add = (f: () => Promise<unknown>, to: string) => {
    onClose()
    run(async () => {
      await f()
      qc.invalidateQueries({ queryKey: ['music', 'playlists'] })
      qc.invalidateQueries({ queryKey: ['music', 'playlist'] })
    }, `Added to ${to}`)
  }
  const ids = songs.map((s) => s.id)
  return (
    <Modal title="Add to a playlist" onClose={onClose}>
      {lists.isLoading && <Spinner className="m-3" />}
      <ul className="mb-4">
        {lists.data
          ?.filter((p) => !p.readonly)
          .map((p) => (
            <li key={p.id}>
              <button className="flex min-h-11 w-full items-center gap-3 rounded-lg px-2 text-left text-sm hover:bg-slate-800" onClick={() => add(() => musicApi.addToPlaylist(p.id, ids), p.name)}>
                <span className="min-w-0 flex-1 truncate">{p.name}</span>
                <span className="text-xs text-slate-500">{p.songCount}</span>
              </button>
            </li>
          ))}
      </ul>
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (name.trim()) add(() => musicApi.createPlaylist(name.trim(), ids), name.trim())
        }}
      >
        <Input aria-label="Name of a new playlist" placeholder="New playlist" value={name} onChange={(e) => setName(e.target.value)} />
        <Button type="submit" disabled={!name.trim()}>
          <Plus className="h-4 w-4" /> Create
        </Button>
      </form>
    </Modal>
  )
}

export const Empty = ({ children }: { children: ReactNode }) => <p className="py-12 text-center text-sm text-slate-400">{children}</p>

// The next page loads as its end comes near.
export function End({ list }: { list: { hasNextPage: boolean; isFetchingNextPage: boolean; fetchNextPage: () => unknown } }) {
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

export function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="mb-8" aria-label={title}>
      <h2 className="mb-3 text-sm font-medium tracking-wide text-slate-400 uppercase">{title}</h2>
      {children}
    </section>
  )
}

export type { Track }
