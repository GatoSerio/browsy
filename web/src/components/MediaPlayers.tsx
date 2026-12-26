import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Bookmark, ListMusic, ListOrdered, MicVocal, Repeat, Repeat1, Shuffle, SkipBack, SkipForward } from 'lucide-react'
import type { Entry, FileSource, MusicInfo } from '../api'
import { decodeText } from '../lib/csv'
import { joinPath, kindOf } from '../lib/format'
import type { PlaceKeeper } from '../lib/place'
import { clock, currentLine, lyricsFor, parseLRC, subtitlesFor, toVTT } from '../lib/subtitles'
import { BookmarkList, useBookmarks } from './Bookmarks'
import FileIcon from './FileIcon'
import { ChapterBar, ChapterList, SleepMenu, SpeedControl, chapterAt, loadSpeed, setSleep, useChapters, useQuietAfter, useSleep, useSleepTimer } from './MediaExtras'
import { cx } from './ui'

const stem = (name: string) => name.replace(/\.[^.]+$/, '')

export function useMusicTags(url: string, enabled = true) {
  return useQuery({
    queryKey: ['tags', url],
    queryFn: async () => {
      const r = await fetch(url)
      if (!r.ok) throw new Error(String(r.status))
      return (await r.json()) as MusicInfo
    },
    staleTime: 5 * 60_000,
    enabled,
  })
}

// ---- Carrying on where you stopped (long videos, audiobooks, podcasts) ----

const RESUME_KEY = 'browsy.resume'
const loadResume = (): Record<string, number | { at: number; t: number }> => {
  try {
    return JSON.parse(localStorage.getItem(RESUME_KEY) || '{}')
  } catch {
    return {}
  }
}
function saveResume(key: string, t: number | null) {
  const all = loadResume()
  delete all[key]
  if (t !== null) all[key] = { at: t, t: Date.now() }
  // The 100 most recent.
  const keys = Object.keys(all)
  for (const k of keys.slice(0, Math.max(0, keys.length - 100))) delete all[k]
  localStorage.setItem(RESUME_KEY, JSON.stringify(all))
}

function useResume(ref: React.RefObject<HTMLMediaElement | null>, key: string, minLength: number, place?: PlaceKeeper) {
  const [resumed, setResumed] = useState<number | null>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    let last = 0
    const onMeta = () => {
      if (!(el.duration >= minLength)) return
      // The later of what this browser and the place's keeper have.
      const here = loadResume()[key]
      const [at, when] = typeof here === 'object' ? [here.at, here.t] : [here, 0]
      const t = place?.start && place.start.updated >= when ? place.start.at : at
      if (t > 30 && t < el.duration - 30) {
        el.currentTime = t
        setResumed(t)
        setTimeout(() => setResumed(null), 10_000)
      }
    }
    const keep = () => {
      if (!(el.duration >= minLength) || !el.currentTime) return
      last = Date.now()
      const at = Math.floor(el.currentTime)
      const ending = el.currentTime > el.duration - 30
      saveResume(key, ending || at < 30 ? null : at)
      if (ending || at >= 30) place?.save({ at, progress: Math.min(1, el.currentTime / el.duration), finished: ending })
    }
    const onTime = () => {
      if (Date.now() - last >= 5000) keep()
    }
    const onEnd = () => {
      saveResume(key, null)
      place?.save({ at: Math.floor(el.duration), progress: 1, finished: true })
    }
    el.addEventListener('loadedmetadata', onMeta)
    el.addEventListener('timeupdate', onTime)
    el.addEventListener('pause', keep)
    el.addEventListener('ended', onEnd)
    // Already known (from the browser's cache) before this ran.
    if (el.readyState >= HTMLMediaElement.HAVE_METADATA) onMeta()
    return () => {
      el.removeEventListener('loadedmetadata', onMeta)
      el.removeEventListener('timeupdate', onTime)
      el.removeEventListener('pause', keep)
      el.removeEventListener('ended', onEnd)
    }
  }, [ref, key, minLength, place])
  return [resumed, () => setResumed(null)] as const
}

function ResumedNote({ at, onRestart }: { at: number; onRestart: () => void }) {
  return (
    <p className="flex items-center gap-2 rounded-full bg-slate-800/90 px-3 py-1 text-xs text-slate-200">
      Carried on from {clock(at)}
      <button onClick={onRestart} className="text-sky-400 hover:underline">
        Start over
      </button>
    </p>
  )
}

// ---- Music ----

