import type { CSSProperties } from 'react'
import { tr } from './i18n'

// How books are shown. Kept in this browser: a phone and a computer want
// different sizes.

export type PageTheme = 'light' | 'sepia' | 'green' | 'grey' | 'dark' | 'black' | 'own'
export type ReaderPrefs = {
  theme: PageTheme
  own: { bg: string; fg: string }
  size: number // percent
  font: 'serif' | 'sans' | 'mono'
  spacing: number
  width: 'narrow' | 'normal' | 'wide'
  justify: boolean
  pages: boolean // page by page, or scrolling on
  full: boolean // books, PDFs and comics open in full screen
}

export const THEMES: Record<Exclude<PageTheme, 'own'>, { label: string; bg: string; fg: string; muted: string; link: string }> = {
  light: { label: tr('Light'), bg: '#ffffff', fg: '#1e293b', muted: '#64748b', link: '#0369a1' },
  sepia: { label: tr('Sepia'), bg: '#f4ecd8', fg: '#3b2f1e', muted: '#7d6d52', link: '#8a4b12' },
  green: { label: tr('Green'), bg: '#dcebd9', fg: '#1f3324', muted: '#5b7360', link: '#1d6b43' },
  grey: { label: tr('Grey'), bg: '#2f3136', fg: '#d6d8dc', muted: '#9a9ea6', link: '#8ab8e6' },
  dark: { label: tr('Dark'), bg: '#0b1120', fg: '#e2e8f0', muted: '#8492a8', link: '#38bdf8' },
  black: { label: tr('Black'), bg: '#000000', fg: '#c8c8c8', muted: '#858585', link: '#7cb7e8' },
}
export const FONTS: Record<ReaderPrefs['font'], { label: string; css: string }> = {
  serif: { label: tr('Serif'), css: "'Iowan Old Style', 'Palatino Linotype', Palatino, Georgia, serif" },
  sans: { label: tr('Sans'), css: "system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif" },
  mono: { label: tr('Typewriter'), css: "ui-monospace, 'Cascadia Mono', 'Courier New', monospace" },
}
export const SPACINGS = [1.4, 1.7, 2.1]
// Of a line, in rem at 100%.
export const WIDTHS = { narrow: 28, normal: 36, wide: 52 }
export const MIN_SIZE = 70
export const MAX_SIZE = 260

const KEY = 'browsy.reader'
const DEFAULTS: ReaderPrefs = { theme: 'dark', own: { bg: '#fdf6e3', fg: '#073642' }, size: 100, font: 'serif', spacing: 1.7, width: 'normal', justify: false, pages: false, full: false }

export function loadReaderPrefs(): ReaderPrefs {
  try {
    const p = { ...DEFAULTS, ...JSON.parse(localStorage.getItem(KEY) || '{}') }
    if (p.theme !== 'own' && !(p.theme in THEMES)) p.theme = DEFAULTS.theme
    if (!(p.font in FONTS)) p.font = DEFAULTS.font
    if (!(p.width in WIDTHS)) p.width = DEFAULTS.width
    return p
  } catch {
    return DEFAULTS
  }
}
export const saveReaderPrefs = (p: ReaderPrefs) => localStorage.setItem(KEY, JSON.stringify(p))

export function pageColours(p: ReaderPrefs): CSSProperties {
  const c =
    p.theme === 'own'
      ? { ...p.own, muted: `color-mix(in srgb, ${p.own.fg} 65%, ${p.own.bg})`, link: `color-mix(in srgb, ${p.own.fg} 55%, #2f8fd8)` }
      : THEMES[p.theme]
  return { '--book-bg': c.bg, '--book-fg': c.fg, '--book-muted': c.muted, '--book-link': c.link } as CSSProperties
}
