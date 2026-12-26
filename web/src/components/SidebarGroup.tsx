import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useLocation } from 'react-router'
import { ChevronRight } from 'lucide-react'
import { cx } from './ui'

const KEY = 'browsy.menu.open'
const saved = (): string[] => {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) || '[]')
    return Array.isArray(v) ? v : []
  } catch {
    return []
  }
}

// A part of the sidebar that opens and closes. It starts closed, remembers what
// you chose in this browser, and opens by itself on one of its own pages.
// `note` is what its links have to say (a count, a dot), shown while it is closed. `ready`: the folders above it have loaded,
// so it stays where it is.
export default function SidebarGroup({ title, icon, pages, note, ready, children }: { title: string; icon: ReactNode; pages: string[]; note?: ReactNode; ready: boolean; children: ReactNode }) {
  const { pathname } = useLocation()
  const here = pages.some((p) => pathname === p || pathname.startsWith(p + '/'))
  const [open, setOpen] = useState(() => here || saved().includes(title))
  const [was, setWas] = useState(here)
  if (here !== was) {
    setWas(here)
    setOpen(here || saved().includes(title))
  }
  const links = useRef<HTMLDivElement>(null)
  const [asked, setAsked] = useState(false)
  // On a short screen its links would open out of sight, below the edge.
  useEffect(() => {
    if (ready && open && (here || asked)) links.current?.scrollIntoView({ block: 'nearest' })
  }, [ready, open, here, asked])
  const id = `menu-${title.toLowerCase()}`

  const toggle = () => {
    const rest = saved().filter((t) => t !== title)
    localStorage.setItem(KEY, JSON.stringify(open ? rest : [...rest, title]))
    setAsked(true)
    setOpen(!open)
  }

  return (
    <>
      <button onClick={toggle} aria-expanded={open} aria-controls={id} className="flex shrink-0 items-center gap-3 rounded-lg px-3 py-1.5 text-left text-sm text-slate-300 hover:bg-slate-800/60">
        {icon} {title}
        <span className="ml-auto flex items-center gap-2">
          {!open && note}
          <ChevronRight className={cx('h-4 w-4 text-slate-500 transition-transform', open && 'rotate-90')} />
        </span>
      </button>
      <div ref={links} id={id} hidden={!open} className={cx('shrink-0 flex-col gap-1 pl-4', open && 'flex')}>
        {children}
      </div>
    </>
  )
}
