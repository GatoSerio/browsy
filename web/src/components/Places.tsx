import { useState } from 'react'
import { Link, NavLink } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { EyeOff, Pencil, Star, Users } from 'lucide-react'
import { api, type PlaceItem, type SharedFolder, type User } from '../api'
import { filesUrl } from '../pages/Browser'
import { useFavorites } from '../lib/favorites'
import { formatBytes, kindOf, parentOf } from '../lib/format'
import FileIcon from './FileIcon'
import { HomeSmartFolders, SidebarSmartFolders } from './SmartFolders'
import { IconButton, cx, errorText, useDialogs, useToast } from './ui'

// Where a favorite or recent item opens: a folder itself, a file in its folder's viewer.
export function placeUrl(p: { disk: string; path: string; isDir: boolean }) {
  if (p.isDir) return filesUrl(p.disk, p.path)
  const name = p.path.slice(p.path.lastIndexOf('/') + 1)
  return `${filesUrl(p.disk, parentOf(p.path))}?view=${encodeURIComponent(name)}`
}

const where = (p: { disk: string; path: string }) => [p.disk, parentOf(p.path)].filter(Boolean).join('/')

const rel = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' })
function ago(iso: string) {
  const s = (new Date(iso).getTime() - Date.now()) / 1000
  for (const [unit, n] of [
    ['year', 31536000],
    ['month', 2592000],
    ['week', 604800],
    ['day', 86400],
    ['hour', 3600],
    ['minute', 60],
  ] as const) {
    if (Math.abs(s) >= n) return rel.format(Math.round(s / n), unit)
  }
  return rel.format(0, 'second')
}

const actionLabel = { opened: 'Opened', uploaded: 'Uploaded', edited: 'Edited' }

// Sidebar: shared folders (for people who aren't admins) and favorite folders.
export function SidebarPlaces({ user, linkClass }: { user: User; linkClass: (a: { isActive: boolean }) => string }) {
  const { favorites } = useFavorites()
  const shared = useQuery({ queryKey: ['shared-with-me'], queryFn: api.sharedWithMe, enabled: user.role !== 'admin', staleTime: 60_000 })
  const folders = favorites.filter((f) => f.isDir).slice(0, 12)
  const shown = (shared.data ?? []).filter((f) => !f.hidden)
  return (
    <>
      {shown.length > 0 && (
        <>
          <div className="mt-3 mb-1 px-3 text-xs font-medium uppercase tracking-wide text-slate-500">Shared with me</div>
          {shown.map((f) => (
            <NavLink key={f.disk + '/' + f.path} to={placeUrl(f)} className={linkClass} title={sharedFrom(f)}>
              <Users className="h-4 w-4" />
              <span className="min-w-0 flex-1 truncate">{f.name}</span>
            </NavLink>
          ))}
        </>
      )}
      {folders.length > 0 && (
        <>
          <div className="mt-3 mb-1 px-3 text-xs font-medium uppercase tracking-wide text-slate-500">Favorites</div>
          {folders.map((f) => (
            <NavLink key={f.disk + '/' + f.path} to={filesUrl(f.disk, f.path)} className={linkClass} title={[f.disk, f.path].filter(Boolean).join('/')}>
              <Star className="h-4 w-4 text-amber-400" />
              <span className="min-w-0 flex-1 truncate">{f.name}</span>
            </NavLink>
          ))}
        </>
      )}
      <SidebarSmartFolders linkClass={linkClass} />
    </>
  )
}

// Home page: shared folders, favorites and recent files.
export function HomePlaces({ user }: { user: User }) {
  const qc = useQueryClient()
  const { favorites } = useFavorites()
  const shared = useQuery({ queryKey: ['shared-with-me'], queryFn: api.sharedWithMe, enabled: user.role !== 'admin' })
  const recent = useQuery({ queryKey: ['recent'], queryFn: api.recent })
  const clear = async () => {
    await api.clearRecent()
    qc.invalidateQueries({ queryKey: ['recent'] })
  }
  return (
    <>
      {(shared.data ?? []).length > 0 && <SharedSection list={shared.data!} />}
      {favorites.length > 0 && (
        <Section title="Favorites">
          <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4 2xl:grid-cols-4">
            {favorites.slice(0, 12).map((f) => (
              <li key={f.disk + '/' + f.path}>
                <PlaceRow item={f} sub={where(f) || 'Disk'} />
              </li>
            ))}
          </ul>
        </Section>
      )}
      <HomeSmartFolders Section={Section} />
      {(recent.data ?? []).length > 0 && (
        <Section
          title="Recent"
          action={
            <button onClick={clear} className="text-xs text-slate-500 hover:text-slate-300">
              Clear
            </button>
          }
        >
          <ul className="divide-y divide-slate-800 rounded-xl border border-slate-800 bg-slate-900">
            {recent.data!.slice(0, 8).map((f) => (
              <li key={f.disk + '/' + f.path}>
                <PlaceRow item={f} flat sub={`${actionLabel[f.action ?? 'opened']} ${ago(f.at)} · ${where(f)}`} right={formatBytes(f.size)} />
              </li>
            ))}
          </ul>
        </Section>
      )}
    </>
  )
}

