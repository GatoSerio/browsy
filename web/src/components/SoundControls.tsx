import { useEffect, useRef, useState } from 'react'
import { AudioLines, SlidersHorizontal } from 'lucide-react'
import { meter } from '../lib/player'
import { FIXED } from '../lib/sound'
import SoundDialog from './SoundDialog'
import { IconButton } from './ui'

export function SoundButtons({ bars, onBars }: { bars: boolean; onBars: (on: boolean) => void }) {
  const [sound, setSound] = useState(false)
  if (FIXED) return null
  return (
    <>
      <IconButton label="Moving bars" aria-pressed={bars} className={bars ? 'text-sky-400' : undefined} onClick={() => onBars(!bars)}>
        <AudioLines className="h-5 w-5" />
      </IconButton>
      <IconButton label="Sound" onClick={() => setSound(true)}>
        <SlidersHorizontal className="h-5 w-5" />
      </IconButton>
      {sound && <SoundDialog onClose={() => setSound(false)} />}
    </>
  )
}

// The sound as bars that move with it, low notes at the left.
export function Bars() {
  const ref = useRef<HTMLCanvasElement>(null)
  useEffect(() => {
    const { meter: m, stop } = meter()
    const cv = ref.current
    const g = cv?.getContext('2d')
    if (!m || !cv || !g) return stop
    const data = new Uint8Array(m.frequencyBinCount)
    const colour = getComputedStyle(cv).color
    let id = 0
    const draw = () => {
      id = requestAnimationFrame(draw)
      const w = (cv.width = cv.clientWidth * devicePixelRatio)
      const h = (cv.height = cv.clientHeight * devicePixelRatio)
      m.getByteFrequencyData(data)
      const n = Math.max(16, Math.floor(cv.clientWidth / 10))
      const hz = m.context.sampleRate / 2 / data.length
      g.fillStyle = colour
      for (let i = 0; i < n; i++) {
        // Each bar as wide in notes as the others, 40 Hz to 14 kHz.
        const a = Math.floor((40 * 350 ** (i / n)) / hz)
        const b = Math.max(a + 1, Math.floor((40 * 350 ** ((i + 1) / n)) / hz))
        let top = 0
        for (let j = a; j < b && j < data.length; j++) top = Math.max(top, data[j])
        const y = Math.max(2, (top / 255) * h)
        g.fillRect((i * w) / n, h - y, w / n - 2 * devicePixelRatio, y)
      }
    }
    draw()
    return () => {
      cancelAnimationFrame(id)
      stop()
    }
  }, [])
  return <canvas ref={ref} aria-hidden className="h-20 w-full max-w-xl text-sky-500" />
}
