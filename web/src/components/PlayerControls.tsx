import { useState, type CSSProperties } from 'react'
import { FastForward, LoaderCircle, Pause, Play, Repeat, Repeat1, Rewind, Shuffle, SkipBack, SkipForward, Volume2, VolumeX } from 'lucide-react'
import { back, isBook, next, nowPlaying, seek, setRepeat, setShuffle, setVolume, skip, toggle, usePlayer, usePlayerTime, volume } from '../lib/player'
import { FIXED } from '../lib/sound'
import Wave, { useWave } from './Wave'
import { clock } from '../lib/subtitles'
import { cx } from './ui'
import { tr } from '../lib/i18n'

// The buttons of Browsy's player, in its bar and on the page of a song.

const round = (on = false) => cx('press shrink-0 rounded-full p-2 disabled:opacity-40', on ? 'bg-wash text-accent' : 'text-soft hover:bg-lift')

export function PlayPause({ className, small }: { className?: string; small?: boolean }) {
  const { playing, waiting } = usePlayer()
  const Icon = playing ? Pause : Play
  return (
    <button aria-label={playing ? tr('Pause') : tr('Play')} title={playing ? tr('Pause') : tr('Play')} onClick={toggle} aria-busy={waiting} className={cx('press relative shrink-0 rounded-full bg-ink text-ground hover:bg-soft', small ? 'p-2.5' : 'p-3.5', className)}>
      <Icon className={cx('fill-current', small ? 'h-5 w-5' : 'h-7 w-7')} />
      {waiting && <LoaderCircle aria-hidden strokeWidth={1.5} className="absolute inset-0 h-full w-full animate-spin text-main" />}
    </button>
  )
}

export function SkipButton({ by }: { by: number }) {
  const label = by < 0 ? tr('Back {by} seconds', { by: -by }) : tr('Forward {by} seconds', { by })
  const Icon = by < 0 ? Rewind : FastForward
  return (
    <button aria-label={label} title={label} className={round()} onClick={() => skip(by)}>
      <Icon className="h-5 w-5" />
    </button>
  )
}

const inBook = (s: ReturnType<typeof usePlayer>) => !!nowPlaying(s)?.part

export function BackButton() {
  const s = usePlayer()
  return (
    <button aria-label={inBook(s) ? tr('Previous chapter') : tr('Previous song')} title={tr('Previous')} className={round()} onClick={back}>
      <SkipBack className="h-6 w-6" />
    </button>
  )
}
export function NextButton() {
  const s = usePlayer()
  const book = !!nowPlaying(s)?.part
  return (
    <button aria-label={inBook(s) ? tr('Next chapter') : tr('Next song')} title={tr('Next')} className={round()} disabled={book ? s.at + 1 >= s.tracks.length : s.tracks.length < 2 && !s.source.more} onClick={() => next()}>
      <SkipForward className="h-6 w-6" />
    </button>
  )
}
export function ShuffleButton() {
  const { shuffle } = usePlayer()
  return (
    <button aria-label={tr('Shuffle')} aria-pressed={shuffle} title={tr('Shuffle')} className={round(shuffle)} onClick={() => setShuffle(!shuffle)}>
      <Shuffle className="h-5 w-5" />
    </button>
  )
}
export function RepeatButton({ again }: { again: string }) {
  const { repeat } = usePlayer()
  return (
    <button
      aria-label={repeat === 'off' ? tr('Repeat: off') : tr('Repeat: {what}', { what: repeat === 'all' ? again : tr('this song') })}
      title={repeat === 'off' ? tr('Repeat') : tr('Repeating: {what}', { what: repeat === 'all' ? again : tr('this song') })}
      className={round(repeat !== 'off')}
      onClick={() => setRepeat(repeat === 'off' ? 'all' : repeat === 'all' ? 'one' : 'off')}
    >
      {repeat === 'one' ? <Repeat1 className="h-5 w-5" /> : <Repeat className="h-5 w-5" />}
    </button>
  )
}

export function PlayButtons({ again }: { again: string }) {
  const book = isBook(nowPlaying(usePlayer()))
  return (
    <>
      {book ? <SkipButton by={-30} /> : <ShuffleButton />}
      <BackButton />
      <PlayPause />
      <NextButton />
      {book ? <SkipButton by={30} /> : <RepeatButton again={again} />}
    </>
  )
}

// tall: how high the song's wave is, where it is drawn.
export function SeekBar({ className, tall = 36 }: { className?: string; tall?: number }) {
  const wave = useWave(nowPlaying(usePlayer()))
  const { time, duration, loaded } = usePlayerTime()
  const [drag, setDrag] = useState<number | null>(null)
  const at = drag ?? time
  const part = (s: number) => `${duration ? Math.min(100, (s / duration) * 100) : 0}%`
  const drop = () => {
    if (drag !== null) seek(drag)
    setDrag(null)
  }
  return (
    <div className={cx('flex items-center gap-3 text-side text-faint tabular-nums', className)}>
      <span className="w-10 text-right">{clock(at)}</span>
      <span className="relative flex min-w-0 flex-1" style={{ '--at': part(at), '--here': part(Math.max(loaded, at)) } as CSSProperties}>
        {wave && <Wave wave={wave} height={tall} />}
        <input
          type="range"
          aria-label={tr('Position')}
          aria-valuetext={tr('{time} of {time2}', { time: clock(at), time2: clock(duration) })}
          min={0}
          max={Math.max(1, Math.floor(duration))}
          step={1}
          value={Math.min(Math.floor(at), Math.max(1, Math.floor(duration)))}
          disabled={!duration}
          onChange={(e) => setDrag(+e.target.value)}
          onPointerUp={drop}
          onPointerCancel={drop}
          onTouchEnd={drop}
          onKeyUp={drop}
          onBlur={drop}
          className={cx('seek min-w-0 flex-1 cursor-pointer accent-accent', wave ? 'seek-wave absolute inset-0 h-full w-full' : 'h-6')}
        />
      </span>
      <span className="w-10">{clock(duration)}</span>
    </div>
  )
}

export function VolumeControl({ className }: { className?: string }) {
  usePlayer()
  const [before, setBefore] = useState(1)
  if (FIXED) return null
  const v = volume()
  return (
    <div className={cx('flex items-center', className)}>
      <button
        aria-label={v ? tr('Mute') : tr('Sound on')}
        title={v ? tr('Mute') : tr('Sound on')}
        className={round()}
        onClick={() => {
          if (v) setBefore(v)
          setVolume(v ? 0 : before)
        }}
      >
        {v ? <Volume2 className="h-5 w-5" /> : <VolumeX className="h-5 w-5" />}
      </button>
      <input type="range" aria-label={tr('Volume')} min={0} max={1} step={0.02} value={v} onChange={(e) => setVolume(+e.target.value)} className="w-20 cursor-pointer accent-accent max-sm:hidden" />
    </div>
  )
}
