import { back, next, playerState, playerTime, seek, setRepeat, setShuffle, setVolume, toggle, volume } from './player'
import { FIXED } from './sound'
import { tr } from './i18n'

// The player's keys. On a page (page: true) only those that nothing else
// there uses.
export const KEYS: [string, string][] = [
  [tr('Space'), tr('Play or pause')],
  ['← →', tr('Back or on 5 seconds')],
  [tr('Shift ← →'), tr('The song before or after')],
  ['↑ ↓', tr('Louder or quieter')],
  ['M', tr('No sound')],
  ['H', tr('Favourite')],
  ['S', tr('Shuffle')],
  ['R', tr('Repeat')],
  ['L', tr('Lyrics')],
  ['F', tr('Full screen')],
  [tr('Esc'), tr('Close')],
]

// Whether the keyboard goes about with Tab, or a mouse pressed what has it.
// (:focus-visible is true for both once any key is pressed.)
let tabbed = false
export function followFocus(w: Window) {
  w.addEventListener('keydown', (e) => e.key === 'Tab' && (tabbed = true), true)
  w.addEventListener('pointerdown', () => (tabbed = false), true)
}
followFocus(window)

let before = 1
export function playerKey(e: KeyboardEvent, on: { page?: boolean; lyrics?: () => void; full?: () => void } = {}): boolean {
  if (e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return false
  const at = e.target as Element | null // of another window, perhaps
  if (at?.closest?.('input:not([type=range]), textarea, select, [contenteditable], [role=slider], [role=menu]')) return false
  const control = at?.closest?.<HTMLElement>('button, a, summary, input')
  const arrow = e.key.startsWith('Arrow')
  // A slider moves by itself, and a button reached with Tab is pressed.
  if (control?.matches('input') && arrow && !e.shiftKey) return false
  if (control && e.key === ' ' && tabbed) return false
  const louder = (d: number) => !FIXED && setVolume(Math.min(1, Math.max(0, Math.round((volume() + d) * 20) / 20)))
  const key = e.key.toLowerCase()
  if (key === ' ') {
    control?.blur() // else it is pressed too, as the key comes up
    if (!e.repeat) toggle()
  } else if (e.shiftKey && key === 'arrowright') void next()
  else if (e.shiftKey && key === 'arrowleft') back()
  else if (key === 'm' && !FIXED) {
    if (volume()) before = volume()
    setVolume(volume() ? 0 : before)
  } else if (on.page || e.shiftKey) return false
  else if (key === 'arrowright') seek(playerTime() + 5)
  else if (key === 'arrowleft') seek(Math.max(0, playerTime() - 5))
  else if (key === 'arrowup') louder(0.05)
  else if (key === 'arrowdown') louder(-0.05)
  else if (key === 'h') at?.ownerDocument.querySelector<HTMLElement>('[data-player] [data-favourite]')?.click()
  else if (key === 's') setShuffle(!playerState().shuffle)
  else if (key === 'r') setRepeat(({ off: 'all', all: 'one', one: 'off' } as const)[playerState().repeat])
  else if (key === 'l' && on.lyrics) on.lyrics()
  else if (key === 'f' && on.full) on.full()
  else return false
  e.preventDefault()
  return true
}
