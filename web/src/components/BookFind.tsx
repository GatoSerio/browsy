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
        <Search className="pointer-events-none absolute top-3 left-3 h-4 w-4 text-slate-500" />
        <input
          ref={input}
          type="search"
          aria-label="Search this book"
          placeholder="Search this book"
          value={text}
          onChange={(e) => onText(e.target.value)}
          className="h-10 w-full rounded-lg border border-slate-700 bg-slate-950 pr-2 pl-9 text-base text-slate-100 outline-none focus:border-sky-500 sm:text-sm"
        />
      </label>
      {found && (
        <p role="status" className="flex items-center gap-2 px-1 text-xs text-slate-400">
          {found.busy && <Spinner className="h-3 w-3" />}
          {hits.length ? `${found.more ? 'The first ' : ''}${hits.length} ${hits.length === 1 ? 'place' : 'places'}` : found.busy ? 'Searching…' : 'Not in this book.'}
        </p>
      )}
      <ol>
        {hits.map((h, i) => (
          <li key={i}>
            {(i === 0 || hits[i - 1].chapter !== h.chapter) && <p className="truncate px-2 pt-2 pb-1 text-xs text-slate-400">{where(h.chapter)}</p>}
            <button aria-current={h === at || undefined} onClick={() => onGo(h)} className={cx('block w-full rounded px-2 py-1.5 text-left break-words hover:bg-slate-800', h === at ? 'bg-slate-800 text-slate-100' : 'text-slate-300')}>
              {h.before}
              <mark className="rounded-sm bg-amber-300/25 text-amber-200">{h.match}</mark>
              {h.after}
            </button>
          </li>
        ))}
      </ol>
    </div>
  )
}
