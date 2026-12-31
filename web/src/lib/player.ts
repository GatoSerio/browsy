import { useSyncExternalStore, type ReactNode } from 'react'
import type { Chapter, MusicInfo } from '../api'
import { savePlace, type PlaceKeeper } from './place'
import { chapterAt, getSleep, loadSpeed, setSleep } from './playback'
import type { LyricLine } from './subtitles'
import { FIXED, evenness, getSound, onSound, watchMeter, wire } from './sound'
import { aheadCount, getWhole, reach, ready, want } from './ahead'
import { noteCut, type Cut } from './cuts'

// Browsy's one audio player. It isn't part of any page, so the music goes on
// as you move about; the bar at the bottom (PlayerBar) and the page of a song
// both show and move this same one.

export type Track = {
  key: string // the same file or song, wherever it is played from
  src: string
  other?: string // tried when the browser can't play src
  title: string
  artist?: string
  album?: string
  artists?: { name: string; page: string }[] // where each has a page
  albumPage?: string
  cover?: string
  spare?: string // the picture for a file without one of its own
  length?: number // seconds, before the file says
  tags?: string // where the title, artist and picture are read, as it starts
  page?: string // where it is shown; without one the player shows it
  long?: { min: number; place?: PlaceKeeper } // goes on where it was left, from this many seconds
  part?: { book: string; start: number; total: number; place?: PlaceKeeper } // a chapter of a book in many files, which is kept as one
  gain?: number // dB, from its tags
  whole?: boolean // small enough to be got before its turn
  spoken?: boolean // at the speed chosen for spoken things
  lyrics?: () => Promise<LyricLine[]> // all at 0 when they have no times
  wave?: () => Promise<number[]> // how loud each part is, 0 to 255
}

export type Source = {
  id: string // the same list again only moves within it
  more?: () => Promise<Track[]> // when it reaches the end
  report?: (t: Track, what: 'started' | 'played') => void // it counts as played at half
  actions?: (t: Track) => ReactNode // beside the title
  save?: (tracks: Track[]) => ReactNode // keeps the list, beside it
  about?: (t: Track) => ReactNode // all about it, where there is room
}

export type Repeat = 'off' | 'all' | 'one'
export type PlayerState = {
  tracks: Track[] // in the order they play
  at: number
  source: Source
  playing: boolean // wanted, also while it loads
  waiting: boolean // for the connection, long enough to say so
  blocked: boolean // the browser wants a press before it makes a sound
  failed: string | null // the key of the last that couldn't be played
  resumed: number | null // went on from here
  shuffle: boolean
  repeat: Repeat
}

const PREFS_KEY = 'browsy.player'
const prefs = (() => {
  try {
    return { shuffle: false, repeat: 'off' as Repeat, volume: 1, ...JSON.parse(localStorage.getItem(PREFS_KEY) || '{}') }
  } catch {
    return { shuffle: false, repeat: 'off' as Repeat, volume: 1 }
  }
})()
let chosen = !!prefs.shuffle
let loud = Math.min(1, Math.max(0, Number(prefs.volume ?? 1))) // as set by the person
const keepPrefs = () => localStorage.setItem(PREFS_KEY, JSON.stringify({ shuffle: chosen, repeat: state.repeat, volume: loud }))

const NOTHING: Source = { id: '' }
let state: PlayerState = { tracks: [], at: 0, source: NOTHING, playing: false, waiting: false, blocked: false, failed: null, resumed: null, shuffle: !!prefs.shuffle, repeat: prefs.repeat }
let sorted: Track[] = [] // in their own order, for when shuffle goes off
let clockNow = { time: 0, duration: 0, loaded: 0 } // loaded: how far it is here, in seconds

const listeners = new Set<() => void>()
const tick = new Set<() => void>()
const sub = (set: Set<() => void>) => (l: () => void) => (set.add(l), () => void set.delete(l))
const subState = sub(listeners)
const subTime = sub(tick)
function put(p: Partial<PlayerState>) {
  state = { ...state, ...p }
  listeners.forEach((l) => l())
}
export const usePlayer = () => useSyncExternalStore(subState, () => state)
export const usePlayerTime = () => useSyncExternalStore(subTime, () => clockNow)
export const playerState = () => state
export const playerTime = () => clockNow.time
export const nowPlaying = (s = state): Track | undefined => s.tracks[s.at]

