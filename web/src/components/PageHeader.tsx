import type { ReactNode } from 'react'
import { useTitle } from '../lib/useTitle'
import Person from './Person'

export default function PageHeader({ title, children }: { title: string; children?: ReactNode }) {
  useTitle(title)
  return (
    <header className="sticky top-0 z-30 border-b border-lift bg-ground/95 pt-[env(safe-area-inset-top)] backdrop-blur">
      <div className="flex h-14 items-center gap-2 pr-2 pl-4 max-sm:gap-1 md:pr-4">
        <h1 className="flex-1 truncate text-base font-semibold">{title}</h1>
        {children}
        <Person />
      </div>
    </header>
  )
}
