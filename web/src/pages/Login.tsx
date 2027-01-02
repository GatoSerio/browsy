import { useState } from 'react'
import { KeyRound } from 'lucide-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router'
import { api, ApiError } from '../api'
import { Button, Field, Input, errorText } from '../components/ui'
import { FullScreen } from '../App'
import { cancelled, getPasskey, passkeysSupported } from '../lib/webauthn'
import { tr } from '../lib/i18n'

export default function Login() {
  const qc = useQueryClient()
  const [params] = useSearchParams()
  const canReset = useQuery({ queryKey: ['setup'], queryFn: api.setupNeeded }).data?.canReset ?? false
  const [forgot, setForgot] = useState(false)
  const [sent, setSent] = useState('')
  const [username, setUsername] = useState(params.get('user') ?? '')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [needCode, setNeedCode] = useState(false)
  // A recovery code instead: chosen, or all there is for someone with a passkey.
  const [recovery, setRecovery] = useState(false)
  const [recoveryOnly, setRecoveryOnly] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api.login(username, password, needCode ? code : undefined)
      await qc.resetQueries()
    } catch (err) {
      if (err instanceof ApiError && err.data.totpRequired) {
        if (needCode) setError(errorText(err))
        setNeedCode(true)
        if (err.data.recoveryOnly) {
          setRecovery(true)
          setRecoveryOnly(true)
        }
        setCode('')
      } else {
        setError(errorText(err))
      }
    } finally {
      setBusy(false)
    }
  }

  const passkey = async () => {
    setBusy(true)
    setError('')
    try {
      const begin = await api.passkeyLoginBegin()
      const cred = await getPasskey(begin.options)
      await api.passkeyLoginFinish(begin.id, cred)
      await qc.resetQueries()
    } catch (err) {
      if (!cancelled(err)) setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  if (forgot)
    return (
      <FullScreen>
        <form
          className="w-full max-w-sm space-y-4 rounded-window bg-raised p-6"
          onSubmit={async (e) => {
            e.preventDefault()
            setBusy(true)
            setError('')
            try {
              setSent((await api.forgotPassword(username)).message)
            } catch (err) {
              setError(errorText(err))
            } finally {
              setBusy(false)
            }
          }}
        >
          <div className="mb-2 flex items-center gap-3">
            <img src="/icon.svg" alt="" className="h-10 w-10" />
            <h1 className="text-2xl font-semibold">{tr('Forgot password')}</h1>
          </div>
          {sent ? (
            <p className="text-read text-soft">{sent}. {tr('Check your email (and its spam folder); the link works for an hour.')}</p>
          ) : (
            <>
              <p className="text-read text-faint">{tr('Enter your username or email. If your account has an email address, a link to choose a new password is sent there.')}</p>
              <Field label={tr('Username or email')}>
                <Input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" autoCapitalize="off" autoFocus required />
              </Field>
              {error && <p className="text-read text-bad">{error}</p>}
              <Button type="submit" variant="primary" busy={busy} className="w-full">
                {tr('Send link')}
              </Button>
            </>
          )}
          <button type="button" className="w-full text-center text-read text-accent hover:underline" onClick={() => (setForgot(false), setSent(''), setError(''))}>
            {tr('Back to login')}
          </button>
        </form>
      </FullScreen>
    )

  return (
    <FullScreen>
      <form onSubmit={submit} method="post" action="/api/auth/login" className="w-full max-w-sm space-y-4 rounded-window bg-raised p-6">
        <div className="mb-2 flex items-center gap-3">
          <img src="/icon.svg" alt="" className="h-10 w-10" />
          <h1 className="text-2xl font-semibold">{tr('Browsy')}</h1>
        </div>
        {!needCode ? (
          <>
            <Field label={tr('Username')}>
              <Input
                id="username"
                name="username"
                type="text"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                autoComplete="username"
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                placeholder={tr('Username')}
                autoFocus={!username}
                required
              />
            </Field>
            <Field label={tr('Password')}>
              <Input
                id="password"
                name="password"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                autoComplete="current-password"
                placeholder={tr('Password')}
                autoFocus={!!username}
                required
              />
            </Field>
          </>
        ) : recovery ? (
          <Field label={tr('Recovery code')}>
            <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
            <Input key="recovery" name="recovery-code" type="text" placeholder="ABCD-EFGH-JKLM-NPQR" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="off" autoCapitalize="characters" autoCorrect="off" spellCheck={false} className="font-mono" autoFocus required />
            {recoveryOnly && <p className="mt-1 text-side text-faint">{tr('Or go back and log in with your passkey.')}</p>}
          </Field>
        ) : (
          <Field label={tr('Code from your authenticator app')}>
            {/* Tells password managers which account the code is for. */}
            <input type="text" name="username" autoComplete="username" value={username} readOnly hidden />
            <Input
              id="totp"
              name="totp"
              type="text"
              placeholder={tr('6-digit code')}
              value={code}
              onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
              inputMode="numeric"
              pattern="[0-9]*"
              autoComplete="one-time-code"
              autoFocus
              required
            />
          </Field>
        )}
        {error && <p className="text-read text-bad">{error}</p>}
        <Button type="submit" variant="primary" busy={busy} className="w-full">
          {needCode ? tr('Verify') : tr('Log in')}
        </Button>
        {needCode && !recoveryOnly && (
          <button type="button" className="w-full text-center text-read text-accent hover:underline" onClick={() => (setRecovery(!recovery), setCode(''), setError(''))}>
            {recovery ? tr('Use your authenticator app') : tr('Lost your phone? Use a recovery code')}
          </button>
        )}
        {needCode && (
          <button type="button" className="w-full text-center text-read text-accent hover:underline" onClick={() => (setNeedCode(false), setRecovery(false), setRecoveryOnly(false), setCode(''), setPassword(''), setError(''))}>
            {tr('Log in as someone else')}
          </button>
        )}
        {!needCode && canReset && (
          <button type="button" className="w-full text-center text-read text-accent hover:underline" onClick={() => (setForgot(true), setError(''))}>
            {tr('Forgot password?')}
          </button>
        )}
        {!needCode && passkeysSupported() && (
          <>
            <div className="flex items-center gap-3 text-side text-faint">
              <span className="h-px flex-1 bg-lift" /> {tr('or')} <span className="h-px flex-1 bg-lift" />
            </div>
            <Button type="button" onClick={passkey} disabled={busy} className="w-full">
              <KeyRound className="h-4 w-4" /> {tr('Log in with a passkey')}
            </Button>
          </>
        )}
      </form>
    </FullScreen>
  )
}
