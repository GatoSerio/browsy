import { useLayoutEffect, type RefObject } from 'react'
import { still } from './motion'

// What you go into grows from where it was, and goes back there when you
// leave: a book's cover becomes the one of its page, the small cover in the
// bar the large one. Pictures that are the same thing carry the same
// data-fly="book:12". On a press this notes where they are; if one of them
// comes up elsewhere right after, a copy travels there and the page, already
// whole and ready to be used, shows its own when the copy lands.

export const EASE = 'cubic-bezier(.2,.8,.2,1)'
const GROW = 280
const SLIDE = 220
const SOON = 350 // what takes longer to come doesn't travel any more

type Seen = { el: HTMLElement; key: string; rect: DOMRect }
let seen: Seen[] = []
let stop = 0

const pictures = (root: ParentNode) => [...root.querySelectorAll<HTMLElement>('[data-fly]')].filter((el) => !el.closest('[data-leaving]'))
const inSight = (r: DOMRect) => r.width > 0 && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth

// Where it will be once what it is in has come in.
function landing(el: HTMLElement) {
  const moving: [Animation, CSSNumberish | null][] = []
  for (let p: HTMLElement | null = el; p; p = p.parentElement)
    for (const a of p.getAnimations()) {
      const end = a.effect?.getComputedTiming().endTime
      if (typeof end !== 'number' || !Number.isFinite(end)) continue
      moving.push([a, a.currentTime])
      a.currentTime = end - 0.01
    }
  const r = el.getBoundingClientRect()
  for (const [a, t] of moving) a.currentTime = t
  return r
}

function travel({ el, rect }: Seen, to: HTMLElement) {
  const end = landing(to)
  if (!inSight(rect) || !inSight(end) || Math.abs(end.width - rect.width) + Math.abs(end.left - rect.left) + Math.abs(end.top - rect.top) < 8) return
  const copy = el.cloneNode(true) as HTMLElement
  for (const x of [copy, ...copy.querySelectorAll('*')]) for (const a of ['id', 'role', 'aria-label', 'data-fly']) x.removeAttribute(a)
  copy.inert = true
  copy.setAttribute('aria-hidden', 'true')
  copy.dataset.leaving = ''
  Object.assign(copy.style, { position: 'fixed', inset: 'auto', left: `${rect.left}px`, top: `${rect.top}px`, width: `${rect.width}px`, height: `${rect.height}px`, maxWidth: 'none', margin: '0', zIndex: '70', pointerEvents: 'none', transformOrigin: '0 0' })
  document.body.append(copy)
  copy.animate([{ transform: 'none' }, { transform: `translate(${end.left - rect.left}px, ${end.top - rect.top}px) scale(${end.width / rect.width}, ${end.height / rect.height})` }], { duration: GROW, easing: EASE, fill: 'forwards' })
  to.animate([{ opacity: 0 }, { opacity: 0 }], { duration: GROW })
  setTimeout(() => copy.remove(), GROW) // also if the animation never runs
}

const watch = new MutationObserver((changes) => {
  if (performance.now() > stop) return done()
  const added = new Set<HTMLElement>()
  const gone = new Set<HTMLElement>()
  for (const c of changes) {
    for (const [nodes, set] of [[c.addedNodes, added], [c.removedNodes, gone]] as const)
      for (const n of nodes)
        if (n instanceof HTMLElement) {
          if (n.matches('[data-fly]')) set.add(n)
          n.querySelectorAll<HTMLElement>('[data-fly]').forEach((x) => set.add(x))
        }
  }
  // Into it: a new picture of what was pressed.
  for (const el of added) {
    if (!el.isConnected || el.closest('[data-leaving]')) continue
    const from = seen.find((s) => s.key === el.dataset.fly && s.el !== el)
    if (!from) continue
    seen = seen.filter((s) => s.key !== from.key)
    travel(from, el)
  }
  // Back from it: the window that lay over the page has closed.
  for (const el of gone) {
    const from = !el.isConnected && seen.find((s) => s.el === el)
    if (!from) continue
    const to = pictures(document).find((x) => x.dataset.fly === from.key && inSight(x.getBoundingClientRect()))
    if (!to) continue
    seen = seen.filter((s) => s.key !== from.key)
    travel(from, to)
  }
})
function done() {
  watch.disconnect()
  seen = []
}

function note(e: Event) {
  done()
  if (still() || document.hidden) return
  seen = pictures(document).map((el) => ({ el, key: el.dataset.fly!, rect: el.getBoundingClientRect() })).filter((s) => inSight(s.rect))
  if (!seen.length) return
  // The one pressed, where a page has it twice; else the largest: the one of
  // the window that closes.
  const on = e.target instanceof Element ? e.target.closest('a, button, li, section') : null
  const first = (s: Seen) => (on?.contains(s.el) ? 1e9 : 0) + s.rect.width
  seen.sort((a, b) => first(b) - first(a))
  stop = performance.now() + SOON
  watch.observe(document.body, { childList: true, subtree: true })
}

export function startMoving() {
  document.addEventListener('click', note, true)
  addEventListener('popstate', note, true)
  // Escape closes windows too.
  addEventListener('keydown', (e) => e.key === 'Escape' && note(e), true)
}

// ---- The mark on what is chosen slides to the next choice ----

const marks = new WeakMap<Element, { left: number; width: number }>()

export function useSlide(mark: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const el = mark.current!
    const button = el.closest<HTMLElement>('a, button')!
    const bar = button.parentElement!
    const was = marks.get(bar)
    const now = { left: button.offsetLeft, width: button.offsetWidth }
    marks.set(bar, now)
    if (!was?.width || !now.width || still() || (was.left === now.left && was.width === now.width)) return
    el.animate([{ transformOrigin: '0 0', transform: `translateX(${was.left - now.left}px) scaleX(${was.width / now.width})` }, { transformOrigin: '0 0', transform: 'none' }], { duration: SLIDE, easing: EASE })
  }, [mark])
}
