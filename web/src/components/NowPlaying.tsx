import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { ChevronDown, GripVertical, Keyboard, ListMusic, ListX, Maximize, MicVocal, PictureInPicture2, X } from 'lucide-react'
import { openLayer, lockScroll } from '../lib/layers'
import { canMini, openMini } from '../lib/mini'
import { useGlow } from '../lib/palette'
import { useSoftLeave } from '../lib/soft'
import { clear, dequeue, jump, move, nowPlaying, seek, usePlayer, usePlayerTime } from '../lib/player'
import { KEYS, playerKey } from '../lib/playerKeys'
import { clock } from '../lib/subtitles'
import { canSend } from '../lib/players'
import { useVisual } from '../lib/visual'
import Artwork from './Artwork'
import { Lyrics } from './MediaPlayers'
import { SleepMenu, useSleepLeft } from './MediaExtras'
import { PlayButtons, SeekBar, VolumeControl } from './PlayerControls'
import { AlbumName, ArtistNames, CoverArt, useWords } from './playerParts'
import { PlayersButton } from './PlayersDialog'
import { SoundButtons, Visual } from './Visual'
import { IconButton, Modal, Spinner, cx, useToast } from './ui'
import { locale, tr } from '../lib/i18n'

const Stage = lazy(() => import('./Stage'))

