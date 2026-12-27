import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { Folder, FolderPlus, X } from 'lucide-react'
import type { User } from '../../api'
import FolderPicker from '../../components/FolderPicker'
import { CopyButton } from '../../components/ShareDialog'
import { Button, IconButton, LoadError, Modal, Spinner, errorText } from '../../components/ui'
import { useConfirmed } from '../../lib/reauth'
import { cancelled } from '../../lib/webauthn'
import { musicApi } from './api'
import { useRun } from './parts'
import { WikipediaSettings } from './Artist'
import { PlacesSettings } from './Edit'
import { rich, tr } from '../../lib/i18n'

const refresh = (qc: ReturnType<typeof useQueryClient>) => qc.invalidateQueries({ queryKey: ['music'] })

export function FoldersDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const admin = user.role === 'admin'
  const list = useQuery({ queryKey: ['music', 'folders'], queryFn: musicApi.folders, enabled: admin })
  const mine = useQuery({ queryKey: ['music', 'mine'], queryFn: musicApi.myFolders })
  const [picking, setPicking] = useState(false)
  const qc = useQueryClient()
  const run = useRun()
  const change = (f: () => Promise<unknown>) =>
    run(async () => {
      await f()
      refresh(qc)
    })
  if (picking)
    return (
      <FolderPicker
        op="choose"
        title={tr('Choose a folder with music')}
        count={1}
        initialDisk=""
        initialPath=""
        onClose={() => setPicking(false)}
        onPick={(disk, dir) => {
          setPicking(false)
          change(() => musicApi.addFolder(disk, dir))
        }}
      />
    )
  return (
    <Modal title={tr('Music folders')} onClose={onClose}>
      <div className="two">
        {admin && (
          <div>
            <p className="mb-3 text-read text-faint">{tr('The songs in these folders, and the folders inside them, are the library. Each person hears those they can open in Files, so a folder of their own is given in Admin, Users.')}</p>
            {list.isLoading && <Spinner className="m-3" />}
            {list.isError && <LoadError query={list} />}
            <ul className="mb-3">
              {list.data?.map((f) => (
                <li key={f.id} className="flex items-center gap-3 border-b border-lift py-1 text-read">
                  <Folder className="h-5 w-5 shrink-0 text-accent" />
                  <span className="min-w-0 flex-1 break-words">{[f.disk, f.path].filter(Boolean).join('/')}</span>
                  <IconButton label={tr('Take {path} out of the library', { path: f.path || f.disk })} title={tr('Take out of the library; its files are not touched')} onClick={() => change(() => musicApi.removeFolder(f.id))}>
                    <X className="h-4 w-4" />
                  </IconButton>
                </li>
              ))}
            </ul>
            <div className="flex flex-wrap gap-2">
              <Button onClick={() => setPicking(true)}>
                <FolderPlus className="h-4 w-4" /> {tr('Add folder')}
              </Button>
              {!!list.data?.length && (
                <Button title={tr('Changes show by themselves; this looks at every file now')} onClick={() => change(musicApi.scan)}>
                  {tr('Look for changes')}
                </Button>
              )}
            </div>
          </div>
        )}
        {admin && (
          <div className="tall">
            <WikipediaSettings />
            <PlacesSettings />
          </div>
        )}
        {!!mine.data?.length && (
          <section aria-labelledby="mine" className="mt-6">
            <h3 id="mine" className="mb-1 font-medium">
              {tr('In your library')}
            </h3>
            <p className="mb-2 text-read text-faint">{tr('Untick a folder to leave it out of your own library, here and in your apps.')}</p>
            {mine.data.map((f) => (
              <label key={f.id} className="flex min-h-10 items-center gap-3 text-read">
                <input type="checkbox" checked={!f.hidden} onChange={() => change(() => musicApi.hideFolder(f.id, !f.hidden))} />
                <span className="min-w-0 break-words">{f.name}</span>
              </label>
            ))}
          </section>
        )}
      </div>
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

export function AppsDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const [login, setLogin] = useState<{ username: string; password: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const confirmed = useConfirmed()
  const qc = useQueryClient()
  return (
    <Modal title={tr('Music apps')} onClose={onClose}>
      <div className="two space-y-4 text-read">
        <div className="space-y-4">
          <p className="text-faint">{tr('Listen on your phone, TV or computer with any Subsonic app, such as Symfonium, Amperfy, Feishin or play:Sub. Where it asks for the kind of server, choose OpenSubsonic or Subsonic.')}</p>
          <Copied label={tr('Server address')} text={location.origin} />
          <Copied label={tr('Username')} text={login?.username ?? user.username} />
          {login ? (
            <div className="rounded-control bg-good-wash p-3">
              <Copied label={tr('Password. Copy it now: it will not be shown again.')} text={login.password} />
            </div>
          ) : (
            <Button
              busy={busy}
              onClick={async () => {
                setBusy(true)
                setError('')
                try {
                  setLogin(await confirmed(() => musicApi.app(tr('Music app'))))
                  qc.invalidateQueries({ queryKey: ['app-passwords'] })
                } catch (e) {
                  if (!cancelled(e)) setError(errorText(e))
                }
                setBusy(false)
              }}
            >
              {tr('Make a password for it')}
            </Button>
          )}
          {error && (
            <p role="alert" className="text-bad">
              {error}
            </p>
          )}
        </div>
        <p className="text-faint">
          {rich('Your Browsy password doesn’t work there. This one opens your music and nothing else. Make one for each app; <a>Account</a> lists them under app passwords, to disconnect one. Programs that look after the music, such as taggers, connect the same way.', { a: (x) => <Link to="/account" className="text-accent underline">{x}</Link> })}
        </p>
      </div>
    </Modal>
  )
}
