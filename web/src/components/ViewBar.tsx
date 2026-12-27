import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { cx } from './ui'

// On a phone the bar is wider than the screen: the chosen view is scrolled
// into it, without moving the page.
const inSight = (el: HTMLElement | null) => {
  const bar = el?.parentElement
  if (!el || !bar) return
  const a = el.getBoundingClientRect()
  const b = bar.getBoundingClientRect()
  if (a.right > b.right) bar.scrollLeft += a.right - b.right + 4
  else if (a.left < b.left) bar.scrollLeft -= b.left - a.left + 4
}

// ViewBar is the bar with the views of a library (Books, Music). They are
// links, so that one can be opened in another tab.
export default function ViewBar({ views }: { views: { to: string; label: ReactNode; on: boolean }[] }) {
  return (
    <nav aria-label="Library" className="flex max-w-full overflow-x-auto rounded-lg border border-slate-700 p-0.5 text-sm">
      {views.map(({ to, label, on }) => (
        <Link key={to} to={to} ref={on ? inSight : undefined} aria-current={on ? 'page' : undefined} className={cx('flex min-h-10 shrink-0 items-center rounded-md px-3', on ? 'bg-slate-700 text-slate-50' : 'text-slate-300 hover:text-slate-50')}>
          {label}
        </Link>
      ))}
    </nav>
  )
}