// The song that plays, over the page: its picture, what comes next, and its
// words.
export default function NowPlaying({ full, onClose }: { full?: boolean; onClose: () => void }) {
  const s = usePlayer()
  const t = nowPlaying(s)
  const { time } = usePlayerTime()
  const [tab, setTab] = useState<'queue' | 'lyrics' | null>(null) // on a phone, none
  const wide = useRef(window.matchMedia('(min-width: 64rem)').matches).current
  const left = useSleepLeft()
  const [visual, setVisual] = useVisual()
  const [stage, setStage] = useState(!!full)
  const [sung, setSung] = useState(true) // the words, over the whole screen
  const [help, setHelp] = useState(false)
  const glow = useGlow(t?.cover)
  const words = useWords(t)
  const toast = useToast()
  const box = useRef<HTMLDivElement>(null)
  useSoftLeave(box, 'down')
  const shown = tab ?? (wide ? 'queue' : null)
  const onKeys = useRef<(e: KeyboardEvent) => void>(() => {})
  onKeys.current = (e) => {
    if (e.key === 'Escape') return stage ? setStage(false) : onClose()
    playerKey(e, {
      lyrics: () => (stage ? setSung(!sung) : t?.lyrics && setTab(shown === 'lyrics' ? (wide ? 'queue' : null) : 'lyrics')),
      full: () => setStage(!stage),
    })
  }
  useEffect(() => {
    const layer = openLayer()
    const unlock = lockScroll()
    box.current?.focus()
    const onKey = (e: KeyboardEvent) => layer.isTop() && onKeys.current(e)
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      unlock()
      layer.close()
    }
  }, [])
  if (!t) return null
  const strip = visual !== 'off' && visual !== 'ring'
  const size = strip ? 'w-[min(100%,24rem,38dvh)] lg:w-[min(100%,40rem,44dvh)]' : 'w-[min(100%,24rem,45dvh)] lg:w-[min(100%,40rem,54dvh)]'
  const pick = (v: 'queue' | 'lyrics', Icon: typeof ListMusic, label: string) => (
    <button aria-pressed={shown === v} onClick={() => setTab(shown === v && !wide ? null : v)} className={cx('flex min-h-10 items-center gap-2 rounded-control px-3 text-read', shown === v ? 'bg-white/15 text-ink' : 'text-soft hover:text-ink')}>
      <Icon className="h-4 w-4" /> {label}
    </button>
  )
  return (
    <div
      ref={box}
      data-player
      role="dialog"
      aria-modal="true"
      aria-label={tr('What plays')}
      tabIndex={-1}
      style={glow}
      className="enter-rise keep-dark glow fixed inset-0 z-50 flex flex-col pt-[env(safe-area-inset-top)] pb-[max(0.75rem,env(safe-area-inset-bottom))] text-ink outline-none"
    >
      <header className="flex items-center gap-1 px-2 py-1">
        <IconButton label={tr('Close')} onClick={onClose}>
          <ChevronDown className="h-6 w-6" />
        </IconButton>
        <span className="flex-1" />
        {canMini && (
          <>
            <IconButton label={tr('Keys')} onClick={() => setHelp(true)}>
              <Keyboard className="h-5 w-5" />
            </IconButton>
            <IconButton label={tr('Small player')} onClick={async () => !(await openMini()) && toast(tr('The browser didn’t allow another window.'), 'error')}>
              <PictureInPicture2 className="h-5 w-5" />
            </IconButton>
          </>
        )}
        <IconButton label={tr('Full screen')} onClick={() => setStage(true)}>
          <Maximize className="h-5 w-5" />
        </IconButton>
        {pick('queue', ListMusic, tr('Next up'))}
        {t.lyrics && pick('lyrics', MicVocal, tr('Lyrics'))}
      </header>
      <div className="mx-auto flex min-h-0 w-full max-w-7xl flex-1 flex-col gap-4 px-4 lg:flex-row lg:items-stretch lg:gap-12 lg:px-10">
        {/* On a wide window the picture starts where the box beside it does. */}
        <div className={cx('flex flex-col items-center gap-4 lg:min-h-0 lg:flex-1 lg:justify-start lg:pt-6', !shown && 'min-h-0 flex-1 justify-center')}>
          {(!shown || wide) && <CoverArt src={t.cover} visual={visual} className={cx('shrink-0', size)} />}
          {strip && <Visual kind={visual} className={cx('h-16 shrink-0', wide ? size : 'w-full max-w-xl')} />}
          <div className={cx('flex items-center gap-2', wide ? size : 'w-full max-w-xl')}>
            {!!shown && !wide && <Artwork src={t.cover} className="h-14 w-14 shrink-0 rounded-mark" />}
            <div className="min-w-0 flex-1">
              <p className="line-clamp-2 text-xl font-semibold">{t.title}</p>
              {s.waiting && <p className="text-soft">{tr('Loading…')}</p>}
              {!s.waiting && t.artist && (
                <p className="truncate text-soft">
                  <ArtistNames t={t} onGo={onClose} />
                </p>
              )}
              {t.album && (
                <p className="truncate text-read text-soft">
                  <AlbumName t={t} onGo={onClose} />
                </p>
              )}
            </div>
            {s.source.about?.(t)}
            {s.source.actions?.(t)}
          </div>
        </div>
        {shown && (
          <div data-side className="flex min-h-0 flex-1 flex-col rounded-card bg-black/30 lg:my-6">
            {shown === 'queue' ? <Queue /> : words.loading ? <Spinner className="m-6" /> : words.any ? <Lyrics synced={words.synced} plain={words.plain} time={time} onSeek={seek} /> : <p className="p-6 text-center text-read text-soft">{tr('No lyrics in this song.')}</p>}
          </div>
        )}
      </div>
      <div className="mx-auto w-full max-w-xl space-y-2 px-4 pt-3">
        <SeekBar tall={56} />
        <div className="flex items-center justify-center gap-2 sm:gap-4">
          <PlayButtons again={tr('all of it')} />
        </div>
        <div className="flex items-center justify-center gap-2">
          <VolumeControl />
          {canSend(t) && <PlayersButton />}
          <SleepMenu chapters={false} trackLabel={tr('the song')} left={left} />
          <SoundButtons visual={visual} onVisual={setVisual} />
        </div>
      </div>
      {stage && (
        <Suspense fallback={null}>
          <Stage t={t} words={words} lyrics={sung} onLyrics={() => setSung(!sung)} visual={visual} onVisual={setVisual} onLeave={() => setStage(false)} />
        </Suspense>
      )}
      {help && (
        <Modal title={tr('Keys')} onClose={() => setHelp(false)}>
          <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-read">
            {KEYS.map(([k, what]) => (
              <div key={k} className="contents">
                <dt>
                  <kbd className="rounded-mark border border-edge bg-lift px-2 py-0.5">{k}</kbd>
                </dt>
                <dd className="text-soft">{what}</dd>
              </div>
            ))}
          </dl>
          <p className="mt-4 text-side text-faint">{tr('Space, M and Shift with the arrows also work on the pages of Music.')}</p>
        </Modal>
      )}
    </div>
  )
}

const ROOM = 200

