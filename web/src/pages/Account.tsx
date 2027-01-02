import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { ChevronRight, HardDrive, Info, KeyRound, Link2, LogOut, MonitorSmartphone, Pencil, Shield, Sparkles, Trash2 } from 'lucide-react'
import { latest } from '../lib/changelog'
import Choice from '../components/Choice'
import { setMotion, useMotion } from '../lib/motion'
import { THEMES, currentTheme, setTheme, type ThemeId } from '../lib/theme'
import { useUnseen } from '../lib/useWhatsNew'
import { api, type User } from '../api'
import PageHeader from '../components/PageHeader'
import { Button, Field, IconButton, Input, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { formatDate } from '../lib/format'
import { CopyButton } from '../components/ShareDialog'
import { cancelled, createPasskey, passkeysSupported } from '../lib/webauthn'
import { deviceName } from '../lib/device'
import RecoveryCodes from '../components/RecoveryCodes'
import { useConfirmed } from '../lib/reauth'
import { MODULES } from '../modules'
import { partOf } from '../lib/app'
import Agents from '../components/Agents'
import Avatar, { AvatarEditor } from '../components/Avatar'
import { SpaceBar } from '../components/Space'
import { LimitsSummary, hasLimits } from '../components/Limits'
import { useLogout } from '../components/Person'
import { LANGUAGES, browserLanguage, chooseLanguage, chosenLanguage, language, rich, tr, trc, trn, type Language } from '../lib/i18n'

export default function Account({ user }: { user: User }) {
  const logout = useLogout()
  const only = !!partOf(user)
  return (
    <div>
      <PageHeader title={tr('Account')}>
        <Button
          onClick={logout}
        >
          <LogOut className="h-4 w-4" /> <span className="max-sm:sr-only">{tr('Log out')}</span>
        </Button>
      </PageHeader>
      {/* One column up to tablets. On desktops, side by side: you and your links,
          security, and apps (under you and your links until there is room for
          a third column). */}
      <div className="mx-auto max-w-xl space-y-6 p-4 xl:grid xl:max-w-none xl:grid-cols-2 xl:items-start xl:gap-6 xl:space-y-0 xl:px-6 2xl:grid-cols-3">
        <div className="space-y-6">
          <ProfileSection user={user} />
          <LanguageSection />
          <ThemeSection />
          {!only && <WhatsNewLink />}
          <Link to="/about" className="flex items-center gap-3 rounded-card bg-raised p-4 hover:bg-lift">
            <Info className="h-5 w-5 text-accent" />
            <span className="min-w-0 flex-1">
              <span className="block">{tr('About Browsy')}</span>
              <span className="block text-side text-faint">{tr('Version, build')}{user.role === 'admin' ? tr(', the machine and its stats') : ''}</span>
            </span>
            <ChevronRight className="h-5 w-5 text-faint" />
          </Link>
          {user.role === 'admin' && !only && (
            <Link to="/admin" className="flex items-center gap-3 rounded-card bg-raised p-4 hover:bg-lift md:hidden">
              <Shield className="h-5 w-5 text-warn" />
              <span className="flex-1">{tr('Admin: users, access, indexing, activity log')}</span>
              <ChevronRight className="h-5 w-5 text-faint" />
            </Link>
          )}
          {!only && (user.clients !== 'apps' || user.role === 'admin') ? (
            <Link to="/shares" className="flex items-center gap-3 rounded-card bg-raised p-4 hover:bg-lift">
              <Link2 className="h-5 w-5 text-accent" />
              <span className="flex-1">{tr('Shares: links and what you shared with people')}</span>
              <ChevronRight className="h-5 w-5 text-faint" />
            </Link>
          ) : null}
          {user.role === 'admin' && !only && <ShowHomesSection user={user} />}
        </div>
        <div className="space-y-6 xl:row-span-2 2xl:row-span-1">
          <PasswordForm />
          <PasskeySection />
          <TotpSection user={user} />
          <RecoverySection user={user} />
          <SessionsSection />
        </div>
        <div className="space-y-6 xl:col-start-1 2xl:col-start-3 2xl:row-start-1">
          {user.clients === 'web' && user.role !== 'admin' && !only ? (
            <Card title={tr('Apps and network drive')}>
              <p className="text-read text-faint">{tr('Your account uses the web app only. Ask an admin if you need the Nextcloud apps or the network drive.')}</p>
            </Card>
          ) : (
            <DriveSection only={only} />
          )}
          {!only && <Agents user={user} title={(x) => <Card title={tr('AI agents')}>{x}</Card>} />}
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
      toast(email.trim() ? tr('Email saved') : tr('Email removed'))
    } catch (e) {
      if (!(e instanceof DOMException && e.name === 'AbortError')) toast(errorText(e), 'error')
    } finally {
      setSaving(false)
    }
  }
  return (
    <section className="rounded-card bg-raised p-4">
      <div className="flex items-center gap-4">
        <button type="button" onClick={() => setEditing(true)} className="group relative rounded-full" aria-label={tr('Change your picture')}>
          <Avatar id={user.id} name={user.username} version={user.avatar} size={72} />
          <span className="absolute -bottom-1 -right-1 rounded-full border border-edge bg-lift p-1.5 text-soft group-hover:bg-edge">
            <Pencil className="h-3.5 w-3.5" />
          </span>
        </button>
        <div className="min-w-0 flex-1">
          <p className="truncate text-lg font-medium">{user.username}</p>
          <p className="text-read text-faint">{user.role === 'admin' ? trc('person', 'Admin') : tr('User')}</p>
        </div>
      </div>
      {user.space && <SpaceBar space={user.space} className="mt-4" />}
      {hasLimits(user.limits) && (
        <div className="mt-3">
          <p className="mb-1 text-side text-faint">{tr('Limits set by an admin:')}</p>
          <LimitsSummary eff={user.limits} skip={user.space ? ['quota'] : []} />
        </div>
      )}
      {user.expiresAt > 0 && user.role !== 'admin' && (
        <p className="mt-3 text-read text-warn">{tr('Your account works until {date}.', { date: formatDate(new Date(user.expiresAt * 1000).toISOString()) })}</p>
      )}
      <label className="mt-4 block">
        <span className="mb-1 block text-read text-soft">{tr('Email')}</span>
        <div className="flex gap-2">
          <Input type="email" value={email} placeholder="you@example.com" onChange={(e) => setEmail(e.target.value)} />
          <Button onClick={saveEmail} busy={saving} disabled={email.trim() === user.email}>
            {tr('Save')}
          </Button>
        </div>
        <span className="mt-1 block text-side text-faint">{tr('Where a link to choose a new password goes if you forget yours.')}</span>
      </label>
      {editing && (
        <AvatarEditor
          title={tr('Your picture')}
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
    <Card title={tr('Users’ folders')}>
      <label className="flex items-start gap-3 text-read">
        <input
          type="checkbox"
          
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
          {tr('Show the folder with everyone’s home folders')}
          <span className="block text-side text-faint">
            {tr('Off, you see your own files, the disks and spaces, as everyone else does. On, the home folders’ disk is listed too, here and in the Nextcloud apps.')}
          </span>
        </span>
      </label>
    </Card>
  )
}

function LanguageSection() {
  const chosen = chosenLanguage()
  const follow = LANGUAGES[browserLanguage].name
  return (
    <Card title={tr('Language')}>
      <select aria-label={tr('Language')} className="field" value={chosen ?? ''} onChange={(e) => chooseLanguage((e.target.value || null) as Language | null)}>
        <option value="">{tr('As the browser: {name}', { name: follow })}</option>
        {Object.entries(LANGUAGES).map(([id, l]) => (
          <option key={id} value={id} lang={id}>
            {l.name}
          </option>
        ))}
      </select>
      <p className="mt-2 text-side text-faint">{tr('On this device only.')} {language !== 'en' && tr('What isn’t translated yet is shown in English.')}</p>
    </Card>
  )
}

function ThemeSection() {
  const [theme, set] = useState<ThemeId>(currentTheme)
  const motion = useMotion()
  return (
    <Card title={tr('Appearance')}>
      <div role="radiogroup" aria-label={tr('Colour theme')} className="grid grid-cols-2 gap-2 sm:grid-cols-3">
        {THEMES.map((t) => (
          <button
            key={t.id}
            role="radio"
            aria-checked={theme === t.id}
            onClick={() => {
              setTheme(t.id)
              set(t.id)
            }}
            className={`flex flex-col gap-2 rounded-control border p-2 text-left text-read ${theme === t.id ? 'border-accent ring-1 ring-accent' : 'border-edge hover:bg-lift'}`}
          >
            <span className="flex h-10 overflow-hidden rounded-mark border border-white/10" style={{ background: t.swatch[0] }} aria-hidden>
              <span className="m-1.5 flex-1 rounded-mark" style={{ background: t.swatch[1] }} />
              <span className="my-3 mr-2 w-4 rounded-full" style={{ background: t.swatch[2] }} />
            </span>
            {t.label}
          </button>
        ))}
      </div>
      <p className="mt-4 mb-2 text-read font-medium">{tr('Animations')}</p>
      <Choice label={tr('Animations')} value={motion} onChange={setMotion} options={[['system', tr('Follow the system')], ['on', trc('animations', 'On')], ['off', trc('animations', 'Off')]]} />
      <p className="mt-2 text-side text-faint">{tr('On this device only.')}</p>
    </Card>
  )
}

function Card({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="rounded-card bg-raised p-4">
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
    <Card title={tr('Change password')}>
      <form
        className="space-y-3"
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          try {
            await api.changePassword(current, next, removeKeys)
            toast(removeKeys ? tr('Password changed and passkeys removed. Other devices were logged out.') : tr('Password changed. Other devices were logged out.'))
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
        <Field label={tr('Current password')}>
          <Input name="current-password" type="password" value={current} onChange={(e) => setCurrent(e.target.value)} autoComplete="current-password" required />
        </Field>
        <Field label={tr('New password (at least 8 characters)')}>
          <Input name="new-password" type="password" value={next} onChange={(e) => setNext(e.target.value)} autoComplete="new-password" minLength={8} required />
        </Field>
        {(keys.data?.length ?? 0) > 0 && (
          <label className="flex items-start gap-3 text-read">
            <input type="checkbox" checked={removeKeys} onChange={(e) => setRemoveKeys(e.target.checked)} />
            <span>
              {tr('Also remove my passkeys')}
              <span className="block text-side text-faint">{tr('Do this if a device with a passkey was lost or stolen.')}</span>
            </span>
          </label>
        )}
        <Button type="submit" variant="primary" busy={busy}>
          {tr('Change password')}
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
      <Card title={tr('Two-step verification: on')}>
        <p className="mb-3 text-read text-faint">{tr('You need a code from your authenticator app when logging in.')}</p>
        <form
          className="flex gap-2"
          onSubmit={async (e) => {
            e.preventDefault()
            try {
              await api.totpDisable(password)
              toast(tr('Two-step verification turned off'))
              qc.invalidateQueries({ queryKey: ['me'] })
            } catch (err) {
              toast(errorText(err), 'error')
            }
          }}
        >
          <Input type="password" placeholder={tr('Your password')} value={password} onChange={(e) => setPassword(e.target.value)} required />
          <Button type="submit" variant="danger">
            {tr('Turn off')}
          </Button>
        </form>
      </Card>
    )
  }

  return (
    <Card title={tr('Two-step verification')}>
      {!setup ? (
        <>
          <p className="mb-3 text-read text-faint">
            {tr('Recommended. After your password, Browsy also asks for a 6-digit code from an app such as Bitwarden, Google Authenticator or Aegis.')}
          </p>
          <Button variant="primary" onClick={async () => setSetup(await api.totpSetup())}>
            {tr('Set up')}
          </Button>
        </>
      ) : (
        <form
          className="space-y-3"
          onSubmit={async (e) => {
            e.preventDefault()
            try {
              await confirmed(() => api.totpEnable(setup.secret, code))
              toast(tr('Two-step verification is on'))
              setSetup(null)
              qc.invalidateQueries({ queryKey: ['me'] })
            } catch (err) {
              if (!cancelled(err)) toast(errorText(err), 'error')
            }
          }}
        >
          <p className="text-read text-faint">{tr('Scan this with your authenticator app, then enter the code it shows.')}</p>
          <img src={setup.qrPng} alt={tr('QR code for your authenticator app')} className="h-48 w-48 rounded-mark bg-white p-2" />
          <p className="text-side break-all text-faint">
            {rich('Or enter this key by hand: {secret}', { secret: <span className="font-mono text-soft">{setup.secret}</span> })}
          </p>
          <Field label={tr('6-digit code')}>
            <Input id="totp" name="totp" value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))} inputMode="numeric" autoComplete="one-time-code" required />
          </Field>
          <div className="flex gap-2">
            <Button type="submit" variant="primary">
              {tr('Turn on')}
            </Button>
            <Button type="button" onClick={() => setSetup(null)}>
              {tr('Cancel')}
            </Button>
          </div>
        </form>
      )}
    </Card>
  )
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
      toast(tr('Passkey added'))
      qc.invalidateQueries({ queryKey: ['passkeys'] })
    } catch (err) {
      if (!cancelled(err)) toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Card title={tr('Passkeys')}>
      <p className="mb-3 text-read text-faint">
        {tr('Log in with your fingerprint, face or device PIN instead of a password. A passkey also skips the authenticator code.')}
      </p>
      {keys.isLoading ? (
        <Spinner />
      ) : (
        <ul className="mb-3 divide-y divide-lift">
          {keys.data?.map((k) => (
            <li key={k.id} className="flex items-center gap-3 py-2">
              <KeyRound className="h-5 w-5 shrink-0 text-good" />
              <div className="min-w-0 flex-1">
                <p className="truncate text-read">{k.name}</p>
                <p className="text-side text-faint">
                  {tr('Added {date}{x}', { date: formatDate(k.createdAt), x: k.lastUsed ? tr(' · last used {date}', { date: formatDate(k.lastUsed) }) : tr(' · not used yet') })}
                </p>
              </div>
              <IconButton
                label={tr('Rename {name}', { name: k.name })}
                onClick={async () => {
                  const name = await dialogs.prompt({ title: tr('Rename passkey'), label: tr('Name'), value: k.name, confirm: tr('Rename') })
                  if (!name) return
                  await api.renamePasskey(k.id, name).catch((e) => toast(errorText(e), 'error'))
                  qc.invalidateQueries({ queryKey: ['passkeys'] })
                }}
              >
                <Pencil className="h-4 w-4" />
              </IconButton>
              <IconButton
                label={tr('Remove {name}', { name: k.name })}
                onClick={async () => {
                  const ok = await dialogs.confirm({
                    title: tr('Remove this passkey?'),
                    message: tr('“{name}” will no longer log you in. Also remove it from the device’s password manager.', { name: k.name }),
                    confirm: tr('Remove'),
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
          <KeyRound className="h-4 w-4" /> {tr('Add a passkey')}
        </Button>
      ) : (
        <p className="text-read text-warn">{tr('Passkeys need Browsy opened over HTTPS (for example through tailscale serve).')}</p>
      )}
    </Card>
  )
}

// Codes for when the phone with the passkey or the authenticator app is lost.
function RecoverySection({ user }: { user: User }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const confirmed = useConfirmed()
  const keys = useQuery({ queryKey: ['passkeys'], queryFn: api.passkeys })
  const left = useQuery({ queryKey: ['recovery-codes'], queryFn: api.recoveryCodes }).data?.left
  const [codes, setCodes] = useState<string[] | null>(null)
  if (left === undefined || (!user.totpEnabled && !keys.data?.length)) return null
  const make = async () => {
    if (left > 0 && !(await dialogs.confirm({ title: tr('Make new recovery codes?'), message: tr('The ones you have stop working.'), confirm: tr('Make new codes') }))) return
    try {
      setCodes((await confirmed(api.newRecoveryCodes)).codes)
      qc.invalidateQueries({ queryKey: ['recovery-codes'] })
    } catch (err) {
      if (!cancelled(err)) toast(errorText(err), 'error')
    }
  }
  return (
    <Card title={tr('Recovery codes')}>
      {codes ? (
        <div className="space-y-3">
          <p className="text-read text-soft">{tr('Save them now: they aren’t shown again. Each works once.')}</p>
          <RecoveryCodes username={user.username} codes={codes} />
          <Button variant="primary" onClick={() => setCodes(null)}>
            {tr('Done')}
          </Button>
        </div>
      ) : (
        <>
          <p className={cx('mb-3 text-read', left < 3 ? 'text-warn' : 'text-faint')}>
            {left === 0
              ? tr('You have none. If you lose your phone, one of these logs you in with your password.')
              : trn(left, 'One left. If you lose your phone, it logs you in with your password.', '{n} left. If you lose your phone, one of them logs you in with your password.')}
          </p>
          <Button onClick={make}>{left === 0 ? tr('Make recovery codes') : tr('Make new codes')}</Button>
        </>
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
    <Card title={tr('Logged-in browsers')}>
      <p className="mb-3 text-read text-faint">
        {tr('Where you are logged in to Browsy. Log out a browser you don’t recognise, then change your password. A login lasts at most 90 days.')}
      </p>
      {list.isLoading ? (
        <Spinner />
      ) : (
        <ul className="mb-3 divide-y divide-lift">
          {list.data?.map((s) => (
            <li key={s.id} className="flex items-center gap-3 py-2">
              <MonitorSmartphone className="h-5 w-5 shrink-0 text-accent" />
              <div className="min-w-0 flex-1">
                <p className="truncate text-read">
                  {s.device?.replace('Unknown device', tr('Unknown device')) || tr('Unknown browser')}
                  {s.current && <span className="ml-2 rounded-mark bg-good-wash px-1.5 py-0.5 text-side text-good">{tr('this one')}</span>}
                </p>
                <p className="truncate text-side text-faint">
                  {s.ip && `${s.ip} · `}{tr('logged in {date} · last used {date2}', { date: formatDate(s.created), date2: formatDate(s.lastSeen) })}
                </p>
              </div>
              {!s.current && (
                <IconButton label={tr('Log out {device}', { device: s.device })} onClick={() => end(s.id)}>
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
            toast(tr('Logged out everywhere else'))
          }}
        >
          {tr('Log out all others')}
        </Button>
      )}
    </Card>
  )
}

// only: the person has one part of Browsy, whose apps get a password there.
function DriveSection({ only }: { only: boolean }) {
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
    <Card title={only ? tr('Apps and TVs') : tr('Network drive (WebDAV)')}>
      {only ? (
        <p className="mb-3 text-read text-faint">{tr('The apps and TVs that are logged in as you. Revoke one to disconnect it.')}</p>
      ) : (
        <>
      <p className="mb-3 text-read text-faint">
        {tr('Open your disks in Windows Explorer, the Mac Finder or the iPhone Files app. Each device logs in with your username and its own app password, which you can revoke at any time. Sync apps use app passwords too.')}
      </p>
      <div className="mb-3 flex items-center gap-2 rounded-control bg-ground px-3 py-2">
        <span className="min-w-0 flex-1 truncate font-mono text-read">{url}</span>
        <CopyButton text={url} label={tr('Copy')} />
      </div>
      <details className="mb-3 text-read text-faint">
        <summary className="cursor-pointer text-soft">{tr('How to connect')}</summary>
        <ul className="mt-2 list-disc space-y-1 pl-5">
          <li>
            {rich('<b>Windows:</b> File Explorer → This PC → Map network drive, folder {url}. Windows caps single files at about 50 MB unless the limit is raised.', { url: <span className="font-mono">{url}</span>, b: (x) => <b className="text-soft">{x}</b> })}
          </li>
          <li>
            {rich('<b>Mac:</b> Finder → Go → Connect to Server (⌘K) → {url}', { url: <span className="font-mono">{url}</span>, b: (x) => <b className="text-soft">{x}</b> })}
          </li>
          <li>
            {rich('<b>iPhone / iPad:</b> Files → ⋯ → Connect to Server → {url}', { url: <span className="font-mono">{url}</span>, b: (x) => <b className="text-soft">{x}</b> })}
          </li>
          <li>{rich('Linux: in Files, Other Locations → {url}', { url: <span className="font-mono">{url.replace(/^http(s?)/, 'dav$1')}</span> })}</li>
        </ul>
        <p className="mt-2">{tr('Use the HTTPS address (tailscale serve). Most systems refuse to send passwords to plain HTTP.')}</p>
      </details>
      <details className="mb-3 text-read text-faint">
        <summary className="cursor-pointer text-soft">{tr('Sync app with offline files (Nextcloud desktop)')}</summary>
        <p className="mt-2">
          {rich('The free <b>Nextcloud desktop</b> app (Windows, Mac, Linux) works with Browsy: your disks appear in Explorer or Finder, files download when you open them, and you can keep folders offline. Install it, choose “Log in”, and enter {origin} as the server address. A browser window opens here to approve the app; it then gets its own app password, listed below.', { origin: <span className="font-mono">{location.origin}</span>, b: (x) => <b className="text-soft">{x}</b> })}
        </p>
      </details>
        </>
      )}
      {created && (
        <div className="mb-3 rounded-control bg-good-wash p-3">
          <p className="mb-2 text-read">
            {rich('App password for {name}. Copy it now: it will not be shown again.', { name: <b>{created.name}</b> })}
          </p>
          <div className="flex items-center gap-2">
            <span className="min-w-0 flex-1 font-mono text-lg tracking-wide break-all" data-testid="app-password">
              {created.password}
            </span>
            <CopyButton text={created.password} label={tr('Copy')} />
          </div>
          <Button className="mt-2" variant="ghost" onClick={() => setCreated(null)}>
            {tr('Done')}
          </Button>
        </div>
      )}
      {list.isLoading ? (
        <Spinner />
      ) : (
        !!list.data?.length && (
          <ul className="mb-3 divide-y divide-lift">
            {list.data.map((a) => (
              <li key={a.id} className="flex items-center gap-3 py-2">
                <HardDrive className="h-5 w-5 shrink-0 text-accent" />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-read">{a.name}</p>
                  <p className="text-side text-faint">
                    {a.scope && tr('Opens only {label} · ', { label: MODULES.find((m) => m.id === a.scope)?.label ?? a.scope })}{tr('Created {date}{x}', { date: formatDate(a.createdAt), x: a.lastUsed ? tr(' · last used {date}', { date: formatDate(a.lastUsed) }) : tr(' · not used yet') })}
                  </p>
                </div>
                <IconButton
                  label={tr('Revoke {name}', { name: a.name })}
                  onClick={async () => {
                    const ok = await dialogs.confirm({
                      title: tr('Revoke this app password?'),
                      message: tr('“{name}” will be disconnected.', { name: a.name }),
                      confirm: tr('Revoke'),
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
      {!only && (<form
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
        <Input placeholder={tr('Device name, e.g. Work laptop')} value={name} onChange={(e) => setName(e.target.value)} maxLength={60} required />
        <Button type="submit" busy={busy}>
          {tr('New app password')}
        </Button>
      </form>)}
    </Card>
  )
}

function WhatsNewLink() {
  const server = useQuery({ queryKey: ['version'], queryFn: api.version, staleTime: 60_000 })
  const fresh = useUnseen().length > 0
  return (
    <Link to="/whats-new" className="flex items-center gap-3 rounded-card bg-raised p-4 hover:bg-lift">
      <Sparkles className="h-5 w-5 text-accent" />
      <span className="min-w-0 flex-1">
        <span className="block">{tr('What’s new')}</span>
        <span className="block text-side text-faint">{tr('Browsy {version}', { version: server.data?.version ?? latest })}</span>
      </span>
      {fresh && <span className="rounded-mark bg-main px-2 py-0.5 text-side font-medium text-white">{tr('New')}</span>}
      <ChevronRight className="h-5 w-5 text-faint" />
    </Link>
  )
}
