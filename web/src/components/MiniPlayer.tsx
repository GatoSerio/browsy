import { useEffect, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { AudioLines, Maximize2, Minimize2 } from 'lucide-react'
import { sizeMini, useMiniSimple } from '../lib/mini'
import { nowPlaying, usePlayer, usePlayerTime } from '../lib/player'
import { followFocus, playerKey } from '../lib/playerKeys'
import { useGlow } from '../lib/palette'
import { currentLine } from '../lib/subtitles'
import { VISUALS, useVisual, type VisualKind } from '../lib/visual'
import Artwork from './Artwork'
import { BackButton, NextButton, PlayPause, SeekBar, VolumeControl } from './PlayerControls'
import { CoverArt, useWords } from './playerParts'
import { Visual } from './Visual'
import { cx } from './ui'
import { tr } from '../lib/i18n'

const KINDS = Object.keys(VISUALS) as VisualKind[]
// What shows over the picture with the mouse in the window, or with Tab.
const over = 'opacity-0 transition-opacity group-hover:opacity-100 group-has-[:focus-visible]:opacity-100'

// The player in a small window of its own (lib/mini.ts): whole, or only the
// picture.
export default function MiniPlayer({ win }: { win: Window }) {
  const s = usePlayer()
  const t = nowPlaying(s)
  const glow = useGlow(t?.cover)
  const words = useWords(t)
  const { time } = usePlayerTime()
  const [simple, setSimple] = useMiniSimple()
  const [visual, setVisual] = useVisual('browsy.mini.visual')
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => void playerKey(e)
    followFocus(win)
    win.addEventListener('keydown', onKey)
    return () => win.removeEventListener('keydown', onKey)
  }, [win])
  const title = t ? [t.title, t.artist].filter(Boolean).join(' · ') : 'Browsy'
  useEffect(() => void (win.document.title = title), [win, title])
  if (!t) return null
  const change = (v: boolean) => {
    setSimple(v)
    sizeMini(win, v)
  }
  if (simple)
    return createPortal(
      <div data-player style={glow} className="keep-dark glow group relative flex h-dvh w-full items-center justify-center overflow-hidden text-ink">
        <Artwork src={t.cover} className="aspect-square w-[min(100vw,100dvh)] shrink-0" />
        <div className={cx('absolute inset-0 flex items-center justify-center bg-black/40', over)}>
          <PlayPause />
          <Corner label={tr('Show all of the player')} onClick={() => change(false)}>
            <Maximize2 className="h-4 w-4" />
          </Corner>
        </div>
      </div>,
      win.document.body,
    )
  const at = words.synced ? currentLine(words.synced, time) : -1
  const line = words.synced?.[at]?.text
  const nextKind = KINDS[(KINDS.indexOf(visual) + 1) % KINDS.length]
  return createPortal(
    <div data-player style={glow} className="keep-dark glow group relative flex h-dvh w-full gap-3 overflow-hidden p-3 text-ink portrait:flex-col portrait:items-center">
      {visual !== 'ring' && <Visual kind={visual} className="absolute inset-0 h-full w-full opacity-30" />}
      <div className="relative aspect-square h-full max-w-[45%] shrink-0 portrait:h-auto portrait:min-h-0 portrait:w-full portrait:max-w-none portrait:shrink">
        {visual === 'ring' ? <CoverArt src={t.cover} visual="ring" className="h-full w-full" /> : <Artwork src={t.cover} className="h-full w-full rounded-control shadow-xl" />}
        <div className={over}>
          <Corner label={tr('Only the picture')} onClick={() => change(true)}>
            <Minimize2 className="h-4 w-4" />
          </Corner>
          <Corner left label={tr('Moving picture of the sound: {what}', { what: VISUALS[visual] })} onClick={() => setVisual(nextKind)}>
            <AudioLines className="h-4 w-4" />
          </Corner>
        </div>
      </div>
      <div className="relative flex min-w-0 flex-1 flex-col justify-center gap-1 portrait:w-full portrait:flex-none">
        <p className="truncate text-read font-semibold">{t.title}</p>
        <p className="truncate text-side text-soft">{s.waiting ? tr('Loading…') : t.artist}</p>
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

function Corner({ label, left, onClick, children }: { label: string; left?: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button aria-label={label} title={label} onClick={onClick} className={cx('press absolute top-1.5 rounded-full bg-black/60 p-2 text-white hover:bg-black/80', left ? 'left-1.5' : 'right-1.5')}>
      {children}
    </button>
  )
}
