import { useSyncExternalStore } from 'react'
import { ApiError } from '../../api'
import { backdropUrl, fileUrl, liveUrl, moviesApi, pictureUrl, wordsUrl, type Card, type From, type Item } from './api'
import { canPlay, firstSound, likes, ways } from './choose'
import type { Said } from './keeper.worker'

// Films kept on this device, to see them without a connection. The films are
// files of the browser's own; what is known of them, their pictures and
// subtitles are in its database. One this browser plays comes as it is; the
// others in the box it can play, made by the server as it is sent.
//
// All of it belongs to one person: when another logs in here, or this one
// logs out, it is deleted.

type Words = { format: string; text: string }
export type KeptFilm = { id: string; item: Item; whole: boolean; sound?: number; how: string; got: number; done: boolean; at: number; seen: boolean; refused?: boolean }
type Extra = { id: string; pictures: Record<string, Blob>; words: Record<number, Words> }
type Waiting = { id: string; at: number; done: boolean; when: number }
type Stopped = '' | 'room' | 'away'
export type Kept = { ready: boolean; films: Map<string, KeptFilm>; busy: string; stopped: Stopped }

const DIR = 'movies'
export const canKeep = window.isSecureContext && 'indexedDB' in window && 'Worker' in window && !!navigator.storage?.getDirectory && 'serviceWorker' in navigator

// ---- the database ----

type Store = 'films' | 'extras' | 'waiting' | 'about'
const STORES: Store[] = ['films', 'extras', 'waiting', 'about']
let opening: Promise<IDBDatabase> | undefined
const open = () =>
  (opening ??= new Promise<IDBDatabase>((ok, no) => {
    const r = indexedDB.open('browsy-movies', 1)
    r.onupgradeneeded = () => {
      for (const s of ['films', 'extras', 'waiting']) r.result.createObjectStore(s, { keyPath: 'id' })
      r.result.createObjectStore('about')
    }
    r.onsuccess = () => ok(r.result)
    r.onerror = () => no(r.error)
  }).catch((e) => {
    opening = undefined
    throw e
  }))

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
const folder = async () => (await navigator.storage.getDirectory()).getDirectoryHandle(DIR, { create: true })

// ---- what there is ----

let now: Kept = { ready: false, films: new Map(), busy: '', stopped: '' }
let me: number | undefined
const listeners = new Set<() => void>()
function put(p: Partial<Kept>) {
  now = { ...now, ...p }
  listeners.forEach((l) => l())
}
const putFilm = (f: KeptFilm) => put({ films: new Map(now.films).set(f.id, f) })
export const useKept = () =>
  useSyncExternalStore(
    (l) => (listeners.add(l), void ready(), () => void listeners.delete(l)),
    () => now,
  )
export const keptCount = () => [...now.films.values()].filter((f) => f.done).length

// The files of those that are here, by name, for the player to have at once;
// and their pictures and subtitles.
const files = new Map<string, string>()
const extras = new Map<string, Extra & { urls: Record<string, string> }>()

async function read() {
  const [films, more] = await Promise.all([get<KeptFilm[]>('films'), get<Extra[]>('extras')])
  for (const f of films)
    if (f.done && !files.has(f.id)) {
      try {
        files.set(f.id, URL.createObjectURL(await (await (await folder()).getFileHandle(f.id)).getFile()))
      } catch {
        f.done = false // the browser threw it away
        f.got = 0
      }
    }
  for (const x of more) if (!extras.has(x.id)) extras.set(x.id, { ...x, urls: Object.fromEntries(Object.entries(x.pictures).map(([k, b]) => [k, URL.createObjectURL(b)])) })
  const here = new Set(films.map((f) => f.id))
  for (const id of [...files.keys(), ...extras.keys()]) if (!here.has(id)) drop(id)
  put({ films: new Map(films.map((f) => [f.id, f])), ready: true })
}
function drop(id: string) {
  const u = files.get(id)
  if (u) URL.revokeObjectURL(u)
  Object.values(extras.get(id)?.urls ?? {}).forEach((u) => URL.revokeObjectURL(u))
  files.delete(id)
  extras.delete(id)
}
let first: Promise<void> | undefined
export const ready = () => (first ??= canKeep ? read().catch(() => put({ ready: true })) : Promise.resolve(put({ ready: true })))

const others = 'BroadcastChannel' in window ? new BroadcastChannel('browsy-movies') : null
others?.addEventListener('message', () => void read().catch(() => {}))
const tellOthers = () => others?.postMessage(0)