type Repeat = 'off' | 'all' | 'one'
type Prefs = { shuffle: boolean; repeat: Repeat }
const PREFS_KEY = 'browsy.player'
const loadPrefs = (): Prefs => {
  try {
    return { shuffle: false, repeat: 'off', ...JSON.parse(localStorage.getItem(PREFS_KEY) || '{}') }
  } catch {
    return { shuffle: false, repeat: 'off' }
  }
}

// Songs played in shuffle, so Back goes to the one before. It outlives the
// player, which is made afresh for each song.
const played: string[] = []

const COVER_NAMES = /^(cover|folder|front|album|albumart)\.(jpe?g|png|webp)$/i

export function AudioPlayer({
  source,
  dir,
  files,
  file,
  place,
  onNavigate,
  onFailed,
}: {
  source: FileSource
  dir: string
  files: Entry[]
  file: Entry
  place?: PlaceKeeper
  onNavigate: (name: string) => void
  onFailed: () => void
}) {
  const path = joinPath(dir, file.name)
  const url = source.raw(path)
  const audio = useRef<HTMLAudioElement>(null)
  useQuietAfter(audio)
  const tagsQ = useMusicTags(source.tags(path))
  const tags = tagsQ.data
  const [prefs, setPrefs] = useState(loadPrefs)
  const [panelPick, setPanel] = useState<'queue' | 'lyrics' | 'chapters' | 'bookmarks' | null>(null)
  const [time, setTime] = useState(0)
  const [duration, setDuration] = useState(0)
  const [resumed, clearResumed] = useResume(audio, url, place ? 90 : 20 * 60, place)
  // Audiobooks: chapters, speed and a sleep timer.
  const chapters = useChapters(source.chapters(path), file.name)
  const chapter = chapterAt(chapters, time)
  const [speed, setSpeed] = useState(loadSpeed)
  const sleep = useSleep()
  const sleepLeft = useSleepTimer(audio, time, chapters)
  useEffect(() => {
    const el = audio.current
    if (!el) return
    el.defaultPlaybackRate = speed
    el.playbackRate = speed
  }, [speed, url])
  const queue = useMemo(() => files.filter((f) => kindOf(f.name) === 'audio'), [files])
  const pos = queue.findIndex((f) => f.name === file.name)
  const folderCover = files.find((f) => COVER_NAMES.test(f.name))
  const [coverTry, setCover] = useState(0) // 0 the song's own, 1 the folder's, 2 none
  const cover = coverTry === 0 && tags && !tags.picture ? (folderCover ? 1 : 2) : coverTry

  const names = useMemo(() => files.map((f) => f.name), [files])
  const lrcName = lyricsFor(file.name, names)
  const lrc = useQuery({
    queryKey: ['lrc', source.raw(joinPath(dir, lrcName ?? ''))],
    queryFn: async () => {
      const r = await fetch(source.raw(joinPath(dir, lrcName!)))
      return parseLRC(decodeText(await r.arrayBuffer(), false).text)
    },
    enabled: !!lrcName,
    staleTime: 60_000,
  }).data
  const synced = lrc && lrc.some((l) => l.time > 0) ? lrc : undefined
  const plainLyrics = !synced ? (lrc?.map((l) => l.text).join('\n') || tags?.lyrics) : undefined
  const hasLyrics = !!(synced?.length || plainLyrics)
  const bookmarks = useBookmarks(place?.marks)
  const panels = [chapters.length > 1 && 'chapters', !!place?.marks && 'bookmarks', queue.length > 1 && 'queue', hasLyrics && 'lyrics'].filter((p) => !!p) as ('queue' | 'lyrics' | 'chapters' | 'bookmarks')[]
  const panel = panelPick && panels.includes(panelPick) ? panelPick : panels[0]
  const seek = (t: number) => {
    if (audio.current) audio.current.currentTime = t
  }
  const what = place || /\.m4b$/i.test(file.name) ? 'the book' : duration > 20 * 60 ? 'this file' : 'the song'

  const setPref = (p: Partial<Prefs>) =>
    setPrefs((old) => {
      const next = { ...old, ...p }
      localStorage.setItem(PREFS_KEY, JSON.stringify(next))
      return next
    })

  const nextName = (auto: boolean): string | null => {
    if (queue.length < 2) return null
    if (prefs.shuffle) {
      const others = queue.filter((f) => f.name !== file.name)
      return others[Math.floor(Math.random() * others.length)].name
    }
    if (pos + 1 < queue.length) return queue[pos + 1].name
    return !auto || prefs.repeat === 'all' ? queue[0].name : null
  }
  const go = (name: string | null) => {
    if (!name) return
    if (prefs.shuffle) played.push(file.name)
    onNavigate(name)
  }
  const next = (auto = false) => go(nextName(auto))
  const back = () => {
    const el = audio.current
    if (el && el.currentTime > 3) {
      el.currentTime = 0
      return
    }
    if (prefs.shuffle && played.length) return onNavigate(played.pop()!)
    if (pos > 0) onNavigate(queue[pos - 1].name)
    else if (queue.length > 1) onNavigate(queue[queue.length - 1].name)
  }

  const title = tags?.title || stem(file.name)
  const artist = tags?.artist || tags?.albumArtist
  // Wait for the tags, which say whether the song has its own cover.
  const coverUrl = tagsQ.isPending ? null : cover === 0 ? source.thumb(path, 1600) : cover === 1 && folderCover ? source.raw(joinPath(dir, folderCover.name)) : null

  // The phone's lock screen and the keyboard's media keys.
  const nextRef = useRef(next)
  const backRef = useRef(back)
  nextRef.current = next
  backRef.current = back
  useEffect(() => {
    if (!('mediaSession' in navigator)) return
    const ms = navigator.mediaSession
    ms.metadata = new MediaMetadata({
      title,
      artist: artist ?? '',
      album: tags?.album ?? '',
      artwork: coverUrl ? [{ src: new URL(coverUrl, location.href).href }] : [],
    })
    ms.setActionHandler('nexttrack', queue.length > 1 ? () => nextRef.current() : null)
    ms.setActionHandler('previoustrack', () => backRef.current())
    return () => {
      ms.setActionHandler('nexttrack', null)
      ms.setActionHandler('previoustrack', null)
    }
  }, [title, artist, tags?.album, coverUrl, queue.length])

  const btn = (on: boolean) => cx('rounded-full p-2 transition', on ? 'bg-sky-600/20 text-sky-400' : 'text-slate-300 hover:bg-slate-800')

  return (
    <div className="flex h-full w-full max-w-5xl flex-col gap-6 overflow-y-auto p-4 md:flex-row md:items-center md:justify-center md:p-8">
      <div className="flex flex-col items-center gap-4 md:w-1/2">
        <div className="flex aspect-square w-full max-w-[min(20rem,40dvh)] items-center justify-center overflow-hidden rounded-xl bg-slate-900 shadow-2xl">
          {tagsQ.isPending ? null : coverUrl ? (
            <img key={coverUrl} src={coverUrl} alt="" className="h-full w-full object-cover" onError={() => setCover(cover === 0 && folderCover ? 1 : 2)} />
          ) : (
            <FileIcon kind="audio" className="h-24 w-24" />
          )}
        </div>
        <div className="w-full text-center">
          <p className="text-lg font-semibold break-words text-slate-50">{title}</p>
          {artist && <p className="text-slate-300">{artist}</p>}
          {tags?.album && (
            <p className="text-sm text-slate-400">
              {tags.album}
              {tags.year && ` · ${tags.year}`}
            </p>
          )}
          {chapter >= 0 && (
            <p className="mt-1 text-sm text-sky-300">
              <span className="text-slate-500">
                Chapter {chapter + 1} of {chapters.length} ·{' '}
              </span>
              {chapters[chapter].title}
            </p>
          )}
        </div>
        <audio
          ref={audio}
          src={url}
          controls
          autoPlay
          loop={prefs.repeat === 'one'}
          onError={onFailed}
          onEnded={() => {
            if (sleep && 'endOf' in sleep && sleep.endOf === 'track') setSleep(null)
            else next(true)
          }}
          onTimeUpdate={(e) => setTime(e.currentTarget.currentTime)}
          onDurationChange={(e) => setDuration(e.currentTarget.duration || 0)}
          onLoadedMetadata={(e) => (e.currentTarget.playbackRate = speed)}
          className="w-full"
        />
        {chapters.length > 1 && <ChapterBar chapters={chapters} duration={duration} time={time} onSeek={seek} />}
        {resumed !== null && (
          <ResumedNote
            at={resumed}
            onRestart={() => {
              if (audio.current) audio.current.currentTime = 0
              clearResumed()
            }}
          />
        )}
        <div className="flex items-center gap-2">
          <button aria-label="Shuffle" aria-pressed={prefs.shuffle} title="Shuffle" className={btn(prefs.shuffle)} onClick={() => setPref({ shuffle: !prefs.shuffle })}>
            <Shuffle className="h-5 w-5" />
          </button>
          <button aria-label="Previous song" title="Previous" className={btn(false)} onClick={back}>
            <SkipBack className="h-6 w-6" />
          </button>
          <button aria-label="Next song" title="Next" className={btn(false)} disabled={queue.length < 2} onClick={() => next()}>
            <SkipForward className="h-6 w-6" />
          </button>
          <button
            aria-label={`Repeat: ${prefs.repeat === 'off' ? 'off' : prefs.repeat === 'all' ? 'the folder' : 'this song'}`}
            title={prefs.repeat === 'off' ? 'Repeat' : prefs.repeat === 'all' ? 'Repeating the folder' : 'Repeating this song'}
            className={btn(prefs.repeat !== 'off')}
            onClick={() => setPref({ repeat: prefs.repeat === 'off' ? 'all' : prefs.repeat === 'all' ? 'one' : 'off' })}
          >
            {prefs.repeat === 'one' ? <Repeat1 className="h-5 w-5" /> : <Repeat className="h-5 w-5" />}
          </button>
          {place?.marks && (
            <button
              aria-label="Bookmark this moment"
              title="Bookmark this moment"
              className={btn(false)}
              onClick={async () => {
                const t = Math.floor(audio.current?.currentTime ?? 0)
                if (await bookmarks.add({ at: t, frac: 0, label: chapter >= 0 ? chapters[chapter].title : title })) setPanel('bookmarks')
              }}
            >
              <Bookmark className="h-5 w-5" />
            </button>
          )}
          <SpeedControl speed={speed} onChange={setSpeed} />
          <SleepMenu chapters={chapters.length > 1} trackLabel={what} left={sleepLeft} />
        </div>
      </div>

      {panel && (
        <div className="flex min-h-64 flex-col rounded-xl bg-slate-900/70 md:h-[min(32rem,80%)] md:w-1/2">
          <div className="flex gap-1 border-b border-slate-800 p-1 text-sm" role="tablist">
            {panels.map((p) => {
              const [Icon, label] = p === 'chapters' ? [ListOrdered, 'Chapters'] : p === 'bookmarks' ? [Bookmark, 'Bookmarks'] : p === 'queue' ? [ListMusic, 'This folder'] : [MicVocal, 'Lyrics']
              return (
                <button key={p} role="tab" aria-selected={panel === p} onClick={() => setPanel(p)} className={cx('flex items-center gap-1.5 rounded-md px-3 py-1', panel === p ? 'bg-slate-800 text-slate-50' : 'text-slate-400')}>
                  <Icon className="h-4 w-4" /> {label}
                </button>
              )
            })}
          </div>
          {panel === 'chapters' ? (
            <ChapterList chapters={chapters} time={time} onSeek={seek} className="flex-1" />
          ) : panel === 'bookmarks' ? (
            <BookmarkList
              bookmarks={bookmarks}
              where={(m) => clock(m.at)}
              onGo={(m) => {
                seek(m.at)
                audio.current?.play().catch(() => {})
              }}
              className="min-h-0 flex-1 overflow-y-auto p-1"
            />
          ) : panel === 'lyrics' ? (
            <Lyrics synced={synced} plain={plainLyrics} time={time} onSeek={seek} />
          ) : (
            <ol className="min-h-0 flex-1 overflow-y-auto p-1">
              {queue.map((f, i) => (
                <QueueRow key={f.name} n={i + 1} file={f} current={f.name === file.name} tagsUrl={source.tags(joinPath(dir, f.name))} onPlay={() => onNavigate(f.name)} />
              ))}
            </ol>
          )}
        </div>
      )}
    </div>
  )
}

