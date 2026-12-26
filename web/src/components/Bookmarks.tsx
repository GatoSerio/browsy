import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Trash2 } from 'lucide-react'
import type { Mark, MarkKeeper, Place } from '../lib/place'
import { IconButton, LoadError, Spinner, cx, errorText, useToast } from './ui'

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
    add: (m: Place & { label: string }) => doing(async () => qc.setQueryData(key, await keeper!.add(m))),
    note: (id: number, note: string) =>
      doing(async () => {
        await keeper!.note(id, note)
        qc.setQueryData<Mark[]>(key, (all) => all?.map((m) => (m.id === id ? { ...m, note } : m)))
      }),
    remove: (id: number) =>
      doing(async () => {
        await keeper!.remove(id)
        qc.setQueryData<Mark[]>(key, (all) => all?.filter((m) => m.id !== id))
      }),
  }
}
export type Bookmarks = ReturnType<typeof useBookmarks>

export function BookmarkList({ bookmarks, where, onGo, className }: { bookmarks: Bookmarks; where: (m: Mark) => string; onGo: (m: Mark) => void; className?: string }) {
  const { query, marks } = bookmarks
  if (query.isLoading) return <Spinner className="m-4" />
  if (query.isError && !marks.length) return <LoadError query={query} />
  if (!marks.length) return <p className={cx('p-3 text-sm text-slate-400', className)}>No bookmarks yet. Only you see yours, on any device.</p>
  return (
    <ul className={cx('space-y-1 text-sm', className)}>
      {marks.map((m) => (
        <Row key={m.id} mark={m} where={where(m)} bookmarks={bookmarks} onGo={() => onGo(m)} />
      ))}
    </ul>
  )
}

function Row({ mark, where, bookmarks, onGo }: { mark: Mark; where: string; bookmarks: Bookmarks; onGo: () => void }) {
  const [text, setText] = useState<string | null>(null) // the note, while it is written
  return (
    <li className="rounded-md hover:bg-slate-800/60">
      <div className="flex items-start">
        <button onClick={onGo} className="min-w-0 flex-1 px-2 py-1.5 text-left">
          <span className="block text-xs text-slate-400">{where}</span>
          <span className="line-clamp-2 break-words text-slate-200">{mark.label}</span>
          {mark.note && text === null && <span className="mt-0.5 block break-words whitespace-pre-wrap text-sky-300">{mark.note}</span>}
        </button>
        <IconButton label="Write a note" onClick={() => setText(text === null ? (mark.note ?? '') : null)}>
          <Pencil className="h-4 w-4" />
        </IconButton>
        <IconButton label="Remove this bookmark" onClick={() => bookmarks.remove(mark.id)}>
          <Trash2 className="h-4 w-4" />
        </IconButton>
      </div>
      {text !== null && (
        <form
          className="space-y-1 px-2 pb-2"
          onSubmit={async (e) => {
            e.preventDefault()
            if (await bookmarks.note(mark.id, text.trim())) setText(null)
          }}
        >
          <textarea autoFocus aria-label="Note" rows={3} maxLength={1000} value={text} onChange={(e) => setText(e.target.value)} className="w-full rounded-md border border-slate-700 bg-slate-900 p-2 text-slate-100" />
          <button className="rounded-md bg-sky-600 px-3 py-1 text-white">Save note</button>
        </form>
      )}
    </li>
  )
}