// A book, in one file or many: it isn't shuffled, and is moved in by 30 seconds.
export const isBook = (t?: Track) => !!(t?.part || t?.long?.place)

// ---- where a long one was left ----

const RESUME_KEY = 'browsy.resume'
type Left = number | { at: number; t: number }
export const loadResume = (): Record<string, Left> => {
  try {
    return JSON.parse(localStorage.getItem(RESUME_KEY) || '{}')
  } catch {
    return {}
  }
}
export function saveResume(key: string, t: number | null) {
  const all = loadResume()
  delete all[key]
  if (t !== null) all[key] = { at: t, t: Date.now() }
  // The 100 most recent.
  const keys = Object.keys(all)
  for (const k of keys.slice(0, Math.max(0, keys.length - 100))) delete all[k]
  localStorage.setItem(RESUME_KEY, JSON.stringify(all))
}
// Where to go on from: the later of what this browser and the place's keeper
// have, unless it is right at the start or the end.
export function resumeAt(key: string, duration: number, place?: PlaceKeeper): number | null {
  const here = loadResume()[key]
  const [at, when] = typeof here === 'object' ? [here.at, here.t] : [here, 0]
  const t = place?.start && place.start.updated >= when ? place.start.at : at
  return t > 30 && t < duration - 30 ? t : null
}
export function leaveAt(key: string, time: number, duration: number, place?: PlaceKeeper) {
  const at = Math.floor(time)
  const ending = time > duration - 30
  saveResume(key, ending || at < 30 ? null : at)
  if (ending || at >= 30) place?.save({ at, progress: Math.min(1, time / duration), finished: ending })
}

// Where the book is, in seconds from its start. The browser may find a file
// longer or shorter than the server did, whose seconds are the ones kept.
const stretch = (t?: Track) => (t?.part && t.length && made && made.duration > 0 && made.duration < Infinity ? t.length / made.duration : 1)
export function bookTime(): number {
  const t = nowPlaying()
  if (!t?.part) return clockNow.time
  // Its last moment isn't yet the next chapter.
  return t.part.start + Math.min(clockNow.time * stretch(t), Math.max(0, (t.length ?? 0) - 0.2))
}
function leaveBook(p: NonNullable<Track['part']>, at: number) {
  if (at < 5) return // only opening it is no progress
  savePlace(p.book, { at: Math.floor(at), progress: Math.min(1, at / p.total), finished: at > p.total - Math.min(30, p.total / 20) }, p.place)
}

// ---- the sound ----

let made: HTMLAudioElement | null = null
let spare: HTMLAudioElement | null = null // made before, for the next blend
let chapters: { key: string; list: Chapter[] } = { key: '', list: [] }
let kept = 0 // when the place was last kept
let counted = false // this one already as played
let heard = 0 // seconds of it, without what was skipped
let lastTime = 0
let broken = 0 // songs in a row that couldn't be played
let watched = 0 // pages that show the song themselves
let bar = false // there is a bar to go on in

// What is kept on this device, and its address once it is ready to play.
type Keeper = { has: (key: string) => boolean; url: (key: string) => string | Promise<string | undefined> }
let keeper: Keeper | undefined
export const setKeeper = (k: Keeper) => void (keeper = k)
let coming: Track | null = null // being got ready: what the player says is of the one before

let fading: { stop: () => void } | null = null // the one before, on its way out

function audio(): HTMLAudioElement {
  if (made) return made
  made = newPlayer()
  addEventListener('pagehide', () => keepPlace())
  document.addEventListener('play', (e) => e.target !== made && !(e.target as HTMLMediaElement).muted && pause(), true)
  onSound(() => {
    level()
    if (made) wire(made)
  })
  return made
}

// level sets how loud the song plays: as chosen, evened out.
const level = () => {
  if (made && !fading) made.volume = loud * evenness(nowPlaying()?.gain)
}

