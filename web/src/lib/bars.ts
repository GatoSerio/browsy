import { useCallback, useEffect, useMemo, useRef, useState } from 'react'

// Reading with nothing but the page: Browsy's bars go away and, where the
// browser can (not on an iPhone), its own too. A tap on the page brings
// Browsy's bars back or sends them away; a mouse has buttons for it, as its
// clicks pick words.
export interface Bars {
  hidden: boolean
  tap: () => void
}

// start: books open this way, for who asked for it.
export function useBars(name: string, start = false) {
  const [hidden, setHidden] = useState(start)
  const [native, setNative] = useState(false) // the browser's are away
  const finger = useRef(false)

  useEffect(() => {
    const onChange = () => {
      setNative(!!document.fullscreenElement)
      if (!document.fullscreenElement) setHidden(false) // left with Escape
    }
    document.addEventListener('fullscreenchange', onChange)
    return () => {
      document.removeEventListener('fullscreenchange', onChange)
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
    }
  }, [])
  // The next file may have no page to tap.
  useEffect(() => {
    setHidden(start)
    // The browser only does it right after a press, such as the one on Read.
    if (start && document.fullscreenEnabled && !document.fullscreenElement && navigator.userActivation?.isActive !== false) document.documentElement.requestFullscreen().catch(() => {})
  }, [name, start])

  const enter = useCallback(() => {
    setHidden(true)
    // All of it: messages are drawn outside the reader.
    if (document.fullscreenEnabled) document.documentElement.requestFullscreen().catch(() => {})
  }, [])
  const leave = useCallback(() => {
    setHidden(false)
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
  }, [])
  const bars = useMemo<Bars>(() => ({ hidden, tap: () => finger.current && setHidden((h) => !h) }), [hidden])
  return { bars, native, enter, leave, finger }
}
