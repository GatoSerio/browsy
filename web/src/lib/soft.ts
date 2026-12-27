import { useLayoutEffect, type RefObject } from 'react'

// What closes fades away: React takes it off the page at once, so a copy that
// nobody can press, and no screen reader reads, stays for a moment.

const TIME = 130

export const still = () => window.matchMedia('(prefers-reduced-motion: reduce)').matches

export function useSoftLeave(ref: RefObject<HTMLElement | null>, how: 'fade' | 'down' = 'fade') {
  useLayoutEffect(() => {
    const el = ref.current
    // The page is still whole when this runs.
    return () => void (el && leave(el, how))
  }, [ref, how])
}

function leave(el: HTMLElement, how: 'fade' | 'down') {
  const r = el.getBoundingClientRect()
  // Films and pages of others would start again in the copy.
  if (still() || document.hidden || !r.width || !r.height || el.querySelector('video, audio, iframe, object, embed')) return
  const copy = el.cloneNode(true) as HTMLElement
  const now = [el, ...el.querySelectorAll<HTMLElement>('*')]
  const then = [copy, ...copy.querySelectorAll<HTMLElement>('*')]
  now.forEach((a, i) => {
    const b = then[i]
    // A copied radio button would take the choice of the real ones.
    for (const x of ['id', 'name', 'for', 'role', 'aria-live', 'aria-label', 'autofocus']) b.removeAttribute(x)
    if (a instanceof HTMLSelectElement || a instanceof HTMLTextAreaElement || a instanceof HTMLInputElement) {
      if (!(a instanceof HTMLInputElement && a.type === 'file')) (b as typeof a).value = a.value
      if (a instanceof HTMLInputElement) (b as HTMLInputElement).checked = a.checked
    }
    if (a instanceof HTMLCanvasElement && a.width && a.height) (b as HTMLCanvasElement).getContext('2d')?.drawImage(a, 0, 0)
  })
  copy.inert = true
  copy.setAttribute('aria-hidden', 'true')
  copy.dataset.leaving = ''
  if (el.closest('.keep-dark')) copy.classList.add('keep-dark')
  Object.assign(copy.style, { position: 'fixed', inset: 'auto', left: `${r.left}px`, top: `${r.top}px`, width: `${r.width}px`, height: `${r.height}px`, maxWidth: 'none', maxHeight: 'none', margin: '0', translate: 'none', animation: 'none', pointerEvents: 'none', zIndex: getComputedStyle(el).zIndex })
  document.body.append(copy)
  now.forEach((a, i) => a.scrollTop && (then[i].scrollTop = a.scrollTop))
  const to = how === 'down' ? { opacity: 0, transform: 'translateY(2rem)' } : { opacity: 0 }
  copy.animate([{}, to], { duration: TIME, easing: 'ease-in', fill: 'forwards' })
  setTimeout(() => copy.remove(), TIME) // also if the animation never runs
}
