import { useState } from 'react'
import { useLocation, useNavigate, useParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleCheck } from 'lucide-react'
import { api } from '../api'
import { Button, Field, Input, Spinner, errorText } from '../components/ui'
import Activate from './Activate'
import { FullScreen } from '../App'
import { rich, tr } from '../lib/i18n'

// Where an invite or password reset link leads. No login needed: the link is
// the proof. An invite goes on in Activate; a reset only changes the password.
export default function AccountLink() {
  // Behind the #, which isn't sent to the server. Links made before 1.64 have
  // it in the path.
  const { token: inPath } = useParams()
  const token = useLocation().hash.slice(1) || inPath || ''
  const navigate = useNavigate()
  const qc = useQueryClient()
  const info = useQuery({ queryKey: ['account-link', token], queryFn: () => api.accountLink(token), retry: false, refetchOnWindowFocus: false })
  const [pw, setPw] = useState('')
  const [again, setAgain] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [removeKeys, setRemoveKeys] = useState(false)
  const [done, setDone] = useState<{ username: string; totp: boolean } | null>(null)

  const card = 'w-full max-w-sm space-y-4 rounded-window border border-lift bg-raised p-6'
  const header = (
    <div className="mb-2 flex items-center gap-3">
      <img src="/icon.svg" alt="" className="h-10 w-10" />
      <h1 className="text-2xl font-semibold">{tr('Browsy')}</h1>
    </div>
  )
  const toLogin = async (username: string) => {
    await qc.resetQueries()
    navigate(`/?user=${encodeURIComponent(username)}`, { replace: true })
  }

  if (info.isLoading)
    return (
      <FullScreen>
        <Spinner className="h-8 w-8" />
      </FullScreen>
    )
  if (info.isError || !info.data)
    return (
      <FullScreen>
        <div className={card}>
          {header}
          <p className="text-soft">{tr('This link has expired or was already used.')}</p>
          <p className="text-read text-faint">{tr('Ask an admin for a new one, or use “Forgot password?” on the login page if your account has an email address.')}</p>
          <Button className="w-full" onClick={() => toLogin('')}>
            {tr('Go to the login page')}
          </Button>
        </div>
      </FullScreen>
    )
  if (info.data.kind !== 'reset')
    return (
      <FullScreen>
        <div className={card}>
          <Activate token={token} username={info.data.username} kind={info.data.kind} header={header} />
        </div>
      </FullScreen>
    )
  if (done)
    return (
      <FullScreen>
        <div className={card}>
          {header}
          <p className="flex items-center gap-2 text-lg">
            <CircleCheck className="h-6 w-6 text-good" /> {tr('Your password was changed')}
          </p>
          <p className="text-read text-faint">
            {rich('Log in as {username} with your new password', { username: <span className="text-ink">{done.username}</span> })}{done.totp ? tr(' and the code from your authenticator app') : ''}.
          </p>
          <Button variant="primary" className="w-full" onClick={() => toLogin(done.username)}>
            {tr('Log in')}
          </Button>
        </div>
      </FullScreen>
    )
  return (
    <FullScreen>
      <form
        className={card}
        onSubmit={async (e) => {
          e.preventDefault()
          setError('')
          if (pw !== again) {
            setError(tr('The two passwords are different.'))
            return
          }
          setBusy(true)
          try {
            setDone(await api.useAccountLink(token, pw, removeKeys))
          } catch (err) {
            setError(errorText(err))
          } finally {
            setBusy(false)
          }
        }}
      >
        {header}
        <p className="text-soft">
          {rich('Choose a new password for {username}.', { username: <span className="font-medium text-ink">{info.data.username}</span> })}
        </p>
        {/* Tells password managers which account the new password is for. */}
        <input type="text" name="username" autoComplete="username" value={info.data.username} readOnly hidden />
        <Field label={tr('Password (at least 8 characters)')}>
          <Input id="new-password" name="new-password" type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="new-password" minLength={8} autoFocus required />
        </Field>
        <Field label={tr('The same password again')}>
          <Input name="repeat-password" type="password" value={again} onChange={(e) => setAgain(e.target.value)} autoComplete="new-password" minLength={8} required />
        </Field>
        {(info.data.passkeys ?? 0) > 0 && (
          <label className="flex items-start gap-3 text-read">
            <input type="checkbox" checked={removeKeys} onChange={(e) => setRemoveKeys(e.target.checked)} />
            <span>
              {tr('Also remove this account’s passkeys')}
              <span className="block text-side text-faint">{tr('Do this if a device with a passkey was lost or stolen. You can add a passkey again under Account.')}</span>
            </span>
          </label>
        )}
        {error && <p className="text-read text-bad">{error}</p>}
        <Button type="submit" variant="primary" busy={busy} className="w-full">
          {tr('Change password')}
        </Button>
      </form>
    </FullScreen>
  )
}
