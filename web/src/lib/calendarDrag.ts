import { useCallback, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { openLayer } from './layers'

// Dragging an event to another day or hour. Places it can go are marked with
// data-cal-day (YYYY-MM-DD), and with data-cal-hours when their height is the
// 24 hours of that day. A mouse drags at once; a finger after a short press,
// so that swiping still scrolls.

export type Grab<T> = {
  item: T
  day: string // the day it was picked up on
  startDay: string // the day it starts
  startMin: number | null // minutes since midnight; null moves by whole days
}
export type Drag<T> = Grab<T> & {
  toDay: string // where it would start now
  toMin: number | null
  saving?: boolean
}

const STEP = 15 // minutes
const PRESS = 400 // ms a finger rests before it drags
const EDGE = 48 // px from the top or bottom where the hours scroll along

const utc = (ymd: string) => Date.parse(ymd + 'T00:00:00Z')
const shiftDay = (ymd: string, days: number) => new Date(utc(ymd) + days * 86_400_000).toISOString().slice(0, 10)

export function useEventDrag<T>(onDrop: (d: Drag<T>) => Promise<void>) {
  const [drag, setDrag] = useState<Drag<T> | null>(null)
  const dropped = useRef(onDrop)
  dropped.current = onDrop
  const stop = useRef<(() => void) | null>(null)
  const active = useRef(false)
  useEffect(() => () => stop.current?.(), [])

  // A finger that drags must not scroll the page too. Only a listener that is
  // there before the touch can say so.
  const area = useCallback((el: HTMLElement | null) => {
    if (!el) return
    const hold = (e: TouchEvent) => active.current && e.cancelable && e.preventDefault()
    el.addEventListener('touchmove', hold, { passive: false })
    return () => el.removeEventListener('touchmove', hold)
  }, [])

  const grab = useCallback((e: ReactPointerEvent, g: Grab<T>) => {
    if (e.button !== 0 || !e.isPrimary || stop.current) return
    const touch = e.pointerType !== 'mouse'
    const id = e.pointerId
    const x0 = e.clientX
    const y0 = e.clientY
    let x = x0
    let y = y0
    let grabMin = 0 // where on the clock it was picked up
    let frame = 0
    let layer: ReturnType<typeof openLayer> | null = null
    let at: Drag<T> = { ...g, toDay: g.startDay, toMin: g.startMin }
    let moved = false

    const placeAt = () => document.elementFromPoint(x, y)?.closest<HTMLElement>(g.startMin === null ? '[data-cal-day]' : '[data-cal-hours]') ?? null
    const minutesIn = (el: HTMLElement) => {
      const r = el.getBoundingClientRect()
      return ((y - r.top) / r.height) * 1440
    }
    const follow = () => {
      const el = placeAt()
      if (!el) return
      const toDay = shiftDay(g.startDay, Math.round((utc(el.dataset.calDay!) - utc(g.day)) / 86_400_000))
      let toMin = g.startMin
      if (g.startMin !== null) {
        const by = minutesIn(el) - grabMin
        // Under half a step it stays on its own minute (9:10 isn't pulled to 9:15).
        toMin = Math.abs(by) < STEP / 2 ? g.startMin : Math.max(0, Math.min(1440 - STEP, Math.round((g.startMin + by) / STEP) * STEP))
      }
      if (toDay === at.toDay && toMin === at.toMin) return
      at = { ...at, toDay, toMin }
      setDrag(at)
    }
    const tick = () => {
      const scroller = g.startMin === null ? null : placeAt()?.closest<HTMLElement>('[data-cal-scroll]')
      if (scroller) {
        const r = scroller.getBoundingClientRect()
        const by = y < r.top + EDGE ? y - r.top - EDGE : y > r.bottom - EDGE ? y - r.bottom + EDGE : 0
        if (by) scroller.scrollTop += Math.max(-EDGE, Math.min(EDGE, by)) / 5
      }
      follow()
      frame = requestAnimationFrame(tick)
    }
    const begin = () => {
      const el = placeAt()
      if (!el) return finish()
      if (g.startMin !== null) {
        const r = el.getBoundingClientRect()
        grabMin = ((y0 - r.top) / r.height) * 1440
      }
      active.current = true
      layer = openLayer() // Escape is for the drag
      if (touch) navigator.vibrate?.(10)
      setDrag(at)
      frame = requestAnimationFrame(tick)
    }
    const move = (ev: PointerEvent) => {
      if (ev.pointerId !== id) return
      x = ev.clientX
      y = ev.clientY
      const far = Math.hypot(x - x0, y - y0)
      if (far > 5) moved = true
      if (active.current) return
      if (!touch && far > 5) begin()
      else if (touch && far > 10) finish() // a swipe
    }
    const finish = () => {
      clearTimeout(press)
      cancelAnimationFrame(frame)
      layer?.close()
      active.current = false
      stop.current = null
      setDrag(null)
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      window.removeEventListener('pointercancel', cancel)
      window.removeEventListener('keydown', key, true)
      window.removeEventListener('contextmenu', menu, true)
    }
    const cancel = (ev: PointerEvent) => ev.pointerId === id && finish()
    const up = (ev: PointerEvent) => {
      if (ev.pointerId !== id) return
      const was = active.current
      if (was) follow()
      finish()
      if (!was) return
      if (moved) swallowClick()
      if (at.toDay === at.startDay && at.toMin === at.startMin) return
      // Shown at its new place until it is saved there.
      setDrag({ ...at, saving: true })
      void dropped.current(at).finally(() => setDrag((d) => (d?.saving ? null : d)))
    }
    const key = (ev: KeyboardEvent) => {
      if (ev.key !== 'Escape' || !active.current) return
      ev.preventDefault()
      ev.stopPropagation()
      swallowClick(true)
      finish()
    }
    const menu = (ev: Event) => touch && ev.preventDefault() // Android's, on a long press
    const press = touch ? setTimeout(begin, PRESS) : undefined
    stop.current = finish
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
    window.addEventListener('pointercancel', cancel)
    window.addEventListener('keydown', key, true)
    window.addEventListener('contextmenu', menu, true)
  }, [])

  return { drag, grab, area }
}

// Letting go of a drag also clicks what is under it.
function swallowClick(held = false) {
  const eat = (e: Event) => {
    e.stopPropagation()
    e.preventDefault()
  }
  window.addEventListener('click', eat, { capture: true, once: true })
  const off = () => setTimeout(() => window.removeEventListener('click', eat, true), 0)
  if (held) window.addEventListener('pointerup', off, { once: true })
  else off() // let go already: the click comes right after
}
