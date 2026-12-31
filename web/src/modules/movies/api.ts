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
  stars?: number // what they think of it: 1 to 10, half a star each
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
  keeps?: boolean // may be kept on a device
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
export type Notices = { episodes: boolean; films: boolean; series: boolean; mail: boolean; address: string; canMail: boolean }

export type Because = { of: Card; films: Card[] }
// What a film, or the episodes of a series, have besides what the card says.
export type Facet = { sound?: string[]; words?: string[]; by?: number[]; each?: number }
export type Facets = { of: Record<string, Facet>; people: Record<number, string> }
export type SeenOn = { id: number; at: number }
export type Year = {
  year: number
  years: number[]
  films: { id: number; title: string; year: number; day: string; stars: number; again: boolean; film?: Card }[]
  filmsBy: number[]
  episodesBy: number[]
  seconds: number[]
  genres: { name: string; n: number }[]
  shows: { title: string; episodes: number; id?: string; picture?: string }[]
  days: number
  people: Record<'actors' | 'directors', { id: number; name: string; picture: boolean; n: number }[]>
}
export type Found = { file: number; lang: string; name: string; by?: string; taken: number; same?: boolean; deaf?: boolean; forced?: boolean; machine?: boolean; trusted?: boolean }
export type Aired = { show: string; id: string; season: number; episode: number; title: string; day: string; here?: boolean; seen?: boolean }
export type Which = 'films' | 'episodes'
export type MoveState = 'ready' | 'audience' | 'taken' | 'unsure' | 'number' | 'odd' | 'arriving' | 'denied'
export type Move = { id: string; title: string; disk: string; from: string; to: string; state: MoveState }
export type Order = { pattern: string; default: string; fields: string[]; moves: Move[]; total: number; counts: Partial<Record<MoveState, number>>; inPlace: number }
export type Trakt = { app: boolean; on: boolean; name?: string; problem?: '' | 'gone' | 'blocked' }

export type Folder = { id: number; disk: string; path: string }
export type Shown = { device: string; app: string; ip: string; home: boolean }
export type Ask = { what: string; times: number }
export type Span = { days: number[]; from: number; to: number }
export type Hours = { spans: Span[]; zone: string }
export type Watcher = { id: number; name: string; hours?: Hours }
export type Online = { on: boolean; language: string; left: number; known: number; unknown: number; trouble: string }
export type Hit = { id: number; title: string; year: number; plot: string; poster: string }


const zone = encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
export const boxdUrl = `${at}/letterboxd?zone=${zone}`
const item = (id: string) => `${at}/item/${id}`

export const pictureUrl = (c: { id: string; picture: string }) => `${item(c.id)}/picture/poster?v=${c.picture}`
export const backdropUrl = (c: { id: string; backdrop?: string }) => (c.backdrop ? `${item(c.id)}/picture/backdrop?v=${c.backdrop}` : undefined)
export const faceUrl = (p: { id: number; picture?: string | boolean }) => `${at}/person/${p.id}/picture?v=${p.picture}`
export const awayUrl = (a: Away) => a.poster && `${at}/poster${a.poster}`
const WORDS_AT_ONCE = 600 // seconds of subtitles
export const fileUrl = (id: string) => `${item(id)}/file`
export const liveUrl = (id: string, from: number, audio: number | undefined, sound: string) => `${item(id)}/live?${new URLSearchParams({ at: String(from), sound, ...(audio === undefined ? {} : { audio: String(audio) }) })}`
export const wordsUrl = (id: string, n: number) => `${item(id)}/subtitle/${n}`

// What a person has in a Jellyfin that isn't here yet.
export type Boxd = { seen: number; stars: number; missing: number; missingList: { title: string; year?: number }[] }
export type Bring = { seen: number; episodes: number; going: number; favorites: number; missing: number; missingList: { title: string; year?: number; show?: string }[] }

