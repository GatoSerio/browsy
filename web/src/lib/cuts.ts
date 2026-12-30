// When what plays stopped by itself, and for how long. In this browser only.

import { useSyncExternalStore } from 'react'

// at: seconds into the song; ms: without sound; lost: the connection broke
// off, else it was only slow; gone: it didn't come back.
export type Cut = { when: number; title: string; artist?: string; at: number; ms: number; lost: boolean; gone?: boolean }
const KEY = 'browsy.player.cuts'
const MOST = 200

let cuts: Cut[] = (() => {
  try {
    const l = JSON.parse(localStorage.getItem(KEY) || '[]')
    return Array.isArray(l) ? l : []
  } catch {
    return []
  }
})()
const listeners = new Set<() => void>()
function set(l: Cut[]) {
  cuts = l
  try {
    localStorage.setItem(KEY, JSON.stringify(l))
  } catch {
    // No room: they last as long as the page.
  }
  listeners.forEach((f) => f())
}
export const useCuts = () => useSyncExternalStore((f) => (listeners.add(f), () => void listeners.delete(f)), () => cuts)
export const noteCut = (c: Cut) => set([c, ...cuts].slice(0, MOST)) // newest first
export const clearCuts = () => set([])
