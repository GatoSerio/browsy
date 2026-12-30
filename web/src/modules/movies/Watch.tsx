import { useCallback, useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Captions, FastForward, LoaderCircle, Maximize, Minimize, Pause, PictureInPicture2, Play, Rewind, SkipForward, Volume2, VolumeX } from 'lucide-react'
import { Button, Modal, Spinner, cx, errorText } from '../../components/ui'
import { appFullscreen } from '../../lib/app'
import { useAwake } from '../../lib/awake'
import { lockScroll, openLayer } from '../../lib/layers'
import { FIXED } from '../../lib/sound'
import { clock } from '../../lib/subtitles'
import { useTitle } from '../../lib/useTitle'
import { language, tr } from '../../lib/i18n'
import Choice from '../../components/Choice'
import { moviesApi, server, type Card, type From, type Item, type Sound, type Words } from './api'
import { firstSound, firstWords, like, likes } from './choose'
import { device, keptItem, tellPlace, useKept } from './device'
import { episodeCode, soundName, titleOf, wordsName } from './names'
import { useFilm, type Trouble } from './useFilm'

const SPEEDS = [0.75, 1, 1.25, 1.5, 2]
const KEEP = 10_000 // how often where one is is kept

function Round({ label, on, big, className, children, ...rest }: React.ButtonHTMLAttributes<HTMLButtonElement> & { label: string; on?: boolean; big?: boolean; children: ReactNode }) {
  return (
    <button aria-label={label} title={label} className={cx('press inline-flex shrink-0 items-center justify-center rounded-full text-white hover:bg-white/15 disabled:opacity-40', big ? 'h-16 w-16' : 'h-11 w-11', on && 'bg-white/20', className)} {...rest}>
      {children}
    </button>
  )
}

// The whole screen, for a film.
export function Screen({ children }: { children: ReactNode }) {
  useAwake()
  useEffect(() => {
    const layer = openLayer()
    const unlock = lockScroll()
    return () => (layer.close(), unlock())
  }, [])
  return (
    <div role="dialog" aria-modal aria-label={tr('Player')} className="keep-dark fixed inset-0 z-50 bg-black text-white">
      {children}
    </div>
  )
}

export default function Watch() {
  const { id = '' } = useParams()
  const [params] = useSearchParams()
  // What is on this device plays from it, with or without a connection.
  const kept = useKept()
  const own = useMemo(() => (kept.ready ? keptItem(id) : undefined), [kept.ready, id])
  const film = useQuery({ queryKey: ['movies', 'item', id], queryFn: () => moviesApi.item(id), staleTime: 0, enabled: kept.ready && !own, refetchOnWindowFocus: false, refetchOnReconnect: false })
  const navigate = useNavigate()
  const leave = useCallback(() => (window.history.state?.idx > 0 ? navigate(-1) : navigate(`/movies/i/${id}`, { replace: true })), [navigate, id])
  const start = params.has('start') ? 0 : params.has('at') ? Number(params.get('at')) || 0 : undefined
  const item = own ?? (film.data?.file && !film.isPlaceholderData ? film.data : undefined)
  return (
    <Screen>
      {item ? (
        <Playing key={id} item={item} src={own ? device : server} start={start} onLeave={leave} onNext={(n) => navigate(`/movies/watch/${n.id}?start`, { replace: true })} />
      ) : (
        <div className="flex h-full flex-col items-center justify-center gap-4">
          {film.isError ? <p>{errorText(film.error)}</p> : <Spinner className="h-10 w-10" />}
          <Button onClick={leave}>{tr('Back')}</Button>
        </div>
      )}
    </Screen>
  )
}

const said: Record<Trouble, () => string> = {
  format: () => tr('This browser can’t play this film. An app such as Jellyfin on a TV, a phone or a tablet can.'),
  hours: () => tr('You can’t watch at this hour.'),
  busy: () => tr('Too many are watching at once. Try again in a while.'),
  lost: () => tr('The film stopped coming. Is there a connection?'),
}

