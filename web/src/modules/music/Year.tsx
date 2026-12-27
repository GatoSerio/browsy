import { Link } from 'react-router'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { ListPlus } from 'lucide-react'
import { useState } from 'react'
import Artwork from '../../components/Artwork'
import { BarList, Columns } from '../../components/charts'
import { Button, LoadError, Waiting, cx } from '../../components/ui'
import { Empty } from '../../components/Listing'
import { hours } from '../../lib/format'
import { albumLink, artistLink, coverUrl, lasts, musicApi } from './api'
import { AddToPlaylist, PlayBoth, Section, SongList } from './parts'

const plays = (n: number) => `${n.toLocaleString()} ${n === 1 ? 'play' : 'plays'}`
const month = (i: number, form: 'narrow' | 'long') => new Date(2000, i, 1).toLocaleDateString(undefined, { month: form })
const long = (s: number) => (s < 60 ? '0 min' : hours(s))

// A year of listening in a page.
export default function YearPage({ person, name, year, onYear }: { person?: number; name?: string; year?: number; onYear: (y: number) => void }) {
  const q = useQuery({ queryKey: ['music', 'year', person, year], queryFn: () => musicApi.year(person, year), placeholderData: keepPreviousData, staleTime: 60_000 })
  const [adding, setAdding] = useState(false)
  if (q.isLoading) return <Waiting className="py-12" label="Adding it up…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const y = q.data
  if (!y.years.length) return <Empty>{name ? 'Nothing yet.' : 'Nothing yet. What you listen to from now on will be here.'}</Empty>
  const tiles = [
    ['Listened', long(y.seconds), plays(y.plays)],
    ['Songs', y.songs.toLocaleString(), `on ${y.albums.toLocaleString()} ${y.albums === 1 ? 'album' : 'albums'}`],
    ['Artists', y.artists.toLocaleString(), y.new.length > 0 && 'some of them new'],
    ['Days with music', y.days.toLocaleString(), y.streak > 1 && `${y.streak} in a row at most`],
    ['Biggest day', y.best && new Date(`${y.best.day}T12:00`).toLocaleDateString(undefined, { day: 'numeric', month: 'long' }), y.best && long(y.best.seconds)],
  ] as const
  const people = (list: typeof y.top.artists) => (
    <ul className="flex flex-wrap gap-2">
      {list.map((a) => (
        <li key={a.id} className="max-w-full">
          <Link to={artistLink(a.id!)} className="flex min-h-10 items-center gap-2 rounded-full border border-slate-700 px-3 text-sm hover:bg-slate-800">
            <span className="min-w-0 truncate">{a.name}</span>
            <span className="text-xs text-slate-400" title={plays(a.plays)}>
              {a.plays.toLocaleString()}
            </span>
          </Link>
        </li>
      ))}
    </ul>
  )
  return (
    <div className={cx(q.isPlaceholderData && 'opacity-60')}>
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <h2 className="text-2xl font-semibold">{name ? `${name}: ${y.year}` : `Your ${y.year}`}</h2>
        {(y.years.length > 1 || !y.years.includes(y.year)) && (
          <select aria-label="Year" className="min-h-11 rounded-lg border border-slate-700 bg-slate-900 px-3 text-sm" value={y.year} onChange={(e) => onYear(Number(e.target.value))}>
            {(y.years.includes(y.year) ? y.years : [y.year, ...y.years]).map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        )}
      </div>
      {!y.plays ? (
        <Empty>Nothing in {y.year}.</Empty>
      ) : (
        <>
          <dl className="mb-8 grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-5">
            {tiles.map(([label, value, more]) => (
              <div key={label} className="rounded-lg border border-slate-800 bg-slate-900 p-4 max-xl:last:col-span-full">
                <dt className="text-xs text-slate-400">{label}</dt>
                <dd className="mt-1 text-xl font-semibold">{value}</dd>
                <dd className="mt-0.5 text-xs text-slate-400">{more || '\u00a0'}</dd>
              </div>
            ))}
          </dl>
          <div className="gap-10 lg:grid lg:grid-cols-2">
            <Section title="Month by month">
              <Columns label="Listening by month" rows={y.months.map((s, i) => ({ label: month(i, 'narrow'), long: month(i, 'long'), value: s }))} format={long} />
            </Section>
            <Section title="Hour by hour">
              <Columns label="Listening by hour of the day" rows={y.hours.map((s, i) => ({ label: String(i), long: `from ${i}:00 to ${i + 1}:00`, value: s }))} format={long} every={3} />
            </Section>
          </div>
          <div className="gap-10 xl:grid xl:grid-cols-2">
            <Section title="Songs of the year">
              <div className="mb-3">
                <PlayBoth id={`year:${person ?? ''}:${y.year}`} get={() => y.top.songs}>
                  <Button onClick={() => setAdding(true)}>
                    <ListPlus className="h-4 w-4" /> Keep as a playlist
                  </Button>
                </PlayBoth>
              </div>
              <SongList songs={y.top.songs} id={`year:${person ?? ''}:${y.year}`} />
            </Section>
            <div>
              <Section title="Artists">{people(y.top.artists)}</Section>
              {y.new.length > 0 && <Section title="Heard for the first time">{people(y.new)}</Section>}
              {y.top.genres.length > 0 && (
                <Section title="Genres">
                  <BarList rows={y.top.genres.map((g) => ({ key: g.name, label: g.name, value: g.plays, display: g.plays.toLocaleString(), title: `${g.name}: ${plays(g.plays)}, ${lasts(g.seconds)}` }))} />
                </Section>
              )}
            </div>
          </div>
          {y.top.albums.length > 0 && (
            <Section title="Albums">
              <ul className="grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-x-4 gap-y-5">
                {y.top.albums.map((a) => (
                  <li key={a.id}>
                    <Link to={albumLink(a.id!)} className="group block rounded-lg outline-offset-4">
                      <Artwork src={coverUrl(a.cover)} lazy className="aspect-square w-full rounded-md" />
                      <span className="mt-2 line-clamp-2 text-sm font-medium group-hover:text-sky-300">{a.name}</span>
                      <span className="line-clamp-1 text-xs text-slate-400">{[a.artist, plays(a.plays)].filter(Boolean).join(' · ')}</span>
                    </Link>
                  </li>
                ))}
              </ul>
            </Section>
          )}
        </>
      )}
      {adding && <AddToPlaylist songs={y.top.songs} onClose={() => setAdding(false)} />}
    </div>
  )
}
