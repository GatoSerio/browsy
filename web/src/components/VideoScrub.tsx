import { useEffect, useRef, useState } from 'react'
import { FRAME_COUNT, framesUrl } from '../api'

// Moving the mouse across a video's thumbnail shows frames from through
// the video, left to right: a strip of frames the server makes once. Only
// with a mouse; on touch screens nothing changes.

const failed = new Set<string>() // videos without frames (no ffmpeg, broken file)

export default function VideoScrub({ disk, path }: { disk: string; path: string }) {
  const box = useRef<HTMLDivElement>(null)
  const [hover, setHover] = useState(false)
  const [want, setWant] = useState(false) // hovered long enough to ask for the frames
  const [strip, setStrip] = useState<{ w: number; h: number } | null>(null)
  const [at, setAt] = useState(0) // 0…1 across the thumbnail
  const key = `${disk}\n${path}`
  const url = framesUrl(disk, path)

  useEffect(() => {
    if (!hover || want || failed.has(key)) return
    // Not for every video the mouse passes over on its way somewhere else.
    const t = setTimeout(() => setWant(true), 200)
    return () => clearTimeout(t)
  }, [hover, want, key])

  useEffect(() => {
    if (!want || strip) return
    const img = new Image()
    img.onload = () => setStrip({ w: img.naturalWidth / FRAME_COUNT, h: img.naturalHeight })
    img.onerror = () => failed.add(key)
    img.src = url
    return () => {
      img.onload = img.onerror = null
    }
  }, [want, strip, url, key])

  const move = (e: React.PointerEvent) => {
    if (e.pointerType !== 'mouse') return
    const r = e.currentTarget.getBoundingClientRect()
    setAt(Math.max(0, Math.min(0.999, (e.clientX - r.left) / r.width)))
    if (!hover) setHover(true)
  }

  const W = box.current?.clientWidth ?? 0
  const H = box.current?.clientHeight ?? 0
  let frame: React.ReactNode = null
  if (hover && strip && W && H) {
    const i = Math.floor(at * FRAME_COUNT)
    // Cover the square, as the thumbnail does.
    const k = Math.max(W / strip.w, H / strip.h)
    const fw = strip.w * k
    const fh = strip.h * k
    frame = (
      <>
        <img
          src={url}
          alt=""
          draggable={false}
          className="absolute max-w-none"
          style={{ width: fw * FRAME_COUNT, height: fh, left: (W - fw) / 2 - i * fw, top: (H - fh) / 2 }}
        />
        <span className="absolute inset-x-0 bottom-0 h-1 bg-black/50">
          <span className="block h-full bg-sky-400" style={{ width: `${((i + 1) / FRAME_COUNT) * 100}%` }} />
        </span>
      </>
    )
  }

  return (
    <div
      ref={box}
      className="absolute inset-0 overflow-hidden"
      onPointerEnter={move}
      onPointerMove={move}
      onPointerLeave={() => setHover(false)}
      data-scrub={strip ? 'ready' : undefined}
    >
      {frame}
    </div>
  )
}
