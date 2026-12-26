import type { ReactNode } from 'react'
import { useTitle } from '../lib/useTitle'

export default function PageHeader({ title, children }: { title: string; children?: ReactNode }) {
  useTitle(title)
  return (
    <header className="sticky top-0 z-30 border-b border-slate-800 bg-slate-950/95 pt-[env(safe-area-inset-top)] backdrop-blur">
      <div className="flex h-14 items-center gap-2 px-4">
        <h1 className="flex-1 truncate text-base font-semibold">{title}</h1>
        {children}
      </div>
    </header>
  )
}
