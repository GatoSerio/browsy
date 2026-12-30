import { locale, tr } from '../../lib/i18n'
import { languageName } from '../../lib/subtitles'
import type { Card, Job, Sound, Words } from './api'

export const seasonName = (n = 0) => (n === 0 ? tr('Specials') : tr('Season {n}', { n }))

// "S1 E2", and "S1 E2–3" for a file with two.
export const episodeCode = (c: Card) =>
  c.episode ? tr('S{season} E{episode}', { season: c.season ?? 0, episode: c.last ? `${c.episode}–${c.last}` : c.episode }) : seasonName(c.season)

export const titleOf = (c: Card) => c.title || (c.episode ? tr('Episode {n}', { n: c.episode }) : seasonName(c.season))

// A film's year, or which episode of what.
export const under = (c: Card) => (c.kind === 'Episode' ? `${episodeCode(c)} · ${titleOf(c)}` : c.year ? String(c.year) : '')

export function howLong(seconds: number) {
  const m = Math.max(1, Math.round(seconds / 60))
  const h = Math.floor(m / 60)
  if (h && m % 60 === 0) return tr('{h} h', { h })
  return h ? tr('{h} h {m} min', { h, m: m % 60 }) : tr('{m} min', { m })
}

export const lang = (code: string) => (code && languageName(code)) || code.toUpperCase()
export const first = (s: string) => s.charAt(0).toLocaleUpperCase() + s.slice(1)

export function soundName(s: Sound) {
  const channels = s.channels > 2 ? { 6: '5.1', 8: '7.1' }[s.channels] : ''
  return [first(lang(s.lang)) || tr('Sound'), s.title, [s.codec.toUpperCase(), channels].filter(Boolean).join(' ')].filter(Boolean).join(' · ')
}
export const wordsName = (w: Omit<Words, 'n'>) => [first(lang(w.lang)) || tr('Subtitles'), w.title, w.forced && tr('forced'), w.deaf && 'SDH'].filter(Boolean).join(' · ')

const JOBS: Record<Job, () => string> = { Actor: () => tr('Actor'), Director: () => tr('Director'), Writer: () => tr('Writer'), Creator: () => tr('Creator') }
export const jobName = (j: Job) => JOBS[j]()

// "3 February 2027", from "2027-02-03".
export const dayOf = (day: string) => new Date(`${day}T12:00:00`).toLocaleDateString(locale, { day: 'numeric', month: 'long', year: 'numeric' })

export const today = () => new Date().toLocaleDateString('sv') // 2026-12-30, by this clock
