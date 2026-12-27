import { useEffect, useRef, useState, useSyncExternalStore, type RefObject } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Moon } from 'lucide-react'
import type { Chapter, ChapterInfo } from '../api'
import { clock } from '../lib/subtitles'
import { SPEEDS, SPEED_KEY, chapterAt, getSleep, onSleep, setSleep, type Sleep } from '../lib/playback'
import { cx } from './ui'
import { tr } from '../lib/i18n'

// Chapters of films and audiobooks, playback speed and a sleep timer.

// Files whose chapters the server can read (MP4 family and Matroska).
export const mayHaveChapters = (name: string) => /\.(mp4|m4v|mov|m4a|m4b|mkv|mka|webm)$/i.test(name)

export function useChapters(url: string, name: string): Chapter[] {
  const q = useQuery({
    queryKey: ['chapters', url],
    queryFn: async () => {
      const r = await fetch(url)
      if (!r.ok) throw new Error(String(r.status))
      return (await r.json()) as ChapterInfo
    },
    enabled: mayHaveChapters(name),
    staleTime: 5 * 60_000,
    retry: false,
  })
  // One chapter is no chapters.
  const cs = q.data?.chapters ?? []
  return cs.length > 1 ? cs : []
}

// The chapters as segments of a bar, the part played filled in; click one
// to go there.
export function ChapterBar({ chapters, duration, time, onSeek, className }: { chapters: Chapter[]; duration: number; time: number; onSeek: (t: number) => void; className?: string }) {
  const total = duration || chapters[chapters.length - 1].end || chapters[chapters.length - 1].start + 1
  const cur = chapterAt(chapters, time)
  return (
    <div className={cx('flex h-2.5 w-full gap-[3px]', className)} aria-label={tr('Chapters')}>
      {chapters.map((c, i) => {
        const end = chapters[i + 1]?.start ?? total
        const len = Math.max(end - c.start, 0)
        const done = Math.max(0, Math.min(1, (time - c.start) / (len || 1)))
        return (
          <button
            key={i}
            title={`${c.title} · ${clock(c.start)}`}
            aria-label={tr('Go to {title}', { title: c.title })}
            onClick={() => onSeek(c.start)}
            className={cx('relative h-full min-w-[3px] overflow-hidden rounded-mark bg-edge hover:bg-edge', i === cur && 'ring-1 ring-accent')}
            style={{ flexGrow: len, flexBasis: 0 }}
          >
            <span className="absolute inset-y-0 left-0 bg-accent" style={{ width: `${done * 100}%` }} />
          </button>
        )
      })}
    </div>
  )
}

export function ChapterList({ chapters, time, onSeek, className }: { chapters: Chapter[]; time: number; onSeek: (t: number) => void; className?: string }) {
  const cur = chapterAt(chapters, time)
  const box = useRef<HTMLOListElement>(null)
  useEffect(() => {
    // Only the list, not the page it is in.
    const el = box.current
    const on = el?.querySelector<HTMLElement>('[aria-current]')?.getBoundingClientRect()
    if (!el || !on) return
    const r = el.getBoundingClientRect()
    if (on.top < r.top) el.scrollTop -= r.top - on.top
    else if (on.bottom > r.bottom) el.scrollTop += on.bottom - r.bottom
  }, [cur])
  return (
    <ol ref={box} className={cx('min-h-0 overflow-y-auto p-1', className)}>
      {chapters.map((c, i) => (
        <li key={i}>
          <button
            onClick={() => onSeek(c.start)}
            aria-current={i === cur || undefined}
            className={cx('flex w-full items-baseline gap-3 rounded-mark px-2 py-1.5 text-left text-read', i === cur ? 'bg-wash text-accent' : 'text-soft hover:bg-lift')}
          >
            <span className="w-6 shrink-0 text-right text-side text-faint tabular-nums">{i + 1}</span>
            <span className="min-w-0 flex-1 break-words">{c.title}</span>
            <span className="text-side text-faint tabular-nums">{clock(c.start)}</span>
          </button>
        </li>
      ))}
    </ol>
  )
}

// ---- Speed ----

