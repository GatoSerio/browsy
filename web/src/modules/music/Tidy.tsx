import { useState, type ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check } from 'lucide-react'
import { Button, LoadError, Waiting, cx } from '../../components/ui'
import { ALBUMS, SONGS, musicApi, type Lack, type TwoWays } from './api'
import { AlbumGrid, Empty, End, Section, SongList, useRun } from './parts'
import { Heading } from './Top'
import Copies from './Copies'
import Inside from './Inside'
import { useEdits } from './Edit'

// What the library lacks, to put right.

const LACKS: { id: Lack; label: string; songs?: boolean; help: string }[] = [
  { id: 'cover', label: 'Without a cover', help: 'Open an album, then Edit and Find online.' },
  { id: 'year', label: 'Without a year', help: 'Open an album, then Edit and Find online.' },
  { id: 'genre', label: 'Without a genre', help: 'Open an album, then Edit and Find online.' },
  { id: 'names', label: 'Without artist or album', songs: true, help: 'In the song’s menu, Edit details. To change several at once, Select them first.' },
  { id: 'whole', label: 'Albums in pieces', help: 'Songs of one folder and album that show apart, because their album artist differs. In the song’s menu choose Select, or edit each piece, and write the same album artist.' },
  { id: 'lyrics', label: 'Without lyrics', songs: true, help: 'In the song’s menu, Lyrics.' },
]

export default function Tidy() {
  const [params] = useSearchParams()
  if (params.get('lacks') === 'inside') return <Inside />
  if (params.get('lacks') === 'copies') return <Copies />
  const lack = LACKS.find((l) => l.id === params.get('lacks'))
  return lack ? <Lacking key={lack.id} {...lack} /> : <Overview />
}

function Overview() {
  const q = useQuery({ queryKey: ['music', 'health'], queryFn: musicApi.health })
  const [, setParams] = useSearchParams()
  const admin = useEdits()?.admin
  if (q.isLoading) return <Waiting className="py-12" label="Looking through the library…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const h = q.data
  return (
    <>
      <ul className="mb-8 grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {LACKS.map((l) => {
          const n = h.lacks[l.id]
          return (
            <li key={l.id}>
              <button disabled={!n} onClick={() => setParams({ view: 'tidy', lacks: l.id })} className={cx('flex min-h-16 w-full items-center gap-3 rounded-lg border border-slate-800 px-4 py-3 text-left', n ? 'hover:bg-slate-900' : 'text-slate-400')}>
                <span className="min-w-0 flex-1">
                  <span className="block text-sm font-medium">{l.label}</span>
                  <span className="text-xs text-slate-400">{n ? `${n.toLocaleString()} of ${h.songs.toLocaleString()} songs` : 'None'}</span>
                </span>
                {!n && <Check className="h-5 w-5 text-emerald-400" />}
              </button>
            </li>
          )
        })}
      </ul>
      {admin && (
        <ul className="mb-8 grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          <Task label="Save inside the files" onGo={() => setParams({ view: 'tidy', lacks: 'inside' })} done={!h.inside}>
            {h.inside ? `${h.inside.toLocaleString()} ${h.inside === 1 ? 'song has' : 'songs have'} corrections that only Browsy knows` : 'The files say all that Browsy does'}
          </Task>
          <Task label="Songs you have twice" onGo={() => setParams({ view: 'tidy', lacks: 'copies' })}>
            An MP3 beside a FLAC, or on two albums
          </Task>
        </ul>
      )}
      <Section title="Written in two ways">
        {!h.ways.length ? (
          <p className="text-sm text-slate-400">No artist or genre looks like another.</p>
        ) : (
          <>
            <p className="mb-3 text-sm text-slate-400">Press the way it should be. The others are written like it, in every song you can change.</p>
            <ul className="divide-y divide-slate-800">
              {h.ways.map((w) => (
                <Ways key={w.kind + w.names} w={w} />
              ))}
            </ul>
          </>
        )}
      </Section>
    </>
  )
}

function Task({ label, done, onGo, children }: { label: string; done?: boolean; onGo: () => void; children: ReactNode }) {
  return (
    <li>
      <button disabled={done} onClick={onGo} className={cx('flex min-h-16 w-full items-center gap-3 rounded-lg border border-slate-800 px-4 py-3 text-left', done ? 'text-slate-400' : 'hover:bg-slate-900')}>
        <span className="min-w-0 flex-1">
          <span className="block text-sm font-medium">{label}</span>
          <span className="text-xs text-slate-400">{children}</span>
        </span>
        {done && <Check className="h-5 w-5 text-emerald-400" />}
      </button>
    </li>
  )
}

function Ways({ w }: { w: TwoWays }) {
  const [busy, setBusy] = useState('')
  const qc = useQueryClient()
  const run = useRun()
  const go = async (what: string, f: () => Promise<unknown>, done: string) => {
    setBusy(what)
    await run(async () => {
      await f()
      await qc.invalidateQueries({ queryKey: ['music'] })
    }, done)
    setBusy('')
  }
  return (
    <li className="flex flex-wrap items-center gap-2 py-3" aria-label={w.ways[0].name}>
      <span className="w-14 text-xs text-slate-500">{w.kind === 'artist' ? 'Artist' : 'Genre'}</span>
      {w.ways.map((x) => (
        <Button key={x.name} busy={busy === x.name} disabled={!!busy} className="max-w-full whitespace-pre-wrap" onClick={() => go(x.name, () => musicApi.oneName(w.kind, w.ways.map((y) => y.name).filter((n) => n !== x.name), x.name), `Now ${x.name}`)}>
          <span className="min-w-0 break-words">{x.name}</span> <span className="text-xs font-normal text-slate-400">{x.songs.toLocaleString()}</span>
        </Button>
      ))}
      <Button variant="ghost" className="text-slate-400" busy={busy === ' '} disabled={!!busy} onClick={() => go(' ', () => musicApi.apart(w.kind, w.names), 'Not shown again')}>
        Not the same
      </Button>
    </li>
  )
}

function Lacking({ id, label, songs, help }: (typeof LACKS)[number]) {
  const size = songs ? SONGS : ALBUMS
  const by = { lacks: id, sort: songs ? 'artist' : 'alphabeticalByArtist' }
  const list = useInfiniteQuery({
    queryKey: ['music', 'lacks', id],
    queryFn: async ({ pageParam }) => ({ songs: songs ? await musicApi.findSongs(by, pageParam) : [], albums: songs ? [] : await musicApi.findAlbums(by, pageParam) }),
    initialPageParam: 0,
    getNextPageParam: (last, all) => ((songs ? last.songs : last.albums).length < size ? undefined : all.length * size),
  })
  const all = { songs: list.data?.pages.flatMap((p) => p.songs) ?? [], albums: list.data?.pages.flatMap((p) => p.albums) ?? [] }
  return (
    <>
      <Heading back="/music?view=tidy">{label}</Heading>
      <p className="mt-1 mb-4 max-w-2xl text-sm text-slate-400">{help}</p>
      {list.isLoading && <Waiting className="py-12" label="Loading…" />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !all.songs.length && !all.albums.length && <Empty>None left.</Empty>}
      {songs ? <SongList songs={all.songs} id={`lacks:${id}`} /> : <AlbumGrid albums={all.albums} />}
      <End list={list} />
    </>
  )
}