function QueueRow({ n, file, current, tagsUrl, onPlay }: { n: number; file: Entry; current: boolean; tagsUrl: string; onPlay: () => void }) {
  const ref = useRef<HTMLLIElement>(null)
  const [seen, setSeen] = useState(false)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    if (current) el.scrollIntoView({ block: 'nearest' })
    const io = new IntersectionObserver(([e]) => e.isIntersecting && setSeen(true))
    io.observe(el)
    return () => io.disconnect()
  }, [current])
  const t = useMusicTags(tagsUrl, seen).data
  return (
    <li ref={ref}>
      <button onClick={onPlay} aria-current={current || undefined} className={cx('flex w-full items-center gap-3 rounded-md px-2 py-1.5 text-left text-sm', current ? 'bg-sky-600/20 text-sky-300' : 'text-slate-200 hover:bg-slate-800')}>
        <span className="w-6 shrink-0 text-right text-xs text-slate-500 tabular-nums">{t?.track || n}</span>
        <span className="min-w-0 flex-1">
          <span className="block truncate">{t?.title || stem(file.name)}</span>
          {t?.artist && <span className="block truncate text-xs text-slate-400">{t.artist}</span>}
        </span>
        {t?.duration ? <span className="text-xs text-slate-500 tabular-nums">{clock(t.duration)}</span> : null}
      </button>
    </li>
  )
}

