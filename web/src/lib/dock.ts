import { useSyncExternalStore } from 'react'
import { onLayers, covered } from './layers'

// The bar at the bottom (components/Dock.tsx): what is in it now, and the
// messages it shows.

const listeners = new Set<() => void>()
const listen = (l: () => void) => {
  listeners.add(l)
  const off = onLayers(l)
  return () => (off(), void listeners.delete(l))
}
const tell = () => listeners.forEach((l) => l())

// ---- What has been chosen has the bar to itself ----

let choosing = 0
export function claim() {
  choosing++
  tell()
  return () => {
    choosing--
    tell()
  }
}
export const useChoosing = () => useSyncExternalStore(listen, () => choosing > 0)
// Whether a window or a viewer lies over the page, and so over the bar.
export const useCovered = () => useSyncExternalStore(listen, covered)

// ---- Activity ----

let shown = false
export const showActivity = (on: boolean) => {
  shown = on
  tell()
}
export const useActivityShown = () => useSyncExternalStore(listen, () => shown)

// ---- Messages ----

export type Message = { id: number; text: string; kind: 'info' | 'error'; action?: { label: string; run: () => void }; left: number }
const MAX = 3 // a hundred failed uploads are listed in Activity, not here
let next = 1
let messages: Message[] = []

// The last one is shown. When its time is over, the one before it comes back
// for what it had left: an Undo isn't lost because a copy finished meanwhile.
export function say(text: string, kind: Message['kind'] = 'info', action?: Message['action']): number {
  const rest = messages.filter((m) => m.text !== text && !(action && m.action) && (m.kind === 'error' || m.action))
  messages = [...rest, { id: next++, text, kind, action, left: timeOf({ kind, action }) }].slice(-MAX)
  tell()
  return next - 1
}
export function unsay(id: number) {
  messages = messages.filter((m) => m.id !== id)
  tell()
}
// Offers such as Undo leave when a window opens: they would lie over its buttons.
export function dropOffers() {
  if (!messages.some((m) => m.action)) return
  messages = messages.filter((m) => !m.action)
  tell()
}
export const timeOf = (m: Pick<Message, 'kind' | 'action'>) => (m.action ? 10_000 : m.kind === 'error' ? 7000 : 3500)
export const useMessage = () => useSyncExternalStore(listen, () => messages[messages.length - 1])
