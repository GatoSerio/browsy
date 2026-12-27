import { useEffect, useRef, type ReactNode } from 'react'
import { Link } from 'react-router'
import { ArrowLeft, Check } from 'lucide-react'
import { Spinner, cx } from './ui'

// What the pages of the libraries (Books, Music) are made of.

export const Empty = ({ children }: { children: ReactNode }) => <p className="py-12 text-center text-sm text-slate-400">{children}</p>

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
      <Link to={back} aria-label="Back to all" className="rounded-lg p-2 text-slate-300 hover:bg-slate-800">
        <ArrowLeft className="h-5 w-5" />
      </Link>
      <h2 className="min-w-0 text-lg font-semibold break-words">{children}</h2>
    </div>
  )
}

// Task is something to put right in a library, and how much there is of it.
export function Task({ to, label, done, children }: { to: string; label: ReactNode; done?: boolean; children: ReactNode }) {
  const cls = 'flex min-h-16 w-full items-center gap-3 rounded-lg border border-slate-800 px-4 py-3 text-left'
  const body = (
    <>
      <span className="min-w-0 flex-1">
        <span className="block text-sm font-medium">{label}</span>
        <span className="text-xs text-slate-400">{children}</span>
      </span>
      {done && <Check className="h-5 w-5 text-emerald-400" />}
    </>
  )
  return (
    <li>
      {done ? (
        <div className={cx(cls, 'text-slate-400')}>{body}</div>
      ) : (
        <Link to={to} className={cx(cls, 'hover:bg-slate-900')}>
          {body}
        </Link>
      )}
    </li>
  )
}
export const Tasks = ({ children }: { children: ReactNode }) => <ul className="mb-8 grid gap-3 sm:grid-cols-2 xl:grid-cols-3">{children}</ul>

export const count = (n: number, one: string) => `${n.toLocaleString()} ${n === 1 ? one : `${one}s`}`
