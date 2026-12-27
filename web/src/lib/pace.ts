// How fast this person reads, in characters a second, learned from the pages
// they turn. Kept in this browser.
const KEY = 'browsy.pace'
const USUAL = 18 // some 200 words a minute

let pace = (() => {
  const v = Number(localStorage.getItem(KEY))
  return v >= 4 && v <= 80 ? v : USUAL
})()

export const readingPace = () => pace

// A stretch read. Pages only looked through, and pauses, don't count.
export function readStretch(characters: number, seconds: number) {
  if (characters < 150 || seconds < 3 || seconds > 600) return
  const v = characters / seconds
  if (v < 4 || v > 80) return
  // Longer stretches say more.
  const w = Math.min(0.25, characters / 12_000)
  pace += (v - pace) * w
  localStorage.setItem(KEY, pace.toFixed(2))
}
