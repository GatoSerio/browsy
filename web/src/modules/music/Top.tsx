import type { ReactNode } from 'react'
import Artwork from '../../components/Artwork'
import { cx } from '../../components/ui'

// How the pages of an album, an artist, a playlist and a genre begin.

export function Top({ cover, fly, round, title, lines, children }: { cover?: string; fly?: string; round?: boolean; title: string; lines: ReactNode[]; children: ReactNode }) {
  return (
    <div className="mb-6 flex gap-4 max-sm:flex-col sm:items-end sm:gap-6">
      <Artwork src={cover} fly={fly} className={cx('aspect-square w-44 shrink-0 shadow-xl sm:w-52', round ? 'rounded-full [&>img]:object-[50%_25%]' : 'rounded-control')} />
      <div className="min-w-0 space-y-2">
        <h2 className="text-2xl font-semibold break-words">{title}</h2>
        {lines.filter(Boolean).map((l, i) => (
          <p key={i} className="text-read text-faint">
            {l}
          </p>
        ))}
        <div className="pt-1">{children}</div>
      </div>
    </div>
  )
}
