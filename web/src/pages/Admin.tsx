import { useEffect, useState } from 'react'
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link2, Mail, Plus, UserPlus, Users as UsersIcon, X } from 'lucide-react'
import { MODULES, modulesFor } from '../modules'
import { api, type Access, type AccountLink, type AdminUser, type AlertSettings, type AuditFilter, type Clients, type Grant, type Group, type LinkKind, type User } from '../api'
import Avatar, { AvatarEditor } from '../components/Avatar'
import { QuotaInput, SpaceBar } from '../components/Space'
import { LimitsDialog, LimitsSummary, withDefaults } from '../components/Limits'
import { LinkDialog, useCanMail } from '../components/AccountLinks'
import { filesUrl } from './Browser'
import { Link, useSearchParams } from 'react-router'
import { BackupReminder } from '../components/BackupNotice'
import CopyJobs from '../components/CopyJobs'
import Spaces from '../components/Spaces'
import { formatBytes, formatDate } from '../lib/format'
import PageHeader from '../components/PageHeader'
import { Button, Field, Input, LoadError, Modal, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import Choice, { Chip } from '../components/Choice'
import { count } from '../lib/counts'
import { locale, rich, tr, trc, trServer, trn } from '../lib/i18n'

const CLIENTS = [
  ['all', tr('Web app and apps')],
  ['web', tr('Web app only')],
  ['apps', tr('Apps only')],
] as const

// Or one part of Browsy, without the rest of it (src/modules).
const alone = (me: User) => modulesFor(me).filter((m) => m.standsAlone).map((m) => [m.id, tr('Only {part}', { part: m.label })] as const)
const usesOf = (v: string): { clients?: Clients; only: string } => (CLIENTS.some(([k]) => k === v) ? { clients: v as Clients, only: '' } : { only: v })
const aloneNote = () => tr('With one part only, they have neither Files nor anything else of Browsy. They see what is on the disks and in the folders they can read, so give them that too.')

const TABS = { users: tr('Users & access'), groups: tr('Groups'), spaces: tr('Spaces'), copies: tr('Scheduled copies'), index: tr('Indexing'), alerts: tr('Alerts'), audit: tr('Activity log') }
type Tab = keyof typeof TABS

export default function Admin({ me }: { me: User }) {
  // In the address, so that reloading, Back and links keep to it.
  const [search, setSearch] = useSearchParams()
  const asked = search.get('tab') ?? ''
  const tab: Tab = Object.hasOwn(TABS, asked) ? (asked as Tab) : 'users'
  // The alerts form stays once opened: going to look at something else must
  // not lose what was typed in it.
  const [alertsSeen, setAlertsSeen] = useState(false)
  useEffect(() => {
    if (tab === 'alerts') setAlertsSeen(true)
  }, [tab])
  const [adding, setAdding] = useState(false)
  return (
    <div>
      <PageHeader title={tr('Admin')}>
        {tab === 'users' && (
          <Button variant="primary" onClick={() => setAdding(true)}>
            <UserPlus className="h-4 w-4" /> <span className="max-sm:sr-only">{tr('Add user')}</span>
          </Button>
        )}
        {tab === 'groups' && <NewGroupButton />}
      </PageHeader>
      <div className="flex gap-1 overflow-x-auto border-b border-lift px-4 [scrollbar-width:none]">
        {(Object.keys(TABS) as Tab[]).map((t) => (
          <button
            key={t}
            ref={t === tab ? (el) => el?.scrollIntoView({ block: 'nearest', inline: 'nearest' }) : undefined}
            aria-current={t === tab ? 'page' : undefined}
            onClick={() => t !== tab && setSearch(t === 'users' ? {} : { tab: t })}
            className={cx('shrink-0 border-b-2 px-3 py-2 text-read', tab === t ? 'border-accent text-ink' : 'border-transparent text-faint')}
          >
            {TABS[t]}
          </button>
        ))}
      </div>
      <BackupReminder />
      {tab === 'users' ? <Users me={me} /> : tab === 'groups' ? <Groups /> : tab === 'spaces' ? <Spaces /> : tab === 'copies' ? <CopyJobs /> : tab === 'index' ? <IndexPanel /> : tab === 'audit' ? <Audit /> : null}
      {(tab === 'alerts' || alertsSeen) && (
        <div className={tab === 'alerts' ? undefined : 'hidden'}>
          <AlertsPanel />
        </div>
      )}
      {adding && <AddUser me={me} onClose={() => setAdding(false)} />}
    </div>
  )
}

function Users({ me }: { me: User }) {
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  if (users.isLoading || disks.isLoading) return <Spinner className="m-8" />
  if (!users.data) return <LoadError query={users} />
  return (
    <div className="mx-auto max-w-4xl space-y-3 p-4 xl:max-w-none xl:columns-2 xl:gap-4 xl:space-y-0 xl:px-6 min-[1800px]:columns-3 xl:[&>*]:mb-4 xl:[&>*]:break-inside-avoid">
      <WithoutFactor me={me} users={users.data} />
      {users.data?.map((u) => (
        <UserCard key={u.id} user={u} me={me} diskNames={(disks.data ?? []).map((d) => d.name)} />
      ))}
    </div>
  )
}

// Who has no second factor, and so can't log in from outside where that asks
// for one: to put right before it is turned on.
function WithoutFactor({ me, users }: { me: User; users: AdminUser[] }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { data } = useQuery({ queryKey: ['users', 'two-factor'], queryFn: api.twoFactor })
  const [shown, setShown] = useState<{ user: AdminUser; link: AccountLink } | null>(null)
  if (!data?.without.length && !shown) return null
  return (
    <section className="space-y-3 rounded-card border border-lift bg-raised p-4">
      <h2 className="font-semibold">{tr('Without a second step')}</h2>
      <p className="text-read text-faint">
        {data?.mode === 'all'
          ? tr('These accounts can’t log in to the web app until they have a passkey or an authenticator app. Send them an activation link.')
          : data?.mode === 'outside'
            ? tr('These accounts can’t log in to the web app from outside until they have a passkey or an authenticator app. Send them an activation link.')
            : tr('These accounts log in with a password alone. Send them an activation link before you ask for two-step login (BROWSY_REQUIRE_2FA), or they can’t log in from outside.')}
      </p>
      <ul className="divide-y divide-lift">
        {data?.without.map((p) => {
          const user = users.find((u) => u.id === p.id)
          return (
            <li key={p.id} className="flex flex-wrap items-center gap-2 py-2">
              <span className="min-w-0 flex-1 truncate">{p.username}</span>
              {p.id === me.id ? (
                <Link to="/account" className="text-read text-accent hover:underline">
                  {tr('Add yours under Account')}
                </Link>
              ) : (
                user && (
                  <Button
                    onClick={async () => {
                      try {
                        setShown({ user, link: await api.userLink(p.id, 'enroll', false) })
                        qc.invalidateQueries({ queryKey: ['users'] })
                      } catch (e) {
                        toast(errorText(e), 'error')
                      }
                    }}
                  >
                    {tr('Activation link')}
                  </Button>
                )
              )}
            </li>
          )
        })}
      </ul>
      {shown && <LinkDialog user={shown.user} link={shown.link} onClose={() => setShown(null)} />}
    </section>
  )
}

function UserCard({ user, me, diskNames }: { user: AdminUser; me: User; diskNames: string[] }) {
  const isMe = user.id === me.id
  const uses = [...CLIENTS, ...alone(me)] as (readonly [string, string])[]
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn()
      toast(ok)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['users'] })
  }
  const setAccess = (disk: string, access: 'none' | Access) =>
    act(() => api.setPermissions(user.id, { [disk]: access }), `${user.username}: ${disk} → ${access === 'none' ? tr('no access') : access}`)
  // Changes to what someone can do ask first: one stray tap is enough otherwise.
  const ask = async (title: string, message: string, confirm: string, danger: boolean, fn: () => Promise<unknown>, ok: string) => {
    if (await dialogs.confirm({ title, message, confirm, danger })) void act(fn, ok)
  }
  const [picture, setPicture] = useState(false)
  const [limiting, setLimiting] = useState(false)
  const [shown, setShown] = useState<AccountLink | null>(null)
  const makeLink = async (kind: LinkKind) => {
    try {
      setShown(await api.userLink(user.id, kind, false))
      qc.invalidateQueries({ queryKey: ['users'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  return (
    <section className={cx('@container rounded-card border border-lift bg-raised p-4', user.disabled && 'opacity-60')}>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <button type="button" className="rounded-full" onClick={() => setPicture(true)} aria-label={tr('Change {username}’s picture', { username: user.username })} title={tr('Change picture')}>
          <Avatar id={user.id} name={user.username} version={user.avatar} size={36} />
        </button>
        <h2 className="font-semibold">{user.username}</h2>
        <span className={cx('rounded-mark px-2 py-0.5 text-side', user.role === 'admin' ? 'bg-warn-wash text-warn' : 'bg-lift text-soft')}>
          {user.role === 'admin' ? tr('admin') : tr('user')}
        </span>
        {user.totpEnabled && <span className="rounded-mark bg-good-wash px-2 py-0.5 text-side text-good">{tr('2-step on')}</span>}
        {user.disabled && <span className="rounded-mark bg-bad-wash px-2 py-0.5 text-side text-bad">{tr('disabled')}</span>}
        {user.pending && <span className="rounded-mark bg-wash px-2 py-0.5 text-side text-accent">{tr('invited')}</span>}
        {isMe && <span className="text-side text-faint">{tr('(you)')}</span>}
        <span className="flex-1" />
        <span className="text-side text-faint">{tr('since {date}', { date: formatDate(user.createdAt) })}</span>
      </div>
      {(user.groups.length > 0 || user.home) && (
        <p className="-mt-1 mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-side text-faint">
          {user.groups.length > 0 && (
            <span className="flex items-center gap-1">
              <UsersIcon className="h-3.5 w-3.5" /> {user.groups.join(', ')}
            </span>
          )}
          {user.home && (
            <Link to={filesUrl(user.home.split('/')[0], user.home.split('/').slice(1).join('/'))} className="text-accent hover:underline">
              {tr('Home folder: {home}', { home: user.home })}
            </Link>
          )}
        </p>
      )}

      <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-read">
        <span className="flex items-center gap-1.5 text-soft">
          <Mail className="h-3.5 w-3.5 text-faint" />
          {user.email || <span className="text-faint">{tr('No email')}</span>}
        </span>
        <button
          type="button"
          className="text-side text-accent hover:underline"
          onClick={async () => {
            const v = await dialogs.prompt({ title: tr('Email for {username}', { username: user.username }), label: tr('Email address (empty for none)'), value: user.email, confirm: tr('Save'), optional: true })
            if (v !== null) act(() => api.updateUser(user.id, { email: v.trim() }), v.trim() ? tr('Email saved') : tr('Email removed'))
          }}
        >
          {tr('Change')}
        </button>
      </div>
      <div className="mb-3 space-y-2">
        <div className="flex items-end gap-3">
          {user.home ? <SpaceBar className="flex-1" compact space={{ used: user.used ?? 0, limit: user.effective.quota }} /> : <span className="flex-1" />}
          <button type="button" className="shrink-0 text-side text-accent hover:underline" onClick={() => setLimiting(true)}>
            {tr('Limits…')}
          </button>
        </div>
        <LimitsSummary eff={user.effective} skip={user.home ? ['quota'] : []} />
        {user.expiresAt > 0 && user.role !== 'admin' && (
          <p className={cx('text-side', user.expiresAt * 1000 < Date.now() ? 'text-bad' : 'text-faint')}>
            {user.expiresAt * 1000 < Date.now() ? tr('Account ended') : tr('Account ends')} {formatDate(new Date(user.expiresAt * 1000).toISOString())}
          </p>
        )}
      </div>
      {user.pending && (
        <div className="mb-3 flex flex-wrap items-center gap-2 rounded-control bg-wash px-3 py-2 text-read">
          <Link2 className="h-4 w-4 text-accent" />
          <span className="flex-1 text-soft">
            {user.link
              ? user.link.emailedTo ? tr('Invite link emailed to {emailedTo}, until {date}. They haven’t chosen a password yet.', { emailedTo: user.link.emailedTo, date: formatDate(user.link.expiresAt) }) : tr('Invite link made, until {date}. They haven’t chosen a password yet.', { date: formatDate(user.link.expiresAt) })
              : tr('Their invite link has expired or was revoked: they can’t log in until they get a new one.')}
          </span>
          <Button onClick={() => makeLink('invite')}>{tr('New invite link')}</Button>
          {user.link && (
            <Button variant="ghost" onClick={() => act(() => api.revokeUserLink(user.id), tr('Invite link revoked'))}>
              {tr('Revoke')}
            </Button>
          )}
        </div>
      )}
      {!user.pending && user.link && (
        <p className="mb-3 flex flex-wrap items-center gap-2 text-side text-faint">
          {user.link.kind === 'enroll'
            ? user.link.emailedTo ? tr('Activation link emailed to {emailedTo}, until {date}.', { emailedTo: user.link.emailedTo, date: formatDate(user.link.expiresAt) }) : tr('Activation link made, until {date}.', { date: formatDate(user.link.expiresAt) })
            : user.link.emailedTo ? tr('Password reset link emailed to {emailedTo}, until {date}.', { emailedTo: user.link.emailedTo, date: formatDate(user.link.expiresAt) }) : tr('Password reset link made, until {date}.', { date: formatDate(user.link.expiresAt) })}
          <button type="button" className="text-accent hover:underline" onClick={() => act(() => api.revokeUserLink(user.id), tr('Link revoked'))}>
            {tr('Revoke')}
          </button>
        </p>
      )}
      {user.activatedAt > 0 && (
        <p className="mb-3 text-side text-faint">
          {tr('Set up with a link on {date}, from {ip}. If that wasn’t {username}, disable the account.', { date: formatDate(new Date(user.activatedAt * 1000).toISOString()), ip: user.activatedIp ?? '?', username: user.username })}
        </p>
      )}
      {picture && (
        <AvatarEditor
          title={tr('Picture for {username}', { username: user.username })}
          current={{ id: user.id, name: user.username, version: user.avatar }}
          onSave={async (img) => {
            await api.setUserAvatar(user.id, img)
            qc.invalidateQueries({ queryKey: ['users'] })
            if (isMe) qc.invalidateQueries({ queryKey: ['me'] })
          }}
          onRemove={async () => {
            await api.deleteUserAvatar(user.id)
            qc.invalidateQueries({ queryKey: ['users'] })
            if (isMe) qc.invalidateQueries({ queryKey: ['me'] })
          }}
          onClose={() => setPicture(false)}
        />
      )}
      {limiting && <UserLimits user={user} onClose={() => setLimiting(false)} />}
      {shown && <LinkDialog user={user} link={shown} onClose={() => setShown(null)} />}

      {user.role === 'admin' ? (
        <p className="mb-3 text-read text-faint">{tr('Admins can read and write every disk.')}</p>
      ) : (
        <div className="mb-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-1 xl:@xl:grid-cols-2">
          {diskNames.map((d) => {
            const cur = user.permissions[d] ?? 'none'
            return (
              <div key={d} className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-ground px-3 py-2">
                <span className="truncate text-read">{d}</span>
                <Choice small label={tr('Access of {username} to {x}', { username: user.username, x: d })} value={cur} onChange={(a) => setAccess(d, a)} options={[['none', user.groups.length ? tr('Not set') : tr('No access')], ['read', tr('Read')], ['write', tr('Read & write')]]} />
              </div>
            )
          })}
          {diskNames.length === 0 && <p className="text-read text-faint">{tr('No disks found.')}</p>}
        </div>
      )}
      {user.role !== 'admin' && user.folders.length > 0 && <GrantList grants={user.folders} who={{ userId: user.id }} title={tr('Folders set for them')} />}
      {user.role !== 'admin' && (
        <div className="mb-3 flex flex-wrap items-center gap-2 text-read">
          <span className="text-soft">{tr('Can use')}</span>
          <Choice small label={tr('What {username} can use', { username: user.username })} value={user.only || user.clients} onChange={(c) => act(() => api.updateUser(user.id, usesOf(c)), `${user.username}: ${uses.find(([k]) => k === c)![1].toLowerCase()}`)} options={uses} />
          <span className="w-full text-side text-faint">
            {user.only ? aloneNote() : tr('Apps: the Nextcloud apps, the network drive and desktop sync. With apps only, the web app just lets them manage their account and approve an app’s login.')}
          </span>
        </div>
      )}
      {user.role !== 'admin' && (
        <p className="mb-3 text-side text-faint">
          {tr('Whole disks here; for single folders, open the folder in Files and use “Who can use this folder”.')}{user.groups.length > 0 && tr(' Their groups can give more access.')}
        </p>
      )}

      {!isMe && (
        <div className="flex flex-wrap gap-2">
          <Button
            onClick={() =>
              user.role === 'admin'
                ? ask(tr('Make {username} a regular user?', { username: user.username }), tr('They keep only the disks and folders set for them or their groups, and can no longer manage Browsy.'), tr('Make regular user'), true, () => api.updateUser(user.id, { role: 'user' }), tr('Made regular user'))
                : ask(tr('Make {username} an admin?', { username: user.username }), tr('Admins can read and change every file on every disk, and manage everyone’s accounts, yours included.'), tr('Make admin'), true, () => api.updateUser(user.id, { role: 'admin' }), tr('Made admin'))
            }
          >
            {user.role === 'admin' ? tr('Make regular user') : tr('Make admin')}
          </Button>
          {!user.pending && <Button onClick={() => makeLink('reset')}>{tr('Password reset link')}</Button>}
          {!user.pending && !user.disabled && <Button title={tr('For a lost phone, or no second step yet')} onClick={() => makeLink('enroll')}>{tr('Activation link')}</Button>}
          <Button
            onClick={async () => {
              const pw = await dialogs.prompt({ title: tr('New password for {username}', { username: user.username }), label: tr('Password (at least 8 characters)'), confirm: tr('Set password'), minLength: 8 })
              if (pw) act(() => api.updateUser(user.id, { password: pw }), tr('Password changed; their sessions were ended'))
            }}
          >
            {tr('Set password')}
          </Button>
          {user.totpEnabled && <Button
              onClick={() =>
                ask(
                  tr('Remove {username}’s two-step login?', { username: user.username }),
                  tr('Their password alone will be enough to log in, until they set it up again, and their recovery codes stop working. If they lost their phone, an activation link is safer. Only do this when they ask you themselves.'),
                  tr('Remove'),
                  true,
                  () => api.updateUser(user.id, { resetTotp: true }),
                  tr('Two-step verification removed'),
                )
              }
            >{tr('Remove 2-step')}</Button>}
          <Button
            onClick={() =>
              user.disabled
                ? act(() => api.updateUser(user.id, { disabled: false }), tr('Enabled'))
                : ask(tr('Disable {username}?', { username: user.username }), tr('They are logged out and can’t log in, in the web app or the apps, until you enable them again. Their files stay.'), tr('Disable'), true, () => api.updateUser(user.id, { disabled: true }), tr('Disabled'))
            }
          >
            {user.disabled ? tr('Enable') : tr('Disable')}
          </Button>
          <Button
            variant="danger"
            onClick={async () => {
              const ok = await dialogs.confirm({
                title: tr('Delete {username}?', { username: user.username }),
                message: tr('Their account and permissions are removed. Files are not touched.'),
                confirm: tr('Delete user'),
                danger: true,
              })
              if (ok) act(() => api.deleteUser(user.id), tr('User deleted'))
            }}
          >
            {tr('Delete')}
          </Button>
        </div>
      )}
    </section>
  )
}

// A date input's value (local day) and the unix time at the end of that day.
const dayValue = (unix: number) => {
  if (!unix) return ''
  const d = new Date(unix * 1000)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}
const endOfDay = (v: string) => (v ? Math.floor(new Date(`${v}T23:59:59`).getTime() / 1000) : 0)

function EndDate({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <div className="rounded-control bg-ground p-3">
      <label className="flex flex-wrap items-center gap-2 text-read text-soft">
        <span className="flex-1">{tr('Account ends after')}</span>
        <input type="date" value={value} onChange={(e) => onChange(e.target.value)} className="field" />
        {value && (
          <button type="button" className="text-side text-accent hover:underline" onClick={() => onChange('')}>
            {tr('Never')}
          </button>
        )}
      </label>
      <p className="mt-1 text-side text-faint">{tr('After this day they can’t log in, and their apps and share links stop. Their files stay. Change the date to let them back.')}</p>
    </div>
  )
}

// Everything that limits one person.
function UserLimits({ user, onClose }: { user: AdminUser; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const admin = user.role === 'admin'
  const [end, setEnd] = useState(dayValue(user.expiresAt))
  return (
    <LimitsDialog
      title={tr('Limits for {username}', { username: user.username })}
      limits={user.limits}
      eff={user.effective}
      admin={admin}
      grouped={user.groups.length > 0}
      intro={
        <>
          {user.home && <SpaceBar space={{ used: user.used ?? 0, limit: user.effective.quota }} />}
          <p className="text-side text-faint">
            {admin
              ? tr('Limits set here apply to this admin only.')
              : user.groups.length
                ? tr('What you set here wins over their groups ({groups}). Not set: the most generous of their groups’ values applies.', { groups: user.groups.join(', ') })
                : tr('Not set: no limit. You can also set defaults on a group.')}
          </p>
        </>
      }
      extra={!admin && <EndDate value={end} onChange={setEnd} />}
      onSave={async (limits) => {
        const expiresAt = endOfDay(end)
        await api.updateUser(user.id, { limits, ...(expiresAt !== user.expiresAt ? { expiresAt } : {}) })
        qc.invalidateQueries({ queryKey: ['users'] })
        toast(tr('Limits for {username} saved', { username: user.username }))
      }}
      onClose={onClose}
    />
  )
}

function AddUser({ me, onClose }: { me: User; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const canMail = useCanMail()
  const [username, setUsername] = useState('')
  const [how, setHow] = useState<'invite' | 'password'>('invite')
  const [password, setPassword] = useState('')
  const [email, setEmail] = useState('')
  const [send, setSend] = useState(true)
  const [quota, setQuota] = useState(0)
  const [end, setEnd] = useState('')
  const [use, setUse] = useState<string>('all')
  const [role, setRole] = useState<'user' | 'admin'>('user')
  const [busy, setBusy] = useState(false)
  const [made, setMade] = useState<{ id: number; link: AccountLink } | null>(null)
  const toDisks = role === 'admin' ? '' : tr(' Now choose which disks they can use.')
  if (made)
    return (
      <LinkDialog
        user={{ id: made.id, username, email: email.trim() }}
        link={made.link}
        onClose={() => {
          toast(tr('Added {username}.{toDisks}', { username, toDisks }))
          onClose()
        }}
      />
    )
  const willSend = how === 'invite' && canMail && send && email.trim() !== ''
  return (
    <Modal title={tr('Add user')} onClose={onClose} dirty={!!(username || email || password)}>
      <form
        className="space-y-3"
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          try {
            const res = await api.createUser({
              username,
              role,
              email: email.trim(),
              limits: quota ? { quota } : {},
              expiresAt: role === 'user' ? endOfDay(end) : 0,
              ...usesOf(role === 'user' ? use : 'all'),
              invite: how === 'invite',
              sendEmail: willSend,
              password: how === 'password' ? password : undefined,
            })
            qc.invalidateQueries({ queryKey: ['users'] })
            if (res.warning) toast(res.warning, 'error')
            if (res.link) {
              setMade({ id: res.id, link: res.link })
              return
            }
            toast(tr('Added {username}.{toDisks}', { username, toDisks }))
            onClose()
          } catch (err) {
            toast(errorText(err), 'error')
          } finally {
            setBusy(false)
          }
        }}
      >
        <div className="two space-y-3">
          <div className="space-y-3">
            <Field label={tr('Username')}>
              <Input value={username} onChange={(e) => setUsername(e.target.value)} autoCapitalize="off" autoFocus required />
            </Field>
            <div>
              <span className="mb-1 block text-read text-soft">{tr('Their password')}</span>
              <Choice fill label={tr('How they get their password')} value={how} onChange={setHow} options={[['invite', tr('They choose it (invite link)')], ['password', tr('I set it now')]]} />
            </div>
            {how === 'password' && (
              <Field label={tr('Password (at least 8 characters)')}>
                <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" minLength={8} required />
              </Field>
            )}
            <Field label={how === 'invite' ? tr('Email (optional: to send the invite, and for password resets)') : tr('Email (optional, for password resets)')}>
              <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="name@example.com" />
            </Field>
            {how === 'invite' &&
              (canMail ? (
                <label className="flex items-center gap-2 text-read">
                  <input type="checkbox" checked={send} onChange={(e) => setSend(e.target.checked)} disabled={!email.trim()} />
                  {email.trim() ? tr('Email the invite to {email}', { email: email.trim() }) : tr('Email the invite (add their address)')}
                </label>
              ) : (
                <p className="text-side text-faint">{rich('You’ll get a link (and a QR code) to send them. To email it instead, <a>set up email under Alerts</a>.', { a: (x) => <Link to="/admin?tab=alerts" onClick={onClose} className="text-accent underline underline-offset-2">{x}</Link> })}</p>
              ))}
          </div>
          <div className="space-y-3">
            <Field label={tr('Space limit for their own files')}>
              <QuotaInput value={0} onChange={setQuota} />
            </Field>
            <p className="-mt-1 text-side text-faint">{tr('Other limits (largest file, speed, sharing) are on their card once added, or as defaults on a group.')}</p>
            <div>
              <span className="mb-1 block text-read text-soft">{tr('Role')}</span>
              <Choice fill label={tr('Role')} value={role} onChange={setRole} options={[['user', tr('Regular user')], ['admin', trc('person', 'Admin')]]} />
            </div>
            {role === 'user' && (
              <div>
                <span className="mb-1 block text-read text-soft">{tr('Can use')}</span>
                <Choice fill label={tr('What they can use')} value={use} onChange={setUse} options={[['all', tr('Web and apps')], ['web', tr('Web only')], ['apps', tr('Apps only')], ...alone(me)]} />
                {MODULES.some((m) => m.id === use) && <p className="mt-1 text-side text-faint">{aloneNote()}</p>}
              </div>
            )}
            {role === 'user' && <EndDate value={end} onChange={setEnd} />}
          </div>
        </div>
        <div className="flex justify-end gap-2 pt-2">
          <Button type="button" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            {how === 'invite' ? (willSend ? tr('Create and email invite') : tr('Create and get link')) : tr('Create')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

const ACTION_LABEL: Record<string, string> = {
  agents_setting: tr('AI agents: let in or not'),
  agent_created: tr('Key made for an AI agent'),
  agent_changed: tr('What an AI agent may see changed'),
  agent_removed: tr('AI agent’s key revoked'),
  agent_used: tr('An AI agent changed something'),
  agent_suggested: tr('An AI agent suggested changes'),
  calendar_created: tr('Calendar made'),
  calendar_deleted: tr('Calendar deleted'),
  calendar_link_created: tr('Calendar link made'),
  calendar_link_deleted: tr('Calendar link removed'),
  calendar_shared: tr('Calendar shared'),
  calendar_unshared: tr('Calendar no longer shared'),
  contacts_created: tr('Address book made'),
  contacts_deleted: tr('Address book deleted'),
  contacts_imported: tr('Contacts brought in from a file'),
  contacts_merged: tr('Contacts merged'),
  contacts_shared: tr('Address book shared'),
  contacts_unshared: tr('Address book no longer shared'),
  disk_forgotten: tr('Disk forgotten'),
  home_set_aside: tr('Home folder set aside'),
  mount_failed: tr('A disk couldn’t be connected'),
  mount_refused: tr('Connecting a disk was refused'),
  movies_folder_added: tr('Added a library folder (Movies)'),
  movies_folder_removed: tr('Removed a library folder (Movies)'),
  movies_hours: tr('Changed when someone can watch'),
  movies_match: tr('Said which film or show it is'),
  movies_online: tr('Changed the key for posters and details'),
  movies_opensubtitles: tr('Changed the key for subtitles'),
  movies_trakt_app: tr('Changed the Trakt app'),
  movies_clean: tr('Moved a leftover file to the trash'),
  movies_ordered: tr('Put a film or episode in its place'),
  movies_subtitles: tr('Added subtitles'),
  music_artist_chosen: tr('Chose who an artist is'),
  music_folder_added: tr('Added a library folder (Music)'),
  music_folder_removed: tr('Removed a library folder (Music)'),
  music_imported: tr('Brought music details from elsewhere'),
  music_listenbrainz_connected: tr('Connected ListenBrainz'),
  music_lookup_place: tr('Changed where song details are looked up'),
  music_wikipedia: tr('Changed the texts from Wikipedia'),
  shared_folder_changed: tr('Shared folder changed'),
  shared_folder_hidden: tr('Shared folder hidden'),
  shared_folder_renamed: tr('Shared folder renamed'),
  upload_request_uploads_cancelled: tr('Uploads through an upload request cancelled'),
  book_details_changed: tr('Changed book details'),
  book_mailed: tr('Sent a book by e-mail'),
  book_details_reset: tr('Went back to a book’s own details'),
  books_settings_changed: tr('Changed the Books settings'),
  books_folder_added: tr('Added a library folder (Books)'),
  book_details_written: tr('Wrote a book’s details to the disk'),
  book_duplicate_trashed: tr('Moved a duplicate book to the trash'),
  music_edited: tr('Corrected details of songs'),
  music_written: tr('Wrote a song’s details inside its file'),
  music_copy_trashed: tr('Moved a duplicate song to the trash'),
  music_lyrics: tr('Saved a song’s lyrics'),
  books_joined: tr('Joined files into one book'),
  books_tidied: tr('Put a book file in its place'),
  books_folder_removed: tr('Removed a library folder (Books)'),
  login: tr('Logged in'),
  login_failed: tr('Failed login'),
  login_refused_no_2fa: tr('Login refused (no two-step login)'),
  setup: tr('First setup'),
  user_created: tr('User created'),
  user_updated: tr('User changed'),
  user_deleted: tr('User deleted'),
  account_link: tr('Invite or reset link made'),
  account_link_used: tr('Password chosen with a link'),
  password_reset_asked: tr('Password reset asked for'),
  avatar_set: tr('Picture changed'),
  email_changed: tr('Email changed'),
  permissions_set: tr('Disk access changed'),
  password_changed: tr('Password changed'),
  backup_notice: tr('Accepted that Browsy is not a backup'),
  totp_enabled: tr('Two-factor turned on'),
  totp_disabled: tr('Two-factor turned off'),
  passkey_added: tr('Passkey added'),
  passkey_removed: tr('Passkey removed'),
  account_activated: tr('Account set up with a link'),
  recovery_codes_made: tr('Recovery codes made'),
  share_created: tr('Share link created'),
  share_updated: tr('Share link changed'),
  share_deleted: tr('Share link deleted'),
  index_rescan: tr('Rescan started'),
  grant_set: tr('Folder access changed'),
  grant_deleted: tr('Folder access removed'),
  group_created: tr('Group created'),
  group_updated: tr('Group changed'),
  group_deleted: tr('Group deleted'),
  copyjob_created: tr('Scheduled copy created'),
  copyjob_updated: tr('Scheduled copy changed'),
  copyjob_deleted: tr('Scheduled copy deleted'),
  copyjob_run: tr('Scheduled copy started'),
  copyjob_check: tr('Scheduled copy checked'),
  edit: tr('File edited'),
  newfile: tr('File created'),
  upload: tr('Uploaded'),
  mkdir: tr('Folder created'),
  rename: tr('Renamed'),
  copy: tr('Copied'),
  move: tr('Moved'),
  delete: tr('Deleted'),
  compress: tr('Compressed'),
  extract: tr('Extracted'),
  restore: tr('Restored from trash'),
  version_restore: tr('Older version restored'),
  trash_purge: tr('Deleted from trash for good'),
  trash_settings: tr('Trash emptying changed'),
  trash_expired: tr('Old trash emptied'),
  'dav.upload': tr('Uploaded (app)'),
  'dav.mkdir': tr('Folder created (app)'),
  'dav.move': tr('Moved (app)'),
  'dav.copy': tr('Copied (app)'),
  'dav.delete': tr('Deleted (app)'),
  'sync.mkdir': tr('Folder created (sync)'),
  'sync.move': tr('Moved (sync)'),
  'sync.delete': tr('Deleted (sync)'),
  'alerts.update': tr('Alert settings changed'),
  'autocheck.set': tr('Disk check schedule changed'),
  'health.check': tr('Disk health checked'),
  'health.selftest': tr('Disk self-test started'),
  'dupes.scan': tr('Duplicate search started'),
  'dupes.trash': tr('Duplicates moved to trash'),
  'similar.scan': tr('Similar photo search started'),
  app_password_created: tr('App connected'),
  app_password_revoked: tr('App disconnected'),
  session_ended: tr('Session ended'),
  people_share_set: tr('Shared with someone'),
  people_share_deleted: tr('Stopped sharing with someone'),
  upload_request_created: tr('Upload request created'),
  upload_request_updated: tr('Upload request changed'),
  upload_request_deleted: tr('Upload request deleted'),
  space_created: tr('Space created'),
  space_renamed: tr('Space renamed'),
  space_deleted: tr('Space deleted'),
}

const actionLabel = (a: string) => ACTION_LABEL[a] ?? a.replace(/[_.]/g, ' ').replace(/^./, (c) => c.toUpperCase())

// An entry's detail, saved as JSON, as people read it: "role: admin, disabled: yes".
function detailText(detail: string): string {
  let v: unknown
  try {
    v = JSON.parse(detail)
  } catch {
    return detail
  }
  const say = (x: unknown): string => {
    if (x === null || x === undefined || x === '') return '—'
    if (typeof x === 'boolean') return x ? tr('yes') : tr('no')
    if (Array.isArray(x)) return x.map(say).join(', ') || '—'
    if (typeof x === 'object') return Object.entries(x).filter(([, y]) => y !== null && y !== '').map(([k, y]) => `${words(k)}: ${say(y)}`).join(', ')
    return String(x)
  }
  // usedBytes, used_bytes → used bytes
  const words = (k: string) => (/[/. ]/.test(k) ? k : k.replace(/_/g, ' ').replace(/([a-z])([A-Z])/g, (_, a, b) => `${a} ${b.toLowerCase()}`))
  return say(v)
}

const RANGES = [
  { label: tr('Any time'), days: 0 },
  { label: tr('Last 24 hours'), days: 1 },
  { label: tr('Last 7 days'), days: 7 },
  { label: tr('Last 30 days'), days: 30 },
]

function Audit() {
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const [user, setUser] = useState('')
  const [action, setAction] = useState('')
  const [disk, setDisk] = useState('')
  const [text, setText] = useState('')
  const [days, setDays] = useState(0)
  const [q, setQ] = useState('')
  const [pages, setPages] = useState<number[]>([0]) // "before" cursors
  const filter: AuditFilter = {
    user: user || undefined,
    action: action || undefined,
    disk: disk || undefined,
    q: q || undefined,
    from: days ? String(Math.floor(Date.now() / 1000 - days * 86400)) : undefined,
  }
  const key = JSON.stringify({ ...filter, from: days })
  const reset = () => setPages([0])
  const results = useQueries({
    queries: pages.map((before) => ({
      queryKey: ['audit', key, before],
      queryFn: () => api.audit({ ...filter, before }),
    })),
  })
  const entries = results.flatMap((r) => r.data?.entries ?? [])
  const last = results[results.length - 1]
  const actions = results[0]?.data?.actions ?? []
  const loading = results.some((r) => r.isLoading)
  const select = 'field'

  return (
    <div className="p-4 xl:px-6">
      <form
        className="mb-4 flex flex-wrap items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          setQ(text.trim())
          reset()
        }}
      >
        <label className="flex max-w-full flex-col gap-1 text-side text-faint">
          {tr('Who')}
          <select className={select} value={user} onChange={(e) => (setUser(e.target.value), reset())}>
            <option value="">{tr('Everyone')}</option>
            {users.data?.map((u) => (
              <option key={u.id} value={u.username}>
                {u.username}
              </option>
            ))}
          </select>
        </label>
        <label className="flex max-w-full flex-col gap-1 text-side text-faint">
          {tr('Action')}
          <select className={select} value={action} onChange={(e) => (setAction(e.target.value), reset())}>
            <option value="">{tr('All actions')}</option>
            {actions.map((a) => (
              <option key={a} value={a}>
                {actionLabel(a)}
              </option>
            ))}
          </select>
        </label>
        <label className="flex max-w-full flex-col gap-1 text-side text-faint">
          {tr('Disk')}
          <select className={select} value={disk} onChange={(e) => (setDisk(e.target.value), reset())}>
            <option value="">{tr('All disks')}</option>
            {disks.data?.map((d) => (
              <option key={d.name} value={d.name}>
                {d.name}
              </option>
            ))}
          </select>
        </label>
        <label className="flex max-w-full flex-col gap-1 text-side text-faint">
          {tr('When')}
          <select className={select} value={days} onChange={(e) => (setDays(Number(e.target.value)), reset())}>
            {RANGES.map((r) => (
              <option key={r.days} value={r.days}>
                {r.label}
              </option>
            ))}
          </select>
        </label>
        <label className="flex min-w-48 flex-1 flex-col gap-1 text-side text-faint">
          {tr('Path or detail contains')}
          <Input value={text} onChange={(e) => setText(e.target.value)} placeholder={tr('e.g. Photos/2024')} />
        </label>
        <Button type="submit">{tr('Filter')}</Button>
        <a href={api.auditCsvUrl(filter)} className="rounded-control px-3 py-2 text-read text-accent hover:bg-lift" download>
          {tr('Export CSV')}
        </a>
      </form>

      {loading && entries.length === 0 ? (
        <Spinner className="m-8" />
      ) : last?.isError && entries.length === 0 ? (
        <LoadError query={last} />
      ) : entries.length === 0 ? (
        <p className="py-8 text-center text-faint">{tr('Nothing matches these filters.')}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-left text-read">
            <thead className="text-side text-faint">
              <tr>
                <th className="py-2 pr-4 font-medium">{tr('When')}</th>
                <th className="py-2 pr-4 font-medium">{tr('Who')}</th>
                <th className="py-2 pr-4 font-medium">{tr('Action')}</th>
                <th className="py-2 font-medium">{tr('Where')}</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((a) => (
                <tr key={a.id} className="border-t border-raised align-top">
                  <td className="py-2 pr-4 whitespace-nowrap text-faint">{formatDate(a.ts)}</td>
                  <td className="py-2 pr-4">{a.user || '—'}</td>
                  <td className={cx('py-2 pr-4', (a.action === 'login_failed' || a.action === 'login_refused_no_2fa') && 'text-warn')}>{actionLabel(a.action)}</td>
                  <td className="py-2 break-all text-soft">
                    {a.disk && `${a.disk}/`}
                    {a.path}
                    {a.detail && a.detail !== 'null' && <span className="block text-side break-normal wrap-anywhere text-faint">{detailText(a.detail)}</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {last?.isError && <LoadError query={last} />}
          {last?.data?.more && (
            <div className="mt-4 text-center">
              <Button disabled={last.isFetching} onClick={() => setPages((p) => [...p, entries[entries.length - 1].id])}>
                {last.isFetching ? tr('Loading…') : tr('Load more')}
              </Button>
            </div>
          )}
        </div>
      )}
    </div>
  )
}

function IndexPanel() {
  const toast = useToast()
  const info = useQuery({
    queryKey: ['index'],
    queryFn: api.indexInfo,
    refetchInterval: (q) => (q.state.data?.disks.some((d) => d.status === 'scanning') ? 2000 : 15000),
  })
  const qc = useQueryClient()
  if (info.isLoading) return <Spinner className="m-8" />
  const d = info.data
  if (!d) return <LoadError query={info} />
  return (
    <div className="mx-auto max-w-4xl space-y-4 p-4 xl:grid xl:max-w-none xl:grid-cols-2 xl:items-start xl:gap-4 xl:space-y-0 xl:px-6">
      <section className="rounded-card bg-raised p-4 text-read">
        <h2 className="mb-1 font-semibold">{tr('Live updates')}</h2>
        {d.watching ? (
          <p className="text-faint">
            {tr('Watching {watchedFolders} folders, so changes made outside Browsy (Samba, rsync…) show up in search within seconds. Every disk is also fully rescanned once a day.', { watchedFolders: d.watchedFolders.toLocaleString(locale) })}
          </p>
        ) : (
          <p className="text-warn">{tr('File watching is not available. Search updates after Browsy’s own changes and in the daily rescan.')}</p>
        )}
        {d.watchLimitReached && (
          <p className="mt-2 text-warn">
            {rich('The system limit on watched folders was reached, so some folders only update in the daily rescan. Raise<code>fs.inotify.max_user_watches</code> on the server (see host setup guide).', { code: (x) => <code className="mx-1 rounded-mark bg-ground px-1">{x}</code> })}
          </p>
        )}
      </section>
      <section className="rounded-card bg-raised p-4 text-read">
        <h2 className="mb-1 font-semibold">{tr('Search inside files')}</h2>
        {!d.content.enabled ? (
          <p className="text-faint">{tr('Turned off (BROWSY_CONTENT_SEARCH=false).')}</p>
        ) : d.content.pending > 0 ? (
          <p className="text-faint">
            {tr('Reading text from {files} text files, PDFs and Office documents: {pending} to go. This runs slowly in the background so the disks stay responsive.', { files: d.content.files.toLocaleString(locale), pending: d.content.pending.toLocaleString(locale) })}
          </p>
        ) : (
          <p className="text-faint">{tr('The text of {files} text files, PDFs and Office documents is searchable.', { files: d.content.files.toLocaleString(locale) })}</p>
        )}
      </section>
      <div className="grid gap-3 sm:grid-cols-2 xl:col-span-full xl:grid-cols-3 2xl:grid-cols-4">
        {d.disks.map((s) => (
          <section key={s.disk} className="rounded-card bg-raised p-4 text-read">
            <div className="mb-2 flex items-center gap-2">
              <h3 className="flex-1 font-semibold">{s.disk}</h3>
              <span
                className={cx(
                  'rounded-mark px-2 py-0.5 text-side',
                  s.status === 'scanning' ? 'bg-wash text-accent' : s.status === 'failed' ? 'bg-bad-wash text-bad' : 'bg-good-wash text-good',
                )}
              >
                {s.status === 'scanning' ? tr('indexing…') : s.status === 'failed' ? tr('failed') : tr('up to date')}
              </span>
            </div>
            <p className="text-faint">
              {`${count(s.files, 'file')} · ${count(s.dirs, 'folder')} · ${formatBytes(s.bytes)}`}
            </p>
            <p className="text-side text-faint">
              {s.status === 'scanning' && s.startedAt ? tr('Started {date}', { date: formatDate(s.startedAt) }) : s.finishedAt ? tr('Last full scan {date}', { date: formatDate(s.finishedAt) }) : tr('Never scanned')}
            </p>
            {s.error && <p className="mt-1 text-side text-bad">{trServer(s.error)}</p>}
            <Button
              className="mt-3"
              disabled={s.status === 'scanning'}
              onClick={async () => {
                try {
                  await api.rescan(s.disk)
                  toast(tr('Rescanning {disk}', { disk: s.disk }))
                  setTimeout(() => qc.invalidateQueries({ queryKey: ['index'] }), 300)
                } catch (e) {
                  toast(errorText(e), 'error')
                }
              }}
            >
              {tr('Rescan now')}
            </Button>
          </section>
        ))}
        {d.disks.length === 0 && <p className="text-read text-faint">{tr('No disk has been indexed yet.')}</p>}
      </div>
    </div>
  )
}

function AlertsPanel() {
  const q = useQuery({ queryKey: ['alerts'], queryFn: api.alerts })
  if (q.isLoading) return <Spinner className="m-8" />
  if (!q.data) return <LoadError query={q} />
  return <AlertsForm initial={q.data} />
}

// Secret fields start empty: leaving one empty keeps the saved value.
function AlertsForm({ initial }: { initial: AlertSettings }) {
  const qc = useQueryClient()
  const toast = useToast()
  const blank = (from: AlertSettings): AlertSettings => ({ ...from, ntfyToken: '', telegramToken: '', smtpPass: '' })
  const [s, setS] = useState(() => blank(initial))
  const [saved, setSaved] = useState(s)
  const dirty = (Object.keys(s) as (keyof AlertSettings)[]).some((k) => s[k] !== saved[k])
  // Number boxes hold text: emptied to type another number, they'd say 0.
  const [numbers, setNumbers] = useState<Record<string, string>>({})
  useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])
  const [busy, setBusy] = useState<'' | 'save' | 'test'>('')
  const set = <K extends keyof AlertSettings>(k: K, v: AlertSettings[K]) => setS((p) => ({ ...p, [k]: v }))
  const text = (k: keyof AlertSettings, label: string, placeholder = '', type = 'text') => (
    <Field label={label}>
      <Input type={type} value={String(s[k] ?? '')} placeholder={placeholder} autoComplete="off" onChange={(e) => set(k, e.target.value as never)} />
    </Field>
  )
  const secret = (k: 'ntfyToken' | 'telegramToken' | 'smtpPass', label: string) => {
    const isSet = initial[`${k}Set` as 'ntfyTokenSet']
    return (
      <Field label={label}>
        <Input
          type="password"
          value={s[k] === '-' ? '' : (s[k] ?? '')}
          placeholder={s[k] === '-' ? tr('Removed when you save') : isSet ? tr('Saved (leave empty to keep)') : ''}
          autoComplete="new-password"
          onChange={(e) => set(k, e.target.value)}
        />
        {isSet && (
          // "-" tells the server to forget it.
          <button type="button" className="mt-1 text-side text-accent hover:underline" onClick={() => set(k, s[k] === '-' ? '' : '-')}>
            {s[k] === '-' ? tr('Keep it') : tr('Remove the saved one')}
          </button>
        )}
      </Field>
    )
  }
  const num = (k: 'tempWarn' | 'usageWarn' | 'usageCrit' | 'smtpPort', label: string, max: number) => (
    <Field label={label}>
      <Input
        type="number"
        inputMode="numeric"
        min={1}
        max={max}
        required
        value={numbers[k] ?? s[k]}
        onChange={(e) => {
          setNumbers((n) => ({ ...n, [k]: e.target.value }))
          if (Number(e.target.value) > 0) set(k, Number(e.target.value))
        }}
      />
    </Field>
  )
  const run = async (kind: 'save' | 'test') => {
    setBusy(kind)
    try {
      if (kind === 'save') {
        const now = await api.saveAlerts(s)
        qc.setQueryData(['alerts'], now)
        setS(blank(now))
        setSaved(blank(now))
        setNumbers({})
        toast(tr('Alert settings saved'))
      } else {
        const r = await api.testAlerts(s)
        toast(tr('Test alert sent by {sent}', { sent: r.sent.join(', ') }))
      }
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy('')
    }
  }
  const upsideDown = s.usageCrit < s.usageWarn
  const box = 'space-y-3 rounded-card border border-lift bg-raised p-4'
  return (
    <form
      className="mx-auto max-w-3xl space-y-4 p-4 xl:grid xl:max-w-none xl:grid-cols-2 xl:items-start xl:gap-4 xl:space-y-0 xl:px-6"
      onSubmit={(e) => {
        e.preventDefault()
        run('save')
      }}
    >
      <p className="text-read text-faint xl:col-span-full">
        {tr('Browsy checks the disks every hour and sends an alert when a disk starts failing, runs hot, fills up or disconnects, and again when it recovers. Set up at least one channel.')}
      </p>
      <section className={box}>
        <h2 className="font-semibold">{tr('ntfy (phone push)')}</h2>
        <p className="text-side text-faint">
          {tr('Install the ntfy app, subscribe to a hard-to-guess topic, and paste its URL. Works with ntfy.sh or your own server.')}
        </p>
        {text('ntfyUrl', tr('Topic URL'), 'https://ntfy.sh/browsy-…')}
        {secret('ntfyToken', tr('Access token (optional)'))}
      </section>
      <section className={box}>
        <h2 className="font-semibold">{tr('Telegram')}</h2>
        <p className="text-side text-faint">{tr('Create a bot with @BotFather, send it a message, then use your chat ID.')}</p>
        <div className="grid gap-3 sm:grid-cols-2">
          {secret('telegramToken', tr('Bot token'))}
          {text('telegramChat', tr('Chat ID'))}
        </div>
      </section>
      <section className={box}>
        <h2 className="font-semibold">{tr('Email')}</h2>
        <div className="grid gap-3 sm:grid-cols-2">
          {text('smtpHost', tr('SMTP server'), 'smtp.gmail.com')}
          {num('smtpPort', tr('Port (587 or 465)'), 65535)}
          {text('smtpUser', tr('User name'))}
          {secret('smtpPass', tr('Password or app password'))}
          {text('mailFrom', tr('From (optional)'))}
          {text('mailTo', tr('Send to (comma-separated)'))}
        </div>
      </section>
      <section className={box}>
        <h2 className="font-semibold">{tr('Thresholds')}</h2>
        <div className="grid gap-3 sm:grid-cols-3">
          {num('usageWarn', tr('Warn when full (%)'), 100)}
          {num('usageCrit', tr('Critical when full (%)'), 100)}
          {num('tempWarn', tr('Too hot from (°C)'), 120)}
        </div>
        {upsideDown && (
          <p className="text-read text-warn" role="alert">
            {tr('Critical must be at least as full as the warning.')}
          </p>
        )}
      </section>
      <div className="flex flex-wrap gap-2 xl:col-span-full">
        <Button type="submit" variant="primary" busy={busy === 'save'} disabled={upsideDown}>
          {tr('Save')}
        </Button>
        <Button type="button" busy={busy === 'test'} onClick={() => run('test')}>
          {tr('Send a test alert')}
        </Button>
        {dirty && <span className="self-center text-side text-warn">{tr('Not saved yet')}</span>}
        {initial.channels && initial.channels.length > 0 && <span className="self-center text-side text-faint">{tr('Active: {channels}', { channels: initial.channels.join(', ') })}</span>}
      </div>
    </form>
  )
}

const accessText = { none: tr('No access'), read: tr('Read'), write: tr('Read & write') } as const

function GrantList({ grants, who, title }: { grants: Grant[]; who: { userId?: number; groupId?: number }; title: string }) {
  const qc = useQueryClient()
  const toast = useToast()
  const act = async (fn: () => Promise<unknown>, done: () => void) => {
    try {
      await fn()
      done()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['users'] })
    qc.invalidateQueries({ queryKey: ['groups'] })
  }
  const remove = (g: Grant) =>
    act(
      () => api.deleteGrant(g.id),
      () =>
        toast(
          tr('Removed: {disk}/{path}', { disk: g.disk, path: g.path }),
          'info',
          // One a person shared would come back as set by an admin.
          g.sharedBy ? undefined : { label: tr('Undo'), run: () => void act(() => api.setGrant(who, g.disk, g.path, g.access), () => toast(tr('Access is back'))) },
        ),
    )
  return (
    <div className="mb-3">
      <p className="mb-1 text-side text-faint font-medium">{title}</p>
      <ul className="space-y-1">
        {grants.map((g) => (
          <li key={g.id} className="flex items-center gap-2 rounded-control bg-ground py-1 pr-1 pl-3 text-read">
            <Link to={filesUrl(g.disk, g.path)} className="min-w-0 flex-1 truncate hover:underline">
              {g.disk}/{g.path}
            </Link>
            {g.sharedBy && <span className="shrink-0 text-side text-faint">{tr('shared by {sharedBy}', { sharedBy: g.sharedBy })}</span>}
            <span className={cx('shrink-0 rounded-mark px-2 py-0.5 text-side', g.access === 'none' ? 'bg-lift text-faint' : g.access === 'read' ? 'bg-wash text-accent' : 'bg-good-wash text-good')}>
              {accessText[g.access]}
            </span>
            <button onClick={() => remove(g)} aria-label={tr('Remove access setting on {disk}/{path}', { disk: g.disk, path: g.path })} className="rounded-mark p-1.5 text-faint hover:bg-lift hover:text-soft">
              <X className="h-4 w-4" />
            </button>
          </li>
        ))}
      </ul>
    </div>
  )
}

function NewGroupButton() {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  return (
    <Button
      variant="primary"
      onClick={async () => {
        const name = await dialogs.prompt({ title: tr('New group'), label: tr('Name (for example “Family” or “Kids”)'), confirm: tr('Create') })
        if (!name?.trim()) return
        try {
          await api.createGroup(name.trim())
          toast(tr('Created {name}. Add people, then give it disks or folders.', { name: name.trim() }))
        } catch (e) {
          toast(errorText(e), 'error')
        }
        qc.invalidateQueries({ queryKey: ['groups'] })
      }}
    >
      <Plus className="h-4 w-4" /> {tr('New group')}
    </Button>
  )
}

function Groups() {
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups })
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  if (groups.isLoading || users.isLoading || disks.isLoading) return <Spinner className="m-8" />
  if (!groups.data) return <LoadError query={groups} />
  return (
    <div className="mx-auto max-w-4xl space-y-3 p-4 xl:max-w-none xl:columns-2 xl:gap-4 xl:space-y-0 xl:px-6 min-[1800px]:columns-3 xl:[&>*]:mb-4 xl:[&>*]:break-inside-avoid">
      <p className="text-read text-faint xl:[column-span:all]">
        {tr('Groups give the same access to several people at once. A person’s own setting on a folder wins over their groups’; between groups, the most access wins.')}
      </p>
      {groups.data?.length === 0 && <p className="rounded-card border xl:[column-span:all] xl:col-span-full border-dashed border-edge p-6 text-center text-faint">{tr('No groups yet.')}</p>}
      {groups.data?.map((g) => (
        <GroupCard key={g.id} group={g} users={users.data ?? []} diskNames={(disks.data ?? []).map((d) => d.name)} />
      ))}
    </div>
  )
}

function GroupCard({ group, users, diskNames }: { group: Group; users: AdminUser[]; diskNames: string[] }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn()
      toast(ok)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['groups'] })
    qc.invalidateQueries({ queryKey: ['users'] })
  }
  const members = new Set(group.members)
  const toggle = (u: AdminUser) => {
    const next = members.has(u.id) ? group.members.filter((id) => id !== u.id) : [...group.members, u.id]
    act(() => api.updateGroup(group.id, { members: next }), members.has(u.id) ? tr('{username} left {name}', { username: u.username, name: group.name }) : tr('{username} joined {name}', { username: u.username, name: group.name }))
  }
  const diskAccess = (d: string) => group.grants.find((g) => g.disk === d && g.path === '')?.access
  const folders = group.grants.filter((g) => g.path !== '')
  const regular = users.filter((u) => u.role !== 'admin')
  const [limiting, setLimiting] = useState(false)

  return (
    <section className="@container rounded-card bg-raised p-4">
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <UsersIcon className="h-5 w-5 text-accent" />
        <h2 className="font-semibold">{group.name}</h2>
        <span className="text-side text-faint">
          {group.members.length} {trn(group.members.length, 'person', 'people')}
        </span>
        <span className="flex-1" />
        <Button
          onClick={async () => {
            const name = await dialogs.prompt({ title: tr('Rename {name}', { name: group.name }), label: tr('Name'), value: group.name, confirm: tr('Rename') })
            if (name?.trim() && name.trim() !== group.name) act(() => api.updateGroup(group.id, { name: name.trim() }), tr('Renamed'))
          }}
        >
          {tr('Rename')}
        </Button>
        <Button
          variant="danger"
          onClick={async () => {
            const ok = await dialogs.confirm({
              title: tr('Delete {name}?', { name: group.name }),
              message: tr('Its members lose the access the group gave them. Files are not touched.'),
              confirm: tr('Delete group'),
              danger: true,
            })
            if (ok) act(() => api.deleteGroup(group.id), tr('Group deleted'))
          }}
        >
          {tr('Delete')}
        </Button>
      </div>

      <p className="mb-1 text-side text-faint font-medium">{tr('Members')}</p>
      <div className="mb-4 flex flex-wrap gap-2">
        {regular.map((u) => (
          <Chip key={u.id} on={members.has(u.id)} onClick={() => toggle(u)}>
            {u.username}
          </Chip>
        ))}
        {regular.length === 0 && <span className="text-read text-faint">{tr('No regular users yet (admins don’t need groups).')}</span>}
      </div>

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <p className="text-side text-faint font-medium">{tr('Limits for members')}</p>
        <button type="button" className="text-side text-accent hover:underline" onClick={() => setLimiting(true)}>
          {Object.keys(group.limits).length ? tr('Change') : tr('Set')}
        </button>
        <LimitsSummary eff={withDefaults(group.limits)} className="w-full" />
        {Object.keys(group.limits).length === 0 && <p className="w-full text-side text-faint">{tr('None. Limits set here apply to members unless set on the person.')}</p>}
      </div>
      {limiting && (
        <LimitsDialog
          title={tr('Limits for members of {name}', { name: group.name })}
          group
          limits={group.limits}
          intro={
            <p className="text-side text-faint">
              {tr('Defaults for everyone in {name}. A limit set on a person wins; someone in several groups gets the most generous value. Admins are not limited by groups.', { name: group.name })}
            </p>
          }
          onSave={async (limits) => {
            await api.updateGroup(group.id, { limits })
            qc.invalidateQueries({ queryKey: ['groups'] })
            qc.invalidateQueries({ queryKey: ['users'] })
            toast(tr('Limits for {name} saved', { name: group.name }))
          }}
          onClose={() => setLimiting(false)}
        />
      )}

      <p className="mb-1 text-side text-faint font-medium">{tr('Whole disks')}</p>
      <div className="mb-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-1 xl:@xl:grid-cols-2">
        {diskNames.map((d) => {
          const cur = diskAccess(d) ?? 'inherit'
          return (
            <div key={d} className="flex items-center justify-between gap-2 rounded-control bg-ground px-3 py-2">
              <span className="truncate text-read">{d}</span>
              <Choice small label={tr('Access of {name} to {x}', { name: group.name, x: d })} value={cur} onChange={(a) => act(() => api.setGrant({ groupId: group.id }, d, '', a), `${group.name}: ${d} → ${a === 'inherit' ? tr('not set') : accessText[a]}`)} options={[['inherit', tr('Not set')], ['read', accessText.read], ['write', accessText.write]]} />
            </div>
          )
        })}
      </div>
      {folders.length > 0 && <GrantList grants={folders} who={{ groupId: group.id }} title={tr('Folders')} />}
      <p className="text-side text-faint">{tr('For single folders, open the folder in Files and use “Who can use this folder”.')}</p>
    </section>
  )
}
