import { useEffect, useRef, useState, useSyncExternalStore, type RefObject } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Moon } from 'lucide-react'
import type { Chapter, ChapterInfo } from '../api'
import { clock } from '../lib/subtitles'
import { cx } from './ui'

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

// The chapter playing at time t.
export function chapterAt(cs: Chapter[], t: number): number {
  let i = -1
  for (let j = 0; j < cs.length && cs[j].start <= t + 0.05; j++) i = j
  return i
}

// The chapters as segments of a bar, the part played filled in; click one
// to go there.
export function ChapterBar({ chapters, duration, time, onSeek, className }: { chapters: Chapter[]; duration: number; time: number; onSeek: (t: number) => void; className?: string }) {
  const total = duration || chapters[chapters.length - 1].end || chapters[chapters.length - 1].start + 1
  const cur = chapterAt(chapters, time)
  return (
    <div className={cx('flex h-2.5 w-full gap-[3px]', className)} aria-label="Chapters">
      {chapters.map((c, i) => {
        const end = chapters[i + 1]?.start ?? total
        const len = Math.max(end - c.start, 0)
        const done = Math.max(0, Math.min(1, (time - c.start) / (len || 1)))
        return (
          <button
            key={i}
            title={`${c.title} · ${clock(c.start)}`}
            aria-label={`Go to ${c.title}`}
            onClick={() => onSeek(c.start)}
            className={cx('relative h-full min-w-[3px] overflow-hidden rounded-sm bg-slate-700 hover:bg-slate-600', i === cur && 'ring-1 ring-sky-400/60')}
            style={{ flexGrow: len, flexBasis: 0 }}
          >
            <span className="absolute inset-y-0 left-0 bg-sky-500" style={{ width: `${done * 100}%` }} />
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
    box.current?.querySelector<HTMLElement>('[aria-current]')?.scrollIntoView({ block: 'nearest' })
  }, [cur])
  return (
    <ol ref={box} className={cx('min-h-0 overflow-y-auto p-1', className)}>
      {chapters.map((c, i) => (
        <li key={i}>
          <button
            onClick={() => onSeek(c.start)}
            aria-current={i === cur || undefined}
            className={cx('flex w-full items-baseline gap-3 rounded-md px-2 py-1.5 text-left text-sm', i === cur ? 'bg-sky-600/20 text-sky-300' : 'text-slate-200 hover:bg-slate-800')}
          >
            <span className="w-6 shrink-0 text-right text-xs text-slate-500 tabular-nums">{i + 1}</span>
            <span className="min-w-0 flex-1 break-words">{c.title}</span>
            <span className="text-xs text-slate-500 tabular-nums">{clock(c.start)}</span>
          </button>
        </li>
      ))}
    </ol>
  )
}

// ---- Speed ----

export const SPEEDS = [0.75, 1, 1.25, 1.5, 1.75, 2]
const SPEED_KEY = 'browsy.player.speed'

export function loadSpeed(): number {
  const v = Number(localStorage.getItem(SPEED_KEY))
  return SPEEDS.includes(v) ? v : 1
}

export function SpeedControl({ speed, onChange }: { speed: number; onChange: (s: number) => void }) {
  return (
    <label className="relative inline-flex items-center rounded-full text-slate-300 hover:bg-slate-800" title="Playback speed">
      <span className={cx('pointer-events-none px-2 py-1.5 text-sm font-medium tabular-nums', speed !== 1 && 'text-sky-400')}>{speed}×</span>
      <select
        aria-label="Playback speed"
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
            {s === 1 ? 'Normal speed' : `${s}×`}
          </option>
        ))}
      </select>
    </label>
  )
}

// ---- Sleep timer ----

// The timer outlives the player, which is made afresh for each song or book.
export type Sleep = { until: number } | { endOf: 'chapter' | 'track' }
let sleep: Sleep | null = null
const listeners = new Set<() => void>()
export function setSleep(s: Sleep | null) {
  sleep = s
  listeners.forEach((l) => l())
}
export function useSleep(): Sleep | null {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => sleep,
  )
}

// Stops the player when the timer is up, or when playing reaches the next
// chapter; returns the time left (seconds) for timed sleeps.
export function useSleepTimer(media: React.RefObject<HTMLMediaElement | null>, time: number, chapters: Chapter[]): number | null {
  const s = useSleep()
  const [now, setNow] = useState(() => Date.now())
  const prev = useRef(time)
  useEffect(() => {
    if (!s || !('until' in s)) return
    const id = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(id)
  }, [s])
  useEffect(() => {
    const before = prev.current
    prev.current = time
    if (!s) return
    let due = false
    if ('until' in s) due = now >= s.until
    // Played (not jumped) into the next chapter.
    else if (s.endOf === 'chapter') due = time > before && time - before < 2 && chapterAt(chapters, time) > chapterAt(chapters, before)
    if (due) {
      media.current?.pause()
      setSleep(null)
    }
  }, [s, now, time, media, chapters])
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
  const label = !s ? 'Sleep timer' : 'until' in s ? `Stops in ${clock(left ?? 0)}` : s.endOf === 'chapter' ? 'Stops at the end of the chapter' : `Stops at the end of ${trackLabel}`
  const item = (text: string, on: boolean, v: Sleep | null) => (
    <button role="menuitemradio" aria-checked={on} onClick={() => pick(v)} className={cx('block w-full rounded px-3 py-1.5 text-left text-sm', on ? 'bg-sky-600/20 text-sky-300' : 'text-slate-200 hover:bg-slate-800')}>
      {text}
    </button>
  )
  return (
    <div ref={box} className="relative">
      <button aria-label={label} title={label} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} className={cx('flex items-center gap-1 rounded-full p-2 transition', s ? 'bg-sky-600/20 text-sky-400' : 'text-slate-300 hover:bg-slate-800')}>
        <Moon className="h-5 w-5" />
        {s && 'until' in s && <span className="text-xs tabular-nums">{clock(left ?? 0)}</span>}
      </button>
      {open && (
        <div role="menu" className="absolute bottom-full left-1/2 z-10 mb-2 w-56 -translate-x-1/2 rounded-lg border border-slate-700 bg-slate-900 p-1 shadow-xl">
          <p className="px-3 py-1 text-xs text-slate-500">Stop playing…</p>
          {item('Off', !s, null)}
          {[15, 30, 45, 60].map((m) => item(`In ${m} minutes`, false, { until: Date.now() + m * 60_000 }))}
          {chapters && item('At the end of the chapter', !!s && 'endOf' in s && s.endOf === 'chapter', { endOf: 'chapter' })}
          {item(`At the end of ${trackLabel}`, !!s && 'endOf' in s && s.endOf === 'track', { endOf: 'track' })}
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
