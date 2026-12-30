import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, FolderPlus, X } from 'lucide-react'
import type { User } from '../../api'
import FolderPicker from '../../components/FolderPicker'
import { CopyButton } from '../../components/ShareDialog'
import { Button, IconButton, Input, LoadError, Modal, Spinner, errorText } from '../../components/ui'
import { useConfirmed } from '../../lib/reauth'
import { cancelled } from '../../lib/webauthn'
import { rich, tr } from '../../lib/i18n'
import { moviesApi, type Shown } from './api'

export function FoldersDialog({ onClose }: { onClose: () => void }) {
  const list = useQuery({ queryKey: ['movies', 'folders'], queryFn: moviesApi.folders })
  const asks = useQuery({ queryKey: ['movies', 'unknown'], queryFn: moviesApi.unknown })
  const [picking, setPicking] = useState(false)
  const [error, setError] = useState('')
  const qc = useQueryClient()
  const change = async (f: () => Promise<unknown>) => {
    setError('')
    try {
      await f()
      qc.invalidateQueries({ queryKey: ['movies'] })
      // They are found a moment later.
      setTimeout(() => qc.invalidateQueries({ queryKey: ['movies', 'films'] }), 1500)
    } catch (e) {
      setError(errorText(e))
    }
  }
  if (picking)
    return (
      <FolderPicker
        op="choose"
        title={tr('Choose a folder with movies')}
        count={1}
        initialDisk=""
        initialPath=""
        onClose={() => setPicking(false)}
        onPick={(disk, dir) => {
          setPicking(false)
          change(() => moviesApi.addFolder(disk, dir))
        }}
      />
    )
  return (
    <Modal title={tr('Movie folders')} onClose={onClose}>
      <p className="mb-3 text-read text-faint">{tr('The movies in these folders, and the folders inside them, are the library. Each folder shows as a library of its own on the TV. Each person sees the movies they can open in Files.')}</p>
      {list.isLoading && <Spinner className="m-3" />}
      {list.isError && <LoadError query={list} />}
      <ul className="mb-3">
        {list.data?.map((f) => (
          <li key={f.id} className="flex items-center gap-3 border-b border-lift py-1 text-read">
            <Folder className="h-5 w-5 shrink-0 text-accent" />
            <span className="min-w-0 flex-1 break-words">{[f.disk, f.path].filter(Boolean).join('/')}</span>
            <IconButton label={tr('Take {path} out of the library', { path: f.path || f.disk })} title={tr('Take out of the library; its files are not touched')} onClick={() => change(() => moviesApi.removeFolder(f.id))}>
              <X className="h-4 w-4" />
            </IconButton>
          </li>
        ))}
      </ul>
      {error && (
        <p role="alert" className="mb-3 text-read text-bad">
          {error}
        </p>
      )}
      <Button onClick={() => setPicking(true)}>
        <FolderPlus className="h-4 w-4" /> {tr('Add folder')}
      </Button>
      {!!asks.data?.length && (
        <details className="mt-6 text-read">
          <summary className="cursor-pointer text-soft">{tr('What the TV asked for and Browsy doesn’t know')}</summary>
          <p className="my-2 text-faint">{tr('If something doesn’t work on the TV, this helps to find out why. It goes when Browsy restarts.')}</p>
          <ul className="font-mono text-label break-all">
            {asks.data.map((a) => (
              <li key={a.what}>
                {a.what} × {a.times}
              </li>
            ))}
          </ul>
        </details>
      )}
      <div className="mt-6 flex justify-end">
        <Button variant="primary" onClick={onClose}>
          {tr('Done')}
        </Button>
      </div>
    </Modal>
  )
}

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
        <p className="text-faint">{tr('This is for the Jellyfin app on Android TV and Google TV. It can have several servers, so the one you use now stays there.')}</p>
        <ol className="space-y-4">
          <Step n={1}>
            <p>{tr('On the TV, add a server with this address:')}</p>
            <Copied label={tr('Server address')} text={`${location.origin}/jellyfin`} />
            {open.data === false && (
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
