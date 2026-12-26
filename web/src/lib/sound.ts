// How the player sounds: even volume, songs that blend into each other, and
// an equaliser. All of it in this browser only.

// iPhones and iPads leave the volume to their own buttons, and go silent when
// they lock if the sound passes through the page. So there, none of this.
export const FIXED = /iP(hone|ad|od)/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)

export const BANDS = [60, 170, 350, 1000, 3500, 10000]
export const PRESETS: Record<string, number[]> = {
  Flat: [0, 0, 0, 0, 0, 0],
  Bass: [6, 4, 1, 0, 0, 0],
  Treble: [0, 0, 0, 1, 4, 6],
  Voice: [-4, -2, 1, 4, 3, -1],
  Loudness: [5, 3, 0, -1, 2, 5],
}

export type Sound = { even: boolean; blend: number; eq: number[] | null } // blend: seconds; eq: dB of each band
const KEY = 'browsy.player.sound'
const load = (): Sound => {
  const none: Sound = { even: false, blend: 0, eq: null }
  if (FIXED) return none
  try {
    const s = { ...none, ...JSON.parse(localStorage.getItem(KEY) || '{}') }
    return Array.isArray(s.eq) && s.eq.length !== BANDS.length ? { ...s, eq: null } : s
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
  // Room for the bands that go up, so that they don't crackle.
  room.gain.setTargetAtTime(10 ** (-Math.max(0, ...(eq ?? [0])) / 20), ctx.currentTime, 0.05)
}

// Passes the sound through the page, once something needs it to: from then
// on it always does, as there is no way back for a player.
export function wire(el: HTMLMediaElement) {
  if (FIXED || !(sound.eq || drawing || ctx) || !window.AudioContext) return
  if (!ctx) {
    ctx = new AudioContext()
    room = ctx.createGain()
    filters = BANDS.map((hz, i) => new BiquadFilterNode(ctx!, { type: i === 0 ? 'lowshelf' : i === BANDS.length - 1 ? 'highshelf' : 'peaking', frequency: hz, Q: 1 }))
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
