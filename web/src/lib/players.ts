import { useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ApiError, request } from '../api'
import { say as toast, unsay } from './dock'
import { tr, trServer } from './i18n'
import { enqueue, nowPlaying, pause, play, playerState, playerTime, resume, seek, setElsewhere, setVolume, settled, skipBack, skipOn, volume, type Track } from './player'
import { FIXED } from './sound'
import { MODULES } from '../modules'

// The person's devices with Browsy open. Each says what it plays, and does
// what another tells it: that way what is chosen here plays there.

export type ToPlay = { module: string; items: string[]; at: number; seconds: number }
export type Player = { id: string; name: string; playing: boolean; blocked?: boolean; title?: string; artist?: string; cover?: string; seconds?: number; length?: number; volume: number; noVolume?: boolean; list?: ToPlay }
export type Tell = { do: 'play' | 'next' | 'last' | 'pause' | 'resume' | 'skip' | 'back' | 'seek' | 'volume' | 'give'; list?: ToPlay; volume?: number; to?: number }

// ---- this one ----

const KEY = 'browsy.device'
const some = () => [...crypto.getRandomValues(new Uint8Array(12))].map((b) => b.toString(16).padStart(2, '0')).join('')
const here = (() => {
  let d: { id: string; name: string } = { id: '', name: '' }
  try {
    d = { ...d, ...JSON.parse(localStorage.getItem(KEY) || '{}') }
  } catch {
    // A new one, then.
  }
  if (!/^[\w-]{8,40}$/.test(d.id)) {
    d.id = some()
    localStorage.setItem(KEY, JSON.stringify(d))
  }
  return d
})()
const tab = some() // this page: another may be open beside it
export const hereId = here.id
export const hereName = () => here.name
export function nameHere(name: string) {
  here.name = name.trim().slice(0, 60)
  localStorage.setItem(KEY, JSON.stringify(here))
  void sayNow()
}
export const eventsUrl = `/api/events?device=${here.id}&tab=${tab}`

// What plays here, for another device to go on with: a few before it too.
const MOST = 1000
export const canSend = (t?: Track | null) => MODULES.some((m) => m.play && t?.key.startsWith(`${m.id}:`))
function listOf(tracks: Track[], at: number, seconds = 0): ToPlay | undefined {
  if (!canSend(tracks[at])) return undefined
  const module = tracks[at].key.split(':')[0]
  const first = Math.max(0, at - 50)
  const part = tracks.slice(first, first + MOST)
  if (!part.every((t) => t.key.startsWith(`${module}:`))) return undefined
  return { module, items: part.map((t) => t.key.slice(module.length + 1)), at: at - first, seconds }
}
const listHere = () => listOf(playerState().tracks, playerState().at, playerTime())

async function sayNow(answer = 0, list?: ToPlay) {
  const t = nowPlaying()
  const { playing, blocked } = playerState()
  said = { playing, at: Date.now(), seconds: playerTime() }
  const now: Omit<Player, 'id'> = { name: here.name, playing, blocked, title: t?.title, artist: t?.artist, cover: t?.cover, seconds: playerTime(), length: t?.length, volume: volume(), noVolume: FIXED || undefined, list }
  await request('PUT', '/api/players', { tab, answer, now }).catch(() => {}) // it says it again as it connects
}
let said = { playing: false, at: 0, seconds: 0 }
export const connected = () => void ((here.name || nowPlaying()) && sayNow())

let asked = 0 // the message that wants a press

// Tells the others as what plays changes (components/PlayerBar).
let soon: ReturnType<typeof setTimeout> | undefined
export function changed() {
  if (asked && playerState().playing) unsay(asked), (asked = 0)
  clearTimeout(soon)
  soon = setTimeout(() => void sayNow(), 400)
}
// They count on by themselves: only a jump is news.
export function maybeMoved() {
  const { playing } = playerState()
  const expected = said.seconds + (said.playing ? (Date.now() - said.at) / 1000 : 0)
  if (playing && Math.abs(playerTime() - expected) > 4) changed()
}