// Two are made if songs blend into each other, else one. Only what the
// current one says counts.
function newPlayer(): HTMLAudioElement {
  const el = new Audio()
  el.preload = 'auto'
  const on = (name: string, f: () => void) => el.addEventListener(name, () => el === made && f())
  on('timeupdate', onTime)
  on('durationchange', onTime)
  on('progress', onTime)
  on('seeked', onTime)
  on('loadedmetadata', () => {
    const t = nowPlaying()
    if (!t) return
    el.playbackRate = t.spoken ? loadSpeed() : 1
    broken = 0
    const sent = from > 0 // to a moment of its own
    if (sent) el.currentTime = Math.max(0, Math.min(from / stretch(t), el.duration - 1))
    from = 0
    if (!sent && t.long && el.duration >= t.long.min) {
      const at = resumeAt(t.key, el.duration, t.long.place)
      if (at !== null) {
        el.currentTime = at
        put({ resumed: at })
        setTimeout(() => state.resumed === at && put({ resumed: null }), 10_000)
      }
    }
    onTime()
  })
  on('playing', () => {
    // Films and other players make way.
    document.querySelectorAll<HTMLMediaElement>('audio, video').forEach((x) => !x.muted && x.pause())
    if (!state.playing) put({ playing: true })
    if (rescuing && !el.error) calm() // the browser got there first
    if (FIXED) letGo()
    if (!holding) endCut()
  })
  on('waiting', () => {
    if (!state.playing || holding || rescuing) return
    if (clockNow.time >= 1 && Date.now() - moved > 1000) rough = Date.now()
    beginCut()
    hold()
  })
  on('pause', () => {
    if (coming || (holding && !FIXED) || rescuing || !el.paused) return
    keepPlace()
    // Not the pause between two songs, nor the one at the end.
    if (state.playing && !el.ended && el.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) put({ playing: false })
  })
  on('ended', onEnded)
  on('error', () => void onError())
  return el
}

// ---- a connection that comes and goes ----

const ROUGH = 10 * 60_000 // for so long after it fell short, more is waited for
let rough = -ROUGH // when it last did
let holding = 0 // the song waits until enough of it is here
let rescuing: AbortController | null = null // it broke off, and is taken up again
let stuck = 0 // times in a row it broke off at the same place
let stuckAt = -1
let moved = 0 // when someone last went to another moment
let cut: { began: number; first: boolean; what: Pick<Cut, 'title' | 'artist' | 'at' | 'lost'> } | null = null // no sound since

function beginCut(lost = false) {
  const t = nowPlaying()
  if (cut) cut.what.lost ||= lost
  else if (t && Date.now() - moved > 1000) cut = { began: Date.now(), first: !heard, what: { title: t.title, artist: t.artist, at: clockNow.time, lost } }
}
function endCut(gone = false) {
  const c = cut
  cut = null
  if (!c) return
  const ms = Date.now() - c.began
  // Every start takes a moment.
  if (gone || ms >= (c.first ? 1500 : 250)) noteCut({ ...c.what, when: c.began, ms, gone })
}

// How far the song is here, from where it plays.
function loadedTo(el: HTMLAudioElement): number {
  if (el.src.startsWith('blob:')) return el.duration || 0
  const b = el.buffered
  for (let i = 0; i < b.length; i++) if (b.start(i) <= el.currentTime + 0.5 && b.end(i) >= el.currentTime) return b.end(i)
  return el.currentTime
}
function enough(el: HTMLAudioElement, seconds: number): boolean {
  const to = loadedTo(el)
  if (to - el.currentTime >= seconds || (el.duration > 0 && to >= el.duration - 0.5)) return true
  // The browser stopped by itself, or can't tell how much there is.
  return el.networkState === HTMLMediaElement.NETWORK_IDLE ? el.readyState >= HTMLMediaElement.HAVE_FUTURE_DATA : el.readyState === HTMLMediaElement.HAVE_ENOUGH_DATA && !el.buffered.length
}

// hold keeps the song from starting until there is enough to go on with: a
// little, or more when the connection fell short before. iPhones wait by
// themselves, and may not start again once stopped with the screen locked:
// there it only watches.
function hold() {
  const el = audio()
  const need = () => (Date.now() - rough < ROUGH ? 10 : 2)
  if (holding || enough(el, need())) return
  const began = Date.now()
  let had = loadedTo(el)
  let grew = began
  let asked = false
  el.preload = 'auto'
  holding = window.setInterval(() => {
    const now = Date.now()
    if (now - began > 1500) rough = now
    if (now - began > 500 && !state.waiting) put({ waiting: true })
    const to = loadedTo(el)
    if (to > had) [had, grew] = [to, now]
    if (enough(el, need())) {
      letGo()
      if (!FIXED) start()
    } else if (now - grew > 8000) void rescue()
    else if (now - grew > 2000 && !asked) {
      asked = true
      const c = cut
      // Slow, or not there at all?
      void reach(el.src, 0).then((got) => got === 'away' && c && (c.what.lost = true))
    }
  }, 100)
  if (!FIXED) el.pause()
}
function letGo() {
  clearInterval(holding)
  holding = 0
  if (state.waiting) put({ waiting: false })
}
// calm forgets what was waited for: another song comes, or none.
function calm() {
  endCut()
  letGo()
  rescuing?.abort()
  rescuing = null
}

