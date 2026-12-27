import { useRef, useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Disc3, Download, EllipsisVertical, Heart, Info, ListChecks, ListEnd, ListPlus, ListStart, ListX, MicVocal, Pencil, Play, Plus, Radio, Shuffle, User as Person } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { Button, IconButton, Input, Menu, MenuItem, Modal, Spinner, Tick, cx, errorText, useToast } from '../../components/ui'
import { enqueue, nowPlaying, play, usePlayer, type Source, type Track } from '../../lib/player'
import { clock } from '../../lib/subtitles'
import { AlbumName, ArtistNames, overRow } from '../../components/playerParts'
import { albumLink, artistLink, coverUrl, idOf, musicApi, songUrl, trackOf, type Album, type Artist, type Params, type Song } from './api'
import SongInfo from './SongInfo'
import EditDialog, { WordsDialog, useEdits } from './Edit'
import { Chosen } from '../../components/Dock'
import { useSlidingList } from '../../lib/slide'
import { tr, trc, trn } from '../../lib/i18n'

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
// Radio: songs that go with a song, an album or an artist, for as long as
// one listens. A song that plays already goes on.
export async function playRadio(id: string) {
  const had: string[] = []
  const get = async () => {
    const songs = await musicApi.radio(id, had)
    had.push(...songs.map((x) => x.id))
    return songs.map(trackOf)
  }
  play(await get(), { at: 0, source: source(`radio:${id}:${Date.now()}`, get), shuffle: false })
}
export function RadioButton({ id }: { id: string }) {
  const run = useRun()
  return (
    <IconButton label={tr('Radio: play songs like these')} onClick={() => run(() => playRadio(id))}>
      <Radio className="h-5 w-5" />
    </IconButton>
  )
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
  return (
    <button
      aria-label={tr('Favourite')}
      title={on ? tr('Take out of favourites') : tr('Add to favourites')}
      aria-pressed={on}
      data-favourite
      className={cx('shrink-0 rounded-full p-2 hover:bg-lift', on ? 'text-rose-400' : 'text-faint', className)}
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
        <Play className="h-4 w-4 fill-current" /> {tr('Play')}
      </Button>
      <Button onClick={() => run(async () => playSongs(id, await get(), { shuffle: true }))}>
        <Shuffle className="h-4 w-4" /> {tr('Shuffle')}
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
      <Link to={albumLink(a.id)} className="block rounded-control outline-offset-4">
        <Artwork src={coverUrl(a.coverArt)} fly={`album:${a.id}`} lazy className="aspect-square w-full rounded-mark" />
        <span className="mt-2 line-clamp-2 text-read font-medium group-hover:text-accent">{a.name}</span>
        <span className="line-clamp-1 text-side text-faint">{[by && a.artist, a.year].filter(Boolean).join(' · ')}</span>
      </Link>
      <div className="pointer-events-none absolute inset-x-0 top-0 aspect-square">
        <button
          aria-label={tr('Play {name}', { name: a.name })}
          onClick={() => run(async () => playSongs(a.id, (await musicApi.album(a.id)).song ?? [], { shuffle: false }))}
          className="keep-dark pointer-events-auto absolute right-2 bottom-2 rounded-full bg-black/70 p-2.5 text-white press transition hover:bg-black focus-visible:opacity-100 pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100"
        >
          <Play className="h-5 w-5 fill-current" />
        </button>
      </div>
    </div>
  )
}
export function AlbumGrid({ albums, by }: { albums: Album[]; by?: boolean }) {
  const box = useRef<HTMLUListElement>(null)
  useSlidingList(box, 'albums', albums.map((a) => a.id))
  return (
    <ul ref={box} className={tiles}>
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
          <Link to={artistLink(a.id)} className="group block rounded-control p-1 text-center outline-offset-2">
            <Artwork src={coverUrl(a.coverArt)} fly={`artist:${a.id}`} lazy className="aspect-square w-full rounded-full [&>img]:object-[50%_25%]" />
            <span className="mt-2 line-clamp-2 text-read font-medium group-hover:text-accent">{a.name}</span>
            <span className="text-side text-faint">
              {a.albumCount} {trn(a.albumCount, 'album', 'albums')}
            </span>
          </Link>
        </li>
      ))}
    </ul>
  )
}

