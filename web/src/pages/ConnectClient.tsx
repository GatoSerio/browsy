import { useState } from 'react'
import { useParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { MonitorSmartphone, TriangleAlert } from 'lucide-react'
import { api, User } from '../api'
import { Button, Field, Input, Spinner, errorText } from '../components/ui'
import { useConfirmed } from '../lib/reauth'
import { cancelled } from '../lib/webauthn'
import { locale, rich, tr } from '../lib/i18n'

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
  const box = 'mx-auto mt-8 max-w-md space-y-4 rounded-window border border-lift bg-raised p-6'
  if (info.isError) return <div className={box}><p className="text-bad">{errorText(info.error)}</p></div>
  if (done === 'granted')
    return (
      <div className={box}>
        <h1 className="text-xl font-semibold">{tr('Connected')}</h1>
        <p className="text-soft">
          {rich('The app is now signed in as {username}. {x}', { username: <b>{user.username}</b>, x: appLink ? tr('Go back to it to finish.') : tr('You can close this window and go back to it.') })}
        </p>
        {appLink && (
          <a
            href={appLink}
            className="flex h-11 w-full items-center justify-center rounded-control bg-main font-medium text-white hover:bg-main/85"
          >
            {tr('Back to the Nextcloud app')}
          </a>
        )}
        <p className="text-read text-faint">{tr('You can disconnect it at any time under Account → app passwords.')}</p>
      </div>
    )
  if (done === 'denied') return <div className={box}><p>{tr('Request refused. You can close this window.')}</p></div>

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
        <MonitorSmartphone className="h-8 w-8 text-accent" />
        <h1 className="text-xl font-semibold">{tr('Connect an app to your files?')}</h1>
      </div>
      <p className="text-soft">
        {rich('{client} wants to sync the disks you can access as {username}, with the same permissions you have.', { client: <b>{d.client}</b>, username: <b>{user.username}</b> })}
      </p>
      <p className="text-read text-faint">
        {tr('Requested from {ip}{x} at {x2}.', { ip: d.ip, x: d.outside ? tr(' (outside your home network)') : '', x2: new Date(d.created).toLocaleTimeString(locale) })}
      </p>
      <p className="text-read text-faint">
        {rich('Server: {server}', { server: <span className="text-soft">{d.server}</span> })}
      </p>
      {!d.sameAddress || d.outside ? (
        <div className="flex gap-2 rounded-control bg-bad-wash p-3 text-read text-bad">
          <TriangleAlert className="h-5 w-5 shrink-0" />
          <div>
            {rich('<b>Be careful.</b> {x} If you did not just start it yourself in the app on another of your devices, press <b2>Cancel</b2>: whoever sent you this link would get access to all your files.', { x: !d.sameAddress
              ? tr('This request came from a different address ({ip}) than the one you are on now ({yourIp}).', { ip: d.ip, yourIp: d.yourIp })
              : tr('This request came from outside your home network.'), b: (x) => <b>{x}</b>, b2: (x) => <b>{x}</b> })}
          </div>
        </div>
      ) : (
        <p className="flex gap-2 rounded-control bg-warn-wash p-3 text-read text-warn">
          <TriangleAlert className="h-5 w-5 shrink-0" />
          {tr('Only continue if you just started this from your own device. Someone who sent you this link could otherwise get access to your files.')}
        </p>
      )}
      <Field label={tr('Device name')}>
        <Input value={name ?? d.client} maxLength={60} onChange={(e) => setName(e.target.value)} />
      </Field>
      {error && <p className="text-read text-bad">{error}</p>}
      <div className="flex justify-end gap-2">
        <Button onClick={() => decide(false)} disabled={busy}>{tr('Cancel')}</Button>
        <Button variant="primary" onClick={() => decide(true)} busy={busy}>{tr('Connect')}</Button>
      </div>
    </div>
  )
}
