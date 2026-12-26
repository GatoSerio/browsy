import { lazy, Suspense, useEffect, useState } from 'react'
import { useNavigate } from 'react-router'
import { X } from 'lucide-react'
import { nowPlaying, stop, usePlayer, usePlayerTime, withBar } from '../lib/player'
import { cx } from './ui'
import Artwork from './Artwork'
import { BackButton, NextButton, PlayPause, RepeatButton, SeekBar, ShuffleButton, VolumeControl } from './PlayerControls'

const NowPlaying = lazy(() => import('./NowPlaying'))

// What plays, at the bottom of every page. --player-h makes room for it.
export default function PlayerBar() {
  const s = usePlayer()
  const t = nowPlaying(s)
  const [open, setOpen] = useState(false)
  const navigate = useNavigate()
  useEffect(withBar, [])
  const on = !!t
  useEffect(() => {
    if (!on) return setOpen(false)
    document.documentElement.style.setProperty('--player-h', '4rem')
    return () => void document.documentElement.style.removeProperty('--player-h')
  }, [on])
  if (!t) return null
  const by = [t.artist, t.album].filter(Boolean).join(' · ')
  return (
    <>
      <section aria-label="Player" className="fixed inset-x-0 bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-[39] h-16 border-t border-slate-800 bg-slate-900/95 backdrop-blur md:bottom-0 md:left-60">
        <Line />
        <div className="flex h-full items-center gap-1 px-2 sm:gap-2 sm:px-3">
          <button onClick={() => (t.page ? navigate(t.page) : setOpen(true))} title={t.page ? 'Show it' : 'Show what plays'} className="flex min-w-0 flex-1 items-center gap-3 rounded-lg p-1 text-left hover:bg-slate-800 lg:max-w-xs lg:flex-none lg:basis-1/4">
            <Artwork src={t.cover} className="h-11 w-11 shrink-0 rounded" />
            <span className="min-w-0 flex-1" aria-live="polite">
              <span className="block truncate text-sm font-medium">{t.title}</span>
              {by && <span className="block truncate text-xs text-slate-400">{by}</span>}
            </span>
          </button>
          {s.source.actions && <span className="max-sm:hidden">{s.source.actions(t)}</span>}
          <span className="flex items-center gap-1 lg:mx-auto">
            <span className="flex max-lg:hidden">
              <ShuffleButton />
            </span>
            <span className="flex max-sm:hidden">
              <BackButton />
            </span>
            <PlayPause small />
            <NextButton />
            <span className="flex max-lg:hidden">
              <RepeatButton again="all of it" />
            </span>
          </span>
          <SeekBar className="max-w-xl flex-1 max-lg:hidden" />
          <VolumeControl className="max-lg:hidden" />
          <button aria-label="Stop and close the player" title="Stop" onClick={stop} className="shrink-0 rounded-full p-2 text-slate-400 hover:bg-slate-800">
            <X className="h-5 w-5" />
          </button>
        </div>
      </section>
      {open && (
        <Suspense fallback={null}>
          <NowPlaying onClose={() => setOpen(false)} />
        </Suspense>
      )}
    </>
  )
}

// How far it is, where there is no room for the slider.
function Line() {
  const { time, duration } = usePlayerTime()
  return (
    <span aria-hidden className={cx('absolute inset-x-0 top-0 h-0.5 bg-slate-800 lg:hidden')}>
      <span className="block h-full bg-sky-500" style={{ width: `${duration ? Math.min(100, (time / duration) * 100) : 0}%` }} />
    </span>
  )
}
