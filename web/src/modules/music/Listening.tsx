import { useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { CalendarHeart, Settings2 } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { Button, Input, LoadError, Modal, Spinner, Waiting, cx, errorText, useDialogs } from '../../components/ui'
import { ArtistNames, overRow } from '../../components/playerParts'
import { artistLink, coverUrl, lasts, musicApi, trackOf, type Listening as State, type Song } from './api'
import { Empty, Section, playSongs, useRun } from './parts'
import YearPage from './Year'

const DAYS = [
  [7, 'Last 7 days'],
  [30, 'Last 30 days'],
  [365, 'Last year'],
  [0, 'Ever'],
] as const
const selectCls = 'min-h-11 max-w-full rounded-lg border border-slate-700 bg-slate-900 px-3 text-sm'
const key = ['music', 'listening']

const times = (n: number) => `${n.toLocaleString()} ${n === 1 ? 'play' : 'plays'}`
const hour = (at: number) => new Date(at * 1000).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
function day(at: number) {
  const d = new Date(at * 1000)
  const now = new Date()
  const ago = Math.round((new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime() - new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()) / 86_400_000)
  if (ago === 0) return 'Today'
  if (ago === 1) return 'Yesterday'
  return d.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long', year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric' })
}

// What plays now, what was played and what was played most: one's own, and
// that of the people who show it.
export default function Listening() {
  const [who, setWho] = useState(0)
  const [days, setDays] = useState(30)
  const [few, setFew] = useState(10) // on a phone the most played come after them
  const [setup, setSetup] = useState(false)
  const [params, setParams] = useSearchParams()
  const year = params.get('year')
  const run = useRun()
  const state = useQuery({ queryKey: key, queryFn: musicApi.listening, refetchInterval: 15_000 })
  const s = state.data
  const person = s && who !== s.me && s.people.some((p) => p.id === who) ? who : undefined
  const list = useInfiniteQuery({
    queryKey: ['music', 'plays', person],
    queryFn: ({ pageParam }) => musicApi.plays(person, pageParam),
    initialPageParam: '',
    getNextPageParam: (last) => last.next || undefined,
    refetchInterval: 60_000,
  })
  const most = useQuery({ queryKey: ['music', 'most', person, days], queryFn: () => musicApi.most(person, days), placeholderData: keepPreviousData })
  if (state.isLoading) return <Waiting className="py-12" label="Loading…" />
  if (state.isError && !s) return <LoadError query={state} />
  if (!s) return null
  const plays = list.data?.pages.flatMap((p) => p.plays) ?? []
  const start = (song: Song) => run(async () => playSongs('listening', [song], { at: 0 }))
  return (
    <>
      <div className="mb-6 flex flex-wrap items-center gap-2">
        {s.people.length > 0 && (
          <select aria-label="Whose" className={selectCls} value={person ?? 0} onChange={(e) => (setWho(Number(e.target.value)), setFew(10))}>
            <option value={0}>What I listened to</option>
            {s.people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        )}
        <Button aria-pressed={!!year} className={year ? 'text-sky-300' : undefined} onClick={() => setParams(year ? { view: 'listening' } : { view: 'listening', year: 'last' })}>
          <CalendarHeart className="h-4 w-4" /> A year in music
        </Button>
        <Button onClick={() => setSetup(true)}>
          <Settings2 className="h-4 w-4" /> Sharing and ListenBrainz
        </Button>
        {s.listenbrainz.problem && (
          <p role="alert" className="text-sm text-red-400">
            {s.listenbrainz.problem}
          </p>
        )}
      </div>
      {year ? (
        <YearPage person={person} name={s.people.find((p) => p.id === person)?.name} year={Number(year) || undefined} onYear={(y) => setParams({ view: 'listening', year: String(y) })} />
      ) : (
        <>
      {s.now.length > 0 && (
        <Section title="Playing now">
          <ul className="grid gap-x-6 lg:grid-cols-2">
            {s.now.map((x) => (
              <Row key={`${x.person.id} ${x.app}`} song={x.song} title={x.song.title} by={x.song.artist} end={[x.person.id === s.me ? 'You' : x.person.name, x.app]} onPlay={start} />
            ))}
          </ul>
        </Section>
      )}
      <div className="gap-10 xl:flex xl:items-start">
        <div className="min-w-0 xl:flex-1">
          <Section title="Played lately">
            {list.isLoading && <Waiting className="py-8" label="Loading…" />}
            {list.isError && !list.data && <LoadError query={list} />}
            {list.data && !plays.length && <Empty>{person ? 'Nothing yet.' : 'Nothing yet. A song shows here once you have heard half of it, in Browsy or in a music app.'}</Empty>}
            <ul>
              {plays.slice(0, few).map((p, i) => (
                <Row
                  key={`${p.at} ${i}`}
                  before={(i === 0 || day(p.at) !== day(plays[i - 1].at)) && <p className="px-2 pt-3 pb-1 text-sm text-slate-400">{day(p.at)}</p>}
                  song={p.song}
                  title={p.title}
                  by={p.artist}
                  end={[hour(p.at), p.app]}
                  onPlay={start}
                />
              ))}
            </ul>
            {(plays.length > few || list.hasNextPage) && (
              <Button className="mt-3" busy={list.isFetchingNextPage} onClick={() => {
                  setFew(few + 50)
                  if (few + 50 > plays.length && list.hasNextPage) list.fetchNextPage()
                }}>
                Show more
              </Button>
            )}
          </Section>
        </div>
        <div className="min-w-0 xl:w-96 2xl:w-[30rem]">
          <Section title="Most played">
            <div className="mb-2 flex flex-wrap items-center gap-3">
              <select aria-label="Since when" className={selectCls} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                {DAYS.map(([n, l]) => (
                  <option key={n} value={n}>
                    {l}
                  </option>
                ))}
              </select>
              {!!most.data?.plays && (
                <span className="text-sm text-slate-400">
                  {times(most.data.plays)} · {lasts(most.data.seconds)}
                </span>
              )}
            </div>
            {most.isError && !most.data && <LoadError query={most} />}
            {most.data && !most.data.plays && <Empty>Nothing in this time.</Empty>}
            {most.data && most.data.plays > 0 && (
              <div className={cx(most.isPlaceholderData && 'opacity-60')}>
                <ul className="my-3 flex flex-wrap gap-2">
                  {most.data.artists.map((a) => (
                    <li key={a.id} className="max-w-full">
                      <Link to={artistLink(a.id)} className="flex min-h-10 items-center gap-2 rounded-full border border-slate-700 px-3 text-sm hover:bg-slate-800">
                        <span className="min-w-0 truncate">{a.name}</span>
                        <span className="text-xs text-slate-400" title={times(a.plays)}>
                          {a.plays.toLocaleString()}
                        </span>
                      </Link>
                    </li>
                  ))}
                </ul>
                <ul>
                  {most.data.songs.map((x) => (
                    <Row key={x.song.id} song={x.song} title={x.song.title} by={x.song.artist} end={[times(x.plays)]} onPlay={start} />
                  ))}
                </ul>
              </div>
            )}
          </Section>
        </div>
      </div>
        </>
      )}
      {setup && <Settings state={s} onClose={() => setSetup(false)} />}
    </>
  )
}

function Row({ song, title, by, end, before, onPlay }: { song?: Song; title: string; by?: string; end: string[]; before?: ReactNode; onPlay: (s: Song) => void }) {
  return (
    <li>
      {before}
      <div title={song ? undefined : 'No longer in the library'} className={cx('relative flex min-h-13 items-center gap-3 rounded-lg px-2 py-1', song ? 'hover:bg-slate-900' : 'opacity-60')}>
        {song && <button aria-label={`Play ${title}`} onClick={() => onPlay(song)} className="absolute inset-0 rounded-lg" />}
        <Artwork src={coverUrl(song?.coverArt, 256)} lazy className="h-10 w-10 shrink-0 rounded" />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-medium">{title}</span>
          <span className="block truncate text-xs text-slate-400">{song ? <ArtistNames t={trackOf(song)} className={overRow} /> : by}</span>
        </span>
        <span className="max-w-[40%] shrink-0 text-right text-xs text-slate-400">
          {end.filter(Boolean).map((x, i) => (
            <span key={i} className={cx('block truncate', i > 0 && 'text-slate-500')}>
              {x}
            </span>
          ))}
        </span>
      </div>
    </li>
  )
}

function Settings({ state: s, onClose }: { state: State; onClose: () => void }) {
  const qc = useQueryClient()
  const dialogs = useDialogs()
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const lb = s.listenbrainz
  const run = async (f: () => Promise<State>) => {
    setBusy(true)
    setError('')
    try {
      qc.setQueryData(key, await f())
      setToken('')
    } catch (e) {
      setError(errorText(e))
    }
    setBusy(false)
  }
  return (
    <Modal title="Sharing and ListenBrainz" onClose={onClose}>
      <div className="two space-y-6 text-sm">
        <label className="flex items-start gap-3">
          <input type="checkbox" className="mt-0.5 h-4 w-4 shrink-0 accent-sky-500" checked={s.shown} onChange={(e) => {
              const shown = e.target.checked
              qc.setQueryData(key, { ...s, shown })
              run(() => musicApi.showListening(shown).catch((x) => (qc.setQueryData(key, s), Promise.reject(x))))
            }} />
          <span>
            Show the others what I listen to
            <span className="mt-1 block text-slate-400">What plays now, and what you played before too. Each person sees only the songs they can open. Unticked, nobody sees it, not even admins.</span>
          </span>
        </label>
        <section aria-label="ListenBrainz" className="tall space-y-3 border-t border-slate-800 pt-5">
          <h3 className="font-medium">ListenBrainz</h3>
          {lb.name && !lb.problem ? (
            <>
              <p>
                What you play goes to{' '}
                <a className="text-sky-300 hover:underline" href={`https://listenbrainz.org/user/${encodeURIComponent(lb.name)}/`} target="_blank" rel="noreferrer">
                  {lb.name}
                </a>
                {lb.waiting > 0 && `. ${times(lb.waiting)} waiting to go`}.
              </p>
              <Button busy={busy} onClick={() => run(musicApi.brainzStop)}>
                Disconnect
              </Button>
            </>
          ) : (
            <form
              className="space-y-3"
              onSubmit={(e) => {
                e.preventDefault()
                run(() => musicApi.brainz(token))
              }}
            >
              {lb.problem && <p className="text-red-400">{lb.problem}</p>}
              <p className="text-slate-400">
                A free diary of what you listen to, by the people of MusicBrainz. Anyone can see it there. Copy the token from{' '}
                <a className="text-sky-300 hover:underline" href="https://listenbrainz.org/settings/" target="_blank" rel="noreferrer">
                  your settings there
                </a>
                . What you play from now on goes. If Navidrome sends it too, turn that off, or it counts twice.
              </p>
              <Input type="password" aria-label="ListenBrainz token" placeholder="Token" value={token} onChange={(e) => setToken(e.target.value)} autoComplete="off" spellCheck={false} />
              <div className="flex flex-wrap gap-2">
                <Button type="submit" variant="primary" busy={busy} disabled={!token.trim()}>
                  Connect
                </Button>
                {lb.name && (
                  <Button type="button" onClick={() => run(musicApi.brainzStop)}>
                    Disconnect
                  </Button>
                )}
              </div>
            </form>
          )}
          {busy && <Spinner className="h-4 w-4" />}
          {error && (
            <p role="alert" className="text-red-400">
              {error}
            </p>
          )}
        </section>
        <section className="border-t border-slate-800 pt-5">
          <Button
            onClick={async () => {
              if (!(await dialogs.confirm({ title: 'Forget what you listened to?', message: 'The list of what you played goes, for good. The number of plays of each song stays, and so does what went to ListenBrainz.', confirm: 'Forget it', danger: true }))) return
              await run(musicApi.forgetPlays)
              qc.invalidateQueries({ queryKey: ['music', 'plays'] })
              qc.invalidateQueries({ queryKey: ['music', 'most'] })
            }}
          >
            Forget what I listened to
          </Button>
        </section>
      </div>
    </Modal>
  )
}