// Where a shared folder came from, in a few words.
function sharedFrom(f: SharedFolder) {
  if (f.sharedBy && f.from) return `${f.sharedBy}, with “${f.from}”`
  if (f.from) return `Group “${f.from}”`
  if (f.sharedBy) return `Shared by ${f.sharedBy}`
  if (f.owner) return `From ${f.owner}’s files`
  return `On ${f.disk}`
}

// Shared with me: each one also at the top level of the Nextcloud apps, under
// the same name. Renaming or hiding one changes it for this person only.
function SharedSection({ list }: { list: SharedFolder[] }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [showHidden, setShowHidden] = useState(false)
  const hidden = list.filter((f) => f.hidden)
  const change = async (f: SharedFolder, b: { name?: string; hidden?: boolean }) => {
    try {
      await api.updateShared({ disk: f.disk, path: f.path, ...b })
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['shared-with-me'] })
  }
  const rename = async (f: SharedFolder) => {
    const name = await dialogs.prompt({ title: 'Rename for you', label: 'Name at your top level (only you see it)', value: f.name, confirm: 'Rename' })
    if (name && name !== f.name) change(f, { name })
  }
  return (
    <Section
      title="Shared with me"
      action={
        hidden.length > 0 && (
          <button onClick={() => setShowHidden(!showHidden)} className="text-xs text-slate-500 hover:text-slate-300">
            {showHidden ? 'Hide the hidden ones' : `${hidden.length} hidden`}
          </button>
        )
      }
    >
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4 2xl:grid-cols-4">
        {list
          .filter((f) => !f.hidden || showHidden)
          .map((f) => (
            <li key={f.disk + '/' + f.path} className={cx('flex items-center rounded-xl border border-slate-800 bg-slate-900 hover:border-slate-600', f.hidden && 'opacity-60')}>
              <Link to={placeUrl(f)} className="flex min-w-0 flex-1 items-center gap-3 p-3">
                {f.isDir ? <Users className="h-5 w-5 shrink-0 text-sky-400" /> : <FileIcon kind={kindOf(f.name, false)} className="h-5 w-5 shrink-0" />}
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{f.name}</span>
                  <span className="block truncate text-xs text-slate-400">
                    {sharedFrom(f)} · {f.access === 'write' ? 'can change' : 'can look'}
                  </span>
                </span>
              </Link>
              {f.hidden ? (
                <button onClick={() => change(f, { hidden: false })} className="mr-2 rounded px-2 py-1 text-xs text-sky-300 hover:bg-slate-800">
                  Show again
                </button>
              ) : (
                <>
                  <IconButton label={`Rename ${f.name} for you`} onClick={() => rename(f)}>
                    <Pencil className="h-4 w-4" />
                  </IconButton>
                  <IconButton label={`Hide ${f.name} from your top level`} onClick={() => change(f, { hidden: true })}>
                    <EyeOff className="h-4 w-4" />
                  </IconButton>
                </>
              )}
            </li>
          ))}
      </ul>
    </Section>
  )
}

function Section({ title, action, children }: { title: string; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section className="mb-6">
      <div className="mb-3 flex items-center">
        <h2 className="flex-1 text-sm font-medium uppercase tracking-wide text-slate-400">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  )
}

function PlaceRow({ item, sub, right, flat }: { item: PlaceItem; sub: string; right?: string; flat?: boolean }) {
  return (
    <Link
      to={placeUrl(item)}
      className={cx('flex items-center gap-3 p-3', flat ? 'hover:bg-slate-800/60' : 'rounded-xl border border-slate-800 bg-slate-900 hover:border-slate-600')}
    >
      <FileIcon kind={kindOf(item.name, item.isDir)} className="h-6 w-6" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm font-medium">{item.name}</span>
        <span className="block truncate text-xs text-slate-400">{sub}</span>
      </span>
      {right && !item.isDir && <span className="shrink-0 text-xs text-slate-500">{right}</span>}
    </Link>
  )
}
