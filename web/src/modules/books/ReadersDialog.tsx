import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { CircleCheck, TabletSmartphone, TriangleAlert } from 'lucide-react'
import { CopyButton } from '../../components/ShareDialog'
import { Button, Field, Input, Modal, errorText } from '../../components/ui'
import { useConfirmed } from '../../lib/reauth'
import { formatDate } from '../../lib/format'
import { cancelled } from '../../lib/webauthn'
import { booksApi, type Reader } from './api'
import { rich, tr, trn } from '../../lib/i18n'

// Connecting an e-reader (its own browser, with a code) or a reading app
// (OPDS, with an app password).
export default function ReadersDialog({ onClose }: { onClose: () => void }) {
  return (
    <Modal title={tr('E-readers')} onClose={onClose}>
      <div className="two">
        <Kobo />
        <hr className="my-6 border-lift" />
        <KoboSync />
        <hr className="my-6 border-lift" />
        <Apps />
        <hr className="my-6 border-lift" />
        <Kindle />
      </div>
      <p className="mt-6 text-read text-faint">
        {rich('A Kobo or an app connected here opens your books and nothing else. <a>Account</a> lists them under app passwords, to disconnect one.', { a: (x) => <Link to="/account" className="text-accent underline">{x}</Link> })}
      </p>
    </Modal>
  )
}

function Address({ url }: { url: string }) {
  return (
    <div className="flex items-center gap-2 rounded-control bg-ground px-3 py-2">
      <span className="min-w-0 flex-1 font-mono text-read break-all">{url}</span>
      <CopyButton text={url} label={tr('Copy')} />
    </div>
  )
}

