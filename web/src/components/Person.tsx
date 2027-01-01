import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, CalendarDays, ContactRound, Lightbulb, Link2, ListTodo, LogOut, Search, Shield, Sparkles, Trash2, User as UserIcon } from 'lucide-react'
import { api } from '../api'
import { useActivity } from '../lib/activity'
import { partOf } from '../lib/app'
import { showActivity } from '../lib/dock'
import { clearCuts } from '../lib/cuts'
import { stop } from '../lib/player'
import { useUnseen } from '../lib/useWhatsNew'
import Avatar from './Avatar'
import { IconButton, Menu, MenuItem, cx, useDialogs } from './ui'
import { keptCount, leave, ready } from '../modules/music/device'
import { keptCount as filmsKept, leave as leaveFilms, ready as filmsReady } from '../modules/movies/device'
import { useSuggested } from '../lib/suggested'
import { locale, tr, trn } from '../lib/i18n'

export function useLogout() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const dialogs = useDialogs()
  return async () => {
    await Promise.all([ready(), filmsReady()])
    const [songs, films] = [keptCount(), filmsKept()]
    const lost = [
      songs && trn(songs, 'The song kept on this device is deleted from it.', 'The {n} songs kept on this device are deleted from it.'),
      films && trn(films, 'The film kept on this device is deleted from it.', 'The {n} films kept on this device are deleted from it.'),
    ].filter(Boolean)
    if (lost.length && !(await dialogs.confirm({ title: tr('Log out?'), message: lost.join(' '), confirm: tr('Log out') }))) return
    stop()
    clearCuts()
    await Promise.all([leave().catch(() => {}), leaveFilms().catch(() => {})])
    await api.logout().catch(() => {})
    navigate('/')
    await qc.resetQueries()
  }
}

// On a phone, at the top of every page: search, and behind your picture what
// a computer has in its menu at the side. Who doesn't have all of Browsy has
// no such menu, and this on every screen.
export default function Person({ search = true }: { search?: boolean }) {
  const [open, setOpen] = useState(false)
  const { data: user } = useQuery({ queryKey: ['me'], queryFn: api.me })
  const { busy } = useActivity()
  const fresh = useUnseen().length > 0
  const { suggested, waiting } = useSuggested()
  const navigate = useNavigate()
  const logout = useLogout()
  if (!user) return null
  const few = !!partOf(user) || (user.role !== 'admin' && user.clients === 'apps')
  const all = [
    [tr('Account'), UserIcon, () => navigate('/account')],
    [tr('Calendar'), CalendarDays, () => navigate('/calendar')],
    [tr('Tasks'), ListTodo, () => navigate('/tasks')],
    [tr('Contacts'), ContactRound, () => navigate('/contacts')],
    [tr('Shares'), Link2, () => navigate('/shares')],
    ...(suggested.length ? [[waiting ? tr('Suggestions ({n})', { n: waiting.toLocaleString(locale) }) : tr('Suggestions'), Lightbulb, () => navigate('/suggestions')] as const] : []),
    [tr('Trash'), Trash2, () => navigate('/trash')],
    [busy ? tr('Activity ({busy})', { busy }) : tr('Activity'), Activity, () => showActivity(true)],
    ...(user.role === 'admin' ? [[tr('Admin'), Shield, () => navigate('/admin')] as const] : []),
    [fresh ? tr('What’s new in this version') : tr('What’s new'), Sparkles, () => navigate('/whats-new')],
    [tr('Log out'), LogOut, logout],
  ] as const
  const items = few ? all.filter(([, Icon]) => Icon === UserIcon || Icon === LogOut) : all
  return (
    <div className={cx('flex shrink-0 items-center', !few && 'md:hidden')}>
      {search && !few && (
        <Link to="/search" aria-label={tr('Search')} title={tr('Search')} className="press inline-flex h-11 w-11 items-center justify-center rounded-control text-soft hover:bg-lift">
          <Search className="h-5 w-5" />
        </Link>
      )}
      <div className="relative">
        <IconButton label={tr('{username}: account, trash and more{x}', { username: user.username, x: fresh && !few ? tr('. New version') : '' })} aria-expanded={open} onClick={() => setOpen(!open)}>
          <span className="relative">
            <Avatar id={user.id} name={user.username} version={user.avatar} size={30} />
            {fresh && !few && <span className="absolute -top-0.5 -right-0.5 h-2.5 w-2.5 rounded-full border-2 border-ground bg-accent" />}
          </span>
        </IconButton>
        {open && (
          <Menu label={user.username} onClose={() => setOpen(false)} className="top-12 right-0 w-60">
            {items.map(([label, Icon, run]) => (
              <MenuItem key={label} icon={<Icon className={cx('h-5 w-5', ((busy && Icon === Activity) || (fresh && Icon === Sparkles)) && 'text-accent')} />} onClick={() => (setOpen(false), run())}>
                {label}
              </MenuItem>
            ))}
          </Menu>
        )}
      </div>
    </div>
  )
}
