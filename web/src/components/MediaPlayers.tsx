import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Bookmark, ListMusic, ListOrdered, MicVocal } from 'lucide-react'
import type { Entry, FileSource, MusicInfo } from '../api'
import { decodeText } from '../lib/csv'
import { hours, joinPath, kindOf } from '../lib/format'
import { glide } from '../lib/motion'
import type { PlaceKeeper } from '../lib/place'
import { chapterAt, loadSpeed } from '../lib/playback'
import { leaveAt, nowPlaying, play, playerState, resume, resumeAt, saveResume, seek, setChapters, setSpeed, startOver, usePlayer, usePlayerTime, watching, type Track } from '../lib/player'
import { clock, currentLine, lyricsFor, parseLRC, subtitlesFor, toVTT } from '../lib/subtitles'
import { BookmarkList, useBookmarks } from './Bookmarks'
import FileIcon from './FileIcon'
import { ChapterBar, ChapterList, SleepMenu, SpeedControl, useChapters, useQuietAfter, useSleepLeft } from './MediaExtras'
import { PlayButtons, SeekBar, VolumeControl } from './PlayerControls'
import { SoundButtons, Visual } from './Visual'
import { useVisual } from '../lib/visual'
import { cx } from './ui'
import Choice from './Choice'
import { digits, tr } from '../lib/i18n'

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

function useResume(ref: React.RefObject<HTMLMediaElement | null>, key: string, minLength: number) {
  const [resumed, setResumed] = useState<number | null>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    let last = 0
    const onMeta = () => {
      if (!(el.duration >= minLength)) return
      const t = resumeAt(key, el.duration)
      if (t !== null) {
        el.currentTime = t
        setResumed(t)
        setTimeout(() => setResumed(null), 10_000)
      }
    }
    const keep = () => {
      if (!(el.duration >= minLength) || !el.currentTime) return
      last = Date.now()
      leaveAt(key, el.currentTime, el.duration)
    }
    const onTime = () => {
      if (Date.now() - last >= 5000) keep()
    }
    const onEnd = () => saveResume(key, null)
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
  }, [ref, key, minLength])
  return [resumed, () => setResumed(null)] as const
}

function ResumedNote({ at, onRestart }: { at: number; onRestart: () => void }) {
  return (
    <p className="flex items-center gap-2 rounded-full bg-lift/90 px-3 py-1 text-side text-soft">
      {tr('Carried on from {time}', { time: clock(at) })}
      <button onClick={onRestart} className="text-accent hover:underline">
        {tr('Start over')}
      </button>
    </p>
  )
}

// ---- Music ----

const COVER_NAMES = /^(cover|folder|front|album|albumart)\.(jpe?g|png|webp)$/i

