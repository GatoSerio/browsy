import { useCallback, useEffect, useRef, useState, type ReactNode, type RefObject } from 'react'
import { X } from 'lucide-react'
import { openLayer } from '../lib/layers'
import { tr } from '../lib/i18n'
import { IconButton, cx } from './ui'

// Making a picture or a page larger with two fingers, and only that: the app
// itself keeps its size on phones and tablets (touch-action in index.css).

const MAX = 8
const between = (v: number, low: number, high: number) => Math.min(high, Math.max(low, v))

type Point = { x: number; y: number }
const middle = (p: Point[]) => ({ x: p.reduce((s, q) => s + q.x, 0) / p.length, y: p.reduce((s, q) => s + q.y, 0) / p.length })
const spread = (p: Point[]) => (p.length > 1 ? Math.hypot(p[0].x - p[1].x, p[0].y - p[1].y) : 0)

// Two quick taps on the same place. Browsers on phones don't all tell.
function useTwoTaps(then: (x: number, y: number) => void) {
  const last = useRef({ x: 0, y: 0, t: 0 })
  return (x: number, y: number) => {
    const l = last.current
    const t = performance.now()
    const second = t - l.t < 300 && Math.hypot(x - l.x, y - l.y) < 30
    last.current = { x, y, t: second ? 0 : t }
    if (second) then(x, y)
  }
}

// ---- A picture that fills its box ----

// Two fingers, a pinch on a trackpad or two taps make it larger; then one
// finger or the mouse moves it. While it is larger, or being made so, what
// lies around it hears nothing of swipes and clicks. `tapping`: a single tap
// does something already (turns the page), so two only make it small again. `onTap` is
// for a tap while it is larger.
export function Zoom({ children, tapping, onTap, start = 1 }: { children: ReactNode; tapping?: boolean; onTap?: () => void; start?: number }) {
  const box = useRef<HTMLDivElement>(null)
  const inner = useRef<HTMLDivElement>(null)
  const at = useRef({ s: 1, x: 0, y: 0 })
  const fingers = useRef(new Map<number, Point>())
  const held = useRef(false) // this touch is ours
  const eat = useRef(false) // so is the click that comes of it
  const from = useRef<Point>({ x: 0, y: 0 })
  const still = useRef(true) // the last touch was a tap, not a move
  const [large, setLarge] = useState(false)

  const show = useCallback((s: number, x: number, y: number) => {
    // A last move can come after a swipe has brought the next picture.
    if (!box.current || !inner.current) return
    const o = box.current.getBoundingClientRect()
    const now = at.current
    // Where the pictures lie in the box when nothing is enlarged.
    const pics = Array.from(inner.current.querySelectorAll('img'), (i) => i.getBoundingClientRect()).filter((r) => r.width)
    const span = (low: number[], high: number[], moved: number, room: number, to: number) => {
      const a = pics.length ? (Math.min(...low) - moved) / now.s : 0
      const b = pics.length ? (Math.max(...high) - moved) / now.s : room
      return (b - a) * s <= room ? (room - (a + b) * s) / 2 : between(to, room - b * s, -a * s)
    }
    s = between(s, 1, MAX)
    x = s === 1 ? 0 : span(pics.map((r) => r.left - o.left), pics.map((r) => r.right - o.left), now.x, o.width, x)
    y = s === 1 ? 0 : span(pics.map((r) => r.top - o.top), pics.map((r) => r.bottom - o.top), now.y, o.height, y)
    at.current = { s, x, y }
    inner.current.style.transform = s === 1 ? '' : `translate(${x}px, ${y}px) scale(${s})`
    setLarge(s > 1)
  }, [])
  // By k, around a place on the screen that may have moved on from `was`.
  const by = useCallback(
    (k: number, to: Point, was = to) => {
      const o = box.current?.getBoundingClientRect()
      if (!o) return
      const { s, x, y } = at.current
      const f = between(s * k, 1, MAX) / s
      show(s * f, to.x - o.left - (was.x - o.left - x) * f, to.y - o.top - (was.y - o.top - y) * f)
    },
    [show],
  )
  const tapped = useTwoTaps((x, y) => {
    if (at.current.s > 1) show(1, 0, 0)
    else if (!tapping) by(2.5, { x, y })
  })

  useEffect(() => {
    const el = box.current!
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey) return
      e.preventDefault()
      by(Math.exp(-between(e.deltaY, -50, 50) / 100), { x: e.clientX, y: e.clientY })
    }
    // The box changes when the phone is turned or the buttons go away.
    const ro = new ResizeObserver(() => show(at.current.s, at.current.x, at.current.y))
    el.addEventListener('wheel', onWheel, { passive: false })
    ro.observe(el)
    return () => {
      el.removeEventListener('wheel', onWheel)
      ro.disconnect()
    }
  }, [by, show])
  useEffect(() => {
    const o = box.current!.getBoundingClientRect()
    if (start > 1) by(start, { x: o.left + o.width / 2, y: o.top + o.height / 2 })
  }, [by, start])

  const lift = (e: React.PointerEvent) => {
    const last = fingers.current.get(e.pointerId)
    fingers.current.delete(e.pointerId)
    if (!last || fingers.current.size) return
    still.current = e.type === 'pointerup' && Math.hypot(e.clientX - from.current.x, e.clientY - from.current.y) < 10
    if (still.current) tapped(e.clientX, e.clientY)
  }
  return (
    <div
      ref={box}
      data-zoom
      className={cx('h-full w-full touch-none overflow-hidden', large && 'cursor-grab active:cursor-grabbing')}
      onPointerDown={(e) => {
        if (e.pointerType === 'mouse' && e.button !== 0) return
        fingers.current.set(e.pointerId, { x: e.clientX, y: e.clientY })
        if (fingers.current.size === 1) {
          from.current = { x: e.clientX, y: e.clientY }
          eat.current = at.current.s > 1
        } else {
          from.current = { x: -1e4, y: 0 } // not a tap
          eat.current = true
        }
        if (at.current.s > 1) e.currentTarget.setPointerCapture(e.pointerId)
      }}
      onPointerMove={(e) => {
        const f = fingers.current
        if (!f.has(e.pointerId)) return
        const was = [...f.values()]
        f.set(e.pointerId, { x: e.clientX, y: e.clientY })
        if (f.size === 1 && at.current.s === 1) return
        const now = [...f.values()]
        by(f.size > 1 ? spread(now) / Math.max(spread(was), 1) : 1, middle(now), middle(was))
      }}
      onPointerUp={lift}
      onPointerCancel={lift}
      onTouchStart={(e) => {
        held.current = e.touches.length > 1 || at.current.s > 1
        if (held.current) e.stopPropagation()
      }}
      onTouchEnd={(e) => held.current && e.stopPropagation()}
      onClickCapture={(e) => {
        if (eat.current) {
          e.stopPropagation()
          if (still.current) onTap?.()
        }
        eat.current = false
      }}
      onDragStart={(e) => e.preventDefault()}
    >
      <div ref={inner} className="flex h-full w-full origin-top-left items-center justify-center">
        {children}
      </div>
    </div>
  )
}

