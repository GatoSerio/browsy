import { useEffect, useRef, type ReactNode } from 'react'
import { Link } from 'react-router'
import { ArrowLeft, Check, ListChecks } from 'lucide-react'
import { Spinner, cx } from './ui'
import { tr } from '../lib/i18n'

// What the pages of the libraries (Books, Music) are made of.

export const Empty = ({ children }: { children: ReactNode }) => <p className="py-12 text-center text-read text-faint">{children}</p>

// The next page loads as its end comes near.
export function End({ list }: { list: { hasNextPage: boolean; isFetchingNextPage: boolean; fetchNextPage: () => unknown } }) {
  const end = useRef<HTMLDivElement>(null)
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = list
  useEffect(() => {
    if (!end.current || !hasNextPage || isFetchingNextPage) return
    const io = new IntersectionObserver((es) => es[0].isIntersecting && fetchNextPage(), { rootMargin: '800px' })
    io.observe(end.current)
    return () => io.disconnect()
  }, [hasNextPage, isFetchingNextPage, fetchNextPage])
  return (
    <div ref={end} className="flex h-16 items-center justify-center">
      {isFetchingNextPage && <Spinner />}
    </div>
  )
}

export function Heading({ back, children }: { back: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 items-center gap-1">
      <Link to={back} aria-label={tr('Back to all')} className="rounded-control p-2 text-soft hover:bg-lift">
        <ArrowLeft className="h-5 w-5" />
      </Link>
      <h2 className="min-w-0 text-lg font-semibold break-words">{children}</h2>
    </div>
  )
}

// TidyButton is the way to what can be put right in a library, in its header.
// n: how many new things wait there.
export function TidyButton({ to, n = 0, title }: { to: string; n?: number; title?: string }) {
  const label = tr('Tidy up')
  return (
    <Link to={to} aria-label={n ? `${label}, ${n}` : label} title={n && title ? title : label} className="press relative flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:bg-lift">
      <ListChecks className="h-5 w-5" />
      {n > 0 && <span className="absolute top-0.5 right-0.5 rounded-full bg-main px-1.5 text-tiny text-white">{n > 99 ? '99+' : n}</span>}
    </Link>
  )
}

// Task is something to put right in a library, and how much there is of it.
export function Task({ to, label, done, children }: { to: string; label: ReactNode; done?: boolean; children: ReactNode }) {
  const cls = 'flex min-h-16 w-full items-center gap-3 rounded-control bg-raised px-4 py-3 text-left'
  const body = (
    <>
      <span className="min-w-0 flex-1">
        <span className="block text-read font-medium">{label}</span>
        <span className="text-side text-faint">{children}</span>
      </span>
      {done && <Check className="h-5 w-5 text-good" />}
    </>
  )
  return (
    <li>
      {done ? (
        <div className={cx(cls, 'text-faint')}>{body}</div>
      ) : (
        <Link to={to} className={cx(cls, 'hover:bg-lift')}>
          {body}
        </Link>
      )}
    </li>
  )
}
export const Tasks = ({ children }: { children: ReactNode }) => <ul className="mb-8 grid gap-3 sm:grid-cols-2 xl:grid-cols-3">{children}</ul>

