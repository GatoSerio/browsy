import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, ListMusic, MicVocal, X } from 'lucide-react'
import { openLayer, lockScroll } from '../lib/layers'
import { dequeue, jump, nowPlaying, seek, usePlayer, usePlayerTime } from '../lib/player'
import { clock } from '../lib/subtitles'
import Artwork from './Artwork'
import { Lyrics } from './MediaPlayers'
import { SleepMenu, useSleepLeft } from './MediaExtras'
import { Bars, SoundButtons } from './SoundControls'
import { PlayButtons, SeekBar, VolumeControl } from './PlayerControls'
import { IconButton, Spinner, cx } from './ui'

// The song that plays, over the page: its picture, what comes next, and its
// words.
export default function NowPlaying({ onClose }: { onClose: () => void }) {
  const s = usePlayer()
  const t = nowPlaying(s)
  const { time } = usePlayerTime()
  const [tab, setTab] = useState<'queue' | 'lyrics' | null>(null) // on a phone, none
  const wide = useRef(window.matchMedia('(min-width: 64rem)').matches).current
  const left = useSleepLeft()
  const [bars, setBars] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const close = useRef(onClose)
  close.current = onClose
  useEffect(() => {
    const layer = openLayer()
    const unlock = lockScroll()
    box.current?.focus()
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && layer.isTop() && close.current()
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      unlock()
      layer.close()
    }
  }, [])
  const words = useQuery({ queryKey: ['player', 'lyrics', t?.key], queryFn: () => t!.lyrics!(), enabled: !!t?.lyrics, staleTime: 5 * 60_000 })
  if (!t) return null
  const shown = tab ?? (wide ? 'queue' : null)
  const lines = words.data ?? []
  const synced = lines.some((l) => l.time > 0) ? lines : undefined
  const pick = (v: 'queue' | 'lyrics', Icon: typeof ListMusic, label: string) => (
    <button aria-pressed={shown === v} onClick={() => setTab(shown === v && !wide ? null : v)} className={cx('flex min-h-10 items-center gap-2 rounded-lg px-3 text-sm', shown === v ? 'bg-slate-800 text-slate-50' : 'text-slate-400 hover:text-slate-200')}>
      <Icon className="h-4 w-4" /> {label}
    </button>
  )
  return (
    <div ref={box} role="dialog" aria-modal="true" aria-label="What plays" tabIndex={-1} className="fixed inset-0 z-50 flex flex-col bg-slate-950 pt-[env(safe-area-inset-top)] pb-[max(0.75rem,env(safe-area-inset-bottom))] outline-none">
      <header className="flex items-center gap-1 px-2 py-1">
        <IconButton label="Close" onClick={onClose}>
          <ChevronDown className="h-6 w-6" />
        </IconButton>
        <span className="flex-1" />
        {pick('queue', ListMusic, 'Next up')}
        {t.lyrics && pick('lyrics', MicVocal, 'Lyrics')}
      </header>
      <div className="mx-auto flex min-h-0 w-full max-w-7xl flex-1 flex-col gap-4 px-4 lg:flex-row lg:items-stretch lg:gap-12 lg:px-10">
        <div className={cx('flex flex-col items-center gap-4 lg:min-h-0 lg:flex-1 lg:justify-center', !shown && 'min-h-0 flex-1 justify-center')}>
          {(!shown || wide) && <Artwork src={t.cover} className="aspect-square w-[min(100%,24rem,45dvh)] rounded-xl shadow-2xl lg:w-[min(100%,32rem,55dvh)]" />}
          {bars && <Bars />}
          <div className="flex w-full max-w-xl items-center gap-2">
            {!!shown && !wide && <Artwork src={t.cover} className="h-14 w-14 shrink-0 rounded" />}
            <div className="min-w-0 flex-1">
              <p className="line-clamp-2 text-xl font-semibold">{t.title}</p>
              {t.artist && <p className="truncate text-slate-300">{t.artist}</p>}
              {t.album && <p className="truncate text-sm text-slate-400">{t.album}</p>}
            </div>
            {s.source.actions?.(t)}
          </div>
        </div>
        {shown && (
          <div className="flex min-h-0 flex-1 flex-col rounded-xl bg-slate-900/70 lg:my-6">
            {shown === 'queue' ? <Queue /> : words.isLoading ? <Spinner className="m-6" /> : lines.length ? <Lyrics synced={synced} plain={synced ? undefined : lines.map((l) => l.text).join('\n')} time={time} onSeek={seek} /> : <p className="p-8 text-center text-sm text-slate-400">No lyrics for this song.</p>}
          </div>
        )}
      </div>
      <div className="mx-auto w-full max-w-xl space-y-2 px-4 pt-3">
        <SeekBar />
        <div className="flex items-center justify-center gap-2 sm:gap-4">
          <PlayButtons again="all of it" />
        </div>
        <div className="flex items-center justify-center gap-2">
          <VolumeControl />
          <SleepMenu chapters={false} trackLabel="the song" left={left} />
          <SoundButtons bars={bars} onBars={setBars} />
        </div>
      </div>
    </div>
  )
}

const ROOM = 200

function Queue() {
  const { tracks, at } = usePlayer()
  const box = useRef<HTMLOListElement>(null)
  // A few of the last ones, and what comes. The whole of a big library
  // would be too much to draw.
  const from = Math.max(0, at - 5)
  useEffect(() => {
    box.current?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest' })
  }, [at])
  return (
    <ol ref={box} className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-1">
      {tracks.slice(from, at + ROOM).map((t, j) => {
        const i = from + j
        return (
          <li key={`${i} ${t.key}`} className={cx('flex items-center rounded-md', i === at ? 'bg-sky-600/20' : 'hover:bg-slate-800')}>
            <button onClick={() => jump(i)} aria-current={i === at || undefined} className={cx('flex min-w-0 flex-1 items-center gap-3 px-2 py-1.5 text-left text-sm', i === at ? 'text-sky-300' : i < at ? 'text-slate-500' : 'text-slate-200')}>
              <Artwork src={t.cover} lazy className="h-9 w-9 shrink-0 rounded" />
              <span className="min-w-0 flex-1">
                <span className="block truncate">{t.title}</span>
                {t.artist && <span className="block truncate text-xs text-slate-400">{t.artist}</span>}
              </span>
              {!!t.length && <span className="text-xs text-slate-500 tabular-nums">{clock(t.length)}</span>}
            </button>
            {i > at && (
              <button aria-label={`Take ${t.title} out`} onClick={() => dequeue(i)} className="rounded-full p-2 text-slate-500 hover:text-slate-200">
                <X className="h-4 w-4" />
              </button>
            )}
          </li>
        )
      })}
      {tracks.length > at + ROOM && <li className="p-3 text-center text-xs text-slate-500">and {(tracks.length - at - ROOM).toLocaleString()} more</li>}
    </ol>
  )
}
