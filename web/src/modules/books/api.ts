import { qs, rawUrl, request, thumbUrl } from '../../api'
import { hours } from '../../lib/format'
import type { Mark, MarkChange, NewMark, Progress, WordEntry } from '../../lib/place'
import { tr } from '../../lib/i18n'

// missing: the numbers that aren't here. next: the book to read next.
export type Series = { name: string; books: number; read: number; missing?: number[]; next?: number }
export type Format = 'epub' | 'azw3' | 'mobi' | 'cbz' | 'cbr' | 'pdf' | 'm4b' | 'mp3'
// folder: an audiobook of many MP3s, whose path is the folder's. picture:
// the file that shows its cover, if another. convert: a comic (RAR) or a
// Kindle book that
// the server opens for the reader.
type Look = { folder?: boolean; picture?: string; convert?: boolean; protected?: boolean }
export type Track = { path: string; size: number; seconds: number; title?: string }
export type KoboDevice = { id: number; model?: string; firmware?: string; synced?: number; books: number }
export type BookFile = { disk: string; path: string; format: Format; size: number; mtime: number; narrator?: string; duration?: number; place?: Progress & { updated: number }; tracks?: Track[] } & Look
export type Book = {
  id: number
  title: string
  authors: { id: number; name: string }[]
  series?: string
  seriesIndex?: number
  year?: number
  cover?: number // when a picture was chosen for it
  stars?: number // the person's own, 1 to 5
  want?: boolean // they mean to read it
  files: BookFile[] // best for a cover first
}
export type BookDetail = Book & { language?: string; publisher?: string; description?: string; isbn?: string; edited: boolean; canEdit: boolean; shelves: number[] }
export type BookEdit = { title: string; authors: string[]; series: string; seriesIndex: number; year: number; language: string; publisher: string; description: string; isbn: string; cover: string }
// A book as an online source describes it.
export type Found = { source: string; title: string; authors: string[]; series?: string; seriesIndex?: number; year?: number; language?: string; publisher?: string; description?: string; isbn?: string; narrator?: string; cover?: string; more?: string }
export type Source = { id: string; name: string; on: boolean; region?: string; regions?: string[]; takesKey?: boolean; hasKey?: boolean; takesContact?: boolean; contact?: string }
export type Counted = { id: number; name: string; books: number; shared?: boolean } // shared: a shelf everyone sees
export type Mail = { address: string; from: string } // from: "" when e-mail isn't set up
export type LibraryFolder = { id: number; disk: string; path: string; incoming?: boolean }
export type MoveState = 'ready' | 'audience' | 'taken' | 'arriving' | 'denied'
export type Move = { id: number; book: number; title: string; disk: string; from: string; toDisk: string; to: string; along: number; tracks?: number; state: MoveState }
export type TidyAsk = { pattern: string; incoming: boolean; folder: number }
export type TidyPlan = { pattern: string; default: string; fields: string[]; folder: number; moves: Move[]; total: number; counts: Partial<Record<MoveState, number>>; inPlace: number }
export type DoubleFile = {
  id: number
  book: number
  title: string
  authors: string[]
  series?: string
  seriesIndex?: number
  year?: number
  language?: string
  publisher?: string
  isbn?: string
  edited?: boolean
  cover?: number
  disk: string
  path: string
  format: Format
  size: number
  mtime: number
  narrator?: string
  duration?: number
  incoming?: boolean
  same?: number // identical files share it
  audience: number // files that the same people can open share it
  locked?: boolean
} & Look
export type Doubles = { why: 'identical' | 'isbn' | 'title' | 'similar'; files: DoubleFile[]; join?: boolean }
// What writing a book's details to the disk would change.
export type Written = { id: number; book: number; title: string; disk: string; path: string; to: string; changes: { field: string; from?: string; to?: string }[]; state: 'ready' | 'arriving' | 'denied' }
// Files chosen from a list (usePick).
export type Picked = { only?: number[]; except?: number[]; also?: number[] }
export type Suggestion = { field: string; from?: string; to: string; seriesIndex?: number; source: string; missing: boolean }
// What was found about a book and waits to be saved.
export type Answer = { id: number; book: number; title: string; authors: string[]; changes: Suggestion[]; error?: string }
// The first page also has how it all stands; last is the newest answer.
export type Looked = { rows: Answer[]; n?: number; chosen?: number; none?: number; last?: number; todo?: number; rested?: number; unknown?: Answer[] }
export type Status = { setUp: boolean; reading: boolean; todo: number; done: number; arrived: number }

export type Reader = { name: string; ip: string; outside: boolean; sameNetwork: boolean }

export type ReadYear = {
  year: number
  years: number[]
  goal: number
  books: { id: number; title: string; authors: string; day: string; book?: Book }[]
  done: number[] // books, by month
  read: number[] // seconds, by month
  heard: number[]
  days: number
  streak: number
  most: number
  today: number
  since: string
}