// The next that is on this device, when there is no connection.
const nextHere = () => (navigator.onLine || watched ? -1 : state.tracks.findIndex((x, i) => i > state.at && (keeper?.has(x.key) || ready(x.key))))

// rescue takes the song up again where it broke off, once there is a
// connection.
async function rescue() {
  const el = audio()
  const t = nowPlaying()
  if (!t) return
  letGo()
  rescuing?.abort()
  const mine = (rescuing = new AbortController())
  const src = el.src
  const at = from || el.currentTime * stretch(t)
  rough = Date.now()
  beginCut(true)
  put({ playing: true, waiting: true })
  stuck = Math.abs(at - stuckAt) < 1 ? stuck + 1 : 0
  stuckAt = at
  if (stuck > 5) {
    rescuing = null
    return cantPlay()
  }
  // Another of those here takes over, at once or when it lasts.
  const wait = nextHere() < 0 ? 120_000 : at < 1 ? 0 : 10_000
  const got = await reach(src, stuck ? wait + 1000 * stuck : wait, mine.signal)
  if (rescuing !== mine) return
  let now: string | undefined = src
  // A converted one can't be gone on with, but for the whole of it.
  if (got === 'yes' && at >= 1 && t.other && src === new URL(t.other, location.href).href) {
    const whole = await getWhole(src, mine.signal, 100 << 20)
    if (rescuing !== mine) return
    now = own = whole && URL.createObjectURL(whole)
  }
  if (got === 'away') {
    const kept = nextHere()
    endCut(true)
    calm()
    if (kept > 0) return go(kept)
    put({ playing: false })
    lost()
    return
  }
  rescuing = null
  put({ waiting: false })
  if (got === 'no' || !now) return cantPlay()
  el.src = now
  if (from || at) startAt(from || at)
  start()
}
let own: string | undefined // of the whole one, until another song comes
let lost = () => {}
export const onLost = (f: () => void) => void (lost = f) // says that it stopped

async function onError() {
  const el = audio()
  const t = nowPlaying()
  const src = el.getAttribute('src')
  if (!t || !src || rescuing) return
  letGo()
  if (!src.startsWith('blob:') && state.playing) {
    if (el.error?.code === MediaError.MEDIA_ERR_NETWORK) return rescue()
    // It looks the same whether the browser can't play it or can't get it.
    const got = await reach(src, 0)
    if (made !== el || el.getAttribute('src') !== src || !el.error || rescuing || !state.playing) return
    if (got === 'away') return rescue()
  }
  cantPlay()
}

// cantPlay tries it converted, then goes on to the next.
function cantPlay() {
  const el = audio()
  const t = nowPlaying()
  if (!t) return
  if (t.other && el.src !== new URL(t.other, location.href).href) {
    el.src = t.other
    if (state.playing) start()
    return
  }
  put({ failed: t.key, waiting: false })
  // A page that shows it says so. In the bar the next one is tried.
  if (!watched && !t.part && ++broken < Math.min(5, state.tracks.length)) next(true)
  else put({ playing: false })
}

// Gets the next ones, while this one has what it needs.
function getAhead() {
  const el = made
  const n = aheadCount()
  const next = state.tracks.slice(state.at + 1, state.at + 1 + n).filter((t) => t.whole && !keeper?.has(t.key))
  const keep = [state.tracks[state.at - 1]?.key, nowPlaying()?.key].filter((k) => k !== undefined)
  want(next, keep, !!el && state.playing && !holding && !rescuing && !coming && enough(el, 15))
}