export async function obey(ev: { tab?: string; id?: number; play?: Tell }) {
  const what = ev.play
  if (!what || ev.tab !== tab) return
  let list: ToPlay | undefined
  try {
    if (what.volume !== undefined && !FIXED) setVolume(what.volume)
    if (what.list) {
      setThere(null) // this is where it plays now
      const m = MODULES.find((x) => x.id === what.list!.module)
      if (m?.play) await (await m.play()).default(what.list, what.do as 'play' | 'next' | 'last')
    } else if (what.do === 'give') {
      if (playerState().playing) list = listHere()
      pause()
    } else if (what.do === 'pause') pause()
    else if (what.do === 'resume') resume()
    else if (what.do === 'skip') await skipOn()
    else if (what.do === 'back') skipBack()
    else if (what.do === 'seek') seek(what.to ?? 0)
    if (playerState().playing) await settled()
    const t = nowPlaying()
    if (playerState().blocked && t) asked = toast(tr('“{title}” was sent here. The browser wants a press before it plays.', { title: t.title }), 'info', { label: tr('Play'), run: resume })
  } catch {
    // What it says now tells how it went.
  }
  clearTimeout(soon)
  await sayNow(ev.id, list)
}

// ---- the others ----

export const usePlayers = (on: boolean) => useQuery({ queryKey: ['players'], queryFn: () => request<Player[]>('GET', '/api/players'), enabled: on, staleTime: 60_000 })
export const tell = (id: string, what: Tell) => request<Player>('POST', `/api/players/${id}`, what)

// Where what is chosen here plays: null is here.
const THERE = 'browsy.there'
type There = { id: string; name: string } | null
let there: There = (() => {
  try {
    return JSON.parse(sessionStorage.getItem(THERE) || 'null')
  } catch {
    return null
  }
})()
const listeners = new Set<() => void>()
export const useThere = () => useSyncExternalStore((l) => (listeners.add(l), () => void listeners.delete(l)), () => there)
export function setThere(to: There) {
  there = to
  if (to) sessionStorage.setItem(THERE, JSON.stringify(to))
  else sessionStorage.removeItem(THERE)
  listeners.forEach((l) => l())
}

const why = (e: unknown) => (e instanceof ApiError ? trServer(e.message) : tr('There is no connection.'))
const pressed = (p: Player) => p.blocked && toast(tr('{name} has it. The browser there wants one press on the page before it makes a sound.', { name: p.name }))

setElsewhere((tracks, how, at, seconds) => {
  const to = there
  const list = to && listOf(tracks, at, seconds)
  if (!to || !list) return false
  tell(to.id, { do: how, list }).then(
    (p) => (pressed(p), how !== 'play' && toast(tr('Added to what plays on {name}', { name: p.name }))),
    (e) =>
      toast(`${to.name}: ${why(e)}`, 'error', {
        label: tr('Play here'),
        run: () => {
          setThere(null)
          if (how === 'play') play(tracks, { at, from: seconds, source: { id: `here:${Date.now()}` }, shuffle: false })
          else enqueue(tracks, how, { id: 'here' })
        },
      }),
  )
  return true
})

// Goes on with what plays on another device, or here again.
export async function moveTo(to: There) {
  const from = there
  if (from?.id === to?.id) return
  try {
    let list: ToPlay | undefined
    if (from) list = (await tell(from.id, { do: 'give' }).catch(() => undefined))?.list
    else if (playerState().playing) list = listHere()
    if (to) {
      if (list) {
        const p = await tell(to.id, { do: 'play', list })
        if (!from) pause()
        pressed(p)
      }
      setThere(to)
    } else {
      setThere(null)
      const m = list && MODULES.find((x) => x.id === list.module)
      if (list && m?.play) await (await m.play()).default(list, 'play')
    }
  } catch (e) {
    toast(`${to?.name ?? ''} ${why(e)}`.trim(), 'error')
  }
}
