import { Suspense } from 'react'
import { Link } from 'react-router'
import { ArrowLeftRight, CalendarDays, ContactRound, Copy, Gauge, HeartPulse, Link2, ListTodo, X } from 'lucide-react'
import type { User } from '../api'
import { BackupLine } from '../components/BackupNotice'
import Person from '../components/Person'
import { HomePlaces } from '../components/Places'
import YourDisks, { MyFiles } from '../components/YourDisks'
import { latest, markSeen } from '../lib/changelog'
import { useUnseen } from '../lib/useWhatsNew'
import { modulesFor } from '../modules'
import { rich, tr } from '../lib/i18n'

// Browsy's first page: what you were doing, then where things are, then what is new.
export default function Home({ user }: { user: User }) {
  return (
    <div className="mx-auto max-w-5xl p-4 pt-[max(1rem,env(safe-area-inset-top))] xl:max-w-none xl:px-6">
      <header className="-mr-2 mb-5 flex items-center gap-3 md:hidden">
        <img src="/icon.svg" alt="" className="h-9 w-9" />
        <h1 className="flex-1 text-2xl font-semibold">{tr('Browsy')}</h1>
        <Person />
      </header>
      <UpdateBanner />
      <BackupLine user={user} />
      <section aria-label={tr('Carry on')} className="mb-6 hidden has-[li]:block">
        <h2 className="mb-3 text-base font-semibold text-ink">{tr('Carry on')}</h2>
        <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Suspense fallback={null}>{modulesFor(user).map((m) => m.GoOn && <m.GoOn key={m.id} />)}</Suspense>
        </ul>
      </section>
      <MyFiles user={user} />
      <HomePlaces user={user} />
      <YourDisks user={user} />
      <Suspense fallback={null}>{modulesFor(user).map((m) => m.Home && <m.Home key={m.id} />)}</Suspense>
      <h2 className="mt-2 mb-3 text-base font-semibold text-ink">{tr('Tools')}</h2>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 2xl:grid-cols-8">
        {(
          [
            ['/calendar', CalendarDays, tr('Calendar')],
            ['/tasks', ListTodo, tr('Tasks')],
            ['/contacts', ContactRound, tr('Contacts')],
            ['/shares', Link2, tr('Shares')],
            ['/disks', HeartPulse, tr('Health & space')],
            ['/duplicates', Copy, tr('Duplicates')],
            ['/compare', ArrowLeftRight, tr('Compare')],
            ['/speedtest', Gauge, tr('Network test')],
          ] as const
        ).map(([to, Icon, label]) => (
          <Link key={to} to={to} className="flex flex-col items-center gap-2 rounded-card bg-raised p-3 text-center text-read hover:bg-lift">
            <Icon className="h-6 w-6 text-accent" />
            {label}
          </Link>
        ))}
      </div>
    </div>
  )
}

// Shown once after Browsy is updated, until What's new is opened or dismissed.
function UpdateBanner() {
  const fresh = useUnseen()
  if (!fresh.length) return null
  return (
    <div className="mb-4 flex items-center gap-3 rounded-card border border-accent bg-wash p-3 text-read">
      <span className="min-w-0 flex-1">
        {rich('Browsy was updated to {latest}. <a>See what’s new</a>', { latest: <b>{latest}</b>, a: (x) => <Link to="/whats-new" className="text-accent underline">{x}</Link> })}
      </span>
      <button onClick={markSeen} aria-label={tr('Dismiss')} className="rounded-mark p-1.5 text-faint hover:bg-lift">
        <X className="h-4 w-4" />
      </button>
    </div>
  )
}
