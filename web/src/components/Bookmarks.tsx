import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Pencil, Trash2 } from 'lucide-react'
import { COLOURS, type Colour, type Mark, type MarkChange, type MarkKeeper, type NewMark } from '../lib/place'
import { IconButton, LoadError, Spinner, cx, errorText, useToast } from './ui'
import { tr } from '../lib/i18n'

const NONE: Mark[] = []

export function useBookmarks(keeper?: MarkKeeper) {
  const qc = useQueryClient()
  const toast = useToast()
  const key = ['bookmarks', keeper?.key]
  const query = useQuery({ queryKey: key, queryFn: () => keeper!.list(), enabled: !!keeper })
  const doing = async (fn: () => Promise<unknown>) => {
    try {
      await fn()
      return true
    } catch (e) {
      toast(errorText(e), 'error')
      return false
    }
  }
  return {
    query,
    marks: query.data ?? NONE,
    add: (m: NewMark) => doing(async () => qc.setQueryData(key, await keeper!.add(m))),
    change: (id: number, v: MarkChange) =>
      doing(async () => {
        await keeper!.change(id, v)
        qc.setQueryData<Mark[]>(key, (all) => all?.map((m) => (m.id === id ? { ...m, ...v } : m)))
      }),
    remove: (id: number) =>
      doing(async () => {
        await keeper!.remove(id)
        qc.setQueryData<Mark[]>(key, (all) => all?.filter((m) => m.id !== id))
      }),
  }
}
export type Bookmarks = ReturnType<typeof useBookmarks>

// As the highlights are drawn, on any colour of page.
export const INK: Record<Colour, string> = { yellow: '#facc15', green: '#4ade80', blue: '#38bdf8', pink: '#f472b6' }

export function Colours({ value, onPick }: { value?: Colour; onPick: (c: Colour) => void }) {
  return (
    <span role="group" aria-label={tr('Highlight')} className="flex shrink-0">
      {COLOURS.map((c) => (
        <button key={c} type="button" aria-label={tr('Highlight in {x}', { x: c })} aria-pressed={value === c} title={tr('Highlight in {x}', { x: c })} onClick={() => onPick(c)} className="flex h-10 w-9 items-center justify-center rounded-control hover:bg-lift">
          <span className={cx('h-5 w-5 rounded-full', value === c && 'ring-2 ring-ink ring-offset-2 ring-offset-raised')} style={{ background: INK[c] }} />
        </button>
      ))}
    </span>
  )
}

// The marks as a text file, for keeping or for another program (Markdown).
function save(title: string, marks: Mark[], where: (m: Mark) => string) {
  const lines = [`# ${title}`]
  let last = ''
  for (const m of marks) {
    const w = where(m)
    if (w !== last) lines.push(`## ${(last = w)}`)
    lines.push(m.colour ? `> ${m.label}` : `- ${m.label}`)
    if (m.note) lines.push(m.note)
  }
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([lines.join('\n\n') + '\n'], { type: 'text/markdown' }))
  a.download = `${title.replace(/[/\\:*?"<>|]+/g, ' ').trim() || tr('Book')} - notes.md`
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 10_000)
}

// title: of the book, where its marks can be kept as a file.
export function BookmarkList({ bookmarks, where, title, onGo, className }: { bookmarks: Bookmarks; where: (m: Mark) => string; title?: string; onGo: (m: Mark) => void; className?: string }) {
  const { query, marks } = bookmarks
  if (query.isLoading) return <Spinner className="m-4" />
  if (query.isError && !marks.length) return <LoadError query={query} />
  if (!marks.length) return <p className={cx('p-3 text-read text-faint', className)}>{tr('Nothing marked yet. Only you see yours, on any device.')}</p>
  return (
    <div className={className}>
      {title !== undefined && (
        <button onClick={() => save(title, marks, where)} className="mb-1 flex min-h-9 items-center gap-2 rounded-mark px-2 text-read text-soft hover:bg-lift">
          <Download className="h-4 w-4" /> {tr('Save them as a text file')}
        </button>
      )}
      <ul className="space-y-1 text-read">
        {marks.map((m) => (
          <Row key={m.id} mark={m} where={where(m)} bookmarks={bookmarks} onGo={() => onGo(m)} />
        ))}
      </ul>
    </div>
  )
}

function Row({ mark, where, bookmarks, onGo }: { mark: Mark; where: string; bookmarks: Bookmarks; onGo: () => void }) {
  const [text, setText] = useState<string | null>(null) // the note, while it is written
  return (
    <li className="rounded-mark hover:bg-lift/60">
      <div className="flex items-start">
        <button onClick={onGo} className="min-w-0 flex-1 px-2 py-1.5 text-left">
          <span className="block text-side text-faint">{where}</span>
          <span className={cx('break-words text-soft', mark.colour ? 'line-clamp-4 border-l-4 pl-2' : 'line-clamp-2')} style={mark.colour && { borderColor: INK[mark.colour] }}>
            {mark.label}
          </span>
          {mark.note && text === null && <span className="mt-0.5 block break-words whitespace-pre-wrap text-accent">{mark.note}</span>}
        </button>
        <IconButton label={tr('Write a note')} onClick={() => setText(text === null ? (mark.note ?? '') : null)}>
          <Pencil className="h-4 w-4" />
        </IconButton>
        <IconButton label={mark.colour ? tr('Remove this highlight') : tr('Remove this bookmark')} onClick={() => bookmarks.remove(mark.id)}>
          <Trash2 className="h-4 w-4" />
        </IconButton>
      </div>
      {text !== null && (
        <form
          className="space-y-1 px-2 pb-2"
          onSubmit={async (e) => {
            e.preventDefault()
            if (await bookmarks.change(mark.id, { note: text.trim() })) setText(null)
          }}
        >
          <textarea autoFocus aria-label={tr('Note')} rows={3} maxLength={1000} value={text} onChange={(e) => setText(e.target.value)} className="field w-full" />
          <div className="flex items-center justify-between">
            <button className="rounded-mark bg-main px-3 py-1 text-white">{tr('Save note')}</button>
            {mark.colour && <Colours value={mark.colour} onPick={(colour) => bookmarks.change(mark.id, { colour })} />}
          </div>
        </form>
      )}
    </li>
  )
}
