// The songs that come next, got whole while this one plays: they then start
// at once, and a connection that comes and goes isn't heard.

import { useSyncExternalStore } from 'react'
import { FIXED } from './sound'

export const ALL = 1000 // the rest of the list
export const AHEAD = [0, 1, 3, ALL]
const KEY = 'browsy.player.ahead'
// All together, in bytes. Phones by Apple close a page that has too much.
const ROOM = (FIXED ? 150 : 500) << 20

const load = () => {
  try {
    const n = JSON.parse(localStorage.getItem(KEY) ?? '3')
    return AHEAD.includes(n) ? (n as number) : 3
  } catch {
    return 3
  }
}
let many = load()
const listeners = new Set<() => void>()
export const aheadCount = () => many
export const useAhead = () => useSyncExternalStore((l) => (listeners.add(l), () => void listeners.delete(l)), aheadCount)
export function setAhead(n: number) {
  many = n
  localStorage.setItem(KEY, JSON.stringify(n))
  listeners.forEach((l) => l())
}

// ---- getting something in spite of the connection ----

const sleep = (ms: number, signal?: AbortSignal) =>
  new Promise<void>((done) => {
    const end = () => {
      clearTimeout(id)
      removeEventListener('online', end)
      signal?.removeEventListener('abort', end)
      done()
    }
    const id = setTimeout(end, ms)
    addEventListener('online', end)
    signal?.addEventListener('abort', end)
  })
const pauses = [1000, 2000, 4000, 8000]
const busy = (status: number) => status === 429 || status >= 502 // the server, or what is before it, for now

// Whether the server gives this: it waits for the connection so many ms.
export async function reach(src: string, ms: number, signal?: AbortSignal): Promise<'yes' | 'no' | 'away'> {
  const until = Date.now() + ms
  for (let i = 0; ; i++) {
    const late = AbortSignal.timeout(8000)
    try {
      const res = await fetch(src, { headers: { Range: 'bytes=0-0' }, cache: 'no-store', credentials: 'same-origin', signal: signal ? AbortSignal.any([signal, late]) : late })
      res.body?.cancel().catch(() => {})
      if (!busy(res.status)) return res.ok ? 'yes' : 'no'
    } catch {
      // No connection.
    }
    if (signal?.aborted || Date.now() >= until) return 'away'
    await sleep(pauses[Math.min(i, pauses.length - 1)], signal)
  }
}

type Part = { chunks: BlobPart[]; size: number; tag: string; type: string }
const nothing = (): Part => ({ chunks: [], size: 0, tag: '', type: '' })

// Gets a file whole, going on from what is there each time it breaks off.
// Nothing when the server won't give it, or there is no room.
export async function getWhole(src: string, signal: AbortSignal, room: number, p: Part = nothing()): Promise<Blob | undefined> {
  for (let i = 0; !signal.aborted; ) {
    const quiet = new AbortController()
    let id = 0
    const heard = () => {
      clearTimeout(id)
      id = window.setTimeout(() => quiet.abort(), 15_000)
    }
    heard()
    try {
      const on = p.size && p.tag ? { Range: `bytes=${p.size}-`, 'If-Range': p.tag } : undefined
      const res = await fetch(src, { headers: on, cache: 'no-store', credentials: 'same-origin', signal: AbortSignal.any([signal, quiet.signal]) })
      if (!res.ok && !busy(res.status)) return
      if (res.ok && res.body) {
        if (res.status !== 206) Object.assign(p, nothing())
        p.tag = res.headers.get('ETag') ?? ''
        p.type = res.headers.get('Content-Type') ?? ''
        if (p.size + Number(res.headers.get('Content-Length')) > room) return
        const from = res.body.getReader()
        for (;;) {
          const { done, value } = await from.read()
          if (done) return new Blob(p.chunks, { type: p.type })
          heard()
          i = 0
          p.chunks.push(value)
          p.size += value.length
          if (p.size > room) return void from.cancel()
        }
      }
    } catch {
      // It broke off.
    } finally {
      clearTimeout(id)
    }
    await sleep(pauses[Math.min(i++, pauses.length - 1)], signal)
  }
}

// ---- the songs that come next ----

type Song = { key: string; src: string }
const here = new Map<string, { url: string; size: number }>()
const parts = new Map<string, Part>() // begun
const refused = new Set<string>() // not to be had whole
let going: { key: string; stop: AbortController } | null = null

export const ready = (key: string) => here.get(key)?.url

// want says which come next, and which to hold on to. They are got one at a
// time, and only while the song that plays doesn't need the connection.
export function want(next: Song[], keep: string[], free: boolean) {
  const wanted = new Set([...next.map((s) => s.key), ...keep])
  for (const [key, { url }] of here)
    if (!wanted.has(key)) {
      URL.revokeObjectURL(url)
      here.delete(key)
    }
  const coming = new Set(next.map((s) => s.key))
  for (const key of parts.keys()) if (!coming.has(key)) parts.delete(key)
  for (const key of refused) if (!coming.has(key)) refused.delete(key)
  if (going && (!free || !coming.has(going.key))) {
    going.stop.abort()
    going = null
  }
  if (!free || going) return
  const song = next.find((s) => !here.has(s.key) && !refused.has(s.key))
  if (song) void get(song)
}

async function get({ key, src }: Song) {
  const mine = (going = { key, stop: new AbortController() })
  const part = parts.get(key) ?? nothing()
  parts.set(key, part)
  let used = 0
  for (const s of here.values()) used += s.size
  const blob = await getWhole(src, mine.stop.signal, ROOM - used, part)
  if (going !== mine) return
  going = null
  parts.delete(key)
  if (blob) here.set(key, { url: URL.createObjectURL(blob), size: blob.size })
  else refused.add(key)
}
