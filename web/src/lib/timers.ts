import { useEffect, useSyncExternalStore } from 'react'
import { tr } from './i18n'

// Kitchen timers. They belong to the page, not to the recipe on screen:
// leaving the recipe, or looking something up meanwhile, doesn't stop them,
// and neither does reloading. components/Timers.tsx shows them.

export interface RunningTimer {
  id: number
  label: string
  endsAt: number | null // null while paused
  left: number // seconds, while paused
  rang: boolean
}

const KEY = 'browsy.timers'
const RING_EVERY = 3000
const RINGS = 20 // a minute or so, unless dismissed

let list: RunningTimer[] = []
let shownHere = 0 // recipes on screen, which show the timers themselves
let version = 0
const listeners = new Set<() => void>()
let ticker: ReturnType<typeof setInterval> | undefined
let ringer: ReturnType<typeof setInterval> | undefined
let audio: AudioContext | null = null

try {
  const v = JSON.parse(sessionStorage.getItem(KEY) || '[]')
  if (Array.isArray(v)) list = v.filter((t) => t && typeof t.id === 'number' && !t.rang)
} catch {
  /* none kept */
}

function changed() {
  version++
  try {
    sessionStorage.setItem(KEY, JSON.stringify(list))
  } catch {
    /* they still run */
  }
  schedule()
  listeners.forEach((f) => f())
}

function schedule() {
  const running = list.some((t) => t.endsAt !== null && !t.rang)
  if (running && !ticker) ticker = setInterval(tick, 250)
  if (!running && ticker) {
    clearInterval(ticker)
    ticker = undefined
  }
  if (ringer && !list.some((t) => t.rang)) {
    clearInterval(ringer)
    ringer = undefined
  }
}

function tick() {
  const now = Date.now()
  const over = list.filter((t) => t.endsAt !== null && !t.rang && t.endsAt <= now)
  if (over.length) {
    list = list.map((t) => (over.includes(t) ? { ...t, rang: true } : t))
    startRinging()
    if (document.hidden) for (const t of over) void notify(tr('{label}: time’s up', { label: t.label }), tr('The timer has finished.'))
    return changed()
  }
  version++
  listeners.forEach((f) => f())
}

function startRinging() {
  clearInterval(ringer)
  let n = 1
  ring()
  ringer = setInterval(() => {
    if (n++ < RINGS) return ring()
    clearInterval(ringer)
    ringer = undefined
  }, RING_EVERY)
}

function ring() {
  if (audio)
    for (let i = 0; i < 3; i++) {
      const o = audio.createOscillator()
      const g = audio.createGain()
      const at = audio.currentTime + i * 0.4
      o.frequency.value = 880
      g.gain.setValueAtTime(0.25, at)
      g.gain.exponentialRampToValueAtTime(0.001, at + 0.3)
      o.connect(g).connect(audio.destination)
      o.start(at)
      o.stop(at + 0.3)
    }
  navigator.vibrate?.([300, 150, 300, 150, 300])
}

// Asks to show notifications. Answers with what went wrong, or nothing.
export async function mayNotify(): Promise<string | undefined> {
  if (typeof Notification === 'undefined') return window.isSecureContext ? tr('This browser can’t show notifications') : tr('Notifications need Browsy to be opened over HTTPS')
  const perm = Notification.permission === 'default' ? await Notification.requestPermission() : Notification.permission
  if (perm !== 'granted') return tr('Notifications are blocked for this site in your browser')
}

// A notification, where this site was already allowed to show them.
export async function notify(title: string, body: string) {
  if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return
  try {
    const reg = await navigator.serviceWorker?.getRegistration()
    if (reg) return void (await reg.showNotification(title, { body, tag: `${title}|${body}` }))
  } catch {
    /* below */
  }
  try {
    new Notification(title, { body })
  } catch {
    /* not possible here */
  }
}

export function startTimer(label: string, seconds: number) {
  // Made on a tap, so the browser lets it play later.
  if (!audio && typeof AudioContext !== 'undefined') audio = new AudioContext()
  void audio?.resume()
  list = [...list, { id: Math.max(0, ...list.map((t) => t.id)) + 1, label, endsAt: Date.now() + seconds * 1000, left: seconds, rang: false }]
  changed()
}

export function pauseTimer(id: number) {
  const now = Date.now()
  list = list.map((t) => (t.id !== id ? t : t.endsAt === null ? { ...t, endsAt: now + t.left * 1000 } : { ...t, endsAt: null, left: Math.max(0, (t.endsAt - now) / 1000) }))
  changed()
}

export function removeTimer(id: number) {
  list = list.filter((t) => t.id !== id)
  changed()
}

function subscribe(f: () => void) {
  listeners.add(f)
  schedule()
  return () => void listeners.delete(f)
}

export function useTimers() {
  useSyncExternalStore(subscribe, () => version)
  return { list, shownHere: shownHere > 0 }
}

// While a recipe is open it shows the timers, and the floating ones hide.
export function useTimersShown() {
  useEffect(() => {
    shownHere++
    version++
    listeners.forEach((f) => f())
    return () => {
      shownHere--
      version++
      listeners.forEach((f) => f())
    }
  }, [])
}
