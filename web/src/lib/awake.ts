import { useEffect } from 'react'

// The screen stays on while this shows, where the browser allows it.
export function useAwake() {
  useEffect(() => {
    let lock: WakeLockSentinel | null = null
    let alive = true
    const get = () =>
      navigator.wakeLock
        ?.request('screen')
        .then((l) => {
          if (alive) lock = l
          else void l.release()
        })
        .catch(() => {})
    get()
    const again = () => document.visibilityState === 'visible' && get()
    document.addEventListener('visibilitychange', again)
    return () => {
      alive = false
      document.removeEventListener('visibilitychange', again)
      void lock?.release()
    }
  }, [])
}
