import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { Check, ScanSearch, Trash2 } from 'lucide-react'
import { Button, LoadError, Waiting, cx, useDialogs, useToast } from '../../components/ui'
import { Empty, Heading, Task, Tasks } from '../../components/Listing'
import { formatBytes } from '../../lib/format'
import { count } from '../../lib/counts'
import { locale, tr, trServer, trc, trn } from '../../lib/i18n'
import { LACKS, moviesApi, type Copy, type Done, type Lack, type Lacking } from './api'
import Clean from './Clean'
import Order from './Order'
import MatchDialog from './MatchDialog'
import { episodeCode, first, howLong, lang, seasonName, titleOf } from './names'
import { Picture, itemLink, useMark } from './parts'

// What the library lacks, for an admin to put right.

const SAY: Record<Lack, { label: string; help: string }> = {
  found: { label: tr('Not found'), help: tr('The Movie Database has nothing by this name. Choose the right one, or say that it isn’t there.') },
  sure: { label: tr('Is it this one?'), help: tr('These were found by their year, under another title. Say whether it is right.') },
  episodes: { label: tr('Missing episodes'), help: tr('Shown already, and not here. In a series’ page you see which they are.') },
  one: { label: tr('Here more than once'), help: tr('The best one comes first. The others go to the trash, and what people saw or liked passes to the one that stays.') },
  words: { label: tr('Without subtitles'), help: tr('No sound and no subtitles in {language}. Put a file beside the film with its name and the language, such as “Film.{code}.srt”.', { language: lang(locale.slice(0, 2)), code: locale.slice(0, 2) }) },
  poster: { label: tr('Without a poster'), help: tr('Choose the right one at The Movie Database, or put a picture called poster.jpg in the film’s folder.') },
  plot: { label: tr('Without a description'), help: tr('Choose the right one at The Movie Database. Some have no description there.') },
  year: { label: tr('Without a year'), help: tr('With the year in its name, such as “Film (1999)”, a film is easier to find.') },
  number: { label: tr('Episodes without a number'), help: tr('Their name doesn’t say which episode they are. Rename the file to something like “Name S01E02”.') },
  read: { label: tr('Files that can’t be read'), help: tr('Browsy made nothing of these files: they may be damaged, or not all here yet.') },
}

const home = '/movies/tidy'
const at = (lack: string) => `${home}?lacks=${lack}`

export default function Tidy() {
  const [params] = useSearchParams()
  const lack = params.get('lacks')
  if (lack === 'room') return <Clean />
  if (lack === 'order') return <Order />
  return LACKS.includes(lack as Lack) ? <Missing key={lack} lack={lack as Lack} /> : <Overview />
}

function Overview() {
  const q = useQuery({ queryKey: ['movies', 'tidy'], queryFn: () => moviesApi.tidy(locale) })
  const room = useQuery({ queryKey: ['movies', 'goes', 7], queryFn: () => moviesApi.goes(7) }).data
  if (q.isLoading) return <Waiting className="py-12" label={tr('Looking through the library…')} />
  if (!q.data) return <LoadError query={q} />
  const n = q.data
  return (
    <>
      <Heading back="/movies">{tr('Tidy up')}</Heading>
      <div className="h-4" />
      <Tasks>
        <Task to={at('order')} label={tr('Put in order')}>
          {tr('Names and folders after one pattern')}
        </Task>
        <Task to={at('room')} label={tr('Make room')} done={room && !room.films.length}>
          {!room ? '…' : room.films.length ? tr('{n} seen, {size}', { n: count(room.films.length, 'film'), size: formatBytes(room.films.reduce((s, f) => s + f.size, 0)) }) : tr('Nothing seen that can go')}
        </Task>
        {LACKS.map((l) => (
          <Task key={l} to={at(l)} label={SAY[l].label} done={!n[l]}>
            {n[l] ? n[l].toLocaleString(locale) : tr('None')}
          </Task>
        ))}
      </Tasks>
    </>
  )
}

function Missing({ lack }: { lack: Lack }) {
  const q = useQuery({ queryKey: ['movies', 'lacking', lack], queryFn: () => moviesApi.lacking(lack, locale) })
  const [matching, setMatching] = useState<Lacking>()
  return (
    <>
      <Heading back={home}>{SAY[lack].label}</Heading>
      <p className="mt-1 mb-4 max-w-2xl text-read text-faint">{SAY[lack].help}</p>
      {q.isLoading && <Waiting className="py-12" label={tr('Loading…')} />}
      {q.isError && !q.data && <LoadError query={q} />}
      {q.data && !q.data.all.length && <Empty>{tr('None left.')}</Empty>}
      {q.data && q.data.of > q.data.all.length && <p className="mb-3 text-read text-faint">{tr('The first {shown} of {of} are shown.', { shown: q.data.all.length, of: q.data.of.toLocaleString(locale) })}</p>}
      <ul className={lack === 'one' ? 'space-y-6' : 'divide-y divide-lift'}>{q.data?.all.map((x) => (x.copies ? <Copies key={x.what} what={x.what} all={x.copies} /> : <Lacks key={x.what} x={x} lack={lack} onMatch={() => setMatching(x)} />))}</ul>
      {matching && <MatchDialog item={matching} onClose={() => setMatching(undefined)} />}
    </>
  )
}

export const gapName = (g: { season: number; episodes?: number[]; all?: number }) =>
  g.episodes ? `${seasonName(g.season)}: ${trn(g.episodes.length, 'episode {list}', 'episodes {list}', { list: g.episodes.join(', ') })}` : `${seasonName(g.season)}: ${tr('all of it ({n})', { n: count(g.all ?? 0, 'episode') })}`

