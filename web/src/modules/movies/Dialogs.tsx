import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { User } from '../../api'
import { CopyButton } from '../../components/ShareDialog'
import { Button, Input, Modal, errorText } from '../../components/ui'
import { useConfirmed } from '../../lib/reauth'
import { cancelled } from '../../lib/webauthn'
import { rich, tr } from '../../lib/i18n'
import { moviesApi, type Shown } from './api'

function Copied({ label, text }: { label: string; text: string }) {
  return (
    <div>
      <p className="mb-1 text-faint">{label}</p>
      <div className="flex items-center gap-2 rounded-control bg-ground px-3 py-2">
        <span className="min-w-0 flex-1 font-mono text-base break-all">{text}</span>
        <CopyButton text={text} label={tr('Copy')} />
      </div>
    </div>
  )
}

function Step({ n, children }: { n: number; children: ReactNode }) {
  return (
    <li className="flex gap-3">
      <span aria-hidden className="w-4 shrink-0 text-right font-medium text-accent">
        {n}
      </span>
      <div className="min-w-0 flex-1 space-y-2">{children}</div>
    </li>
  )
}

export function TvDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const [code, setCode] = useState('')
  const [shown, setShown] = useState<Shown | null>(null)
  const [done, setDone] = useState('')
  const [login, setLogin] = useState<{ username: string; password: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const open = useQuery({ queryKey: ['movies', 'open'], queryFn: moviesApi.open, staleTime: 0, retry: 1 })
  const confirmed = useConfirmed()
  const qc = useQueryClient()
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true)
    setError('')
    try {
      await f()
      qc.invalidateQueries({ queryKey: ['app-passwords'] })
    } catch (e) {
      if (!cancelled(e)) setError(errorText(e))
    }
    setBusy(false)
  }
  const name = shown?.device || tr('A TV')
  return (
    <Modal title={tr('Connect a TV')} onClose={onClose}>
      <div className="space-y-5 text-read">
        <p className="text-faint">{tr('This is for the Jellyfin app on a TV, and for apps such as Swiftfin on an iPhone, an iPad or an Apple TV. They can have several servers, so the one you use now stays there.')}</p>
        <ol className="space-y-4">
          <Step n={1}>
            <p>{tr('On the TV, add a server with this address:')}</p>
            <Copied label={tr('Server address')} text={open.data === '' ? `${location.origin}/jellyfin` : (open.data ?? location.origin)} />
            {open.data === '' && (
              <p role="alert" className="text-warn">
                {rich('A TV can’t get through at this address: something in front of Browsy asks for a login first, or sends it elsewhere. Let <a>/jellyfin</a> through there without a login (Browsy has its own), or use Browsy’s address on your home network.', { a: (x) => <code>{x}</code> })}
              </p>
            )}
          </Step>
          <Step n={2}>
            <p>{tr('Choose to log in with Quick Connect. The TV shows a code of 6 digits.')}</p>
          </Step>
          <Step n={3}>
            {done ? (
              <p role="status" className="rounded-control bg-good-wash p-3">
                {tr('{device} is connected. It goes on by itself in a few seconds.', { device: done })}
              </p>
            ) : shown ? (
              <>
                <p>{shown.home ? tr('{device} is waiting, at home. Is it yours?', { device: name }) : tr('{device} is waiting, from the address {ip}. Is it yours?', { device: name, ip: shown.ip })}</p>
                <p className="text-faint">{tr('It will see your movies until you disconnect it in Account.')}</p>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="primary"
                    busy={busy}
                    onClick={() =>
                      run(async () => {
                        await confirmed(() => moviesApi.connect(code))
                        setDone(name)
                      })
                    }
                  >
                    {tr('Yes, connect it')}
                  </Button>
                  <Button onClick={() => (setShown(null), setCode(''))}>{tr('No')}</Button>
                </div>
              </>
            ) : (
              <form
                className="space-y-2"
                onSubmit={(e) => {
                  e.preventDefault()
                  run(async () => setShown(await moviesApi.look(code)))
                }}
              >
                <label htmlFor="tv-code" className="block">
                  {tr('Type that code here:')}
                </label>
                <div className="flex gap-2">
                  <Input id="tv-code" inputMode="numeric" autoComplete="off" maxLength={12} value={code} onChange={(e) => setCode(e.target.value)} className="max-w-40 font-mono tracking-widest" />
                  <Button type="submit" variant="primary" busy={busy} disabled={code.replace(/\D/g, '').length !== 6}>
                    {tr('Continue')}
                  </Button>
                </div>
              </form>
            )}
          </Step>
        </ol>
        {error && (
          <p role="alert" className="text-bad">
            {error}
          </p>
        )}
        <details>
          <summary className="cursor-pointer text-soft">{tr('On a computer, a phone or a tablet')}</summary>
          <div className="mt-3 space-y-3 text-faint">
            <p>{tr('Open Browsy in the browser there, and install it as an app if you like: Movies plays there by itself.')}</p>
            <p>{tr('Jellyfin’s own app for Windows, Android or iPhone works too: give it the address above, and log in with your Browsy username and password. It shows these pages.')}</p>
          </div>
        </details>
        <details>
          <summary className="cursor-pointer text-soft">{tr('With a password instead')}</summary>
          <div className="mt-3 space-y-3">
            <p className="text-faint">{rich('Your Browsy password doesn’t work there. This one opens your movies and nothing else. <a>Account</a> lists it under app passwords, to disconnect it.', { a: (x) => <Link to="/account" className="text-accent underline">{x}</Link> })}</p>
            {login ? (
              <div className="space-y-3 rounded-control bg-good-wash p-3">
                <Copied label={tr('Username')} text={login.username} />
                <Copied label={tr('Password. Copy it now: it will not be shown again.')} text={login.password} />
              </div>
            ) : (
              <Button busy={busy} onClick={() => run(async () => setLogin(await confirmed(() => moviesApi.app(tr('Movies app')))))}>
                {tr('Make a password for {user}', { user: user.username })}
              </Button>
            )}
          </div>
        </details>
      </div>
    </Modal>
  )
}
