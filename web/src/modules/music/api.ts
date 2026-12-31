import { ApiError, request } from '../../api'
import type { Track } from '../../lib/player'
import type { LyricLine } from '../../lib/subtitles'
import { tr } from '../../lib/i18n'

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
  size?: number
  bitRate?: number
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
export type EditSong = { id: string; now: Fields; fixed: Partial<Fields>; cover?: string; ownCover: boolean; words: boolean; seconds: number; file: string; locked: boolean; brainz: Numbers }
// What MusicBrainz calls a song.
export type Numbers = { recording_mbid?: string; track_mbid?: string; release_mbid?: string; release_group_mbid?: string; artist_mbids?: string[] }
export type FieldName = 'title' | 'artist' | 'album' | 'albumArtist' | 'genre' | 'year' | 'track' | 'disc' | 'bpm' | 'kind'
export type Fields = Record<FieldName, string>
export type OfferTrack = { disc: number; track: number; title: string; artist: string; seconds?: number; brainz?: Numbers }
export type Offer = { brainz?: Numbers; id: string; source: string; edition?: string; songs?: number; seconds?: number; cover?: string; tracks?: OfferTrack[] } & Partial<Fields>
export type Unanswered = { source: string; busy: boolean }
export type OfferWords = { title: string; artist: string; album: string; seconds: number; timed: boolean; text: string }
export type Words = { text: string; file: string; beside: boolean }
export type Place = { id: string; name: string; for: string; on: boolean }
export type Lack = 'cover' | 'year' | 'genre' | 'lyrics' | 'names' | 'whole'
export type TwoWays = { kind: 'artist' | 'genre'; names: string; ways: { name: string; songs: number }[] }
export type Health = { songs: number; lacks: Record<Lack, number>; ways: TwoWays[]; inside: number }
// What goes on in the background (work.tsx). left and failed are by what the
// page knows each thing as.
export type WorkKind = 'copies' | 'inside' | 'names' | 'save' | 'look-albums' | 'look-lyrics'
export type WorkNow = { left: string[]; n: number; failed: Record<string, string>; stopped: boolean }
export type FoundField = { field: 'cover' | 'year' | 'genre' | 'lyrics'; value: string; source: string; timed?: boolean }
export type FoundRow = { id: string; key: string; title: string; artist: string; found: FoundField[]; error?: string }
export type Found = { rows: FoundRow[]; n: number; none: number; last: string; lacking: number; unknown?: FoundRow[] }
export type InsideSong = { id: string; title: string; artist: string; disk: string; path: string; changes: { field: FieldName | 'cover'; from?: string; to?: string }[]; state: 'ready' | 'denied' | 'arriving'; stamp: string }
export type CopyFile = {
  id: string
  title: string
  artist: string
  album: string
  year?: number
  track?: number
  disc?: number
  seconds: number
  format: string
  bitrate?: number
  bits?: number
  rate?: number
  size: number
  disk: string
  path: string
  cover?: string
  words?: boolean
  audience: number
  locked?: boolean
}
export type Copies = { why: 'same' | 'albums'; key: string; songs: CopyFile[] }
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
  listenbrainz: { name: string; problem: string; waiting: number; hearts: boolean; unknown: number; lists: boolean; listsOn: boolean; came: { name: string; songs: number; found: number }[] }
}
export type Played = { at: number; app: string; title: string; artist: string; album: string; song?: Song }
export type Most = { plays: number; seconds: number; songs: { plays: number; song: Song }[]; artists: { id: string; name: string; plays: number }[] }

export type SmartList = { id: string; rules: string }
type YearTop = { id?: string; name: string; artist?: string; cover?: string; plays: number; seconds: number }
export type Year = {
  year: number
  years: number[]
  plays: number
  seconds: number
  songs: number
  artists: number
  albums: number
  months: number[]
  hours: number[]
  days: number
  streak: number
  best: { day: string; plays: number; seconds: number } | null
  new: YearTop[]
  top: { songs: Song[]; plays: number[]; artists: YearTop[]; albums: YearTop[]; genres: YearTop[] }
}