function Kobo() {
  const [code, setCode] = useState('')
  const [reader, setReader] = useState<Reader | null>(null)
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const confirmed = useConfirmed()
  const qc = useQueryClient()
  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (e) {
      if (!cancelled(e)) setError(errorText(e))
    }
    setBusy(false)
  }

  return (
    <section aria-labelledby="kobo">
      <h3 id="kobo" className="mb-2 font-medium">
        {tr('Kobo and other e-readers, in their browser')}
      </h3>
      {done ? (
        <p role="status" className="flex gap-2 text-read text-good">
          <CircleCheck className="h-5 w-5 shrink-0" /> {tr('Connected. Your books show on the e-reader in a few seconds.')}
        </p>
      ) : reader ? (
        <div className="space-y-3 text-read">
          <p>
            {reader.name === 'Kobo' ? tr('Connect this Kobo to your books? It asked from {ip}', { ip: reader.ip }) : tr('Connect this e-reader to your books? It asked from {ip}', { ip: reader.ip })}
            {reader.outside ? tr(', outside your home network') : ''}.
          </p>
          {(reader.outside || !reader.sameNetwork) && (
            <p className="flex gap-2 rounded-control bg-warn-wash p-3 text-warn">
              <TriangleAlert className="h-5 w-5 shrink-0" />
              {reader.sameNetwork ? tr('Only continue if the code is on an e-reader of yours.') : tr('It is on another network than you are now. Only continue if the code is on an e-reader of yours, not one someone sent you.')}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button onClick={() => setReader(null)} disabled={busy}>
              {tr('Cancel')}
            </Button>
            <Button
              variant="primary"
              busy={busy}
              onClick={() =>
                run(async () => {
                  await confirmed(() => booksApi.connectReader(code))
                  qc.invalidateQueries({ queryKey: ['app-passwords'] })
                  setDone(true)
                })
              }
            >
              {tr('Connect')}
            </Button>
          </div>
        </div>
      ) : (
        <form
          className="space-y-3 text-read"
          onSubmit={(e) => {
            e.preventDefault()
            run(async () => setReader(await booksApi.checkReader(code)))
          }}
        >
          <p className="text-faint">{tr('On a Kobo, open More, Beta features, Web browser, and go to:')}</p>
          <Address url={`${location.origin}/kobo`} />
          <div className="flex items-end gap-2">
            <div className="min-w-0 flex-1">
              <Field label={tr('Code on the e-reader')}>
                <Input value={code} onChange={(e) => setCode(e.target.value.toUpperCase())} maxLength={10} required autoComplete="off" autoCapitalize="characters" spellCheck={false} className="font-mono tracking-widest" />
              </Field>
            </div>
            <Button type="submit" busy={busy}>
              {tr('Continue')}
            </Button>
          </div>
        </form>
      )}
      {error && (
        <p role="alert" className="mt-2 text-read text-bad">
          {error}
        </p>
      )}
    </section>
  )
}

// The Kobo's own Sync button: the books of the shelves chosen here arrive by
// themselves. The Kobo is told the address over USB.
function KoboSync() {
  const qc = useQueryClient()
  const shelves = useQuery({ queryKey: ['books', 'shelves'], queryFn: booksApi.shelves })
  const chosen = useQuery({ queryKey: ['books', 'kobo-shelves'], queryFn: booksApi.koboShelves })
  const kobos = useQuery({ queryKey: ['books', 'kobos'], queryFn: booksApi.kobos })
  const [line, setLine] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const confirmed = useConfirmed()
  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (e) {
      if (!cancelled(e)) setError(errorText(e))
    }
    setBusy(false)
  }
  return (
    <section aria-labelledby="kobo-sync" className="tall space-y-3 text-read">
      <h3 id="kobo-sync" className="text-base font-medium">
        {tr('Kobo, with its Sync button')}
      </h3>
      <p className="text-faint">{tr('The books on the shelves you choose arrive on your Kobo when it syncs, and each shelf is a collection there. EPUB, AZW3 and MOBI books go. How far you read on the Kobo shows here.')}</p>
      {!!kobos.data?.length && (
        <ul aria-label={tr('Your Kobos')} className="divide-y divide-lift rounded-control bg-lift/50">
          {kobos.data.map((k) => (
            <li key={k.id} className="flex items-center gap-3 px-3 py-2">
              <TabletSmartphone className="h-5 w-5 shrink-0 text-accent" />
              <div className="min-w-0 flex-1">
                <p>{k.model ? tr('Kobo {model}', { model: k.model }) : 'Kobo'}</p>
                <p className="text-side text-faint">
                  {k.synced ? tr('Last synced {date}', { date: formatDate(new Date(k.synced * 1000).toISOString()) }) : tr('Not synced yet')} · {k.books} {trn(k.books, 'book', 'books')}
                  {k.firmware && tr(' · version {firmware}', { firmware: k.firmware })}
                </p>
              </div>
              <Button
                variant="ghost"
                disabled={busy}
                aria-label={tr('Remove {x} from this list', { x: k.model ? tr('Kobo {model}', { model: k.model }) : 'Kobo' })}
                title={tr('Remove from this list. If it syncs again, it comes back: to disconnect it, revoke it in Account.')}
                onClick={() => run(async () => void qc.setQueryData(['books', 'kobos'], await booksApi.unlistKobo(k.id)))}
              >
                {tr('Remove')}
              </Button>
            </li>
          ))}
        </ul>
      )}
      {shelves.data?.length === 0 && <p>{tr('You have no shelves yet. Make one in Books, Shelves.')}</p>}
      {chosen.data && !!shelves.data?.length && (
        <fieldset disabled={busy}>
          <legend className="mb-1">{tr('Shelves on your Kobo')}</legend>
          <ul>
            {shelves.data.map((s) => (
              <li key={s.id}>
                <label className="flex min-h-10 items-center gap-3">
                  <input
                    type="checkbox"
                    
                   checked={chosen.data.includes(s.id)}
                    onChange={(e) => {
                      const on = e.target.checked
                      const was = chosen.data
                      const show = (ids: number[]) => qc.setQueryData(['books', 'kobo-shelves'], ids)
                      show(on ? [...was, s.id] : was.filter((id) => id !== s.id))
                      run(async () => {
                        try {
                          show(await booksApi.setKoboShelf(s.id, on))
                        } catch (err) {
                          show(was)
                          throw err
                        }
                      })
                    }}
                  />
                  <span className="min-w-0 flex-1 break-words">
                    {s.name} <span className="text-faint">({s.books})</span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
        </fieldset>
      )}
      {line ? (
        <div className="space-y-3 rounded-control bg-good-wash p-3">
          <p>{tr('This line is for one Kobo. Copy it now: it will not be shown again. Whoever has it can open your books.')}</p>
          <div className="flex items-center gap-2">
            <span className="min-w-0 flex-1 font-mono break-all">{line}</span>
            <CopyButton text={line} label={tr('Copy')} />
          </div>
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              {rich('Connect the Kobo to a computer and open <b>.kobo/Kobo/Kobo eReader.conf</b>. The .kobo folder is hidden. Keep a copy of the file.', { b: (x) => <b>{x}</b> })}
            </li>
            <li>
              {rich('Under <b>[OneStoreServices]</b>, put this line in place of the one that starts with <b2>api_endpoint=</b2>.', { b: (x) => <b>{x}</b>, b2: (x) => <b>{x}</b> })}
            </li>
            <li>{tr('Save, eject the Kobo, and press Sync on it.')}</li>
          </ol>
        </div>
      ) : (
        <Button
          busy={busy}
          onClick={() =>
            run(async () => {
              const { password } = await confirmed(() => booksApi.readerPassword(tr('Kobo sync')))
              setLine(`api_endpoint=${location.origin}/kobosync/${password}`)
              qc.invalidateQueries({ queryKey: ['app-passwords'] })
            })
          }
        >
          {tr('Set up a Kobo')}
        </Button>
      )}
      {(error || shelves.isError || chosen.isError || kobos.isError) && (
        <p role="alert" className="text-bad">
          {error || errorText(shelves.error ?? chosen.error ?? kobos.error)}
        </p>
      )}
    </section>
  )
}

function Apps() {
  const [login, setLogin] = useState<{ username: string; password: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const confirmed = useConfirmed()
  const qc = useQueryClient()
  return (
    <section aria-labelledby="opds" className="space-y-3 text-read">
      <h3 id="opds" className="text-base font-medium">
        {tr('KOReader and other reading apps')}
      </h3>
      <p className="text-faint">{tr('Add an OPDS catalog in the app, with this address:')}</p>
      <Address url={`${location.origin}/m/books/opds`} />
      {login ? (
        <div className="space-y-2 rounded-control bg-good-wash p-3">
          <p>
            {rich('Username {username}, and this password. Copy it now: it will not be shown again.', { username: <b>{login.username}</b> })}
          </p>
          <div className="flex items-center gap-2">
            <span className="min-w-0 flex-1 font-mono text-base break-all">{login.password}</span>
            <CopyButton text={login.password} label={tr('Copy')} />
          </div>
        </div>
      ) : (
        <Button
          busy={busy}
          onClick={async () => {
            setBusy(true)
            setError('')
            try {
              setLogin(await confirmed(() => booksApi.readerPassword(tr('Reading app'))))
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
    </section>
  )
}

export function KindleHelp({ from }: { from: string }) {
  return (
    <>
      {rich('It ends in @kindle.com: Amazon shows it under Manage Your Content and Devices, Preferences, Personal Document Settings. On the same page, add {from} to the approved senders, or Amazon refuses the books.', { from: <b className="break-all">{from}</b> })}
    </>
  )
}

function Kindle() {
  const mail = useQuery({ queryKey: ['books', 'mail'], queryFn: booksApi.mail })
  const [typed, setTyped] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const qc = useQueryClient()
  if (!mail.data) return null
  const { address, from } = mail.data
  return (
    <section aria-labelledby="kindle" className="space-y-3 text-read">
      <h3 id="kindle" className="text-base font-medium">
        {tr('Kindle, by e-mail')}
      </h3>
      {!from ? (
        <p className="text-faint">{tr('Browsy can’t send e-mail yet. An admin sets that up in Admin, Alerts, under Email.')}</p>
      ) : (
        <>
          <p className="text-faint">
            <KindleHelp from={from} />
          </p>
          <form
            className="flex items-end gap-2"
            onSubmit={async (e) => {
              e.preventDefault()
              setBusy(true)
              setError('')
              setSaved(false)
              try {
                qc.setQueryData(['books', 'mail'], await booksApi.setMail((typed ?? address).trim()))
                setTyped(null)
                setSaved(true)
              } catch (err) {
                setError(errorText(err))
              }
              setBusy(false)
            }}
          >
            <div className="min-w-0 flex-1">
              <Field label={tr('Your Kindle’s address')}>
                <Input type="email" value={typed ?? address} onChange={(e) => setTyped(e.target.value)} placeholder="name@kindle.com" autoComplete="off" />
              </Field>
            </div>
            <Button type="submit" busy={busy} disabled={typed === null || typed === address}>
              {tr('Save')}
            </Button>
          </form>
          {saved && (
            <p role="status" className="text-good">
              {tr('Saved.')} {address && tr('Books have a button to send them there.')}
            </p>
          )}
          {error && (
            <p role="alert" className="text-bad">
              {error}
            </p>
          )}
        </>
      )}
    </section>
  )
}
