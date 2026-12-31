import { trn } from './i18n'

// "1 file", "1,200 files". Each thing that is counted is written out here:
// other languages don't just add an s.
const THINGS = {
  album: (n: number) => trn(n, '{n} album', '{n} albums'),
  artist: (n: number) => trn(n, '{n} artist', '{n} artists'),
  book: (n: number) => trn(n, '{n} book', '{n} books'),
  day: (n: number) => trn(n, '{n} day', '{n} days'),
  episode: (n: number) => trn(n, '{n} episode', '{n} episodes'),
  file: (n: number) => trn(n, '{n} file', '{n} files'),
  film: (n: number) => trn(n, '{n} film', '{n} films'),
  folder: (n: number) => trn(n, '{n} folder', '{n} folders'),
  hour: (n: number) => trn(n, '{n} hour', '{n} hours'),
  item: (n: number) => trn(n, '{n} item', '{n} items'),
  minute: (n: number) => trn(n, '{n} minute', '{n} minutes'),
  play: (n: number) => trn(n, '{n} play', '{n} plays'),
  reminder: (n: number) => trn(n, '{n} reminder', '{n} reminders'),
  series: (n: number) => trn(n, '{n} show', '{n} shows'),
  song: (n: number) => trn(n, '{n} song', '{n} songs'),
  star: (n: number) => trn(n, '{n} star', '{n} stars'),
  week: (n: number) => trn(n, '{n} week', '{n} weeks'),
}

export const count = (n: number, thing: keyof typeof THINGS) => THINGS[thing](n)
