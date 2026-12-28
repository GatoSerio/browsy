import { useState } from 'react'
import { FIXED } from './sound'
import { tr } from './i18n'

// The sound drawn as it plays. Each kind draws in whatever room it gets.

export const VISUALS = { off: tr('None'), bars: tr('Bars'), mirror: tr('Mirror'), wave: tr('Wave'), ring: tr('Ring'), dust: tr('Particles') }
export type VisualKind = keyof typeof VISUALS

// The small player has its own choice, under another key.
export function useVisual(key = 'browsy.player.visual'): [VisualKind, (v: VisualKind) => void] {
  const [kind, setKind] = useState<VisualKind>(() => {
    const k = localStorage.getItem(key) as VisualKind | null
    return !FIXED && k && k in VISUALS ? k : 'off'
  })
  return [
    kind,
    (v) => {
      localStorage.setItem(key, v)
      setKind(v)
    },
  ]
}

export type Frame = {
  g: CanvasRenderingContext2D
  w: number
  h: number
  dpr: number
  notes: Uint8Array // how loud each frequency is
  wave: Uint8Array // the sound itself, 128 is silence
  hz: number // from one frequency to the next
  hole: number // how much of the ring is left free, for the picture: 0 to 1
}

// n values 0 to 1, each as wide in notes as the others, 40 Hz to 14 kHz.
export function levels({ notes, hz }: Pick<Frame, 'notes' | 'hz'>, n: number): number[] {
  return Array.from({ length: n }, (_, i) => {
    const a = Math.floor((40 * 350 ** (i / n)) / hz)
    const b = Math.max(a + 1, Math.floor((40 * 350 ** ((i + 1) / n)) / hz))
    let top = 0
    for (let j = a; j < b && j < notes.length; j++) top = Math.max(top, notes[j])
    return top / 255
  })
}

const many = (f: Frame, each: number, most: number) => Math.min(most, Math.max(16, Math.floor(f.w / f.dpr / each)))

function bars(f: Frame) {
  const { g, w, h, dpr } = f
  const n = many(f, 10, 128)
  levels(f, n).forEach((v, i) => {
    const y = Math.max(2 * dpr, v * h)
    g.fillRect((i * w) / n, h - y, w / n - 2 * dpr, y)
  })
}

function mirror(f: Frame) {
  const { g, w, h, dpr } = f
  const n = Math.ceil(many(f, 10, 128) / 2)
  const step = w / 2 / n
  // Low notes in the middle, the same to both sides, above and below.
  levels(f, n).forEach((v, i) => {
    const y = Math.max(2 * dpr, v * h)
    g.fillRect(w / 2 + i * step, (h - y) / 2, step - 2 * dpr, y)
    g.fillRect(w / 2 - (i + 1) * step, (h - y) / 2, step - 2 * dpr, y)
  })
}

function wave({ g, w, h, dpr, wave: d }: Frame) {
  // From where it goes up through the middle, so that it stands still.
  let from = 0
  while (from < d.length / 2 && !(d[from] < 128 && d[from + 1] >= 128)) from++
  if (from >= d.length / 2) from = 0
  const n = d.length / 2
  g.lineWidth = 2.5 * dpr
  g.lineJoin = 'round'
  g.beginPath()
  for (let i = 0; i < n; i++) g.lineTo((i / (n - 1)) * w, h / 2 + ((d[from + i] - 128) / 128) * (h / 2 - 2 * dpr))
  g.stroke()
}

function ring(f: Frame) {
  const { g, w, h, dpr } = f
  const most = Math.min(w, h) / 2
  const r = most * (f.hole || 0.55)
  const room = Math.max(4 * dpr, most - r)
  const half = levels(f, 48)
  const all = [...half, ...[...half].reverse()]
  g.lineWidth = Math.max(2 * dpr, ((2 * Math.PI * r) / all.length) * 0.55)
  g.lineCap = 'round'
  g.beginPath()
  all.forEach((v, i) => {
    const a = (i / all.length) * 2 * Math.PI + Math.PI / 2
    const to = r + g.lineWidth + v * Math.max(0, room - 2 * g.lineWidth)
    g.moveTo(w / 2 + Math.cos(a) * (r + g.lineWidth), h / 2 + Math.sin(a) * (r + g.lineWidth))
    g.lineTo(w / 2 + Math.cos(a) * to, h / 2 + Math.sin(a) * to)
  })
  g.stroke()
}

type Speck = { x: number; y: number; s: number; v: number; note: number }
function dust() {
  let specks: Speck[] = []
  let slow = 0
  return (f: Frame) => {
    const { g, w, h, dpr } = f
    const n = Math.min(220, Math.round((w * h) / dpr / dpr / 900) + 24)
    while (specks.length < n) specks.push({ x: Math.random(), y: Math.random(), s: 1 + Math.random() * 2.5, v: 0.2 + Math.random(), note: Math.floor(Math.random() ** 1.5 * 12) })
    specks = specks.slice(0, n)
    const l = levels(f, 12)
    const low = (l[0] + l[1] + l[2]) / 3
    slow += (low - slow) * 0.15
    for (const p of specks) {
      p.y -= (0.0004 + low * 0.004) * p.v
      if (p.y < -0.05) Object.assign(p, { y: 1.05, x: Math.random() })
      const loud = l[p.note]
      g.globalAlpha = 0.15 + loud * 0.8
      g.beginPath()
      g.arc((p.x + Math.sin(p.y * 6 + p.v * 9) * 0.01) * w, p.y * h, p.s * dpr * (0.8 + loud * 1.8 + slow), 0, 2 * Math.PI)
      g.fill()
    }
    g.globalAlpha = 1
  }
}

export const drawer = (kind: VisualKind): ((f: Frame) => void) => ({ off: () => {}, bars, mirror, wave, ring, dust: dust() })[kind]
