// Colour themes. Every grey in the app is a Tailwind "slate" shade and every
// accent a "sky" shade, both CSS variables (--color-slate-900, …): a theme
// gives those variables other colours (index.css, [data-theme=…]), so the
// whole app follows without each part knowing. Kept per device.

export type ThemeId = 'blue' | 'black' | 'grey' | 'joyful' | 'forest' | 'light'

// swatch: background, card, accent; bar: the phone's status bar colour.
export const THEMES: { id: ThemeId; label: string; swatch: [string, string, string]; bar: string }[] = [
  { id: 'blue', label: 'Night blue', swatch: ['#020617', '#0f172a', '#0ea5e9'], bar: '#0f172a' },
  { id: 'black', label: 'Black', swatch: ['#000000', '#121212', '#0ea5e9'], bar: '#000000' },
  { id: 'grey', label: 'Dark grey', swatch: ['#27272a', '#323238', '#0ea5e9'], bar: '#27272a' },
  { id: 'joyful', label: 'Joyful', swatch: ['#1a1033', '#261a45', '#ec4899'], bar: '#261a45' },
  { id: 'forest', label: 'Forest', swatch: ['#0d1a13', '#172a20', '#14b8a6'], bar: '#172a20' },
  { id: 'light', label: 'Light', swatch: ['#f1f5f9', '#ffffff', '#0284c7'], bar: '#ffffff' },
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
