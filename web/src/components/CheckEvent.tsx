import { Link } from 'react-router'
import { CalendarDays } from 'lucide-react'
import type { SuggestedItem } from '../api'
import { tr } from '../lib/i18n'

// The event a suggestion is about: opens its day in the calendar.
export default function CheckEvent({ item }: { item: SuggestedItem }) {
  const moved = item.state === 'done' && item.changes.find((c) => c.field === 'start')?.to
  const day = /\d{4}-\d\d-\d\d(?!.*\d{4}-\d\d-\d\d)/.exec(moved || item.by || '')?.[0] // the last: a calendar's name may hold one
  return (
    <Link
      to={day ? `/calendar?day=${day}` : '/calendar'}
      className="press inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:bg-lift"
      aria-label={tr('Open its day in the calendar')}
      title={tr('Open its day in the calendar')}
    >
      <CalendarDays className="h-6 w-6" />
    </Link>
  )
}
