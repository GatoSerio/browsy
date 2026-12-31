import { useLayoutEffect, useRef, type RefObject } from 'react'
import { EASE } from './move'
import { still } from './motion'

// The same things in another order, or some of them gone: what stays slides
// from where it was, so the eye can follow it.

const TIME = 220
type Spot = readonly [left: number, top: number]
type Was = { list: string; at: Map<string, Spot>; width: number }

// A folder's files drawn anew, from rows into cards: where they were is kept
// here for the moment in between.
let handed: Was | null = null

// `keys` names what the list has, in order. A long list draws only what is in
// sight, so it says itself where the n-th thing is (`spot`) and marks each
// with data-slide={n}; for the others their children tell. `list` is which
// list it is: another folder's things don't slide into this one's places.
export function useSlidingList(box: RefObject<HTMLElement | null>, list: string, keys: string[], spot?: (i: number) => Spot, ready = true) {
  const was = useRef<(Was & { keys: string[]; text: string }) | null>(null)
  useLayoutEffect(() => {
    const el = box.current
    const old = was.current
    if (!el || !ready || (old?.keys === keys && old.list === list)) return
    const text = keys.join('\n')
    if (old?.text === text && old.list === list) return
    const drawn = spot ? [...el.querySelectorAll<HTMLElement>('[data-slide]')] : ([...el.children] as HTMLElement[])
    // A long list finds out how much is in sight first, and draws it then.
    if (keys.length && !drawn.length) return
    const from = old ?? (spot ? handed : null)
    const width = el.clientWidth
    const seen = new Map<string, number>()
    const at = new Map<string, Spot>()
    const ids = keys.map((k, i) => {
      // The same song may be in a list twice.
      const n = (seen.get(k) ?? 0) + 1
      seen.set(k, n)
      const id = n > 1 ? `${k}\n${n}` : k
      const child = el.children[i] as HTMLElement | undefined
      if (spot) at.set(id, spot(i))
      else if (child) {
        const inside = child.offsetParent === el
        at.set(id, [child.offsetLeft - (inside ? 0 : el.offsetLeft), child.offsetTop - (inside ? 0 : el.offsetTop)])
      }
      return id
    })
    was.current = { list, at, width, keys, text }
    // After the window changed size, the old places mean nothing.
    if (!from || from.list !== list || from.width !== width || still() || document.hidden) return
    const moves: (() => void)[] = []
    drawn.forEach((x, n) => {
      const id = ids[spot ? Number(x.dataset.slide) : n]
      const a = from.at.get(id)
      const b = at.get(id)
      if (!a || !b || (a[0] === b[0] && a[1] === b[1])) return
      const r = x.getBoundingClientRect()
      if (r.bottom < 0 || r.top > innerHeight) return
      const [dx, dy] = [a[0] - b[0], a[1] - b[1]]
      // From far away it would only rush past.
      const near = Math.abs(dy) < innerHeight
      moves.push(() => x.animate(near ? [{ translate: `${dx}px ${dy}px` }, { translate: '0 0' }] : [{ opacity: 0 }, {}], { duration: TIME, easing: EASE }))
    })
    moves.forEach((m) => m())
  })
  const passes = !!spot
  useLayoutEffect(
    () => () => {
      if (!passes || !was.current) return
      const mine = (handed = was.current)
      setTimeout(() => handed === mine && (handed = null), 250)
      was.current = null
    },
    [passes],
  )
}