// blend starts the next song while this one goes quiet.
function blend(seconds: number) {
  const old = made!
  const from = old.volume
  made = spare ?? newPlayer()
  spare = null
  wire(made)
  const began = Date.now()
  const id = setInterval(() => {
    const x = Math.min(1, (Date.now() - began) / 1000 / seconds)
    // As loud together as either alone.
    old.volume = from * Math.cos((x * Math.PI) / 2)
    made!.volume = loud * evenness(nowPlaying()?.gain) * Math.sin((x * Math.PI) / 2)
    if (x === 1) end()
  }, 50)
  const end = () => {
    clearInterval(id)
    fading = null
    old.pause()
    old.removeAttribute('src')
    old.load()
    spare = old
    level()
  }
  made.volume = 0
  fading = { stop: end }
  put({ at: state.at + 1 })
  load(true)
}

const start = () => {
  if (rescuing) return // it starts by itself
  wire(audio())
  audio()
    .play()
    .catch((e) => {
      if (e?.name !== 'NotAllowedError') return // the browser wants a press first
      calm()
      put({ playing: false, blocked: true })
    })
  if (audio().readyState < HTMLMediaElement.HAVE_FUTURE_DATA) beginCut()
  hold()
}

function onTime() {
  if (coming) return
  const el = audio()
  const t = nowPlaying()
  const duration = Number.isFinite(el.duration) && el.duration > 0 ? el.duration : (t?.length ?? 0)
  const before = lastTime
  lastTime = el.currentTime
  if (from) return // it isn't there yet
  const loaded = Math.min(loadedTo(el), duration)
  if (el.currentTime !== clockNow.time || duration !== clockNow.duration || loaded !== clockNow.loaded) {
    clockNow = { time: el.currentTime, duration, loaded }
    tick.forEach((l) => l())
    position()
  }
  if (!t || el.paused) return
  getAhead()
  const step = lastTime - before
  if (step > 0 && step < 2) heard += step
  if (!counted && duration > 0 && heard >= Math.min(duration / 2, 240)) {
    counted = true
    state.source.report?.(t, 'played')
  }
  if (Date.now() - kept >= 5000) keepPlace()
  const { blend: over } = getSound()
  const left = el.duration - el.currentTime
  const after = state.tracks[state.at + 1]
  const asleep = getSleep()
  // Songs only: not what is spoken or long, nor when it should stop here.
  if (over && !fading && after && left > 0.3 && left <= over && el.duration > over * 3 && state.repeat !== 'one' && !t.part && !(t.long && el.duration >= t.long.min) && !(asleep && 'endOf' in asleep)) return blend(Math.min(over, left))
  const s = getSleep()
  if (!s) return
  const list = chapters.key === t.key ? chapters.list : []
  // Played (not jumped) into the next chapter.
  if ('until' in s ? Date.now() >= s.until : s.endOf === 'chapter' && step > 0 && step < 2 && chapterAt(list, lastTime) > chapterAt(list, before)) {
    setSleep(null)
    pause()
  }
}

function keepPlace() {
  const el = audio()
  const t = nowPlaying()
  if (t?.part) {
    kept = Date.now()
    return leaveBook(t.part, bookTime())
  }
  if (!t?.long || !(el.duration >= t.long.min) || !el.currentTime) return
  kept = Date.now()
  leaveAt(t.key, el.currentTime, el.duration, t.long.place)
}

function onEnded() {
  if (coming) return
  const el = audio()
  const t = nowPlaying()
  if (!t) return
  if (t.long && el.duration >= t.long.min) {
    saveResume(t.key, null)
    t.long.place?.save({ at: Math.floor(el.duration), progress: 1, finished: true })
  }
  const s = getSleep()
  if (t.part) {
    const last = t.part.start + (t.length ?? 0) >= t.part.total - 0.5
    if (last) leaveBook(t.part, t.part.total)
    if (s && 'endOf' in s && (last || s.endOf === 'chapter')) {
      setSleep(null)
      return last || state.at + 1 >= state.tracks.length ? put({ playing: false }) : go(state.at + 1, false)
    }
    return void next(true)
  }
  if (s && 'endOf' in s && s.endOf === 'track') {
    setSleep(null)
    put({ playing: false })
    return
  }
  if (state.repeat === 'one') {
    load(true)
    return
  }
  next(true)
}

