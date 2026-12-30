import { locale, tr } from './i18n'

// Subtitles and lyrics next to a video or song: Movie.srt, Movie.en.vtt,
// Movie.pt-BR.ass for Movie.mkv; Song.lrc for Song.mp3. Browsers only show
// WebVTT, so SubRip and SubStation Alpha are turned into it.

export const SUBTITLE_EXT = /\.(srt|vtt|ass|ssa)$/i

const stem = (name: string) => name.replace(/\.[^.]+$/, '')

export type SubtitleFile = { name: string; lang?: string; label: string; forced: boolean }

// The subtitle files that go with a video, with their language when the
// name says it ("Movie.en.srt", "Movie.Portuguese.srt", "Movie.pt.forced.srt").
export function subtitlesFor(video: string, names: string[]): SubtitleFile[] {
  const base = stem(video).toLowerCase()
  const out: SubtitleFile[] = []
  for (const name of names) {
    if (!SUBTITLE_EXT.test(name)) continue
    const s = stem(name)
    if (s.toLowerCase() !== base && !s.toLowerCase().startsWith(base + '.')) continue
    const tags = s.slice(base.length + 1).split('.').filter(Boolean)
    const forced = tags.some((t) => /^forced$/i.test(t))
    const words = tags.filter((t) => !/^(forced|sdh|cc|hi|default)$/i.test(t))
    const lang = words.find((t) => /^[a-z]{2,3}(-[a-z0-9]{2,4})?$/i.test(t) && languageName(t))
    const label = [lang ? languageName(lang) : words.join(' ') || tr('Subtitles'), forced && tr('forced'), tags.some((t) => /^(sdh|cc|hi)$/i.test(t)) && 'SDH']
      .filter(Boolean)
      .join(' · ')
    out.push({ name, lang, label, forced })
  }
  return out.sort((a, b) => a.label.localeCompare(b.label))
}

export function languageName(code: string): string | undefined {
  try {
    const n = new Intl.DisplayNames([locale], { type: 'language' }).of(code)
    return n && n.toLowerCase() !== code.toLowerCase() ? n : undefined
  } catch {
    return undefined
  }
}

// toVTT turns any of the formats into WebVTT.
export function toVTT(name: string, text: string): string {
  text = text.replace(/^﻿/, '').replace(/\r\n?/g, '\n')
  if (/\.vtt$/i.test(name)) return text
  if (/\.(ass|ssa)$/i.test(name)) return assToVTT(text)
  return srtToVTT(text)
}

function srtToVTT(text: string): string {
  // 00:01:02,500 --> 00:01:04,000 becomes 00:01:02.500 --> 00:01:04.000; a
  // few files write only one digit of hours or leave out the milliseconds.
  const body = text
    .split(/\n{2,}/)
    .map((block) => {
      const lines = block.split('\n')
      const i = lines.findIndex((l) => l.includes('-->'))
      if (i < 0) return ''
      const [a, b] = lines[i].split('-->').map((t) => srtTime(t.trim()))
      if (!a || !b) return ''
      return [`${a} --> ${b}`, ...lines.slice(i + 1).map(srtTags)].join('\n')
    })
    .filter(Boolean)
  return 'WEBVTT\n\n' + body.join('\n\n') + '\n'
}

function srtTime(t: string): string | null {
  const m = t.match(/^(\d{1,2}):(\d{1,2}):(\d{1,2})(?:[,.](\d{1,3}))?/)
  if (!m) return null
  return `${m[1].padStart(2, '0')}:${m[2].padStart(2, '0')}:${m[3].padStart(2, '0')}.${(m[4] ?? '0').padEnd(3, '0')}`
}

// SubRip allows <b>, <i>, <u> and <font>; WebVTT the first three.
const srtTags = (l: string) => l.replace(/<\/?font[^>]*>/gi, '').replace(/\{\\[^}]*\}/g, '')

function assToVTT(text: string): string {
  let fields: string[] = []
  let inEvents = false
  const cues: string[] = []
  for (const line of text.split('\n')) {
    const t = line.trim()
    if (/^\[.*\]$/.test(t)) {
      inEvents = /^\[events\]$/i.test(t)
      continue
    }
    if (!inEvents) continue
    if (/^format:/i.test(t)) {
      fields = t.slice(7).split(',').map((f) => f.trim().toLowerCase())
      continue
    }
    if (!/^dialogue:/i.test(t) || !fields.length) continue
    // The text is the last field and may contain commas.
    const parts = t.slice(9).trim().split(',')
    const values = [...parts.slice(0, fields.length - 1), parts.slice(fields.length - 1).join(',')]
    const get = (f: string) => values[fields.indexOf(f)] ?? ''
    const a = assTime(get('start'))
    const b = assTime(get('end'))
    const body = get('text')
      .replace(/\{[^}]*\}/g, '') // styling overrides
      .replace(/\\[Nn]/g, '\n')
      .replace(/\\h/g, ' ')
      .trim()
    if (a && b && body) cues.push(`${a} --> ${b}\n${body}`)
  }
  return 'WEBVTT\n\n' + cues.join('\n\n') + '\n'
}

function assTime(t: string): string | null {
  const m = t.trim().match(/^(\d+):(\d{1,2}):(\d{1,2})[.,](\d{1,2})$/)
  if (!m) return null
  return `${m[1].padStart(2, '0')}:${m[2].padStart(2, '0')}:${m[3].padStart(2, '0')}.${m[4].padEnd(2, '0')}0`
}

// ---- Lyrics ----

export type LyricLine = { time: number; text: string }

export const lyricsFor = (song: string, names: string[]) => {
  const base = stem(song).toLowerCase()
  return names.find((n) => /\.lrc$/i.test(n) && stem(n).toLowerCase() === base)
}

// parseLRC reads "[01:02.50]Words" lines (several times may share a line),
// sorted by time, and moves them by the file's [offset:+/-ms].
export function parseLRC(text: string): LyricLine[] {
  const out: LyricLine[] = []
  let offset = 0
  for (const line of text.replace(/\r/g, '').split('\n')) {
    const off = line.match(/^\[offset:\s*([+-]?\d+)\s*\]/i)
    if (off) offset = +off[1] / 1000
    const times: number[] = []
    let rest = line
    for (;;) {
      const m = rest.match(/^\[(\d+):(\d{1,2})(?:[.:](\d{1,3}))?\]/)
      if (!m) break
      times.push(+m[1] * 60 + +m[2] + (m[3] ? +m[3] / 10 ** m[3].length : 0))
      rest = rest.slice(m[0].length)
    }
    // Word timings of "enhanced" LRC: <01:02.50>
    const words = rest.replace(/<\d+:\d+(?:[.:]\d+)?>/g, '').trim()
    for (const t of times) out.push({ time: Math.max(0, t - offset), text: words })
  }
  return out.sort((a, b) => a.time - b.time)
}

// The line being sung at time t.
export function currentLine(lines: LyricLine[], t: number): number {
  let lo = 0
  let hi = lines.length - 1
  let ans = -1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (lines[mid].time <= t) {
      ans = mid
      lo = mid + 1
    } else hi = mid - 1
  }
  return ans
}

export function clock(s: number): string {
  if (!isFinite(s) || s < 0) return ''
  s = Math.round(s)
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${sec}` : `${m}:${sec}`
}
