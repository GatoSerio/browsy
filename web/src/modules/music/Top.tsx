import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { ArrowLeft } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { cx } from '../../components/ui'

// How the pages of an album, an artist, a playlist and a genre begin.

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

export function Top({ cover, round, title, lines, children }: { cover?: string; round?: boolean; title: string; lines: ReactNode[]; children: ReactNode }) {
  return (
    <div className="mb-6 flex gap-4 max-sm:flex-col sm:items-end sm:gap-6">
      <Artwork src={cover} className={cx('aspect-square w-44 shrink-0 shadow-xl sm:w-52', round ? 'rounded-full [&>img]:object-[50%_25%]' : 'rounded-lg')} />
      <div className="min-w-0 space-y-2">
        <h2 className="text-2xl font-semibold break-words">{title}</h2>
        {lines.filter(Boolean).map((l, i) => (
          <p key={i} className="text-sm text-slate-400">
            {l}
          </p>
        ))}
        <div className="pt-1">{children}</div>
      </div>
    </div>
  )
}

export const count = (n: number, one: string) => `${n.toLocaleString()} ${n === 1 ? one : `${one}s`}`