// ---- Pages that scroll ----

// The pages (each marked data-page) take their width times --zoom, so they
// stay sharp and scroll as ever. What is under the fingers stays there.
// Returns how large they are once the fingers are gone, and whether a touch or
// a click belongs to this rather than to the page.
export function useScrollZoom(scroller: RefObject<HTMLElement | null>, on = true) {
  const [zoom, setZoom] = useState(1)
  const at = useRef(1)
  const pinched = useRef(false)

  const by = useCallback(
    (k: number, to: Point, hold?: { page: Element; fx: number; fy: number } | null) => {
      const sc = scroller.current
      hold ??= sc && grip(sc, to)
      if (!sc || !hold) return
      at.current = between(at.current * k, 1, MAX / 2)
      sc.style.setProperty('--zoom', String(at.current))
      const r = hold.page.getBoundingClientRect()
      sc.scrollLeft += r.left + hold.fx * r.width - to.x
      sc.scrollTop += r.top + hold.fy * r.height - to.y
    },
    [scroller],
  )
  const reset = useCallback(() => {
    at.current = 1
    scroller.current?.style.removeProperty('--zoom')
    setZoom(1)
  }, [scroller])

  useEffect(() => {
    const sc = scroller.current
    if (!sc || !on) return
    let hold: ReturnType<typeof grip> = null
    let was = 0
    let t = 0
    const points = (e: TouchEvent) => Array.from(e.touches, (f) => ({ x: f.clientX, y: f.clientY }))
    const onStart = (e: TouchEvent) => {
      if (e.touches.length === 1) pinched.current = false
      if (e.touches.length !== 2) return
      if (e.cancelable) e.preventDefault()
      pinched.current = true
      was = spread(points(e))
      hold = grip(sc, middle(points(e)))
    }
    const onMove = (e: TouchEvent) => {
      if (!hold || e.touches.length < 2) return
      if (e.cancelable) e.preventDefault()
      const p = points(e)
      by(spread(p) / Math.max(was, 1), middle(p), hold)
      was = spread(p)
    }
    const onEnd = (e: TouchEvent) => {
      if (!hold || e.touches.length > 1) return
      hold = null
      setZoom(at.current)
    }
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey) return
      e.preventDefault()
      by(Math.exp(-between(e.deltaY, -50, 50) / 100), { x: e.clientX, y: e.clientY })
      clearTimeout(t)
      t = window.setTimeout(() => setZoom(at.current), 200)
    }
    const o = { passive: false }
    sc.addEventListener('touchstart', onStart, o)
    sc.addEventListener('touchmove', onMove, o)
    sc.addEventListener('touchend', onEnd)
    sc.addEventListener('touchcancel', onEnd)
    sc.addEventListener('wheel', onWheel, o)
    return () => {
      clearTimeout(t)
      sc.removeEventListener('touchstart', onStart)
      sc.removeEventListener('touchmove', onMove)
      sc.removeEventListener('touchend', onEnd)
      sc.removeEventListener('touchcancel', onEnd)
      sc.removeEventListener('wheel', onWheel)
    }
  }, [scroller, on, by])

  const ours = useCallback(() => pinched.current || at.current > 1, [])
  return { zoom, reset, ours }
}

