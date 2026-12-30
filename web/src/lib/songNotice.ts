import { useEffect, useRef, useSyncExternalStore } from 'react'
import { isBook, nowPlaying, playerState, type Track } from './player'
import { useMini } from './mini'
import { mayNotify } from './timers'

// A notification with each new song, in this browser, for those who want it.

const KEY = 'browsy.player.notice'
const listeners = new Set<() => void>()
const wanted = () => typeof Notification !== 'undefined' && Notification.permission === 'granted' && localStorage.getItem(KEY) === '1'
export const useSongNotice = () =>
  useSyncExternalStore((l) => {
    listeners.add(l)
    return () => void listeners.delete(l)
  }, wanted)

// Answers with what went wrong, or nothing.
export async function setSongNotice(on: boolean): Promise<string | undefined> {
  const wrong = on ? await mayNotify() : undefined
  if (wrong) return wrong
  localStorage.setItem(KEY, on ? '1' : '0')
  listeners.forEach((l) => l())
}

// The picture itself instead of its address, in browsers like Chrome: some
// programs that wrap a web app show the notification themselves, and can't get
// a picture that needs a login.
async function picture(t: Track): Promise<string | undefined> {
  if (!t.cover) return undefined
  const src = new URL(t.cover, location.href).href
  if (!('userAgentData' in navigator)) return src
  try {
    const res = await fetch(src, { signal: AbortSignal.timeout(3000) })
    if (!res.ok) return src
    const blob = await res.blob()
    return await new Promise((done) => {
      const r = new FileReader()
      r.onload = () => done(r.result as string)
      r.onerror = () => done(src)
      r.readAsDataURL(blob)
    })
  } catch {
    return src
  }
}

let shown: Notification | null = null
async function show(t: Track) {
  const icon = await picture(t)
  if (nowPlaying()?.key !== t.key) return // another one by now
  shown?.close() // one at a time; with a tag the next wouldn't come up again
  try {
    const n = new Notification(t.title, { body: [t.artist, t.album].filter(Boolean).join(' · '), icon, silent: true })
    n.onclick = () => (window.focus(), n.close())
    shown = n
    setTimeout(() => n.close(), 8000)
  } catch {
    // Not in this browser.
  }
}

// Says each new song, unless Browsy or its small player is what one looks at.
export function useSongNotices(t: Track | undefined) {
  const mini = useMini()
  const win = useRef(mini)
  win.current = mini
  const last = useRef<string | undefined>(undefined)
  const key = t?.key
  const named = !t?.tags // else its title is still being read
  useEffect(() => {
    if (!key) return void (last.current = undefined)
    if (last.current === key) return
    // A moment, so that going past several says only the last.
    const id = setTimeout(
      () => {
        const first = last.current === undefined
        last.current = key
        const now = nowPlaying()
        if (first || !now || isBook(now) || !playerState().playing || !wanted()) return
        if (!document.hasFocus() && !win.current?.document.hasFocus()) void show(now)
      },
      named ? 500 : 2500,
    )
    return () => clearTimeout(id)
  }, [key, named])
}
