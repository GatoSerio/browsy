import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, CalendarDays, Link2, LogOut, Search, Shield, Sparkles, Trash2, User as UserIcon } from 'lucide-react'
import { api } from '../api'
import { useActivity } from '../lib/activity'
import { showActivity } from '../lib/dock'
import { useUnseen } from '../lib/useWhatsNew'
import Avatar from './Avatar'
import { IconButton, Menu, MenuItem, cx } from './ui'

export function useLogout() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  return async () => {
    await api.logout().catch(() => {})
    navigate('/')
    await qc.resetQueries()
  }
}

// On a phone, at the top of every page: search, and behind your picture what
// a computer has in its menu at the side.
export default function Person({ search = true }: { search?: boolean }) {
  const [open, setOpen] = useState(false)
  const { data: user } = useQuery({ queryKey: ['me'], queryFn: api.me })
  const { busy } = useActivity()
  const fresh = useUnseen().length > 0
  const navigate = useNavigate()
  const logout = useLogout()
  if (!user) return null
  const items = [
    ['Account', UserIcon, () => navigate('/account')],
    ['Calendar', CalendarDays, () => navigate('/calendar')],
    ['Shares', Link2, () => navigate('/shares')],
    ['Trash', Trash2, () => navigate('/trash')],
    [busy ? `Activity (${busy})` : 'Activity', Activity, () => showActivity(true)],
    ...(user.role === 'admin' ? [['Admin', Shield, () => navigate('/admin')] as const] : []),
    [fresh ? 'What’s new in this version' : 'What’s new', Sparkles, () => navigate('/whats-new')],
    ['Log out', LogOut, logout],
  ] as const
  return (
    <div className="flex shrink-0 items-center md:hidden">
      {search && (
        <Link to="/search" aria-label="Search" title="Search" className="press inline-flex h-11 w-11 items-center justify-center rounded-control text-soft hover:bg-lift">
          <Search className="h-5 w-5" />
        </Link>
      )}
      <div className="relative">
        <IconButton label={`${user.username}: account, trash and more${fresh ? '. New version' : ''}`} aria-expanded={open} onClick={() => setOpen(!open)}>
          <span className="relative">
            <Avatar id={user.id} name={user.username} version={user.avatar} size={30} />
            {fresh && <span className="absolute -top-0.5 -right-0.5 h-2.5 w-2.5 rounded-full border-2 border-ground bg-accent" />}
          </span>
        </IconButton>
        {open && (
          <Menu label={user.username} onClose={() => setOpen(false)} className="top-12 right-0 w-60">
            {items.map(([label, Icon, run]) => (
              <MenuItem key={label} icon={<Icon className={cx('h-5 w-5', (label.startsWith('Activity (') || (fresh && Icon === Sparkles)) && 'text-accent')} />} onClick={() => (setOpen(false), run())}>
                {label}
              </MenuItem>
            ))}
          </Menu>
        )}
      </div>
    </div>
  )
}
