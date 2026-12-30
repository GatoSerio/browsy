import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, ExternalLink, Upload } from 'lucide-react'
import { CopyButton } from '../../components/ShareDialog'
import { Button, LoadError, Modal, Spinner, errorText, useDialogs } from '../../components/ui'
import { count } from '../../lib/counts'
import { locale, tr } from '../../lib/i18n'
import { boxdUrl, moviesApi, type Boxd } from './api'

// Where else someone keeps what they saw: Trakt, told as it happens, and
// Letterboxd, by a file.
export default function Services({ admin, onClose }: { admin: boolean; onClose: () => void }) {
  return (
    <Modal title={tr('Trakt and Letterboxd')} onClose={onClose}>
      <div className="space-y-8 text-read">
        <Trakt admin={admin} />
        <Letterboxd />
      </div>
      <div className="mt-6 flex justify-end">
        <Button variant="primary" onClick={onClose}>
          {tr('Done')}
        </Button>
      </div>
    </Modal>
  )
}

const Said = ({ said, error }: { said: string; error: string }) => (
  <>
    {said && (
      <p role="status" className="mt-3 text-good">
        {said}
      </p>
    )}
    {error && (
      <p role="alert" className="mt-3 text-bad">
        {error}
      </p>
    )}
  </>
)

function useRun() {
  const qc = useQueryClient()
  const [busy, setBusy] = useState('')
  const [said, setSaid] = useState('')
  const [error, setError] = useState('')
  const run = async (what: string, f: () => Promise<string | void>) => {
    setBusy(what)
    setSaid('')
    setError('')
    try {
      setSaid((await f()) ?? '')
    } catch (e) {
      setError(errorText(e))
    }
    await qc.invalidateQueries({ queryKey: ['movies'] })
    setBusy('')
  }
  return { busy, said, error, run, setError }
}

function Trakt({ admin }: { admin: boolean }) {
  const q = useQuery({ queryKey: ['movies', 'trakt'], queryFn: moviesApi.trakt })
  const { busy, said, error, run, setError } = useRun()
  const dialogs = useDialogs()
  const [code, setCode] = useState<{ code: string; url: string; every: number }>()
  // Asks whether the code was typed there, until it was.
  const again = useRef(setError)
  again.current = setError
  const refetch = useRef(q.refetch)
  refetch.current = q.refetch
  useEffect(() => {
    if (!code) return
    const t = setInterval(async () => {
      const r = await moviesApi.traktCheck().catch(() => ({ state: 'waiting' as const }))
      if (r.state === 'waiting') return
      setCode(undefined)
      void refetch.current()
      if (r.state === 'over') again.current(tr('The code ran out. Ask for another.'))
      if (r.state === 'refused') again.current(tr('It wasn’t allowed at Trakt.'))
    }, code.every * 1000)
    return () => clearInterval(t)
  }, [code])
  const t = q.data
  return (
    <section aria-label="Trakt">
      <h3 className="mb-1 text-base font-semibold">Trakt</h3>
      <p className="mb-3 text-faint">{tr('What you watch to the end, here or on the TV, and your stars go to your account there. Only what comes after you connect, unless you ask for the rest.')}</p>
      {!t ? (
        q.isError ? <LoadError query={q} /> : <Spinner />
      ) : t.on ? (
        <>
          <p className="mb-3">{t.name ? tr('Connected as {name}.', { name: t.name }) : tr('Connected.')}</p>
          {t.problem && <p className="mb-3 text-warn">{t.problem === 'blocked' ? tr('Trakt says that this account is locked. Nothing is sent.') : tr('Trakt no longer takes the login. Nothing is sent until you connect again.')}</p>}
          <div className="flex flex-wrap gap-2">
            {!t.problem && (
              <>
                <Button
                  busy={busy === 'send'}
                  disabled={!!busy}
                  onClick={() =>
                    run('send', async () => {
                      const r = await moviesApi.traktSync({ send: true, bring: false })
                      return r.sent ? tr('Sent: {n}', { n: r.sent.toLocaleString(locale) }) : tr('Everything was there already.')
                    })
                  }
                >
                  <Upload className="h-4 w-4" /> {tr('Send what I saw before')}
                </Button>
                <Button
                  busy={busy === 'bring'}
                  disabled={!!busy}
                  onClick={() =>
                    run('bring', async () => {
                      const r = await moviesApi.traktSync({ send: false, bring: true })
                      return r.brought + r.stars ? tr('Marked as seen: {n}. Stars: {stars}.', { n: r.brought.toLocaleString(locale), stars: r.stars.toLocaleString(locale) }) : tr('Nothing new there.')
                    })
                  }
                >
                  <Download className="h-4 w-4" /> {tr('Bring what I saw there')}
                </Button>
              </>
            )}
            {t.problem && <Connect />}
            <Button
              variant="ghost"
              disabled={!!busy}
              onClick={async () => {
                if (await dialogs.confirm({ title: tr('Disconnect from Trakt?'), message: tr('What was sent stays there, and what you saw stays here.'), confirm: tr('Disconnect') })) await run('leave', () => moviesApi.traktLeave().then(() => {}))
              }}
            >
              {tr('Disconnect')}
            </Button>
          </div>
        </>
      ) : !t.app ? (
        <p>{admin ? tr('First, make an app for this server at Trakt and put its keys in the settings of Movies, under Services.') : tr('An admin has to set Trakt up first.')}</p>
      ) : (
        <Connect />
      )}
      {code && (
        <div className="mt-4 rounded-control bg-lift/50 p-4">
          <p>{tr('Open Trakt and type this code. This page notices by itself.')}</p>
          <p className="my-3 font-mono text-2xl tracking-widest select-all">{code.code}</p>
          <div className="flex flex-wrap items-center gap-2">
            <a href={code.url} target="_blank" rel="noreferrer" className="press inline-flex min-h-11 items-center gap-2 rounded-control bg-main px-4 text-on-main">
              <ExternalLink className="h-4 w-4" /> {tr('Open Trakt')}
            </a>
            <CopyButton text={code.code} label={tr('Copy the code')} />
            <Spinner className="h-4 w-4" />
          </div>
        </div>
      )}
      <Said said={said} error={error} />
    </section>
  )

  function Connect() {
    return code ? null : (
      <Button variant="primary" busy={busy === 'connect'} disabled={!!busy} onClick={() => run('connect', async () => setCode(await moviesApi.traktConnect()))}>
        {tr('Connect')}
      </Button>
    )
  }
}

