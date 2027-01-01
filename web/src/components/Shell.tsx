import { Fragment, Suspense, useEffect, useLayoutEffect, type ComponentType, type ReactNode } from 'react'
import { Link, NavLink, useLocation, useNavigate } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { Activity as ActivityIcon, ArrowLeftRight, CalendarDays, ContactRound, Copy, Ellipsis, Gauge, HardDrive, HeartPulse, House, Info, Lightbulb, Link2, ListTodo, LogOut, Search, Shield, Sparkles, Trash2, User as UserIcon, Wrench } from 'lucide-react'
import { useUnseen } from '../lib/useWhatsNew'
import { api, type User } from '../api'
import { useActivity } from '../lib/activity'
import { formatBytes } from '../lib/format'
import { showActivity, useActivityShown } from '../lib/dock'
import { Mark } from './Choice'
import { cx } from './ui'
import { layerOpen } from '../lib/layers'
import { filesUrl } from '../pages/Browser'
import { modulesFor } from '../modules'
import ActivityPanel from './ActivityPanel'
import PlayerBar from './PlayerBar'
import { SidebarPlaces } from './Places'
import SidebarGroup from './SidebarGroup'
import DiskIcon from './DiskIcon'
import Avatar from './Avatar'
import { BackupWindow } from './BackupNotice'
import { useLogout } from './Person'
import { TYPE_LABEL, diskType, groupDisks, isFolder, shownDisks } from '../lib/disks'
import { useSuggested } from '../lib/suggested'
import { locale, tr, trn } from '../lib/i18n'

