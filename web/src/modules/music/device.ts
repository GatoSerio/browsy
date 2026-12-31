import { useSyncExternalStore } from 'react'
import { ApiError } from '../../api'
import { setKeeper, type Source } from '../../lib/player'
import type { LyricLine } from '../../lib/subtitles'
import { coverUrl, idOf, musicApi, spare, streamUrl, type Album, type Artist, type Song } from './api'

// Music kept on this device, to hear it without a connection. The songs, and
// what was asked to be kept, are in the browser's own database; the covers
// are given by the service worker (public/kept-covers.js). What is played
// or marked meanwhile waits here until the server can be told.
//
// All of it belongs to one person: when another logs in here, or this one
// logs out, it is deleted.

export type KeptSong = { id: string; song: Song; size: number; refused?: boolean } // size 0: not here yet
export type KeptSet = { id: string; kind: 'album' | 'playlist' | 'songs'; name: string; by?: string; cover?: string; songs: string[] }
type Waiting = { n?: number; id: string } & ({ play: number } | { star: boolean })
// Why it stopped: over the limit set, no room on the device, or no connection.
type Stopped = '' | 'full' | 'room' | 'away'
export type Kept = { ready: boolean; songs: Map<string, KeptSong>; sets: KeptSet[]; busy: boolean; stopped: Stopped }

const COVERS = 'browsy-music-covers'
export const SINGLES = 'songs' // the set of songs kept one by one
export const canKeep = window.isSecureContext && 'serviceWorker' in navigator && 'indexedDB' in window

// The server isn't there, as opposed to saying no.
export const unreachable = (e: unknown) => !(e instanceof ApiError) || (e.status >= 502 && e.status <= 504)

// ---- what one chose ----

export type Choice = { whole: boolean; limit: number } // the files as they are; GB, 0 for no limit
const KEY = 'browsy.music.device'
export function choice(): Choice {
  try {
    return { whole: false, limit: 2, ...JSON.parse(localStorage.getItem(KEY) || '{}') }
  } catch {
    return { whole: false, limit: 2 }
  }
}
export function choose(c: Choice) {
  localStorage.setItem(KEY, JSON.stringify(c))
  put({})
  void pump()
}

// ---- the database ----

const waveKey = (id: string) => `${id}/wave` // among the words
type Store = 'songs' | 'sets' | 'sounds' | 'words' | 'waiting' | 'about'
let opening: Promise<IDBDatabase> | undefined
const open = () =>
  (opening ??= new Promise<IDBDatabase>((ok, no) => {
    const r = indexedDB.open('browsy-music', 1)
    r.onupgradeneeded = () => {
      const db = r.result
      db.createObjectStore('songs', { keyPath: 'id' })
      db.createObjectStore('sets', { keyPath: 'id' })
      db.createObjectStore('sounds')
      db.createObjectStore('words')
      db.createObjectStore('waiting', { keyPath: 'n', autoIncrement: true })
      db.createObjectStore('about')
    }
    r.onsuccess = () => ok(r.result)
    r.onerror = () => no(r.error)
  }).catch((e) => {
    opening = undefined
    throw e
  }))

// Does f in one go: all of it, or nothing.
async function write(stores: Store[], f: (s: (name: Store) => IDBObjectStore) => void) {
  const tx = (await open()).transaction(stores, 'readwrite')
  await new Promise<void>((ok, no) => {
    tx.oncomplete = () => ok()
    tx.onabort = tx.onerror = () => no(tx.error)
    f((name) => tx.objectStore(name))
  })
}
async function get<T>(store: Store, key?: string): Promise<T> {
  const s = (await open()).transaction(store).objectStore(store)
  const r = key === undefined ? s.getAll() : s.get(key)
  return new Promise((ok, no) => {
    r.onsuccess = () => ok(r.result as T)
    r.onerror = () => no(r.error)
  })
}

// ---- what there is ----

let now: Kept = { ready: false, songs: new Map(), sets: [], busy: false, stopped: '' }
let me: number | undefined // whose it is
const listeners = new Set<() => void>()
function put(p: Partial<Kept>) {
  now = { ...now, ...p }
  listeners.forEach((l) => l())
}
export const useKept = () =>
  useSyncExternalStore(
    (l) => (listeners.add(l), void ready(), () => void listeners.delete(l)),
    () => now,
  )
export const here = (id: string) => !!now.songs.get(id)?.size
export const keptBytes = (k = now) => [...k.songs.values()].reduce((n, x) => n + x.size, 0)
export const keptCount = () => [...now.songs.values()].filter((x) => x.size).length

