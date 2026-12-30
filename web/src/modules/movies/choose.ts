import type { FilmFile, Sound, Words } from './api'

// How this browser can play a file.
//   direct: as it is
//   live: the same picture in another box, made as it is sent (sound may be made anew)
//   parts: the same, in small parts, for Safari
export type Way = { how: 'direct' | 'live' | 'parts'; sound: 'copy' | 'aac' | 'opus' }

export type CanPlay = (type: string) => boolean

let probe: HTMLVideoElement | undefined
export const canPlay: CanPlay = (type) => (probe ??= document.createElement('video')).canPlayType(type) !== ''

// Safari, and every browser on an iPhone or iPad.
export const APPLE = /AppleWebKit/.test(navigator.userAgent) && !/Chrome|Chromium|Android/.test(navigator.userAgent)

const typed = (kind: string, codes: string[]) => `${kind}; codecs="${codes.filter(Boolean).join(', ')}"`

// ways are those to try, best first. None: the picture itself is one this
// browser doesn't know.
export function ways(f: FilmFile, sound: Sound | undefined, can: CanPlay, apple = APPLE): Way[] {
  const v = f.video
  if (!v) return [{ how: 'direct', sound: 'copy' }] // not read yet, or no ffprobe: the browser may know
  const out: Way[] = []
  const box = f.kind === 'video/quicktime' ? 'video/mp4' : f.kind
  const codes = [v.code, ...(sound ? [sound.code] : [])]
  const known = !!v.code && (!sound || !!sound.code)
  if (known && (!sound || sound.first) && can(typed(box, codes))) out.push({ how: 'direct', sound: 'copy' })
  if (f.converts && v.code && can(typed('video/mp4', [v.code]))) {
    const how = apple ? 'parts' : 'live'
    const asIs = ['aac', 'ac3', 'eac3', ...(apple ? [] : ['opus', 'flac', 'mp3'])]
    if (!sound) out.push({ how, sound: 'copy' })
    else {
      if (asIs.includes(sound.codec) && sound.code && can(typed('video/mp4', codes))) out.push({ how, sound: 'copy' })
      out.push({ how, sound: can(typed('video/mp4', ['mp4a.40.2'])) ? 'aac' : 'opus' })
    }
  }
  return out
}

export type Likes = { sound?: string; words?: string } // languages; words: 'off' for none
const KEY = 'browsy.movies.likes'
export const likes = (): Likes => {
  try {
    return JSON.parse(localStorage.getItem(KEY) ?? '{}')
  } catch {
    return {}
  }
}
export const like = (l: Likes) => localStorage.setItem(KEY, JSON.stringify({ ...likes(), ...l }))

const same = (a: string, b: string) => !!a && !!b && (a === b || a.slice(0, 2) === b.slice(0, 2))

export const firstSound = (all: Sound[], l: Likes) => all.find((a) => l.sound && a.lang === l.sound) ?? all.find((a) => a.default) ?? all[0]

// The subtitles shown at first: in the language last chosen; else, if the
// sound isn't in the person's own language, those that are. mine is "pt".
export function firstWords(all: Words[], sound: Sound | undefined, l: Likes, mine: string): Words | undefined {
  const plain = (lang: string) => all.find((w) => same(w.lang, lang) && !w.forced && !w.deaf) ?? all.find((w) => same(w.lang, lang) && !w.forced)
  const forced = all.find((w) => w.forced && same(w.lang, sound?.lang || mine))
  if (l.words === 'off') return undefined
  if (l.words) return plain(l.words) ?? forced
  if (sound && sound.lang && !same(sound.lang, mine)) return plain(mine) ?? forced
  return forced
}

export type Cue = { from: number; to: number; text: string }

const seconds = (t: string) => t.split(':').reduce((s, x) => s * 60 + parseFloat(x.replace(',', '.')), 0)

// cuesOf reads whole blocks of WebVTT, and gives back what is left of one
// that didn't all come yet.
export function cuesOf(text: string, done: boolean): { cues: Cue[]; rest: string } {
  const blocks = text.replace(/\r\n?/g, '\n').split(/\n{2,}/)
  const rest = done ? '' : (blocks.pop() ?? '')
  const cues: Cue[] = []
  for (const b of blocks) {
    const lines = b.split('\n')
    const i = lines.findIndex((l) => l.includes('-->'))
    if (i < 0) continue
    const [a, z] = lines[i].split('-->').map((x) => x.trim().split(/\s/)[0])
    const cue = { from: seconds(a), to: seconds(z), text: lines.slice(i + 1).join('\n').trim() }
    if (cue.text && cue.to > cue.from) cues.push(cue)
  }
  return { cues, rest }
}
