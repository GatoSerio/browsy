import { useEffect, useRef } from 'react'
import { Search } from 'lucide-react'
import type { Hit } from '../lib/bookFind'
import { Spinner, cx } from './ui'

export type Finding = { query: string; hits: Hit[]; busy: boolean; more: boolean }

// Finds words in the whole book. What was found stays while one looks at it.
export default function BookFind({ text, onText, found, at, where, onGo }: { text: string; onText: (t: string) => void; found: Finding | null; at: Hit | null; where: (chapter: number) => string; onGo: (h: Hit) => void }) {
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => input.current?.focus({ preventScroll: true }), [])
  const hits = found?.hits ?? []
  return (
    <div className="space-y-2">
      <label className="relative block">
        <Search className="pointer-events-none absolute top-3 left-3 h-4 w-4 text-faint" />
        <input
          ref={input}
          type="search"
          aria-label="Search this book"
          placeholder="Search this book"
          value={text}
          onChange={(e) => onText(e.target.value)}
          className="h-10 w-full rounded-control border border-edge bg-ground pr-2 pl-9 text-base text-ink outline-none focus:border-accent sm:text-read"
        />
      </label>
      {found && (
        <p role="status" className="flex items-center gap-2 px-1 text-side text-faint">
          {found.busy && <Spinner className="h-3 w-3" />}
          {hits.length ? `${found.more ? 'The first ' : ''}${hits.length} ${hits.length === 1 ? 'place' : 'places'}` : found.busy ? 'Searching…' : 'Not in this book.'}
        </p>
      )}
      <ol>
        {hits.map((h, i) => (
          <li key={i}>
            {(i === 0 || hits[i - 1].chapter !== h.chapter) && <p className="truncate px-2 pt-2 pb-1 text-side text-faint">{where(h.chapter)}</p>}
            <button aria-current={h === at || undefined} onClick={() => onGo(h)} className={cx('block w-full rounded-mark px-2 py-1.5 text-left break-words hover:bg-lift', h === at ? 'bg-lift text-ink' : 'text-soft')}>
              {h.before}
              <mark className="rounded-mark bg-warn/25 text-warn">{h.match}</mark>
              {h.after}
            </button>
          </li>
        ))}
      </ol>
    </div>
  )
}
