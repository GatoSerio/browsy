import { useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { CalendarHeart, Settings2 } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { Button, Input, LoadError, Modal, Spinner, Waiting, cx, errorText, selectCls, useDialogs } from '../../components/ui'
import { ArtistNames, overRow } from '../../components/playerParts'
import { Empty } from '../../components/Listing'
import { artistLink, coverUrl, lasts, musicApi, trackOf, type Listening as State, type Song } from './api'
import { Section, playSongs, useRun } from './parts'
import YearPage from './Year'
import { chip } from '../../components/Choice'
import { locale, rich, tr, trn } from '../../lib/i18n'
import { count } from '../../lib/counts'

const DAYS = [
  [7, tr('Last 7 days')],
  [30, tr('Last 30 days')],
  [365, tr('Last year')],
  [0, tr('Ever')],
] as const
const key = ['music', 'listening']

const times = (n: number) => count(n, 'play')
const hour = (at: number) => new Date(at * 1000).toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' })
function day(at: number) {
  const d = new Date(at * 1000)
  const now = new Date()
  const ago = Math.round((new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime() - new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()) / 86_400_000)
  if (ago === 0) return tr('Today')
  if (ago === 1) return tr('Yesterday')
  return d.toLocaleDateString(locale, { weekday: 'long', day: 'numeric', month: 'long', year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric' })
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
  if (state.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (state.isError && !s) return <LoadError query={state} />
  if (!s) return null
  const plays = list.data?.pages.flatMap((p) => p.plays) ?? []
  const start = (song: Song) => run(async () => playSongs('listening', [song], { at: 0 }))
  return (
    <>
      <div className="mb-6 flex flex-wrap items-center gap-2">
        {s.people.length > 0 && (
          <select aria-label={tr('Whose')} className={selectCls} value={person ?? 0} onChange={(e) => (setWho(Number(e.target.value)), setFew(10))}>
            <option value={0}>{tr('What I listened to')}</option>
            {s.people.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        )}
        <Button aria-pressed={!!year} className={year ? 'text-accent' : undefined} onClick={() => setParams(year ? { view: 'listening' } : { view: 'listening', year: 'last' })}>
          <CalendarHeart className="h-4 w-4" /> {tr('A year in music')}
        </Button>
        <Button onClick={() => setSetup(true)}>
          <Settings2 className="h-4 w-4" /> {tr('Sharing and ListenBrainz')}
        </Button>
        {s.listenbrainz.problem && (
          <p role="alert" className="text-read text-bad">
            {s.listenbrainz.problem}
          </p>
        )}
      </div>
      {year ? (
        <YearPage person={person} name={s.people.find((p) => p.id === person)?.name} year={Number(year) || undefined} onYear={(y) => setParams({ view: 'listening', year: String(y) })} />
      ) : (
        <>
      {s.now.length > 0 && (
        <Section title={tr('Playing now')}>
          <ul className="grid gap-x-6 lg:grid-cols-2">
            {s.now.map((x) => (
              <Row key={`${x.person.id} ${x.app}`} song={x.song} title={x.song.title} by={x.song.artist} end={[x.person.id === s.me ? tr('You') : x.person.name, x.app]} onPlay={start} />
            ))}
          </ul>
        </Section>
      )}
      <div className="gap-10 xl:flex xl:items-start">
        <div className="min-w-0 xl:flex-1">
          <Section title={tr('Played lately')}>
            {list.isLoading && <Waiting className="py-8" label={tr('Loading…')} />}
            {list.isError && !list.data && <LoadError query={list} />}
            {list.data && !plays.length && <Empty>{person ? tr('Nothing yet.') : tr('Nothing yet. A song shows here once you have heard half of it, in Browsy or in a music app.')}</Empty>}
            <ul>
              {plays.slice(0, few).map((p, i) => (
                <Row
                  key={`${p.at} ${i}`}
                  before={(i === 0 || day(p.at) !== day(plays[i - 1].at)) && <p className="px-2 pt-3 pb-1 text-read text-faint">{day(p.at)}</p>}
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
                {tr('Show more')}
              </Button>
            )}
          </Section>
        </div>
        <div className="min-w-0 xl:w-96 2xl:w-[30rem]">
          <Section title={tr('Most played')}>
            <div className="mb-2 flex flex-wrap items-center gap-3">
              <select aria-label={tr('Since when')} className={selectCls} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                {DAYS.map(([n, l]) => (
                  <option key={n} value={n}>
                    {l}
                  </option>
                ))}
              </select>
              {!!most.data?.plays && (
                <span className="text-read text-faint">
                  {times(most.data.plays)} · {lasts(most.data.seconds)}
                </span>
              )}
            </div>
            {most.isError && !most.data && <LoadError query={most} />}
            {most.data && !most.data.plays && <Empty>{tr('No plays in this period.')}</Empty>}
            {most.data && most.data.plays > 0 && (
              <div className={cx(most.isPlaceholderData && 'opacity-60')}>
                <ul className="my-3 flex flex-wrap gap-2">
                  {most.data.artists.map((a) => (
                    <li key={a.id} className="max-w-full">
                      <Link to={artistLink(a.id)} className={chip(false)}>
                        <span className="min-w-0 truncate">{a.name}</span>
                        <span className="text-side text-faint" title={times(a.plays)}>
                          {a.plays.toLocaleString(locale)}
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
      <div title={song ? undefined : tr('No longer in the library')} className={cx('relative flex min-h-13 items-center gap-3 rounded-control px-2 py-1', song ? 'hover:bg-raised' : 'opacity-60')}>
        {song && <button aria-label={tr('Play {title}', { title })} onClick={() => onPlay(song)} className="absolute inset-0 rounded-control" />}
        <Artwork src={coverUrl(song?.coverArt, 256)} lazy className="h-10 w-10 shrink-0 rounded-mark" />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-read font-medium">{title}</span>
          <span className="block truncate text-side text-faint">{song ? <ArtistNames t={trackOf(song)} className={overRow} /> : by}</span>
        </span>
        <span className="max-w-[40%] shrink-0 text-right text-side text-faint">
          {end.filter(Boolean).map((x, i) => (
            <span key={i} className={cx('block truncate', i > 0 && 'text-faint')}>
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
  const choose = async (c: { hearts: boolean; lists: boolean }) => {
    await run(() => musicApi.brainzChoose(c))
    for (const k of ['playlists', 'playlist']) qc.invalidateQueries({ queryKey: ['music', k] })
  }
  return (
    <Modal title={tr('Sharing and ListenBrainz')} onClose={onClose}>
      <div className="two space-y-6 text-read">
        <label className="flex items-start gap-3">
          <input type="checkbox" checked={s.shown} onChange={(e) => {
              const shown = e.target.checked
              qc.setQueryData(key, { ...s, shown })
              run(() => musicApi.showListening(shown).catch((x) => (qc.setQueryData(key, s), Promise.reject(x))))
            }} />
          <span>
            {tr('Show the others what I listen to')}
            <span className="mt-1 block text-faint">{tr('What plays now, and what you played before too. Each person sees only the songs they can open. Unticked, nobody sees it, not even admins.')}</span>
          </span>
        </label>
        <section aria-label={tr('ListenBrainz')} className="tall space-y-3 border-t border-lift pt-5">
          <h3 className="font-medium">{tr('ListenBrainz')}</h3>
          {lb.name && !lb.problem ? (
            <>
              <p>
                {rich('What you play goes to {name}', { name: <a className="text-accent hover:underline" href={`https://listenbrainz.org/user/${encodeURIComponent(lb.name)}/`} target="_blank" rel="noreferrer">
                  {lb.name}
                </a> })}
                {lb.waiting > 0 && tr('. {waiting} waiting to go', { waiting: times(lb.waiting) })}.
              </p>
              <label className="flex items-start gap-3">
                <input type="checkbox" checked={lb.hearts} disabled={busy} onChange={(e) => choose({ hearts: e.target.checked, lists: lb.lists })} />
                <span>
                  {tr('Send my favourite songs')}
                  <span className="mt-1 block text-faint">
                    {tr('Those you have now and from now on, as loved there, where anyone can see it. A heart you take out here is taken out there too.')}
                    {lb.hearts && lb.unknown > 0 && ' ' + trn(lb.unknown, '{n} can’t go, as Browsy doesn’t know what MusicBrainz calls it: edit it and use Find online.', '{n} can’t go, as Browsy doesn’t know what MusicBrainz calls them: edit them and use Find online.')}
                  </span>
                </span>
              </label>
              <label className="flex items-start gap-3">
                <input type="checkbox" checked={lb.lists} disabled={busy || (!lb.listsOn && !lb.lists)} onChange={(e) => choose({ hearts: lb.hearts, lists: e.target.checked })} />
                <span>
                  {tr('Bring the playlists made for me')}
                  <span className="mt-1 block text-faint">
                    {lb.listsOn ? tr('ListenBrainz makes them from what you play, most of them each week. They show in Playlists with the songs that are here. The first can take some weeks of listening.') : tr('An admin has to turn this on first, in the settings of Music.')}
                  </span>
                </span>
              </label>
              {lb.came.length > 0 && (
                <ul className="ml-8 text-faint">
                  {lb.came.map((x) => (
                    <li key={x.name}>{tr('{name}: {found} of {songs} songs are here', { name: x.name, found: x.found, songs: x.songs })}</li>
                  ))}
                </ul>
              )}
              <Button busy={busy} onClick={() => run(musicApi.brainzStop)}>
                {tr('Disconnect')}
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
              {lb.problem && <p className="text-bad">{lb.problem}</p>}
              <p className="text-faint">
                {rich('A free diary of what you listen to, by the people of MusicBrainz. Anyone can see it there. Copy the token from <a>your settings there</a>. What you play from now on goes. If Navidrome sends it too, turn that off, or it counts twice.', { a: (x) => <a className="text-accent hover:underline" href="https://listenbrainz.org/settings/" target="_blank" rel="noreferrer">{x}</a> })}
              </p>
              <Input type="password" aria-label={tr('ListenBrainz token')} placeholder={tr('Token')} value={token} onChange={(e) => setToken(e.target.value)} autoComplete="off" spellCheck={false} />
              <div className="flex flex-wrap gap-2">
                <Button type="submit" variant="primary" busy={busy} disabled={!token.trim()}>
                  {tr('Connect')}
                </Button>
                {lb.name && (
                  <Button type="button" onClick={() => run(musicApi.brainzStop)}>
                    {tr('Disconnect')}
                  </Button>
                )}
              </div>
            </form>
          )}
          {busy && <Spinner className="h-4 w-4" />}
          {error && (
            <p role="alert" className="text-bad">
              {error}
            </p>
          )}
        </section>
        <section className="border-t border-lift pt-5">
          <Button
            onClick={async () => {
              if (!(await dialogs.confirm({ title: tr('Forget what you listened to?'), message: tr('The list of what you played goes, for good. The number of plays of each song stays, and so does what went to ListenBrainz.'), confirm: tr('Forget it'), danger: true }))) return
              await run(musicApi.forgetPlays)
              qc.invalidateQueries({ queryKey: ['music', 'plays'] })
              qc.invalidateQueries({ queryKey: ['music', 'most'] })
            }}
          >
            {tr('Forget what I listened to')}
          </Button>
        </section>
      </div>
    </Modal>
  )
}
