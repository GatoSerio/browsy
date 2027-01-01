import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { CalendarDays, ListTodo } from 'lucide-react'
import type { SuggestedItem } from '../api'
import { tr } from '../lib/i18n'

export const CheckLink = ({ to, label, children }: { to: string; label: string; children: ReactNode }) => (
  <Link to={to} className="press inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:bg-lift" aria-label={label} title={label}>
    {children}
  </Link>
)

// The event a suggestion is about: opens its day in the calendar. Or the task.
export default function CheckEvent({ item }: { item: SuggestedItem }) {
  if (item.key.startsWith('task '))
    return (
      <CheckLink to={`/tasks?list=${item.key.slice(5).split('/')[0]}`} label={tr('Open its list of tasks')}>
        <ListTodo className="h-6 w-6" />
      </CheckLink>
    )
  const moved = item.state === 'done' && item.changes.find((c) => c.field === 'start')?.to
  const day = /\d{4}-\d\d-\d\d(?!.*\d{4}-\d\d-\d\d)/.exec(moved || item.by || '')?.[0] // the last: a calendar's name may hold one
  return (
    <CheckLink to={day ? `/calendar?day=${day}` : '/calendar'} label={tr('Open its day in the calendar')}>
      <CalendarDays className="h-6 w-6" />
    </CheckLink>
  )
}
