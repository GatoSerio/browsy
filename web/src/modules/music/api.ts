import { ApiError, request } from '../../api'
import type { Track } from '../../lib/player'
import type { LyricLine } from '../../lib/subtitles'

const at = '/api/m/music'

export type Song = {
  id: string
  title: string
  album?: string
  artist?: string
  albumId: string
  artistId: string
  artists?: { id: string; name: string }[]
  coverArt?: string
  duration: number
  track?: number
  discNumber?: number
  suffix: string
  path: string
  starred?: string
  playCount?: number
  replayGain?: { trackGain?: number; albumGain?: number }
}
export type Album = { id: string; name: string; artist?: string; artistId: string; coverArt?: string; songCount: number; duration: number; year?: number; genre?: string; starred?: string; song?: Song[] }
export type Artist = { id: string; name: string; albumCount: number; coverArt?: string; starred?: string; album?: Album[] }
export type ArtistPage = { artist: Artist; songs: number; top: Song[]; albums: Album[]; singles: Album[]; compilations: Album[]; appears: Album[]; similar: Artist[]; wikipedia: boolean }
export type About = { known: boolean; later?: boolean; text: string; page: string; photo: string; photoBy: string; photoPage: string }
export type Wikipedia = { on: boolean; lang: string; contact: string }
export type Who = { id: string; name: string; about: string }
export type FindBy = { decades: number[]; bpm: boolean; lossless: boolean; lossy: boolean }
export type Everything = {
  song: Song & { created?: string; played?: string; playCount?: number }
  disk: string
  path: string
  size: number
  modified: number
  info: { codec?: string; duration?: number; bitrate?: number; sampleRate?: number; channels?: number; bits?: number; trackGain?: number; albumGain?: number }
  tags: { name: string; label?: string; value: string }[]
  pictures: { kind: string; type?: string; about?: string; size: number; width?: number; height?: number }[]
  lyricsFile: string
}
export type Playlist = { id: string; name: string; owner: string; public: boolean; readonly?: boolean; songCount: number; duration: number; coverArt?: string; entry?: Song[] }
export type Genre = { value: string; songCount: number; albumCount: number }
export type Status = { setUp: boolean; reading: boolean; todo: number; done: number }
export type Folder = { id: number; disk: string; path: string }
export type MyFolder = Folder & { name: string; hidden: boolean }

export type BringPlan = {
  songs: number // there
  found: number // of them, here
  played: number
  plays: number
  starred: number
  rated: number
  albums: number
  artists: number
  playlists: { name: string; songs: number; found: number; state: 'new' | 'update' | 'same' | 'changed' }[]
  missing: number
  missingList: { title: string; artist: string; album: string; plays: number }[]
}
export type Bringing = { server: string; step: '' | 'reading' | 'ready' | 'failed'; read?: number; problem?: string; from?: string; username?: string; plan?: BringPlan }

type Person = { id: number; name: string }
export type Listening = {
  me: number
  now: { person: Person; app: string; since: number; song: Song }[]
  people: Person[] // the others who show what they listen to
  shown: boolean
  listenbrainz: { name: string; problem: string; waiting: number }
}
export type Played = { at: number; app: string; title: string; artist: string; album: string; song?: Song }
export type Most = { plays: number; seconds: number; songs: { plays: number; song: Song }[]; artists: { id: string; name: string; plays: number }[] }

export type Params = Record<string, string | number | boolean | undefined | (string | number)[]>
function form(p: Params) {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(p)) for (const x of Array.isArray(v) ? v : [v]) if (x !== undefined && x !== '') sp.append(k, String(x))
  return sp
}
type Answer<T> = { 'subsonic-response': T & { status: string; error?: { message?: string } } }
function open<T>(r: Answer<T>): T {
  const a = r['subsonic-response']
  if (a.status !== 'ok') throw new ApiError(400, { error: a.error?.message ?? 'it didn’t work' })
  return a
}
// The library speaks as it does to music apps (docs/modules.md).
const get = async <T,>(m: string, p: Params = {}) => open(await request<Answer<T>>('GET', `${at}/rest/${m}?${form(p)}`))
const post = async <T,>(m: string, p: Params) => open(await request<Answer<T>>('POST', `${at}/rest/${m}`, new Blob([form(p).toString()], { type: 'application/x-www-form-urlencoded' })))

