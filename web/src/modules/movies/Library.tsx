import { useDeferredValue, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { EyeOff, Library as Books, Search } from 'lucide-react'
import { Button, Input, cx } from '../../components/ui'
import { fold } from '../../lib/fold'
import { locale, tr } from '../../lib/i18n'
import type { Card } from './api'
import { Grid } from './parts'

const SORTS = { name: () => tr('Name'), new: () => tr('Newest here'), year: () => tr('Year'), rating: () => tr('Rating') }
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
}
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
  const genres = useMemo(() => [...new Set(all.flatMap((c) => c.genres ?? []))].sort(byName.compare), [all])
  const typed = useDeferredValue(text)
  const hiding = hide && shown !== 'seen' // asked for just those
  const list = useMemo(() => {
    const words = fold(typed).split(/\s+/).filter(Boolean)
    return all
      .filter((c) => passes[shown](c) && !(hiding && c.seen) && (!genre || c.genres?.includes(genre)) && words.every((w) => fold(`${c.title} ${c.year ?? ''}`).includes(w)))
      .sort((a, b) => order[sort](a, b) || order.name(a, b))
  }, [all, typed, shown, hiding, genre, sort])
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
        <Button aria-pressed={hide} onClick={toggle}>
          <EyeOff className={cx('h-4 w-4', hide && 'text-accent')} /> {tr('Hide what I have seen')}
        </Button>
        {sets && (
          <Link to="/movies/sets" className="inline-flex min-h-11 items-center gap-2 rounded-control px-3 text-read text-accent hover:underline">
            <Books className="h-4 w-4" /> {tr('Collections')}
          </Link>
        )}
      </div>
      {list.length ? <Grid all={list} /> : <p className="py-16 text-center text-read text-faint">{all.length ? tr('Nothing like that here.') : series ? tr('No series here yet. New ones show some seconds after they arrive.') : tr('No movies here yet. New ones show some seconds after they arrive.')}</p>}
    </>
  )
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