// quiet: nothing is said of where one is, as for someone with a link.
export function Playing({ item: now, src, start, quiet, onLeave, onNext }: { item: Item; src: From; start?: number; quiet?: boolean; onLeave: () => void; onNext?: (c: Card) => void }) {
  const [item] = useState(now) // as it was at first: what is kept meanwhile doesn't begin it again
  const file = item.file!
  const video = useRef<HTMLVideoElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const qc = useQueryClient()
  const [sound, setSound] = useState<Sound | undefined>(() => firstSound(file.audio, likes()))
  const [words, setWords] = useState<Words | undefined>(() => firstWords(file.subtitles, firstSound(file.audio, likes()), likes(), language))
  const { time, waiting, trouble, seek, retry } = useFilm(video, item, sound, words, start ?? item.position ?? 0, src)
  const [paused, setPaused] = useState(true)
  const [menu, setMenu] = useState(false)
  const [awake, setAwake] = useState(true) // the buttons show
  const [drag, setDrag] = useState<number>()
  const [speed, setSpeed] = useState(1)
  const [volume, setVolume] = useState(1)
  const [full, setFull] = useState(false)
  const [ended, setEnded] = useState(false)
  const length = item.seconds || video.current?.duration || 0
  const name = item.kind === 'Episode' ? (item.show ?? '') : item.title
  useTitle(name)

  // Where one is, kept now and then, on pause and on leaving.
  const at = useRef(0)
  at.current = time
  const begun = useRef(false)
  const keep = useCallback((done: boolean) => (begun.current && !quiet ? tellPlace(item, at.current, done) : undefined), [item, quiet])
  useEffect(() => {
    const t = setInterval(() => !video.current?.paused && void keep(false), KEEP)
    const gone = () => void keep(true)
    window.addEventListener('pagehide', gone)
    return () => {
      clearInterval(t)
      window.removeEventListener('pagehide', gone)
      void Promise.resolve(keep(true)).then(() => {
        if (!quiet) void qc.invalidateQueries({ queryKey: ['movies'] })
      })
    }
  }, [keep, qc, quiet])

  const toggle = useCallback(() => {
    const el = video.current
    if (el) void (el.paused ? el.play().catch(() => {}) : el.pause())
  }, [])
  const skip = useCallback((by: number) => seek(at.current + by), [seek])

  // The buttons go after a while of watching.
  const hide = useRef<ReturnType<typeof setTimeout>>(undefined)
  const stir = useCallback(() => {
    setAwake(true)
    clearTimeout(hide.current)
    hide.current = setTimeout(() => setAwake(false), 3000)
  }, [])
  useEffect(() => (stir(), () => clearTimeout(hide.current)), [stir])
  const shown = awake || paused || menu || drag !== undefined || !!trouble || ended

  const toFull = useCallback(() => {
    if (appFullscreen) return setFull((on) => (appFullscreen!(!on), !on))
    const el = video.current as (HTMLVideoElement & { webkitEnterFullscreen?: () => void }) | null
    if (document.fullscreenElement) void document.exitFullscreen()
    else if (box.current?.requestFullscreen) void box.current.requestFullscreen().catch(() => {})
    else el?.webkitEnterFullscreen?.() // an iPhone
  }, [])
  useEffect(() => {
    if (!appFullscreen) return
    appFullscreen(true)
    setFull(true)
    return () => appFullscreen!(false)
  }, [])
  useEffect(() => {
    const f = () => setFull(!!document.fullscreenElement)
    document.addEventListener('fullscreenchange', f)
    return () => {
      document.removeEventListener('fullscreenchange', f)
      if (document.fullscreenElement) void document.exitFullscreen().catch(() => {})
    }
  }, [])

  const next = onNext && item.next
  const goOn = useRef(onNext)
  goOn.current = onNext
  const goNext = useCallback(() => next && goOn.current?.(next), [next])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || menu) return
      const on = (e.target as HTMLElement).closest('input, button')
      if (e.key === ' ' && on?.matches('button')) return
      if (e.key.startsWith('Arrow') && on?.matches('input')) return
      const act: Record<string, () => void> = {
        ' ': toggle, k: toggle, ArrowLeft: () => skip(-10), ArrowRight: () => skip(10), j: () => skip(-10), l: () => skip(10), f: toFull, c: () => setMenu(true),
        m: () => setVolume((v) => (v ? 0 : 1)), ArrowUp: () => setVolume((v) => Math.min(1, v + 0.1)), ArrowDown: () => setVolume((v) => Math.max(0, v - 0.1)),
        Escape: () => !document.fullscreenElement && onLeave(), n: () => void goNext(),
      }
      const f = act[e.key.length === 1 ? e.key.toLowerCase() : e.key]
      if (!f) return
      e.preventDefault()
      stir()
      f()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [toggle, skip, toFull, onLeave, goNext, stir, menu])

  useEffect(() => {
    if (video.current && !FIXED) video.current.volume = volume
  }, [volume])
  useEffect(() => {
    if (video.current) video.current.defaultPlaybackRate = video.current.playbackRate = speed
  }, [speed])

  // The keys of keyboards, headphones and the lock screen.
  useEffect(() => {
    const s = navigator.mediaSession
    if (!s) return
    s.metadata = new MediaMetadata({ title: item.kind === 'Episode' ? `${episodeCode(item)} · ${titleOf(item)}` : item.title, artist: item.show ?? '', artwork: [{ src: new URL(src.picture(item), location.href).href }] })
    const acts: [MediaSessionAction, MediaSessionActionHandler | null][] = [
      ['play', toggle], ['pause', toggle], ['seekbackward', () => skip(-10)], ['seekforward', () => skip(30)],
      ['seekto', (d) => d.seekTime !== undefined && seek(d.seekTime)], ['nexttrack', next ? () => void goNext() : null],
    ]
    const set = (on: boolean) => acts.forEach(([a, f]) => {
      try {
        s.setActionHandler(a, on ? f : null)
      } catch {
        // one it doesn't have
      }
    })
    set(true)
    return () => (set(false), void (s.metadata = null))
  }, [item, src, next, toggle, skip, seek, goNext])

  const value = drag ?? time
  const part = (n: number) => `${length ? Math.min(100, (n / length) * 100) : 0}%`
  const drop = () => {
    if (drag === undefined) return
    seek(drag)
    setDrag(undefined)
  }
  return (
    <div ref={box} className={cx('relative h-full w-full bg-black', !shown && 'cursor-none')} onPointerMove={(e) => e.pointerType === 'mouse' && stir()}>
      <video
        ref={video}
        playsInline
        autoPlay
        data-film
        className="h-full w-full object-contain"
        onPlay={() => (setPaused(false), setEnded(false), (begun.current = true), stir())}
        onPause={() => (setPaused(true), void keep(false))}
        onEnded={() => length - at.current < 30 && (setEnded(true), void keep(true), (begun.current = false))}
        onClick={(e) => ((e.nativeEvent as PointerEvent).pointerType === 'touch' ? (shown && !paused ? setAwake(false) : stir()) : toggle())}
        onDoubleClick={toFull}
      />
      {waiting && !trouble && !ended && (
        <span role="status" aria-label={tr('Loading')} className="pointer-events-none absolute inset-0 flex items-center justify-center">
          <LoaderCircle className="h-24 w-24 animate-spin text-white/80" strokeWidth={1} />
        </span>
      )}
      <div className={cx('pointer-events-none absolute inset-0 flex flex-col justify-between transition-opacity duration-200', shown ? 'opacity-100' : 'opacity-0', shown && '[&_button]:pointer-events-auto [&_input]:pointer-events-auto')} inert={!shown}>
        <div className="flex items-center gap-2 bg-linear-to-b from-black/80 to-transparent p-2 pt-[max(0.5rem,env(safe-area-inset-top))] pr-4">
          <Round label={tr('Back')} onClick={onLeave}>
            <ArrowLeft className="h-6 w-6" />
          </Round>
          <div className="min-w-0 flex-1">
            <p className="truncate font-medium">{name}</p>
            {item.kind === 'Episode' && <p className="truncate text-read text-white/75">{episodeCode(item)} · {titleOf(item)}</p>}
          </div>
        </div>
        {!trouble && !ended && (
          <div className="flex items-center justify-center gap-8">
            <Round big label={tr('Back {by} seconds', { by: 10 })} onClick={() => skip(-10)}>
              <Rewind className="h-8 w-8" />
            </Round>
            <Round big label={paused ? tr('Play') : tr('Pause')} onClick={toggle} className="bg-black/40">
              {paused ? <Play className="h-9 w-9 fill-current" /> : <Pause className="h-9 w-9 fill-current" />}
            </Round>
            <Round big label={tr('Forward {by} seconds', { by: 30 })} onClick={() => skip(30)}>
              <FastForward className="h-8 w-8" />
            </Round>
          </div>
        )}
        <div className="bg-linear-to-t from-black/85 to-transparent px-3 pt-8 pb-[max(0.5rem,env(safe-area-inset-bottom))] sm:px-5">
          <div className="flex items-center gap-3 text-side tabular-nums">
            <span className="w-14 text-right">{clock(value) || '0:00'}</span>
            <input
              type="range"
              aria-label={tr('Where in the film')}
              aria-valuetext={clock(value)}
              min={0}
              max={Math.max(1, Math.floor(length))}
              step={1}
              value={Math.min(value, length || value)}
              disabled={!length}
              onChange={(e) => (setDrag(+e.target.value), stir())}
              onPointerUp={drop}
              onPointerCancel={drop}
              onTouchEnd={drop}
              onKeyUp={drop}
              onBlur={drop}
              style={{ '--at': part(value), '--here': part(value) } as CSSProperties}
              className="seek h-8 min-w-0 flex-1 cursor-pointer accent-accent"
            />
            <span className="w-14">{clock(length)}</span>
          </div>
          <div className="flex items-center gap-1">
            {!FIXED && (
              <div className="flex items-center max-sm:hidden">
                <Round label={volume ? tr('No sound') : tr('Sound')} onClick={() => setVolume(volume ? 0 : 1)}>
                  {volume ? <Volume2 className="h-5 w-5" /> : <VolumeX className="h-5 w-5" />}
                </Round>
                <input type="range" aria-label={tr('Volume')} min={0} max={1} step={0.05} value={volume} onChange={(e) => setVolume(+e.target.value)} style={{ '--at': `${volume * 100}%`, '--here': `${volume * 100}%` } as CSSProperties} className="seek h-6 w-24 cursor-pointer accent-accent" />
              </div>
            )}
            <span className="flex-1" />
            {next && (
              <Round label={tr('Next episode')} onClick={() => void goNext()}>
                <SkipForward className="h-5 w-5" />
              </Round>
            )}
            <Round label={tr('Sound, subtitles and speed')} aria-haspopup="dialog" on={menu} onClick={() => setMenu(true)}>
              <Captions className="h-5 w-5" />
            </Round>
            {document.pictureInPictureEnabled && (
              <Round label={tr('Picture in picture')} onClick={() => void (document.pictureInPictureElement ? document.exitPictureInPicture() : video.current?.requestPictureInPicture().catch(() => {}))}>
                <PictureInPicture2 className="h-5 w-5" />
              </Round>
            )}
            <Round label={full ? tr('Leave full screen') : tr('Full screen')} onClick={toFull}>
              {full ? <Minimize className="h-5 w-5" /> : <Maximize className="h-5 w-5" />}
            </Round>
          </div>
        </div>
      </div>
      {trouble && (
        <div role="alert" className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-4 p-8 text-center">
          <p className="max-w-md">{said[trouble]()}</p>
          {trouble !== 'format' && (
            <Button className="pointer-events-auto" onClick={retry}>
              {tr('Try again')}
            </Button>
          )}
        </div>
      )}
      {ended && <After next={next} src={src} onNext={() => void goNext()} onLeave={onLeave} />}
      {menu && (
        <Modal title={tr('Sound, subtitles and speed')} onClose={() => setMenu(false)}>
          <div className="space-y-5">
            {file.audio.length > 0 && (
              <Pick title={tr('Sound')} all={file.audio.map((s) => [s.n, soundName(s)])} value={sound?.n} onPick={(n) => {
                const s = file.audio.find((x) => x.n === n)
                setSound(s)
                like({ sound: s?.lang })
              }} />
            )}
            <Pick title={tr('Subtitles')} all={[[-1, tr('None')], ...file.subtitles.map((w) => [w.n, wordsName(w)] as [number, string])]} value={words?.n ?? -1} onPick={(n) => {
              const w = file.subtitles.find((x) => x.n === n)
              setWords(w)
              like({ words: w ? w.lang || undefined : 'off' })
            }} />
            <div>
              <p className="mb-2 text-read text-faint">{tr('Speed')}</p>
              <Choice small label={tr('Speed')} value={speed} onChange={setSpeed} options={SPEEDS.map((s) => [s, `${s}×`] as const)} />
            </div>
          </div>
        </Modal>
      )}
    </div>
  )
}

