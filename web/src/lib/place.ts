// Where someone is in a book, an audiobook or a PDF. The reader keeps it in
// this browser; whoever opens the reader can keep it elsewhere too.

export type Place = {
  at: number // EPUB: chapter, from 0; PDF: page, from 1; audio: seconds
  frac?: number // how far into the chapter, by its text
}
export type Progress = Place & { progress: number; finished?: boolean } // progress: of the whole, 0 to 1
export type PlaceKeeper = {
  start?: Place & { updated: number }
  save: (p: Progress) => void
  marks?: MarkKeeper
  // What a word means. of: the book's language; in: the one to explain it in.
  word?: (word: string, of: string | undefined, language: 'en' | 'pt') => Promise<WordEntry[]>
}

export const COLOURS = ['yellow', 'green', 'blue', 'pink'] as const
export type Colour = (typeof COLOURS)[number]
// One with a colour is a passage highlighted, up to upto; its label is the passage.
export type NewMark = Place & { label: string; upto?: number; colour?: Colour }
export type Mark = NewMark & { id: number; frac: number; note?: string; created: number }
export type MarkChange = { note?: string; colour?: Colour }
export type MarkKeeper = {
  key: string // of the file
  list: () => Promise<Mark[]>
  add: (m: NewMark) => Promise<Mark[]>
  change: (id: number, v: MarkChange) => Promise<unknown>
  remove: (id: number) => Promise<unknown>
}
export type WordEntry = { word: string; language: string; senses: { kind: string; meanings: string[] }[]; base?: string; page: string }

const KEY = 'browsy.reading'
type Kept = Place & { t?: number }

function all(): Record<string, Kept> {
  try {
    return JSON.parse(localStorage.getItem(KEY) || '{}')
  } catch {
    return {}
  }
}

// The later of the two: this browser may have been offline.
export function loadPlace(key: string, keeper?: PlaceKeeper): Place | undefined {
  const here = all()[key]
  const there = keeper?.start
  return there && there.updated >= (here?.t ?? 0) ? there : here
}

export function savePlace(key: string, p: Progress, keeper?: PlaceKeeper) {
  const places = all()
  delete places[key]
  places[key] = { at: p.at, frac: p.frac, t: Date.now() }
  const keys = Object.keys(places)
  for (const k of keys.slice(0, Math.max(0, keys.length - 100))) delete places[k]
  localStorage.setItem(KEY, JSON.stringify(places))
  keeper?.save(p)
}

// Also an audiobook's, which its player keeps.
export function dropPlace(key: string) {
  for (const store of [KEY, 'browsy.resume']) {
    try {
      const { [key]: _, ...rest } = JSON.parse(localStorage.getItem(store) || '{}')
      localStorage.setItem(store, JSON.stringify(rest))
    } catch {
      /* nothing kept */
    }
  }
}
