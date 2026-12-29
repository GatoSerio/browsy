import { fold } from '../../lib/fold'
import type { EditSong, Fields, Numbers, Offer, OfferTrack, OfferWords } from './api'

const plain = (s: string) => fold(s).replace(/[^\p{L}\p{N}]+/gu, '')

// Which of the songs on offer each of ours is: the same title and number
// first, then the title alone, a title inside the other, and last the number,
// if both albums have as many songs and the lengths agree.
export function matchTracks(songs: EditSong[], tracks: OfferTrack[]): Map<string, OfferTrack> {
  const out = new Map<string, OfferTrack>()
  const left = new Set(tracks)
  const numbered = (s: EditSong, t: OfferTrack) => s.now.track === String(t.track) && (!s.now.disc || s.now.disc === String(t.disc))
  const near = (s: EditSong, t: OfferTrack, by: number) => !t.seconds || !s.seconds || Math.abs(t.seconds - s.seconds) <= by
  const title = (s: EditSong) => plain(s.now.title)
  const inside = (a: string, b: string) => a.length > 3 && b.length > 3 && (a.includes(b) || b.includes(a))
  const rules: ((s: EditSong, t: OfferTrack) => boolean)[] = [
    (s, t) => title(s) === plain(t.title) && numbered(s, t),
    (s, t) => title(s) === plain(t.title) && near(s, t, 8),
    (s, t) => title(s) === plain(t.title),
    (s, t) => inside(title(s), plain(t.title)) && near(s, t, 15),
    (s, t) => songs.length === tracks.length && numbered(s, t) && near(s, t, 4),
  ]
  for (const rule of rules)
    for (const s of songs) {
      if (out.has(s.id)) continue
      const t = [...left].find((t) => rule(s, t))
      if (t) {
        out.set(s.id, t)
        left.delete(t)
      }
    }
  return out
}

// What MusicBrainz calls a song, from an offer of its own: only as far as the
// details in the form say the same as the offer. undefined if that is
// nothing.
export function numbersFor(row: Fields, offer: Offer, track?: OfferTrack): Numbers | undefined {
  const from = track?.brainz ?? (offer.title ? offer.brainz : undefined)
  const same = (a: string, b?: string) => plain(a) !== '' && plain(a) === plain(b ?? '')
  const names = (s?: string) => (s ?? '').split(/[;,&]/).map(plain).filter(Boolean)
  const by = names(track?.artist || offer.artist || offer.albumArtist)
  if (!from?.recording_mbid || !same(row.title, track?.title ?? offer.title) || !names(row.artist).some((n) => by.includes(n))) return
  const out: Numbers = { recording_mbid: from.recording_mbid, artist_mbids: from.artist_mbids }
  if (from.release_mbid && same(row.album, offer.album)) Object.assign(out, { release_mbid: from.release_mbid, release_group_mbid: from.release_group_mbid, track_mbid: from.track_mbid })
  return out
}

export const knows = (had: Numbers, n: Numbers) => had.recording_mbid === n.recording_mbid && (!n.release_mbid || had.release_mbid === n.release_mbid)

// ---- What is surely the same, for many at once (Batch.tsx) ----

// A name without what only tells its editions apart: "(Remastered 2011)",
// "[Deluxe Edition]", "(feat. Rui)". "(Live)" stays: that is another one.
const bare = (s: string) =>
  plain(s.replace(/[([][^)\]]*\b(feat|ft|featuring|remaster(ed)?|deluxe|expanded|bonus|anniversary|edition)\b[^)\]]*[)\]]/gi, '').replace(/ - [^-]*\bremaster(ed)?\b.*$/i, '')) || plain(s)
const sameName = (a: string, b: string) => bare(a) !== '' && bare(a) === bare(b)
const people = (s: string) => [s, ...s.split(/[;,&]/)].map((n) => plain(n.trim().replace(/^the /i, ''))).filter(Boolean)
const sameArtist = (a: string, b: string) => {
  const of = people(b)
  return people(a).some((n) => of.includes(n))
}
const several = (artist: string) => /^(various( artists)?|v\.?a\.?|v[aá]rios( artistas)?)$/i.test(artist.trim())

// Of an album by several, the number of songs has to agree too.
export const surelyAlbum = (o: Offer, album: string, artist: string, songs: number) =>
  sameName(o.album ?? '', album) && (several(artist) ? o.songs === songs : sameArtist(o.albumArtist ?? '', artist))

// Words with times only fit a recording as long as this one.
export function surelyWords(found: OfferWords[], title: string, artist: string, seconds: number) {
  const same = found.filter((w) => sameName(w.title, title) && sameArtist(w.artist, artist))
  const near = (w: OfferWords, by: number) => Math.abs(w.seconds - seconds) <= by
  return same.find((w) => w.timed && near(w, 3)) ?? same.find((w) => !w.timed && (!w.seconds || near(w, 10)))
}
