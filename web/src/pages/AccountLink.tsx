import { useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleCheck } from 'lucide-react'
import { api } from '../api'
import { Button, Field, Input, Spinner, errorText } from '../components/ui'
import { FullScreen } from '../App'

// Where an invite or password reset link leads: the person chooses their
// password. No login needed: the link is the proof.
export default function AccountLink() {
  const { token = '' } = useParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const info = useQuery({ queryKey: ['account-link', token], queryFn: () => api.accountLink(token), retry: false, refetchOnWindowFocus: false })
  const [pw, setPw] = useState('')
  const [again, setAgain] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [removeKeys, setRemoveKeys] = useState(false)
  const [done, setDone] = useState<{ username: string; totp: boolean } | null>(null)

  const card = 'w-full max-w-sm space-y-4 rounded-2xl border border-slate-800 bg-slate-900 p-6'
  const header = (
    <div className="mb-2 flex items-center gap-3">
      <img src="/icon.svg" alt="" className="h-10 w-10" />
      <h1 className="text-2xl font-semibold">Browsy</h1>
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
          <p className="text-slate-300">This link has expired or was already used.</p>
          <p className="text-sm text-slate-400">Ask an admin for a new one{''}, or use “Forgot password?” on the login page if your account has an email address.</p>
          <Button className="w-full" onClick={() => toLogin('')}>
            Go to the login page
          </Button>
        </div>
      </FullScreen>
    )
  const invite = info.data.kind === 'invite'
  if (done)
    return (
      <FullScreen>
        <div className={card}>
          {header}
          <p className="flex items-center gap-2 text-lg">
            <CircleCheck className="h-6 w-6 text-emerald-400" /> {invite ? 'Your account is ready' : 'Your password was changed'}
          </p>
          <p className="text-sm text-slate-400">
            Log in as <span className="text-slate-100">{done.username}</span> with your new password{done.totp ? ' and the code from your authenticator app' : ''}.
          </p>
          <Button variant="primary" className="w-full" onClick={() => toLogin(done.username)}>
            Log in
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
            setError('The two passwords are different.')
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
        <p className="text-slate-300">
          {invite ? (
            <>
              Welcome, <span className="font-medium text-slate-50">{info.data.username}</span>. Choose a password for your account.
            </>
          ) : (
            <>
              Choose a new password for <span className="font-medium text-slate-50">{info.data.username}</span>.
            </>
          )}
        </p>
        {/* Tells password managers which account the new password is for. */}
        <input type="text" name="username" autoComplete="username" value={info.data.username} readOnly hidden />
        <Field label="Password (at least 8 characters)">
          <Input type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="new-password" minLength={8} autoFocus required />
        </Field>
        <Field label="The same password again">
          <Input type="password" value={again} onChange={(e) => setAgain(e.target.value)} autoComplete="new-password" minLength={8} required />
        </Field>
        {!invite && (info.data.passkeys ?? 0) > 0 && (
          <label className="flex items-start gap-3 text-sm">
            <input type="checkbox" className="mt-0.5 h-4 w-4" checked={removeKeys} onChange={(e) => setRemoveKeys(e.target.checked)} />
            <span>
              Also remove this account’s passkeys
              <span className="block text-xs text-slate-400">Do this if a device with a passkey was lost or stolen. You can add a passkey again under Account.</span>
            </span>
          </label>
        )}
        {error && <p className="text-sm text-red-400">{error}</p>}
        <Button type="submit" variant="primary" busy={busy} className="w-full">
          {invite ? 'Start using Browsy' : 'Change password'}
        </Button>
      </form>
    </FullScreen>
  )
}