function Lyrics({ synced, plain, time, onSeek }: { synced?: { time: number; text: string }[]; plain?: string; time: number; onSeek: (t: number) => void }) {
  const box = useRef<HTMLDivElement>(null)
  const at = synced ? currentLine(synced, time) : -1
  useEffect(() => {
    const el = box.current?.querySelector<HTMLElement>('[data-current]')
    el?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [at])
  if (!synced) return <div className="min-h-0 flex-1 overflow-y-auto p-4 text-center leading-relaxed whitespace-pre-line text-slate-200">{plain}</div>
  return (
    <div ref={box} className="min-h-0 flex-1 overflow-y-auto p-4 text-center">
      {synced.map((l, i) => (
        <button
          key={i}
          data-current={i === at || undefined}
          onClick={() => onSeek(l.time)}
          className={cx('block w-full py-1 text-lg leading-snug transition', i === at ? 'font-semibold text-slate-50' : i < at ? 'text-slate-500' : 'text-slate-400 hover:text-slate-200')}
        >
          {l.text || '♪'}
        </button>
      ))}
    </div>
  )
}

// The details of a song, for the Details panel.
export function MusicDetails({ url, className }: { url: string; className?: string }) {
  const t = useMusicTags(url).data
  if (!t || !(t.codec || t.title)) return null
  const rows: [string, React.ReactNode][] = []
  if (t.title) rows.push(['Title', t.title])
  if (t.artist) rows.push(['Artist', t.artist])
  if (t.album) rows.push(['Album', [t.album, t.albumArtist && t.albumArtist !== t.artist && ` (${t.albumArtist})`]])
  if (t.track) rows.push(['Track', [t.track, t.trackTotal && ` of ${t.trackTotal}`, t.disc && (t.discTotal ?? 0) > 1 && ` · disc ${t.disc} of ${t.discTotal}`]])
  if (t.year) rows.push(['Year', t.year])
  if (t.genre) rows.push(['Genre', t.genre])
  if (t.composer) rows.push(['Composer', t.composer])
  if (t.duration) rows.push(['Length', clock(t.duration)])
  const quality = [
    t.codec,
    t.bitrate && `${t.bitrate} kbit/s`,
    t.sampleRate && `${+(t.sampleRate / 1000).toFixed(1)} kHz`,
    t.bits && `${t.bits}-bit`,
    t.channels && (t.channels === 1 ? 'mono' : t.channels === 2 ? 'stereo' : `${t.channels} channels`),
  ].filter(Boolean)
  if (quality.length) rows.push(['Audio', quality.join(' · ')])
  if (t.comment) rows.push(['Comment', t.comment])
  return (
    <dl className={cx('grid grid-cols-[auto_1fr] gap-x-4 gap-y-1', className)}>
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-slate-400">{k}</dt>
          <dd className="break-words">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

// ---- Video, with the subtitles next to it ----

export function VideoPlayer({ source, dir, files, file, poster, onFailed }: { source: FileSource; dir: string; files: Entry[]; file: Entry; poster: string; onFailed: () => void }) {
  const url = source.raw(joinPath(dir, file.name))
  const video = useRef<HTMLVideoElement>(null)
  useQuietAfter(video)
  const [resumed, clearResumed] = useResume(video, url, 10 * 60)
  const chapters = useChapters(source.chapters(joinPath(dir, file.name)), file.name)
  const [time, setTime] = useState(0)
  const [duration, setDuration] = useState(0)
  const [showChapters, setShowChapters] = useState(false)
  const chapter = chapterAt(chapters, time)
  const seek = (t: number) => {
    if (video.current) video.current.currentTime = t
  }
  const subs = useMemo(() => subtitlesFor(file.name, files.map((f) => f.name)), [file.name, files])
  const [tracks, setTracks] = useState<{ src: string; label: string; lang?: string; on: boolean }[]>([])

  useEffect(() => {
    if (!subs.length) return
    let live = true
    const made: string[] = []
    const want = (navigator.language || 'en').slice(0, 2).toLowerCase()
    Promise.all(
      subs.map(async (s) => {
        try {
          const r = await fetch(source.raw(joinPath(dir, s.name)))
          if (!r.ok) return null
          const vtt = toVTT(s.name, decodeText(await r.arrayBuffer(), false).text)
          const src = URL.createObjectURL(new Blob([vtt], { type: 'text/vtt' }))
          made.push(src)
          return { src, label: s.label, lang: s.lang, forced: s.forced }
        } catch {
          return null
        }
      }),
    ).then((list) => {
      if (!live) return
      const ok = list.filter((t) => t !== null)
      // Shown from the start: subtitles in the reader's language (forced ones
      // first), or the only ones there are when they don't say a language.
      let on = ok.findIndex((t) => t.forced && t.lang?.slice(0, 2).toLowerCase() === want)
      if (on < 0) on = ok.findIndex((t) => t.lang?.slice(0, 2).toLowerCase() === want)
      if (on < 0 && ok.length === 1 && !ok[0].lang) on = 0
      setTracks(ok.map((t, i) => ({ src: t.src, label: t.label, lang: t.lang, on: i === on })))
    })
    return () => {
      live = false
      made.forEach((u) => URL.revokeObjectURL(u))
    }
  }, [subs, source, dir])

  // Tracks added after the video started need to be switched on by hand.
  useEffect(() => {
    const el = video.current
    if (!el) return
    const id = setTimeout(() => {
      Array.from(el.textTracks).forEach((tt, i) => (tt.mode = tracks[i]?.on ? 'showing' : 'disabled'))
    })
    return () => clearTimeout(id)
  }, [tracks])

  return (
    <div className="relative flex h-full w-full flex-col items-center justify-center">
      <video
        ref={video}
        src={url}
        poster={poster}
        controls
        autoPlay
        playsInline
        onError={onFailed}
        onTimeUpdate={(e) => chapters.length && setTime(e.currentTarget.currentTime)}
        onDurationChange={(e) => setDuration(e.currentTarget.duration || 0)}
        className={chapters.length > 1 ? 'min-h-0 max-w-full flex-1' : 'max-h-full max-w-full'}
      >
        {tracks.map((t) => (
          <track key={t.src} kind="subtitles" src={t.src} label={t.label} srcLang={t.lang} default={t.on} />
        ))}
      </video>
      {chapters.length > 1 && (
        <div className="w-full max-w-5xl shrink-0 px-3 pt-2 pb-[max(0.5rem,env(safe-area-inset-bottom))]">
          <ChapterBar chapters={chapters} duration={duration} time={time} onSeek={seek} />
          <div className="mt-1.5 flex items-center gap-2 text-sm">
            <p className="min-w-0 flex-1 truncate text-slate-200">
              {chapter >= 0 && (
                <>
                  <span className="text-slate-500">
                    Chapter {chapter + 1} of {chapters.length} ·{' '}
                  </span>
                  {chapters[chapter].title}
                </>
              )}
            </p>
            <button aria-expanded={showChapters} onClick={() => setShowChapters(!showChapters)} className={cx('flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1', showChapters ? 'bg-slate-800 text-slate-50' : 'text-slate-300 hover:bg-slate-800')}>
              <ListOrdered className="h-4 w-4" /> Chapters
            </button>
          </div>
        </div>
      )}
      {showChapters && chapters.length > 1 && (
        <div className="absolute top-2 right-2 bottom-20 z-10 flex w-72 max-w-[calc(100%-1rem)] flex-col rounded-xl border border-slate-800 bg-slate-950/95 shadow-xl">
          <p className="border-b border-slate-800 px-3 py-2 text-sm font-medium text-slate-50">Chapters</p>
          <ChapterList
            chapters={chapters}
            time={time}
            onSeek={(t) => {
              seek(t)
              video.current?.play().catch(() => {})
              if (window.innerWidth < 640) setShowChapters(false) // out of the film's way on phones
            }}
            className="flex-1"
          />
        </div>
      )}
      {resumed !== null && (
        <div className="absolute top-3 left-1/2 -translate-x-1/2">
          <ResumedNote
            at={resumed}
            onRestart={() => {
              if (video.current) video.current.currentTime = 0
              clearResumed()
            }}
          />
        </div>
      )}
    </div>
  )
}
