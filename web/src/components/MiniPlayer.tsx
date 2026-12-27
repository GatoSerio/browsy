import { useEffect } from 'react'
import { createPortal } from 'react-dom'
import { nowPlaying, usePlayer, usePlayerTime } from '../lib/player'
import { followFocus, playerKey } from '../lib/playerKeys'
import { useGlow } from '../lib/palette'
import { currentLine } from '../lib/subtitles'
import Artwork from './Artwork'
import { BackButton, NextButton, PlayPause, SeekBar, VolumeControl } from './PlayerControls'
import { useWords } from './playerParts'

// The player in a small window of its own (lib/mini.ts).
export default function MiniPlayer({ win }: { win: Window }) {
  const s = usePlayer()
  const t = nowPlaying(s)
  const glow = useGlow(t?.cover)
  const words = useWords(t)
  const { time } = usePlayerTime()
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => void playerKey(e)
    followFocus(win)
    win.addEventListener('keydown', onKey)
    return () => win.removeEventListener('keydown', onKey)
  }, [win])
  const title = t ? [t.title, t.artist].filter(Boolean).join(' · ') : 'Browsy'
  useEffect(() => void (win.document.title = title), [win, title])
  if (!t) return null
  const at = words.synced ? currentLine(words.synced, time) : -1
  const line = words.synced?.[at]?.text
  return createPortal(
    <div data-player style={glow} className="keep-dark glow flex h-dvh w-full gap-3 overflow-hidden p-3 text-ink portrait:flex-col portrait:items-center">
      <Artwork src={t.cover} className="aspect-square h-full max-w-[45%] shrink-0 rounded-control shadow-xl portrait:h-auto portrait:min-h-0 portrait:w-full portrait:max-w-none portrait:shrink" />
      <div className="flex min-w-0 flex-1 flex-col justify-center gap-1 portrait:w-full portrait:flex-none">
        <p className="truncate text-read font-semibold">{t.title}</p>
        <p className="truncate text-side text-soft">{t.artist}</p>
        {words.synced && <p className="truncate text-side text-[var(--glow-bright)]">{line || '♪'}</p>}
        <SeekBar />
        <div className="flex items-center justify-center">
          <BackButton />
          <PlayPause small />
          <NextButton />
          {s.source.actions?.(t)}
          <VolumeControl className="max-[22rem]:hidden" />
        </div>
      </div>
    </div>,
    win.document.body,
  )
}
