import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { Files, PictureInPicture2, SlidersHorizontal, Upload, X } from 'lucide-react'
import { useActivity } from '../lib/activity'
import { useBar, type BarButton } from '../lib/bar'
import { showActivity, useChoosing, useCovered, useMessage } from '../lib/dock'
import { layerOpen } from '../lib/layers'
import { canMini, closeMini, openMini, useMini } from '../lib/mini'
import { useGlow } from '../lib/palette'
import { isBook, nowPlaying, onLost, stop, usePlayer, usePlayerTime, volume, withBar } from '../lib/player'
import { playerKey } from '../lib/playerKeys'
import { canSend, changed, maybeMoved, useThere } from '../lib/players'
import { useSongNotices } from '../lib/songNotice'
import { useTimers } from '../lib/timers'
import { IconButton, cx, useToast } from './ui'
import Artwork from './Artwork'
import { Panel } from './Dock'
import { BackButton, NextButton, PlayPause, RepeatButton, SeekBar, ShuffleButton, SkipButton, VolumeControl } from './PlayerControls'
import { AlbumName, ArtistNames, overRow } from './playerParts'
import { PlayersButton } from './PlayersDialog'
import ThereBar from './ThereBar'
import { TimerList } from './Timers'
import { locale, tr, trServer, trn } from '../lib/i18n'

const SoundDialog = lazy(() => import('./SoundDialog'))
const NowPlaying = lazy(() => import('./NowPlaying'))
const MiniPlayer = lazy(() => import('./MiniPlayer'))

