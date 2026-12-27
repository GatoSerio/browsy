import { Suspense } from 'react'
import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeftRight, ChevronRight, Copy, Gauge, HeartPulse, House, Link2, X, CalendarDays } from 'lucide-react'
import { api, type Disk, type User } from '../api'
import { modulesFor } from '../modules'
import { Waiting, cx, errorText } from '../components/ui'
import { filesUrl } from './Browser'
import { useUnseen } from '../lib/useWhatsNew'
import { latest, markSeen } from '../lib/changelog'
import { HomePlaces } from '../components/Places'
import { SpaceBar } from '../components/Space'
import HealthBadge from '../components/HealthBadge'
import CapacityBar from '../components/CapacityBar'
import DiskIcon, { TypeLabel } from '../components/DiskIcon'
import { groupDisks, isFolder, shownDisks, spaceText } from '../lib/disks'

export default function Home({ user }: { user: User }) {
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const shared = useQuery({ queryKey: ['shared-with-me'], queryFn: api.sharedWithMe, enabled: user.role !== 'admin' })
  return (
    <div className="mx-auto max-w-5xl p-4 pt-[max(1rem,env(safe-area-inset-top))] xl:max-w-none xl:px-6">
      <header className="mb-5 flex items-center gap-3 md:hidden">
        <img src="/icon.svg" alt="" className="h-9 w-9" />
        <h1 className="text-2xl font-semibold">Browsy</h1>
      </header>
      <UpdateBanner />
      {user.home && (
        <Link
          to={filesUrl(user.home.disk, user.home.path)}
          className="mb-6 flex items-center gap-3 rounded-card bg-raised p-4 hover:border-faint"
        >
          <House className="h-6 w-6 text-accent" />
          <span className="min-w-0 flex-1">
            <span className="block font-medium">My files</span>
            {user.space && user.space.limit > 0 ? (
              <SpaceBar space={user.space} compact className="mt-1" />
            ) : (
              <span className="block text-side text-faint">Your own folder: only you, and the people you share with, can see it (and admins)</span>
            )}
          </span>
          <ChevronRight className="h-5 w-5 text-faint" />
        </Link>
      )}
      <HomePlaces user={user} />
      {disks.isLoading && <Waiting className="py-6" label="Loading your disks and folders…" hint="The server is slow to answer; a disk that was asleep can take up to half a minute to wake up." />}
      {disks.isError && <p className="text-bad">Could not load disks: {errorText(disks.error)}</p>}
      {disks.data && shownDisks(disks.data).length === 0 && !user.home && !shared.data?.length && <p className="text-faint">You don’t have access to any disk yet. Ask an admin to give you access.</p>}
      {groupDisks(shownDisks(disks.data ?? [])).map(([title, list]) => (
        <section key={title} className="mb-6">
          <h2 className="mb-3 text-read font-medium uppercase tracking-wide text-faint">{title}</h2>
          <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
            {list.map((d) => (
              <DiskCard key={d.name} disk={d} />
            ))}
          </ul>
        </section>
      ))}
      <Suspense fallback={null}>{modulesFor(user).map((m) => m.Home && <m.Home key={m.id} />)}</Suspense>
      <h2 className="mt-2 mb-3 text-read font-medium uppercase tracking-wide text-faint">Tools</h2>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        {(
          [
            ['/calendar', CalendarDays, 'Calendar'],
            ...modulesFor(user).map((m) => [`/${m.id}`, m.Icon, m.label] as const),
            ['/shares', Link2, 'Shares'],
            ['/disks', HeartPulse, 'Health & space'],
            ['/duplicates', Copy, 'Duplicates'],
            ['/compare', ArrowLeftRight, 'Compare'],
            ['/speedtest', Gauge, 'Network test'],
          ] as const
        ).map(([to, Icon, label]) => (
          <Link key={to} to={to} className="flex flex-col items-center gap-2 rounded-card bg-raised p-3 text-center text-read hover:border-faint">
            <Icon className="h-6 w-6 text-accent" />
            {label}
          </Link>
        ))}
      </div>
    </div>
  )
}

function DiskCard({ disk }: { disk: Disk }) {
  const body = (
    <>
      <div className="mb-3 flex items-center gap-3">
        <DiskIcon disk={disk} className="h-6 w-6" />
        <span className="min-w-0 flex-1 truncate font-medium">{disk.name}</span>
        <TypeLabel disk={disk} />
        {disk.partial && (
          <span className="rounded-mark bg-lift px-2 py-0.5 text-side text-faint" title="Only some folders on it are shared with you">
            some folders
          </span>
        )}
        {disk.access === 'read' && (
          <span className="rounded-mark bg-lift px-2 py-0.5 text-side text-faint" title={disk.readOnly ? 'Mounted read-only: nobody can change files on it' : 'You can look but not change files'}>
            read-only
          </span>
        )}
        {disk.mounted && disk.health && (disk.health.status === 'warning' || disk.health.status === 'failing') && <HealthBadge status={disk.health.status} />}
      </div>
      {!isFolder(disk) && <CapacityBar disk={disk} />}
      <p className={cx('text-side text-faint', !isFolder(disk) && 'mt-2')}>{spaceText(disk)}</p>
    </>
  )
  const cls = 'block rounded-card border border-lift bg-raised p-4'
  return (
    <li>
      {disk.mounted ? (
        <Link to={`/files/${encodeURIComponent(disk.name)}`} className={cx(cls, 'hover:border-faint')}>
          {body}
        </Link>
      ) : (
        // Its page says when it was last seen and, for admins with the mount helper, mounts it.
        <Link to={`/disks/${encodeURIComponent(disk.name)}`} className={cx(cls, 'opacity-60 hover:border-faint hover:opacity-80')}>
          {body}
        </Link>
      )}
    </li>
  )
}

// Shown once after Browsy is updated, until What's new is opened or dismissed.
function UpdateBanner() {
  const fresh = useUnseen()
  if (!fresh.length) return null
  return (
    <div className="mb-4 flex items-center gap-3 rounded-card border border-accent bg-wash p-3 text-read">
      <span className="min-w-0 flex-1">
        Browsy was updated to <b>{latest}</b>.{' '}
        <Link to="/whats-new" className="text-accent underline">
          See what’s new
        </Link>
      </span>
      <button onClick={markSeen} aria-label="Dismiss" className="rounded-mark p-1.5 text-faint hover:bg-lift">
        <X className="h-4 w-4" />
      </button>
    </div>
  )
}