export function AudioPlayer({
  source,
  dir,
  files,
  file,
  place,
  page,
  onNavigate,
  onFailed,
}: {
  source: FileSource
  dir: string
  files: Entry[]
  file: Entry
  place?: PlaceKeeper
  page?: (name: string) => string | undefined
  onNavigate: (name: string) => void
  onFailed: () => void
}) {
  const path = joinPath(dir, file.name)
  const url = source.raw(path)
  const player = usePlayer()
  const { time, duration } = usePlayerTime()
  const tagsQ = useMusicTags(source.tags(path))
  const tags = tagsQ.data
  const [panelPick, setPanel] = useState<'queue' | 'lyrics' | 'chapters' | 'bookmarks' | null>(null)
  // Audiobooks: chapters, speed and a sleep timer.
  const chapters = useChapters(source.chapters(path), file.name)
  const chapter = chapterAt(chapters, time)
  const [visual, setVisual] = useVisual()
  const [speed, setSpeedShown] = useState(loadSpeed)
  const sleepLeft = useSleepLeft()
  useEffect(() => setChapters(url, chapters), [url, chapters])
  const queue = useMemo(() => files.filter((f) => kindOf(f.name) === 'audio'), [files])
  const folderCover = files.find((f) => COVER_NAMES.test(f.name))

  // The player is Browsy's own: what is opened here goes on after leaving.
  useEffect(watching, [])
  const names = useMemo(() => files.map((f) => f.name), [files])
  const show = useRef(onNavigate)
  show.current = onNavigate
  useEffect(() => {
    const spare = folderCover && source.raw(joinPath(dir, folderCover.name))
    const tracks = queue.map((f): Track => {
      const p = joinPath(dir, f.name)
      const src = source.raw(p)
      return { key: src, src, title: stem(f.name), cover: source.thumb(p, 600), spare, tags: source.tags(p), page: page?.(f.name), long: { min: place ? 90 : 20 * 60, place }, spoken: true }
    })
    play(tracks, { at: queue.findIndex((f) => f.name === file.name), source: { id: source.raw(dir) } })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [url, names.join('/')])
  // It went on to another by itself: that one is shown.
  const now = nowPlaying(player)?.key
  useEffect(() => {
    const on = nowPlaying(playerState())?.key
    const f = queue.find((x) => source.raw(joinPath(dir, x.name)) === on)
    if (f && f.name !== file.name) show.current(f.name)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [now])
  const failed = player.failed === url
  useEffect(() => {
    if (failed) onFailed()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [failed])
  const [coverTry, setCover] = useState(0) // 0 the song's own, 1 the folder's, 2 none
  const cover = coverTry === 0 && tags && !tags.picture ? (folderCover ? 1 : 2) : coverTry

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
  const what = place || /\.m4b$/i.test(file.name) ? tr('the book') : duration > 20 * 60 ? tr('this file') : tr('the song')

  const title = tags?.title || stem(file.name)
  const artist = tags?.artist || tags?.albumArtist
  // Wait for the tags, which say whether the song has its own cover.
  const coverUrl = tagsQ.isPending ? null : cover === 0 ? source.thumb(path, 1600) : cover === 1 && folderCover ? source.raw(joinPath(dir, folderCover.name)) : null

  const btn = (on: boolean) => cx('press rounded-full p-2', on ? 'bg-wash text-accent' : 'text-soft hover:bg-lift')

  return (
    <div className="flex h-full w-full max-w-5xl flex-col gap-6 overflow-y-auto p-4 md:flex-row md:items-center md:justify-center md:p-8">
      <div className="flex flex-col items-center gap-4 md:w-1/2">
        <div className="flex aspect-square w-full max-w-[min(20rem,40dvh)] items-center justify-center overflow-hidden rounded-card bg-raised shadow-2xl">
          {tagsQ.isPending ? null : coverUrl ? (
            <img key={coverUrl} src={coverUrl} alt="" className="h-full w-full object-cover" onError={() => setCover(cover === 0 && folderCover ? 1 : 2)} />
          ) : (
            <FileIcon kind="audio" className="h-24 w-24" />
          )}
        </div>
        <div className="w-full text-center">
          <p className="text-lg font-semibold break-words text-ink">{title}</p>
          {artist && <p className="text-soft">{artist}</p>}
          {tags?.album && (
            <p className="text-read text-faint">
              {tags.album}
              {tags.year && ` · ${tags.year}`}
            </p>
          )}
          {chapter >= 0 && (
            <p className="mt-1 text-read text-accent">
              <span className="text-faint">
                {tr('Chapter {chapter} of {n} ·', { chapter: chapter + 1, n: chapters.length })}{' '}
              </span>
              {chapters[chapter].title}
            </p>
          )}
        </div>
        {visual !== 'off' && <Visual kind={visual} className={cx('w-full max-w-xl shrink-0', visual === 'ring' ? 'h-40' : 'h-20')} />}
        <SeekBar className="w-full" />
        {chapters.length > 1 && <ChapterBar chapters={chapters} duration={duration} time={time} onSeek={seek} />}
        {place && duration > 0 && (
          <p className="-mt-2 text-side text-faint">
            {chapter >= 0 && tr('{time} left in this chapter, ', { time: hours(Math.max(0, (chapters[chapter + 1]?.start ?? duration) - time) / speed) })}
            {hours(Math.max(0, duration - time) / speed)} {chapter >= 0 ? tr('in the book') : tr('left')}
          </p>
        )}
        {player.resumed !== null && <ResumedNote at={player.resumed} onRestart={startOver} />}
        <div className="flex items-center gap-2">
          <PlayButtons again={tr('the folder')} />
        </div>
        <div className="flex items-center gap-2">
          {place?.marks && (
            <button
              aria-label={tr('Bookmark this moment')}
              title={tr('Bookmark this moment')}
              className={btn(false)}
              onClick={async () => {
                const t = Math.floor(time)
                if (await bookmarks.add({ at: t, frac: 0, label: chapter >= 0 ? chapters[chapter].title : title })) setPanel('bookmarks')
              }}
            >
              <Bookmark className="h-5 w-5" />
            </button>
          )}
          <VolumeControl />
          <SpeedControl
            speed={speed}
            onChange={(v) => {
              setSpeedShown(v)
              setSpeed(v)
            }}
          />
          <SleepMenu chapters={chapters.length > 1} trackLabel={what} left={sleepLeft} />
          <SoundButtons visual={visual} onVisual={setVisual} />
        </div>
      </div>

      {panel && (
        <div className="flex min-h-64 flex-col rounded-card bg-raised/70 md:h-[min(32rem,80%)] md:w-1/2">
          <div className="p-2">
            <Choice
              tabs
              label={tr('Beside the player')}
              value={panel}
              onChange={setPanel}
              options={panels.map((p) => {
                const [Icon, label] = p === 'chapters' ? [ListOrdered, tr('Chapters')] : p === 'bookmarks' ? [Bookmark, tr('Bookmarks')] : p === 'queue' ? [ListMusic, tr('This folder')] : [MicVocal, tr('Lyrics')]
                return [p, label, <Icon className="h-4 w-4" />] as const
              })}
            />
          </div>
          {panel === 'chapters' ? (
            <ChapterList chapters={chapters} time={time} onSeek={seek} className="flex-1" />
          ) : panel === 'bookmarks' ? (
            <BookmarkList
              bookmarks={bookmarks}
              where={(m) => clock(m.at)}
              onGo={(m) => {
                seek(m.at)
                resume()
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
      <button onClick={onPlay} aria-current={current || undefined} className={cx('flex w-full items-center gap-3 rounded-mark px-2 py-1.5 text-left text-read', current ? 'bg-wash text-accent' : 'text-soft hover:bg-lift')}>
        <span className="w-6 shrink-0 text-right text-side text-faint tabular-nums">{t?.track || n}</span>
        <span className="min-w-0 flex-1">
          <span className="block truncate">{t?.title || stem(file.name)}</span>
          {t?.artist && <span className="block truncate text-side text-faint">{t.artist}</span>}
        </span>
        {t?.duration ? <span className="text-side text-faint tabular-nums">{clock(t.duration)}</span> : null}
      </button>
    </li>
  )
}

export function Lyrics({ synced, plain, time, onSeek, big }: { synced?: { time: number; text: string }[]; plain?: string; time: number; onSeek: (t: number) => void; big?: boolean }) {
  const box = useRef<HTMLDivElement>(null)
  const at = synced ? currentLine(synced, time) : -1
  useEffect(() => {
    const el = box.current?.querySelector<HTMLElement>('[data-current]')
    el?.scrollIntoView({ block: 'center', behavior: glide() })
  }, [at])
  // Over the whole screen: large, and fading out at the top and bottom.
  const stage = 'w-full max-w-5xl [scrollbar-width:none] [mask-image:linear-gradient(transparent,black_25%,black_75%,transparent)]'
  if (!synced) return <div tabIndex={big ? 0 : undefined} className={cx('min-h-0 flex-1 overflow-y-auto text-center leading-relaxed whitespace-pre-line text-soft', big ? `${stage} py-[25dvh] text-2xl outline-none sm:text-3xl` : 'p-4')}>{plain}</div>
  return (
    <div ref={box} className={cx('min-h-0 flex-1 overflow-y-auto text-center', big ? `${stage} py-[40dvh]` : 'p-4')}>
      {synced.map((l, i) => (
        <button
          key={i}
          data-current={i === at || undefined}
          onClick={() => onSeek(l.time)}
          className={cx(
            'block w-full transition',
            big ? 'py-3 text-2xl leading-tight font-bold sm:text-5xl' : 'py-1 text-lg leading-snug',
            i === at ? 'font-semibold text-ink' : big ? 'text-white/40 hover:text-white/70' : 'text-faint hover:text-soft',
          )}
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
  if (t.title) rows.push([tr('Title'), t.title])
  if (t.artist) rows.push([tr('Artist'), t.artist])
  if (t.album) rows.push([tr('Album'), [t.album, t.albumArtist && t.albumArtist !== t.artist && ` (${t.albumArtist})`]])
  if (t.track) rows.push([tr('Track'), [t.track, t.trackTotal && tr(' of {total}', { total: t.trackTotal }), t.disc && (t.discTotal ?? 0) > 1 && tr(' · disc {disc} of {discTotal}', { disc: t.disc, discTotal: t.discTotal })]])
  if (t.year) rows.push([tr('Year'), t.year])
  if (t.genre) rows.push([tr('Genre'), t.genre])
  if (t.composer) rows.push([tr('Composer'), t.composer])
  if (t.duration) rows.push([tr('Length'), clock(t.duration)])
  const quality = [
    t.codec,
    t.bitrate && tr('{bitrate} kbit/s', { bitrate: t.bitrate }),
    t.sampleRate && `${digits(t.sampleRate / 1000, 1, 0)} kHz`,
    t.bits && `${t.bits}-bit`,
    t.channels && (t.channels === 1 ? tr('mono') : t.channels === 2 ? tr('stereo') : tr('{channels} channels', { channels: t.channels })),
  ].filter(Boolean)
  if (quality.length) rows.push([tr('Audio'), quality.join(' · ')])
  if (t.comment) rows.push([tr('Comment'), t.comment])
  return (
    <dl className={cx('grid grid-cols-[auto_1fr] gap-x-4 gap-y-1', className)}>
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-faint">{k}</dt>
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
          <div className="mt-1.5 flex items-center gap-2 text-read">
            <p className="min-w-0 flex-1 truncate text-soft">
              {chapter >= 0 && (
                <>
                  <span className="text-faint">
                    {tr('Chapter {chapter} of {n} ·', { chapter: chapter + 1, n: chapters.length })}{' '}
                  </span>
                  {chapters[chapter].title}
                </>
              )}
            </p>
            <button aria-expanded={showChapters} onClick={() => setShowChapters(!showChapters)} className={cx('flex shrink-0 items-center gap-1.5 rounded-mark px-2 py-1', showChapters ? 'bg-lift text-ink' : 'text-soft hover:bg-lift')}>
              <ListOrdered className="h-4 w-4" /> {tr('Chapters')}
            </button>
          </div>
        </div>
      )}
      {showChapters && chapters.length > 1 && (
        <div className="absolute top-2 right-2 bottom-20 z-10 flex w-72 max-w-[calc(100%-1rem)] flex-col rounded-card border border-lift bg-ground/95 shadow-xl">
          <p className="border-b border-lift px-3 py-2 text-read font-medium text-ink">{tr('Chapters')}</p>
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