const at = '/api/m/books'
const zone = () => Intl.DateTimeFormat().resolvedOptions().timeZone
const get = <T,>(p: string) => request<T>('GET', at + p)

// A cover on offer, fetched by the server: the browser contacts nobody else.
export const coverOnline = (id: string) => `${at}/lookup/cover?${qs({ id })}`
export const currentCover = (id: number) => `${at}/books/${id}/cover`
export const chosenCover = (b: Book) => `${at}/books/${b.id}/cover?v=${b.cover}`

export const isAudio = (f: { format: Format }) => f.format === 'm4b' || f.format === 'mp3'
const spot = (f: { disk: string; path: string; mtime: number }) => qs({ disk: f.disk, path: f.path, v: String(f.mtime) })
export const fileCover = (f: { disk: string; path: string; mtime: number } & Look, large?: boolean) =>
  f.convert ? `${at}/files/cover?${spot(f)}` : `${thumbUrl(f.disk, f.picture ?? f.path, large ? 1600 : 256)}&v=${f.mtime}`
// Where a book's reader gets it, which is also how this browser knows it.
export const openUrl = (f: BookFile) => (f.convert ? `${at}/files/pages?${qs({ disk: f.disk, path: f.path })}` : rawUrl(f.disk, f.path))
export const downloadUrl = (f: BookFile) => (f.folder ? `${at}/files/zip?${qs({ disk: f.disk, path: f.path })}` : rawUrl(f.disk, f.path, true))

