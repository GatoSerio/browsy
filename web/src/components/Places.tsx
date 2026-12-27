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
import { locale, tr } from '../lib/i18n'

// Where a favorite or recent item opens: a folder itself, a file in its folder's viewer.
export function placeUrl(p: { disk: string; path: string; isDir: boolean }) {
  if (p.isDir) return filesUrl(p.disk, p.path)
  const name = p.path.slice(p.path.lastIndexOf('/') + 1)
  return `${filesUrl(p.disk, parentOf(p.path))}?view=${encodeURIComponent(name)}`
}

const where = (p: { disk: string; path: string }) => [p.disk, parentOf(p.path)].filter(Boolean).join('/')

const rel = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' })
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

const actionLabel = { opened: tr('Opened'), uploaded: tr('Uploaded'), edited: tr('Edited') }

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
          <div className="mt-3 mb-1 px-3 text-side font-medium text-faint">{tr('Shared with me')}</div>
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
          <div className="mt-3 mb-1 px-3 text-side font-medium text-faint">{tr('Favorites')}</div>
          {folders.map((f) => (
            <NavLink key={f.disk + '/' + f.path} to={filesUrl(f.disk, f.path)} className={linkClass} title={[f.disk, f.path].filter(Boolean).join('/')}>
              <Star className="h-4 w-4 text-warn" />
              <span className="min-w-0 flex-1 truncate">{f.name}</span>
            </NavLink>
          ))}
        </>
      )}
      <SidebarSmartFolders linkClass={linkClass} />
    </>
  )
}

export function SharedWithMe({ user }: { user: User }) {
  const shared = useQuery({ queryKey: ['shared-with-me'], queryFn: api.sharedWithMe, enabled: user.role !== 'admin' })
  return shared.data?.length ? <SharedSection list={shared.data} /> : null
}

// Home page: shared folders, favorites and recent files.
export function HomePlaces({ user }: { user: User }) {
  const qc = useQueryClient()
  const { favorites } = useFavorites()
  const recent = useQuery({ queryKey: ['recent'], queryFn: api.recent })
  const clear = async () => {
    await api.clearRecent()
    qc.invalidateQueries({ queryKey: ['recent'] })
  }
  return (
    <>
      <SharedWithMe user={user} />
      {favorites.length > 0 && (
        <Section title={tr('Favorites')}>
          <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
            {favorites.slice(0, 12).map((f) => (
              <li key={f.disk + '/' + f.path}>
                <PlaceRow item={f} sub={where(f) || tr('Disk')} />
              </li>
            ))}
          </ul>
        </Section>
      )}
      <HomeSmartFolders Section={Section} />
      {(recent.data ?? []).length > 0 && (
        <Section
          title={tr('Recent')}
          action={
            <button onClick={clear} className="text-side text-faint hover:text-soft">
              {tr('Clear')}
            </button>
          }
        >
          <ul className="divide-y divide-lift rounded-card bg-raised">
            {recent.data!.slice(0, 8).map((f, i) => (
              <li key={f.disk + '/' + f.path} className={i > 4 ? 'max-sm:hidden' : undefined}>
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
  if (f.sharedBy && f.from) return tr('{sharedBy}, with “{from}”', { sharedBy: f.sharedBy, from: f.from })
  if (f.from) return tr('Group “{from}”', { from: f.from })
  if (f.sharedBy) return tr('Shared by {sharedBy}', { sharedBy: f.sharedBy })
  if (f.owner) return tr('From {owner}’s files', { owner: f.owner })
  return tr('On {disk}', { disk: f.disk })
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
    const name = await dialogs.prompt({ title: tr('Rename for you'), label: tr('Name at your top level (only you see it)'), value: f.name, confirm: tr('Rename') })
    if (name && name !== f.name) change(f, { name })
  }
  return (
    <Section
      title={tr('Shared with me')}
      action={
        hidden.length > 0 && (
          <button onClick={() => setShowHidden(!showHidden)} className="text-side text-faint hover:text-soft">
            {showHidden ? tr('Hide the hidden ones') : tr('{n} hidden', { n: hidden.length })}
          </button>
        )
      }
    >
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
        {list
          .filter((f) => !f.hidden || showHidden)
          .map((f) => (
            <li key={f.disk + '/' + f.path} className={cx('flex items-center rounded-card bg-raised hover:bg-lift', f.hidden && 'opacity-60')}>
              <Link to={placeUrl(f)} className="flex min-w-0 flex-1 items-center gap-3 p-3">
                {f.isDir ? <Users className="h-5 w-5 shrink-0 text-accent" /> : <FileIcon kind={kindOf(f.name, false)} className="h-5 w-5 shrink-0" />}
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-medium">{f.name}</span>
                  <span className="block truncate text-side text-faint">
                    {sharedFrom(f)} · {f.access === 'write' ? tr('can change') : tr('can look')}
                  </span>
                </span>
              </Link>
              {f.hidden ? (
                <button onClick={() => change(f, { hidden: false })} className="mr-2 rounded-mark px-2 py-1 text-side text-accent hover:bg-lift">
                  {tr('Show again')}
                </button>
              ) : (
                <>
                  <IconButton label={tr('Rename {name} for you', { name: f.name })} onClick={() => rename(f)}>
                    <Pencil className="h-4 w-4" />
                  </IconButton>
                  <IconButton label={tr('Hide {name} from your top level', { name: f.name })} onClick={() => change(f, { hidden: true })}>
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
        <h2 className="flex-1 text-base font-semibold text-ink">{title}</h2>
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
      className={cx('flex items-center gap-3 p-3', flat ? 'hover:bg-lift/60' : 'rounded-card bg-raised hover:bg-lift')}
    >
      <FileIcon kind={kindOf(item.name, item.isDir)} className="h-6 w-6" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-read font-medium">{item.name}</span>
        <span className="block truncate text-side text-faint">{sub}</span>
      </span>
      {right && !item.isDir && <span className="shrink-0 text-side text-faint">{right}</span>}
    </Link>
  )
}
