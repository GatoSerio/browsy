import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { CircleAlert, X } from 'lucide-react'
import { claim, timeOf, unsay, useChoosing, useCovered, useMessage, type Message } from '../lib/dock'
import { EASE } from '../lib/move'
import { nowPlaying, usePlayer } from '../lib/player'
import { still } from '../lib/motion'
import { useThere } from '../lib/players'
import { useSoftLeave } from '../lib/soft'
import { useTimers } from '../lib/timers'
import Artwork from './Artwork'
import { PlayPause } from './PlayerControls'
import { TimerList } from './Timers'
import { IconButton, cx } from './ui'
import { locale, tr } from '../lib/i18n'

// The bar at the bottom of every page, the one place for what goes on: what
// plays, what is on its way (uploads, copies, timers), what has been chosen
// and what has just happened. One thing has it at a time; what plays stays
// beside it as a small cover. The page keeps --dock-h free below its end.

const place = (name: string) => {
  const el = document.createElement('div')
  el.className = name
  document.body.append(el)
  return el
}
const bar = place('dock-place')
const over = place('dock-place dock-over') // above windows and viewers

let last: DOMRect | null = null // where the bar was, for the next to grow from
let leaving = 0
let here = 0
const heights = new Map<HTMLElement, number>()
const makeRoom = () => {
  const { style } = document.documentElement
  if (heights.size) style.setProperty('--dock-h', `${Math.max(...heights.values()) + 16}px`)
  else style.removeProperty('--dock-h')
}

// A panel is what the bar shows. While it waits (`off`) it keeps its state.
// When `look` changes, the bar grows or shrinks to fit what is in it now.
export function Panel({ off, look, float, short, label, role, className, style, children }: { off?: boolean; look?: string; float?: boolean; short?: boolean; label?: string; role?: string; className?: string; style?: React.CSSProperties; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null)
  const had = useRef(new Set<Element>()) // what was in it, which doesn't come in again
  useSoftLeave(box, 'down')
  useLayoutEffect(() => {
    const el = box.current!
    const old = had.current
    had.current = new Set(off ? [] : el.children)
    if (off) return
    const now = el.getBoundingClientRect()
    if (!still() && now.width) {
      const from = !float && (here > 0 || Date.now() - leaving < 100) ? last : null
      if (from) {
        const size = (r: DOMRect) => ({ width: `${r.width}px`, height: `${r.height}px`, minWidth: 0, overflow: 'clip' })
        el.animate([size(from), size(now)], { duration: 220, easing: EASE })
        for (const c of el.children) if (!old.has(c)) c.animate([{ opacity: 0 }, {}], { duration: 220, easing: EASE })
      } else el.animate([{ opacity: 0, transform: 'translateY(2rem)' }, {}], { duration: 220, easing: EASE })
    }
    if (float) return
    here++
    const measure = () => {
      last = el.getBoundingClientRect()
      // A message comes and goes: the page doesn't make room for it.
      if (!short) heights.set(el, last.height)
      makeRoom()
    }
    measure()
    const size = new ResizeObserver(measure)
    size.observe(el)
    return () => {
      here--
      leaving = Date.now()
      size.disconnect()
    }
  }, [off, look, float, short])
  useLayoutEffect(() => {
    const el = box.current!
    return () => {
      heights.delete(el)
      makeRoom()
    }
  }, [])
  return createPortal(
    <div ref={box} role={role} aria-label={label} hidden={off} style={style} className={cx('dock', className)}>
      {children}
    </div>,
    float ? over : bar,
  )
}

// What plays, while the bar is for something else.
function Playing({ className }: { className?: string }) {
  const s = usePlayer()
  const t = nowPlaying(s)
  const there = useThere()
  if (!t || (there && !s.playing)) return null // it plays on another device
  return (
    <span className={cx('relative shrink-0', className)}>
      <Artwork src={t.cover} className="h-11 w-11 rounded-mark" />
      <span className="absolute inset-0 grid place-items-center">
        <PlayPause small className="!p-2" />
      </span>
    </span>
  )
}

// What to do with what has been chosen on a page.
export function Chosen({ count, what, onClear, children }: { count: number; what?: ReactNode; onClear: () => void; children: ReactNode }) {
  useLayoutEffect(claim, [])
  return (
    <Panel role="toolbar" label={tr('Selection')} className="max-md:w-full">
      <Playing className="mr-1 max-md:hidden" />
      <IconButton label={tr('Clear selection')} onClick={onClear}>
        <X className="h-5 w-5" />
      </IconButton>
      <span role="status" className="mr-auto pr-3 text-read max-[23rem]:pr-1 font-medium whitespace-nowrap">
        {count.toLocaleString(locale)} <span className="max-[23rem]:sr-only">{tr('selected')}</span>
        {what && <span className="block text-side font-normal text-soft">{what}</span>}
      </span>
      {children}
    </Panel>
  )
}

function Says({ m, float }: { m: Message; float: boolean }) {
  const [held, setHeld] = useState(false) // under the mouse or the keyboard, it waits
  useEffect(() => {
    if (held) return
    const from = Date.now()
    const t = setTimeout(() => unsay(m.id), m.left)
    return () => {
      clearTimeout(t)
      m.left -= Date.now() - from
    }
  }, [held, m])
  const [gone] = useState(timeOf(m) - m.left)
  const hold = { onMouseEnter: () => setHeld(true), onMouseLeave: () => setHeld(false), onFocus: () => setHeld(true), onBlur: () => setHeld(false) }
  return (
    <Panel short float={float} className="max-md:w-full">
      <div {...hold} className="flex min-w-0 flex-1 items-center gap-3">
        {!float && <Playing />}
        {m.kind === 'error' && <CircleAlert className="ml-2 h-5 w-5 shrink-0 text-bad" />}
        <span className="line-clamp-3 max-w-lg min-w-0 flex-1 px-2 py-2 text-read break-words">{m.text}</span>
        {m.action && (
          <button onClick={() => (unsay(m.id), m.action!.run())} className="press min-h-11 shrink-0 rounded-control bg-main px-4 text-read font-medium text-white hover:bg-main/85">
            {m.action.label}
          </button>
        )}
        <IconButton label={tr('Close')} onClick={() => unsay(m.id)}>
          <X className="h-5 w-5" />
        </IconButton>
      </div>
      {m.action && <span aria-hidden className="dock-line origin-left bg-accent" style={{ animation: `drain ${timeOf(m)}ms linear ${-gone}ms forwards`, animationPlayState: held ? 'paused' : 'running' }} />}
    </Panel>
  )
}

export default function Dock() {
  const m = useMessage()
  const choosing = useChoosing()
  const covered = useCovered()
  const { list, shownHere } = useTimers()
  const [read, setRead] = useState<Message>()
  useEffect(() => void (m && setRead(m)), [m])
  return (
    <>
      {covered && list.length > 0 && !shownHere && (
        <Panel float>
          <TimerList className="justify-center" />
        </Panel>
      )}
      {m && <Says key={`${m.id} ${covered || choosing}`} m={m} float={covered || choosing} />}
      <div role="status" className="sr-only">
        {read?.kind === 'info' && read.text}
      </div>
      <div role="alert" className="sr-only">
        {read?.kind === 'error' && read.text}
      </div>
    </>
  )
}
