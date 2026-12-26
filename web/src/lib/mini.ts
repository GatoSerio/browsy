import { useSyncExternalStore } from 'react'

// The small player: a window of its own that stays over the others, where
// the browser has those (Chrome and Edge, over HTTPS), or else a plain small
// one. What it shows is drawn from here (MiniPlayer), so it goes with Browsy.

type Pip = { requestWindow: (o: { width: number; height: number }) => Promise<Window> }
const pip = () => (window as unknown as { documentPictureInPicture?: Pip }).documentPictureInPicture

// A mouse and windows: phones have their own player on the lock screen.
export const canMini = window.matchMedia('(hover: hover) and (pointer: fine)').matches

let win: Window | null = null
const listeners = new Set<() => void>()
const put = (w: Window | null) => {
  win = w
  listeners.forEach((l) => l())
}
export const useMini = () =>
  useSyncExternalStore(
    (l) => (listeners.add(l), () => void listeners.delete(l)),
    () => win,
  )

export function closeMini() {
  const w = win
  put(null)
  w?.close()
}

const SIZE = { width: 400, height: 170 }
let opening = false
// Gives false when the browser didn't allow it.
export async function openMini(): Promise<boolean> {
  if (win) return win.focus(), true
  if (opening) return true
  opening = true
  try {
    let w: Window | null = null
    try {
      w = (await pip()?.requestWindow(SIZE)) ?? null
    } catch {
      // The plain one, then.
    }
    if (!w) {
      w = window.open('', 'browsy-mini', `popup,width=${SIZE.width},height=${SIZE.height}`)
      if (!w) return false
      // Firefox loads the empty page a moment later, over what was put in it.
      await new Promise((r) => setTimeout(r, 150))
      if (w.closed) return false
    }
    const doc = w.document
    doc.head.replaceChildren()
    doc.body.replaceChildren()
    document.querySelectorAll<HTMLElement>('link[rel=stylesheet], style').forEach((x) => {
      const y = doc.importNode(x, true)
      if (x instanceof HTMLLinkElement) (y as HTMLLinkElement).href = x.href
      doc.head.append(y)
    })
    doc.documentElement.className = document.documentElement.className
    doc.documentElement.lang = document.documentElement.lang
    doc.body.className = document.body.className
    const mine = w
    const id = setInterval(() => {
      if (win === mine && !mine.closed) return
      clearInterval(id)
      if (win === mine) put(null)
    }, 500)
    put(w)
    return true
  } finally {
    opening = false
  }
}
addEventListener('pagehide', closeMini)
