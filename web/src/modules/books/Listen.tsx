import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Bookmark, FastForward, ListOrdered, Rewind, SkipBack, SkipForward, X } from 'lucide-react'
import { rawUrl, type Chapter } from '../../api'
import { BookmarkList, useBookmarks } from '../../components/Bookmarks'
import FileIcon from '../../components/FileIcon'
import { ChapterBar, ChapterList, SleepMenu, SpeedControl, useQuietAfter, useSleepTimer } from '../../components/MediaExtras'
import { chapterAt, loadSpeed } from '../../lib/playback'
import { IconButton, cx } from '../../components/ui'
import { openLayer } from '../../lib/layers'
import { loadPlace, savePlace, type PlaceKeeper } from '../../lib/place'
import { clock } from '../../lib/subtitles'
import { useTitle } from '../../lib/useTitle'
import { fileCover, hours, type BookFile } from './api'

const EVERY = 5000
const stem = (p: string) => p.slice(p.lastIndexOf('/') + 1).replace(/\.[^.]*$/, '')

// Plays an audiobook that is a folder of MP3s: one after the other, as the
// chapters of one long recording. Places are seconds from its start.
export default function Listen({ file, title, by, place, onClose }: { file: BookFile; title: string; by: string; place?: PlaceKeeper; onClose: () => void }) {
  const tracks = useMemo(() => file.tracks ?? [], [file])
  const chapters: Chapter[] = useMemo(() => {
    // Their own titles, unless many have the same one (the book's).
    const own = new Set(tracks.map((t) => t.title)).size === tracks.length
    let start = 0
    return tracks.map((t) => {
      const c = { title: (own && t.title) || stem(t.path), start, end: start + t.seconds }
      start = c.end
      return c
    })
  }, [tracks])
  const total = chapters.at(-1)?.end ?? 0
  const key = rawUrl(file.disk, file.path)
  const locate = useCallback((at: number) => {
    const n = Math.max(0, chapterAt(chapters, at))
    return { n, from: Math.max(0, at - chapters[n].start) }
  }, [chapters])

  const audio = useRef<HTMLAudioElement>(null)
  useQuietAfter(audio)
  // The track that plays, and where in it to start.
  const [now, setNow] = useState(() => {
    const at = loadPlace(key, place)?.at ?? 0
    return at < total - 5 ? locate(at) : { n: 0, from: 0 }
  })
  const [time, setTime] = useState(chapters[now.n].start + now.from)
  const [carried, setCarried] = useState(time > 5 ? time : null)
  const [broken, setBroken] = useState(false)
  const [speed, setSpeed] = useState(loadSpeed)
  const [panel, setPanel] = useState<'chapters' | 'bookmarks'>('chapters')
  const bookmarks = useBookmarks(place?.marks)
  const sleepLeft = useSleepTimer(audio, time, chapters)
  const { n } = now
  useTitle(title)

  const latest = useRef({ time, saved: 0, done: false })
  const keep = useCallback(
    (t: number) => {
      const done = t > total - Math.min(30, total / 20)
      // Only opening it is no progress.
      if (t < 5) return
      latest.current = { time: t, saved: Date.now(), done }
      savePlace(key, { at: Math.floor(t), progress: Math.min(1, t / total), finished: done }, place)
    },
    [key, total, place],
  )
  const keepRef = useRef(keep)
  keepRef.current = keep
  // The browser may find a file longer or shorter than the server did: how
  // many of the server's seconds each of its own is.
  const scale = () => {
    const real = audio.current?.duration ?? 0
    return real > 0 && real < Infinity ? tracks[n].seconds / real : 1
  }
  const timeRef = useRef(time)
  timeRef.current = time
  useEffect(() => () => keepRef.current(timeRef.current), [])

  const seek = (t: number) => {
    const to = locate(Math.max(0, Math.min(t, total - 1)))
    const at = chapters[to.n].start + to.from
    setCarried(null)
    setTime(at)
    keep(at)
    if (to.n === n && audio.current && !broken) audio.current.currentTime = to.from / scale()
    else {
      setBroken(false)
      setNow(to)
    }
    audio.current?.play().catch(() => {})
  }
  const chapter = (i: number) => i >= 0 && i < chapters.length && seek(chapters[i].start)
  const back = () => (audio.current && audio.current.currentTime > 3 ? chapter(n) : chapter(Math.max(0, n - 1)))

  useEffect(() => {
    const el = audio.current
    if (!el) return
    el.defaultPlaybackRate = speed
    el.playbackRate = speed
  }, [speed])
  useEffect(() => {
    const t = setTimeout(() => setCarried(null), 10_000)
    return () => clearTimeout(t)
  }, [])

  const cover = fileCover(file, true)
  const [noCover, setNoCover] = useState(false)
  const go = useRef({ chapter, back, seek })
  go.current = { chapter, back, seek }
  // The phone's lock screen and the keyboard's media keys.
  useEffect(() => {
    if (!('mediaSession' in navigator)) return
    const ms = navigator.mediaSession
    ms.metadata = new MediaMetadata({ title: chapters[n].title, artist: by, album: title, artwork: noCover ? [] : [{ src: new URL(cover, location.href).href }] })
    const does: [MediaSessionAction, () => void][] = [
      ['nexttrack', () => go.current.chapter(n + 1)],
      ['previoustrack', () => go.current.back()],
      ['seekbackward', () => go.current.seek(timeRef.current - 30)],
      ['seekforward', () => go.current.seek(timeRef.current + 30)],
    ]
    does.forEach(([a, fn]) => ms.setActionHandler(a, fn))
    return () => does.forEach(([a]) => ms.setActionHandler(a, null))
  }, [n, chapters, by, title, cover, noCover])

  const box = useRef<HTMLDivElement>(null)
  const closeRef = useRef(onClose)
  closeRef.current = onClose
  useEffect(() => {
    const layer = openLayer()
    box.current?.focus()
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && layer.isTop() && closeRef.current()
    window.addEventListener('keydown', onKey)
    document.body.style.overflow = 'hidden'
    return () => {
      window.removeEventListener('keydown', onKey)
      document.body.style.overflow = ''
      layer.close()
    }
  }, [])

  const btn = 'press rounded-full p-2 text-slate-300 hover:bg-slate-800 disabled:opacity-30'
  return (
    <div ref={box} role="dialog" aria-label={title} tabIndex={-1} className="enter-rise fixed inset-0 z-50 flex flex-col bg-black outline-none">
      <header className="keep-dark flex items-center gap-1 bg-black/80 px-2 pt-[env(safe-area-inset-top)] text-slate-100">
        <IconButton label="Close" onClick={onClose}>
          <X className="h-5 w-5" />
        </IconButton>
        <div className="min-w-0 flex-1 px-1">
          <p className="truncate text-sm font-medium">{title}</p>
          <p className="text-xs text-slate-400">
            {n + 1} of {tracks.length} · {hours(Math.max(0, total - time))} left
          </p>
        </div>
      </header>
      <div className="mx-auto flex min-h-0 w-full max-w-5xl flex-1 flex-col gap-6 overflow-y-auto p-4 md:flex-row md:items-center md:justify-center md:p-8">
        <div className="flex flex-col items-center gap-4 md:w-1/2">
          <div className="flex aspect-square w-full max-w-[min(20rem,36dvh)] items-center justify-center overflow-hidden rounded-xl bg-slate-900 shadow-2xl">
            {noCover ? <FileIcon kind="audio" className="h-24 w-24" /> : <img src={cover} alt="" className="h-full w-full object-cover" onError={() => setNoCover(true)} />}
          </div>
          <div className="w-full text-center">
            <p className="text-lg font-semibold break-words text-slate-50">{title}</p>
            {by && <p className="text-slate-300">{by}</p>}
            <p className="mt-1 text-sm break-words text-sky-300">{chapters[n].title}</p>
          </div>
          <audio
            ref={audio}
            src={rawUrl(file.disk, `${file.path}/${tracks[n].path}`)}
            controls
            autoPlay
            className="w-full"
            onError={() => setBroken(true)}
            onLoadedMetadata={(e) => {
              e.currentTarget.playbackRate = speed
              if (now.from > 0) e.currentTarget.currentTime = now.from / scale()
            }}
            onTimeUpdate={(e) => {
              const el = e.currentTarget
              // Still at the start, before going to its place.
              if (el.readyState < HTMLMediaElement.HAVE_CURRENT_DATA || el.seeking) return
              // Its last moment isn't yet the next chapter.
              const t = chapters[n].start + Math.min(el.currentTime * scale(), Math.max(0, tracks[n].seconds - 0.2))
              setTime(t)
              if (Date.now() - latest.current.saved >= EVERY) keep(t)
            }}
            onPause={() => keep(timeRef.current)}
            onEnded={() => {
              if (n + 1 < chapters.length) {
                setTime(chapters[n + 1].start)
                keep(chapters[n + 1].start)
                setNow({ n: n + 1, from: 0 })
              } else {
                setTime(total)
                keep(total)
              }
            }}
          />
          {broken && (
            <p role="alert" className="text-center text-sm text-amber-300">
              This part can’t be played.{' '}
              {n + 1 < chapters.length && (
                <button className="text-sky-400 hover:underline" onClick={() => chapter(n + 1)}>
                  Go to the next
                </button>
              )}
            </p>
          )}
          {/* On a phone more would not fit; the list has them all. */}
          {chapters.length <= 40 && <ChapterBar chapters={chapters} duration={total} time={time} onSeek={seek} />}
          <p className="-mt-2 text-xs text-slate-400 tabular-nums">
            {clock(time)} of {clock(total)}
          </p>
          {carried !== null && (
            <p className="flex items-center gap-2 rounded-full bg-slate-800/90 px-3 py-1 text-xs text-slate-200">
              Carried on from {clock(carried)}
              <button onClick={() => seek(0)} className="text-sky-400 hover:underline">
                Start over
              </button>
            </p>
          )}
          <div className="flex flex-wrap items-center justify-center gap-1 sm:gap-2">
            <button aria-label="Previous chapter" title="Previous chapter" className={btn} onClick={back}>
              <SkipBack className="h-6 w-6" />
            </button>
            <button aria-label="Back 30 seconds" title="Back 30 seconds" className={btn} onClick={() => seek(time - 30)}>
              <Rewind className="h-5 w-5" />
            </button>
            <button aria-label="Forward 30 seconds" title="Forward 30 seconds" className={btn} onClick={() => seek(time + 30)}>
              <FastForward className="h-5 w-5" />
            </button>
            <button aria-label="Next chapter" title="Next chapter" className={btn} disabled={n + 1 >= chapters.length} onClick={() => chapter(n + 1)}>
              <SkipForward className="h-6 w-6" />
            </button>
            {place?.marks && (
              <button
                aria-label="Bookmark this moment"
                title="Bookmark this moment"
                className={btn}
                onClick={async () => {
                  if (await bookmarks.add({ at: Math.floor(time), frac: 0, label: chapters[n].title })) setPanel('bookmarks')
                }}
              >
                <Bookmark className="h-5 w-5" />
              </button>
            )}
            <SpeedControl speed={speed} onChange={setSpeed} />
            <SleepMenu chapters={chapters.length > 1} trackLabel="the book" left={sleepLeft} />
          </div>
        </div>
        <div className="flex min-h-64 flex-col rounded-xl bg-slate-900/70 md:h-[min(32rem,80%)] md:w-1/2">
          <div className="flex gap-1 border-b border-slate-800 p-1 text-sm" role="tablist">
            {(['chapters', 'bookmarks'] as const).map((p) => {
              const Icon = p === 'chapters' ? ListOrdered : Bookmark
              if (p === 'bookmarks' && !place?.marks) return null
              return (
                <button key={p} role="tab" aria-selected={panel === p} onClick={() => setPanel(p)} className={cx('flex items-center gap-1.5 rounded-md px-3 py-1', panel === p ? 'bg-slate-800 text-slate-50' : 'text-slate-400')}>
                  <Icon className="h-4 w-4" /> {p === 'chapters' ? 'Chapters' : 'Bookmarks'}
                </button>
              )
            })}
          </div>
          {panel === 'chapters' ? <ChapterList chapters={chapters} time={time} onSeek={seek} className="flex-1" /> : <BookmarkList bookmarks={bookmarks} where={(m) => clock(m.at)} onGo={(m) => seek(m.at)} className="min-h-0 flex-1 overflow-y-auto p-1" />}
        </div>
      </div>
    </div>
  )
}
