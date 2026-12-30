import { request } from '../../api'

const at = '/api/m/movies'

export type Kind = 'Movie' | 'Series' | 'Season' | 'Episode'
export type Card = {
  id: string
  kind: Kind
  title: string // '' for an episode nothing says the title of
  added: number
  year?: number
  seconds?: number
  position?: number
  seen?: boolean
  favorite?: boolean
  rating?: number
  genres?: string[]
  picture: string // changes when it does
  backdrop?: string // so does this
  wide: boolean // a frame, not a poster
  unseen?: number // episodes of a series
  show?: string
  showId?: string
  season?: number
  episode?: number
  last?: number
}
export type Home = { goOn: Card[]; next: Card[]; films: Card[]; shows: Card[]; open: boolean; until?: number }
export type All = { films: Card[]; shows: Card[]; setUp: boolean; todo: number; reads: boolean; online: boolean }

export type Sound = { n: number; codec: string; code: string; lang: string; title: string; channels: number; default: boolean; first: boolean }
export type Words = { n: number; lang: string; title: string; forced: boolean; deaf: boolean; beside?: boolean }
// What is in a file, for a browser to know whether and how it can play it.
export type FilmFile = {
  kind: string
  bitrate: number
  converts: boolean
  video?: { codec: string; code: string; height: number; range: string }
  audio: Sound[]
  subtitles: Words[]
  chapters: { at: number; name: string }[]
}
export type Episode = Card & { plot: string; aired: string }
export type Season = { id: string; season: number; picture?: string; episodes: Episode[] }
export type Item = Card & {
  plot: string
  tagline: string
  official: string
  aired: string
  disk?: string
  path?: string
  size?: number
  file?: FilmFile
  seasons?: Season[]
  next?: Card
}

export type Folder = { id: number; disk: string; path: string }
export type Shown = { device: string; app: string; ip: string; home: boolean }
export type Ask = { what: string; times: number }
export type Span = { days: number[]; from: number; to: number }
export type Hours = { spans: Span[]; zone: string }
export type Watcher = { id: number; name: string; hours?: Hours }
export type Online = { on: boolean; language: string; left: number; known: number; unknown: number; trouble: string }
export type Hit = { id: number; title: string; year: number; plot: string; poster: string }

export const WORDS_AT_ONCE = 600 // seconds of subtitles

const item = (id: string) => `${at}/item/${id}`

export const pictureUrl = (c: { id: string; picture: string }) => `${item(c.id)}/picture/poster?v=${c.picture}`
export const backdropUrl = (c: { id: string; backdrop?: string }) => (c.backdrop ? `${item(c.id)}/picture/backdrop?v=${c.backdrop}` : undefined)
export const fileUrl = (id: string) => `${item(id)}/file`
export const liveUrl = (id: string, from: number, audio: number | undefined, sound: string) => `${item(id)}/live?${new URLSearchParams({ at: String(from), sound, ...(audio === undefined ? {} : { audio: String(audio) }) })}`
export const wordsUrl = (id: string, n: number, from: number) => `${item(id)}/subtitle/${n}?at=${from}&for=${WORDS_AT_ONCE}`
export const partsUrl = (list: string) => `${at}/${list}`

// What a person has in a Jellyfin that isn't here yet.
export type Bring = { seen: number; episodes: number; going: number; favorites: number; missing: number; missingList: { title: string; year?: number; show?: string }[] }

export const moviesApi = {
  home: () => request<Home>('GET', `${at}/home`),
  all: () => request<All>('GET', `${at}/all`),
  item: (id: string) => request<Item>('GET', item(id)),
  seen: (id: string, on: boolean) => request('PUT', `${item(id)}/seen`, { on }),
  favorite: (id: string, on: boolean) => request('PUT', `${item(id)}/favorite`, { on }),
  // Also as the page goes away.
  place: (id: string, seconds: number, done: boolean) =>
    fetch(`${item(id)}/place`, { method: 'PUT', keepalive: true, credentials: 'same-origin', headers: { 'X-Browsy': '1', 'Content-Type': 'application/json' }, body: JSON.stringify({ at: seconds, done }) }).catch(() => {}),
  from: (id: string, seconds: number) => request<{ from: number }>('GET', `${item(id)}/from?at=${seconds}`),
  parts: (id: string, seconds: number, audio: number | undefined, sound: string, instead: string) =>
    request<{ list: string; from: number; id: string }>('POST', `${item(id)}/parts?${new URLSearchParams({ at: String(seconds), sound, instead, ...(audio === undefined ? {} : { audio: String(audio) }) })}`),

  folders: () => request<Folder[]>('GET', `${at}/admin/folders`),
  addFolder: (disk: string, path: string) => request<Folder[]>('POST', `${at}/admin/folders`, { disk, path }),
  removeFolder: (id: number) => request<Folder[]>('DELETE', `${at}/admin/folders/${id}`),
  unknown: () => request<Ask[]>('GET', `${at}/admin/unknown`),
  people: () => request<Watcher[]>('GET', `${at}/admin/people`),
  setHours: (id: number, h: Hours) => request<Watcher[]>('PUT', `${at}/admin/people/${id}/hours`, h),
  clearHours: (id: number) => request<Watcher[]>('DELETE', `${at}/admin/people/${id}/hours`),
  online: () => request<Online>('GET', `${at}/admin/online`),
  setOnline: (o: { key?: string; language?: string }) => request<Online>('PUT', `${at}/admin/online`, o),
  hits: (id: string, q: string) => request<Hit[]>('GET', `${at}/admin/match/${id}?${new URLSearchParams({ q })}`),
  match: (id: string, tmdb: number) => request('PUT', `${at}/admin/match/${id}`, { id: tmdb }),

  // Whether the TV gets through: asked without a login, as it does. What stands
  // before Browsy may want one of its own.
  open: async () => {
    const res = await fetch('/jellyfin/System/Info/Public', { credentials: 'omit', redirect: 'manual', cache: 'no-store' })
    return res.ok && !!res.headers.get('Content-Type')?.includes('json')
  },
  bringing: () => request<{ server: string }>('GET', `${at}/bring`),
  bring: (server: string, username: string, password: string) => request<Bring>('POST', `${at}/bring`, { server, username, password }),
  bringSave: () => request<Bring>('POST', `${at}/bring/save`),
  look: (code: string) => request<Shown>('POST', `${at}/code`, { code }),
  connect: (code: string) => request('POST', `${at}/code/connect`, { code }),
  app: (name: string) => request<{ username: string; password: string }>('POST', `${at}/apps`, { name }),
}
