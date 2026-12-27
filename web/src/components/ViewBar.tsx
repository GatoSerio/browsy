import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { Mark } from './Choice'
import { cx } from './ui'
import { tr } from '../lib/i18n'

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
    <nav aria-label={tr('Library')} className="relative isolate flex max-w-full w-fit overflow-x-auto rounded-control bg-lift/60 p-1 text-read [scrollbar-width:none]">
      {views.map(({ to, label, on }) => (
        <Link key={to} to={to} ref={on ? inSight : undefined} aria-current={on ? 'page' : undefined} className={cx('relative flex min-h-9 shrink-0 items-center rounded-[9px] px-3', on ? 'text-ink' : 'text-soft hover:text-ink')}>
          {on && <Mark />}
          {label}
        </Link>
      ))}
    </nav>
  )
}
