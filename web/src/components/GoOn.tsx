import type { ReactNode } from 'react'
import { Link } from 'react-router'

// One of the things you were in the middle of, on Browsy's first page.
export default function GoOn({ to, onClick, picture, title, sub, progress }: { to?: string; onClick?: () => void; picture: ReactNode; title: string; sub: string; progress?: number }) {
  const cls = 'press flex h-full w-full min-w-0 items-center gap-3 rounded-card bg-raised p-3 text-left hover:bg-lift'
  const body = (
    <>
      <span className="flex w-14 shrink-0 justify-center">{picture}</span>
      <span className="min-w-0 flex-1">
        <span className="line-clamp-2 font-medium">{title}</span>
        <span className="block truncate text-side text-soft">{sub}</span>
        {progress !== undefined && (
          <span aria-hidden className="mt-2 block h-1 overflow-hidden rounded-full bg-edge">
            <span className="block h-full rounded-full bg-accent" style={{ width: `${Math.max(2, progress * 100)}%` }} />
          </span>
        )}
      </span>
    </>
  )
  return (
    <li>
      {to ? (
        <Link to={to} className={cls}>
          {body}
        </Link>
      ) : (
        <button onClick={onClick} className={cls}>
          {body}
        </button>
      )}
    </li>
  )
}