async function read() {
  const [songs, sets] = await Promise.all([get<KeptSong[]>('songs'), get<KeptSet[]>('sets')])
  put({ songs: new Map(songs.map((x) => [x.id, x])), sets, ready: true })
}
let first: Promise<void> | undefined
export const ready = () =>
  (first ??= canKeep
    ? read().catch(() => put({ ready: true })) // private windows of some browsers
    : Promise.resolve(put({ ready: true })))

// Other tabs.
const others = 'BroadcastChannel' in window ? new BroadcastChannel('browsy-music') : null
let reading = 0
others?.addEventListener('message', () => {
  clearTimeout(reading)
  reading = window.setTimeout(() => void read().catch(() => {}), 300)
})
const tellOthers = () => others?.postMessage(0)

// One at a time, of all tabs. Without waiting, it isn't done if another is at it.
const locked = (name: string, f: () => Promise<void>, wait = true): Promise<void> =>
  navigator.locks ? navigator.locks.request(`browsy-music-${name}`, { ifAvailable: !wait }, (l) => (l ? f() : undefined)).then(() => {}) : f()

async function change(f: () => Promise<void>) {
  await ready()
  await locked('change', async () => {
    await read()
    await f()
    await read()
  })
  tellOthers()
}

// ---- keeping ----

const coversOf = (x: Song) => [coverUrl(x.coverArt), coverUrl(x.coverArt, 256)].filter((u): u is string => !!u)

// What no set has any more goes.
async function prune(sets: KeptSet[]) {
  const wanted = new Set(sets.flatMap((s) => s.songs))
  const gone = [...now.songs.keys()].filter((id) => !wanted.has(id))
  if (!gone.length) return
  await write(['songs', 'sounds', 'words'], (s) => gone.forEach((id) => (s('songs').delete(id), s('sounds').delete(id), s('words').delete(id), s('words').delete(waveKey(id)))))
  const covers = new Set([...now.songs.values()].filter((x) => wanted.has(x.id)).flatMap((x) => coversOf(x.song)))
  const cache = await caches.open(COVERS)
  for (const r of await cache.keys()) {
    const u = new URL(r.url)
    if (!covers.has(u.pathname + u.search)) await cache.delete(r)
  }
}

async function putSet(set: KeptSet, songs: Song[]) {
  const fresh = songs.filter((x) => !now.songs.has(x.id))
  await write(['sets', 'songs', 'about'], (s) => {
    s('sets').put(set)
    for (const x of fresh) s('songs').put({ id: x.id, song: x, size: 0 } satisfies KeptSong)
    if (me !== undefined) s('about').put(me, 'user')
  })
}

export async function keep(set: Omit<KeptSet, 'songs'>, songs: Song[]) {
  // So that the browser doesn't clear it by itself; it may say no.
  void navigator.storage?.persist?.().catch(() => {})
  keepApp()
  await change(async () => {
    const had = set.id === SINGLES ? (now.sets.find((x) => x.id === SINGLES)?.songs ?? []) : []
    await putSet({ ...set, songs: [...new Set([...had, ...songs.map((x) => x.id)])] }, songs)
  })
  void pump()
}
export async function letGo(id: string, song?: string) {
  await change(async () => {
    const set = now.sets.find((x) => x.id === id)
    if (!set) return
    const left = song ? set.songs.filter((x) => x !== song) : []
    await write(['sets'], (s) => (left.length ? s('sets').put({ ...set, songs: left }) : s('sets').delete(id)))
    await prune([...now.sets.filter((x) => x !== set), { ...set, songs: left }])
  })
  void pump() // there may be room now
}
export async function forget() {
  if (!canKeep) return
  await write(['songs', 'sets', 'sounds', 'words', 'waiting', 'about'], (s) => (['songs', 'sets', 'sounds', 'words', 'waiting', 'about'] as const).forEach((x) => s(x).clear())).catch(() => {})
  await caches.delete(COVERS).catch(() => {})
  await read().catch(() => {})
  tellOthers()
}

// The parts of the app that aren't kept for everyone (vite.config.ts): the
// service worker keeps them once asked for.
function keepApp() {
  for (const e of performance.getEntriesByType('resource')) if (/\/assets\/(module|language)-[^/]*\.js$/.test(e.name)) void fetch(e.name).catch(() => {})
}

const pause = (ms: number) => new Promise((r) => setTimeout(r, ms))
let asIs = false // the server doesn't convert

// About how large a song will be.
const guess = ({ song: x }: KeptSong, whole: boolean) => (whole || (x.suffix === 'mp3' && x.bitRate && x.bitRate <= 192) ? (x.size ?? 0) : x.duration * 24_000)

