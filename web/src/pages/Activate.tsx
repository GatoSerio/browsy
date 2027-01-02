import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { KeyRound, Smartphone } from 'lucide-react'
import { api, ApiError, type Activation } from '../api'
import RecoveryCodes from '../components/RecoveryCodes'
import { Button, Field, Input, errorText } from '../components/ui'
import { deviceName } from '../lib/device'
import { rich, tr } from '../lib/i18n'
import { cancelled, createPasskey, passkeysSupported } from '../lib/webauthn'

// The first login, with an invite: a password, a second factor and recovery
// codes, in that order. The link isn't spent by opening it, only by finishing:
// what is chosen here is kept by the server for a quarter of an hour and
// written to the account at the end (internal/api/activation.go).
export default function Activate({ token, username, kind, header }: { token: string; username: string; kind: 'invite' | 'enroll'; header: React.ReactNode }) {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [at, setAt] = useState<Activation | null>(null)
  const [codes, setCodes] = useState<string[] | null>(null)
  const [skipped, setSkipped] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  // Going to the authenticator app can make a phone load this page again.
  useEffect(() => {
    api.activation().then(
      (a) => a.username === username && setAt((now) => now ?? a),
      () => {}, // none under way
    )
  }, [username])

  const run = (fn: () => Promise<unknown>) => async () => {
    setError('')
    setBusy(true)
    try {
      await fn()
    } catch (e) {
      if (e instanceof ApiError && e.data.activationEnded) {
        setAt(null)
        setCodes(null)
      }
      if (!cancelled(e)) setError(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  const refresh = async () => setAt(await api.activation())
  const finish = run(async () => {
    await api.activateFinish()
    await qc.resetQueries()
    navigate('/', { replace: true })
  })
  const says = error && <p role="alert" className="text-read text-bad">{error}</p>

  if (!at)
    return (
      <>
        {header}
        <p className="text-soft">
          {kind === 'invite'
            ? rich('Welcome, {username}. This sets up your account:', { username: <span className="font-medium text-ink">{username}</span> })
            : rich('{username}, this sets up your login again:', { username: <span className="font-medium text-ink">{username}</span> })}
        </p>
        <ol className="list-decimal space-y-1 pl-5 text-read text-soft">
          <li>{tr('You choose a password.')}</li>
          <li>{tr('You add a second step, on your phone or this device.')}</li>
          <li>{tr('You keep recovery codes, for when you lose it.')}</li>
        </ol>
        <p className="text-side text-faint">
          {kind === 'invite'
            ? tr('You have 15 minutes once you start. If you stop halfway, open the link again.')
            : tr('You have 15 minutes once you start. Until you finish, nothing changes. Then your old passkeys and codes stop working, and you are logged out everywhere else.')}
        </p>
        {says}
        <Button variant="primary" className="w-full" busy={busy} onClick={run(async () => setAt(await api.activateStart(token)))}>
          {tr('Start')}
        </Button>
      </>
    )

  if (!at.password)
    return (
      <>
        {header}
        <Password username={username} busy={busy} onChoose={(pw) => run(async () => (await api.activatePassword(pw), await refresh()))()} onError={setError} />
        {says}
      </>
    )

  if (!at.factor && !skipped)
    return (
      <>
        {header}
        <SecondStep at={at} busy={busy} run={run} onDone={refresh} onSkip={() => setSkipped(true)} />
        {says}
      </>
    )

  if (at.factor && !codes)
    return (
      <>
        {header}
        <h2 className="text-lg font-semibold">{tr('Recovery codes')}</h2>
        <p className="text-read text-soft">{tr('If you lose your phone, one of these logs you in with your password. Keep them where you can find them without it, such as a password manager or on paper.')}</p>
        {says}
        <Button variant="primary" className="w-full" busy={busy} onClick={run(async () => setCodes((await api.activateCodes()).codes))}>
          {tr('Show my codes')}
        </Button>
      </>
    )
  return (
    <>
      {header}
      {codes ? (
        <>
          <h2 className="text-lg font-semibold">{tr('Recovery codes')}</h2>
          <p className="text-read text-soft">{tr('Save them now: they aren’t shown again. Each works once.')}</p>
          <RecoveryCodes username={username} codes={codes} />
        </>
      ) : (
        <p className="text-read text-soft">{tr('You can add a second step later, under Account.')}</p>
      )}
      {says}
      <Button variant="primary" className="w-full" busy={busy} onClick={finish}>
        {codes ? tr('I saved them: start using Browsy') : tr('Start using Browsy')}
      </Button>
    </>
  )
}

function Password({ username, busy, onChoose, onError }: { username: string; busy: boolean; onChoose: (pw: string) => void; onError: (e: string) => void }) {
  const [pw, setPw] = useState('')
  const [again, setAgain] = useState('')
  return (
    <form
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (pw !== again) onError(tr('The two passwords are different.'))
        else onChoose(pw)
      }}
    >
      <h2 className="text-lg font-semibold">{tr('Choose a password')}</h2>
      {/* Tells password managers which account the new password is for. */}
      <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
      <Field label={tr('Password (at least 8 characters)')}>
        <Input id="new-password" name="new-password" type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="new-password" minLength={8} autoFocus required />
      </Field>
      <Field label={tr('The same password again')}>
        <Input name="repeat-password" type="password" value={again} onChange={(e) => setAgain(e.target.value)} autoComplete="new-password" minLength={8} required />
      </Field>
      <Button type="submit" variant="primary" busy={busy} className="w-full">
        {tr('Continue')}
      </Button>
    </form>
  )
}

function SecondStep({ at, busy, run, onDone, onSkip }: { at: Activation; busy: boolean; run: (fn: () => Promise<unknown>) => () => Promise<void>; onDone: () => Promise<void>; onSkip: () => void }) {
  const [setup, setSetup] = useState<{ secret: string; qrPng: string } | null>(null)
  const [code, setCode] = useState('')
  const passkeys = at.passkeyHere && passkeysSupported()
  if (setup)
    return (
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          void run(async () => {
            try {
              await api.activateTotp(code)
            } catch (err) {
              setCode('')
              throw err
            }
            await onDone()
          })()
        }}
      >
        <h2 className="text-lg font-semibold">{tr('Authenticator app')}</h2>
        <p className="text-read text-faint">{tr('Scan this with your authenticator app, then enter the code it shows.')}</p>
        <img src={setup.qrPng} alt={tr('QR code for your authenticator app')} className="h-48 w-48 rounded-mark bg-white p-2" />
        <p className="text-side break-all text-faint">{rich('Or enter this key by hand: {secret}', { secret: <span className="font-mono text-soft">{setup.secret}</span> })}</p>
        <input type="text" name="username" autoComplete="username" value={at.username} readOnly hidden />
        <Field label={tr('6-digit code')}>
          <Input id="totp" name="totp" value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))} inputMode="numeric" autoComplete="one-time-code" autoFocus required />
        </Field>
        <div className="flex gap-2">
          <Button type="submit" variant="primary" busy={busy}>
            {tr('Continue')}
          </Button>
          <Button type="button" onClick={() => setSetup(null)}>
            {tr('Back')}
          </Button>
        </div>
      </form>
    )
  return (
    <div className="space-y-4">
      <h2 className="text-lg font-semibold">{tr('Add a second step')}</h2>
      <p className="text-read text-soft">{tr('So that your password alone isn’t enough for someone who finds it out.')}</p>
      {passkeys && (
        <div className="space-y-1">
          <Button
            variant="primary"
            className="w-full"
            busy={busy}
            onClick={run(async () => {
              const begin = await api.activatePasskeyBegin()
              await api.activatePasskeyFinish(begin.id, deviceName(), await createPasskey(begin.options))
              await onDone()
            })}
          >
            <KeyRound className="h-4 w-4" /> {tr('Add a passkey')}
          </Button>
          <p className="text-side text-faint">{tr('Your fingerprint, face or device PIN. It works at this address only: {host}', { host: location.host })}</p>
        </div>
      )}
      <div className="space-y-1">
        <Button variant={passkeys ? undefined : 'primary'} className="w-full" disabled={busy} onClick={run(async () => setSetup(await api.activateTotpSetup()))}>
          <Smartphone className="h-4 w-4" /> {tr('Use an authenticator app')}
        </Button>
        <p className="text-side text-faint">{tr('An app that shows a 6-digit code, such as Bitwarden, Google Authenticator or Aegis.')}</p>
      </div>
      {!at.factorNeeded && (
        <button type="button" className="w-full text-center text-read text-accent hover:underline" onClick={onSkip}>
          {tr('Not now')}
        </button>
      )}
    </div>
  )
}
