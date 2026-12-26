import { useState } from 'react'
import { useParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { MonitorSmartphone, TriangleAlert } from 'lucide-react'
import { api, User } from '../api'
import { Button, Field, Input, Spinner, errorText } from '../components/ui'
import { useConfirmed } from '../lib/reauth'
import { cancelled } from '../lib/webauthn'

// Approval page for the Nextcloud desktop app's browser login ("login flow v2").
export default function ConnectClient({ user }: { user: User }) {
  const { token = '' } = useParams()
  const info = useQuery({ queryKey: ['client-login', token], queryFn: () => api.clientLogin(token), retry: false })
  const [name, setName] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const confirmed = useConfirmed()
  const [error, setError] = useState('')
  const [done, setDone] = useState<'granted' | 'denied' | null>(null)
  const [appLink, setAppLink] = useState('')

  if (info.isLoading) return <Spinner className="m-8" />
  const box = 'mx-auto mt-8 max-w-md space-y-4 rounded-2xl border border-slate-800 bg-slate-900 p-6'
  if (info.isError) return <div className={box}><p className="text-red-400">{errorText(info.error)}</p></div>
  if (done === 'granted')
    return (
      <div className={box}>
        <h1 className="text-xl font-semibold">Connected</h1>
        <p className="text-slate-300">
          The app is now signed in as <b>{user.username}</b>.{' '}
          {appLink ? 'Go back to it to finish.' : 'You can close this window and go back to it.'}
        </p>
        {appLink && (
          <a
            href={appLink}
            className="flex h-11 w-full items-center justify-center rounded-lg bg-sky-600 font-medium text-white hover:bg-sky-500"
          >
            Back to the Nextcloud app
          </a>
        )}
        <p className="text-sm text-slate-400">You can disconnect it at any time under Account → app passwords.</p>
      </div>
    )
  if (done === 'denied') return <div className={box}><p>Request refused. You can close this window.</p></div>

  const d = info.data!
  const decide = async (grant: boolean) => {
    setBusy(true)
    setError('')
    try {
      if (grant) {
        const res = await confirmed(() => api.clientLoginGrant(token, name ?? d.client))
        setAppLink(res?.appLink ?? '')
      } else await api.clientLoginDeny(token)
      setDone(grant ? 'granted' : 'denied')
    } catch (e) {
      if (!cancelled(e)) setError(errorText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className={box}>
      <div className="flex items-center gap-3">
        <MonitorSmartphone className="h-8 w-8 text-sky-400" />
        <h1 className="text-xl font-semibold">Connect an app to your files?</h1>
      </div>
      <p className="text-slate-300">
        <b>{d.client}</b> wants to sync the disks you can access as <b>{user.username}</b>, with the same permissions you have.
      </p>
      <p className="text-sm text-slate-400">
        Requested from {d.ip}
        {d.outside ? ' (outside your home network)' : ''} at {new Date(d.created).toLocaleTimeString()}.
      </p>
      <p className="text-sm text-slate-400">
        Server: <span className="text-slate-200">{d.server}</span>
      </p>
      {!d.sameAddress || d.outside ? (
        <div className="flex gap-2 rounded-lg border border-red-800 bg-red-950/60 p-3 text-sm text-red-200">
          <TriangleAlert className="h-5 w-5 shrink-0" />
          <div>
            <b>Be careful.</b>{' '}
            {!d.sameAddress
              ? `This request came from a different address (${d.ip}) than the one you are on now (${d.yourIp}).`
              : 'This request came from outside your home network.'}{' '}
            If you did not just start it yourself in the app on another of your devices, press <b>Cancel</b>: whoever sent you this link would get access to all your files.
          </div>
        </div>
      ) : (
        <p className="flex gap-2 rounded-lg bg-amber-950/40 p-3 text-sm text-amber-200">
          <TriangleAlert className="h-5 w-5 shrink-0" />
          Only continue if you just started this from your own device. Someone who sent you this link could otherwise get access to your files.
        </p>
      )}
      <Field label="Device name">
        <Input value={name ?? d.client} maxLength={60} onChange={(e) => setName(e.target.value)} />
      </Field>
      {error && <p className="text-sm text-red-400">{error}</p>}
      <div className="flex justify-end gap-2">
        <Button onClick={() => decide(false)} disabled={busy}>Cancel</Button>
        <Button variant="primary" onClick={() => decide(true)} busy={busy}>Connect</Button>
      </div>
    </div>
  )
}
