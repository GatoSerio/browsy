import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Download, Pause, Play, SkipBack, SkipForward } from 'lucide-react'
import { request } from '../../api'
import Artwork from '../../components/Artwork'
import { Button, IconButton, LoadError, Waiting, cx } from '../../components/ui'
import { count } from '../../lib/counts'
import { formatBytes } from '../../lib/format'
import { tr } from '../../lib/i18n'
import { clock } from '../../lib/subtitles'
import { lasts } from './api'
import { Top } from './Top'

// What someone with a link to music sees: no account, no menu. They listen
// and download.

type LinkSong = { id: string; title: string; artist: string; album: string; track?: number; duration: number; size: number; cover?: string }
type Linked = { kind: 'song' | 'songs' | 'album' | 'artist' | 'playlist'; name: string; by?: string; songs: LinkSong[] }

export default function LinkPage({ token }: { token: string }) {
  const at = `/api/s/${encodeURIComponent(token)}/m`
  const q = useQuery({ queryKey: ['share', token, 'music'], queryFn: () => request<Linked>('GET', `${at}/`), retry: false })
  const audio = useRef<HTMLAudioElement>(null)
  const [now, setNow] = useState(-1)
  const [playing, setPlaying] = useState(false)
  const [time, setTime] = useState(0)
  const [failed, setFailed] = useState(false)
  const songs = q.data?.songs ?? []
  const song = songs[now] as LinkSong | undefined
  const cover = (s: LinkSong | undefined, size: 256 | 600) => (s?.cover ? `${at}/cover/${s.id}?${new URLSearchParams({ size: String(size), v: s.cover })}` : undefined)

  const play = (i: number) => {
    const a = audio.current
    if (!a || !songs[i]) return
    if (i !== now) {
      setNow(i)
      setTime(0)
      setFailed(false)
      a.src = `${at}/song/${songs[i].id}`
    }
    a.play().catch(() => {}) // onError says so
  }
  const toggle = () => (song ? (playing ? audio.current?.pause() : play(now)) : play(0))
  const back = () => (audio.current && (audio.current.currentTime > 3 || now < 1) ? void (audio.current.currentTime = 0) : play(now - 1))

  // The keys and the lock screen of the device.
  const acts = useRef({ toggle, back, next: () => play(now + 1) })
  acts.current = { toggle, back, next: () => play(now + 1) }
  const picture = cover(song, 600)
  useEffect(() => {
    if (!('mediaSession' in navigator) || !song) return
    navigator.mediaSession.metadata = new MediaMetadata({ title: song.title, artist: song.artist, album: song.album, artwork: picture ? [{ src: new URL(picture, location.href).href }] : [] })
    const on = (a: MediaSessionAction, f: () => void) => navigator.mediaSession.setActionHandler(a, f)
    on('play', () => acts.current.toggle())
    on('pause', () => acts.current.toggle())
    on('previoustrack', () => acts.current.back())
    on('nexttrack', () => acts.current.next())
  }, [song, picture])

  if (q.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (q.isError || !q.data) return <LoadError query={q} />
  const { kind, name, by } = q.data
  const total = songs.reduce((n, s) => n + s.duration, 0)
  const size = songs.reduce((n, s) => n + s.size, 0)
  const first = songs.find((s) => s.cover)
  return (
    <div className={cx('p-4 sm:p-6', song && 'pb-36')}>
      <Top
        cover={cover(first, 600)}
        round={kind === 'artist'}
        title={name}
        lines={[by && <span className="text-base text-soft">{by}</span>, kind === 'song' && songs[0].album, [kind !== 'song' && count(songs.length, 'song'), kind === 'song' ? clock(total) : lasts(total), formatBytes(size)].filter(Boolean).join(' · ')]}
      >
        <div className="flex flex-wrap gap-2">
          <Button variant="primary" onClick={toggle}>
            {playing ? <Pause className="h-4 w-4 fill-current" /> : <Play className="h-4 w-4 fill-current" />} {playing ? tr('Pause') : tr('Play')}
          </Button>
          <Button onClick={() => location.assign(kind === 'song' ? `${at}/song/${songs[0].id}?download=1` : `${at}/zip`)}>
            <Download className="h-4 w-4" /> {kind === 'song' ? tr('Download') : tr('Download all')}
          </Button>
        </div>
      </Top>
      {kind !== 'song' && (
        <ol className="space-y-0.5">
          {songs.map((s, i) => (
            <li key={i} className={cx('flex items-center gap-1 rounded-control', i === now ? 'bg-wash' : 'hover:bg-lift')}>
              <button onClick={() => (i === now ? toggle() : play(i))} aria-current={i === now || undefined} className="flex min-h-14 min-w-0 flex-1 items-center gap-3 px-2 py-1.5 text-left">
                {kind === 'album' ? <span className={cx('w-7 shrink-0 text-right text-read tabular-nums', i === now ? 'text-accent' : 'text-faint')}>{s.track || i + 1}</span> : <Artwork src={cover(s, 256)} lazy className="h-10 w-10 shrink-0 rounded-mark" />}
                <span className="min-w-0 flex-1">
                  <span className={cx('block truncate text-read', i === now && 'text-accent')}>{s.title}</span>
                  <span className="block truncate text-side text-faint">{kind === 'artist' ? s.album : s.artist}</span>
                </span>
                <span className="shrink-0 text-side text-faint tabular-nums">{clock(s.duration)}</span>
              </button>
              <a href={`${at}/song/${s.id}?download=1`} download title={tr('Download')} aria-label={tr('Download {name}', { name: s.title })} className="flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:text-ink">
                <Download className="h-4 w-4" />
              </a>
            </li>
          ))}
        </ol>
      )}
      <audio
        ref={audio}
        onPlay={() => setPlaying(true)}
        onPause={() => setPlaying(false)}
        onTimeUpdate={(e) => setTime(e.currentTarget.currentTime)}
        onEnded={() => play(now + 1)}
        onError={() => (setFailed(true), setPlaying(false))}
      />
      {song && (
        <section aria-label={tr('Player')} className="fixed inset-x-0 bottom-0 border-t border-lift bg-raised px-4 pt-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))]">
          <div className="mx-auto flex max-w-4xl items-center gap-3">
            <Artwork src={cover(song, 256)} className="h-12 w-12 shrink-0 rounded-mark" />
            <div className="min-w-0 flex-1">
              <p className="truncate text-read font-medium">{song.title}</p>
              {failed ? (
                <p role="alert" className="text-side text-warn">
                  {tr('This browser can’t play it. Download it instead.')}
                </p>
              ) : (
                <div className="flex items-center gap-2 text-side text-faint tabular-nums">
                  {clock(time)}
                  <input type="range" aria-label={tr('Position')} min={0} max={song.duration || 1} value={Math.min(time, song.duration)} onChange={(e) => audio.current && (audio.current.currentTime = +e.target.value)} className="min-w-0 flex-1 cursor-pointer accent-accent" />
                  {clock(song.duration)}
                </div>
              )}
            </div>
            <div className="flex shrink-0">
              {songs.length > 1 && (
                <IconButton label={tr('Previous')} onClick={back}>
                  <SkipBack className="h-5 w-5 fill-current" />
                </IconButton>
              )}
              <IconButton label={playing ? tr('Pause') : tr('Play')} onClick={toggle}>
                {playing ? <Pause className="h-6 w-6 fill-current" /> : <Play className="h-6 w-6 fill-current" />}
              </IconButton>
              {songs.length > 1 && (
                <IconButton label={tr('Next')} disabled={now + 1 >= songs.length} onClick={() => play(now + 1)}>
                  <SkipForward className="h-5 w-5 fill-current" />
                </IconButton>
              )}
            </div>
          </div>
        </section>
      )}
    </div>
  )
}
