import { useEffect, useRef, useState } from 'react'
import { AudioLines, Check, SlidersHorizontal } from 'lucide-react'
import { meter } from '../lib/player'
import { FIXED } from '../lib/sound'
import { VISUALS, drawer, type VisualKind } from '../lib/visual'
import SoundDialog from './SoundDialog'
import { IconButton, Menu, MenuItem, cx } from './ui'
import { tr } from '../lib/i18n'

// What the sound looks like, and the buttons for that and for how it sounds.
export function SoundButtons({ visual, onVisual }: { visual: VisualKind; onVisual: (v: VisualKind) => void }) {
  const [sound, setSound] = useState(false)
  const [at, setAt] = useState<{ x: number; y: number } | null>(null)
  return (
    <>
      {!FIXED && (
        <IconButton
          label={tr('Moving picture of the sound')}
          aria-haspopup="menu"
          className={visual !== 'off' ? 'text-accent' : undefined}
          onClick={(e) => {
            const r = e.currentTarget.getBoundingClientRect()
            setAt({ x: r.right, y: r.top })
          }}
        >
          <AudioLines className="h-5 w-5" />
        </IconButton>
      )}
      <IconButton label={tr('Sound')} onClick={() => setSound(true)}>
        <SlidersHorizontal className="h-5 w-5" />
      </IconButton>
      {at && (
        <Menu label={tr('Moving picture of the sound')} at={at} onClose={() => setAt(null)} className="w-44">
          {(Object.keys(VISUALS) as VisualKind[]).map((k) => (
            <MenuItem key={k} icon={<Check className={cx('h-4 w-4', k !== visual && 'invisible')} />} onClick={() => (onVisual(k), setAt(null))}>
              {VISUALS[k]}
            </MenuItem>
          ))}
        </Menu>
      )}
      {sound && <SoundDialog onClose={() => setSound(false)} />}
    </>
  )
}

// hole: how much of a ring is left free, 0 to 1.
export function Visual({ kind, className, hole = 0 }: { kind: VisualKind; className?: string; hole?: number }) {
  const ref = useRef<HTMLCanvasElement>(null)
  const free = useRef(hole)
  free.current = hole
  useEffect(() => {
    if (kind === 'off') return
    const { meter: m, stop } = meter()
    const cv = ref.current
    const g = cv?.getContext('2d')
    if (!m || !cv || !g) return stop
    const notes = new Uint8Array(m.frequencyBinCount)
    const wave = new Uint8Array(m.fftSize)
    const draw = drawer(kind)
    // The window it is in, as the small player's goes on with the page hidden.
    const win = cv.ownerDocument.defaultView ?? window
    let id = 0
    const frame = () => {
      id = win.requestAnimationFrame(frame)
      const dpr = Math.min(2, win.devicePixelRatio)
      const w = Math.round(cv.clientWidth * dpr)
      const h = Math.round(cv.clientHeight * dpr)
      if (!w || !h) return
      if (cv.width !== w || cv.height !== h) Object.assign(cv, { width: w, height: h })
      else g.clearRect(0, 0, w, h)
      m.getByteFrequencyData(notes)
      if (kind === 'wave') m.getByteTimeDomainData(wave)
      g.fillStyle = g.strokeStyle = win.getComputedStyle(cv).color
      draw({ g, w, h, dpr, notes, wave, hz: m.context.sampleRate / 2 / notes.length, hole: free.current })
    }
    frame()
    return () => {
      win.cancelAnimationFrame(id)
      stop()
    }
  }, [kind])
  if (kind === 'off') return null
  return <canvas ref={ref} aria-hidden data-visual={kind} className={cx('text-[var(--glow-bright)]', className)} />
}
