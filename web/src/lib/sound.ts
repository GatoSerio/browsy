// How the player sounds: even volume, songs that blend into each other, and
// an equaliser. All of it in this browser only.

import { tr } from './i18n'

// iPhones and iPads leave the volume to their own buttons, and go silent when
// they lock if the sound passes through the page. So there, none of this.
export const FIXED = /iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)

export const BANDS = [31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000]
export const PRESETS: Record<string, number[]> = {
  Flat: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
  Bass: [6, 6, 5, 3, 1, 0, 0, 0, 0, 0],
  Treble: [0, 0, 0, 0, 0, 1, 2, 4, 5, 6],
  Voice: [-6, -4, -2, 0, 2, 4, 4, 3, 1, -1],
  Loudness: [5, 4, 2, 0, -1, -1, 0, 1, 3, 5],
  Rock: [4, 3, 2, 0, -1, -1, 1, 3, 4, 4],
  Metal: [4, 3, 0, -1, -2, 0, 2, 4, 4, 3],
  Pop: [-1, 0, 1, 3, 4, 3, 1, 0, -1, -1],
  Dance: [5, 6, 4, 0, 0, 1, 2, 3, 2, 0],
  Electronic: [5, 5, 3, 0, -2, 1, 0, 1, 4, 5],
  'Hip-hop': [6, 5, 3, 2, -1, -1, 1, 0, 2, 3],
  'R&B': [3, 6, 5, 1, -2, -1, 1, 2, 2, 3],
  Jazz: [3, 2, 1, 2, -1, -1, 0, 1, 2, 3],
  Classical: [3, 3, 2, 1, -1, -1, 0, 2, 3, 3],
  Acoustic: [3, 3, 2, 1, 1, 1, 2, 3, 2, 1],
  Headphones: [3, 4, 2, 0, -1, 0, 1, -1, 2, 3],
  'Small speakers': [-6, -2, 4, 4, 2, 1, 1, 2, 3, 3],
  Night: [-6, -4, -2, 0, 1, 2, 2, 1, -1, -3],
}

// What they are called, for people; what is kept is the numbers.
export const SOUND_NAMES: Record<string, string> = {
  Flat: tr('Flat'),
  Bass: tr('Bass'),
  Treble: tr('Treble'),
  Voice: tr('Voice'),
  Loudness: tr('Loudness'),
  Dance: tr('Dance'),
  Electronic: tr('Electronic'),
  Classical: tr('Classical'),
  Acoustic: tr('Acoustic'),
  Headphones: tr('Headphones'),
  'Small speakers': tr('Small speakers'),
  Night: tr('Night'),
}

// The equaliser had six bands once: what was set then, on today's.
const OLD = [60, 170, 350, 1000, 3500, 10000]
function carried(eq: number[]): number[] {
  return BANDS.map((hz) => {
    const i = OLD.findIndex((o) => o >= hz)
    if (i === 0) return eq[0]
    if (i < 0) return eq[OLD.length - 1]
    const x = Math.log(hz / OLD[i - 1]) / Math.log(OLD[i] / OLD[i - 1])
    return Math.round(eq[i - 1] + (eq[i] - eq[i - 1]) * x)
  })
}

// blend: seconds; eq: dB of each band; own: the ones someone named.
export type Sound = { even: boolean; blend: number; eq: number[] | null; own: Record<string, number[]> }
const KEY = 'browsy.player.sound'
const load = (): Sound => {
  const none: Sound = { even: false, blend: 0, eq: null, own: {} }
  if (FIXED) return none
  try {
    const s = { ...none, ...JSON.parse(localStorage.getItem(KEY) || '{}') }
    if (Array.isArray(s.eq) && s.eq.length !== BANDS.length) s.eq = s.eq.length === OLD.length ? carried(s.eq) : null
    return s
  } catch {
    return none
  }
}
let sound = load()
const listeners = new Set<() => void>()
export const getSound = () => sound
export const onSound = (l: () => void) => (listeners.add(l), () => void listeners.delete(l))
export function setSound(p: Partial<Sound>) {
  sound = { ...sound, ...p }
  localStorage.setItem(KEY, JSON.stringify(sound))
  tune()
  listeners.forEach((l) => l())
}

// How loud to play a song so that all sound alike, from the loudness its
// tags say (ReplayGain). It only turns songs down, as raising one could make
// it crackle. Most songs say about -7 dB; one that says nothing gets that.
export function evenness(gain: number | undefined): number {
  if (!sound.even) return 1
  return Math.min(1, 10 ** ((gain ?? -7) / 20))
}

// ---- the equaliser, and what the moving bars are drawn from ----

let ctx: AudioContext | null = null
let filters: BiquadFilterNode[] = []
let room: GainNode | null = null
let meter: AnalyserNode | null = null
const wired = new WeakSet<HTMLMediaElement>()
let drawing = 0

function tune() {
  if (!ctx || !room) return
  const eq = sound.eq
  filters.forEach((f, i) => f.gain.setTargetAtTime(eq?.[i] ?? 0, ctx!.currentTime, 0.05))
  // Room for what goes up, so that it doesn't crackle. Bands side by side
  // add to each other, so it goes by the sound of all of them together.
  room.gain.setTargetAtTime(1 / peak(ctx, eq), ctx.currentTime, 0.05)
}

const band = (c: AudioContext, i: number) => new BiquadFilterNode(c, { type: i === 0 ? 'lowshelf' : i === BANDS.length - 1 ? 'highshelf' : 'peaking', frequency: BANDS[i], Q: 1.2 })

// How many times louder the loudest note gets.
function peak(c: AudioContext, eq: number[] | null): number {
  if (!eq?.some((v) => v > 0)) return 1
  const hz = Float32Array.from({ length: 96 }, (_, i) => 20 * 1000 ** (i / 95))
  const all = new Float32Array(hz.length).fill(1)
  const one = new Float32Array(hz.length)
  eq.forEach((v, i) => {
    const f = band(c, i)
    f.gain.value = v
    f.getFrequencyResponse(hz, one, new Float32Array(hz.length))
    one.forEach((m, j) => (all[j] *= m || 1))
  })
  return Math.max(1, ...all)
}

// Passes the sound through the page, once something needs it to: from then
// on it always does, as there is no way back for a player.
export function wire(el: HTMLMediaElement) {
  if (FIXED || !(sound.eq || drawing || ctx) || !window.AudioContext) return
  if (!ctx) {
    ctx = new AudioContext()
    room = ctx.createGain()
    filters = BANDS.map((_, i) => band(ctx!, i))
    meter = new AnalyserNode(ctx, { fftSize: 2048, smoothingTimeConstant: 0.8 })
    let last: AudioNode = room
    for (const n of [...filters, meter]) last = last.connect(n)
    last.connect(ctx.destination)
    tune()
  }
  if (!wired.has(el)) {
    wired.add(el)
    ctx.createMediaElementSource(el).connect(room!)
  }
  if (ctx.state === 'suspended') ctx.resume().catch(() => {})
}

// The bars ask for the meter while they show.
export function watchMeter(el: HTMLMediaElement) {
  drawing++
  wire(el)
  return { meter, stop: () => void drawing-- }
}
