import { useEffect, useState } from 'react'
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link2, Mail, Plus, UserPlus, Users as UsersIcon, X } from 'lucide-react'
import { api, type Access, type AccountLink, type AdminUser, type AlertSettings, type AuditFilter, type Clients, type Grant, type Group, type User } from '../api'
import Avatar, { AvatarEditor } from '../components/Avatar'
import { QuotaInput, SpaceBar } from '../components/Space'
import { LimitsDialog, LimitsSummary, withDefaults } from '../components/Limits'
import { LinkDialog, useCanMail } from '../components/AccountLinks'
import { filesUrl } from './Browser'
import { Link, useSearchParams } from 'react-router'
import CopyJobs from '../components/CopyJobs'
import Spaces from '../components/Spaces'
import { formatBytes, formatDate } from '../lib/format'
import PageHeader from '../components/PageHeader'
import { Button, Field, Input, LoadError, Modal, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'

const TABS = { users: 'Users & access', groups: 'Groups', spaces: 'Spaces', copies: 'Scheduled copies', index: 'Indexing', alerts: 'Alerts', audit: 'Activity log' }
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
      <PageHeader title="Admin">
        {tab === 'users' && (
          <Button variant="primary" onClick={() => setAdding(true)}>
            <UserPlus className="h-4 w-4" /> Add user
          </Button>
        )}
        {tab === 'groups' && <NewGroupButton />}
      </PageHeader>
      <div className="flex gap-1 overflow-x-auto border-b border-slate-800 px-4 [scrollbar-width:none]">
        {(Object.keys(TABS) as Tab[]).map((t) => (
          <button
            key={t}
            ref={t === tab ? (el) => el?.scrollIntoView({ block: 'nearest', inline: 'nearest' }) : undefined}
            aria-current={t === tab ? 'page' : undefined}
            onClick={() => t !== tab && setSearch(t === 'users' ? {} : { tab: t })}
            className={cx('shrink-0 border-b-2 px-3 py-2 text-sm', tab === t ? 'border-sky-500 text-slate-50' : 'border-transparent text-slate-400')}
          >
            {TABS[t]}
          </button>
        ))}
      </div>
      {tab === 'users' ? <Users me={me} /> : tab === 'groups' ? <Groups /> : tab === 'spaces' ? <Spaces /> : tab === 'copies' ? <CopyJobs /> : tab === 'index' ? <IndexPanel /> : tab === 'audit' ? <Audit /> : null}
      {(tab === 'alerts' || alertsSeen) && (
        <div className={tab === 'alerts' ? undefined : 'hidden'}>
          <AlertsPanel />
        </div>
      )}
      {adding && <AddUser onClose={() => setAdding(false)} />}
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
      {users.data?.map((u) => (
        <UserCard key={u.id} user={u} isMe={u.id === me.id} diskNames={(disks.data ?? []).map((d) => d.name)} />
      ))}
    </div>
  )
}