export const ALBUMS = 60
export const SONGS = 100

export const musicApi = {
  status: () => request<Status>('GET', `${at}/status`),
  albums: async (type: string, offset = 0, more: Params = {}, size = ALBUMS) => (await get<{ albumList2: { album?: Album[] } }>('getAlbumList2', { type, offset, size, ...more })).albumList2.album ?? [],
  album: async (id: string) => (await get<{ album: Album }>('getAlbum', { id })).album,
  artists: async () => ((await get<{ artists: { index?: { name: string; artist: Artist[] }[] } }>('getArtists')).artists.index ?? []).flatMap((i) => i.artist),
  artist: (id: string) => request<ArtistPage>('GET', `${at}/artists/${id}`),
  about: (id: string) => request<About>('GET', `${at}/artists/${id}/about`),
  who: (id: string, name: string) => request<{ now: string; found: Who[] }>('GET', `${at}/admin/artists/${id}/who?${form({ name })}`),
  pickWho: (id: string, who: string) => request<About>('PUT', `${at}/admin/artists/${id}/who`, { id: who }),
  wikipedia: () => request<Wikipedia>('GET', `${at}/admin/about`),
  setWikipedia: (w: Wikipedia) => request<Wikipedia>('PUT', `${at}/admin/about`, w),
  everything: (id: string) => request<Everything>('GET', `${at}/songs/${id}`),
  findBy: () => request<FindBy>('GET', `${at}/find/by`),
  findSongs: (p: Params, offset = 0, size = SONGS) => request<Song[]>('GET', `${at}/find/songs?${form({ ...p, offset, size })}`),
  findAlbums: (p: Params, offset = 0) => request<Album[]>('GET', `${at}/find/albums?${form({ ...p, offset, size: ALBUMS })}`),
  genres: async () => (await get<{ genres: { genre?: Genre[] } }>('getGenres')).genres.genre ?? [],
  search: async (query: string) => {
    const r = (await get<{ searchResult3: { artist?: Artist[]; album?: Album[]; song?: Song[] } }>('search3', { query, artistCount: 12, albumCount: 24, songCount: 60 })).searchResult3
    return { artists: r.artist ?? [], albums: r.album ?? [], songs: r.song ?? [] }
  },
  starred: async () => {
    const r = (await get<{ starred2: { artist?: Artist[]; album?: Album[]; song?: Song[] } }>('getStarred2')).starred2
    return { artists: r.artist ?? [], albums: r.album ?? [], songs: r.song ?? [] }
  },
  random: async (genre?: string) => (await get<{ randomSongs: { song?: Song[] } }>('getRandomSongs', { size: 500, genre })).randomSongs.song ?? [],
  star: (id: string, on: boolean) => post(on ? 'star' : 'unstar', { id }),
  scrobble: (id: string, submission: boolean) => post('scrobble', { id, submission, c: 'Browsy' }),
  playlists: async () => (await get<{ playlists: { playlist?: Playlist[] } }>('getPlaylists')).playlists.playlist ?? [],
  playlist: async (id: string) => (await get<{ playlist: Playlist }>('getPlaylist', { id })).playlist,
  createPlaylist: async (name: string, songId: string[] = []) => (await post<{ playlist: Playlist }>('createPlaylist', { name, songId })).playlist,
  addToPlaylist: (playlistId: string, songIdToAdd: string[]) => post('updatePlaylist', { playlistId, songIdToAdd }),
  takeOut: (playlistId: string, songIndexToRemove: number) => post('updatePlaylist', { playlistId, songIndexToRemove }),
  changePlaylist: (playlistId: string, p: { name?: string; public?: boolean }) => post('updatePlaylist', { playlistId, ...p }),
  deletePlaylist: (id: string) => post('deletePlaylist', { id }),
  lyrics: async (id: string): Promise<LyricLine[]> => {
    const l = (await get<{ lyricsList: { structuredLyrics?: { synced: boolean; line: { start?: number; value: string }[] }[] } }>('getLyricsBySongId', { id })).lyricsList.structuredLyrics?.[0]
    return l?.line.map((x) => ({ time: l.synced ? (x.start ?? 0) / 1000 : 0, text: x.value })) ?? []
  },
  // The list that plays, the same on every device and app of the person.
  queue: async () => {
    const q = (await get<{ playQueueByIndex?: { entry?: Song[]; currentIndex?: number; position?: number; changed?: string } }>('getPlayQueueByIndex')).playQueueByIndex
    return { songs: q?.entry ?? [], at: q?.currentIndex ?? 0, seconds: (q?.position ?? 0) / 1000, changed: Date.parse(q?.changed ?? '') || 0 }
  },
  // Also when the page is closing, unless it is too long for that.
  keepQueue: (id: string[], currentIndex: number, seconds: number, closing = false) => {
    const body = form(id.length ? { id, currentIndex, position: Math.floor(seconds * 1000) } : {})
    return fetch(`${at}/rest/savePlayQueueByIndex`, { method: 'POST', credentials: 'same-origin', headers: { 'X-Browsy': '1' }, body, keepalive: closing && body.toString().length < 60_000 })
  },
  bringing: () => request<Bringing>('GET', `${at}/bring`),
  bring: (server: string, username: string, password: string) => request<Bringing>('POST', `${at}/bring`, { server, username, password }),
  bringStop: () => request<Bringing>('DELETE', `${at}/bring`),
  bringSave: () => request<BringPlan>('POST', `${at}/bring/save`),
  listening: () => request<Listening>('GET', `${at}/listening`),
  showListening: (shown: boolean) => request<Listening>('PUT', `${at}/listening`, { shown }),
  plays: (person?: number, before = '') => request<{ plays: Played[]; next: string }>('GET', `${at}/plays?${form({ person, before })}`),
  forgetPlays: () => request<Listening>('DELETE', `${at}/plays`),
  most: (person: number | undefined, days: number) => request<Most>('GET', `${at}/most?${form({ person, days })}`),
  brainz: (token: string) => request<Listening>('PUT', `${at}/listenbrainz`, { token }),
  brainzStop: () => request<Listening>('DELETE', `${at}/listenbrainz`),
  scan: () => post('startScan', {}),
  folders: () => request<Folder[]>('GET', `${at}/admin/folders`),
  addFolder: (disk: string, path: string) => request<Folder[]>('POST', `${at}/admin/folders`, { disk, path }),
  removeFolder: (id: number) => request<Folder[]>('DELETE', `${at}/admin/folders/${id}`),
  myFolders: () => request<MyFolder[]>('GET', `${at}/folders`),
  hideFolder: (id: number, hidden: boolean) => request<MyFolder[]>('PUT', `${at}/folders/${id}`, { hidden }),
  app: (name: string) => request<{ username: string; password: string }>('POST', `${at}/apps`, { name }),
}