// One tab at a time.
const alone = (name: string, f: () => Promise<void>) => (navigator.locks ? navigator.locks.request(`browsy-movies-${name}`, { ifAvailable: true }, (l) => (l ? f() : undefined)).then(() => {}) : f())

// ---- playing ----

// keptItem is a film as it is here: with the one sound that was kept.
export function keptItem(id: string): Item | undefined {
  const f = now.films.get(id)
  if (!f?.done || !files.has(id)) return
  const { item } = f
  const next = item.next && now.films.get(item.next.id)?.done ? item.next : navigator.onLine ? item.next : undefined
  const has = extras.get(id)?.words ?? {}
  return { ...item, position: f.at, next, file: { ...item.file!, audio: item.file!.audio.filter((s) => s.n === f.sound).map((s) => ({ ...s, first: true })), subtitles: item.file!.subtitles.filter((w) => has[w.n]), converts: false, video: undefined } }
}
export const device: From = {
  file: (id) => files.get(id) ?? '',
  words: async (id, n) => {
    const w = extras.get(id)?.words[n]
    return w ? new Response(w.text, { headers: w.format ? { 'X-Format': w.format } : {} }) : new Response('', { status: 404 })
  },
  wordsAtOnce: 0,
  picture: (c) => keptPicture(c) ?? pictureUrl(c),
  still: async () => 'yes',
}
export const keptPicture = (c: Card, wide?: boolean) => {
  const u = extras.get(c.id)?.urls
  return (wide && u?.backdrop) || u?.poster
}

// ---- keeping ----

// How a film would come, or nothing if this browser can't play it.
export function howOf(item: Item) {
  const file = item.file
  if (!file || !canKeep) return
  const sound = firstSound(file.audio, likes())
  const w = ways(file, sound, canPlay)[0]
  return w && { whole: w.how === 'direct', sound: sound?.n, how: w.sound as string }
}

export async function keep(items: Item[]) {
  void navigator.storage.persist?.().catch(() => {})
  await ready()
  const films = items.flatMap((item): KeptFilm[] => {
    const how = !now.films.has(item.id) && howOf(item)
    return how ? [{ id: item.id, item, ...how, got: 0, done: false, at: item.position ?? 0, seen: !!item.seen }] : []
  })
  await write(['films', 'about'], (s) => {
    films.forEach((f) => s('films').put(f))
    if (me !== undefined) s('about').put(me, 'user')
  })
  put({ films: new Map([...now.films, ...films.map((f) => [f.id, f] as const)]) })
  tellOthers()
  void pump()
}

let stop: (() => void) | undefined
export async function letGo(ids: string[]) {
  if (ids.includes(now.busy)) stop?.()
  await write(['films', 'extras'], (s) => ids.forEach((id) => (s('films').delete(id), s('extras').delete(id))))
  const dir = await folder()
  for (const id of ids) {
    drop(id)
    await dir.removeEntry(id).catch(() => {}) // still being written: pump sees to it
  }
  const films = new Map(now.films)
  ids.forEach((id) => films.delete(id))
  put({ films })
  tellOthers()
}

export async function forget() {
  if (!canKeep) return
  stop?.()
  for (const id of [...files.keys(), ...extras.keys()]) drop(id)
  await write(STORES, (s) => STORES.forEach((x) => s(x).clear())).catch(() => {})
  await navigator.storage
    .getDirectory()
    .then((d) => d.removeEntry(DIR, { recursive: true }))
    .catch(() => {})
  put({ films: new Map() })
  tellOthers()
}

// Pictures and subtitles, which are small.
async function bringExtras(f: KeptFilm): Promise<Extra> {
  const x: Extra = { id: f.id, pictures: {}, words: {} }
  const back = backdropUrl(f.item)
  for (const [k, u] of [['poster', pictureUrl(f.item)], ...(back ? [['backdrop', `${back}&size=small`]] : [])] as [string, string][]) {
    const r = await fetch(u, { credentials: 'same-origin' })
    if (r.ok) x.pictures[k] = await r.blob()
  }
  for (const w of f.item.file!.subtitles) {
    const r = await fetch(`${wordsUrl(f.id, w.n)}?at=0`, { credentials: 'same-origin' })
    if (r.ok) x.words[w.n] = { format: r.headers.get('X-Format') ?? '', text: await r.text() }
  }
  return x
}