export const moviesApi = {
  home: () => request<Home>('GET', `${at}/home`),
  all: () => request<All>('GET', `${at}/all`),
  item: (id: string) => request<Item>('GET', item(id)),
  seen: (id: string, on: boolean) => request('PUT', `${item(id)}/seen`, { on }),
  favorite: (id: string, on: boolean) => request('PUT', `${item(id)}/favorite`, { on }),
  want: (id: string, on: boolean) => request('PUT', `${item(id)}/want`, { on }),
  follow: (id: string, on: boolean) => request('PUT', `${item(id)}/follow`, { on }),
  stars: (id: string, stars: number) => request('PUT', `${item(id)}/stars`, { stars }),
  because: () => request<Because[]>('GET', `${at}/because`),
  facets: () => request<Facets>('GET', `${at}/facets`),
  year: (year?: number) => request<Year>('GET', `${at}/year?zone=${zone}${year ? `&year=${year}` : ''}`),
  seenOn: (id: string) => request<SeenOn[]>('GET', `${item(id)}/diary`),
  addSeen: (id: string, day: string) => request('POST', `${item(id)}/diary?zone=${zone}`, { day }),
  moveSeen: (row: number, day: string) => request('PUT', `${at}/diary/${row}?zone=${zone}`, { day }),
  dropSeen: (row: number) => request('DELETE', `${at}/diary/${row}`),
  findWords: (id: string, langs: string[]) => request<{ on: boolean; may: boolean; found: Found[] }>('GET', `${item(id)}/words?lang=${langs.join(',')}`),
  takeWords: (id: string, f: Found) => request<{ left: number }>('POST', `${item(id)}/words`, { file: f.file, lang: f.lang, forced: !!f.forced, deaf: !!f.deaf }),
  putWords: (id: string, file: Blob, lang: string, forced: boolean, deaf: boolean) =>
    request('POST', `${item(id)}/words/file?${new URLSearchParams({ lang, ...(forced ? { forced: '1' } : {}), ...(deaf ? { deaf: '1' } : {}) })}`, file),
  dropWords: (id: string, n: number) => request('DELETE', `${item(id)}/words/${n}`),
  calendar: (from: string, to: string) => request<Aired[]>('GET', `${at}/calendar?from=${from}&to=${to}`),
  trakt: () => request<Trakt>('GET', `${at}/trakt`),
  traktConnect: () => request<{ code: string; url: string; every: number }>('POST', `${at}/trakt/connect`),
  traktCheck: () => request<{ state: 'waiting' | 'on' | 'over' | 'refused' }>('POST', `${at}/trakt/check`),
  traktSync: (o: { send: boolean; bring: boolean }) => request<{ brought: number; stars: number; sent: number }>('POST', `${at}/trakt/sync`, o),
  traktLeave: () => request('DELETE', `${at}/trakt`),
  boxd: (file: Blob) => request<Boxd>('POST', `${at}/letterboxd`, file),
  person: (id: string) => request<Who>('GET', `${at}/person/${id}`),
  personMore: (id: string) => request<WhoMore>('GET', `${at}/person/${id}/more`),
  sets: () => request<Saga[]>('GET', `${at}/sets`),
  setMore: (id: number) => request<Away[]>('GET', `${at}/sets/${id}/more`),
  notices: () => request<Notices>('GET', `${at}/notices`),
  setNotices: (n: { episodes: boolean; films: boolean; series: boolean; mail: boolean; lang: string }) => request<Notices>('PUT', `${at}/notices`, n),
  // Also as the page goes away. when: in seconds, for what was before. Says
  // whether the server was there to hear it.
  place: (id: string, seconds: number, done: boolean, when = 0) =>
    fetch(`${item(id)}/place`, { method: 'PUT', keepalive: true, credentials: 'same-origin', headers: { 'X-Browsy': '1', 'Content-Type': 'application/json' }, body: JSON.stringify({ at: seconds, done, when }) }).then(
      (r) => r.status < 500 && r.status !== 401,
      () => false,
    ),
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

  words: () => request<{ on: boolean; name: string }>('GET', `${at}/admin/words`),
  setWords: (o: { key: string; name: string; password: string }) => request('PUT', `${at}/admin/words`, o),
  traktApp: () => request<{ on: boolean }>('GET', `${at}/admin/trakt`),
  setTraktApp: (o: { id: string; secret: string }) => request('PUT', `${at}/admin/trakt`, o),
  order: (kind: Which, pattern: string) => request<Order>('GET', `${at}/admin/order?${new URLSearchParams({ kind, pattern })}`),
  putInOrder: (kind: Which, pattern: string, picked: { only?: string[]; except?: string[]; also?: string[] }) =>
    request<{ n: number }>('POST', `${at}/admin/order`, { kind, pattern, ...picked }),

  tidy: (lang: string) => request<Record<Lack, number>>('GET', `${at}/admin/tidy?lang=${lang}`),
  lacking: (lack: Lack, lang: string) => request<{ all: Lacking[]; of: number }>('GET', `${at}/admin/tidy/${lack}?lang=${lang}`),
  fine: (what: string) => request('POST', `${at}/admin/fine`, { what }),
  keepCopy: (keep: string) => request<Done>('POST', `${at}/admin/copies`, { keep }),
  goes: (days: number) => request<{ films: Goes[]; kept: Partial<Record<Kept, number>> }>('GET', `${at}/admin/clean?days=${days}`),
  clean: (days: number, ids: string[]) => request<{ n: number }>('POST', `${at}/admin/clean?days=${days}`, { ids }),
  lock: (id: string, on: boolean) => request('PUT', `${at}/admin/item/${id}/lock`, { on }),

  // The shortest address a TV gets through at, if any: asked without a login,
  // as it does. What stands before Browsy may want one of its own, and let
  // only /jellyfin through.
  open: async () => {
    for (const path of ['', '/jellyfin']) {
      const res = await fetch(`${path}/System/Info/Public`, { credentials: 'omit', redirect: 'manual', cache: 'no-store' }).catch(() => null)
      if (res?.ok && res.headers.get('Content-Type')?.includes('json')) return location.origin + path
    }
    return ''
  },
  bringing: () => request<{ server: string }>('GET', `${at}/bring`),
  bring: (server: string, username: string, password: string) => request<Bring>('POST', `${at}/bring`, { server, username, password }),
  bringSave: () => request<Bring>('POST', `${at}/bring/save`),
  look: (code: string) => request<Shown>('POST', `${at}/code`, { code }),
  connect: (code: string) => request('POST', `${at}/code/connect`, { code }),
  app: (name: string) => request<{ username: string; password: string }>('POST', `${at}/apps`, { name }),
}