export default function Shell({ user, children }: { user: User; children: ReactNode }) {
  const activityShown = useActivityShown()
  const { busy } = useActivity()
  const fresh = useUnseen().length > 0
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const { suggested, waiting } = useSuggested()
  const navigate = useNavigate()

  // The bar at the bottom lies beside the menu, or on a phone above it.
  useLayoutEffect(() => {
    document.documentElement.classList.add('with-shell')
    return () => document.documentElement.classList.remove('with-shell')
  }, [])

  // Press "/" anywhere to search, like many web apps.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.ctrlKey || e.metaKey) return
      if ((e.target as HTMLElement).closest('input, textarea, select, [role=dialog]') || layerOpen()) return
      e.preventDefault()
      navigate('/search')
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [navigate])

  const logout = useLogout()

  const bad = disks.data?.filter((d) => d.health && (d.health.status === 'warning' || d.health.status === 'failing')).length ?? 0
  const badNote = bad > 0 && <span className="ml-auto rounded-full bg-warn px-2 text-side font-semibold text-ground" aria-label={trn(bad, '{n} disk needs attention', '{n} disks need attention')}>{bad}</span>
  const freshNote = fresh && <span className="ml-auto h-2 w-2 rounded-full bg-accent" aria-label={tr('New version')} />

  const side = ({ isActive }: { isActive: boolean }) =>
    cx('flex items-center gap-3 rounded-control px-3 py-1.5 text-read', isActive ? 'bg-lift text-ink' : 'text-soft hover:bg-lift/60')

  return (
    <div className="flex min-h-dvh">
      {/* Desktop sidebar */}
      <aside className="sticky top-0 hidden h-dvh w-60 shrink-0 flex-col border-r border-lift bg-ground p-3 md:flex">
        <NavLink to="/" className="mb-4 flex items-center gap-2 px-2 py-1">
          <img src="/icon.svg" alt="" className="h-8 w-8" />
          <span className="text-lg font-semibold">{tr('Browsy')}</span>
        </NavLink>
        <nav className="flex flex-1 flex-col gap-1 overflow-y-auto">
          <NavLink to="/search" className={side}>
            <Search className="h-4 w-4" /> {tr('Search')}
            <kbd className="ml-auto rounded-mark border border-edge px-1.5 text-tiny text-faint">/</kbd>
          </NavLink>
          <NavLink to="/" end className={side}>
            <House className="h-4 w-4" /> {tr('Home')}
          </NavLink>
          {user.home && (
            <NavLink to={filesUrl(user.home.disk, user.home.path)} className={side}>
              <UserIcon className="h-4 w-4" /> {tr('My files')}
            </NavLink>
          )}
          <NavLink to="/calendar" className={side}>
            <CalendarDays className="h-4 w-4" /> {tr('Calendar')}
          </NavLink>
          <NavLink to="/tasks" className={side}>
            <ListTodo className="h-4 w-4" /> {tr('Tasks')}
          </NavLink>
          <NavLink to="/contacts" className={side}>
            <ContactRound className="h-4 w-4" /> {tr('Contacts')}
          </NavLink>
          {modulesFor(user).map(({ id, label, Icon }) => (
            <NavLink key={id} to={`/${id}`} className={side}>
              <Icon className="h-4 w-4" /> {label}
            </NavLink>
          ))}
          <SidebarPlaces user={user} linkClass={side} />
          {groupDisks(shownDisks(disks.data ?? [])).map(([title, list]) => (
            <Fragment key={title}>
              <div className="mt-3 mb-1 px-3 text-side font-medium text-faint">{title}</div>
              {list.map((d) => (
                <NavLink key={d.name} to={`/files/${encodeURIComponent(d.name)}`} className={side} title={TYPE_LABEL[diskType(d)] + (d.mounted ? '' : tr(' · not connected'))}>
                  <DiskIcon disk={d} plain className={cx('h-4 w-4', !d.mounted && 'opacity-40')} />
                  <span className="min-w-0 flex-1 truncate">{d.name}</span>
                  {d.mounted && !isFolder(d) && <span className="text-side text-faint">{formatBytes(d.freeBytes)}</span>}
                </NavLink>
              ))}
            </Fragment>
          ))}
          <div className="mt-3" />
          <NavLink to="/shares" className={side}>
            <Link2 className="h-4 w-4" /> {tr('Shares')}
          </NavLink>
          {!!suggested.length && (
            <NavLink to="/suggestions" className={side}>
              <Lightbulb className="h-4 w-4" /> {tr('Suggestions')}
              {waiting > 0 && <span className="ml-auto rounded-full bg-main px-2 text-side text-white">{waiting.toLocaleString(locale)}</span>}
            </NavLink>
          )}
          <NavLink to="/trash" className={side}>
            <Trash2 className="h-4 w-4" /> {tr('Trash')}
          </NavLink>
          <SidebarGroup title={tr('Tools')} icon={<Wrench className="h-4 w-4" />} pages={['/disks', '/duplicates', '/compare', '/speedtest']} note={badNote} ready={!disks.isPending}>
            <NavLink to="/disks" className={side}>
              <HeartPulse className="h-4 w-4" /> {tr('Health & space')}{badNote}
            </NavLink>
            <NavLink to="/duplicates" className={side}>
              <Copy className="h-4 w-4" /> {tr('Duplicates')}
            </NavLink>
            <NavLink to="/compare" className={side}>
              <ArrowLeftRight className="h-4 w-4" /> {tr('Compare')}
            </NavLink>
            <NavLink to="/speedtest" className={side}>
              <Gauge className="h-4 w-4" /> {tr('Network test')}
            </NavLink>
          </SidebarGroup>
          <SidebarGroup title={tr('More')} icon={<Ellipsis className="h-4 w-4" />} pages={['/admin', '/whats-new', '/about']} note={freshNote} ready={!disks.isPending}>
            {user.role === 'admin' && (
              <NavLink to="/admin" className={side}>
                <Shield className="h-4 w-4" /> {tr('Admin')}
              </NavLink>
            )}
            <NavLink to="/whats-new" className={side}>
              <Sparkles className="h-4 w-4" /> {tr('What’s new')}{freshNote}
            </NavLink>
            <NavLink to="/about" className={side}>
              <Info className="h-4 w-4" /> {tr('About')}
            </NavLink>
          </SidebarGroup>
        </nav>
        <button onClick={() => showActivity(true)} className="flex items-center gap-3 rounded-control px-3 py-1.5 text-read text-soft hover:bg-lift/60">
          <ActivityIcon className={cx('h-4 w-4', busy > 0 && 'animate-pulse text-accent')} />
          {tr('Activity')}
          {busy > 0 && <span className="ml-auto rounded-full bg-main px-2 text-side text-white">{busy}</span>}
        </button>
        <div className="mt-2 flex items-center gap-1 border-t border-lift pt-2">
          <NavLink to="/account" className={(p) => cx(side(p), 'flex-1')}>
            <Avatar id={user.id} name={user.username} version={user.avatar} size={22} /> <span className="truncate">{user.username}</span>
          </NavLink>
          <button onClick={logout} title={tr('Log out')} aria-label={tr('Log out')} className="rounded-control p-2 text-faint hover:bg-lift">
            <LogOut className="h-4 w-4" />
          </button>
        </div>
      </aside>

      <main className="min-w-0 flex-1 pb-[calc(var(--nav-h)+env(safe-area-inset-bottom)+var(--dock-h,0px)+0.5rem)]">{children}</main>
      <PlayerBar />
      <Suspense fallback={null}>{modulesFor(user).map((m) => m.Always && <m.Always key={m.id} />)}</Suspense>

      {/* Mobile bottom navigation */}
      <nav aria-label="Browsy" className="fixed inset-x-0 bottom-0 z-40 flex h-[calc(var(--nav-h)+env(safe-area-inset-bottom))] border-t border-lift bg-ground/95 pb-[env(safe-area-inset-bottom)] backdrop-blur md:hidden">
        <Tab to="/" Icon={House} label={tr('Home')} also={HOME_PAGES} />
        <Tab to="/files" Icon={HardDrive} label={tr('Files')} also={FILE_PAGES} />
        {modulesFor(user).map((m) => (
          <Tab key={m.id} to={`/${m.id}`} Icon={m.Icon} label={m.label} />
        ))}
      </nav>

      <BackupWindow user={user} />
      {activityShown && <ActivityPanel onClose={() => showActivity(false)} />}
    </div>
  )
}

// The tab that stays lit on pages without one.
const HOME_PAGES = ['/calendar', '/tasks', '/contacts', '/shares', '/suggestions', '/speedtest', '/account', '/admin', '/whats-new', '/about']
const FILE_PAGES = ['/trash', '/disks', '/duplicates', '/compare']

function Tab({ to, Icon, label, also = [] }: { to: string; Icon: ComponentType<{ className?: string }>; label: string; also?: string[] }) {
  const { pathname } = useLocation()
  const active = [...(to === '/' ? [] : [to]), ...also].some((p) => pathname === p || pathname.startsWith(p + '/')) || pathname === to
  return (
    <Link to={to} aria-current={active ? 'page' : undefined} className={cx('flex flex-1 flex-col items-center justify-center text-tiny', active ? 'text-ink' : 'text-soft')}>
      <span className={cx('relative flex h-7 w-14 items-center justify-center transition-colors', active && 'text-accent')}>
        {active && <Mark className="rounded-full bg-wash" />}
        <Icon className="h-5 w-5" />
      </span>
      {label}
    </Link>
  )
}