function Letterboxd() {
  const { busy, said, error, run } = useRun()
  const file = useRef<HTMLInputElement>(null)
  const [done, setDone] = useState<Boxd>()
  return (
    <section aria-label="Letterboxd">
      <h3 className="mb-1 text-base font-semibold">Letterboxd</h3>
      <p className="mb-3 text-faint">{tr('It takes and gives files, films only. To send: download the file here, and choose it at letterboxd.com, Settings, Import. To bring: ask there for your data (Settings, Data, Export), and choose here the .zip that comes.')}</p>
      <div className="flex flex-wrap gap-2">
        <a href={boxdUrl} download className="press inline-flex min-h-11 items-center gap-2 rounded-control bg-lift px-4 text-read hover:bg-edge">
          <Download className="h-4 w-4" /> {tr('File for Letterboxd')}
        </a>
        <input
          ref={file}
          type="file"
          accept=".zip,.csv"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0]
            e.target.value = ''
            if (f)
              void run('bring', async () => {
                setDone(undefined)
                const r = await moviesApi.boxd(f)
                setDone(r)
                return r.seen + r.stars ? tr('Marked as seen: {n}. Stars: {stars}.', { n: r.seen.toLocaleString(locale), stars: r.stars.toLocaleString(locale) }) : tr('Nothing new there.')
              })
          }}
        />
        <Button busy={busy === 'bring'} onClick={() => file.current?.click()}>
          <Upload className="h-4 w-4" /> {tr('Bring from Letterboxd')}
        </Button>
      </div>
      <Said said={said} error={error} />
      {done && done.missing > 0 && (
        <details className="mt-3 rounded-control bg-lift/50 p-3">
          <summary className="cursor-pointer">{tr('Seen there, but not found here: {n}', { n: count(done.missing, 'film') })}</summary>
          <ul className="mt-2 max-h-60 space-y-1 overflow-y-auto">
            {done.missingList.map((x, i) => (
              <li key={i} className="break-words">
                {x.title} {!!x.year && <span className="text-faint">({x.year})</span>}
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  )
}
