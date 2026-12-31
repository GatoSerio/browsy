import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, LoadError, Waiting } from '../../components/ui'
import { ALBUMS, SONGS, musicApi, type Lack, type TwoWays } from './api'
import { AlbumGrid, Section, SongList, useRun } from './parts'
import { Empty, End, Heading, Task, Tasks } from '../../components/Listing'
import Batch from './Batch'
import Copies from './Copies'
import Inside from './Inside'
import { useEdits } from './Edit'
import { useWork, type Work } from '../../components/work'
import { locale, tr, trServer, trc, trn } from '../../lib/i18n'

// What the library lacks, to put right.

const LACKS: { id: Lack; label: string; songs?: boolean; help: string }[] = [
  { id: 'cover', label: tr('Without a cover'), help: tr('For one album: open it, then Edit and Find online.') },
  { id: 'year', label: tr('Without a year'), help: tr('For one album: open it, then Edit and Find online.') },
  { id: 'genre', label: tr('Without a genre'), help: tr('For one album: open it, then Edit and Find online.') },
  { id: 'names', label: tr('Without artist or album'), songs: true, help: tr('In the song’s menu, Edit details. To change several at once, Select them first.') },
  { id: 'whole', label: tr('Split albums'), help: tr('Songs of one folder and album that show apart, because their album artist differs. In the song’s menu choose Select, or edit each piece, and write the same album artist.') },
  { id: 'lyrics', label: tr('Without lyrics'), songs: true, help: tr('For one song: in its menu, Lyrics.') },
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
  const admin = useEdits()?.admin
  const names = useWork('music', 'names')
  // Comparing them all takes longer than the rest, which doesn't wait for it.
  const copies = useQuery({ queryKey: ['music', 'copies'], queryFn: musicApi.copies, enabled: !!admin }).data
  const twice = copies && copies.same + copies.albums
  if (q.isLoading) return <Waiting className="py-12" label={tr('Looking through the library…')} />
  if (q.isError || !q.data) return <LoadError query={q} />
  const h = q.data
  return (
    <>
      <Heading back="/music">{tr('Tidy up')}</Heading>
      <div className="h-4" />
      <Tasks>
        {LACKS.map((l) => {
          const n = h.lacks[l.id]
          return (
            <Task key={l.id} to={`/music?view=tidy&lacks=${l.id}`} label={l.label} done={!n}>
              {n ? tr('{n} of {songs} songs', { n: n.toLocaleString(locale), songs: h.songs.toLocaleString(locale) }) : trc('songs', 'None')}
            </Task>
          )
        })}
      </Tasks>
      {admin && (
        <Tasks>
          <Task label={tr('Save inside the files')} to="/music?view=tidy&lacks=inside" done={!h.inside}>
            {h.inside ? trn(h.inside, '{n} song has corrections that only Browsy knows', '{n} songs have corrections that only Browsy knows') : tr('The files say all that Browsy does')}
          </Task>
          <Task label={tr('Songs you have twice')} to="/music?view=tidy&lacks=copies" done={twice === 0}>
            {twice ? trn(twice, '{n} song is here more than once', '{n} songs are here more than once') : twice === 0 ? tr('No song is here twice.') : tr('An MP3 beside a FLAC, or on two albums')}
          </Task>
        </Tasks>
      )}
      <Section title={tr('Written in two ways')}>
        {!h.ways.length ? (
          <p className="text-read text-faint">{tr('No artist or genre looks like another.')}</p>
        ) : (
          <>
            <p className="mb-3 text-read text-faint">{tr('Press the way it should be. The others are written like it, in every song you can change.')}</p>
            <ul className="divide-y divide-lift">
              {h.ways.map((w) => (
                <Ways key={w.kind + w.names} w={w} work={names} />
              ))}
            </ul>
          </>
        )}
      </Section>
    </>
  )
}

function Ways({ w, work }: { w: TwoWays; work: Work }) {
  const [busy, setBusy] = useState('')
  const qc = useQueryClient()
  const run = useRun()
  const key = w.kind + w.names
  const waits = work.waits.has(key)
  const go = async (what: string, f: () => Promise<unknown>, done?: string) => {
    setBusy(what)
    await run(f, done)
    setBusy('')
  }
  const write = (to: string) =>
    go(to, async () => {
      await musicApi.oneName(w.kind, w.names, w.ways.map((y) => y.name).filter((n) => n !== to), to)
      work.added([])
    })
  const apart = () =>
    go(
      ' ',
      async () => {
        await musicApi.apart(w.kind, w.names)
        await qc.invalidateQueries({ queryKey: ['music'] })
      },
      tr('Not shown again'),
    )
  return (
    <li className="flex flex-wrap items-center gap-2 py-3" aria-label={w.ways[0].name}>
      <span className="w-14 text-side text-faint">{w.kind === 'artist' ? tr('Artist') : tr('Genre')}</span>
      {w.ways.map((x) => (
        <Button key={x.name} busy={busy === x.name} disabled={!!busy || waits} className="max-w-full whitespace-pre-wrap" onClick={() => write(x.name)}>
          <span className="min-w-0 break-words">{x.name}</span> <span className="text-side font-normal text-faint">{x.songs.toLocaleString(locale)}</span>
        </Button>
      ))}
      <Button variant="ghost" className="text-faint" busy={busy === ' '} disabled={!!busy || waits} onClick={apart}>
        {tr('Not the same')}
      </Button>
      {waits ? <Waiting label={tr('Writing it one way…')} /> : work.failed[key] && <p className="w-full text-side text-bad">{trServer(work.failed[key])}</p>}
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
      <p className="mt-1 mb-4 max-w-2xl text-read text-faint">{help}</p>
      <Batch lack={id} some={all.songs.length + all.albums.length > 0}>
        {list.isLoading && <Waiting className="py-12" label={tr('Loading…')} />}
        {list.isError && !list.data && <LoadError query={list} />}
        {list.data && !all.songs.length && !all.albums.length && <Empty>{tr('None left.')}</Empty>}
        {songs ? <SongList songs={all.songs} id={`lacks:${id}`} /> : <AlbumGrid albums={all.albums} />}
        <End list={list} />
      </Batch>
    </>
  )
}