// Songs in rows. A press on one plays from there.
export function SongList({ songs, id, numbers, onTakeOut, onEdited }: { songs: Song[]; id: string; numbers?: boolean; onTakeOut?: (i: number) => void; onEdited?: (albums: string[]) => void }) {
  const s = usePlayer()
  const now = nowPlaying(s)?.key
  const [menu, setMenu] = useState<{ i: number; x: number; y: number } | null>(null)
  const [adding, setAdding] = useState<Song[] | null>(null)
  const [about, setAbout] = useState('')
  const [words, setWords] = useState('')
  const [editing, setEditing] = useState<string[] | null>(null)
  const [picked, setPicked] = useState<Set<string> | null>(null) // while choosing several
  const last = useRef(-1)
  const rows = useRef<HTMLUListElement>(null)
  useSlidingList(rows, id, songs.map((x) => x.id))
  const run = useRun()
  const edits = !!useEdits()?.edits
  const chosen = picked ? songs.filter((x) => picked.has(x.id)) : []
  // With Shift, all from the last one pressed.
  const pick = (i: number, range: boolean) => {
    const next = new Set(picked)
    const on = !next.has(songs[i].id)
    const from = range && last.current >= 0 ? last.current : i
    for (let k = Math.min(from, i); k <= Math.max(from, i); k++) next[on ? 'add' : 'delete'](songs[k].id)
    last.current = i
    setPicked(next)
  }
  const discs = numbers && new Set(songs.map((x) => x.discNumber ?? 1)).size > 1
  const m = menu && songs[menu.i]
  const close = () => setMenu(null)
  return (
    <>
      {picked && (
        <Chosen count={chosen.length} onClear={() => setPicked(null)}>
          <Button variant="ghost" onClick={() => setPicked(new Set(chosen.length === songs.length ? [] : songs.map((x) => x.id)))}>
            {chosen.length === songs.length ? trc('songs', 'None') : trc('songs', 'All')}
          </Button>
          <IconButton label={tr('Play them')} disabled={!chosen.length} onClick={() => playSongs(id, chosen)}>
            <Play className="h-5 w-5" />
          </IconButton>
          <IconButton label={tr('Add them to a playlist')} disabled={!chosen.length} onClick={() => setAdding(chosen)}>
            <ListPlus className="h-5 w-5" />
          </IconButton>
          {edits && (
            <IconButton label={tr('Edit them')} disabled={!chosen.length} onClick={() => setEditing(chosen.map((x) => x.id))}>
              <Pencil className="h-5 w-5" />
            </IconButton>
          )}
        </Chosen>
      )}
      <ul ref={rows}>
        {songs.map((x, i) => {
          const mark = picked?.has(x.id)
          const on = now === `music:${x.id}`
          return (
            <li key={`${i} ${x.id}`} className="[contain-intrinsic-size:auto_3.25rem] [content-visibility:auto]">
              {discs && (i === 0 || songs[i - 1].discNumber !== x.discNumber) && <p className="px-2 pt-4 pb-1 text-side font-medium text-faint">{tr('Disc {discNumber}', { discNumber: x.discNumber ?? 1 })}</p>}
              <div className={cx('flex items-center rounded-control', mark ? 'bg-wash' : on ? 'bg-wash' : 'hover:bg-raised')} onContextMenu={(e) => (e.preventDefault(), setMenu({ i, x: e.clientX, y: e.clientY }))}>
                <div className="relative flex min-h-13 min-w-0 flex-1 items-center gap-3 px-2">
                  {picked ? (
                    <>
                      <button role="checkbox" aria-checked={mark} onClick={(e) => pick(i, e.shiftKey)} aria-label={tr('Choose {title}', { title: x.title })} className="absolute inset-0 z-10 rounded-control select-none" />
                      <Tick on={!!mark} />
                    </>
                  ) : (
                    <button onClick={() => playSongs(id, songs, { at: i })} aria-current={on || undefined} aria-label={tr('Play {title}', { title: x.title })} className="absolute inset-0 rounded-control" />
                  )}
                  {numbers ? <span className={cx('w-7 shrink-0 text-right text-read tabular-nums', on ? 'text-accent' : 'text-faint')}>{x.track || i + 1}</span> : <Artwork src={coverUrl(x.coverArt, 256)} lazy className="h-10 w-10 shrink-0 rounded-mark" />}
                  <span className="min-w-0 flex-1">
                    <span className={cx('block truncate text-read font-medium', on && 'text-accent')}>{x.title}</span>
                    <span className="-my-1 block truncate py-1 text-side text-faint">
                      <ArtistNames t={trackOf(x)} className={overRow} />
                    </span>
                  </span>
                  {!numbers && (
                    <span className="min-w-0 flex-1 truncate py-1 text-read text-faint max-md:hidden">
                      <AlbumName t={trackOf(x)} className={overRow} />
                    </span>
                  )}
                  <span className="shrink-0 text-side text-faint tabular-nums">{clock(x.duration)}</span>
                </div>
                <Star id={x.id} className="max-sm:hidden" />
                <IconButton
                  label={tr('More for {title}', { title: x.title })}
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
            {tr('Play next')}
          </MenuItem>
          <MenuItem icon={<ListEnd className="h-4 w-4" />} onClick={() => (queue([m], 'last'), close())}>
            {tr('Play last')}
          </MenuItem>
          <MenuItem icon={<Radio className="h-4 w-4" />} onClick={() => (run(() => playRadio(m.id)), close())}>
            {tr('Start a radio')}
          </MenuItem>
          <MenuItem icon={<ListPlus className="h-4 w-4" />} onClick={() => (setAdding([m]), close())}>
            {tr('Add to a playlist')}
          </MenuItem>
          <StarItem id={m.id} onDone={close} />
          <Link role="menuitem" tabIndex={-1} to={albumLink(m.albumId)} onClick={close} className="flex w-full items-center gap-3 rounded-mark px-3 py-2.5 text-read outline-none hover:bg-lift focus-visible:bg-lift">
            <Disc3 className="h-4 w-4" /> {tr('Go to the album')}
          </Link>
          <Link role="menuitem" tabIndex={-1} to={artistLink(m.artistId)} onClick={close} className="flex w-full items-center gap-3 rounded-mark px-3 py-2.5 text-read outline-none hover:bg-lift focus-visible:bg-lift">
            <Person className="h-4 w-4" /> {tr('Go to the artist')}
          </Link>
          <MenuItem icon={<Info className="h-4 w-4" />} onClick={() => (setAbout(m.id), close())}>
            {tr('All about this file')}
          </MenuItem>
          {edits && (
            <>
              <MenuItem icon={<Pencil className="h-4 w-4" />} onClick={() => (setEditing([m.id]), close())}>
                {tr('Edit details')}
              </MenuItem>
              <MenuItem icon={<MicVocal className="h-4 w-4" />} onClick={() => (setWords(m.id), close())}>
                {tr('Lyrics')}
              </MenuItem>
            </>
          )}
          <MenuItem icon={<ListChecks className="h-4 w-4" />} onClick={() => (setPicked(new Set([m.id])), (last.current = menu.i), close())}>
            {tr('Select')}
          </MenuItem>
          <a role="menuitem" tabIndex={-1} href={songUrl(m.id)} download onClick={close} className="flex w-full items-center gap-3 rounded-mark px-3 py-2.5 text-read outline-none hover:bg-lift focus-visible:bg-lift">
            <Download className="h-4 w-4" /> {tr('Download')}
          </a>
          {onTakeOut && (
            <MenuItem danger icon={<ListX className="h-4 w-4" />} onClick={() => (onTakeOut(menu.i), close())}>
              {tr('Take out of the playlist')}
            </MenuItem>
          )}
        </Menu>
      )}
      {adding && <AddToPlaylist songs={adding} onClose={() => setAdding(null)} />}
      {about && <SongInfo id={about} onClose={() => setAbout('')} />}
      {words && <WordsDialog id={words} onClose={() => setWords('')} />}
      {editing && (
        <EditDialog
          songs={editing}
          onClose={() => setEditing(null)}
          onDone={(albums) => {
            setPicked(null)
            onEdited?.(albums)
          }}
        />
      )}
    </>
  )
}

function AboutSong({ t }: { t: Track }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <RadioButton id={idOf(t)} />
      <IconButton label={tr('All about this file')} onClick={() => setOpen(true)}>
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
      {on ? tr('Take out of favourites') : tr('Add to favourites')}
    </MenuItem>
  )
}

// What is in the player, kept as a playlist.
function SaveList({ tracks }: { tracks: Track[] }) {
  const [open, setOpen] = useState<{ id: string }[] | null>(null)
  return (
    <>
      <IconButton label={tr('Save the list as a playlist')} onClick={() => setOpen(tracks.map((t) => ({ id: idOf(t) })))}>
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
    }, tr('Added to {to}', { to }))
  }
  const ids = songs.map((s) => s.id)
  return (
    <Modal title={tr('Add to a playlist')} onClose={onClose}>
      {lists.isLoading && <Spinner className="m-3" />}
      <ul className="mb-4">
        {lists.data
          ?.filter((p) => !p.readonly)
          .map((p) => (
            <li key={p.id}>
              <button className="flex min-h-11 w-full items-center gap-3 rounded-control px-2 text-left text-read hover:bg-lift" onClick={() => add(() => musicApi.addToPlaylist(p.id, ids), p.name)}>
                <span className="min-w-0 flex-1 truncate">{p.name}</span>
                <span className="text-side text-faint">{p.songCount}</span>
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
        <Input aria-label={tr('Name of a new playlist')} placeholder={tr('New playlist')} value={name} onChange={(e) => setName(e.target.value)} />
        <Button type="submit" disabled={!name.trim()}>
          <Plus className="h-4 w-4" /> {tr('Create')}
        </Button>
      </form>
    </Modal>
  )
}

export function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="mb-8" aria-label={title}>
      <h2 className="mb-3 text-base font-semibold text-ink">{title}</h2>
      {children}
    </section>
  )
}

export type { Track }
