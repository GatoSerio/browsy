import { lazy, type ComponentType } from 'react'
import { Clapperboard, LibraryBig, Music } from 'lucide-react'
import type { SuggestedItem, User } from '../api'
import type { ToPlay } from '../lib/players'
import { tr } from '../lib/i18n'

// The web side of Browsy's optional parts (docs/modules.md). One shows in
// the menu, at /<id>, when the server has it on (BROWSY_MODULES); its code
// loads when it is first opened.
export type WebModule = {
  id: string // as on the server
  label: string
  Icon: ComponentType<{ className?: string }>
  Page: ComponentType<{ user: User }>
  GoOn?: ComponentType // what you are in the middle of, first on the first page (components/GoOn)
  Home?: ComponentType // what else it shows there
  Link?: ComponentType<{ token: string }> // what a share link to something of its shows a stranger
  linkTo?: (item: string) => string // and where that is, for who made it
  Always?: ComponentType // what it does on every page, showing nothing
  play?: () => Promise<{ default: (list: ToPlay, how: 'play' | 'next' | 'last') => Promise<void> }> // plays what another device sent here
  Check?: ComponentType<{ kind: string; item: SuggestedItem }> // to hear or see what a suggestion is about
  calendar?: PartCalendar // days of its own, in the calendar
  standsAlone?: boolean // a person can have it without the rest of Browsy
}

export type DayEvent = { key: string; day: string; title: string; more: string; to: string }
// A calendar that only shows, and each person turns off. id: below 0, and
// always the same.
export type PartCalendar = { id: number; name: string; color: string; load: (from: string, to: string) => Promise<DayEvent[]> }

const musicAt = (item: string) => {
  const kind = { al: 'album', ar: 'artist', pl: 'playlist' }[item.split('-')[0]]
  return kind ? `/music?${kind}=${encodeURIComponent(item)}` : '/music'
}

export const MODULES: WebModule[] = [
  { id: 'books', label: tr('Books'), Icon: LibraryBig, Page: lazy(() => import('./books/Books')), GoOn: lazy(() => import('./books/GoOnBooks')), Home: lazy(() => import('./books/HomeBooks')), Check: lazy(() => import('./books/Check')) },
  { id: 'music', label: tr('Music'), Icon: Music, Page: lazy(() => import('./music/Music')), GoOn: lazy(() => import('./music/GoOnMusic')), Home: lazy(() => import('./music/HomeMusic')), Always: lazy(() => import('./music/KeepQueue')), Link: lazy(() => import('./music/LinkPage')), linkTo: musicAt, Check: lazy(() => import('./music/Check')), play: () => import('./music/play') },
  {
    id: 'movies',
    label: tr('Movies'),
    Icon: Clapperboard,
    Page: lazy(() => import('./movies/Movies')),
    GoOn: lazy(() => import('./movies/GoOnMovies')),
    Home: lazy(() => import('./movies/HomeMovies')),
    Always: lazy(() => import('./movies/Always')),
    Link: lazy(() => import('./movies/LinkPage')),
    Check: lazy(() => import('./movies/Check')),
    linkTo: (item) => `/movies/i/${item}`,
    calendar: { id: -1, name: tr('Episodes'), color: '#f43f5e', load: (from, to) => import('./movies/calendar').then((m) => m.episodes(from, to)) },
    standsAlone: true,
  },
]

// Where an agent can work: what isn't a module, which nobody's agent sees
// until they tick it, the modules, and the part of Books that is ticked apart.
const CheckFile = lazy(() => import('../components/CheckFile'))
export const AREAS: Pick<WebModule, 'id' | 'label' | 'Check'>[] = [
  { id: 'files', label: tr('Files'), Check: CheckFile },
  { id: 'calendar', label: tr('Calendar'), Check: lazy(() => import('../components/CheckEvent')) },
  { id: 'contacts', label: tr('Contacts'), Check: lazy(() => import('../components/CheckContact')) },
  { id: 'notes', label: tr('Notes'), Check: CheckFile },
  { id: 'recipes', label: tr('Recipes'), Check: CheckFile },
  { id: 'shares', label: tr('Shares') },
  { id: 'care', label: tr('Disks and copies') },
  ...MODULES,
  { id: 'highlights', label: tr('Highlights in books') },
]

export const modulesFor = (user: User) => MODULES.filter((m) => user.modules?.includes(m.id))
