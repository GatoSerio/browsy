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
  want?: boolean // they mean to watch it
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
export type Home = { goOn: Card[]; next: Card[]; want: Card[]; soon: (Card & { coming: Coming })[]; films: Card[]; shows: Card[]; open: boolean; until?: number }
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
  inApps: Omit<Words, 'n'>[] // subtitles a browser can't show
  chapters: { at: number; name: string }[]
}
export type Episode = Card & { plot: string; aired: string }
export type Coming = { season: number; episode: number; title?: string; aired: string }
// away: its episodes that aren't here. One with none here has only a count.
export type Season = { id: string; season: number; picture?: string; episodes: Episode[]; away?: Omit<Coming, 'season'>[]; count?: number; aired?: string }
export type Job = 'Actor' | 'Director' | 'Writer' | 'Creator'
export type Someone = { id: number; name: string; job: Job; role: string; picture?: string }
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
  locked: boolean
  people: Someone[]
  original?: string
  released?: string
  trailer?: string // on YouTube
  countries?: string[]
  studios?: string[]
  links?: { imdb?: string; tmdb?: string }
  set?: { id: number; name: string; films: Card[] }
  coming?: Coming
  ended?: boolean
  follow?: boolean
}
export type Away = { id: number; kind: 'movie' | 'tv'; title: string; year?: number; role?: string; poster?: string }
export type Who = { id: number; name: string; picture: boolean; here: (Card & { as: { job: Job; role: string }[] })[]; online: boolean }
export type WhoMore = { bio: string; born: string; died: string; place: string; films: Away[] }
export type Saga = { id: number; name: string; films: Card[] }

export const LACKS = ['found', 'sure', 'episodes', 'one', 'words', 'poster', 'plot', 'year', 'number', 'read'] as const
export type Lack = (typeof LACKS)[number]
export type Copy = Card & { path: string; size: number; height: number; codec: string; range: string; sound: string[]; words: string[] }
export type Lacking = Card & {
  what: string // to say that it is fine as it is
  path?: string
  there?: string // the title it has at TMDB
  thereYear?: number
  tmdb?: number
  without?: number // episodes with no subtitles
  of?: number
  missing?: { season: number; episodes?: number[]; all?: number }[]
  ended?: boolean
  copies?: Copy[]
}
export type Done = { gone: number; freed: number; failed: { title: string; why: string }[] }
export type Goes = Card & { size: number; by: number; last: number; path: string }
export type Kept = 'locked' | 'favorite' | 'want' | 'going' | 'waiting' | 'recent'
export type Notices = { episodes: boolean; films: boolean; mail: boolean; address: string; canMail: boolean }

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
export const faceUrl = (p: { id: number; picture?: string | boolean }) => `${at}/person/${p.id}/picture?v=${p.picture}`
export const awayUrl = (a: Away) => a.poster && `${at}/poster${a.poster}`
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
  want: (id: string, on: boolean) => request('PUT', `${item(id)}/want`, { on }),
  follow: (id: string, on: boolean) => request('PUT', `${item(id)}/follow`, { on }),
  person: (id: string) => request<Who>('GET', `${at}/person/${id}`),
  personMore: (id: string) => request<WhoMore>('GET', `${at}/person/${id}/more`),
  sets: () => request<Saga[]>('GET', `${at}/sets`),
  setMore: (id: number) => request<Away[]>('GET', `${at}/sets/${id}/more`),
  notices: () => request<Notices>('GET', `${at}/notices`),
  setNotices: (n: { episodes: boolean; films: boolean; mail: boolean; lang: string }) => request<Notices>('PUT', `${at}/notices`, n),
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

  tidy: (lang: string) => request<Record<Lack, number>>('GET', `${at}/admin/tidy?lang=${lang}`),
  lacking: (lack: Lack, lang: string) => request<{ all: Lacking[]; of: number }>('GET', `${at}/admin/tidy/${lack}?lang=${lang}`),
  fine: (what: string) => request('POST', `${at}/admin/fine`, { what }),
  keepCopy: (keep: string) => request<Done>('POST', `${at}/admin/copies`, { keep }),
  goes: (days: number) => request<{ films: Goes[]; kept: Partial<Record<Kept, number>> }>('GET', `${at}/admin/clean?days=${days}`),
  clean: (days: number, ids: string[]) => request<Done>('POST', `${at}/admin/clean?days=${days}`, { ids }),
  lock: (id: string, on: boolean) => request('PUT', `${at}/admin/item/${id}/lock`, { on }),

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
