// What songs and albums can be ordered and chosen by, as the server names it.
export type Choice = readonly (readonly [string, string])[]
export const ALBUM_SORTS: Choice = [
  ['newest', 'Newest here'],
  ['alphabeticalByName', 'Title'],
  ['alphabeticalByArtist', 'Artist'],
  ['year', 'Year, latest first'],
  ['oldest', 'Year, oldest first'],
  ['recent', 'Played lately'],
  ['frequent', 'Most played'],
]
export const SONG_SORTS: Choice = [
  ['title', 'Title'],
  ['artist', 'Artist'],
  ['newest', 'Newest here'],
  ['year', 'Year, latest first'],
  ['oldest', 'Year, oldest first'],
  ['recent', 'Played lately'],
  ['frequent', 'Most played'],
  ['longest', 'Longest'],
  ['shortest', 'Shortest'],
]
export const BPM_SORTS: Choice = [
  ['slowest', 'Slowest'],
  ['fastest', 'Fastest'],
]
export const BPM: Choice = [
  ['1-89', 'Under 90 BPM'],
  ['90-109', '90 to 109 BPM'],
  ['110-129', '110 to 129 BPM'],
  ['130-149', '130 to 149 BPM'],
  ['150-', '150 BPM and more'],
]
export const QUALITY: Choice = [
  ['lossless', 'Lossless'],
  ['hires', 'Better than a CD'],
  ['lossy', 'Compressed'],
  ['low', 'Under 192 kbit/s'],
]
export const PLAYED: Choice = [
  ['never', 'Never played'],
  ['yes', 'Played before'],
]
