import { useState } from 'react'
import { FastForward, Pause, Play, Repeat, Repeat1, Rewind, Shuffle, SkipBack, SkipForward, Volume2, VolumeX } from 'lucide-react'
import { back, isBook, next, nowPlaying, seek, setRepeat, setShuffle, setVolume, skip, toggle, usePlayer, usePlayerTime, volume } from '../lib/player'
import { FIXED } from '../lib/sound'
import { clock } from '../lib/subtitles'
import { cx } from './ui'

// The buttons of Browsy's player, in its bar and on the page of a song.

const round = (on = false) => cx('press shrink-0 rounded-full p-2 disabled:opacity-40', on ? 'bg-sky-600/20 text-sky-400' : 'text-slate-300 hover:bg-slate-800')

export function PlayPause({ className, small }: { className?: string; small?: boolean }) {
  const { playing } = usePlayer()
  const Icon = playing ? Pause : Play
  return (
    <button aria-label={playing ? 'Pause' : 'Play'} title={playing ? 'Pause' : 'Play'} onClick={toggle} className={cx('press shrink-0 rounded-full bg-slate-100 text-slate-950 hover:bg-white', small ? 'p-2.5' : 'p-3.5', className)}>
      <Icon className={cx('fill-current', small ? 'h-5 w-5' : 'h-7 w-7')} />
    </button>
  )
}

export function SkipButton({ by }: { by: number }) {
  const label = `${by < 0 ? 'Back' : 'Forward'} ${Math.abs(by)} seconds`
  const Icon = by < 0 ? Rewind : FastForward
  return (
    <button aria-label={label} title={label} className={round()} onClick={() => skip(by)}>
      <Icon className="h-5 w-5" />
    </button>
  )
}

const kind = (s: ReturnType<typeof usePlayer>) => (nowPlaying(s)?.part ? 'chapter' : 'song')

export function BackButton() {
  const s = usePlayer()
  return (
    <button aria-label={`Previous ${kind(s)}`} title="Previous" className={round()} onClick={back}>
      <SkipBack className="h-6 w-6" />
    </button>
  )
}
export function NextButton() {
  const s = usePlayer()
  const book = !!nowPlaying(s)?.part
  return (
    <button aria-label={`Next ${kind(s)}`} title="Next" className={round()} disabled={book ? s.at + 1 >= s.tracks.length : s.tracks.length < 2 && !s.source.more} onClick={() => next()}>
      <SkipForward className="h-6 w-6" />
    </button>
  )
}
export function ShuffleButton() {
  const { shuffle } = usePlayer()
  return (
    <button aria-label="Shuffle" aria-pressed={shuffle} title="Shuffle" className={round(shuffle)} onClick={() => setShuffle(!shuffle)}>
      <Shuffle className="h-5 w-5" />
    </button>
  )
}
export function RepeatButton({ again }: { again: string }) {
  const { repeat } = usePlayer()
  return (
    <button
      aria-label={`Repeat: ${repeat === 'off' ? 'off' : repeat === 'all' ? again : 'this song'}`}
      title={repeat === 'off' ? 'Repeat' : `Repeating ${repeat === 'all' ? again : 'this song'}`}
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

export function SeekBar({ className }: { className?: string }) {
  const { time, duration } = usePlayerTime()
  const [drag, setDrag] = useState<number | null>(null)
  const at = drag ?? time
  const drop = () => {
    if (drag !== null) seek(drag)
    setDrag(null)
  }
  return (
    <div className={cx('flex items-center gap-3 text-xs text-slate-400 tabular-nums', className)}>
      <span className="w-10 text-right">{clock(at)}</span>
      <input
        type="range"
        aria-label="Position"
        aria-valuetext={`${clock(at)} of ${clock(duration)}`}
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
        className="h-6 min-w-0 flex-1 cursor-pointer accent-sky-500"
      />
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
        aria-label={v ? 'Mute' : 'Sound on'}
        title={v ? 'Mute' : 'Sound on'}
        className={round()}
        onClick={() => {
          if (v) setBefore(v)
          setVolume(v ? 0 : before)
        }}
      >
        {v ? <Volume2 className="h-5 w-5" /> : <VolumeX className="h-5 w-5" />}
      </button>
      <input type="range" aria-label="Volume" min={0} max={1} step={0.02} value={v} onChange={(e) => setVolume(+e.target.value)} className="w-20 cursor-pointer accent-sky-500 max-sm:hidden" />
    </div>
  )
}