// What goes on, in the bar at the bottom: what plays, and beside it what is
// on its way.
export default function PlayerBar() {
  const s = usePlayer()
  const t = nowPlaying(s)
  const [open, setOpen] = useState(false)
  const [sound, setSound] = useState(false)
  const bar = useBar()
  const has = (b: BarButton) => !bar.without.includes(b)
  const navigate = useNavigate()
  const mini = useMini()
  const glow = useGlow(t?.cover)
  const toast = useToast()
  useEffect(withBar, [])
  useEffect(() => onLost(() => toast(tr('There is no connection, so the music stopped. Press play to go on from there.'), 'error')), [toast])
  useSongNotices(t)
  const there = useThere()
  const far = there && !s.playing ? there : null // what is chosen plays there
  // The other devices know what plays on this one.
  const loudness = volume()
  const first = useRef(true)
  useEffect(() => {
    if (first.current) first.current = false
    else changed()
  }, [t?.key, s.playing, s.blocked, loudness])
  useEffect(() => {
    if (!s.playing) return
    const id = setInterval(maybeMoved, 5000)
    return () => clearInterval(id)
  }, [s.playing])
  const on = !!t
  useEffect(() => {
    if (!on || far) setOpen(false), setSound(false)
  }, [on, !!far])
  const { list: timers, shownHere } = useTimers()
  const { busy } = useActivity()
  const message = useMessage()
  const covered = useCovered()
  const off = useChoosing() || (!!message && !covered)
  // The music's own pages have some of its keys.
  const { pathname, key } = useLocation()
  const music = pathname.startsWith('/music')
  useEffect(() => setOpen(false), [key]) // a link in it opened a page
  useEffect(() => {
    if (!on || !music || far) return
    const onKey = (e: KeyboardEvent) => void (!layerOpen() && playerKey(e, { page: true }))
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [on, music, far])
  useEffect(() => {
    if (!on) closeMini()
  }, [on])
  const waiting = timers.length > 0 && !shownHere && !covered
  if (!t && !busy && !waiting && !far) return null
  const small = async () => !(await openMini()) && toast(tr('The browser didn’t allow another window.'), 'error')
  return (
    <>
      <Panel off={off} look={`${!!t} ${waiting} ${!!far}`} label={tr('What goes on')} style={far ? undefined : glow} className={cx(t || far ? 'glow-bar w-full max-w-5xl' : 'max-md:w-full', waiting && (t || far ? 'flex-col-reverse' : 'max-md:flex-col-reverse'))}>
        {far && <ThereBar there={far} />}
        {t && !far && (
          <section aria-label={tr('Player')} data-player className="flex w-full min-w-0 flex-1 items-center gap-1 sm:gap-2">
            <Line />
            <div className="relative flex min-w-0 flex-1 items-center gap-3 rounded-control p-1 hover:bg-lift lg:max-w-xs lg:grow-0 lg:basis-1/4">
              <button onClick={() => (t.page ? navigate(t.page) : bar.opens === 'mini' && canMini ? small() : setOpen(true))} title={t.page ? tr('Show it') : tr('Show what plays')} aria-label={`${t.page ? tr('Show it') : tr('Show what plays')}: ${t.title}`} className="absolute inset-0 rounded-control" />
              <Artwork key={t.cover} src={t.cover} fly="playing" className="enter-fade h-11 w-11 shrink-0 rounded-mark" />
              <span className="min-w-0 flex-1" aria-live="polite">
                <span key={t.key} className="enter-rise block truncate text-read font-medium">{t.title}</span>
                {s.waiting ? (
                  <span className="block truncate text-side text-soft">{tr('Loading…')}</span>
                ) : (t.artist || t.album) && (
                  <span key={`${t.key} by`} className="enter-rise block truncate text-side text-soft">
                    <ArtistNames t={t} className={overRow} />
                    {t.artist && t.album && ' · '}
                    <AlbumName t={t} className={overRow} />
                  </span>
                )}
              </span>
            </div>
            {s.source.actions && has('heart') && <span className="max-sm:hidden">{s.source.actions(t)}</span>}
            <span className="flex items-center gap-1 lg:mx-auto">
              <span className="flex max-xl:hidden">{isBook(t) ? <SkipButton by={-30} /> : has('order') && <ShuffleButton />}</span>
              {has('back') && (
                <span className="flex max-sm:hidden">
                  <BackButton />
                </span>
              )}
              <PlayPause small />
              <NextButton />
              <span className="flex max-xl:hidden">{isBook(t) ? <SkipButton by={30} /> : has('order') && <RepeatButton again={tr('all of it')} />}</span>
            </span>
            <SeekBar className="max-w-xl flex-1 max-lg:hidden" />
            {has('volume') && <VolumeControl className="max-xl:hidden" />}
            {has('sound') && (
              <IconButton label={tr('Sound')} aria-haspopup="dialog" className="max-sm:hidden" onClick={() => setSound(true)}>
                <SlidersHorizontal className="h-5 w-5" />
              </IconButton>
            )}
            {has('devices') && canSend(t) && <PlayersButton className="max-sm:hidden" />}
            {canMini && has('mini') && (
              <IconButton label={mini ? tr('Close the small player') : tr('Small player')} aria-pressed={!!mini} className={cx('max-md:hidden', mini && 'text-accent')} onClick={() => (mini ? closeMini() : small())}>
                <PictureInPicture2 className="h-5 w-5" />
              </IconButton>
            )}
            {busy > 0 && <OnItsWay small />}
            <IconButton label={tr('Stop and close the player')} title={tr('Stop')} onClick={stop}>
              <X className="h-5 w-5" />
            </IconButton>
          </section>
        )}
        {!t && !far && busy > 0 && <OnItsWay />}
        {waiting && <TimerList className={cx('shrink-0', t ? 'w-full' : 'max-md:w-full')} />}
      </Panel>
      {mini && (
        <Suspense fallback={null}>
          <MiniPlayer win={mini} />
        </Suspense>
      )}
      {open && (
        <Suspense fallback={null}>
          <NowPlaying full={bar.opens === 'full'} onClose={() => setOpen(false)} />
        </Suspense>
      )}
      {sound && (
        <Suspense fallback={null}>
          <SoundDialog onClose={() => setSound(false)} />
        </Suspense>
      )}
    </>
  )
}

// Uploads, copies and what else the server is busy with. Beside a song it is
// a ring with how many there are.
function OnItsWay({ small }: { small?: boolean }) {
  const { jobs, uploads } = useActivity()
  // Those that came together: a file that is done still counts in how far they are.
  const sending = uploads.filter((u) => u.status === 'queued' || u.status === 'uploading')
  const first = sending.length ? Math.min(...sending.map((u) => u.batch)) : 0
  const size = useMemo(() => uploads.filter((u) => u.batch >= first && (u.status === 'queued' || u.status === 'uploading' || u.status === 'done')), [uploads, first])
  const live = jobs.filter((j) => j.status === 'queued' || j.status === 'running')
  let done = 0
  let of = 0
  if (sending.length) for (const u of size) (done += u.sent), (of += u.file.size)
  for (const j of live) if (j.bytesTotal) (done += j.bytesDone), (of += j.bytesTotal)
  if (!of) for (const j of live) (done += j.filesDone), (of += j.filesTotal)
  const part = of ? Math.min(1, done / of) : 0
  const n = sending.length + live.length
  const what = !live.length ? trn(sending.length, 'Uploading 1 file', 'Uploading {n} files') : !sending.length && live.length === 1 ? trServer(live[0].title) : tr('{n} things on their way', { n: n.toLocaleString(locale) })
  const percent = of ? `${Math.floor(part * 100)}%` : ''
  if (small)
    return (
      <button onClick={() => showActivity(true)} title={[what, percent].filter(Boolean).join(', ')} aria-label={tr('{x}. Show it', { x: [what, percent].filter(Boolean).join(', ') })} className="press relative flex h-11 w-11 shrink-0 items-center justify-center rounded-full text-tiny font-semibold hover:bg-lift">
        <svg viewBox="0 0 36 36" aria-hidden className="absolute inset-1 -rotate-90">
          <circle cx="18" cy="18" r="16" fill="none" strokeWidth="3" className="stroke-lift" />
          <circle cx="18" cy="18" r="16" fill="none" strokeWidth="3" strokeLinecap="round" pathLength={100} strokeDasharray={`${part * 100} 100`} className="stroke-accent transition-[stroke-dasharray]" />
        </svg>
        {n > 99 ? '99+' : n}
      </button>
    )
  const Icon = sending.length ? Upload : Files
  return (
    <button onClick={() => showActivity(true)} className="flex min-h-11 w-full min-w-0 items-center gap-3 rounded-control px-3 text-left hover:bg-lift md:w-96">
      <Icon className="h-5 w-5 shrink-0 text-accent" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-read font-medium">{what}</span>
        {sending.length > 0 && <span className="block truncate text-side text-soft">{(sending.find((u) => u.status === 'uploading') ?? sending[0]).name}</span>}
      </span>
      <span className="text-read tabular-nums">{percent}</span>
      <span aria-hidden className="dock-line origin-left bg-accent transition-transform duration-300" style={{ transform: `scaleX(${part})` }} />
    </button>
  )
}

// How far the song is, where there is no room for the slider.
function Line() {
  const { time, duration } = usePlayerTime()
  return <span aria-hidden className="dock-line origin-left bg-accent lg:hidden" style={{ transform: `scaleX(${duration ? Math.min(1, time / duration) : 0})` }} />
}