// load puts the song at state.at in the player.
function load(play: boolean) {
  const t = nowPlaying()
  if (!t) return
  const el = audio()
  calm()
  if (own) URL.revokeObjectURL(own)
  own = undefined
  heard = lastTime = from = stuck = 0
  stuckAt = -1
  counted = false
  clockNow = { time: 0, duration: t.length ?? 0, loaded: 0 }
  tick.forEach((l) => l())
  el.preload = play ? 'auto' : 'metadata'
  const give = (src: string) => {
    el.src = src
    el.defaultPlaybackRate = el.playbackRate = t.spoken ? loadSpeed() : 1
  }
  coming = null
  const src = keeper?.has(t.key) ? keeper.url(t.key) : (ready(t.key) ?? t.src)
  if (typeof src === 'string') give(src)
  else {
    coming = t
    src.then((u) => {
      if (coming !== t) return
      coming = null
      give(u ?? t.src)
      if (state.playing) start()
    })
  }
  level()
  put({ playing: play, blocked: false, resumed: null, failed: null })
  if (play) {
    if (!coming) start()
    state.source.report?.(t, 'started')
  }
  describe()
  if (t.tags) readTags(t)
  // The next, so that it starts at once, also with the phone locked.
  const after = state.tracks[state.at + 1]
  if (after && keeper?.has(after.key)) void keeper.url(after.key)
}

const shuffled = (list: Track[]) => {
  const a = [...list]
  for (let i = a.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    ;[a[i], a[j]] = [a[j], a[i]]
  }
  return a
}

function go(at: number, playing = true, seconds = 0) {
  fading?.stop()
  keepPlace()
  put({ at })
  load(playing)
  if (seconds) startAt(seconds)
}

// ---- what pages and the bar ask for ----

// Where another device plays what is chosen here (players.ts), this sends it.
type Elsewhere = (tracks: Track[], how: 'play' | 'next' | 'last', at: number, seconds: number) => boolean
let elsewhere: Elsewhere | undefined
export const setElsewhere = (f: Elsewhere) => void (elsewhere = f)

// Once it makes a sound, or can't without a press, or takes long.
export async function settled() {
  for (let i = 0; i < 40 && state.playing && !(made && !made.paused && made.readyState > 2); i++) await new Promise((r) => setTimeout(r, 100))
}

// play starts a list, at one of its songs (or any, shuffled). The song that
// plays already goes on.
export function play(tracks: Track[], opts: { at?: number; source: Source; shuffle?: boolean; from?: number }) {
  if (!tracks.length) return
  const known = state.source.id === opts.source.id
  // Shuffling one list says nothing about the next: that goes by the button.
  const shuffle = opts.shuffle ?? (known ? state.shuffle : chosen)
  const same = known && sorted.length === tracks.length && sorted.every((t, i) => t.key === tracks[i].key)
  const first = opts.at ?? (shuffle ? Math.floor(Math.random() * tracks.length) : 0)
  if (elsewhere?.(shuffle ? [tracks[first], ...shuffled(tracks.filter((_, i) => i !== first))] : tracks, 'play', shuffle ? 0 : first, opts.from ?? 0)) return
  const key = tracks[first].key
  const now = nowPlaying()?.key
  if (same && opts.at !== undefined && opts.shuffle === undefined) {
    const at = state.tracks.indexOf(sorted[first])
    if (at === state.at && now === key) resume()
    else go(at, true, opts.from)
    return
  }
  const goesOn = opts.at !== undefined && now === key
  if (!goesOn) {
    fading?.stop()
    keepPlace()
  }
  sorted = tracks
  const list = shuffle ? [tracks[first], ...shuffled(tracks.filter((_, i) => i !== first))] : tracks
  put({ tracks: list, at: shuffle ? 0 : first, source: opts.source, shuffle })
  if (goesOn) return resume()
  load(true)
  if (opts.from) startAt(opts.from)
}

// restore puts back a list left elsewhere, stopped where it was.
let from = 0 // seconds to start the one loaded at
function startAt(seconds: number) {
  from = seconds
  clockNow = { ...clockNow, time: seconds }
  tick.forEach((l) => l())
}
export function restore(tracks: Track[], at: number, seconds: number, source: Source) {
  if (!tracks[at]) return
  fading?.stop()
  sorted = tracks
  put({ tracks, at, source, shuffle: false })
  load(false)
  startAt(seconds)
}