async function bring(k: KeptSong): Promise<Stopped> {
  const { whole, limit } = choice()
  const over = (n: number) => limit > 0 && keptBytes() + n > limit * 1024 ** 3
  if (over(guess(k, whole))) return 'full'
  const refuse = async () => {
    put({ songs: new Map(now.songs).set(k.id, { ...k, refused: true }) }) // until the page opens again
    return '' as const
  }
  let data: ArrayBuffer
  let type = ''
  try {
    for (let tries = 0; ; tries++) {
      const res = await fetch(streamUrl(k.id, whole ? 'raw' : 192), { credentials: 'same-origin' })
      if (res.status === 401 || res.status >= 500) return 'away'
      type = res.headers.get('Content-Type') ?? ''
      if (!res.ok || !type.startsWith('audio/')) return refuse()
      // It sends the file as it is when it is busy converting others.
      if (!whole && type !== 'audio/mpeg' && !asIs) {
        if (tries < 2) {
          await res.body?.cancel()
          await pause(3000)
          continue
        }
        asIs = true
      }
      data = await res.arrayBuffer()
      break
    }
  } catch {
    return 'away'
  }
  if (!data.byteLength) return refuse()
  if (over(data.byteLength)) return 'full'
  const words = await musicApi.lyrics(k.id).catch(() => [])
  const wave = await musicApi.wave(k.id).catch(() => [])
  try {
    const cache = await caches.open(COVERS)
    for (const u of coversOf(k.song))
      if (!(await cache.match(u))) {
        const r = await fetch(u)
        if (r.ok && r.headers.get('Content-Type')?.startsWith('image/')) await cache.put(u, r)
      }
  } catch {
    // Without its picture, then.
  }
  let kept = false
  try {
    await locked('change', async () => {
      await read()
      if (!now.sets.some((s) => s.songs.includes(k.id)) || !now.songs.has(k.id)) return // no longer wanted
      await write(['songs', 'sounds', 'words'], (s) => {
        s('sounds').put({ type, data }, k.id)
        s('words').put(words, k.id)
        s('words').put(wave, waveKey(k.id))
        s('songs').put({ id: k.id, song: now.songs.get(k.id)!.song, size: data.byteLength } satisfies KeptSong)
      })
      kept = true
    })
  } catch {
    return 'room'
  }
  if (kept) {
    put({ songs: new Map(now.songs).set(k.id, { id: k.id, song: now.songs.get(k.id)?.song ?? k.song, size: data.byteLength }) })
    tellOthers()
  }
  return ''
}

const nextToBring = () => {
  for (const s of now.sets)
    for (const id of s.songs) {
      const k = now.songs.get(id)
      if (k && !k.size && !k.refused) return k
    }
}
let again = 0
// Brings what isn't here yet, song by song, while Browsy is open.
async function pump() {
  if (!now.ready || now.busy || me === undefined || !nextToBring()) return
  clearTimeout(again)
  put({ busy: true, stopped: '' })
  let stopped = '' as Stopped
  try {
    await locked(
      'bring',
      async () => {
        const refused = new Set<string>()
        for (let k = nextToBring(); k && !stopped; k = nextToBring()) {
          if (refused.has(k.id)) {
            put({ songs: new Map(now.songs).set(k.id, { ...k, refused: true }) }) // read again since
            continue
          }
          stopped = await bring(k)
          if (!stopped && !here(k.id)) refused.add(k.id)
        }
      },
      false,
    )
  } finally {
    put({ busy: false, stopped })
  }
  if ((stopped as Stopped) === 'away') again = window.setTimeout(() => void pump(), 30_000)
}

// ---- playing ----

const urls = new Map<string, string>() // ready to play; the last few
async function soundOf(id: string): Promise<string | undefined> {
  const had = urls.get(id)
  if (had) return had
  const s = await get<{ type: string; data: ArrayBuffer } | undefined>('sounds', id).catch(() => undefined)
  if (!s) return
  const raced = urls.get(id)
  if (raced) return raced
  const url = URL.createObjectURL(new Blob([s.data], { type: s.type }))
  urls.set(id, url)
  // This one, the next, and the one going quiet.
  while (urls.size > 4) {
    const [old, u] = urls.entries().next().value!
    urls.delete(old)
    URL.revokeObjectURL(u)
  }
  return url
}
const music = (key: string) => (key.startsWith('music:') ? key.slice(6) : '')
setKeeper({
  has: (key) => here(music(key)),
  url: (key) => {
    const id = music(key)
    const u = urls.get(id)
    if (!u) return soundOf(id)
    urls.delete(id) // the last used
    urls.set(id, u)
    return u
  },
})
spare.wave = async (id) => (here(id) ? get<number[] | undefined>('words', waveKey(id)) : undefined)
spare.words = async (id) => (here(id) ? get<LyricLine[] | undefined>('words', id) : undefined)

