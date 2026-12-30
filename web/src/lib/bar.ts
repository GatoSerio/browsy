// What the bar of the player shows, and what a press on the song there opens.
// In this browser only.

import { useSyncExternalStore } from 'react'

export type BarButton = 'heart' | 'back' | 'order' | 'volume' | 'sound' | 'mini'
export type BarOpens = 'player' | 'full' | 'mini'
type Bar = { without: BarButton[]; opens: BarOpens }

const KEY = 'browsy.player.bar'
const load = (): Bar => {
  const usual: Bar = { without: [], opens: 'player' }
  try {
    const b = { ...usual, ...JSON.parse(localStorage.getItem(KEY) || '{}') }
    return Array.isArray(b.without) ? b : usual
  } catch {
    return usual
  }
}
let bar = load()
const listeners = new Set<() => void>()
export const useBar = () => useSyncExternalStore((l) => (listeners.add(l), () => void listeners.delete(l)), () => bar)
export function setBar(p: Partial<Bar>) {
  bar = { ...bar, ...p }
  localStorage.setItem(KEY, JSON.stringify(bar))
  listeners.forEach((l) => l())
}
