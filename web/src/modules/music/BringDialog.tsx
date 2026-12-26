import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { User } from '../../api'
import { Button, Input, LoadError, Modal, Spinner, errorText } from '../../components/ui'
import { musicApi, type BringPlan } from './api'

const n = (x: number, one: string, many = `${one}s`) => `${x.toLocaleString()} ${x === 1 ? one : many}`
const STATES = { new: '', update: 'brought up to date', same: 'already here', changed: 'changed here since: left alone' }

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
    <Modal title="Bring from another server" onClose={onClose}>
      <div className="space-y-4 text-sm">
        {q.isLoading && <Spinner />}
        {q.isError && !s && <LoadError query={q} />}
        {done ? (
          <>
            <p role="status" className="text-base font-medium">
              Brought. This is in Browsy now:
            </p>
            <Coming plan={done} />
            <p className="text-slate-400">You can do this again later: nothing is counted twice.</p>
            <div className="flex justify-end">
              <Button variant="primary" onClick={onClose}>
                Done
              </Button>
            </div>
          </>
        ) : s?.step === 'reading' ? (
          <>
            <p role="status" className="flex items-center gap-3">
              <Spinner className="h-5 w-5" /> Reading what you have there: {n(s.read ?? 0, 'song')}
            </p>
            <p className="text-slate-400">You can close this and come back. Nothing changes until you say so.</p>
            <Button busy={busy} onClick={again}>
              Stop
            </Button>
          </>
        ) : s?.step === 'ready' && s.plan ? (
          <>
            <p className="text-slate-400">
              {s.plan.found.toLocaleString()} of the {n(s.plan.songs, 'song')} on {s.from} are in your library here. This would come:
            </p>
            <Coming plan={s.plan} />
            <div className="flex flex-wrap justify-end gap-2">
              <Button busy={busy} onClick={again}>
                Start again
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
                Bring them
              </Button>
            </div>
          </>
        ) : s && !admin && !s.server ? (
          <p>An admin has to do this first, to say which server it is.</p>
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
            <p className="text-slate-400">Your favourites, number of plays, ratings and playlists, from Navidrome or another Subsonic server. You see what would come before anything changes, and nothing changes there.</p>
            {s.step === 'failed' && (
              <p role="alert" className="text-red-400">
                {s.problem}
              </p>
            )}
            <label className="block">
              <span className="mb-1 block text-slate-400">Server address</span>
              <Input value={server ?? s.server} onChange={(e) => setServer(e.target.value)} readOnly={!admin} placeholder="http://192.168.1.10:4533" inputMode="url" autoCapitalize="none" spellCheck={false} />
            </label>
            <label className="block">
              <span className="mb-1 block text-slate-400">Your username there</span>
              <Input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} />
            </label>
            <label className="block">
              <span className="mb-1 block text-slate-400">Your password there</span>
              <Input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" />
              <span className="mt-1 block text-slate-500">Used now, and not kept.</span>
            </label>
            <Button type="submit" variant="primary" busy={busy} disabled={!(server ?? s.server).trim() || !username || !password}>
              See what would come
            </Button>
          </form>
        ) : null}
        {error && (
          <p role="alert" className="text-red-400">
            {error}
          </p>
        )}
      </div>
    </Modal>
  )
}

const some = (p: BringPlan) => p.played + p.starred + p.rated + p.albums + p.artists > 0 || p.playlists.some((x) => x.state === 'new' || x.state === 'update')

function Coming({ plan: p }: { plan: BringPlan }) {
  const favourites = [p.starred && n(p.starred, 'song'), p.albums && n(p.albums, 'album'), p.artists && n(p.artists, 'artist')].filter(Boolean).join(', ')
  const rows: [string, string][] = [
    ['Plays', p.plays ? `${n(p.plays, 'play')} of ${n(p.played, 'song')}` : 'none'],
    ['Favourites', favourites || 'none'],
    ['Ratings', p.rated ? n(p.rated, 'song') : 'none'],
  ]
  return (
    <>
      <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-slate-400">{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
        <dt className="text-slate-400">Playlists</dt>
        <dd className="min-w-0">
          {!p.playlists.length && 'none'}
          <ul className="max-h-40 space-y-1 overflow-y-auto">
            {p.playlists.map((x, i) => (
              <li key={i}>
                <span className="break-words">{x.name}</span> <span className="text-slate-400">{[x.found === x.songs ? n(x.songs, 'song') : `${x.found} of ${n(x.songs, 'song')}`, STATES[x.state]].filter(Boolean).join(' · ')}</span>
              </li>
            ))}
          </ul>
        </dd>
      </dl>
      {p.missing > 0 && (
        <details className="rounded-lg border border-slate-800 p-3">
          <summary className="cursor-pointer">
            {n(p.missing, 'song')} you played, marked or put in a playlist there {p.missing === 1 ? 'isn’t' : 'aren’t'} here
          </summary>
          <ul className="mt-2 max-h-60 space-y-2 overflow-y-auto">
            {p.missingList.map((x, i) => (
              <li key={i} className="break-words">
                {x.title}
                <span className="block text-xs text-slate-400">{[x.artist, x.album, x.plays > 0 && n(x.plays, 'play')].filter(Boolean).join(' · ')}</span>
              </li>
            ))}
            {p.missing > p.missingList.length && <li className="text-slate-400">and {(p.missing - p.missingList.length).toLocaleString()} more</li>}
          </ul>
        </details>
      )}
    </>
  )
}