async function bring(f: KeptFilm): Promise<Stopped> {
  const { quota = 0, usage = 0 } = (await navigator.storage.estimate().catch(() => undefined)) ?? {}
  if (quota && f.item.size! - f.got > quota - usage) return 'room'
  const worker = new Worker(new URL('./keeper.worker.ts', import.meta.url), { type: 'module' })
  const how = await new Promise<Said['end']>((ok) => {
    stop = () => ok('away')
    worker.onerror = () => ok('away')
    worker.onmessage = (e: MessageEvent<Said>) => {
      const was = now.films.get(f.id)
      if (was) putFilm({ ...was, got: e.data.got })
      if (e.data.end) ok(e.data.end)
    }
    worker.postMessage({ name: f.id, url: f.whole ? fileUrl(f.id) : liveUrl(f.id, 0, f.sound, f.how), size: f.whole ? f.item.size : 0 })
  })
  stop = undefined
  worker.terminate()
  const was = now.films.get(f.id)
  if (!was) {
    await (await folder()).removeEntry(f.id).catch(() => {}) // it was let go of meanwhile
    return ''
  }
  if (how === 'refused') {
    putFilm({ ...was, refused: true }) // until the page opens again
    return ''
  }
  if (how !== 'here') {
    await write(['films'], (s) => s('films').put({ ...was, refused: undefined }))
    return how!
  }
  let x: Extra
  try {
    x = await bringExtras(was)
  } catch {
    return 'away'
  }
  try {
    await write(['films', 'extras'], (s) => {
      s('films').put({ ...was, done: true, refused: undefined } satisfies KeptFilm)
      s('extras').put(x)
    })
  } catch {
    return 'room'
  }
  await read()
  tellOthers()
  return ''
}

let again = 0
const nextToBring = () => [...now.films.values()].find((f) => !f.done && !f.refused)
// Brings what isn't here yet, one by one, while Browsy is open.
async function pump() {
  if (!now.ready || now.busy || me === undefined || !nextToBring()) return
  clearTimeout(again)
  let stopped: Stopped = ''
  try {
    await alone('bring', async () => {
      for (let f = nextToBring(); f && !stopped; f = nextToBring()) {
        put({ busy: f.id, stopped: '' })
        stopped = await bring(f)
      }
    })
  } catch {
    stopped = 'away'
  } finally {
    put({ busy: '', stopped })
  }
  if ((stopped as Stopped) === 'away') again = window.setTimeout(() => void pump(), 30_000)
}
export const tryAgain = () => void pump()

// ---- telling the server ----

// tellPlace says where one is in a film: to the server, or if it isn't there,
// later.
export async function tellPlace(item: Item, at: number, done: boolean) {
  const f = now.films.get(item.id)
  if (f) {
    const seen = f.seen || (!!item.seconds && at > item.seconds * 0.9)
    const next = { ...f, at: item.seconds && at > item.seconds * 0.95 ? 0 : at, seen }
    putFilm(next)
    void write(['films'], (s) => s('films').put({ ...next, refused: undefined })).catch(() => {})
  }
  const heard = await moviesApi.place(item.id, at, done)
  if (heard) void flush()
  else if (f) await write(['waiting'], (s) => s('waiting').put({ id: item.id, at, done, when: Math.floor(Date.now() / 1000) } satisfies Waiting)).catch(() => {})
}
const flush = () =>
  alone('tell', async () => {
    for (const w of await get<Waiting[]>('waiting')) {
      if (!(await moviesApi.place(w.id, w.at, true, w.when))) return
      await write(['waiting'], (s) => s('waiting').delete(w.id))
    }
  }).catch(() => {})

// ---- with a connection again ----

const EVERY = 3600_000
let checked = 0
// Those the person no longer sees go; the others follow what the server knows.
async function check() {
  if (!now.films.size || Date.now() - checked < EVERY) return
  checked = Date.now()
  for (const f of [...now.films.values()]) {
    try {
      const item = await moviesApi.item(f.id)
      const cur = now.films.get(f.id)
      if (!cur) continue
      if (item.keeps === false) {
        await letGo([f.id])
        continue
      }
      const other = item.size !== cur.item.size // the file is another now: what is here stays as it was
      const next = { ...cur, item: other ? { ...cur.item, seen: item.seen, position: item.position } : item, at: item.position ?? 0, seen: !!item.seen, ...(other && !cur.done ? { item, got: 0 } : {}) }
      putFilm(next)
      await write(['films'], (s) => s('films').put({ ...next, refused: undefined }))
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) await letGo([f.id])
      else if (!(e instanceof ApiError)) return void (checked = 0)
    }
  }
}

async function catchUp() {
  if (me === undefined || !canKeep) return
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
