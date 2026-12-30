import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, Input, LoadError, Modal, Spinner, errorText } from '../../components/ui'
import { moviesApi, type Bring } from './api'
import { count } from '../../lib/counts'
import { locale, tr } from '../../lib/i18n'

// What a person has seen, is in the middle of and has as a favourite in the
// Jellyfin they had.
export default function BringDialog({ admin, onClose }: { admin: boolean; onClose: () => void }) {
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['movies', 'bring'], queryFn: moviesApi.bringing, staleTime: 0, gcTime: 0, refetchOnWindowFocus: false })
  const [server, setServer] = useState<string | null>(null)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [plan, setPlan] = useState<Bring | null>(null)
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true)
    setError('')
    try {
      await f()
    } catch (e) {
      setError(errorText(e))
    }
    setBusy(false)
  }
  const where = server ?? q.data?.server ?? ''
  return (
    <Modal title={tr('Bring from Jellyfin')} onClose={onClose}>
      <div className="space-y-4 text-read">
        {plan ? (
          <>
            <p role={done ? 'status' : undefined} className={done ? 'text-base font-medium' : 'text-faint'}>
              {done ? tr('Import finished:') : tr('This would come:')}
            </p>
            <Coming plan={plan} />
            {done ? (
              <div className="flex justify-end">
                <Button variant="primary" onClick={onClose}>
                  {tr('Done')}
                </Button>
              </div>
            ) : (
              <div className="flex flex-wrap justify-end gap-2">
                <Button onClick={() => (setPlan(null), setError(''))}>{tr('Start again')}</Button>
                <Button
                  variant="primary"
                  busy={busy}
                  disabled={!(plan.seen + plan.episodes + plan.going + plan.favorites)}
                  onClick={() =>
                    run(async () => {
                      await moviesApi.bringSave()
                      setDone(true)
                      qc.invalidateQueries({ queryKey: ['movies'] })
                    })
                  }
                >
                  {tr('Bring them')}
                </Button>
              </div>
            )}
          </>
        ) : q.isLoading ? (
          <Spinner />
        ) : !q.data ? (
          <LoadError query={q} />
        ) : !admin && !q.data.server ? (
          <p>{tr('An admin has to do this first, to say which server it is.')}</p>
        ) : (
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              run(async () => {
                setPlan(await moviesApi.bring(where, username, password))
                setPassword('')
              })
            }}
          >
            <p className="text-faint">{tr('The films and episodes you have seen, where you are in the others, and your favourites. You see what would come before anything changes, and nothing changes in Jellyfin.')}</p>
            <label className="block">
              <span className="mb-1 block text-faint">{tr('Server address')}</span>
              <Input value={where} onChange={(e) => setServer(e.target.value)} readOnly={!admin} placeholder="http://192.168.1.10:8096" inputMode="url" autoCapitalize="none" spellCheck={false} />
            </label>
            <label className="block">
              <span className="mb-1 block text-faint">{tr('Your username there')}</span>
              <Input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} />
            </label>
            <label className="block">
              <span className="mb-1 block text-faint">{tr('Your password there')}</span>
              <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" />
              <span className="mt-1 block text-faint">{tr('Used now, and not kept.')}</span>
            </label>
            <Button type="submit" variant="primary" busy={busy} disabled={!where.trim() || !username}>
              {tr('See what would come')}
            </Button>
          </form>
        )}
        {error && (
          <p role="alert" className="text-bad">
            {error}
          </p>
        )}
      </div>
    </Modal>
  )
}

function Coming({ plan: p }: { plan: Bring }) {
  const rows: [string, string][] = [
    [tr('Seen'), [p.seen && count(p.seen, 'film'), p.episodes && count(p.episodes, 'episode')].filter(Boolean).join(', ')],
    [tr('In the middle of'), p.going ? p.going.toLocaleString(locale) : ''],
    [tr('Favourites'), p.favorites ? p.favorites.toLocaleString(locale) : ''],
  ]
  return (
    <>
      <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-faint">{k}</dt>
            <dd>{v || tr('nothing new')}</dd>
          </div>
        ))}
      </dl>
      {p.missing > 0 && (
        <details className="rounded-control bg-lift/50 p-3">
          <summary className="cursor-pointer">{tr('Marked there, but not found here: {n}', { n: p.missing.toLocaleString(locale) })}</summary>
          <ul className="mt-2 max-h-60 space-y-2 overflow-y-auto">
            {p.missingList.map((x, i) => (
              <li key={i} className="break-words">
                {x.title}
                {(x.show || x.year) && <span className="block text-side text-faint">{x.show || x.year}</span>}
              </li>
            ))}
            {p.missing > p.missingList.length && <li className="text-faint">{tr('and {missing} more', { missing: (p.missing - p.missingList.length).toLocaleString(locale) })}</li>}
          </ul>
        </details>
      )}
    </>
  )
}
