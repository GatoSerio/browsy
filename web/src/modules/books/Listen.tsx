import { useEffect, useMemo, useRef, useState } from 'react'
import { Bookmark, ListOrdered, Play, X } from 'lucide-react'
import { rawUrl, type Chapter } from '../../api'
import { BookmarkList, useBookmarks } from '../../components/Bookmarks'
import FileIcon from '../../components/FileIcon'
import { ChapterBar, ChapterList, SleepMenu, SpeedControl, useSleepLeft } from '../../components/MediaExtras'
import { BackButton, NextButton, PlayPause, SeekBar, SkipButton, VolumeControl } from '../../components/PlayerControls'
import { Button, IconButton, cx } from '../../components/ui'
import { hours } from '../../lib/format'
import { openLayer } from '../../lib/layers'
import { loadPlace, type PlaceKeeper } from '../../lib/place'
import { chapterAt, loadSpeed } from '../../lib/playback'
import { bookTime, nowPlaying, play, resume, seekBook, setSpeed, usePlayer, usePlayerTime, watching, type Track } from '../../lib/player'
import { playerKey } from '../../lib/playerKeys'
import { clock } from '../../lib/subtitles'
import { useTitle } from '../../lib/useTitle'
import { fileCover, type BookFile } from './api'

const stem = (p: string) => p.slice(p.lastIndexOf('/') + 1).replace(/\.[^.]*$/, '')

// Plays an audiobook that is a folder of MP3s: one after the other, as the
// chapters of one long recording, in the player that goes on in the bar.
// Places are seconds from its start.
export default function Listen({ file, title, by, place, page, onClose }: { file: BookFile; title: string; by: string; place?: PlaceKeeper; page?: string; onClose: () => void }) {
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
  const cover = fileCover(file, true)
  const [noCover, setNoCover] = useState(false)

  // Browsy's own player plays it, so it goes on after leaving.
  const player = usePlayer()
  usePlayerTime()
  const mine = nowPlaying(player)?.part?.book === key
  const [left, setLeft] = useState(() => {
    const at = loadPlace(key, place)?.at ?? 0
    return at < total - 5 ? at : 0
  })
  const time = mine ? bookTime() : left // where it was, once something else plays
  const n = Math.max(0, chapterAt(chapters, time))
  const [carried, setCarried] = useState(!mine && left > 5 ? left : null)
  const begin = (at: number) => {
    const i = Math.max(0, chapterAt(chapters, at))
    play(
      tracks.map((t, j): Track => {
        const src = rawUrl(file.disk, `${file.path}/${t.path}`)
        return { key: src, src, title: chapters[j].title, artist: by, album: title, cover: fileCover(file), length: t.seconds, spoken: true, page, part: { book: key, start: chapters[j].start, total, place } }
      }),
      { at: i, from: Math.max(0, at - chapters[i].start), source: { id: `book:${key}` }, shuffle: false },
    )
  }
  useEffect(watching, [])
  useEffect(() => {
    if (nowPlaying()?.part?.book === key) resume()
    else begin(left)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])
  const latest = useRef(time)
  useEffect(() => {
    if (mine) latest.current = time
  })
  useEffect(() => {
    if (!mine) setLeft(latest.current)
  }, [mine])
  const seek = (t: number) => {
    setCarried(null)
    if (!mine) return begin(Math.max(0, Math.min(t, total - 1)))
    seekBook(t)
    resume()
  }
  const broken = mine && player.failed === nowPlaying(player)?.key
  const [speed, setSpeedShown] = useState(loadSpeed)
  const [panel, setPanel] = useState<'chapters' | 'bookmarks'>('chapters')
  const bookmarks = useBookmarks(place?.marks)
  const sleepLeft = useSleepLeft()
  useTitle(title)
  useEffect(() => {
    const t = setTimeout(() => setCarried(null), 10_000)
    return () => clearTimeout(t)
  }, [])

  const box = useRef<HTMLDivElement>(null)
  const closeRef = useRef(onClose)
  closeRef.current = onClose
  useEffect(() => {
    const layer = openLayer()
    box.current?.focus()
    const onKey = (e: KeyboardEvent) => {
      if (!layer.isTop()) return
      if (e.key === 'Escape') closeRef.current()
      else playerKey(e)
    }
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
    <div ref={box} role="dialog" aria-modal="true" aria-label={title} tabIndex={-1} className="enter-rise fixed inset-0 z-50 flex flex-col bg-black outline-none">
      <header className="keep-dark flex items-center gap-1 bg-black/80 px-2 pt-[env(safe-area-inset-top)] text-slate-100">
        <IconButton label="Close" onClick={onClose}>
          <X className="h-5 w-5" />
        </IconButton>
        <div className="min-w-0 flex-1 px-1">
          <p className="truncate text-sm font-medium">{title}</p>
          <p className="text-xs text-slate-400">
            {n + 1} of {tracks.length} · {hours(Math.max(0, chapters[n].end! - time) / speed)} left here, {hours(Math.max(0, total - time) / speed)} in all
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
          {broken && (
            <p role="alert" className="text-center text-sm text-amber-300">
              This part can’t be played.{' '}
              {n + 1 < chapters.length && (
                <button className="text-sky-400 hover:underline" onClick={() => seek(chapters[n + 1].start)}>
                  Go to the next
                </button>
              )}
            </p>
          )}
          {mine && <SeekBar className="w-full" />}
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
            {mine ? (
              <>
                <BackButton />
                <SkipButton by={-30} />
                <PlayPause />
                <SkipButton by={30} />
                <NextButton />
              </>
            ) : (
              <Button variant="primary" onClick={() => begin(left)}>
                <Play className="h-5 w-5 fill-current" /> Go on listening
              </Button>
            )}
          </div>
          <div className="flex flex-wrap items-center justify-center gap-1 sm:gap-2">
            <VolumeControl />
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
            <SpeedControl
              speed={speed}
              onChange={(v) => {
                setSpeedShown(v)
                setSpeed(v)
              }}
            />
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