// Where a film comes from: the server as one who logged in, a link
// (LinkPage), or this device (device.ts).
export type From = {
  file: (id: string) => string
  live?: (id: string, from: number, audio: number | undefined, sound: string) => string
  from?: (id: string, seconds: number) => Promise<{ from: number }>
  // Lists of parts, for Safari.
  parts?: (id: string, seconds: number, audio: number | undefined, sound: string, instead: string) => Promise<{ src: string; from: number; id: string }>
  words: (id: string, n: number, from: number, stop: AbortSignal) => Promise<Response>
  wordsAtOnce: number // how many seconds of those inside a film; 0 for all
  picture: (c: Card) => string
  still: () => Promise<'yes' | 'hours' | 'lost'> // after it failed: may one watch?
}
export const server: From = {
  file: fileUrl,
  live: liveUrl,
  from: moviesApi.from,
  parts: (...a) => moviesApi.parts(...a).then((p) => ({ src: `${at}/${p.list}`, from: p.from, id: p.id })),
  words: (id, n, from, signal) => fetch(`${wordsUrl(id, n)}?at=${from}&for=${WORDS_AT_ONCE}`, { signal, credentials: 'same-origin' }),
  wordsAtOnce: WORDS_AT_ONCE,
  picture: pictureUrl,
  still: () => moviesApi.home().then((h) => (h.open ? 'yes' : 'hours'), () => 'lost'),
}