export function SpeedControl({ speed, onChange }: { speed: number; onChange: (s: number) => void }) {
  return (
    <label className="relative inline-flex items-center rounded-full text-soft hover:bg-lift" title={tr('Playback speed')}>
      <span className={cx('pointer-events-none px-2 py-1.5 text-read font-medium tabular-nums', speed !== 1 && 'text-accent')}>{speed}×</span>
      <select
        aria-label={tr('Playback speed')}
        value={speed}
        onChange={(e) => {
          const v = Number(e.target.value)
          localStorage.setItem(SPEED_KEY, String(v))
          onChange(v)
        }}
        className="absolute inset-0 cursor-pointer opacity-0"
      >
        {SPEEDS.map((s) => (
          <option key={s} value={s}>
            {s === 1 ? tr('Normal speed') : `${s}×`}
          </option>
        ))}
      </select>
    </label>
  )
}

// ---- Sleep timer ----

export function useSleep(): Sleep | null {
  return useSyncExternalStore(onSleep, getSleep)
}

// The seconds left of a timed sleep.
export function useSleepLeft(): number | null {
  const s = useSleep()
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!s || !('until' in s)) return
    setNow(Date.now())
    const id = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(id)
  }, [s])
  return s && 'until' in s ? Math.max(0, Math.round((s.until - now) / 1000)) : null
}

export function SleepMenu({ chapters, trackLabel, left }: { chapters: boolean; trackLabel: string; left: number | null }) {
  const s = useSleep()
  const [open, setOpen] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const close = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setOpen(false)
    const key = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    window.addEventListener('pointerdown', close)
    window.addEventListener('keydown', key)
    return () => {
      window.removeEventListener('pointerdown', close)
      window.removeEventListener('keydown', key)
    }
  }, [open])
  const pick = (v: Sleep | null) => {
    setSleep(v)
    setOpen(false)
  }
  const label = !s ? tr('Sleep timer') : 'until' in s ? tr('Stops in {time}', { time: clock(left ?? 0) }) : s.endOf === 'chapter' ? tr('Stops at the end of the chapter') : tr('Stops at the end of {trackLabel}', { trackLabel })
  const item = (text: string, on: boolean, v: Sleep | null) => (
    <button role="menuitemradio" aria-checked={on} onClick={() => pick(v)} className={cx('block w-full rounded-mark px-3 py-1.5 text-left text-read', on ? 'bg-wash text-accent' : 'text-soft hover:bg-lift')}>
      {text}
    </button>
  )
  return (
    <div ref={box} className="relative">
      <button aria-label={label} title={label} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} className={cx('flex items-center gap-1 press rounded-full p-2', s ? 'bg-wash text-accent' : 'text-soft hover:bg-lift')}>
        <Moon className="h-5 w-5" />
        {s && 'until' in s && <span className="text-side tabular-nums">{clock(left ?? 0)}</span>}
      </button>
      {open && (
        <div role="menu" className="enter-rise absolute bottom-full left-1/2 z-10 mb-2 w-56 -translate-x-1/2 rounded-control border border-edge bg-raised p-1 shadow-xl">
          <p className="px-3 py-1 text-side text-faint">{tr('Stop playing…')}</p>
          {item(tr('Off'), !s, null)}
          {[15, 30, 45, 60].map((m) => item(tr('In {x} minutes', { x: m }), false, { until: Date.now() + m * 60_000 }))}
          {chapters && item(tr('At the end of the chapter'), !!s && 'endOf' in s && s.endOf === 'chapter', { endOf: 'chapter' })}
          {item(tr('At the end of {trackLabel}', { trackLabel }), !!s && 'endOf' in s && s.endOf === 'track', { endOf: 'track' })}
        </div>
      )}
    </div>
  )
}

// Gone from the page, a player falls silent. Safari can let it play on, or
// start once loaded, with nothing left to stop it.
export function useQuietAfter(ref: RefObject<HTMLMediaElement | null>) {
  const last = useRef<HTMLMediaElement>(null)
  useEffect(() => {
    if (ref.current) last.current = ref.current
  })
  useEffect(() => () => last.current?.pause(), [])
}
