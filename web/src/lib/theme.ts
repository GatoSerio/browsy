import { tr } from './i18n'
// Colour themes. Screens name their colours by what they are for (ground,
// raised, ink, accent…), which are CSS variables (index.css): a theme gives
// those variables other values, so the whole app follows without each part
// knowing. Kept per device.

export type ThemeId = 'blue' | 'black' | 'grey' | 'joyful' | 'forest' | 'light'

// swatch: background, card, accent; bar: the phone's status bar colour.
export const THEMES: { id: ThemeId; label: string; swatch: [string, string, string]; bar: string }[] = [
  { id: 'blue', label: tr('Night blue'), swatch: ['#020617', '#0f172a', '#38bdf8'], bar: '#0f172a' },
  { id: 'black', label: tr('Black'), swatch: ['#000000', '#141414', '#38bdf8'], bar: '#000000' },
  { id: 'grey', label: tr('Dark grey'), swatch: ['#27272a', '#323238', '#7dd3fc'], bar: '#27272a' },
  { id: 'joyful', label: tr('Joyful'), swatch: ['#1a1033', '#261a45', '#f9a8d4'], bar: '#261a45' },
  { id: 'forest', label: tr('Forest'), swatch: ['#0d1a13', '#172a20', '#2dd4bf'], bar: '#172a20' },
  { id: 'light', label: tr('Light'), swatch: ['#eaf0f6', '#ffffff', '#0369a1'], bar: '#ffffff' },
]

const KEY = 'browsy.theme'

export function currentTheme(): ThemeId {
  const t = localStorage.getItem(KEY) as ThemeId | null
  return t && THEMES.some((x) => x.id === t) ? t : 'blue'
}

export function applyTheme(id: ThemeId = currentTheme()) {
  const root = document.documentElement
  if (id === 'blue') delete root.dataset.theme
  else root.dataset.theme = id
  const bar = THEMES.find((t) => t.id === id)?.bar ?? '#0f172a'
  document.querySelector('meta[name=theme-color]')?.setAttribute('content', bar)
}

export function setTheme(id: ThemeId) {
  localStorage.setItem(KEY, id)
  applyTheme(id)
}
