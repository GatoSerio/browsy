import { useEffect, useState } from 'react'
import { unseen } from './changelog'

// Releases this browser hasn't been shown yet; updates when What's new is opened.
export function useUnseen() {
  const [list, setList] = useState(unseen)
  useEffect(() => {
    const on = () => setList(unseen())
    window.addEventListener('browsy-seen-version', on)
    window.addEventListener('storage', on)
    return () => {
      window.removeEventListener('browsy-seen-version', on)
      window.removeEventListener('storage', on)
    }
  }, [])
  return list
}
