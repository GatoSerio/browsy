import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { User } from '../../api'
import { Button, Input, LoadError, Modal, Spinner, errorText } from '../../components/ui'
import { musicApi, type BringPlan } from './api'
import { locale, tr, trn } from '../../lib/i18n'
import { count } from '../../lib/counts'

const STATES = { new: '', update: tr('brought up to date'), same: tr('already here'), changed: tr('changed here since: left alone') }

// Favourites, plays, ratings and playlists from Navidrome or another server.
export default function BringDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const key = ['music', 'bring']
  const qc = useQueryClient()
  const q = useQuery({ queryKey: key, queryFn: musicApi.bringing, staleTime: 0, gcTime: 0, refetchOnWindowFocus: false, refetchInterval: (x) => (x.state.data?.step === 'reading' ? 1000 : false) })
  const [server, setServer] = useState<string | null>(null)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [done, setDone] = useState<BringPlan | null>(null)
  const admin = user.role === 'admin'
  const s = q.data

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
  const again = () => run(async () => qc.setQueryData(key, await musicApi.bringStop()))

  return (
    <Modal title={tr('Bring from another server')} onClose={onClose}>
      <div className="space-y-4 text-read">
        {q.isLoading && <Spinner />}
        {q.isError && !s && <LoadError query={q} />}
        {done ? (
          <>
            <p role="status" className="text-base font-medium">
              {tr('Import finished:')}
            </p>
            <Coming plan={done} />
            <p className="text-faint">{tr('You can do this again later: nothing is counted twice.')}</p>
            <div className="flex justify-end">
              <Button variant="primary" onClick={onClose}>
                {tr('Done')}
              </Button>
            </div>
          </>
        ) : s?.step === 'reading' ? (
          <>
            <p role="status" className="flex items-center gap-3">
              <Spinner className="h-5 w-5" /> {tr('Reading what you have there: {read}', { read: count(s.read ?? 0, 'song') })}
            </p>
            <p className="text-faint">{tr('You can close this and come back. Nothing changes until you say so.')}</p>
            <Button busy={busy} onClick={again}>
              {tr('Stop')}
            </Button>
          </>
        ) : s?.step === 'ready' && s.plan ? (
          <>
            <p className="text-faint">
              {tr('{found} of the {songs} on {from} are in your library here. This would come:', { found: s.plan.found.toLocaleString(locale), songs: count(s.plan.songs, 'song'), from: s.from })}
            </p>
            <Coming plan={s.plan} />
            <div className="flex flex-wrap justify-end gap-2">
              <Button busy={busy} onClick={again}>
                {tr('Start again')}
              </Button>
              <Button
                variant="primary"
                busy={busy}
                disabled={!some(s.plan)}
                onClick={() =>
                  run(async () => {
                    const p = await musicApi.bringSave()
                    setDone(p)
                    qc.invalidateQueries({ queryKey: ['music'], predicate: (x) => x.queryKey[1] !== 'bring' })
                  })
                }
              >
                {tr('Bring them')}
              </Button>
            </div>
          </>
        ) : s && !admin && !s.server ? (
          <p>{tr('An admin has to do this first, to say which server it is.')}</p>
        ) : s ? (
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              run(async () => {
                qc.setQueryData(key, await musicApi.bring(server ?? s.server, username, password))
                setPassword('')
              })
            }}
          >
            <p className="text-faint">{tr('Your favourites, number of plays, ratings and playlists, from Navidrome or another Subsonic server. You see what would come before anything changes, and nothing changes there.')}</p>
            {s.step === 'failed' && (
              <p role="alert" className="text-bad">
                {s.problem}
              </p>
            )}
            <label className="block">
              <span className="mb-1 block text-faint">{tr('Server address')}</span>
              <Input value={server ?? s.server} onChange={(e) => setServer(e.target.value)} readOnly={!admin} placeholder="http://192.168.1.10:4533" inputMode="url" autoCapitalize="none" spellCheck={false} />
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
            <Button type="submit" variant="primary" busy={busy} disabled={!(server ?? s.server).trim() || !username || !password}>
              {tr('See what would come')}
            </Button>
          </form>
        ) : null}
        {error && (
          <p role="alert" className="text-bad">
            {error}
          </p>
        )}
      </div>
    </Modal>
  )
}

const some = (p: BringPlan) => p.played + p.starred + p.rated + p.albums + p.artists > 0 || p.playlists.some((x) => x.state === 'new' || x.state === 'update')

function Coming({ plan: p }: { plan: BringPlan }) {
  const favourites = [p.starred && count(p.starred, 'song'), p.albums && count(p.albums, 'album'), p.artists && count(p.artists, 'artist')].filter(Boolean).join(', ')
  const rows: [string, string][] = [
    [tr('Plays'), p.plays ? tr('{plays} of {songs}', { plays: count(p.plays, 'play'), songs: count(p.played, 'song') }) : tr('none')],
    [tr('Favourites'), favourites || tr('none')],
    [tr('Ratings'), p.rated ? count(p.rated, 'song') : tr('none')],
  ]
  return (
    <>
      <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-faint">{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
        <dt className="text-faint">{tr('Playlists')}</dt>
        <dd className="min-w-0">
          {!p.playlists.length && tr('none')}
          <ul className="max-h-40 space-y-1 overflow-y-auto">
            {p.playlists.map((x, i) => (
              <li key={i}>
                <span className="break-words">{x.name}</span> <span className="text-faint">{[x.found === x.songs ? count(x.songs, 'song') : tr('{found} of {songs}', { found: x.found, songs: count(x.songs, 'song') }), STATES[x.state]].filter(Boolean).join(' · ')}</span>
              </li>
            ))}
          </ul>
        </dd>
      </dl>
      {p.missing > 0 && (
        <details className="rounded-control bg-lift/50 p-3">
          <summary className="cursor-pointer">
            {trn(p.missing, '{missing} you played, marked or put in a playlist there isn’t here', '{missing} you played, marked or put in a playlist there aren’t here', { missing: count(p.missing, 'song') })}
          </summary>
          <ul className="mt-2 max-h-60 space-y-2 overflow-y-auto">
            {p.missingList.map((x, i) => (
              <li key={i} className="break-words">
                {x.title}
                <span className="block text-side text-faint">{[x.artist, x.album, x.plays > 0 && count(x.plays, 'play')].filter(Boolean).join(' · ')}</span>
              </li>
            ))}
            {p.missing > p.missingList.length && <li className="text-faint">{tr('and {missing} more', { missing: (p.missing - p.missingList.length).toLocaleString(locale) })}</li>}
          </ul>
        </details>
      )}
    </>
  )
}
