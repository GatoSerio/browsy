import { useDeferredValue, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { EyeOff, Grid3x3, Library as Books, Search, SlidersHorizontal } from 'lucide-react'
import { Button, Input, LoadError, Modal, Spinner, cx } from '../../components/ui'
import { count } from '../../lib/counts'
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
  const [sheet, setSheet] = useState(false)
  const facets = useQuery({ queryKey: ['movies', 'facets'], queryFn: moviesApi.facets, enabled: more || sheet || filtered > 0, staleTime: 60_000 })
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
  const chosen = filtered + (shown !== 'all' ? 1 : 0) + (genre ? 1 : 0) + (hiding ? 1 : 0)
  const clear = (what: readonly string[]) => setParams((p) => (what.forEach((x) => p.delete(x)), p), { replace: true })
  // In the sheet of a phone each says what it is.
  const picks = (named?: boolean) => (
    <>
      <Pick named={named} label={tr('Show')} value={shown} onChange={(v) => set('show', v === 'all' ? '' : v)} options={Object.entries(SHOWN).map(([k, f]) => [k, f()])} />
      {genres.length > 0 && <Pick named={named} label={tr('Genre')} value={genre} onChange={(v) => set('genre', v)} options={[['', tr('Every genre')], ...genres.map((g) => [g, g] as [string, string])]} />}
      <Pick named={named} label={tr('Sort by')} value={sort} onChange={(v) => set('sort', v === 'name' ? '' : v)} options={Object.entries(SORTS).map(([k, f]) => [k, f()])} />
    </>
  )
  const morePicks = (named?: boolean) => (
    <>
      <Pick named={named} label={tr('Decade')} value={by.decade} onChange={(v) => set('decade', v)} options={[['', tr('Every decade')], ...decades(all).map((d) => [String(d), tr('{decade}s', { decade: d })] as [string, string])]} />
      <Pick named={named} label={tr('Length')} value={by.time} onChange={(v) => set('time', v)} options={[['', tr('Any length')], ...(series ? EACH : TIMES).map(([k, l]) => [k, l()] as [string, string])]} />
      {!f ? (
        facets.isError ? <LoadError query={facets} /> : <Spinner className="m-3" />
      ) : (
        <>
          <Pick named={named} label={tr('Sound')} value={by.sound} onChange={(v) => set('sound', v)} options={[['', tr('Sound in any language')], ...tongues(all, f, 'sound')]} />
          <Pick named={named} label={tr('Subtitles')} value={by.words} onChange={(v) => set('words', v)} options={[['', tr('With or without subtitles')], ...tongues(all, f, 'words')]} />
          <Pick named={named} label={series ? tr('Creator') : tr('Director')} value={by.by} onChange={(v) => set('by', v)} options={[['', series ? tr('Every creator') : tr('Every director')], ...makers(all, f)]} />
        </>
      )}
    </>
  )
  const collections = sets && (
    <Link to="/movies/sets" className="inline-flex min-h-11 items-center gap-2 rounded-control text-read text-accent hover:underline sm:px-3">
      <Books className="h-4 w-4" /> {tr('Collections')}
    </Link>
  )
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <div className="relative min-w-0 flex-1 sm:max-w-sm sm:min-w-48">
          <Search className="pointer-events-none absolute top-3.5 left-3 h-4 w-4 text-faint" />
          <Input type="search" aria-label={label} placeholder={label} value={text} onChange={(e) => set('q', e.target.value)} className="pl-9" />
        </div>
        {/* A phone has one button for all of it. */}
        <Button aria-label={chosen ? tr('Filters ({n})', { n: chosen }) : tr('Filters')} title={tr('Filters')} onClick={() => setSheet(true)} className="relative w-11 px-0 sm:hidden">
          <SlidersHorizontal className={cx('h-5 w-5', chosen > 0 && 'text-accent')} />
          {chosen > 0 && <span className="absolute -top-1 -right-1 h-5 min-w-5 rounded-full bg-main px-1 text-center text-tiny text-white">{chosen}</span>}
        </Button>
        <div className="contents max-sm:hidden">
          {picks()}
          <Button aria-expanded={more} onClick={() => setMore(!more)}>
            <SlidersHorizontal className={cx('h-4 w-4', filtered > 0 && 'text-accent')} /> {filtered ? tr('Filters ({n})', { n: filtered }) : tr('Filters')}
          </Button>
          <Button aria-pressed={hide} onClick={toggle}>
            <EyeOff className={cx('h-4 w-4', hide && 'text-accent')} /> {tr('Hide what I have seen')}
          </Button>
          <Button aria-pressed={small} title={tr('Smaller posters, more in each row')} onClick={() => setSmall(!small)}>
            <Grid3x3 className={cx('h-4 w-4', small && 'text-accent')} /> {tr('Small posters')}
          </Button>
          {collections}
        </div>
      </div>
      {more && (
        <div role="group" aria-label={tr('Filters')} className="mb-4 flex flex-wrap items-center gap-2 rounded-card bg-raised p-3 max-sm:hidden">
          {morePicks()}
          {filtered > 0 && (
            <Button variant="ghost" onClick={() => clear(FILTERS)}>
              {tr('Clear the filters')}
            </Button>
          )}
        </div>
      )}
      {sheet && (
        <Modal title={tr('Filters')} onClose={() => setSheet(false)}>
          <div className="space-y-4 text-read">
            <div className="grid grid-cols-2 gap-3">
              {picks(true)}
              {morePicks(true)}
            </div>
            <label className="flex items-center gap-3">
              <input type="checkbox" checked={hide} onChange={toggle} /> {tr('Hide what I have seen')}
            </label>
            <label className="flex items-center gap-3">
              <input type="checkbox" checked={small} onChange={() => setSmall(!small)} /> {tr('Small posters')}
            </label>
            {collections}
            <div className="flex justify-end gap-2">
              {chosen > 0 && (
                <Button variant="ghost" onClick={() => (clear(['show', 'genre', ...FILTERS]), hide && toggle())}>
                  {tr('Clear the filters')}
                </Button>
              )}
              <Button variant="primary" onClick={() => setSheet(false)}>
                {tr('Show {n}', { n: count(list.length, series ? 'series' : 'film') })}
              </Button>
            </div>
          </div>
        </Modal>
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

function Pick({ label, named, value, onChange, options }: { label: string; named?: boolean; value: string; onChange: (v: string) => void; options: [string, string][] }) {
  const field = (
    <select aria-label={label} title={label} className={cx('field', named && 'w-full')} value={value} onChange={(e) => onChange(e.target.value)}>
      {options.map(([v, l]) => (
        <option key={v} value={v}>
          {l}
        </option>
      ))}
    </select>
  )
  if (!named) return field
  return (
    <label className="block min-w-0">
      <span className="mb-1 block text-side text-faint">{label}</span>
      {field}
    </label>
  )
}