function Queue() {
  const { tracks, at, source } = usePlayer()
  const toast = useToast()
  const box = useRef<HTMLOListElement>(null)
  // One being dragged, and the place it would take.
  const [drag, setDrag] = useState<{ i: number; to: number; dy: number; h: number } | null>(null)
  const held = useRef<{ i: number; h: number; y: number; top: number; now: number; frame: number } | null>(null)
  // A few of the last ones, and what comes. The whole of a big library
  // would be too much to draw.
  const from = Math.max(0, at - 5)
  const end = Math.min(tracks.length, at + ROOM)
  useEffect(() => {
    box.current?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest' })
  }, [at])
  useEffect(() => () => cancelAnimationFrame(held.current?.frame ?? 0), [])

  const place = () => {
    const d = held.current
    const el = box.current
    if (!d || !el) return
    const dy = d.now - d.y + el.scrollTop - d.top
    setDrag({ i: d.i, h: d.h, dy, to: Math.max(at + 1, Math.min(end - 1, d.i + Math.round(dy / d.h))) })
  }
  const lift = (e: React.PointerEvent<HTMLButtonElement>, i: number) => {
    if (e.button || !box.current) return
    e.currentTarget.setPointerCapture(e.pointerId)
    held.current = { i, h: e.currentTarget.closest('li')!.offsetHeight, y: e.clientY, now: e.clientY, top: box.current.scrollTop, frame: 0 }
    // Near an end of the list it scrolls.
    const roll = () => {
      const d = held.current
      const el = box.current
      if (!d || !el) return
      const r = el.getBoundingClientRect()
      const by = d.now < r.top + 40 ? -8 : d.now > r.bottom - 40 ? 8 : 0
      if (by && d.now !== d.y) {
        el.scrollTop += by
        place()
      }
      d.frame = requestAnimationFrame(roll)
    }
    held.current.frame = requestAnimationFrame(roll)
  }
  const drop = (keep: boolean) => {
    if (!held.current) return
    cancelAnimationFrame(held.current.frame)
    held.current = null
    if (keep && drag) move(drag.i, drag.to)
    setDrag(null)
  }
  const shift = (i: number) => {
    if (!drag) return undefined
    if (i === drag.i) return `translateY(${drag.dy}px)`
    if (i > drag.i && i <= drag.to) return `translateY(${-drag.h}px)`
    if (i < drag.i && i >= drag.to) return `translateY(${drag.h}px)`
  }
  return (
    <>
      <div className="flex min-h-11 items-center gap-1 border-b border-white/10 px-3 text-read text-soft">
        <span className="flex-1">{tr('{n} to come', { n: (tracks.length - at - 1).toLocaleString(locale) })}</span>
        {source.save?.(tracks.slice(Math.max(0, at - 50), at + 950))}
        <IconButton
          label={tr('Empty the list')}
          disabled={tracks.length < 2}
          onClick={() => {
            const undo = clear()
            if (undo) toast(tr('Only this song is left'), 'info', { label: tr('Undo'), run: undo })
          }}
        >
          <ListX className="h-5 w-5" />
        </IconButton>
      </div>
      <ol ref={box} className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-1">
        {tracks.slice(from, end).map((t, j) => {
          const i = from + j
          return (
            <li
              key={`${i} ${t.key}`}
              style={{ transform: shift(i) }}
              className={cx('flex items-center rounded-mark', i === at ? 'bg-white/15' : drag?.i === i ? 'relative z-10 bg-lift shadow-xl' : 'hover:bg-white/10', drag && i !== drag.i && 'transition-transform')}
            >
              {i > at ? (
                <button
                  aria-label={tr('Move {title}', { title: t.title })}
                  title={tr('Drag, or use the up and down arrows')}
                  data-grip={i}
                  onPointerDown={(e) => lift(e, i)}
                  onPointerMove={(e) => {
                    if (!held.current) return
                    held.current.now = e.clientY
                    place()
                  }}
                  onPointerUp={() => drop(true)}
                  onPointerCancel={() => drop(false)}
                  onKeyDown={(e) => {
                    const to = e.key === 'ArrowUp' ? i - 1 : e.key === 'ArrowDown' ? i + 1 : i
                    if (to === i) return
                    e.preventDefault()
                    if (to <= at || to >= end) return
                    move(i, to)
                    requestAnimationFrame(() => box.current?.querySelector<HTMLElement>(`[data-grip="${to}"]`)?.focus())
                  }}
                  className="flex min-h-11 w-8 shrink-0 cursor-grab touch-none items-center justify-center text-faint hover:text-ink active:cursor-grabbing"
                >
                  <GripVertical className="h-4 w-4" />
                </button>
              ) : (
                <span className="w-8 shrink-0" />
              )}
              <button onClick={() => jump(i)} aria-current={i === at || undefined} className={cx('flex min-w-0 flex-1 items-center gap-3 py-1.5 pr-2 text-left text-read', i === at ? 'font-medium text-[var(--glow-bright)]' : i < at ? 'text-faint' : 'text-ink')}>
                <Artwork src={t.cover} lazy className="h-9 w-9 shrink-0 rounded-mark" />
                <span className="min-w-0 flex-1">
                  <span className="block truncate">{t.title}</span>
                  {t.artist && <span className="block truncate text-side font-normal text-faint">{t.artist}</span>}
                </span>
                {!!t.length && <span className="text-side font-normal text-faint tabular-nums">{clock(t.length)}</span>}
              </button>
              {i > at && (
                <button aria-label={tr('Take {title} out', { title: t.title })} onClick={() => dequeue(i)} className="rounded-full p-2 text-faint hover:text-ink">
                  <X className="h-4 w-4" />
                </button>
              )}
            </li>
          )
        })}
        {tracks.length > end && <li className="p-3 text-center text-side text-faint">{tr('and {n} more', { n: (tracks.length - end).toLocaleString(locale) })}</li>}
      </ol>
    </>
  )
}