function UserCard({ user, isMe, diskNames }: { user: AdminUser; isMe: boolean; diskNames: string[] }) {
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
    act(() => api.setPermissions(user.id, { [disk]: access }), `${user.username}: ${disk} → ${access === 'none' ? 'no access' : access}`)
  // Changes to what someone can do ask first: one stray tap is enough otherwise.
  const ask = async (title: string, message: string, confirm: string, danger: boolean, fn: () => Promise<unknown>, ok: string) => {
    if (await dialogs.confirm({ title, message, confirm, danger })) void act(fn, ok)
  }
  const [picture, setPicture] = useState(false)
  const [limiting, setLimiting] = useState(false)
  const [shown, setShown] = useState<AccountLink | null>(null)
  const makeLink = async (kind: 'invite' | 'reset') => {
    try {
      setShown(await api.userLink(user.id, kind, false))
      qc.invalidateQueries({ queryKey: ['users'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  return (
    <section className={cx('@container rounded-xl border border-slate-800 bg-slate-900 p-4', user.disabled && 'opacity-60')}>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <button type="button" className="rounded-full" onClick={() => setPicture(true)} aria-label={`Change ${user.username}’s picture`} title="Change picture">
          <Avatar id={user.id} name={user.username} version={user.avatar} size={36} />
        </button>
        <h2 className="font-semibold">{user.username}</h2>
        <span className={cx('rounded px-2 py-0.5 text-xs', user.role === 'admin' ? 'bg-amber-900 text-amber-200' : 'bg-slate-800 text-slate-300')}>
          {user.role}
        </span>
        {user.totpEnabled && <span className="rounded bg-emerald-900 px-2 py-0.5 text-xs text-emerald-200">2-step on</span>}
        {user.disabled && <span className="rounded bg-red-900 px-2 py-0.5 text-xs text-red-200">disabled</span>}
        {user.pending && <span className="rounded bg-sky-900 px-2 py-0.5 text-xs text-sky-200">invited</span>}
        {isMe && <span className="text-xs text-slate-500">(you)</span>}
        <span className="flex-1" />
        <span className="text-xs text-slate-500">since {formatDate(user.createdAt)}</span>
      </div>
      {(user.groups.length > 0 || user.home) && (
        <p className="-mt-1 mb-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-slate-400">
          {user.groups.length > 0 && (
            <span className="flex items-center gap-1">
              <UsersIcon className="h-3.5 w-3.5" /> {user.groups.join(', ')}
            </span>
          )}
          {user.home && (
            <Link to={filesUrl(user.home.split('/')[0], user.home.split('/').slice(1).join('/'))} className="text-sky-400 hover:underline">
              Home folder: {user.home}
            </Link>
          )}
        </p>
      )}

      <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
        <span className="flex items-center gap-1.5 text-slate-300">
          <Mail className="h-3.5 w-3.5 text-slate-500" />
          {user.email || <span className="text-slate-500">No email</span>}
        </span>
        <button
          type="button"
          className="text-xs text-sky-400 hover:underline"
          onClick={async () => {
            const v = await dialogs.prompt({ title: `Email for ${user.username}`, label: 'Email address (empty for none)', value: user.email, confirm: 'Save', optional: true })
            if (v !== null) act(() => api.updateUser(user.id, { email: v.trim() }), v.trim() ? 'Email saved' : 'Email removed')
          }}
        >
          Change
        </button>
      </div>
      <div className="mb-3 space-y-2">
        <div className="flex items-end gap-3">
          {user.home ? <SpaceBar className="flex-1" compact space={{ used: user.used ?? 0, limit: user.effective.quota }} /> : <span className="flex-1" />}
          <button type="button" className="shrink-0 text-xs text-sky-400 hover:underline" onClick={() => setLimiting(true)}>
            Limits…
          </button>
        </div>
        <LimitsSummary eff={user.effective} skip={user.home ? ['quota'] : []} />
        {user.expiresAt > 0 && user.role !== 'admin' && (
          <p className={cx('text-xs', user.expiresAt * 1000 < Date.now() ? 'text-red-300' : 'text-slate-400')}>
            {user.expiresAt * 1000 < Date.now() ? 'Account ended' : 'Account ends'} {formatDate(new Date(user.expiresAt * 1000).toISOString())}
          </p>
        )}
      </div>
      {user.pending && (
        <div className="mb-3 flex flex-wrap items-center gap-2 rounded-lg bg-sky-950/40 px-3 py-2 text-sm">
          <Link2 className="h-4 w-4 text-sky-400" />
          <span className="flex-1 text-slate-300">
            {user.link
              ? `Invite link ${user.link.emailedTo ? `emailed to ${user.link.emailedTo}` : 'made'}, until ${formatDate(user.link.expiresAt)}. They haven’t chosen a password yet.`
              : 'Their invite link has expired or was revoked: they can’t log in until they get a new one.'}
          </span>
          <Button onClick={() => makeLink('invite')}>New invite link</Button>
          {user.link && (
            <Button variant="ghost" onClick={() => act(() => api.revokeUserLink(user.id), 'Invite link revoked')}>
              Revoke
            </Button>
          )}
        </div>
      )}
      {!user.pending && user.link && (
        <p className="mb-3 flex flex-wrap items-center gap-2 text-xs text-slate-400">
          Password reset link {user.link.emailedTo ? `emailed to ${user.link.emailedTo}` : 'made'}, until {formatDate(user.link.expiresAt)}.
          <button type="button" className="text-sky-400 hover:underline" onClick={() => act(() => api.revokeUserLink(user.id), 'Reset link revoked')}>
            Revoke
          </button>
        </p>
      )}
      {picture && (
        <AvatarEditor
          title={`Picture for ${user.username}`}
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
        <p className="mb-3 text-sm text-slate-400">Admins can read and write every disk.</p>
      ) : (
        <div className="mb-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-1 xl:@xl:grid-cols-2">
          {diskNames.map((d) => {
            const cur = user.permissions[d] ?? 'none'
            return (
              <div key={d} className="flex items-center justify-between gap-2 rounded-lg bg-slate-950 px-3 py-2">
                <span className="truncate text-sm">{d}</span>
                <div className="flex rounded-lg border border-slate-700 text-xs">
                  {(['none', 'read', 'write'] as const).map((a) => (
                    <button
                      key={a}
                      aria-pressed={cur === a}
                      onClick={() => cur !== a && setAccess(d, a)}
                      className={cx('px-2.5 py-1.5 first:rounded-l-lg last:rounded-r-lg', cur === a ? 'bg-sky-700 text-white' : 'text-slate-400 hover:bg-slate-800')}
                    >
                      {a === 'none' ? (user.groups.length ? 'Not set' : 'No access') : a === 'read' ? 'Read' : 'Read & write'}
                    </button>
                  ))}
                </div>
              </div>
            )
          })}
          {diskNames.length === 0 && <p className="text-sm text-slate-500">No disks found.</p>}
        </div>
      )}
      {user.role !== 'admin' && user.folders.length > 0 && <GrantList grants={user.folders} who={{ userId: user.id }} title="Folders set for them" />}
      {user.role !== 'admin' && (
        <div className="mb-3 flex flex-wrap items-center gap-2 text-sm">
          <span className="text-slate-300">Can use</span>
          <div className="flex rounded-lg border border-slate-700 text-xs" role="group" aria-label={`What ${user.username} can use`}>
            {(
              [
                ['all', 'Web app and apps'],
                ['web', 'Web app only'],
                ['apps', 'Apps only'],
              ] as const
            ).map(([c, label]) => (
              <button
                key={c}
                aria-pressed={user.clients === c}
                onClick={() => user.clients !== c && act(() => api.updateUser(user.id, { clients: c }), `${user.username}: ${label.toLowerCase()}`)}
                className={cx('px-2.5 py-1.5 first:rounded-l-lg last:rounded-r-lg', user.clients === c ? 'bg-sky-700 text-white' : 'text-slate-400 hover:bg-slate-800')}
              >
                {label}
              </button>
            ))}
          </div>
          <span className="w-full text-xs text-slate-500">
            Apps: the Nextcloud apps, the network drive and desktop sync. With apps only, the web app just lets them manage their account and approve an app’s login.
          </span>
        </div>
      )}
      {user.role !== 'admin' && (
        <p className="mb-3 text-xs text-slate-500">
          Whole disks here; for single folders, open the folder in Files and use “Who can use this folder”.{user.groups.length > 0 && ' Their groups can give more access.'}
        </p>
      )}

      {!isMe && (
        <div className="flex flex-wrap gap-2">
          <Button
            onClick={() =>
              user.role === 'admin'
                ? ask(`Make ${user.username} a regular user?`, 'They keep only the disks and folders set for them or their groups, and can no longer manage Browsy.', 'Make regular user', true, () => api.updateUser(user.id, { role: 'user' }), 'Made regular user')
                : ask(`Make ${user.username} an admin?`, 'Admins can read and change every file on every disk, and manage everyone’s accounts, yours included.', 'Make admin', true, () => api.updateUser(user.id, { role: 'admin' }), 'Made admin')
            }
          >
            {user.role === 'admin' ? 'Make regular user' : 'Make admin'}
          </Button>
          {!user.pending && <Button onClick={() => makeLink('reset')}>Password reset link</Button>}
          <Button
            onClick={async () => {
              const pw = await dialogs.prompt({ title: `New password for ${user.username}`, label: 'Password (at least 8 characters)', confirm: 'Set password', minLength: 8 })
              if (pw) act(() => api.updateUser(user.id, { password: pw }), 'Password changed; their sessions were ended')
            }}
          >
            Set password
          </Button>
          {user.totpEnabled && <Button
              onClick={() =>
                ask(
                  `Remove ${user.username}’s two-step login?`,
                  'Their password alone will be enough to log in, until they set it up again. Only do this when they ask you themselves, for example after losing their phone.',
                  'Remove',
                  true,
                  () => api.updateUser(user.id, { resetTotp: true }),
                  'Two-step verification removed',
                )
              }
            >Remove 2-step</Button>}
          <Button
            onClick={() =>
              user.disabled
                ? act(() => api.updateUser(user.id, { disabled: false }), 'Enabled')
                : ask(`Disable ${user.username}?`, 'They are logged out and can’t log in, in the web app or the apps, until you enable them again. Their files stay.', 'Disable', true, () => api.updateUser(user.id, { disabled: true }), 'Disabled')
            }
          >
            {user.disabled ? 'Enable' : 'Disable'}
          </Button>
          <Button
            variant="danger"
            onClick={async () => {
              const ok = await dialogs.confirm({
                title: `Delete ${user.username}?`,
                message: 'Their account and permissions are removed. Files are not touched.',
                confirm: 'Delete user',
                danger: true,
              })
              if (ok) act(() => api.deleteUser(user.id), 'User deleted')
            }}
          >
            Delete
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
    <div className="rounded-lg bg-slate-950 p-3">
      <label className="flex flex-wrap items-center gap-2 text-sm text-slate-200">
        <span className="flex-1">Account ends after</span>
        <input type="date" value={value} onChange={(e) => onChange(e.target.value)} className="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1 text-sm" />
        {value && (
          <button type="button" className="text-xs text-sky-400 hover:underline" onClick={() => onChange('')}>
            Never
          </button>
        )}
      </label>
      <p className="mt-1 text-xs text-slate-500">After this day they can’t log in, and their apps and share links stop. Their files stay. Change the date to let them back.</p>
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
      title={`Limits for ${user.username}`}
      limits={user.limits}
      eff={user.effective}
      admin={admin}
      grouped={user.groups.length > 0}
      intro={
        <>
          {user.home && <SpaceBar space={{ used: user.used ?? 0, limit: user.effective.quota }} />}
          <p className="text-xs text-slate-400">
            {admin
              ? 'Limits set here apply to this admin only.'
              : user.groups.length
                ? `What you set here wins over their groups (${user.groups.join(', ')}). Not set: the most generous of their groups’ values applies.`
                : 'Not set: no limit. You can also set defaults on a group.'}
          </p>
        </>
      }
      extra={!admin && <EndDate value={end} onChange={setEnd} />}
      onSave={async (limits) => {
        const expiresAt = endOfDay(end)
        await api.updateUser(user.id, { limits, ...(expiresAt !== user.expiresAt ? { expiresAt } : {}) })
        qc.invalidateQueries({ queryKey: ['users'] })
        toast(`Limits for ${user.username} saved`)
      }}
      onClose={onClose}
    />
  )
}

function AddUser({ onClose }: { onClose: () => void }) {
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
  const [clients, setClients] = useState<Clients>('all')
  const [role, setRole] = useState<'user' | 'admin'>('user')
  const [busy, setBusy] = useState(false)
  const [made, setMade] = useState<{ id: number; link: AccountLink } | null>(null)
  const toDisks = role === 'admin' ? '' : ' Now choose which disks they can use.'
  if (made)
    return (
      <LinkDialog
        user={{ id: made.id, username, email: email.trim() }}
        link={made.link}
        onClose={() => {
          toast(`Added ${username}.${toDisks}`)
          onClose()
        }}
      />
    )
  const willSend = how === 'invite' && canMail && send && email.trim() !== ''
  const seg = (on: boolean) => cx('flex-1 rounded-lg border px-3 py-2 text-sm', on ? 'border-sky-500 bg-sky-950' : 'border-slate-700')
  return (
    <Modal title="Add user" onClose={onClose} dirty={!!(username || email || password)}>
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
              clients,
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
            toast(`Added ${username}.${toDisks}`)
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
            <Field label="Username">
              <Input value={username} onChange={(e) => setUsername(e.target.value)} autoCapitalize="off" autoFocus required />
            </Field>
            <div>
              <span className="mb-1 block text-sm text-slate-300">Their password</span>
              <div className="flex gap-2" role="group" aria-label="How they get their password">
                <button type="button" onClick={() => setHow('invite')} className={seg(how === 'invite')} aria-pressed={how === 'invite'}>
                  They choose it (invite link)
                </button>
                <button type="button" onClick={() => setHow('password')} className={seg(how === 'password')} aria-pressed={how === 'password'}>
                  I set it now
                </button>
              </div>
            </div>
            {how === 'password' && (
              <Field label="Password (at least 8 characters)">
                <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" minLength={8} required />
              </Field>
            )}
            <Field label={how === 'invite' ? 'Email (optional: to send the invite, and for password resets)' : 'Email (optional, for password resets)'}>
              <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="name@example.com" />
            </Field>
            {how === 'invite' &&
              (canMail ? (
                <label className="flex items-center gap-2 text-sm">
                  <input type="checkbox" className="h-4 w-4" checked={send} onChange={(e) => setSend(e.target.checked)} disabled={!email.trim()} />
                  Email the invite {email.trim() ? `to ${email.trim()}` : '(add their address)'}
                </label>
              ) : (
                <p className="text-xs text-slate-400">You’ll get a link (and a QR code) to send them. To email it instead, <Link to="/admin?tab=alerts" onClick={onClose} className="text-sky-400 hover:underline">set up email under Alerts</Link>.</p>
              ))}
          </div>
          <div className="space-y-3">
            <Field label="Space limit for their own files">
              <QuotaInput value={0} onChange={setQuota} />
            </Field>
            <p className="-mt-1 text-xs text-slate-500">Other limits (largest file, speed, sharing) are on their card once added, or as defaults on a group.</p>
            <div>
              <span className="mb-1 block text-sm text-slate-300">Role</span>
              <div className="flex gap-2">
                {(['user', 'admin'] as const).map((r) => (
                  <button key={r} type="button" onClick={() => setRole(r)} className={seg(role === r)} aria-pressed={role === r}>
                    {r === 'user' ? 'Regular user' : 'Admin'}
                  </button>
                ))}
              </div>
            </div>
            {role === 'user' && (
              <div>
                <span className="mb-1 block text-sm text-slate-300">Can use</span>
                <div className="flex gap-2">
                  {(
                    [
                      ['all', 'Web and apps'],
                      ['web', 'Web only'],
                      ['apps', 'Apps only'],
                    ] as const
                  ).map(([c, label]) => (
                    <button key={c} type="button" onClick={() => setClients(c)} className={seg(clients === c)} aria-pressed={clients === c}>
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            )}
            {role === 'user' && <EndDate value={end} onChange={setEnd} />}
          </div>
        </div>
        <div className="flex justify-end gap-2 pt-2">
          <Button type="button" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            {how === 'invite' ? (willSend ? 'Create and email invite' : 'Create and get link') : 'Create'}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

const ACTION_LABEL: Record<string, string> = {
  book_details_changed: 'Changed book details',
  book_mailed: 'Sent a book by e-mail',
  book_details_reset: 'Went back to a book’s own details',
  books_settings_changed: 'Changed the Books settings',
  books_folder_added: 'Added a library folder (Books)',
  book_details_written: 'Wrote a book’s details to the disk',
  book_duplicate_trashed: 'Moved a duplicate book to the trash',
  music_edited: 'Corrected details of songs',
  music_written: 'Wrote a song’s details inside its file',
  music_copy_trashed: 'Moved a duplicate song to the trash',
  music_lyrics: 'Saved a song’s lyrics',
  books_joined: 'Joined files into one book',
  books_tidied: 'Put a book file in its place',
  books_folder_removed: 'Removed a library folder (Books)',
  login: 'Logged in',
  login_failed: 'Failed login',
  login_refused_no_2fa: 'Login refused (no two-step login)',
  setup: 'First setup',
  user_created: 'User created',
  user_updated: 'User changed',
  user_deleted: 'User deleted',
  account_link: 'Invite or reset link made',
  account_link_used: 'Password chosen with a link',
  password_reset_asked: 'Password reset asked for',
  avatar_set: 'Picture changed',
  email_changed: 'Email changed',
  permissions_set: 'Disk access changed',
  password_changed: 'Password changed',
  totp_enabled: 'Two-factor turned on',
  totp_disabled: 'Two-factor turned off',
  passkey_added: 'Passkey added',
  passkey_removed: 'Passkey removed',
  share_created: 'Share link created',
  share_updated: 'Share link changed',
  share_deleted: 'Share link deleted',
  index_rescan: 'Rescan started',
  grant_set: 'Folder access changed',
  grant_deleted: 'Folder access removed',
  group_created: 'Group created',
  group_updated: 'Group changed',
  group_deleted: 'Group deleted',
  copyjob_created: 'Scheduled copy created',
  copyjob_updated: 'Scheduled copy changed',
  copyjob_deleted: 'Scheduled copy deleted',
  copyjob_run: 'Scheduled copy started',
  copyjob_check: 'Scheduled copy checked',
  edit: 'File edited',
  newfile: 'File created',
  upload: 'Uploaded',
  mkdir: 'Folder created',
  rename: 'Renamed',
  copy: 'Copied',
  move: 'Moved',
  delete: 'Deleted',
  compress: 'Compressed',
  extract: 'Extracted',
  restore: 'Restored from trash',
  version_restore: 'Older version restored',
  trash_purge: 'Deleted from trash for good',
  trash_settings: 'Trash emptying changed',
  trash_expired: 'Old trash emptied',
  'dav.upload': 'Uploaded (app)',
  'dav.mkdir': 'Folder created (app)',
  'dav.move': 'Moved (app)',
  'dav.copy': 'Copied (app)',
  'dav.delete': 'Deleted (app)',
  'sync.mkdir': 'Folder created (sync)',
  'sync.move': 'Moved (sync)',
  'sync.delete': 'Deleted (sync)',
  'alerts.update': 'Alert settings changed',
  'autocheck.set': 'Disk check schedule changed',
  'health.check': 'Disk health checked',
  'health.selftest': 'Disk self-test started',
  'dupes.scan': 'Duplicate search started',
  'dupes.trash': 'Duplicates moved to trash',
  'similar.scan': 'Similar photo search started',
  app_password_created: 'App connected',
  app_password_revoked: 'App disconnected',
  session_ended: 'Session ended',
  people_share_set: 'Shared with someone',
  people_share_deleted: 'Stopped sharing with someone',
  upload_request_created: 'Upload request created',
  upload_request_updated: 'Upload request changed',
  upload_request_deleted: 'Upload request deleted',
  space_created: 'Space created',
  space_renamed: 'Space renamed',
  space_deleted: 'Space deleted',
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
    if (typeof x === 'boolean') return x ? 'yes' : 'no'
    if (Array.isArray(x)) return x.map(say).join(', ') || '—'
    if (typeof x === 'object') return Object.entries(x).filter(([, y]) => y !== null && y !== '').map(([k, y]) => `${words(k)}: ${say(y)}`).join(', ')
    return String(x)
  }
  // usedBytes, used_bytes → used bytes
  const words = (k: string) => (/[/. ]/.test(k) ? k : k.replace(/_/g, ' ').replace(/([a-z])([A-Z])/g, (_, a, b) => `${a} ${b.toLowerCase()}`))
  return say(v)
}

const RANGES = [
  { label: 'Any time', days: 0 },
  { label: 'Last 24 hours', days: 1 },
  { label: 'Last 7 days', days: 7 },
  { label: 'Last 30 days', days: 30 },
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
  const select = 'rounded-lg border border-slate-700 bg-slate-900 px-2 py-1.5 text-sm'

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
        <label className="flex flex-col gap-1 text-xs text-slate-400">
          Who
          <select className={select} value={user} onChange={(e) => (setUser(e.target.value), reset())}>
            <option value="">Everyone</option>
            {users.data?.map((u) => (
              <option key={u.id} value={u.username}>
                {u.username}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-400">
          Action
          <select className={select} value={action} onChange={(e) => (setAction(e.target.value), reset())}>
            <option value="">All actions</option>
            {actions.map((a) => (
              <option key={a} value={a}>
                {actionLabel(a)}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-400">
          Disk
          <select className={select} value={disk} onChange={(e) => (setDisk(e.target.value), reset())}>
            <option value="">All disks</option>
            {disks.data?.map((d) => (
              <option key={d.name} value={d.name}>
                {d.name}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-1 text-xs text-slate-400">
          When
          <select className={select} value={days} onChange={(e) => (setDays(Number(e.target.value)), reset())}>
            {RANGES.map((r) => (
              <option key={r.days} value={r.days}>
                {r.label}
              </option>
            ))}
          </select>
        </label>
        <label className="flex min-w-48 flex-1 flex-col gap-1 text-xs text-slate-400">
          Path or detail contains
          <Input value={text} onChange={(e) => setText(e.target.value)} placeholder="e.g. Photos/2024" />
        </label>
        <Button type="submit">Filter</Button>
        <a href={api.auditCsvUrl(filter)} className="rounded-lg px-3 py-2 text-sm text-sky-400 hover:bg-slate-800" download>
          Export CSV
        </a>
      </form>

      {loading && entries.length === 0 ? (
        <Spinner className="m-8" />
      ) : last?.isError && entries.length === 0 ? (
        <LoadError query={last} />
      ) : entries.length === 0 ? (
        <p className="py-8 text-center text-slate-400">Nothing matches these filters.</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead className="text-xs text-slate-400">
              <tr>
                <th className="py-2 pr-4 font-medium">When</th>
                <th className="py-2 pr-4 font-medium">Who</th>
                <th className="py-2 pr-4 font-medium">Action</th>
                <th className="py-2 font-medium">Where</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((a) => (
                <tr key={a.id} className="border-t border-slate-900 align-top">
                  <td className="py-2 pr-4 whitespace-nowrap text-slate-400">{formatDate(a.ts)}</td>
                  <td className="py-2 pr-4">{a.user || '—'}</td>
                  <td className={cx('py-2 pr-4', (a.action === 'login_failed' || a.action === 'login_refused_no_2fa') && 'text-amber-300')}>{actionLabel(a.action)}</td>
                  <td className="py-2 break-all text-slate-300">
                    {a.disk && `${a.disk}/`}
                    {a.path}
                    {a.detail && a.detail !== 'null' && <span className="block text-xs break-normal wrap-anywhere text-slate-500">{detailText(a.detail)}</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {last?.isError && <LoadError query={last} />}
          {last?.data?.more && (
            <div className="mt-4 text-center">
              <Button disabled={last.isFetching} onClick={() => setPages((p) => [...p, entries[entries.length - 1].id])}>
                {last.isFetching ? 'Loading…' : 'Load more'}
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
      <section className="rounded-xl border border-slate-800 bg-slate-900 p-4 text-sm">
        <h2 className="mb-1 font-semibold">Live updates</h2>
        {d.watching ? (
          <p className="text-slate-400">
            Watching {d.watchedFolders.toLocaleString()} folders, so changes made outside Browsy (Samba, rsync…) show up in search within seconds. Every disk
            is also fully rescanned once a day.
          </p>
        ) : (
          <p className="text-amber-300">File watching is not available. Search updates after Browsy’s own changes and in the daily rescan.</p>
        )}
        {d.watchLimitReached && (
          <p className="mt-2 text-amber-300">
            The system limit on watched folders was reached, so some folders only update in the daily rescan. Raise
            <code className="mx-1 rounded bg-slate-950 px-1">fs.inotify.max_user_watches</code> on the server (see host setup guide).
          </p>
        )}
      </section>
      <section className="rounded-xl border border-slate-800 bg-slate-900 p-4 text-sm">
        <h2 className="mb-1 font-semibold">Search inside files</h2>
        {!d.content.enabled ? (
          <p className="text-slate-400">Turned off (BROWSY_CONTENT_SEARCH=false).</p>
        ) : d.content.pending > 0 ? (
          <p className="text-slate-400">
            Reading text from {d.content.files.toLocaleString()} text files, PDFs and Office documents: {d.content.pending.toLocaleString()} to go. This
            runs slowly in the background so the disks stay responsive.
          </p>
        ) : (
          <p className="text-slate-400">The text of {d.content.files.toLocaleString()} text files, PDFs and Office documents is searchable.</p>
        )}
      </section>
      <div className="grid gap-3 sm:grid-cols-2 xl:col-span-full xl:grid-cols-3 2xl:grid-cols-4">
        {d.disks.map((s) => (
          <section key={s.disk} className="rounded-xl border border-slate-800 bg-slate-900 p-4 text-sm">
            <div className="mb-2 flex items-center gap-2">
              <h3 className="flex-1 font-semibold">{s.disk}</h3>
              <span
                className={cx(
                  'rounded px-2 py-0.5 text-xs',
                  s.status === 'scanning' ? 'bg-sky-900 text-sky-200' : s.status === 'failed' ? 'bg-red-900 text-red-200' : 'bg-emerald-900 text-emerald-200',
                )}
              >
                {s.status === 'scanning' ? 'indexing…' : s.status === 'failed' ? 'failed' : 'up to date'}
              </span>
            </div>
            <p className="text-slate-400">
              {s.files.toLocaleString()} files · {s.dirs.toLocaleString()} folders · {formatBytes(s.bytes)}
            </p>
            <p className="text-xs text-slate-500">
              {s.status === 'scanning' && s.startedAt ? `Started ${formatDate(s.startedAt)}` : s.finishedAt ? `Last full scan ${formatDate(s.finishedAt)}` : 'Never scanned'}
            </p>
            {s.error && <p className="mt-1 text-xs text-red-400">{s.error}</p>}
            <Button
              className="mt-3"
              disabled={s.status === 'scanning'}
              onClick={async () => {
                try {
                  await api.rescan(s.disk)
                  toast(`Rescanning ${s.disk}`)
                  setTimeout(() => qc.invalidateQueries({ queryKey: ['index'] }), 300)
                } catch (e) {
                  toast(errorText(e), 'error')
                }
              }}
            >
              Rescan now
            </Button>
          </section>
        ))}
        {d.disks.length === 0 && <p className="text-sm text-slate-500">No disk has been indexed yet.</p>}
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
          placeholder={s[k] === '-' ? 'Removed when you save' : isSet ? 'Saved (leave empty to keep)' : ''}
          autoComplete="new-password"
          onChange={(e) => set(k, e.target.value)}
        />
        {isSet && (
          // "-" tells the server to forget it.
          <button type="button" className="mt-1 text-xs text-sky-400 hover:underline" onClick={() => set(k, s[k] === '-' ? '' : '-')}>
            {s[k] === '-' ? 'Keep it' : 'Remove the saved one'}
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
        toast('Alert settings saved')
      } else {
        const r = await api.testAlerts(s)
        toast(`Test alert sent by ${r.sent.join(', ')}`)
      }
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy('')
    }
  }
  const upsideDown = s.usageCrit < s.usageWarn
  const box = 'space-y-3 rounded-xl border border-slate-800 bg-slate-900 p-4'
  return (
    <form
      className="mx-auto max-w-3xl space-y-4 p-4 xl:grid xl:max-w-none xl:grid-cols-2 xl:items-start xl:gap-4 xl:space-y-0 xl:px-6"
      onSubmit={(e) => {
        e.preventDefault()
        run('save')
      }}
    >
      <p className="text-sm text-slate-400 xl:col-span-full">
        Browsy checks the disks every hour and sends an alert when a disk starts failing, runs hot, fills up or disconnects, and again when it recovers. Set up
        at least one channel.
      </p>
      <section className={box}>
        <h2 className="font-semibold">ntfy (phone push)</h2>
        <p className="text-xs text-slate-400">
          Install the ntfy app, subscribe to a hard-to-guess topic, and paste its URL. Works with ntfy.sh or your own server.
        </p>
        {text('ntfyUrl', 'Topic URL', 'https://ntfy.sh/browsy-…')}
        {secret('ntfyToken', 'Access token (optional)')}
      </section>
      <section className={box}>
        <h2 className="font-semibold">Telegram</h2>
        <p className="text-xs text-slate-400">Create a bot with @BotFather, send it a message, then use your chat ID.</p>
        <div className="grid gap-3 sm:grid-cols-2">
          {secret('telegramToken', 'Bot token')}
          {text('telegramChat', 'Chat ID')}
        </div>
      </section>
      <section className={box}>
        <h2 className="font-semibold">Email</h2>
        <div className="grid gap-3 sm:grid-cols-2">
          {text('smtpHost', 'SMTP server', 'smtp.gmail.com')}
          {num('smtpPort', 'Port (587 or 465)', 65535)}
          {text('smtpUser', 'User name')}
          {secret('smtpPass', 'Password or app password')}
          {text('mailFrom', 'From (optional)')}
          {text('mailTo', 'Send to (comma-separated)')}
        </div>
      </section>
      <section className={box}>
        <h2 className="font-semibold">Thresholds</h2>
        <div className="grid gap-3 sm:grid-cols-3">
          {num('usageWarn', 'Warn when full (%)', 100)}
          {num('usageCrit', 'Critical when full (%)', 100)}
          {num('tempWarn', 'Too hot from (°C)', 120)}
        </div>
        {upsideDown && (
          <p className="text-sm text-amber-300" role="alert">
            Critical must be at least as full as the warning.
          </p>
        )}
      </section>
      <div className="flex flex-wrap gap-2 xl:col-span-full">
        <Button type="submit" variant="primary" busy={busy === 'save'} disabled={upsideDown}>
          Save
        </Button>
        <Button type="button" busy={busy === 'test'} onClick={() => run('test')}>
          Send a test alert
        </Button>
        {dirty && <span className="self-center text-xs text-amber-300">Not saved yet</span>}
        {initial.channels && initial.channels.length > 0 && <span className="self-center text-xs text-slate-400">Active: {initial.channels.join(', ')}</span>}
      </div>
    </form>
  )
}

const accessText = { none: 'No access', read: 'Read', write: 'Read & write' } as const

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
          `Removed: ${g.disk}/${g.path}`,
          'info',
          // One a person shared would come back as set by an admin.
          g.sharedBy ? undefined : { label: 'Undo', run: () => void act(() => api.setGrant(who, g.disk, g.path, g.access), () => toast('Access is back')) },
        ),
    )
  return (
    <div className="mb-3">
      <p className="mb-1 text-xs uppercase tracking-wide text-slate-500">{title}</p>
      <ul className="space-y-1">
        {grants.map((g) => (
          <li key={g.id} className="flex items-center gap-2 rounded-lg bg-slate-950 py-1 pr-1 pl-3 text-sm">
            <Link to={filesUrl(g.disk, g.path)} className="min-w-0 flex-1 truncate hover:underline">
              {g.disk}/{g.path}
            </Link>
            {g.sharedBy && <span className="shrink-0 text-xs text-slate-500">shared by {g.sharedBy}</span>}
            <span className={cx('shrink-0 rounded px-2 py-0.5 text-xs', g.access === 'none' ? 'bg-slate-800 text-slate-400' : g.access === 'read' ? 'bg-sky-950 text-sky-200' : 'bg-emerald-950 text-emerald-200')}>
              {accessText[g.access]}
            </span>
            <button onClick={() => remove(g)} aria-label={`Remove access setting on ${g.disk}/${g.path}`} className="rounded p-1.5 text-slate-500 hover:bg-slate-800 hover:text-slate-200">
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
        const name = await dialogs.prompt({ title: 'New group', label: 'Name (for example “Family” or “Kids”)', confirm: 'Create' })
        if (!name?.trim()) return
        try {
          await api.createGroup(name.trim())
          toast(`Created ${name.trim()}. Add people, then give it disks or folders.`)
        } catch (e) {
          toast(errorText(e), 'error')
        }
        qc.invalidateQueries({ queryKey: ['groups'] })
      }}
    >
      <Plus className="h-4 w-4" /> New group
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
      <p className="text-sm text-slate-400 xl:[column-span:all]">
        Groups give the same access to several people at once. A person’s own setting on a folder wins over their groups’; between groups, the most access wins.
      </p>
      {groups.data?.length === 0 && <p className="rounded-xl border xl:[column-span:all] xl:col-span-full border-dashed border-slate-700 p-6 text-center text-slate-400">No groups yet.</p>}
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
    act(() => api.updateGroup(group.id, { members: next }), members.has(u.id) ? `${u.username} left ${group.name}` : `${u.username} joined ${group.name}`)
  }
  const diskAccess = (d: string) => group.grants.find((g) => g.disk === d && g.path === '')?.access
  const folders = group.grants.filter((g) => g.path !== '')
  const regular = users.filter((u) => u.role !== 'admin')
  const [limiting, setLimiting] = useState(false)

  return (
    <section className="@container rounded-xl border border-slate-800 bg-slate-900 p-4">
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <UsersIcon className="h-5 w-5 text-sky-400" />
        <h2 className="font-semibold">{group.name}</h2>
        <span className="text-xs text-slate-500">
          {group.members.length} {group.members.length === 1 ? 'person' : 'people'}
        </span>
        <span className="flex-1" />
        <Button
          onClick={async () => {
            const name = await dialogs.prompt({ title: `Rename ${group.name}`, label: 'Name', value: group.name, confirm: 'Rename' })
            if (name?.trim() && name.trim() !== group.name) act(() => api.updateGroup(group.id, { name: name.trim() }), 'Renamed')
          }}
        >
          Rename
        </Button>
        <Button
          variant="danger"
          onClick={async () => {
            const ok = await dialogs.confirm({
              title: `Delete ${group.name}?`,
              message: 'Its members lose the access the group gave them. Files are not touched.',
              confirm: 'Delete group',
              danger: true,
            })
            if (ok) act(() => api.deleteGroup(group.id), 'Group deleted')
          }}
        >
          Delete
        </Button>
      </div>

      <p className="mb-1 text-xs uppercase tracking-wide text-slate-500">Members</p>
      <div className="mb-4 flex flex-wrap gap-2">
        {regular.map((u) => (
          <button
            key={u.id}
            onClick={() => toggle(u)}
            aria-pressed={members.has(u.id)}
            className={cx('rounded-full border px-3 py-1 text-sm', members.has(u.id) ? 'border-sky-500 bg-sky-950 text-slate-50' : 'border-slate-700 text-slate-400 hover:border-slate-500')}
          >
            {u.username}
          </button>
        ))}
        {regular.length === 0 && <span className="text-sm text-slate-500">No regular users yet (admins don’t need groups).</span>}
      </div>

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <p className="text-xs uppercase tracking-wide text-slate-500">Limits for members</p>
        <button type="button" className="text-xs text-sky-400 hover:underline" onClick={() => setLimiting(true)}>
          {Object.keys(group.limits).length ? 'Change' : 'Set'}
        </button>
        <LimitsSummary eff={withDefaults(group.limits)} className="w-full" />
        {Object.keys(group.limits).length === 0 && <p className="w-full text-xs text-slate-500">None. Limits set here apply to members unless set on the person.</p>}
      </div>
      {limiting && (
        <LimitsDialog
          title={`Limits for members of ${group.name}`}
          group
          limits={group.limits}
          intro={
            <p className="text-xs text-slate-400">
              Defaults for everyone in {group.name}. A limit set on a person wins; someone in several groups gets the most generous value. Admins are not limited by groups.
            </p>
          }
          onSave={async (limits) => {
            await api.updateGroup(group.id, { limits })
            qc.invalidateQueries({ queryKey: ['groups'] })
            qc.invalidateQueries({ queryKey: ['users'] })
            toast(`Limits for ${group.name} saved`)
          }}
          onClose={() => setLimiting(false)}
        />
      )}

      <p className="mb-1 text-xs uppercase tracking-wide text-slate-500">Whole disks</p>
      <div className="mb-3 grid gap-2 sm:grid-cols-2 xl:grid-cols-1 xl:@xl:grid-cols-2">
        {diskNames.map((d) => {
          const cur = diskAccess(d) ?? 'inherit'
          return (
            <div key={d} className="flex items-center justify-between gap-2 rounded-lg bg-slate-950 px-3 py-2">
              <span className="truncate text-sm">{d}</span>
              <div className="flex rounded-lg border border-slate-700 text-xs">
                {(['inherit', 'read', 'write'] as const).map((a) => (
                  <button
                    key={a}
                    aria-pressed={cur === a}
                    onClick={() =>
                      cur !== a &&
                      act(() => api.setGrant({ groupId: group.id }, d, '', a), `${group.name}: ${d} → ${a === 'inherit' ? 'not set' : accessText[a]}`)
                    }
                    className={cx('px-2.5 py-1.5 first:rounded-l-lg last:rounded-r-lg', cur === a ? 'bg-sky-700 text-white' : 'text-slate-400 hover:bg-slate-800')}
                  >
                    {a === 'inherit' ? 'Not set' : accessText[a]}
                  </button>
                ))}
              </div>
            </div>
          )
        })}
      </div>
      {folders.length > 0 && <GrantList grants={folders} who={{ groupId: group.id }} title="Folders" />}
      <p className="text-xs text-slate-500">For single folders, open the folder in Files and use “Who can use this folder”.</p>
    </section>
  )
}