export const coverUrl = (id: string | undefined, size: 256 | 600 = 600) => (id ? `${at}/rest/getCoverArt?${form({ id, size })}` : undefined)
export const songUrl = (id: string) => `${at}/rest/download?${form({ id })}`

export const albumLink = (id: string) => `/music?album=${encodeURIComponent(id)}`
export const artistLink = (id: string) => `/music?artist=${encodeURIComponent(id)}`

export const trackOf = (s: Song): Track => ({
  key: `music:${s.id}`,
  src: `${at}/rest/stream?${form({ id: s.id, format: 'raw' })}`,
  other: `${at}/rest/stream?${form({ id: s.id, format: 'mp3', maxBitRate: 256 })}`,
  title: s.title,
  artist: s.artist,
  album: s.album,
  artists: (s.artists ?? (s.artist ? [{ id: s.artistId, name: s.artist }] : [])).map((a) => ({ name: a.name, page: artistLink(a.id) })),
  albumPage: albumLink(s.albumId),
  cover: coverUrl(s.coverArt),
  length: s.duration,
  gain: s.replayGain?.trackGain ?? s.replayGain?.albumGain,
  lyrics: () => musicApi.lyrics(s.id),
})
export const idOf = (t: Track) => t.key.slice('music:'.length)

export function lasts(seconds: number) {
  const m = Math.round(seconds / 60)
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${m % 60} min`
}
