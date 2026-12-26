import { useEffect, useState, type CSSProperties } from 'react'

// The colours of a picture, for what stands behind and beside it. The two
// that go behind words are dark enough for them to be read, whatever the
// picture.

export type Palette = { back: [string, string]; bright: string }

type Rgb = [number, number, number]
const css = (c: Rgb) => `rgb(${c.map(Math.round).join(' ')})`

// How light it looks, 0 to 1, as contrast is measured.
function light([r, g, b]: Rgb): number {
  const f = (v: number) => ((v /= 255) <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)
  return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b)
}
// More of its colour, as a picture's average is duller than it looks.
function vivid(c: Rgb): Rgb {
  const mid = (c[0] + c[1] + c[2]) / 3
  return c.map((v) => Math.min(255, Math.max(0, mid + (v - mid) * 1.7))) as Rgb
}
// The same colour, no lighter than most.
function dimmed(c: Rgb, most: number): Rgb {
  while (light(c) > most) c = c.map((v) => v * 0.94) as Rgb
  return c
}
function lifted(c: Rgb, least: number): Rgb {
  while (light(c) < least) c = c.map((v) => Math.min(255, v + (255 - v) * 0.06 + 0.5)) as Rgb
  return c
}

const BACK = 0.04 // the small grey letters have 4.5 to 1 against it

export function paletteOf(px: Uint8ClampedArray): Palette {
  // By hue, in 12 parts; what has little colour in it counts little.
  const parts = Array.from({ length: 12 }, () => ({ w: 0, c: [0, 0, 0] as Rgb }))
  const all = { w: 0, c: [0, 0, 0] as Rgb }
  const add = (p: typeof all, w: number, c: Rgb) => {
    p.w += w
    for (let k = 0; k < 3; k++) p.c[k] += c[k] * w
  }
  for (let i = 0; i < px.length; i += 4) {
    const c: Rgb = [px[i], px[i + 1], px[i + 2]]
    const [r, g, b] = c
    const top = Math.max(r, g, b)
    const d = top - Math.min(r, g, b)
    add(all, 1, c)
    if (d < 24) continue
    const h = top === r ? ((g - b) / d + 6) % 6 : top === g ? (b - r) / d + 2 : (r - g) / d + 4
    add(parts[Math.floor(h * 2) % 12], (d / 255) * (d / top), c)
  }
  const mean = (p: typeof all) => p.c.map((v) => v / (p.w || 1)) as Rgb
  const found = parts.filter((p) => p.w > px.length / 4 / 100).sort((a, b) => b.w - a.w)
  const first = found[0] ? mean(found[0]) : mean(all)
  const second = found[1] && found[1].w > found[0].w / 8 ? mean(found[1]) : (first.map((v) => v * 0.6) as Rgb)
  return { back: [css(dimmed(vivid(first), BACK)), css(dimmed(vivid(second), BACK))], bright: css(lifted(vivid(first), 0.42)) }
}

const SIDE = 40
const known = new Map<string, Promise<Palette | null>>()
function read(src: string): Promise<Palette | null> {
  let p = known.get(src)
  if (!p) {
    p = (async () => {
      const img = new Image()
      img.src = src
      await img.decode()
      const cv = document.createElement('canvas')
      cv.width = cv.height = SIDE
      const g = cv.getContext('2d', { willReadFrequently: true })
      if (!g) return null
      g.drawImage(img, 0, 0, SIDE, SIDE)
      return paletteOf(g.getImageData(0, 0, SIDE, SIDE).data)
    })().catch(() => null)
    if (known.size > 100) known.clear()
    known.set(src, p)
  }
  return p
}

// useGlow gives a picture's colours as CSS variables (.glow, .glow-bar in
// index.css). The last ones stay until the next are known.
export function useGlow(src: string | undefined): CSSProperties {
  const [p, setP] = useState<Palette | null>(null)
  useEffect(() => {
    let gone = false
    if (!src) setP(null)
    else read(src).then((x) => !gone && setP(x))
    return () => {
      gone = true
    }
  }, [src])
  return p ? ({ '--glow-1': p.back[0], '--glow-2': p.back[1], '--glow-bright': p.bright } as CSSProperties) : {}
}
