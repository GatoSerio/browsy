import { tr } from '../../lib/i18n'
// What songs and albums can be ordered and chosen by, as the server names it.
export type Choice = readonly (readonly [string, string])[]
export const ALBUM_SORTS: Choice = [
  ['newest', tr('Newest here')],
  ['alphabeticalByName', tr('Title')],
  ['alphabeticalByArtist', tr('Artist')],
  ['year', tr('Year, latest first')],
  ['oldest', tr('Year, oldest first')],
  ['recent', tr('Played lately')],
  ['frequent', tr('Most played')],
]
export const SONG_SORTS: Choice = [
  ['title', tr('Title')],
  ['artist', tr('Artist')],
  ['newest', tr('Newest here')],
  ['year', tr('Year, latest first')],
  ['oldest', tr('Year, oldest first')],
  ['recent', tr('Played lately')],
  ['frequent', tr('Most played')],
  ['longest', tr('Longest')],
  ['shortest', tr('Shortest')],
]
export const BPM_SORTS: Choice = [
  ['slowest', tr('Slowest')],
  ['fastest', tr('Fastest')],
]
export const BPM: Choice = [
  ['1-89', tr('Under 90 BPM')],
  ['90-109', tr('{from} to {to}', { from: 90, to: 109 }) + ' BPM'],
  ['110-129', tr('{from} to {to}', { from: 110, to: 129 }) + ' BPM'],
  ['130-149', tr('{from} to {to}', { from: 130, to: 149 }) + ' BPM'],
  ['150-', tr('150 BPM and more')],
]
export const QUALITY: Choice = [
  ['lossless', tr('Lossless')],
  ['hires', tr('Better than a CD')],
  ['lossy', tr('Compressed')],
  ['low', tr('Under 192 kbit/s')],
]
export const PLAYED: Choice = [
  ['never', tr('Never played')],
  ['yes', tr('Played before')],
]