// ---- telling the server ----

async function wait(w: Waiting) {
  if (!canKeep) return
  await write(['waiting', 'about'], (s) => {
    s('waiting').add(w)
    if (me !== undefined) s('about').put(me, 'user')
  }).catch(() => {})
}

export const report: Source['report'] = (t, what) => {
  const id = idOf(t)
  if (what === 'started') return void musicApi.scrobble(id, false).catch(() => {})
  const at = Date.now()
  musicApi.scrobble(id, true, at).then(
    () => void flush(),
    (e) => unreachable(e) && void wait({ id, play: at }),
  )
}

export async function star(id: string, on: boolean) {
  try {
    await musicApi.star(id, on)
  } catch (e) {
    if (!unreachable(e) || !canKeep) throw e
    await wait({ id, star: on })
  }
  const k = now.songs.get(id)
  if (!k) return
  const next = { ...k, song: { ...k.song, starred: on ? new Date().toISOString() : undefined } }
  put({ songs: new Map(now.songs).set(id, next) })
  await write(['songs'], (s) => s('songs').put({ ...next, refused: undefined })).catch(() => {})
}
// The favourites, or without a connection those that are here.
export async function starred(): Promise<{ artists: Artist[]; albums: Album[]; songs: Song[] }> {
  try {
    return await musicApi.starred()
  } catch (e) {
    await ready()
    if (!unreachable(e) || !now.songs.size) throw e
    return { artists: [], albums: [], songs: [...now.songs.values()].filter((x) => x.size && x.song.starred).map((x) => x.song) }
  }
}

const flush = () =>
  locked(
    'tell',
    async () => {
      for (const w of await get<Waiting[]>('waiting')) {
        try {
          await ('play' in w ? musicApi.scrobble(w.id, true, w.play) : musicApi.star(w.id, w.star))
        } catch (e) {
          if (unreachable(e) || (e instanceof ApiError && e.status === 401)) return
          // It says no: the song is gone, say.
        }
        await write(['waiting'], (s) => s('waiting').delete(w.n!))
      }
    },
    false,
  ).catch(() => {})

// ---- with a connection again ----

const EVERY = 3600_000
let checked = 0
// Songs the person no longer sees go, and albums and playlists follow those
// on the server.
async function check() {
  if (!now.songs.size || Date.now() - checked < EVERY) return
  checked = Date.now()
  try {
    const asked = new Set(now.songs.keys())
    const { songs, away } = await musicApi.onDevice([...asked])
    const known = new Map(songs.map((x) => [x.id, x]))
    const gone = new Set(away)
    const lists = new Map<string, Song[]>()
    for (const s of now.sets) {
      if (s.kind === 'songs') continue
      try {
        lists.set(s.id, s.kind === 'album' ? ((await musicApi.album(s.id)).song ?? []) : ((await musicApi.playlist(s.id)).entry ?? []))
      } catch (e) {
        if (unreachable(e)) throw e
        // Gone there: here it stays, with the songs one still sees.
      }
    }
    await change(async () => {
      const sets = now.sets.map((s) => {
        const l = lists.get(s.id)
        // An album whose disk is away for now keeps its songs.
        const stay = l ? s.songs.filter((id) => gone.has(id)) : s.songs.filter((id) => known.has(id) || gone.has(id) || !asked.has(id))
        return { ...s, songs: l ? [...new Set([...l.map((x) => x.id), ...stay])] : stay }
      })
      for (const l of lists.values()) for (const x of l) known.set(x.id, x)
      await write(['sets', 'songs'], (w) => {
        for (const s of sets) if (s.songs.length) w('sets').put(s)
        else w('sets').delete(s.id)
        for (const id of new Set(sets.flatMap((s) => s.songs))) {
          const x = known.get(id)
          if (x) w('songs').put({ id, song: x, size: now.songs.get(id)?.size ?? 0 } satisfies KeptSong)
        }
      })
      await prune(sets)
    })
  } catch {
    checked = 0
  }
}

async function catchUp() {
  if (me === undefined) return
  await flush()
  await check()
  void pump()
}
// start says who is logged in here.
export async function start(user: number) {
  if (!canKeep) return
  await ready()
  const whose = await get<number | undefined>('about', 'user').catch(() => undefined)
  if (whose !== undefined && whose !== user) await forget()
  me = user
  await catchUp()
}
// Before logging out.
export async function leave() {
  if (!canKeep) return
  await flush()
  me = undefined
  await forget()
}
addEventListener('online', () => void catchUp())
document.addEventListener('visibilitychange', () => !document.hidden && void pump())
