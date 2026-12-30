import { useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { Dices, Play } from 'lucide-react'
import { Chips } from '../../components/Choice'
import { Empty, Heading } from '../../components/Listing'
import { Button } from '../../components/ui'
import { locale, tr, trc } from '../../lib/i18n'
import { moviesApi, type All, type Card } from './api'
import { howLong } from './names'
import { Bar, Picture, itemLink, partSeen, watchLink } from './parts'

const TIMES = [30, 60, 90, 120, 150, 0] // minutes; 0 for all the time there is
const SLACK = 5 * 60 // seconds: the credits can wait
const SHOWN = 3

// What a person seems to like, by genre: how much more than the others.
function taste(all: Card[]) {
  const of = new Map<string, number>()
  for (const c of all) {
    const n = (c.stars ? c.stars - 5 : 0) + (c.favorite ? 4 : 0) + (c.seen ? 1 : 0)
    for (const g of c.genres ?? []) of.set(g, (of.get(g) ?? 0) + n)
  }
  const most = Math.max(1, ...of.values())
  return (c: Card) => Math.max(0, ...(c.genres ?? []).map((g) => (of.get(g) ?? 0) / most))
}

// In any order, those one would rather see more often first.
function shuffle(all: Card[], likes: (c: Card) => number) {
  const w = (c: Card) => 1 + 2 * likes(c) + (c.want ? 3 : 0) + (c.position ? 1 : 0) + Math.max(0, (c.rating ?? 6) - 6) / 2
  return all
    .map((c) => ({ c, at: Math.random() ** (1 / w(c)) }))
    .sort((a, b) => b.at - a.at)
    .map((x) => x.c)
}

// Something to see now, for who doesn't know what: by the time there is and
// the mood, a few at a time.
export default function Tonight({ all }: { all: All }) {
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const set = (k: string, v: string) =>
    setParams((p) => {
      if (v) p.set(k, v)
      else p.delete(k)
      return p
    }, { replace: true })
  const time = Number(params.get('time')) || 0
  const genre = params.get('genre') ?? ''
  const what = params.get('what') === 'films' || params.get('what') === 'series' ? params.get('what')! : 'all'
  const [turn, setTurn] = useState(0)
  const facets = useQuery({ queryKey: ['movies', 'facets'], queryFn: moviesApi.facets, staleTime: 300_000 }).data
  // In the order of when the page opened: marking one doesn't stir the rest.
  const mixed = useMemo(() => {
    const both = [...all.films, ...all.shows]
    return shuffle(both.filter((c) => !c.seen), taste(both))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  const genres = useMemo(() => {
    const n = new Map<string, number>()
    for (const c of mixed) for (const g of c.genres ?? []) n.set(g, (n.get(g) ?? 0) + 1)
    return [...n].sort((a, b) => b[1] - a[1]).slice(0, 12).map(([g]) => g).sort((a, b) => a.localeCompare(b, locale))
  }, [mixed])
  const lasts = (c: Card) => (c.kind === 'Series' ? (facets?.of[c.id]?.each ?? 0) : Math.max(0, (c.seconds ?? 0) - (c.position ?? 0)))
  const fits = mixed.filter((c) => {
    if (what === 'films' ? c.kind !== 'Movie' : what === 'series' && c.kind !== 'Series') return false
    if (genre && !c.genres?.includes(genre)) return false
    return !time || (lasts(c) > 0 && lasts(c) <= time * 60 + SLACK)
  })
  const at = fits.length ? (turn * SHOWN) % fits.length : 0
  const shown = fits.slice(at, at + SHOWN)
  const pick = (k: string, v: string) => (setTurn(0), set(k, v))
  return (
    <>
      <Heading back="/movies">{tr('What to watch')}</Heading>
      <div className="mt-4 mb-6 max-w-3xl space-y-4">
        <Chips title={tr('How much time do you have?')} label={tr('Time')} value={time} onChange={(v) => pick('time', v ? String(v) : '')} options={TIMES.map((m) => [m, m ? howLong(m * 60) : tr('All night')] as const)} />
        <Chips title={tr('What')} label={tr('What')} value={what} onChange={(v) => pick('what', v === 'all' ? '' : v)} options={[['all', tr('Either')], ['films', tr('A film')], ['series', tr('A series')]]} />
        {genres.length > 1 && <Chips title={tr('In the mood for')} label={tr('Genre')} value={genre} onChange={(v) => pick('genre', v)} options={[['', tr('Anything')], ...genres.map((g) => [g, g] as [string, string])]} />}
      </div>
      {!shown.length ? (
        <Empty>{mixed.length ? tr('Nothing fits. Give it more time, or another genre.') : tr('You have seen everything here.')}</Empty>
      ) : (
        <>
          <ul aria-live="polite" className="grid max-w-4xl gap-6 sm:grid-cols-3">
            {shown.map((c) => (
              <li key={c.id} className="flex min-w-0 gap-4 sm:block">
                <Link to={itemLink(c.id)} className="w-28 shrink-0 sm:block sm:w-auto">
                  <Picture c={c} className="aspect-[2/3] w-full">
                    <Bar at={partSeen(c)} />
                  </Picture>
                </Link>
                <div className="min-w-0 flex-1 sm:mt-3">
                  <Link to={itemLink(c.id)} className="font-medium break-words hover:underline">
                    {c.title}
                  </Link>
                  <p className="mt-0.5 mb-3 text-read text-faint">{[c.year, lasts(c) > 0 && (c.kind === 'Series' ? tr('{time} each', { time: howLong(lasts(c)) }) : c.position ? tr('{time} left', { time: howLong(lasts(c)) }) : howLong(lasts(c))), c.kind === 'Series' && trc('one', 'Series')].filter(Boolean).join(' · ')}</p>
                  {/* A series is chosen here, and its page knows the next episode. */}
                  <Button variant="primary" aria-label={c.kind === 'Series' ? tr('Open {name}', { name: c.title }) : tr('Play {name}', { name: c.title })} onClick={() => navigate(c.kind === 'Series' ? itemLink(c.id) : watchLink(c.id))}>
                    <Play className="h-4 w-4 fill-current" /> {c.kind === 'Series' ? tr('Open') : tr('Play')}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
          {fits.length > SHOWN && (
            <Button className="mt-6" onClick={() => setTurn(turn + 1)}>
              <Dices className="h-4 w-4" /> {tr('Others')}
            </Button>
          )}
        </>
      )}
    </>
  )
}
