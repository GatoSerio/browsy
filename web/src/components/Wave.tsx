import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useBar } from '../lib/bar'
import type { Track } from '../lib/player'

// The wave of a song along the player's bar: how loud each part of it is.

const BAR = 3 // pixels for each, with the space after it

// undefined where there is none, and the plain bar stays.
export function useWave(t: Track | undefined) {
  const on = useBar().wave
  const q = useQuery({ queryKey: ['player', 'wave', t?.key], queryFn: () => t!.wave!(), enabled: on && !!t?.wave, staleTime: Infinity, retry: false, networkMode: 'always' })
  return on && q.data?.length ? q.data : undefined
}

// Drawn three times: all of it, what is loaded and what was heard, each cut
// where the bar's --here and --at say (index.css).
export default function Wave({ wave, height }: { wave: number[]; height: number }) {
  const box = useRef<SVGSVGElement>(null)
  const [width, setWidth] = useState(0)
  useLayoutEffect(() => {
    const el = box.current!
    const see = () => setWidth(el.clientWidth)
    see()
    const ro = new ResizeObserver(see)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const d = useMemo(() => draw(wave, width, height), [wave, width, height])
  return (
    <svg ref={box} aria-hidden className="wave" style={{ height }}>
      <path d={d} />
      <path d={d} />
      <path d={d} />
    </svg>
  )
}

function draw(wave: number[], width: number, height: number) {
  const n = Math.min(Math.floor((width + 1) / BAR), wave.length)
  const step = (width + 1) / n
  let d = ''
  for (let i = 0; i < n; i++) {
    const from = Math.floor((i * wave.length) / n)
    const part = wave.slice(from, Math.max(from + 1, Math.floor(((i + 1) * wave.length) / n)))
    const h = Math.max(2, (part.reduce((a, b) => a + b, 0) / part.length / 255) * height)
    d += `M${(i * step).toFixed(1)} ${((height - h) / 2).toFixed(1)}h${(step - 1).toFixed(1)}v${h.toFixed(1)}h${(1 - step).toFixed(1)}z`
  }
  return d
}
