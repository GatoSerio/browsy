import type { Chapter } from '../api'

// What Browsy's player and the audiobook one share: chapters, the chosen
// speed and the sleep timer.

// The chapter playing at time t.
export function chapterAt(cs: Chapter[], t: number): number {
  let i = -1
  for (let j = 0; j < cs.length && cs[j].start <= t + 0.05; j++) i = j
  return i
}

export const SPEEDS = [0.75, 1, 1.25, 1.5, 1.75, 2]
export const SPEED_KEY = 'browsy.player.speed'

export function loadSpeed(): number {
  const v = Number(localStorage.getItem(SPEED_KEY))
  return SPEEDS.includes(v) ? v : 1
}

export type Sleep = { until: number } | { endOf: 'chapter' | 'track' }
let sleep: Sleep | null = null
const listeners = new Set<() => void>()
export function setSleep(s: Sleep | null) {
  sleep = s
  listeners.forEach((l) => l())
}
export const getSleep = () => sleep
export const onSleep = (l: () => void) => (listeners.add(l), () => void listeners.delete(l))
