import { useEffect } from 'react'

// Names the browser tab (and the entry in its history) after what is open.
export function useTitle(title?: string) {
  useEffect(() => {
    if (!title) return
    document.title = `${title} · Browsy`
    return () => {
      document.title = 'Browsy'
    }
  }, [title])
}
