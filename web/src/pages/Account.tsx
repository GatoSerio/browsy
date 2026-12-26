import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router'
import { Link } from 'react-router'
import { ChevronRight, HardDrive, Info, KeyRound, Link2, LogOut, MonitorSmartphone, Pencil, Shield, Sparkles, Trash2 } from 'lucide-react'
import { latest } from '../lib/changelog'
import { THEMES, currentTheme, setTheme, type ThemeId } from '../lib/theme'
import { useUnseen } from '../lib/useWhatsNew'
import { api, type User } from '../api'
import PageHeader from '../components/PageHeader'
import { Button, Field, IconButton, Input, Spinner, errorText, useDialogs, useToast } from '../components/ui'
import { formatDate } from '../lib/format'
import { CopyButton } from '../components/ShareDialog'
import { cancelled, createPasskey, passkeysSupported } from '../lib/webauthn'
import { useConfirmed } from '../lib/reauth'
import { MODULES } from '../modules'
import Avatar, { AvatarEditor } from '../components/Avatar'
import { SpaceBar } from '../components/Space'
import { LimitsSummary, hasLimits } from '../components/Limits'

export default function Account({ user }: { user: User }) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  return (
    <div>
      <PageHeader title="Account">
        <Button
          onClick={async () => {
            await api.logout().catch(() => {})
            navigate('/')
            await qc.resetQueries()
          }}
        >
          <LogOut className="h-4 w-4" /> Log out
        </Button>
      </PageHeader>
      {/* One column up to tablets. On desktops, side by side: you and your links,
          security, and apps (under you and your links until there is room for
          a third column). */}
      <div className="mx-auto max-w-xl space-y-6 p-4 xl:grid xl:max-w-none xl:grid-cols-2 xl:items-start xl:gap-6 xl:space-y-0 xl:px-6 2xl:grid-cols-3">
        <div className="space-y-6">
          <ProfileSection user={user} />
          <ThemeSection />
          <WhatsNewLink />
          <Link to="/about" className="flex items-center gap-3 rounded-xl border border-slate-800 bg-slate-900 p-4 hover:border-slate-600">
            <Info className="h-5 w-5 text-sky-400" />
            <span className="min-w-0 flex-1">
              <span className="block">About Browsy</span>
              <span className="block text-xs text-slate-400">Version, build{user.role === 'admin' ? ', the machine and its stats' : ''}</span>
            </span>
            <ChevronRight className="h-5 w-5 text-slate-500" />
          </Link>
          {user.role === 'admin' && (
            <Link to="/admin" className="flex items-center gap-3 rounded-xl border border-slate-800 bg-slate-900 p-4 hover:border-slate-600 md:hidden">
              <Shield className="h-5 w-5 text-amber-400" />
              <span className="flex-1">Admin: users, access, indexing, activity log</span>
              <ChevronRight className="h-5 w-5 text-slate-500" />
            </Link>
          )}
          {user.clients !== 'apps' || user.role === 'admin' ? (
            <Link to="/shares" className="flex items-center gap-3 rounded-xl border border-slate-800 bg-slate-900 p-4 hover:border-slate-600">
              <Link2 className="h-5 w-5 text-sky-400" />
              <span className="flex-1">Shares: links and what you shared with people</span>
              <ChevronRight className="h-5 w-5 text-slate-500" />
            </Link>
          ) : null}
          {user.role === 'admin' && <ShowHomesSection user={user} />}
        </div>
        <div className="space-y-6 xl:row-span-2 2xl:row-span-1">
          <PasswordForm />
          <PasskeySection />
          <TotpSection user={user} />
          <SessionsSection />
        </div>
        <div className="xl:col-start-1 2xl:col-start-3 2xl:row-start-1">
          {user.clients === 'web' && user.role !== 'admin' ? (
            <Card title="Apps and network drive">
              <p className="text-sm text-slate-400">Your account uses the web app only. Ask an admin if you need the Nextcloud apps or the network drive.</p>
            </Card>
          ) : (
            <DriveSection />
          )}
        </div>
      </div>
    </div>
  )
}

