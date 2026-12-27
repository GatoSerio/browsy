import { lazy, Suspense, useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { PictureInPicture2, X } from 'lucide-react'
import { layerOpen } from '../lib/layers'
import { canMini, closeMini, openMini, useMini } from '../lib/mini'
import { useGlow } from '../lib/palette'
import { isBook, nowPlaying, stop, usePlayer, usePlayerTime, withBar } from '../lib/player'
import { playerKey } from '../lib/playerKeys'
import { IconButton, cx, useToast } from './ui'
import Artwork from './Artwork'
import { BackButton, NextButton, PlayPause, RepeatButton, SeekBar, ShuffleButton, SkipButton, VolumeControl } from './PlayerControls'
import { AlbumName, ArtistNames, overRow } from './playerParts'

const NowPlaying = lazy(() => import('./NowPlaying'))
const MiniPlayer = lazy(() => import('./MiniPlayer'))

// What plays, at the bottom of every page. --player-h makes room for it.
export default function PlayerBar() {
  const s = usePlayer()
  const t = nowPlaying(s)
  const [open, setOpen] = useState(false)
  const navigate = useNavigate()
  const mini = useMini()
  const glow = useGlow(t?.cover)
  const toast = useToast()
  useEffect(withBar, [])
  const on = !!t
  useEffect(() => {
    if (!on) return setOpen(false)
    document.documentElement.style.setProperty('--player-h', '4rem')
    return () => void document.documentElement.style.removeProperty('--player-h')
  }, [on])
  // The music's own pages have some of its keys.
  const music = useLocation().pathname.startsWith('/music')
  useEffect(() => {
    if (!on || !music) return
    const onKey = (e: KeyboardEvent) => void (!layerOpen() && playerKey(e, { page: true }))
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [on, music])
  useEffect(() => {
    if (!on) closeMini()
  }, [on])
  if (!t) return null
  return (
    <>
      <section aria-label="Player" data-player style={glow} className="glow-bar fixed inset-x-0 bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-[39] h-16 border-t border-slate-800 bg-slate-900/95 backdrop-blur md:bottom-0 md:left-60">
        <Line />
        <div className="flex h-full items-center gap-1 px-2 sm:gap-2 sm:px-3">
          <div className="relative flex min-w-0 flex-1 items-center gap-3 rounded-lg p-1 hover:bg-slate-800 lg:max-w-xs lg:flex-none lg:basis-1/4">
            <button onClick={() => (t.page ? navigate(t.page) : setOpen(true))} title={t.page ? 'Show it' : 'Show what plays'} aria-label={`${t.page ? 'Show it' : 'Show what plays'}: ${t.title}`} className="absolute inset-0 rounded-lg" />
            <Artwork src={t.cover} className="h-11 w-11 shrink-0 rounded" />
            <span className="min-w-0 flex-1" aria-live="polite">
              <span className="block truncate text-sm font-medium">{t.title}</span>
              {(t.artist || t.album) && (
                <span className="block truncate text-xs text-slate-400">
                  <ArtistNames t={t} className={overRow} />
                  {t.artist && t.album && ' · '}
                  <AlbumName t={t} className={overRow} />
                </span>
              )}
            </span>
          </div>
          {s.source.actions && <span className="max-sm:hidden">{s.source.actions(t)}</span>}
          <span className="flex items-center gap-1 lg:mx-auto">
            <span className="flex max-lg:hidden">
              {isBook(t) ? <SkipButton by={-30} /> : <ShuffleButton />}
            </span>
            <span className="flex max-sm:hidden">
              <BackButton />
            </span>
            <PlayPause small />
            <NextButton />
            <span className="flex max-lg:hidden">
              {isBook(t) ? <SkipButton by={30} /> : <RepeatButton again="all of it" />}
            </span>
          </span>
          <SeekBar className="max-w-xl flex-1 max-lg:hidden" />
          <VolumeControl className="max-lg:hidden" />
          {canMini && (
            <IconButton label={mini ? 'Close the small player' : 'Small player'} aria-pressed={!!mini} className={cx('max-md:hidden', mini && 'text-sky-400')} onClick={async () => (mini ? closeMini() : !(await openMini()) && toast('The browser didn’t allow another window.', 'error'))}>
              <PictureInPicture2 className="h-5 w-5" />
            </IconButton>
          )}
          <button aria-label="Stop and close the player" title="Stop" onClick={stop} className="shrink-0 rounded-full p-2 text-slate-400 hover:bg-slate-800">
            <X className="h-5 w-5" />
          </button>
        </div>
      </section>
      {mini && (
        <Suspense fallback={null}>
          <MiniPlayer win={mini} />
        </Suspense>
      )}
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