export function resume() {
  if (!nowPlaying()) return
  put({ playing: true, blocked: false })
  if (coming) return // it starts by itself
  const el = audio()
  if (rescuing) return
  if (el.error) return void rescue()
  start()
}
export function pause() {
  if (!made) return
  if (state.playing) put({ playing: false })
  calm()
  fading?.stop()
  made.pause()
}
export const toggle = () => (state.playing ? pause() : resume())

let asking = false
export async function next(auto = false) {
  if (state.at + 1 < state.tracks.length) return go(state.at + 1)
  const { source } = state
  if (source.more && !asking) {
    asking = true
    const more = await source.more().catch(() => [])
    asking = false
    if (state.source !== source) return
    if (more.length) {
      sorted = [...sorted, ...more]
      put({ tracks: [...state.tracks, ...more] })
      return go(state.at + 1)
    }
  }
  if (!state.tracks.length) return
  const book = !!nowPlaying()?.part // which has an end
  if (auto && (state.repeat !== 'all' || book)) return put({ playing: false })
  if (book) return
  if (state.tracks.length === 1 && !auto) return
  if (state.shuffle) put({ tracks: shuffled(state.tracks) })
  go(0)
}
export function back() {
  const el = audio()
  if (el.currentTime > 3 || state.tracks.length < 2 || (state.at === 0 && nowPlaying()?.part)) el.currentTime = 0
  else go(state.at > 0 ? state.at - 1 : state.tracks.length - 1)
}
export { next as skipOn, back as skipBack }
export const jump = (i: number) => (i === state.at ? resume() : go(i))

export function seek(t: number) {
  const el = audio()
  moved = Date.now()
  if (rescuing || from) return startAt(t) // once it is there again
  el.currentTime = t
  clockNow = { ...clockNow, time: t }
  tick.forEach((l) => l())
}

// Goes to a moment of the book that plays, which may be in another file.
export function seekBook(at: number) {
  const now = nowPlaying()?.part
  if (!now) return seek(at)
  const to = Math.max(0, Math.min(at, now.total - 1))
  const i = state.tracks.findLastIndex((t) => t.part?.book === now.book && t.part.start <= to + 0.05)
  if (i < 0) return
  const within = Math.max(0, to - state.tracks[i].part!.start)
  if (i !== state.at || audio().error) return go(i, true, within)
  seek(within / stretch(state.tracks[i]))
  keepPlace()
}
// On, or back, some seconds.
export function skip(by: number) {
  if (nowPlaying()?.part) seekBook(bookTime() + by)
  else seek(Math.max(0, Math.min(clockNow.time + by, clockNow.duration - 1)))
}

// Adds songs after this one, or at the end. With nothing playing they start.
export function enqueue(tracks: Track[], where: 'next' | 'last', source: Source) {
  if (!tracks.length) return
  if (elsewhere?.(tracks, where, 0, 0)) return
  tracks = tracks.map((t) => ({ ...t })) // one can be there twice
  if (!state.tracks.length) return play(tracks, { source, shuffle: false })
  const i = where === 'next' ? state.at + 1 : state.tracks.length
  put({ tracks: [...state.tracks.slice(0, i), ...tracks, ...state.tracks.slice(i)], source: { ...state.source, id: state.source.id + '+' } })
  const j = where === 'next' ? sorted.findIndex((t) => t === nowPlaying()) + 1 : sorted.length
  sorted = [...sorted.slice(0, j), ...tracks, ...sorted.slice(j)]
}
export function dequeue(i: number) {
  const t = state.tracks[i]
  if (!t || i === state.at) return
  sorted = sorted.filter((x) => x !== t)
  put({ tracks: state.tracks.filter((_, j) => j !== i), at: i < state.at ? state.at - 1 : state.at, source: { ...state.source, id: state.source.id + '+' } })
}

// Puts one that comes later in another place among those.
export function move(i: number, to: number) {
  to = Math.max(state.at + 1, Math.min(state.tracks.length - 1, to))
  if (i <= state.at || i === to || !state.tracks[i]) return
  const list = [...state.tracks]
  list.splice(to, 0, ...list.splice(i, 1))
  if (!state.shuffle) sorted = list
  put({ tracks: list, source: { ...state.source, id: state.source.id + '+' } })
}
// Takes out all but the one that plays, and gives a way back.
export function clear() {
  const now = nowPlaying()
  if (!now) return
  const was = { tracks: state.tracks, at: state.at, source: state.source }
  const order = sorted
  sorted = [now]
  put({ tracks: [now], at: 0, source: { ...state.source, id: state.source.id + '+', more: undefined } })
  return () => {
    if (nowPlaying() !== now) return
    sorted = order
    put(was)
  }
}