// Admins: list the folder with everyone's home folders beside the disks.
// Picture, name, email (where reset links go) and space used.
function ProfileSection({ user }: { user: User }) {
  const qc = useQueryClient()
  const toast = useToast()
  const confirmed = useConfirmed()
  const [editing, setEditing] = useState(false)
  const [email, setEmail] = useState(user.email)
  const [saving, setSaving] = useState(false)
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['me'] })
    qc.invalidateQueries({ queryKey: ['people'] })
  }
  async function saveEmail() {
    setSaving(true)
    try {
      await confirmed(() => api.meSettings({ email: email.trim() }))
      refresh()
      toast(email.trim() ? 'Email saved' : 'Email removed')
    } catch (e) {
      if (!(e instanceof DOMException && e.name === 'AbortError')) toast(errorText(e), 'error')
    } finally {
      setSaving(false)
    }
  }
  return (
    <section className="rounded-xl border border-slate-800 bg-slate-900 p-4">
      <div className="flex items-center gap-4">
        <button type="button" onClick={() => setEditing(true)} className="group relative rounded-full" aria-label="Change your picture">
          <Avatar id={user.id} name={user.username} version={user.avatar} size={72} />
          <span className="absolute -bottom-1 -right-1 rounded-full border border-slate-700 bg-slate-800 p-1.5 text-slate-200 group-hover:bg-slate-700">
            <Pencil className="h-3.5 w-3.5" />
          </span>
        </button>
        <div className="min-w-0 flex-1">
          <p className="truncate text-lg font-medium">{user.username}</p>
          <p className="text-sm text-slate-400">{user.role === 'admin' ? 'Admin' : 'User'}</p>
        </div>
      </div>
      {user.space && <SpaceBar space={user.space} className="mt-4" />}
      {hasLimits(user.limits) && (
        <div className="mt-3">
          <p className="mb-1 text-xs text-slate-400">Limits set by an admin:</p>
          <LimitsSummary eff={user.limits} skip={user.space ? ['quota'] : []} />
        </div>
      )}
      {user.expiresAt > 0 && user.role !== 'admin' && (
        <p className="mt-3 text-sm text-amber-300">Your account works until {formatDate(new Date(user.expiresAt * 1000).toISOString())}.</p>
      )}
      <label className="mt-4 block">
        <span className="mb-1 block text-sm text-slate-300">Email</span>
        <div className="flex gap-2">
          <Input type="email" value={email} placeholder="you@example.com" onChange={(e) => setEmail(e.target.value)} />
          <Button onClick={saveEmail} busy={saving} disabled={email.trim() === user.email}>
            Save
          </Button>
        </div>
        <span className="mt-1 block text-xs text-slate-400">Where a link to choose a new password goes if you forget yours.</span>
      </label>
      {editing && (
        <AvatarEditor
          title="Your picture"
          current={{ id: user.id, name: user.username, version: user.avatar }}
          onSave={async (img) => {
            await api.setMyAvatar(img)
            refresh()
          }}
          onRemove={async () => {
            await api.deleteMyAvatar()
            refresh()
          }}
          onClose={() => setEditing(false)}
        />
      )}
    </section>
  )
}

function ShowHomesSection({ user }: { user: User }) {
  const qc = useQueryClient()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  return (
    <Card title="Users’ folders">
      <label className="flex items-start gap-3 text-sm">
        <input
          type="checkbox"
          className="mt-0.5 h-4 w-4"
          checked={user.showHomes}
          disabled={busy}
          onChange={async (e) => {
            setBusy(true)
            try {
              await api.meSettings({ showHomes: e.target.checked })
              await qc.invalidateQueries({ queryKey: ['me'] })
              qc.invalidateQueries({ queryKey: ['disks'] })
            } catch (err) {
              toast(errorText(err), 'error')
            } finally {
              setBusy(false)
            }
          }}
        />
        <span>
          Show the folder with everyone’s home folders
          <span className="block text-xs text-slate-400">
            Off, you see your own files, the disks and spaces, as everyone else does. On, the home folders’ disk is listed too, here and in the Nextcloud apps.
          </span>
        </span>
      </label>
    </Card>
  )
}

