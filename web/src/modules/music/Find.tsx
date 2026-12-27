import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { keepPreviousData, useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { Shuffle, SlidersHorizontal, Sparkles, X } from 'lucide-react'
import { Button, LoadError, Waiting, cx, selectCls } from '../../components/ui'
import { Empty, End, Heading } from '../../components/Listing'
import { ALBUMS, SONGS, form, musicApi, type Params } from './api'
import { AlbumGrid, SongList, playFound, useRun } from './parts'
import SmartDialog from './Smart'
import { ALBUM_SORTS, BPM, BPM_SORTS, PLAYED, QUALITY, SONG_SORTS, type Choice } from './choices'
import { tr } from '../../lib/i18n'

// Albums and songs, in the order one likes and only those that match. What
// is chosen is in the address, so going back finds it again.

const NAMES = ['decade', 'style', 'bpm', 'quality', 'played'] as const

function useFind(sorts: Choice) {
  const [params, setParams] = useSearchParams()
  const p = (k: string) => params.get(k) ?? ''
  const set = (k: string, v: string) =>
    setParams(
      (old) => {
        const next = new URLSearchParams(old)
        if (v) next.set(k, v)
        else next.delete(k)
        return next
      },
      { replace: true },
    )
  const clear = () =>
    setParams(
      (old) => {
        const next = new URLSearchParams(old)
        NAMES.forEach((k) => next.delete(k))
        return next
      },
      { replace: true },
    )
  const decade = Number(p('decade')) || 0
  const [bpmFrom, bpmTo] = p('bpm').split('-')
  const sort = p('sort') || sorts[0][0]
  const by: Params = { genre: p('style'), from: decade || undefined, to: decade ? decade + 9 : undefined, bpmFrom, bpmTo, quality: p('quality'), played: p('played') }
  return { p, set, clear, sort, by, on: NAMES.filter((k) => p(k)).length }
}

function Pick({ label, any, all, value, onPick }: { label: string; any: string; all: Choice; value: string; onPick: (v: string) => void }) {
  return (
    <select aria-label={label} className={cx(selectCls, 'max-w-full', value && 'border-accent text-accent')} value={value} onChange={(e) => onPick(e.target.value)}>
      <option value="">{any}</option>
      {all.map(([v, l]) => (
        <option key={v} value={v}>
          {l}
        </option>
      ))}
    </select>
  )
}

function Bar({ f, sorts, genre, songs }: { f: ReturnType<typeof useFind>; sorts: Choice; genre?: string; songs?: (id: string) => void }) {
  const [open, setOpen] = useState(f.on > 0)
  const [keeping, setKeeping] = useState(false)
  const by = useQuery({ queryKey: ['music', 'by'], queryFn: musicApi.findBy, staleTime: 60_000 }).data
  const genres = useQuery({ queryKey: ['music', 'genres'], queryFn: musicApi.genres, enabled: open && !genre }).data
  const run = useRun()
  const narrowed = f.on > 0 || !!genre
  return (
    <div className="mb-4 space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        {genre && <Heading back="/music?view=genres">{genre}</Heading>}
        <select aria-label={tr('Sort by')} className={selectCls} value={f.sort} onChange={(e) => f.set('sort', e.target.value === sorts[0][0] ? '' : e.target.value)}>
          {[...sorts, ...(songs && by?.bpm ? BPM_SORTS : [])].map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        <Button aria-expanded={open} onClick={() => setOpen(!open)}>
          <SlidersHorizontal className="h-4 w-4" /> {tr('Filter')}{f.on > 0 && ` (${f.on})`}
        </Button>
        {narrowed && (
          <Button onClick={() => run(() => playFound({ ...f.by, genre: genre ?? f.by.genre }))} title={tr('Play the songs that match, in no order')}>
            <Shuffle className="h-4 w-4" /> {tr('Shuffle these')}
          </Button>
        )}
        {songs && f.on > 0 && (
          <Button onClick={() => setKeeping(true)} title={tr('A playlist with the songs that match, now and later')}>
            <Sparkles className="h-4 w-4" /> {tr('Keep as a smart playlist')}
          </Button>
        )}
        {keeping && <SmartDialog rules={form({ ...f.by, sort: f.sort }).toString()} onClose={() => setKeeping(false)} onDone={songs} />}
      </div>
      {open && (
        <div role="group" aria-label={tr('Filter')} className="flex flex-wrap items-center gap-2">
          {!!by?.decades.length && <Pick label={tr('Decade')} any={tr('Any year')} all={by.decades.map((d) => [String(d), `${d}s`] as const)} value={f.p('decade')} onPick={(v) => f.set('decade', v)} />}
          {!genre && !!genres?.length && <Pick label={tr('Genre')} any={tr('Any genre')} all={genres.map((g) => [g.value, g.value] as const)} value={f.p('style')} onPick={(v) => f.set('style', v)} />}
          {by?.bpm && <Pick label={tr('BPM')} any={tr('Any speed')} all={BPM} value={f.p('bpm')} onPick={(v) => f.set('bpm', v)} />}
          {by && (by.lossless || by.lossy) && <Pick label={tr('Quality')} any={tr('Any quality')} all={QUALITY.filter(([v]) => (v === 'lossless' || v === 'hires' ? by.lossless : by.lossy))} value={f.p('quality')} onPick={(v) => f.set('quality', v)} />}
          <Pick label={tr('Played')} any={tr('Played or not')} all={PLAYED} value={f.p('played')} onPick={(v) => f.set('played', v)} />
          {f.on > 0 && (
            <Button variant="ghost" onClick={f.clear}>
              <X className="h-4 w-4" /> {tr('Clear')}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}

export function Albums({ genre }: { genre?: string }) {
  const f = useFind(ALBUM_SORTS)
  const by = { ...f.by, genre: genre ?? f.by.genre, sort: f.sort }
  const list = useInfiniteQuery({
    queryKey: ['music', 'albums', by],
    queryFn: ({ pageParam }) => musicApi.findAlbums(by, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last, all) => (last.length < ALBUMS ? undefined : all.length * ALBUMS),
    placeholderData: keepPreviousData,
  })
  const albums = list.data?.pages.flat() ?? []
  return (
    <>
      <Bar f={f} sorts={ALBUM_SORTS} genre={genre} />
      {list.isLoading && <Waiting className="py-12" label={tr('Loading albums…')} />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !albums.length && <Empty>{f.on ? tr('No album matches.') : f.sort === 'recent' || f.sort === 'frequent' ? tr('Nothing played yet.') : tr('No albums here.')}</Empty>}
      <AlbumGrid albums={albums} />
      <End list={list} />
    </>
  )
}

export function Songs() {
  const [, setParams] = useSearchParams()
  const f = useFind(SONG_SORTS)
  const by = { ...f.by, sort: f.sort }
  const list = useInfiniteQuery({
    queryKey: ['music', 'songs', by],
    queryFn: ({ pageParam }) => musicApi.findSongs(by, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last, all) => (last.length < SONGS ? undefined : all.length * SONGS),
    placeholderData: keepPreviousData,
  })
  const songs = list.data?.pages.flat() ?? []
  return (
    <>
      <Bar f={f} sorts={SONG_SORTS} songs={(id) => setParams({ playlist: id })} />
      {list.isLoading && <Waiting className="py-12" label={tr('Loading songs…')} />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !songs.length && <Empty>{f.on ? tr('No song matches.') : tr('No songs here.')}</Empty>}
      <SongList songs={songs} id={`songs:${JSON.stringify(by)}`} />
      <End list={list} />
    </>
  )
}
