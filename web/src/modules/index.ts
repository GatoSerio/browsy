import { lazy, type ComponentType } from 'react'
import { LibraryBig, Music } from 'lucide-react'
import type { User } from '../api'

// The web side of Browsy's optional parts (docs/modules.md). One shows in
// the menu, at /<id>, when the server has it on (BROWSY_MODULES); its code
// loads when it is first opened.
export type WebModule = {
  id: string // as on the server
  label: string
  Icon: ComponentType<{ className?: string }>
  Page: ComponentType<{ user: User }>
  Home?: ComponentType // what it shows on the first page
  Always?: ComponentType // what it does on every page, showing nothing
}

export const MODULES: WebModule[] = [
  { id: 'books', label: 'Books', Icon: LibraryBig, Page: lazy(() => import('./books/Books')), Home: lazy(() => import('./books/HomeBooks')) },
  { id: 'music', label: 'Music', Icon: Music, Page: lazy(() => import('./music/Music')), Home: lazy(() => import('./music/HomeMusic')), Always: lazy(() => import('./music/KeepQueue')) },
]

export const modulesFor = (user: User) => MODULES.filter((m) => user.modules?.includes(m.id))
