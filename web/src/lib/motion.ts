import { useSyncExternalStore } from 'react'

// Whether things move on the screen: as the system asks for (reduced motion),
// or as chosen here, for a system that says it for other reasons. index.css
// and the pages go by data-still on the root. Kept per device.

export type Motion = 'system' | 'on' | 'off'

const KEY = 'browsy.motion'
const system = window.matchMedia('(prefers-reduced-motion: reduce)')
const listeners = new Set<() => void>()

export function motion(): Motion {
  const m = localStorage.getItem(KEY)
  return m === 'on' || m === 'off' ? m : 'system'
}

export function applyMotion() {
  const m = motion()
  document.documentElement.toggleAttribute('data-still', m === 'off' || (m === 'system' && system.matches))
}
system.addEventListener('change', applyMotion)

export function setMotion(m: Motion) {
  if (m === 'system') localStorage.removeItem(KEY)
  else localStorage.setItem(KEY, m)
  applyMotion()
  listeners.forEach((l) => l())
}
export const useMotion = () => useSyncExternalStore((l) => (listeners.add(l), () => void listeners.delete(l)), motion)

export const still = () => document.documentElement.hasAttribute('data-still')
// For scrolling to a place.
export const glide = () => (still() ? 'instant' : 'smooth') as ScrollBehavior
