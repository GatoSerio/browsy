import { useCallback, useEffect, useRef, useState } from 'react'
import { MicVocal, Minimize } from 'lucide-react'
import { usePlayer, usePlayerTime, seek, type Track } from '../lib/player'
import { useAwake } from '../lib/awake'
import type { VisualKind } from '../lib/visual'
import { Lyrics } from './MediaPlayers'
import { PlayButtons, SeekBar, VolumeControl } from './PlayerControls'
import { SoundButtons, Visual } from './Visual'
import { CoverArt, type useWords } from './playerParts'
import { IconButton, cx } from './ui'
import { tr } from '../lib/i18n'

// The song over the whole screen: its words, large, or its picture. The
// buttons leave when nobody moves.
export default function Stage({ t, words, lyrics, onLyrics, visual, onVisual, onLeave }: {
  t: Track
  words: ReturnType<typeof useWords>
  lyrics: boolean
  onLyrics: () => void
  visual: VisualKind
  onVisual: (v: VisualKind) => void
  onLeave: () => void
}) {
  const s = usePlayer()
  const { time } = usePlayerTime()
  const [idle, setIdle] = useState(false)
  const timer = useRef(0)
  const leave = useRef(onLeave)
  leave.current = onLeave
  useAwake()
  const wake = useCallback(() => {
    clearTimeout(timer.current)
    setIdle(false)
    timer.current = window.setTimeout(() => setIdle(true), 3000)
  }, [])
  useEffect(() => {
    wake()
    window.addEventListener('keydown', wake)
    const onChange = () => !document.fullscreenElement && leave.current() // with Escape
    document.addEventListener('fullscreenchange', onChange)
    if (document.fullscreenEnabled) document.documentElement.requestFullscreen().catch(() => {})
    return () => {
      clearTimeout(timer.current)
      window.removeEventListener('keydown', wake)
      document.removeEventListener('fullscreenchange', onChange)
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
    }
  }, [wake])
  const singing = lyrics && words.any
  const hide = idle && s.playing
  return (
    <div data-stage onPointerMove={wake} onPointerDown={wake} className={cx('glow absolute inset-0 z-10 flex flex-col overflow-hidden', hide && 'cursor-none')}>
      {visual !== 'off' && (singing || visual !== 'ring') && (
        <Visual kind={visual} className={cx('pointer-events-none absolute inset-x-0 bottom-0 w-full', visual === 'bars' ? 'h-1/2' : 'h-full', singing ? 'opacity-25' : 'opacity-50')} />
      )}
      <div className="relative flex min-h-0 flex-1 flex-col items-center justify-center px-4 pt-[env(safe-area-inset-top)] sm:px-10">
        {singing ? (
          <Lyrics big synced={words.synced} plain={words.plain} time={time} onSeek={seek} />
        ) : (
          <>
            <CoverArt src={t.cover} visual={visual} className="w-[min(80vw,52dvh)]" />
            <p className="mt-6 line-clamp-2 max-w-4xl text-center text-2xl font-semibold sm:text-4xl">{t.title}</p>
            <p className="mt-2 max-w-4xl truncate text-center text-soft sm:text-xl">{s.waiting ? tr('Loading…') : [t.artist, t.album].filter(Boolean).join(' · ')}</p>
          </>
        )}
      </div>
      <div className={cx('relative mx-auto w-full max-w-2xl space-y-2 px-4 pt-3 pb-[max(1rem,env(safe-area-inset-bottom))] transition-opacity duration-500 focus-within:opacity-100', hide && 'pointer-events-none opacity-0')}>
        {singing && (
          <p className="truncate text-center text-read">
            <span className="font-medium">{t.title}</span>
            {t.artist && <span className="text-soft"> · {t.artist}</span>}
          </p>
        )}
        <SeekBar tall={56} />
        <div className="flex flex-wrap items-center justify-center gap-2">
          <PlayButtons again={tr('all of it')} />
          <VolumeControl />
          {s.source.actions?.(t)}
          {words.any && (
            <IconButton label={tr('Lyrics')} aria-pressed={lyrics} className={lyrics ? 'text-accent' : undefined} onClick={onLyrics}>
              <MicVocal className="h-5 w-5" />
            </IconButton>
          )}
          <SoundButtons visual={visual} onVisual={onVisual} />
          <IconButton label={tr('Leave full screen')} onClick={onLeave}>
            <Minimize className="h-5 w-5" />
          </IconButton>
        </div>
      </div>
    </div>
  )
}