function Pick({ title, all, value, onPick }: { title: string; all: [number, string][]; value?: number; onPick: (n: number) => void }) {
  return (
    <fieldset>
      <legend className="mb-1 text-read text-faint">{title}</legend>
      {all.map(([n, label]) => (
        <label key={n} className="flex min-h-10 cursor-pointer items-center gap-3 text-read">
          <input type="radio" name={title} checked={n === value} onChange={() => onPick(n)} /> <span className="min-w-0 break-words">{label}</span>
        </label>
      ))}
    </fieldset>
  )
}

// At the end: the next episode begins by itself, unless stopped.
function After({ next, src, onNext, onLeave }: { next?: Item['next']; src: From; onNext: () => void; onLeave: () => void }) {
  const [left, setLeft] = useState(next ? 10 : 0)
  const [stopped, setStopped] = useState(false)
  const go = useMemo(() => ({ onNext }), [onNext])
  useEffect(() => {
    if (!next || stopped) return
    if (left <= 0) return go.onNext()
    const t = setTimeout(() => setLeft(left - 1), 1000)
    return () => clearTimeout(t)
  }, [next, left, stopped, go])
  return (
    <div className="absolute inset-0 flex flex-col items-center justify-center gap-4 bg-black/70 p-6 text-center">
      {next ? (
        <>
          <p className="text-read text-white/75">{stopped ? tr('Next episode') : tr('Next episode in {left} s', { left })}</p>
          <img src={src.picture(next)} alt="" className="aspect-video w-64 max-w-full rounded-card object-cover" />
          <p className="font-medium">{episodeCode(next)} · {titleOf(next)}</p>
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="primary" onClick={onNext} autoFocus>
              <Play className="h-4 w-4 fill-current" /> {tr('Play now')}
            </Button>
            {!stopped && <Button onClick={() => setStopped(true)}>{tr('Stop here')}</Button>}
            {stopped && <Button onClick={onLeave}>{tr('Back')}</Button>}
          </div>
        </>
      ) : (
        <Button variant="primary" onClick={onLeave} autoFocus>
          {tr('Back')}
        </Button>
      )}
    </div>
  )
}
