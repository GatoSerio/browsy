import { useDeferredValue, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { EyeOff, Grid3x3, Library as Books, Search, SlidersHorizontal } from 'lucide-react'
import { Button, Input, LoadError, Spinner, cx } from '../../components/ui'
import { fold } from '../../lib/fold'
import { locale, tr } from '../../lib/i18n'
import { moviesApi, type Card, type Facets } from './api'
import { first, lang } from './names'
import { Grid, setSmall, useSmall } from './parts'

const SORTS = { name: () => tr('Name'), new: () => tr('Newest here'), year: () => tr('Year'), rating: () => tr('Rating'), stars: () => tr('My stars') }
type Sort = keyof typeof SORTS
const SHOWN = { all: () => tr('All'), unseen: () => tr('Not seen'), seen: () => tr('Seen'), favorite: () => tr('Favourites'), want: () => tr('To watch') }
type Shown = keyof typeof SHOWN

const byName = new Intl.Collator(locale, { sensitivity: 'base', numeric: true })
const plain = (s: string) => s.replace(/^(?:the|a|an|o|a|os|as)\s+/i, '')
const order: Record<Sort, (a: Card, b: Card) => number> = {
  name: (a, b) => byName.compare(plain(a.title), plain(b.title)),
  new: (a, b) => b.added - a.added,
  year: (a, b) => (b.year ?? 0) - (a.year ?? 0),
  rating: (a, b) => (b.rating ?? 0) - (a.rating ?? 0),
  stars: (a, b) => (b.stars ?? 0) - (a.stars ?? 0),
}
const TIMES: [string, () => string, (m: number) => boolean][] = [
  ['90', () => tr('Up to 1 h 30'), (m) => m <= 90],
  ['120', () => tr('1 h 30 to 2 h'), (m) => m > 90 && m <= 120],
  ['long', () => tr('More than 2 h'), (m) => m > 120],
]
const EACH: typeof TIMES = [
  ['30', () => tr('Up to 30 min each'), (m) => m <= 30],
  ['50', () => tr('30 to 50 min each'), (m) => m > 30 && m <= 50],
  ['long', () => tr('More than 50 min each'), (m) => m > 50],
]
const FILTERS = ['decade', 'time', 'sound', 'words', 'by'] as const
const passes: Record<Shown, (c: Card) => boolean> = { all: () => true, unseen: (c) => !c.seen, seen: (c) => !!c.seen, favorite: (c) => !!c.favorite, want: (c) => !!c.want }

const HIDE = 'browsy.movies.hideSeen' // kept on this device

// All films, or all series. What is chosen stays in the address.
export default function Library({ all, series, sets }: { all: Card[]; series?: boolean; sets?: boolean }) {
  const [hide, setHide] = useState(() => !!localStorage.getItem(HIDE))
  const toggle = () => {
    if (hide) localStorage.removeItem(HIDE)
    else localStorage.setItem(HIDE, '1')
    setHide(!hide)
  }
  const small = useSmall()
  const [params, setParams] = useSearchParams()
  const text = params.get('q') ?? ''
  const sort = (params.get('sort') as Sort) in SORTS ? (params.get('sort') as Sort) : 'name'
  const shown = (params.get('show') as Shown) in SHOWN ? (params.get('show') as Shown) : 'all'
  const genre = params.get('genre') ?? ''
  const set = (k: string, v: string) =>
    setParams((p) => {
      if (v) p.set(k, v)
      else p.delete(k)
      return p
    }, { replace: true })
  const by = Object.fromEntries(FILTERS.map((f) => [f, params.get(f) ?? ''])) as Record<(typeof FILTERS)[number], string>
  const filtered = FILTERS.filter((f) => by[f]).length
  const [more, setMore] = useState(filtered > 0)
  const facets = useQuery({ queryKey: ['movies', 'facets'], queryFn: moviesApi.facets, enabled: more || filtered > 0, staleTime: 60_000 })
  const f = facets.data
  const genres = useMemo(() => [...new Set(all.flatMap((c) => c.genres ?? []))].sort(byName.compare), [all])
  const typed = useDeferredValue(text)
  const hiding = hide && shown !== 'seen' // asked for just those
  const list = useMemo(() => {
    const long = (series ? EACH : TIMES).find(([k]) => k === by.time)?.[2]
    const fits = (c: Card) => {
      if (!filtered) return true
      const x = f?.of[c.id]
      const minutes = Math.round((series ? (x?.each ?? 0) : (c.seconds ?? 0)) / 60)
      return (
        (!by.decade || (!!c.year && Math.floor(c.year / 10) * 10 === Number(by.decade))) &&
        (!long || (minutes > 0 && long(minutes))) &&
        (!by.sound || !!x?.sound?.includes(by.sound)) &&
        (!by.words || !!x?.words?.includes(by.words)) &&
        (!by.by || !!x?.by?.includes(Number(by.by)))
      )
    }
    const words = fold(typed).split(/\s+/).filter(Boolean)
    return all
      .filter((c) => passes[shown](c) && !(hiding && c.seen) && (!genre || c.genres?.includes(genre)) && words.every((w) => fold(`${c.title} ${c.year ?? ''}`).includes(w)) && fits(c))
      .sort((a, b) => order[sort](a, b) || order.name(a, b))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [all, typed, shown, hiding, genre, sort, series, f, filtered, ...FILTERS.map((x) => by[x])])
  const label = series ? tr('Search series') : tr('Search movies')
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <div className="relative min-w-48 flex-1 sm:max-w-sm">
          <Search className="pointer-events-none absolute top-3.5 left-3 h-4 w-4 text-faint" />
          <Input type="search" aria-label={label} placeholder={label} value={text} onChange={(e) => set('q', e.target.value)} className="pl-9" />
        </div>
        <Pick label={tr('Show')} value={shown} onChange={(v) => set('show', v === 'all' ? '' : v)} options={Object.entries(SHOWN).map(([k, f]) => [k, f()])} />
        {genres.length > 0 && <Pick label={tr('Genre')} value={genre} onChange={(v) => set('genre', v)} options={[['', tr('Every genre')], ...genres.map((g) => [g, g] as [string, string])]} />}
        <Pick label={tr('Sort by')} value={sort} onChange={(v) => set('sort', v === 'name' ? '' : v)} options={Object.entries(SORTS).map(([k, f]) => [k, f()])} />
        <Button aria-expanded={more} onClick={() => setMore(!more)}>
          <SlidersHorizontal className={cx('h-4 w-4', filtered > 0 && 'text-accent')} /> {filtered ? tr('Filters ({n})', { n: filtered }) : tr('Filters')}
        </Button>
        <Button aria-pressed={hide} onClick={toggle}>
          <EyeOff className={cx('h-4 w-4', hide && 'text-accent')} /> {tr('Hide what I have seen')}
        </Button>
        <Button aria-pressed={small} title={tr('Smaller posters, more in each row')} onClick={() => setSmall(!small)}>
          <Grid3x3 className={cx('h-4 w-4', small && 'text-accent')} /> {tr('Small posters')}
        </Button>
        {sets && (
          <Link to="/movies/sets" className="inline-flex min-h-11 items-center gap-2 rounded-control px-3 text-read text-accent hover:underline">
            <Books className="h-4 w-4" /> {tr('Collections')}
          </Link>
        )}
      </div>
      {more && (
        <div role="group" aria-label={tr('Filters')} className="mb-4 flex flex-wrap items-center gap-2 rounded-card bg-raised p-3">
          <Pick label={tr('Decade')} value={by.decade} onChange={(v) => set('decade', v)} options={[['', tr('Every decade')], ...decades(all).map((d) => [String(d), tr('{decade}s', { decade: d })] as [string, string])]} />
          <Pick label={tr('Length')} value={by.time} onChange={(v) => set('time', v)} options={[['', tr('Any length')], ...(series ? EACH : TIMES).map(([k, l]) => [k, l()] as [string, string])]} />
          {!f ? (
            facets.isError ? <LoadError query={facets} /> : <Spinner className="m-3" />
          ) : (
            <>
              <Pick label={tr('Sound')} value={by.sound} onChange={(v) => set('sound', v)} options={[['', tr('Sound in any language')], ...tongues(all, f, 'sound')]} />
              <Pick label={tr('Subtitles')} value={by.words} onChange={(v) => set('words', v)} options={[['', tr('With or without subtitles')], ...tongues(all, f, 'words')]} />
              <Pick label={series ? tr('Creator') : tr('Director')} value={by.by} onChange={(v) => set('by', v)} options={[['', series ? tr('Every creator') : tr('Every director')], ...makers(all, f)]} />
            </>
          )}
          {filtered > 0 && (
            <Button variant="ghost" onClick={() => setParams((p) => (FILTERS.forEach((x) => p.delete(x)), p), { replace: true })}>
              {tr('Clear the filters')}
            </Button>
          )}
        </div>
      )}
      {list.length ? <Grid all={list} /> : <p className="py-16 text-center text-read text-faint">{all.length ? tr('Nothing like that here.') : series ? tr('No series here yet. New ones show some seconds after they arrive.') : tr('No movies here yet. New ones show some seconds after they arrive.')}</p>}
    </>
  )
}

const decades = (all: Card[]) => [...new Set(all.filter((c) => c.year).map((c) => Math.floor(c.year! / 10) * 10))].sort((a, b) => b - a)

// The languages there are, the most common first.
function tongues(all: Card[], f: Facets, of: 'sound' | 'words'): [string, string][] {
  const n = new Map<string, number>()
  for (const c of all) for (const l of f.of[c.id]?.[of] ?? []) n.set(l, (n.get(l) ?? 0) + 1)
  return [...n].sort((a, b) => b[1] - a[1]).map(([l, x]) => [l, `${of === 'words' ? tr('Subtitles: {list}', { list: first(lang(l)) }) : first(lang(l))} (${x.toLocaleString(locale)})`])
}

// Who made them.
function makers(all: Card[], f: Facets): [string, string][] {
  const n = new Map<number, number>()
  for (const c of all) for (const p of f.of[c.id]?.by ?? []) n.set(p, (n.get(p) ?? 0) + 1)
  return [...n].map(([p, x]) => [String(p), `${f.people[p]} (${x.toLocaleString(locale)})`] as [string, string]).sort((a, b) => byName.compare(a[1], b[1]))
}

function Pick({ label, value, onChange, options }: { label: string; value: string; onChange: (v: string) => void; options: [string, string][] }) {
  return (
    <select aria-label={label} title={label} className="field" value={value} onChange={(e) => onChange(e.target.value)}>
      {options.map(([v, l]) => (
        <option key={v} value={v}>
          {l}
        </option>
      ))}
    </select>
  )
}
