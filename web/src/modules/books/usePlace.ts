import { useEffect, useMemo } from 'react'
import type { MarkKeeper, PlaceKeeper, Progress } from '../../lib/place'
import { booksApi, type BookFile } from './api'

const EVERY = 10_000

// What waits to be sent, also of a book that plays on in the bar once its
// page is gone.
const waiting = new Set<() => void>()
const sendAll = () => waiting.forEach((f) => f())
document.addEventListener('visibilitychange', () => document.visibilityState === 'hidden' && sendAll())
window.addEventListener('pagehide', sendAll)

// Keeps the place in a file on the server: every few seconds while reading,
// and at once when leaving.
export function usePlace(file: BookFile | null): PlaceKeeper | undefined {
  const { keeper, flush } = useMemo(() => {
    if (!file) return { keeper: undefined, flush: () => Promise.resolve() }
    let next: Progress | null = null
    let timer = 0
    let last = 0
    const flush = async () => {
      clearTimeout(timer)
      timer = 0
      waiting.delete(flush)
      if (!next) return
      const p = next
      next = null
      last = Date.now()
      // Kept in this browser as well: without a connection it is not lost.
      await booksApi.savePlace(file, p).catch(() => {})
    }
    const save = (p: Progress) => {
      next = p
      waiting.add(flush)
      if (p.finished) flush()
      else if (!timer) timer = window.setTimeout(flush, Math.max(1000, last + EVERY - Date.now()))
    }
    // A finished one starts over.
    const start = file.place && (file.place.finished ? { at: file.format === 'pdf' ? 1 : 0, updated: file.place.updated } : file.place)
    const marks: MarkKeeper = {
      key: `${file.disk}/${file.path}`,
      list: () => booksApi.bookmarks(file),
      add: (m) => booksApi.addBookmark(file, m),
      change: booksApi.changeBookmark,
      remove: booksApi.removeBookmark,
    }
    return { keeper: { start, save, marks, word: booksApi.word }, flush }
  }, [file])
  useEffect(() => () => void flush(), [flush])
  return keeper
}
