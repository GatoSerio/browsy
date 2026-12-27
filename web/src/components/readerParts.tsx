import { useEffect, useRef, useState } from 'react'
import { formatBytes } from '../lib/format'
import { tr, trServer } from '../lib/i18n'

// What the readers of books and comics share.

const MAX_BYTES = 300 * 1024 * 1024

export function useFileBytes(url: string, size: number) {
  const [state, setState] = useState<{ data?: Uint8Array; error?: string }>({})
  useEffect(() => {
    if (size > MAX_BYTES) {
      setState({ error: tr('This file is too big to open here ({size}).', { size: formatBytes(size) }) })
      return
    }
    const ctl = new AbortController()
    fetch(url, { signal: ctl.signal })
      .then(async (r) => {
        if (!r.ok) {
          const said = trServer((await r.json().catch(() => null))?.error)
          throw new Error(said ? `${said[0].toUpperCase()}${said.slice(1)}.` : tr('The file couldn’t be read ({status}).', { status: r.status }))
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
  return <p className="p-6 text-center text-soft">{error}</p>
}

export const tool = 'flex items-center gap-1 rounded-mark px-2 py-1 text-soft hover:bg-lift disabled:opacity-40'
