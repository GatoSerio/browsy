import { Fragment, Suspense, useEffect, useLayoutEffect, type ReactNode } from 'react'
import { Link, NavLink, useLocation, useNavigate } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity as ActivityIcon, ArrowLeftRight, CalendarDays, Copy, Ellipsis, Gauge, HardDrive, HeartPulse, House, Info, Link2, LogOut, Search, Shield, Sparkles, Trash2, User as UserIcon, Wrench } from 'lucide-react'
import { useUnseen } from '../lib/useWhatsNew'
import { api, type User } from '../api'
import { useActivity } from '../lib/activity'
import { formatBytes } from '../lib/format'
import { showActivity, useActivityShown } from '../lib/dock'
import { cx } from './ui'
import { layerOpen } from '../lib/layers'
import { filesUrl } from '../pages/Browser'
import { MODULES, modulesFor } from '../modules'
import ActivityPanel from './ActivityPanel'
import PlayerBar from './PlayerBar'
import { SidebarPlaces } from './Places'
import SidebarGroup from './SidebarGroup'
import DiskIcon from './DiskIcon'
import Avatar from './Avatar'
import { TYPE_LABEL, diskType, groupDisks, isFolder, shownDisks } from '../lib/disks'

export default function Shell({ user, children }: { user: User; children: ReactNode }) {
  const activityShown = useActivityShown()
  const { busy } = useActivity()
  const fresh = useUnseen().length > 0
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const qc = useQueryClient()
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

  const logout = async () => {
    await api.logout().catch(() => {})
    navigate('/')
    await qc.resetQueries()
  }

  const bad = disks.data?.filter((d) => d.health && (d.health.status === 'warning' || d.health.status === 'failing')).length ?? 0
  const badNote = bad > 0 && <span className="ml-auto rounded-full bg-warn px-2 text-side font-semibold text-ground" aria-label={`${bad} disks need attention`}>{bad}</span>
  const freshNote = fresh && <span className="ml-auto h-2 w-2 rounded-full bg-accent" aria-label="New version" />

  const side = ({ isActive }: { isActive: boolean }) =>
    cx('flex items-center gap-3 rounded-control px-3 py-1.5 text-read', isActive ? 'bg-lift text-ink' : 'text-soft hover:bg-lift/60')

  return (
    <div className="flex min-h-dvh">
      {/* Desktop sidebar */}
      <aside className="sticky top-0 hidden h-dvh w-60 shrink-0 flex-col border-r border-lift bg-ground p-3 md:flex">
        <NavLink to="/" className="mb-4 flex items-center gap-2 px-2 py-1">
          <img src="/icon.svg" alt="" className="h-8 w-8" />
          <span className="text-lg font-semibold">Browsy</span>
        </NavLink>
        <nav className="flex flex-1 flex-col gap-1 overflow-y-auto">
          <NavLink to="/search" className={side}>
            <Search className="h-4 w-4" /> Search
            <kbd className="ml-auto rounded-mark border border-edge px-1.5 text-tiny text-faint">/</kbd>
          </NavLink>
          <NavLink to="/" end className={side}>
            <House className="h-4 w-4" /> All disks
          </NavLink>
          {user.home && (
            <NavLink to={filesUrl(user.home.disk, user.home.path)} className={side}>
              <UserIcon className="h-4 w-4" /> My files
            </NavLink>
          )}
          <NavLink to="/calendar" className={side}>
            <CalendarDays className="h-4 w-4" /> Calendar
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
                <NavLink key={d.name} to={`/files/${encodeURIComponent(d.name)}`} className={side} title={TYPE_LABEL[diskType(d)] + (d.mounted ? '' : ' · not connected')}>
                  <DiskIcon disk={d} plain className={cx('h-4 w-4', !d.mounted && 'opacity-40')} />
                  <span className="min-w-0 flex-1 truncate">{d.name}</span>
                  {d.mounted && !isFolder(d) && <span className="text-side text-faint">{formatBytes(d.freeBytes)}</span>}
                </NavLink>
              ))}
            </Fragment>
          ))}
          <div className="mt-3" />
          <NavLink to="/shares" className={side}>
            <Link2 className="h-4 w-4" /> Shares
          </NavLink>
          <NavLink to="/trash" className={side}>
            <Trash2 className="h-4 w-4" /> Trash
          </NavLink>
          <SidebarGroup title="Tools" icon={<Wrench className="h-4 w-4" />} pages={['/disks', '/duplicates', '/compare', '/speedtest']} note={badNote} ready={!disks.isPending}>
            <NavLink to="/disks" className={side}>
              <HeartPulse className="h-4 w-4" /> Health & space
              {badNote}
            </NavLink>
            <NavLink to="/duplicates" className={side}>
              <Copy className="h-4 w-4" /> Duplicates
            </NavLink>
            <NavLink to="/compare" className={side}>
              <ArrowLeftRight className="h-4 w-4" /> Compare
            </NavLink>
            <NavLink to="/speedtest" className={side}>
              <Gauge className="h-4 w-4" /> Network test
            </NavLink>
          </SidebarGroup>
          <SidebarGroup title="More" icon={<Ellipsis className="h-4 w-4" />} pages={['/admin', '/whats-new', '/about']} note={freshNote} ready={!disks.isPending}>
            {user.role === 'admin' && (
              <NavLink to="/admin" className={side}>
                <Shield className="h-4 w-4" /> Admin
              </NavLink>
            )}
            <NavLink to="/whats-new" className={side}>
              <Sparkles className="h-4 w-4" /> What’s new
              {freshNote}
            </NavLink>
            <NavLink to="/about" className={side}>
              <Info className="h-4 w-4" /> About
            </NavLink>
          </SidebarGroup>
        </nav>
        <button onClick={() => showActivity(true)} className="flex items-center gap-3 rounded-control px-3 py-1.5 text-read text-soft hover:bg-lift/60">
          <ActivityIcon className={cx('h-4 w-4', busy > 0 && 'animate-pulse text-accent')} />
          Activity
          {busy > 0 && <span className="ml-auto rounded-full bg-main px-2 text-side text-white">{busy}</span>}
        </button>
        <div className="mt-2 flex items-center gap-1 border-t border-lift pt-2">
          <NavLink to="/account" className={(p) => cx(side(p), 'flex-1')}>
            <Avatar id={user.id} name={user.username} version={user.avatar} size={22} /> <span className="truncate">{user.username}</span>
          </NavLink>
          <button onClick={logout} title="Log out" aria-label="Log out" className="rounded-control p-2 text-faint hover:bg-lift">
            <LogOut className="h-4 w-4" />
          </button>
        </div>
      </aside>

      <main className="min-w-0 flex-1 pb-[calc(var(--nav-h)+env(safe-area-inset-bottom)+var(--dock-h,0px)+0.5rem)]">{children}</main>
      <PlayerBar />
      <Suspense fallback={null}>{modulesFor(user).map((m) => m.Always && <m.Always key={m.id} />)}</Suspense>

      {/* Mobile bottom navigation */}
      <nav className="fixed inset-x-0 bottom-0 z-40 flex border-t border-lift bg-ground/95 pb-[env(safe-area-inset-bottom)] backdrop-blur md:hidden">
        <Tab to="/" icon={<HardDrive className="h-5 w-5" />} label="Files" also={FILE_PAGES} />
        <Tab to="/search" icon={<Search className="h-5 w-5" />} label="Search" />
        <button onClick={() => showActivity(true)} className="relative flex flex-1 flex-col items-center gap-0.5 py-2 text-side text-faint">
          <ActivityIcon className={cx('h-5 w-5', busy > 0 && 'animate-pulse text-accent')} />
          Activity
          {busy > 0 && <span className="absolute top-1 right-[calc(50%-1.25rem)] rounded-full bg-main px-1.5 text-tiny text-white">{busy}</span>}
        </button>
        <Tab to="/trash" icon={<Trash2 className="h-5 w-5" />} label="Trash" />
        <Tab to="/account" icon={user.avatar ? <Avatar id={user.id} name={user.username} version={user.avatar} size={22} /> : <UserIcon className="h-5 w-5" />} label="Account" also={['/admin', '/shares', '/whats-new', '/about']} dot={fresh} />
      </nav>

      {activityShown && <ActivityPanel onClose={() => showActivity(false)} />}
    </div>
  )
}

// Pages reached from Home: its tab stays lit on them.
const FILE_PAGES = ['/files', '/disks', '/duplicates', '/compare', '/calendar', '/speedtest', ...MODULES.map((m) => `/${m.id}`)]

function Tab({ to, icon, label, also = [], dot }: { to: string; icon: ReactNode; label: string; also?: string[]; dot?: boolean }) {
  const { pathname } = useLocation()
  const active = pathname === to || also.some((p) => pathname === p || pathname.startsWith(p + '/'))
  return (
    <Link
      to={to}
      aria-current={active ? 'page' : undefined}
      className={cx('relative flex flex-1 flex-col items-center gap-0.5 py-2 text-side', active ? 'text-accent' : 'text-faint')}
    >
      {icon}
      {label}
      {dot && <span className="absolute top-1.5 right-[calc(50%-0.9rem)] h-2 w-2 rounded-full bg-accent" aria-label="New version" />}
    </Link>
  )
}