function ThemeSection() {
  const [theme, set] = useState<ThemeId>(currentTheme)
  return (
    <Card title="Colours">
      <div role="radiogroup" aria-label="Colour theme" className="grid grid-cols-2 gap-2 sm:grid-cols-3">
        {THEMES.map((t) => (
          <button
            key={t.id}
            role="radio"
            aria-checked={theme === t.id}
            onClick={() => {
              setTheme(t.id)
              set(t.id)
            }}
            className={`flex flex-col gap-2 rounded-lg border p-2 text-left text-sm ${theme === t.id ? 'border-sky-500 ring-1 ring-sky-500' : 'border-slate-700 hover:border-slate-500'}`}
          >
            <span className="flex h-10 overflow-hidden rounded-md border border-white/10" style={{ background: t.swatch[0] }} aria-hidden>
              <span className="m-1.5 flex-1 rounded" style={{ background: t.swatch[1] }} />
              <span className="my-3 mr-2 w-4 rounded-full" style={{ background: t.swatch[2] }} />
            </span>
            {t.label}
          </button>
        ))}
      </div>
      <p className="mt-2 text-xs text-slate-500">On this device only.</p>
    </Card>
  )
}

function Card({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="rounded-xl border border-slate-800 bg-slate-900 p-4">
      <h2 className="mb-3 font-semibold">{title}</h2>
      {children}
    </section>
  )
}

function PasswordForm() {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [removeKeys, setRemoveKeys] = useState(false)
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const qc = useQueryClient()
  const keys = useQuery({ queryKey: ['passkeys'], queryFn: api.passkeys })
  return (
    <Card title="Change password">
      <form
        className="space-y-3"
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          try {
            await api.changePassword(current, next, removeKeys)
            toast(removeKeys ? 'Password changed and passkeys removed. Other devices were logged out.' : 'Password changed. Other devices were logged out.')
            setCurrent('')
            setNext('')
            setRemoveKeys(false)
            if (removeKeys) qc.invalidateQueries({ queryKey: ['passkeys'] })
          } catch (err) {
            toast(errorText(err), 'error')
          } finally {
            setBusy(false)
          }
        }}
      >
        <Field label="Current password">
          <Input type="password" value={current} onChange={(e) => setCurrent(e.target.value)} autoComplete="current-password" required />
        </Field>
        <Field label="New password (at least 8 characters)">
          <Input type="password" value={next} onChange={(e) => setNext(e.target.value)} autoComplete="new-password" minLength={8} required />
        </Field>
        {(keys.data?.length ?? 0) > 0 && (
          <label className="flex items-start gap-3 text-sm">
            <input type="checkbox" className="mt-0.5 h-4 w-4" checked={removeKeys} onChange={(e) => setRemoveKeys(e.target.checked)} />
            <span>
              Also remove my passkeys
              <span className="block text-xs text-slate-400">Do this if a device with a passkey was lost or stolen.</span>
            </span>
          </label>
        )}
        <Button type="submit" variant="primary" busy={busy}>
          Change password
        </Button>
      </form>
    </Card>
  )
}