export function setShuffle(on: boolean) {
  const now = nowPlaying()
  if (now?.part) return
  chosen = on
  if (now && on) put({ shuffle: on, tracks: [now, ...shuffled(state.tracks.filter((t) => t !== now))], at: 0 })
  else if (now) put({ shuffle: on, tracks: sorted, at: Math.max(0, sorted.indexOf(now)) })
  else put({ shuffle: on })
  keepPrefs()
}
export function setRepeat(repeat: Repeat) {
  put({ repeat })
  keepPrefs()
}
export const volume = () => loud
export const meter = () => watchMeter(audio())
export function setVolume(v: number) {
  loud = v
  level()
  keepPrefs()
  put({}) // so that what shows it draws again
}
export function setSpeed(v: number) {
  if (nowPlaying()?.spoken) audio().defaultPlaybackRate = audio().playbackRate = v
}
export const setChapters = (key: string, list: Chapter[]) => void (chapters = { key, list })
export const startOver = () => {
  seek(0)
  put({ resumed: null })
}

export function stop() {
  if (!made || !state.tracks.length) return
  coming = null
  fading?.stop()
  keepPlace()
  calm()
  want([], [], false)
  put({ tracks: [], at: 0, source: NOTHING, playing: false, resumed: null, failed: null })
  sorted = []
  made.pause()
  made.removeAttribute('src')
  made.load()
  describe()
}

// A page that shows the song itself says so while it does. When it goes, a
// song that plays goes on in the bar; one that doesn't is let go.
export function watching() {
  watched++
  return () => {
    watched--
    // After the page of the next song, if that is what comes.
    setTimeout(() => !watched && (!bar || !state.playing) && stop(), 0)
  }
}
export function withBar() {
  bar = true
  return () => {
    bar = false
    // Unless another comes in its place, with the connection say.
    setTimeout(() => !bar && !watched && stop(), 0)
  }
}

// ---- titles, and the phone's lock screen ----

async function readTags(t: Track) {
  const i = (await fetch(t.tags!).then((r) => (r.ok ? r.json() : null), () => null)) as MusicInfo | null
  if (!i) return
  const now: Track = { ...t, tags: undefined, title: i.title || t.title, artist: i.artist || i.albumArtist || t.artist, album: i.album || t.album, gain: i.trackGain, cover: i.picture ? t.cover : t.spare }
  const swap = (l: Track[]) => l.map((x) => (x === t ? now : x))
  sorted = swap(sorted)
  put({ tracks: swap(state.tracks) })
  level()
  describe()
}

function describe() {
  if (!('mediaSession' in navigator)) return
  const ms = navigator.mediaSession
  const t = nowPlaying()
  const on = (a: MediaSessionAction, f: MediaSessionActionHandler | null) => {
    try {
      ms.setActionHandler(a, f)
    } catch {
      // Not in this browser.
    }
  }
  ms.metadata = t ? new MediaMetadata({ title: t.title, artist: t.artist ?? '', album: t.album ?? '', artwork: t.cover ? [{ src: new URL(t.cover, location.href).href }] : [] }) : null
  on('play', t ? resume : null)
  on('pause', t ? pause : null)
  on('nexttrack', state.tracks.length > 1 || state.source.more ? () => void next() : null)
  on('previoustrack', t ? back : null)
  on('seekbackward', isBook(t) ? () => skip(-30) : null)
  on('seekforward', isBook(t) ? () => skip(30) : null)
  on('seekto', t ? (d) => d.seekTime !== undefined && seek(d.seekTime) : null)
}
function position() {
  const el = audio()
  if (!('mediaSession' in navigator) || !Number.isFinite(el.duration) || el.duration <= 0) return
  try {
    navigator.mediaSession.setPositionState({ duration: el.duration, playbackRate: el.playbackRate, position: Math.min(el.currentTime, el.duration) })
  } catch {
    // Not in this browser.
  }
}
