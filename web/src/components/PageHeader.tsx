import { useEffect, useState, type ReactNode } from 'react'
import { useTitle } from '../lib/useTitle'
import Person from './Person'
import { cx } from './ui'

// tabs: on a phone they stand where the title is. over: there it lies on the
// picture at the top of the page, until one scrolls past it.
export default function PageHeader({ title, tabs, over, children }: { title: string; tabs?: ReactNode; over?: boolean; children?: ReactNode }) {
  useTitle(title)
  const floats = useFloating(over)
  return (
    <header className={cx('sticky top-0 z-30 border-b pt-[env(safe-area-inset-top)] transition-colors', floats ? 'keep-dark border-transparent text-ink' : 'border-lift bg-ground/95 backdrop-blur')}>
      <div className={cx('flex h-14 items-center gap-2 pr-2 pl-4 max-sm:gap-1 md:pr-4', !!tabs && 'max-sm:pl-1')}>
        <h1 className={cx('flex-1 truncate text-base font-semibold', !!tabs && 'max-sm:sr-only')}>{title}</h1>
        {tabs && <div className="min-w-0 flex-1 sm:hidden">{tabs}</div>}
        {children}
        <Person />
      </div>
    </header>
  )
}

const PAST = 120 // pixels
const phone = window.matchMedia('(width < 40rem)')

function useFloating(on?: boolean) {
  const [floats, setFloats] = useState(() => !!on && phone.matches)
  useEffect(() => {
    if (!on) return setFloats(false)
    const see = () => setFloats(phone.matches && window.scrollY <= PAST)
    see()
    addEventListener('scroll', see, { passive: true })
    phone.addEventListener('change', see)
    return () => {
      removeEventListener('scroll', see)
      phone.removeEventListener('change', see)
    }
  }, [on])
  return floats
}
