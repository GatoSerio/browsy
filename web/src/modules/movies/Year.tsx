import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { CalendarDays, Pencil } from 'lucide-react'
import { BarList, Columns } from '../../components/charts'
import { Heading } from '../../components/Listing'
import { IconButton, LoadError, Waiting, cx, selectCls } from '../../components/ui'
import { count } from '../../lib/counts'
import { hours } from '../../lib/format'
import { locale, tr, trc } from '../../lib/i18n'
import { moviesApi, type Card, type Year } from './api'
import DiaryDialog from './DiaryDialog'
import { Face, Picture, itemLink } from './parts'
import { Stars } from './Stars'

const month = (i: number, form: 'narrow' | 'long') => new Date(2000, i, 1).toLocaleDateString(locale, { month: form })
const long = (s: number) => (s < 60 ? tr('0 min') : hours(s))
const sum = (l: number[]) => l.reduce((a, b) => a + b, 0)

// What someone watched in a year, for them alone.
export default function YearPage() {
  const [params, setParams] = useSearchParams()
  const at = Number(params.get('year')) || undefined
  const q = useQuery({ queryKey: ['movies', 'year', at], queryFn: () => moviesApi.year(at), placeholderData: keepPreviousData })
  const [editing, setEditing] = useState<Card>()
  if (q.isLoading) return <Waiting className="py-12" label={tr('Adding it up…')} />
  if (!q.data) return <LoadError query={q} />
  const y = q.data
  const episodes = sum(y.episodesBy)
  const seconds = sum(y.seconds)
  const best = Math.max(0, ...y.films.map((f) => f.stars))
  const tiles = [
    [tr('Films'), y.films.length.toLocaleString(locale)],
    [tr('Episodes'), episodes.toLocaleString(locale)],
    [tr('Time'), long(seconds)],
    [tr('Days'), y.days.toLocaleString(locale)],
  ]
  const months = (list: number[]) => list.map((value, i) => ({ label: month(i, 'narrow'), long: month(i, 'long'), value }))
  return (
    <div className={cx(q.isPlaceholderData && 'opacity-60')}>
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <Heading back="/movies">{tr('My {year}', { year: y.year })}</Heading>
        {y.years.length > 1 && (
          <select aria-label={tr('Year')} className={selectCls} value={y.year} onChange={(e) => setParams({ year: e.target.value }, { replace: true })}>
            {y.years.map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        )}
      </div>
      <dl className="mb-8 grid max-w-5xl grid-cols-2 gap-3 lg:grid-cols-4">
        {tiles.map(([label, value]) => (
          <div key={label} className="rounded-control bg-raised p-4">
            <dt className="text-side text-faint">{label}</dt>
            <dd className="mt-1 text-xl font-semibold">{value}</dd>
          </div>
        ))}
      </dl>
      {y.days > 0 && (
        <div className="mb-8 max-w-5xl gap-10 lg:grid lg:grid-cols-2">
          <section className="mb-6" aria-label={tr('Films by month')}>
            <h3 className="mb-3 text-base font-semibold text-ink">{tr('Films by month')}</h3>
            <Columns label={tr('Films watched by month')} rows={months(y.filmsBy)} format={(v) => count(v, 'film')} />
          </section>
          <section className="mb-6" aria-label={tr('Time by month')}>
            <h3 className="mb-3 text-base font-semibold text-ink">{tr('Time by month')}</h3>
            <Columns label={tr('Time watching by month')} rows={months(y.seconds)} format={long} />
          </section>
          {y.genres.length > 0 && (
            <section className="mb-6" aria-label={tr('Genres')}>
              <h3 className="mb-3 text-base font-semibold text-ink">{tr('Genres')}</h3>
              <BarList rows={y.genres.map((g) => ({ key: g.name, label: g.name, value: g.n, display: g.n.toLocaleString(locale) }))} />
            </section>
          )}
          {y.shows.length > 0 && (
            <section className="mb-6" aria-label={trc('many', 'Series')}>
              <h3 className="mb-3 text-base font-semibold text-ink">{trc('many', 'Series')}</h3>
              <ul className="space-y-1">
                {y.shows.map((s) => (
                  <li key={s.title} className="flex items-center gap-3 text-read">
                    <Series s={s} />
                    <span className="shrink-0 text-faint">{count(s.episodes, 'episode')}</span>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>
      )}
      <Faces title={tr('Actors seen most')} all={y.people.actors} />
      <Faces title={tr('Directors seen most')} all={y.people.directors} />
      <h3 className="mb-3 text-base font-semibold text-ink">{trc('films', 'Watched')}</h3>
      {!y.films.length && <p className="py-8 text-center text-read text-faint">{tr('No film watched in {year}. One you see here to the end comes to this list; in a film’s page you can also add a day by hand.', { year: y.year })}</p>}
      <ul className="grid grid-cols-[repeat(auto-fill,minmax(7rem,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(9rem,1fr))]">
        {y.films.map((f) => (
          <li key={f.id} className="min-w-0">
            <Poster f={f} />
            <div className="flex items-center justify-between gap-1 text-side text-faint">
              <span className="min-w-0">
                {new Date(`${f.day}T12:00`).toLocaleDateString(locale, { day: 'numeric', month: 'short' })}
                {f.again && ` · ${tr('again')}`}
              </span>
              {f.film && (
                <IconButton label={tr('Change when you watched {title}', { title: f.title })} onClick={() => setEditing(f.film)}>
                  <Pencil className="h-3.5 w-3.5" />
                </IconButton>
              )}
            </div>
            {f.stars > 0 && (
              <span className={cx('block', f.stars === best && 'font-medium')}>
                <Stars value={f.stars} />
              </span>
            )}
          </li>
        ))}
      </ul>
      <p className="mt-8 flex items-center gap-2 text-side text-faint">
        <CalendarDays className="h-4 w-4 shrink-0" /> {tr('Only you see this page. Of what you saw before Browsy kept the days, only the last time counts.')}
      </p>
      {editing && <DiaryDialog c={editing} onClose={() => setEditing(undefined)} />}
    </div>
  )
}

function Series({ s }: { s: Year['shows'][number] }) {
  if (!s.id) return <span className="min-w-0 flex-1 truncate py-2">{s.title}</span>
  const c: Card = { id: s.id, kind: 'Series', title: s.title, added: 0, picture: s.picture ?? '', wide: false }
  return (
    <Link to={itemLink(s.id)} className="flex min-w-0 flex-1 items-center gap-3 rounded-control p-1 hover:bg-raised">
      <Picture c={c} small className="aspect-[2/3] w-8 shrink-0" />
      <span className="truncate">{s.title}</span>
    </Link>
  )
}

function Poster({ f }: { f: Year['films'][number] }) {
  const words = <span className="mt-1.5 line-clamp-2 text-read break-words text-ink">{f.title}</span>
  if (f.film)
    return (
      <Link to={itemLink(f.film.id)} className="block">
        <Picture c={f.film} className="aspect-[2/3] w-full" />
        {words}
      </Link>
    )
  return (
    <>
      <span aria-hidden className="flex aspect-[2/3] w-full items-center justify-center rounded-mark bg-raised p-3 text-center text-read text-soft">
        <span className="line-clamp-5">{f.title}</span>
      </span>
      {words}
    </>
  )
}

function Faces({ title, all }: { title: string; all: Year['people']['actors'] }) {
  if (!all.length) return null
  return (
    <section aria-label={title} className="mb-8">
      <h3 className="mb-3 text-base font-semibold text-ink">{title}</h3>
      <ul className="-mx-4 flex snap-x gap-4 overflow-x-auto px-4 pb-2">
        {all.map((p) => (
          <li key={p.id} className="w-24 shrink-0 snap-start scroll-ml-4 text-center">
            <Link to={`/movies/p/${p.id}`} className="group block">
              <Face p={{ ...p, picture: p.picture ? '1' : undefined }} className="mx-auto h-20 w-20" />
              <span className="mt-1.5 line-clamp-2 text-read break-words text-ink group-hover:underline">{p.name}</span>
              <span className="block text-label text-faint">{tr('in {n}', { n: p.n })}</span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  )
}
