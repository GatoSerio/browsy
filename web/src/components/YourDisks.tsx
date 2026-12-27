import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ChevronRight, House } from 'lucide-react'
import { api, type Disk, type User } from '../api'
import { groupDisks, isFolder, shownDisks, spaceText } from '../lib/disks'
import { filesUrl } from '../pages/Browser'
import CapacityBar from './CapacityBar'
import DiskIcon, { TypeLabel } from './DiskIcon'
import HealthBadge from './HealthBadge'
import { SpaceBar } from './Space'
import { Waiting, cx, errorText } from './ui'
import { tr } from '../lib/i18n'

export function MyFiles({ user }: { user: User }) {
  if (!user.home) return null
  return (
    <Link
      to={filesUrl(user.home.disk, user.home.path)}
      className="mb-6 flex items-center gap-3 rounded-card bg-raised p-4 hover:bg-lift"
    >
      <House className="h-6 w-6 text-accent" />
      <span className="min-w-0 flex-1">
        <span className="block font-medium">{tr('My files')}</span>
        {user.space && user.space.limit > 0 ? (
          <SpaceBar space={user.space} compact className="mt-1" />
        ) : (
          <span className="block text-side text-faint">{tr('Your own folder: only you, and the people you share with, can see it (and admins)')}</span>
        )}
      </span>
      <ChevronRight className="h-5 w-5 text-faint" />
    </Link>
  )
}

// The disks, by kind.
export default function YourDisks({ user }: { user: User }) {
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const shared = useQuery({ queryKey: ['shared-with-me'], queryFn: api.sharedWithMe, enabled: user.role !== 'admin' })
  return (
    <>
      {disks.isLoading && <Waiting className="py-6" label={tr('Loading your disks and folders…')} hint={tr('The server is slow to answer; a disk that was asleep can take up to half a minute to wake up.')} />}
      {disks.isError && <p className="text-bad">{tr('Could not load disks: {error}', { error: errorText(disks.error) })}</p>}
      {disks.data && shownDisks(disks.data).length === 0 && !user.home && !shared.data?.length && <p className="text-faint">{tr('You don’t have access to any disk yet. Ask an admin to give you access.')}</p>}
      {groupDisks(shownDisks(disks.data ?? [])).map(([title, list]) => (
        <section key={title} className="mb-6">
          <h2 className="mb-3 text-base font-semibold text-ink">{title}</h2>
          <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
            {list.map((d) => (
              <DiskCard key={d.name} disk={d} />
            ))}
          </ul>
        </section>
      ))}
    </>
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
          <span className="rounded-mark bg-lift px-2 py-0.5 text-side text-faint" title={tr('Only some folders on it are shared with you')}>
            {tr('some folders')}
          </span>
        )}
        {disk.access === 'read' && (
          <span className="rounded-mark bg-lift px-2 py-0.5 text-side text-faint" title={disk.readOnly ? tr('Mounted read-only: nobody can change files on it') : tr('You can look but not change files')}>
            {tr('read-only')}
          </span>
        )}
        {disk.mounted && disk.health && (disk.health.status === 'warning' || disk.health.status === 'failing') && <HealthBadge status={disk.health.status} />}
      </div>
      {!isFolder(disk) && <CapacityBar disk={disk} />}
      <p className={cx('text-side text-faint', !isFolder(disk) && 'mt-2')}>{spaceText(disk)}</p>
    </>
  )
  const cls = 'block rounded-card bg-raised p-4'
  return (
    <li>
      {disk.mounted ? (
        <Link to={`/files/${encodeURIComponent(disk.name)}`} className={cx(cls, 'hover:bg-lift')}>
          {body}
        </Link>
      ) : (
        // Its page says when it was last seen and, for admins with the mount helper, mounts it.
        <Link to={`/disks/${encodeURIComponent(disk.name)}`} className={cx(cls, 'opacity-60 hover:bg-lift hover:opacity-80')}>
          {body}
        </Link>
      )}
    </li>
  )
}