// The page at a place on the screen, and where on it.
function grip(sc: HTMLElement, p: Point) {
  const pages = Array.from(sc.querySelectorAll('[data-page]'))
  const page = pages.find((q) => q.getBoundingClientRect().bottom >= p.y) ?? pages.at(-1)
  if (!page) return null
  const r = page.getBoundingClientRect()
  return { page, fx: between((p.x - r.left) / r.width, 0, 1), fy: between((p.y - r.top) / r.height, 0, 1) }
}

// ---- A picture among other things ----

// A picture in a book, a note or a comparison opens on its own when two
// fingers spread over it. Give it what holds the pictures, and show what it
// returns.
export function usePinchedPicture(holder: RefObject<HTMLElement | null>, on = true) {
  const [src, setSrc] = useState('')
  useEffect(() => {
    const el = holder.current
    if (!el || !on) return
    let img: HTMLImageElement | null = null
    let was = 0
    const points = (e: TouchEvent) => Array.from(e.touches, (f) => ({ x: f.clientX, y: f.clientY }))
    const onStart = (e: TouchEvent) => {
      img = null
      if (e.touches.length !== 2) return
      const over = Array.from(e.touches, (f) => (f.target instanceof Element ? f.target.closest('img') : null)).find(Boolean)
      if (!over || over.clientWidth < 80 || over.closest('[data-zoom]')) return
      img = over
      was = spread(points(e))
      if (e.cancelable) e.preventDefault()
    }
    const onMove = (e: TouchEvent) => {
      if (!img || e.touches.length < 2) return
      if (e.cancelable) e.preventDefault()
      if (spread(points(e)) < was * 1.15) return
      setSrc(img.currentSrc || img.src)
      img = null
    }
    const o = { passive: false }
    el.addEventListener('touchstart', onStart, o)
    el.addEventListener('touchmove', onMove, o)
    return () => {
      el.removeEventListener('touchstart', onStart)
      el.removeEventListener('touchmove', onMove)
    }
  }, [holder, on])
  return src ? <Picture src={src} onClose={() => setSrc('')} /> : null
}

function Picture({ src, onClose }: { src: string; onClose: () => void }) {
  const box = useRef<HTMLDivElement>(null)
  const close = useRef(onClose)
  close.current = onClose
  useEffect(() => {
    const layer = openLayer()
    const back = document.activeElement
    box.current?.focus()
    const onKey = (e: KeyboardEvent) => {
      if (!layer.isTop()) return
      e.stopPropagation() // the book behind doesn't turn its page
      if (e.key === 'Escape') close.current()
    }
    window.addEventListener('keydown', onKey, true)
    return () => {
      window.removeEventListener('keydown', onKey, true)
      layer.close()
      if (back instanceof HTMLElement) back.focus({ preventScroll: true })
    }
  }, [])
  const stop = (e: React.SyntheticEvent) => e.stopPropagation()
  return (
    <div ref={box} role="dialog" aria-label={tr('Picture')} tabIndex={-1} className="enter-fade keep-dark fixed inset-0 z-[70] bg-black outline-none" onTouchStart={stop} onTouchEnd={stop} onClick={stop}>
      <Zoom start={2}>
        <img src={src} alt="" className="h-full w-full object-contain" />
      </Zoom>
      <IconButton label={tr('Close')} onClick={onClose} className="absolute top-[max(0.5rem,env(safe-area-inset-top))] left-2 bg-black/60">
        <X className="h-5 w-5" />
      </IconButton>
    </div>
  )
}