function Lacks({ x, lack, onMatch }: { x: Lacking; lack: Lack; onMatch: () => void }) {
  const mark = useMark()
  const match = ['found', 'sure', 'poster', 'plot'].includes(lack) && x.kind !== 'Episode'
  const name = x.show ? `${x.show} · ${x.episode ? `${episodeCode(x)} · ` : ''}${titleOf(x)}` : titleOf(x)
  return (
    <li className="flex flex-wrap items-center gap-3 py-3" aria-label={name}>
      <Link to={itemLink(x.id)} tabIndex={-1} aria-hidden className="shrink-0">
        <Picture c={x} small className={x.wide ? 'aspect-video w-24' : 'aspect-[2/3] w-12'} />
      </Link>
      <div className="min-w-48 flex-1 text-read">
        <Link to={itemLink(x.id)} className="font-medium break-words hover:underline">
          {name} {!!x.year && <span className="font-normal text-faint">({x.year})</span>}
        </Link>
        {x.there && <p className="text-soft">{tr('At The Movie Database: {title}', { title: `${x.there}${x.thereYear ? ` (${x.thereYear})` : ''}` })}</p>}
        {x.missing?.map((g) => <p key={g.season} className="text-soft">{gapName(g)}</p>)}
        {!!x.without && <p className="text-soft">{tr('{n} of {of} episodes', { n: x.without, of: x.of! })}</p>}
        {x.path && <p className="text-side break-all text-faint">{x.path}</p>}
      </div>
      <div className="flex flex-wrap gap-2">
        {lack === 'sure' && (
          <Button onClick={() => mark(() => moviesApi.match(x.id, x.tmdb!))}>
            <Check className="h-4 w-4" /> {tr('It is this one')}
          </Button>
        )}
        {match && (
          <Button variant={lack === 'found' ? 'primary' : 'default'} onClick={onMatch}>
            <ScanSearch className="h-4 w-4" /> {lack === 'sure' ? tr('Choose another') : tr('Choose the right one')}
          </Button>
        )}
        {lack !== 'sure' && (
          <Button variant="ghost" className="text-faint" onClick={() => mark(() => moviesApi.fine(x.what))}>
            {tr('Fine as it is')}
          </Button>
        )}
      </div>
    </li>
  )
}

// How it went, in a toast.
export function useDone() {
  const toast = useToast()
  return (d: Done) => {
    if (d.gone) toast(trn(d.gone, 'Moved {n} file to the trash', 'Moved {n} files to the trash'))
    if (d.failed.length) toast(`${d.failed[0].title}: ${trServer(d.failed[0].why)}`, 'error')
  }
}

const quality = (c: Copy) => [c.height && `${c.height}p`, c.codec.toUpperCase(), c.range, formatBytes(c.size), !!c.seconds && howLong(c.seconds)].filter(Boolean).join(' · ')
const langs = (all: string[]) => all.map((l) => first(lang(l))).join(', ')

function Copies({ what, all }: { what: string; all: Copy[] }) {
  const mark = useMark()
  const done = useDone()
  const { confirm } = useDialogs()
  const c = all[0]
  const name = c.show ? `${c.show} · ${episodeCode(c)}` : titleOf(c)
  // Another length is often another cut of the film.
  const cuts = all.some((x) => x.seconds && c.seconds && Math.abs(x.seconds - c.seconds) > 90)
  const keep = async (x: Copy) => {
    const out = all.filter((o) => o !== x)
    const ok = await confirm({
      title: tr('Move {n} to the trash?', { n: count(out.length, 'file') }),
      message: tr('{file} stays. This is about {size}, freed when the trash is emptied.', { file: x.path.split('/').pop()!, size: formatBytes(out.reduce((n, o) => n + o.size, 0)) }),
      confirm: tr('Move to the trash'),
      danger: true,
    })
    if (ok) await mark(async () => done(await moviesApi.keepCopy(x.id)))
  }
  return (
    <li className="rounded-card bg-raised p-3 sm:p-4" aria-label={name}>
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <h3 className="min-w-48 flex-1 text-read font-medium break-words">
          {name} {!!c.year && <span className="font-normal text-faint">({c.year})</span>}
        </h3>
        <Button variant="ghost" onClick={() => mark(() => moviesApi.fine(what))}>
          {tr('Keep them all')}
        </Button>
      </div>
      {cuts && <p className="mb-3 text-read text-warn">{tr('They aren’t of the same length: one may be another version of the film.')}</p>}
      <ul className={cx('grid gap-3 md:grid-cols-2', all.length > 2 && 'xl:grid-cols-3')}>
        {all.map((x) => (
          <li key={x.id} className="flex min-w-0 flex-col gap-3 rounded-control bg-lift/50 p-3 text-read">
            <div className="flex-1">
              <p>{quality(x)}</p>
              {!!x.sound.length && <p className="text-soft">{tr('Sound: {list}', { list: langs(x.sound) })}</p>}
              {!!x.words.length && <p className="text-soft">{tr('Subtitles: {list}', { list: langs(x.words) })}</p>}
              <p className="mt-1 text-side break-all text-faint">{x.path}</p>
            </div>
            <Button className="w-full" onClick={() => keep(x)}>
              <Trash2 className="h-4 w-4" /> {trc('film', 'Keep only this one')}
            </Button>
          </li>
        ))}
      </ul>
    </li>
  )
}