export type Params = Record<string, string | number | boolean | undefined | (string | number)[]>
export function form(p: Params) {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(p)) for (const x of Array.isArray(v) ? v : [v]) if (x !== undefined && x !== '') sp.append(k, String(x))
  return sp
}
type Answer<T> = { 'subsonic-response': T & { status: string; error?: { message?: string } } }
function open<T>(r: Answer<T>): T {
  const a = r['subsonic-response']
  if (a.status !== 'ok') throw new ApiError(400, { error: a.error?.message ?? tr('it didn’t work') })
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
  findAlbums: (p: Params, offset = 0, size = ALBUMS) => request<Album[]>('GET', `${at}/find/albums?${form({ ...p, offset, size })}`),
  editLook: (what: { songs?: string[]; album?: string }) => request<EditSong[]>('POST', `${at}/edit/look`, what),
  edit: (songs: { id: string; set?: Partial<Record<FieldName, string | null>>; brainz?: Numbers }[], cover?: string) => request<{ songs: number; albums: string[] }>('PUT', `${at}/edit`, { songs, cover }),
  ownCover: (song: string, file: File) => request<{ id: string }>('POST', `${at}/covers?${form({ song })}`, file),
  wave: async (id: string) => (await request<{ wave: number[] }>('GET', `${at}/songs/${id}/wave`)).wave,
  words: (id: string) => request<Words>('GET', `${at}/songs/${id}/lyrics`),
  saveWords: (id: string, text: string) => request<Words>('PUT', `${at}/songs/${id}/lyrics`, { text }),
  health: () => request<Health>('GET', `${at}/health`),
  oneName: (kind: string, names: string, from: string[], to: string) => request<{ n: number }>('PUT', `${at}/names`, { kind, names, from, to }),
  apart: (kind: string, names: string) => request('POST', `${at}/names/apart`, { kind, names }),
  insideLook: (songs: string[] = []) => request<{ songs: InsideSong[]; total: number; ready: number; others: number }>('POST', `${at}/inside/look`, { songs }),
  insideWrite: (songs: InsideSong[]) => request<{ done: number; failed: { id: string; error: string }[] }>('POST', `${at}/inside`, { songs: songs.map(({ id, stamp }) => ({ id, stamp })) }),
  insideAll: (which: { except?: string[]; only?: string[] }) => request<{ n: number }>('POST', `${at}/inside/all`, which),
  copies: () => request<{ groups: Copies[]; same: number; albums: number; easy: { groups: number; songs: number; size: number } }>('GET', `${at}/copies`),
  trashCopies: (key: string, keep: string, trash: string[]) => request<{ n: number }>('POST', `${at}/copies/trash`, { key, keep, trash }),
  trashBest: (except: string[]) => request<{ n: number }>('POST', `${at}/copies/trash`, { best: true, except }),
  work: (kind: WorkKind) => request<WorkNow>('GET', `${at}/work?${form({ kind })}`),
  look: (lack: Lack, again: boolean) => request<{ n: number }>('POST', `${at}/look`, { lack, again }),
  found: (lack: Lack, after: string) => request<Found>('GET', `${at}/found?${form({ lack, after })}`),
  saveFound: (lack: Lack, last: string, except: Record<string, string[]>) => request<{ n: number }>('POST', `${at}/found/save`, { lack, last, except }),
  places: () => request<{ places: Place[]; edits: boolean; admin: boolean }>('GET', `${at}/lookup/places`),
  allPlaces: () => request<Place[]>('GET', `${at}/admin/places`),
  setPlace: (id: string, on: boolean) => request<Place[]>('PUT', `${at}/admin/places`, { id, on }),
  findAlbumOnline: (q: { song: string; artist: string; album: string; songs: number }) => request<{ results: Offer[]; failed: Unanswered[] }>('POST', `${at}/lookup/albums`, q),
  findSongOnline: (q: { song: string; title: string; artist: string; album: string; seconds: number }) => request<{ results: Offer[]; failed: Unanswered[] }>('POST', `${at}/lookup/songs`, q),
  findWords: (q: { song: string; title: string; artist: string; seconds: number }) => request<{ results: OfferWords[] }>('POST', `${at}/lookup/lyrics`, q),
  more: (song: string, id: string) => request<Offer>('GET', `${at}/lookup/more?${form({ song, id })}`),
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
  scrobble: (id: string, submission: boolean, time?: number) => post('scrobble', { id, submission, time, c: 'Browsy' }),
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
  bringSpotify: (files: File[]) => {
    const f = new FormData()
    files.forEach((x) => f.append('file', x))
    return request<Bringing>('POST', `${at}/bring/spotify`, f)
  },
  bringStop: () => request<Bringing>('DELETE', `${at}/bring`),
  bringSave: () => request<BringPlan>('POST', `${at}/bring/save`),
  listening: () => request<Listening>('GET', `${at}/listening`),
  showListening: (shown: boolean) => request<Listening>('PUT', `${at}/listening`, { shown }),
  plays: (person?: number, before = '') => request<{ plays: Played[]; next: string }>('GET', `${at}/plays?${form({ person, before })}`),
  forgetPlays: () => request<Listening>('DELETE', `${at}/plays`),
  most: (person: number | undefined, days: number) => request<Most>('GET', `${at}/most?${form({ person, days })}`),
  smart: () => request<SmartList[]>('GET', `${at}/smart`),
  newSmart: (name: string, rules: string) => request<SmartList>('POST', `${at}/smart`, { name, rules }),
  changeSmart: (id: string, rules: string) => request('PUT', `${at}/smart/${id}`, { rules }),
  smartAgain: (id: string) => request('POST', `${at}/smart/${id}/again`),
  smartStop: (id: string) => request('DELETE', `${at}/smart/${id}`),
  onDevice: (songs: string[]) => request<{ songs: Song[]; away: string[] }>('POST', `${at}/device`, { songs }),
  radio: (id: string, not: string[] = []) => request<Song[]>('POST', `${at}/radio`, { id, not }),
  year: (person: number | undefined, year: number | undefined) => request<Year>('GET', `${at}/year?${form({ person, year, zone: Intl.DateTimeFormat().resolvedOptions().timeZone })}`),
  brainz: (token: string) => request<Listening>('PUT', `${at}/listenbrainz`, { token }),
  brainzChoose: (c: { hearts: boolean; lists: boolean }) => request<Listening>('PUT', `${at}/listenbrainz/choices`, c),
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
export const offeredCover = (id: string, large = false) => `${at}/lookup/cover?${form({ id, large: large ? 1 : undefined })}`
export const songUrl = (id: string) => `${at}/rest/download?${form({ id })}`

export const albumLink = (id: string) => `/music?album=${encodeURIComponent(id)}`
export const artistLink = (id: string) => `/music?artist=${encodeURIComponent(id)}`

// As the file is, or as an MP3 of so many kbit/s.
export const streamUrl = (id: string, as: 'raw' | number) => `${at}/rest/stream?${form(as === 'raw' ? { id, format: 'raw' } : { id, format: 'mp3', maxBitRate: as })}`
// The words and the wave kept on this device (device.ts).
export const spare: { words?: (id: string) => Promise<LyricLine[] | undefined>; wave?: (id: string) => Promise<number[] | undefined> } = {}

export const trackOf = (s: Song): Track => ({
  key: `music:${s.id}`,
  src: streamUrl(s.id, 'raw'),
  other: streamUrl(s.id, 256),
  whole: true,
  title: s.title,
  artist: s.artist,
  album: s.album,
  artists: (s.artists ?? (s.artist ? [{ id: s.artistId, name: s.artist }] : [])).map((a) => ({ name: a.name, page: artistLink(a.id) })),
  albumPage: albumLink(s.albumId),
  cover: coverUrl(s.coverArt),
  length: s.duration,
  gain: s.replayGain?.trackGain ?? s.replayGain?.albumGain,
  lyrics: () =>
    musicApi.lyrics(s.id).catch(async (e) => {
      const l = await spare.words?.(s.id)
      if (l) return l
      throw e
    }),
  wave: async () => (await spare.wave?.(s.id).catch(() => undefined)) ?? musicApi.wave(s.id),
})
export const idOf = (t: Track) => t.key.slice('music:'.length)

export function lasts(seconds: number) {
  const m = Math.round(seconds / 60)
  return m < 60 ? tr('{x} min', { x: m }) : tr('{x} h {x2} min', { x: Math.floor(m / 60), x2: m % 60 })
}
