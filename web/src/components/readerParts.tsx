import { useEffect, useRef, useState } from 'react'
import { formatBytes } from '../lib/format'

// What the readers of books and comics share.

const MAX_BYTES = 300 * 1024 * 1024

export function useFileBytes(url: string, size: number) {
  const [state, setState] = useState<{ data?: Uint8Array; error?: string }>({})
  useEffect(() => {
    if (size > MAX_BYTES) {
      setState({ error: `This file is too big to open here (${formatBytes(size)}).` })
      return
    }
    const ctl = new AbortController()
    fetch(url, { signal: ctl.signal })
      .then(async (r) => {
        if (!r.ok) {
          const said = (await r.json().catch(() => null))?.error
          throw new Error(typeof said === 'string' && said ? `${said[0].toUpperCase()}${said.slice(1)}.` : `The file couldn’t be read (${r.status}).`)
        }
        return r.arrayBuffer()
      })
      .then((b) => setState({ data: new Uint8Array(b) }))
      .catch((e) => !ctl.signal.aborted && setState({ error: String(e.message ?? e) }))
    return () => ctl.abort()
  }, [url, size])
  return state
}

// Keys the reader uses itself, before the preview's own (which move to
// the next file).
export function useReaderKeys(handler: (e: KeyboardEvent) => boolean) {
  const ref = useRef(handler)
  ref.current = handler
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.altKey || e.ctrlKey || e.metaKey) return
      const t = e.target as HTMLElement | null
      if (t && (t.closest('input, textarea, select, [contenteditable]') || t.closest('.cm-editor'))) return
      if (ref.current(e)) {
        e.preventDefault()
        e.stopPropagation()
      }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [])
}

export function Failed({ error }: { error: string }) {
  return <p className="p-6 text-center text-slate-300">{error}</p>
}

export const tool = 'flex items-center gap-1 rounded-md px-2 py-1 text-slate-300 hover:bg-slate-800 disabled:opacity-40'