export const booksApi = {
  lookup: (id: number, q: { title: string; author: string; isbn: string }) => request<{ results: Found[]; failed: { source: string; busy: boolean; key: boolean }[] }>('POST', `${at}/books/${id}/lookup`, q),
  more: (id: string) => get<Found>(`/lookup/more?${qs({ id })}`),
  lookupSources: () => get<string[]>('/lookup/sources'),
  settings: () => get<Source[]>('/admin/settings'),
  setSource: (id: string, v: { on?: boolean; region?: string; key?: string; contact?: string }) => request<Source[]>('PATCH', `${at}/admin/settings/${id}`, v),
  list: (p: Record<string, string | undefined>) => get<{ books: Book[]; total: number }>(`/?${qs(p)}`),
  book: (id: number) => get<BookDetail>(`/books/${id}`),
  edit: (id: number, b: BookEdit) => request<BookDetail>('PATCH', `${at}/books/${id}`, b),
  unedit: (id: number) => request<BookDetail>('DELETE', `${at}/books/${id}/edits`),
  setMine: (id: number, v: { stars?: number; want?: boolean }) => request<BookDetail>('PUT', `${at}/books/${id}/mine`, v),
  home: () => get<{ reading: Book[]; next: Book[]; added: Book[] }>('/home'),
  // keepalive: it is also sent as the page closes.
  savePlace: (f: BookFile, p: Progress) =>
    fetch(`${at}/places`, { method: 'PUT', keepalive: true, credentials: 'same-origin', headers: { 'X-Browsy': '1', 'Content-Type': 'application/json' }, body: JSON.stringify({ disk: f.disk, path: f.path, ...p }) }),
  bookmarks: (f: BookFile) => get<Mark[]>(`/bookmarks?${qs({ disk: f.disk, path: f.path })}`),
  addBookmark: (f: BookFile, m: NewMark) => request<Mark[]>('POST', `${at}/bookmarks`, { disk: f.disk, path: f.path, ...m }),
  changeBookmark: (id: number, v: MarkChange) => request<void>('PATCH', `${at}/bookmarks/${id}`, v),
  removeBookmark: (id: number) => request<void>('DELETE', `${at}/bookmarks/${id}`),
  word: (word: string, of: string | undefined, language: string) => get<WordEntry[]>(`/word?${qs({ word, of, in: language })}`),
  mail: () => get<Mail>('/mail'),
  setMail: (address: string) => request<Mail>('PUT', `${at}/mail`, { address }),
  sendMail: (f: BookFile) => request<{ to: string }>('POST', `${at}/mail/send`, { disk: f.disk, path: f.path }),
  finish: (id: number) => request<BookDetail>('PUT', `${at}/books/${id}/finished`),
  year: (year?: number) => get<ReadYear>(`/year?${qs({ year: year ? String(year) : undefined, zone: zone() })}`),
  setGoal: (year: number, books: number) => request('PUT', `${at}/goal`, { year, books }),
  addFinished: (b: { title: string; authors: string; day: string }) => request('POST', `${at}/finished?${qs({ zone: zone() })}`, b),
  setFinished: (id: number, day: string) => request('PUT', `${at}/finished/${id}?${qs({ zone: zone() })}`, { day }),
  dropFinished: (id: number) => request('DELETE', `${at}/finished/${id}`),
  forget: (id: number) => request<BookDetail>('DELETE', `${at}/books/${id}/place`),
  status: () => get<Status>('/status'),
  authors: () => get<Counted[]>('/authors'),
  series: () => get<Series[]>('/series'),
  shelves: () => get<Counted[]>('/shelves'),
  addShelf: (name: string, shared?: boolean) => request<Counted>('POST', `${at}/shelves`, { name, shared }),
  changeShelf: (id: number, v: { name?: string; shared?: boolean }) => request('PATCH', `${at}/shelves/${id}`, v),
  deleteShelf: (id: number) => request('DELETE', `${at}/shelves/${id}`),
  shelve: (shelf: number, book: number, on: boolean) => request(on ? 'PUT' : 'DELETE', `${at}/shelves/${shelf}/books/${book}`),
  checkReader: (code: string) => request<Reader>('POST', `${at}/devices/check`, { code }),
  connectReader: (code: string) => request('POST', `${at}/devices/connect`, { code }),
  kobos: () => get<KoboDevice[]>('/kobo/devices'),
  unlistKobo: (id: number) => request<KoboDevice[]>('DELETE', `${at}/kobo/devices/${id}`),
  koboShelves: () => get<number[]>('/kobo/shelves'),
  setKoboShelf: (id: number, on: boolean) => request<number[]>(on ? 'PUT' : 'DELETE', `${at}/kobo/shelves/${id}`),
  readerPassword: (name: string) => request<{ username: string; password: string }>('POST', `${at}/devices/password`, { name }),
  folders: () => get<LibraryFolder[]>('/admin/folders'),
  addFolder: (disk: string, path: string, incoming = false) => request<LibraryFolder[]>('POST', `${at}/admin/folders`, { disk, path, incoming }),
  tidyPlan: (a: TidyAsk) => get<TidyPlan>(`/admin/tidy?${qs({ pattern: a.pattern || undefined, incoming: a.incoming ? '1' : undefined, folder: a.folder ? String(a.folder) : undefined })}`),
  tidyMove: (a: TidyAsk & Picked) => request<{ n: number }>('POST', `${at}/admin/tidy`, a),
  doubles: () => get<{ groups: Doubles[]; total: number; easy: { groups: number; files: number; size: number } }>('/admin/duplicates'),
  // All that are nothing but copies, but for some groups.
  trashSpare: (except: string[]) => request('POST', `${at}/admin/duplicates/trash`, { best: true, except }),
  trashDoubles: (keep: number[], trash: number[]) => request('POST', `${at}/admin/duplicates/trash`, { keep, trash }),
  joinDoubles: (books: number[]) => request('POST', `${at}/admin/duplicates/join`, { books }),
  distinctDoubles: (books: number[]) => request('POST', `${at}/admin/duplicates/distinct`, { books }),
  writePlan: (inside: boolean) => get<{ files: Written[]; total: number; ready: number; others: number }>(`/admin/details${inside ? '?inside=1' : ''}`),
  writeDetails: (a: { inside: boolean; trashOpf: boolean } & Picked) => request<{ n: number }>('POST', `${at}/admin/details`, a),
  looked: (every: boolean, after: number) => get<Looked>(`/admin/lookup?${qs({ every: every ? '1' : undefined, after: after ? String(after) : undefined })}`),
  lookAll: (every: boolean, again: boolean) => request<{ n: number }>('POST', `${at}/admin/lookup`, { every, again }),
  saveLooked: (last: number, flipped: Record<number, string[]>) => request<{ n: number }>('POST', `${at}/admin/lookup/save`, { last, flipped }),
  forgetLooked: (last: number) => request('POST', `${at}/admin/lookup/forget`, { last }),
  removeFolder: (id: number) => request<LibraryFolder[]>('DELETE', `${at}/admin/folders/${id}`),
}

// "1, 2, 4 to 7"
export function ranges(ns: number[]) {
  const out: string[] = []
  for (let i = 0; i < ns.length; ) {
    let j = i
    while (ns[j + 1] === ns[j] + 1) j++
    out.push(j - i > 1 ? tr('{from} to {to}', { from: ns[i], to: ns[j] }) : ns.slice(i, j + 1).join(', '))
    i = j + 1
  }
  return out.join(', ')
}

export const started = (f: BookFile) => !!f.place && !f.place.finished && f.place.progress > 0
// The file someone is in the middle of: the last one they opened.
export const currentFile = (b: Book) => b.files.filter(started).sort((x, y) => y.place!.updated - x.place!.updated)[0] as BookFile | undefined
export const leftOf = (f: BookFile) => (isAudio(f) && f.duration ? tr('{time} left', { time: hours(f.duration * (1 - f.place!.progress)) }) : tr('{x}% read', { x: Math.max(1, Math.floor(f.place!.progress * 100)) }))

export const authorLink = (id: number, name: string) => `/books?author=${id}&name=${encodeURIComponent(name)}`
export const seriesLink = (name: string) => `/books?series=${encodeURIComponent(name)}`