function TotpSection({ user }: { user: User }) {
  const qc = useQueryClient()
  const toast = useToast()
  const confirmed = useConfirmed()
  const [setup, setSetup] = useState<{ secret: string; qrPng: string } | null>(null)
  const [code, setCode] = useState('')
  const [password, setPassword] = useState('')

  if (user.totpEnabled) {
    return (
      <Card title="Two-step verification: on">
        <p className="mb-3 text-sm text-slate-400">You need a code from your authenticator app when logging in.</p>
        <form
          className="flex gap-2"
          onSubmit={async (e) => {
            e.preventDefault()
            try {
              await api.totpDisable(password)
              toast('Two-step verification turned off')
              qc.invalidateQueries({ queryKey: ['me'] })
            } catch (err) {
              toast(errorText(err), 'error')
            }
          }}
        >
          <Input type="password" placeholder="Your password" value={password} onChange={(e) => setPassword(e.target.value)} required />
          <Button type="submit" variant="danger">
            Turn off
          </Button>
        </form>
      </Card>
    )
  }

  return (
    <Card title="Two-step verification">
      {!setup ? (
        <>
          <p className="mb-3 text-sm text-slate-400">
            Recommended. After your password, Browsy also asks for a 6-digit code from an app such as Google Authenticator, 1Password or
            Aegis.
          </p>
          <Button variant="primary" onClick={async () => setSetup(await api.totpSetup())}>
            Set up
          </Button>
        </>
      ) : (
        <form
          className="space-y-3"
          onSubmit={async (e) => {
            e.preventDefault()
            try {
              await confirmed(() => api.totpEnable(setup.secret, code))
              toast('Two-step verification is on')
              setSetup(null)
              qc.invalidateQueries({ queryKey: ['me'] })
            } catch (err) {
              if (!cancelled(err)) toast(errorText(err), 'error')
            }
          }}
        >
          <p className="text-sm text-slate-400">Scan this with your authenticator app, then enter the code it shows.</p>
          <img src={setup.qrPng} alt="QR code for your authenticator app" className="h-48 w-48 rounded bg-white p-2" />
          <p className="text-xs break-all text-slate-500">
            Or enter this key by hand: <span className="font-mono text-slate-300">{setup.secret}</span>
          </p>
          <Field label="6-digit code">
            <Input value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))} inputMode="numeric" autoComplete="one-time-code" required />
          </Field>
          <div className="flex gap-2">
            <Button type="submit" variant="primary">
              Turn on
            </Button>
            <Button type="button" onClick={() => setSetup(null)}>
              Cancel
            </Button>
          </div>
        </form>
      )}
    </Card>
  )
}

// A name for a new passkey from the device it was made on.
function deviceName() {
  const ua = navigator.userAgent
  const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Mac/.test(ua) ? 'Mac' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : 'This device'
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ''
  return browser ? `${os} · ${browser}` : os
}

function PasskeySection() {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const keys = useQuery({ queryKey: ['passkeys'], queryFn: api.passkeys })
  const confirmed = useConfirmed()
  const [busy, setBusy] = useState(false)
  const supported = passkeysSupported()

  const add = async () => {
    setBusy(true)
    try {
      const begin = await confirmed(api.passkeyRegisterBegin)
      const cred = await createPasskey(begin.options)
      await api.passkeyRegisterFinish(begin.id, deviceName(), cred)
      toast('Passkey added')
      qc.invalidateQueries({ queryKey: ['passkeys'] })
    } catch (err) {
      if (!cancelled(err)) toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card title="Passkeys">
      <p className="mb-3 text-sm text-slate-400">
        Log in with your fingerprint, face or device PIN instead of a password. A passkey also skips the authenticator code.
      </p>
      {keys.isLoading ? (
        <Spinner />
      ) : (
        <ul className="mb-3 divide-y divide-slate-800">
          {keys.data?.map((k) => (
            <li key={k.id} className="flex items-center gap-3 py-2">
              <KeyRound className="h-5 w-5 shrink-0 text-emerald-400" />
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm">{k.name}</p>
                <p className="text-xs text-slate-500">
                  Added {formatDate(k.createdAt)}
                  {k.lastUsed ? ` · last used ${formatDate(k.lastUsed)}` : ' · not used yet'}
                </p>
              </div>
              <IconButton
                label={`Rename ${k.name}`}
                onClick={async () => {
                  const name = await dialogs.prompt({ title: 'Rename passkey', label: 'Name', value: k.name, confirm: 'Rename' })
                  if (!name) return
                  await api.renamePasskey(k.id, name).catch((e) => toast(errorText(e), 'error'))
                  qc.invalidateQueries({ queryKey: ['passkeys'] })
                }}
              >
                <Pencil className="h-4 w-4" />
              </IconButton>
              <IconButton
                label={`Remove ${k.name}`}
                onClick={async () => {
                  const ok = await dialogs.confirm({
                    title: 'Remove this passkey?',
                    message: `“${k.name}” will no longer log you in. Also remove it from the device’s password manager.`,
                    confirm: 'Remove',
                    danger: true,
                  })
                  if (!ok) return
                  await api.deletePasskey(k.id).catch((e) => toast(errorText(e), 'error'))
                  qc.invalidateQueries({ queryKey: ['passkeys'] })
                }}
              >
                <Trash2 className="h-4 w-4" />
              </IconButton>
            </li>
          ))}
        </ul>
      )}
      {supported ? (
        <Button onClick={add} busy={busy}>
          <KeyRound className="h-4 w-4" /> Add a passkey
        </Button>
      ) : (
        <p className="text-sm text-amber-300">Passkeys need Browsy opened over HTTPS (for example through tailscale serve).</p>
      )}
    </Card>
  )
}

// Network drive (WebDAV) access with per-device app passwords.
function SessionsSection() {
  const qc = useQueryClient()
  const toast = useToast()
  const list = useQuery({ queryKey: ['sessions'], queryFn: api.sessions })
  const end = async (id: number) => {
    await api.endSession(id).catch((e) => toast(errorText(e), 'error'))
    qc.invalidateQueries({ queryKey: ['sessions'] })
  }
  const others = list.data?.filter((s) => !s.current) ?? []
  return (
    <Card title="Logged-in browsers">
      <p className="mb-3 text-sm text-slate-400">
        Where you are logged in to Browsy. Log out a browser you don’t recognise, then change your password. A login lasts at most 90 days.
      </p>
      {list.isLoading ? (
        <Spinner />
      ) : (
        <ul className="mb-3 divide-y divide-slate-800">
          {list.data?.map((s) => (
            <li key={s.id} className="flex items-center gap-3 py-2">
              <MonitorSmartphone className="h-5 w-5 shrink-0 text-sky-400" />
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm">
                  {s.device || 'Unknown browser'}
                  {s.current && <span className="ml-2 rounded bg-emerald-900 px-1.5 py-0.5 text-xs text-emerald-200">this one</span>}
                </p>
                <p className="truncate text-xs text-slate-500">
                  {s.ip && `${s.ip} · `}logged in {formatDate(s.created)} · last used {formatDate(s.lastSeen)}
                </p>
              </div>
              {!s.current && (
                <IconButton label={`Log out ${s.device}`} onClick={() => end(s.id)}>
                  <LogOut className="h-4 w-4" />
                </IconButton>
              )}
            </li>
          ))}
        </ul>
      )}
      {others.length > 1 && (
        <Button
          onClick={async () => {
            for (const s of others) await api.endSession(s.id).catch(() => {})
            qc.invalidateQueries({ queryKey: ['sessions'] })
            toast('Logged out everywhere else')
          }}
        >
          Log out all others
        </Button>
      )}
    </Card>
  )
}

function DriveSection() {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const list = useQuery({ queryKey: ['app-passwords'], queryFn: api.appPasswords })
  const confirmed = useConfirmed()
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<{ name: string; password: string } | null>(null)
  const url = `${location.origin}/dav/`

  return (
    <Card title="Network drive (WebDAV)">
      <p className="mb-3 text-sm text-slate-400">
        Open your disks in Windows Explorer, the Mac Finder or the iPhone Files app. Each device logs in with your username and its own
        app password, which you can revoke at any time. Sync apps use app passwords too.
      </p>
      <div className="mb-3 flex items-center gap-2 rounded-lg bg-slate-950 px-3 py-2">
        <span className="min-w-0 flex-1 truncate font-mono text-sm">{url}</span>
        <CopyButton text={url} label="Copy" />
      </div>
      <details className="mb-3 text-sm text-slate-400">
        <summary className="cursor-pointer text-slate-300">How to connect</summary>
        <ul className="mt-2 list-disc space-y-1 pl-5">
          <li>
            <b className="text-slate-300">Windows:</b> File Explorer → This PC → Map network drive, folder <span className="font-mono">{url}</span>. Windows caps single files at about 50 MB unless the limit is raised.
          </li>
          <li>
            <b className="text-slate-300">Mac:</b> Finder → Go → Connect to Server (⌘K) → <span className="font-mono">{url}</span>
          </li>
          <li>
            <b className="text-slate-300">iPhone / iPad:</b> Files → ⋯ → Connect to Server → <span className="font-mono">{url}</span>
          </li>
          <li>Linux: in Files, Other Locations → <span className="font-mono">{url.replace(/^http(s?)/, 'dav$1')}</span></li>
        </ul>
        <p className="mt-2">Use the HTTPS address (tailscale serve). Most systems refuse to send passwords to plain HTTP.</p>
      </details>
      <details className="mb-3 text-sm text-slate-400">
        <summary className="cursor-pointer text-slate-300">Sync app with offline files (Nextcloud desktop)</summary>
        <p className="mt-2">
          The free <b className="text-slate-300">Nextcloud desktop</b> app (Windows, Mac, Linux) works with Browsy: your disks appear in Explorer or
          Finder, files download when you open them, and you can keep folders offline. Install it, choose “Log in”, and enter{' '}
          <span className="font-mono">{location.origin}</span> as the server address. A browser window opens here to approve the app; it then gets
          its own app password, listed below.
        </p>
      </details>
      {created && (
        <div className="mb-3 rounded-lg border border-emerald-700 bg-emerald-950/40 p-3">
          <p className="mb-2 text-sm">
            App password for <b>{created.name}</b>. Copy it now: it will not be shown again.
          </p>
          <div className="flex items-center gap-2">
            <span className="min-w-0 flex-1 font-mono text-lg tracking-wide break-all" data-testid="app-password">
              {created.password}
            </span>
            <CopyButton text={created.password} label="Copy" />
          </div>
          <Button className="mt-2" variant="ghost" onClick={() => setCreated(null)}>
            Done
          </Button>
        </div>
      )}
      {list.isLoading ? (
        <Spinner />
      ) : (
        !!list.data?.length && (
          <ul className="mb-3 divide-y divide-slate-800">
            {list.data.map((a) => (
              <li key={a.id} className="flex items-center gap-3 py-2">
                <HardDrive className="h-5 w-5 shrink-0 text-sky-400" />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm">{a.name}</p>
                  <p className="text-xs text-slate-500">
                    {a.scope && `Opens only ${MODULES.find((m) => m.id === a.scope)?.label ?? a.scope} · `}Created {formatDate(a.createdAt)}
                    {a.lastUsed ? ` · last used ${formatDate(a.lastUsed)}` : ' · not used yet'}
                  </p>
                </div>
                <IconButton
                  label={`Revoke ${a.name}`}
                  onClick={async () => {
                    const ok = await dialogs.confirm({
                      title: 'Revoke this app password?',
                      message: `“${a.name}” will be disconnected.`,
                      confirm: 'Revoke',
                      danger: true,
                    })
                    if (!ok) return
                    await api.deleteAppPassword(a.id).catch((e) => toast(errorText(e), 'error'))
                    qc.invalidateQueries({ queryKey: ['app-passwords'] })
                  }}
                >
                  <Trash2 className="h-4 w-4" />
                </IconButton>
              </li>
            ))}
          </ul>
        )
      )}
      <form
        className="flex gap-2"
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          try {
            const res = await confirmed(() => api.createAppPassword(name))
            setCreated(res)
            setName('')
            qc.invalidateQueries({ queryKey: ['app-passwords'] })
          } catch (err) {
            if (!cancelled(err)) toast(errorText(err), 'error')
          } finally {
            setBusy(false)
          }
        }}
      >
        <Input placeholder="Device name, e.g. Work laptop" value={name} onChange={(e) => setName(e.target.value)} maxLength={60} required />
        <Button type="submit" busy={busy}>
          New app password
        </Button>
      </form>
    </Card>
  )
}

function WhatsNewLink() {
  const server = useQuery({ queryKey: ['version'], queryFn: api.version, staleTime: 60_000 })
  const fresh = useUnseen().length > 0
  return (
    <Link to="/whats-new" className="flex items-center gap-3 rounded-xl border border-slate-800 bg-slate-900 p-4 hover:border-slate-600">
      <Sparkles className="h-5 w-5 text-sky-400" />
      <span className="min-w-0 flex-1">
        <span className="block">What’s new</span>
        <span className="block text-xs text-slate-400">Browsy {server.data?.version ?? latest}</span>
      </span>
      {fresh && <span className="rounded bg-sky-600 px-2 py-0.5 text-xs font-medium text-white">New</span>}
      <ChevronRight className="h-5 w-5 text-slate-500" />
    </Link>
  )
}
