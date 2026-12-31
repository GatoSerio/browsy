import { useEffect, useState, type ReactNode } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, Bell, BellOff, CalendarDays, Captions, Check, Clapperboard, Download, Ellipsis, FolderOpen, Link2, Lock, LockOpen, Play, RotateCcw, ScanSearch, Star } from 'lucide-react'
import { rawUrl, type User } from '../../api'
import { Button, IconButton, LoadError, Menu, MenuItem, Spinner, cx } from '../../components/ui'
import Choice from '../../components/Choice'
import Person from '../../components/Person'
import ShareDialog from '../../components/ShareDialog'
import { partOf } from '../../lib/app'
import { count } from '../../lib/counts'
import { formatBytes } from '../../lib/format'
import { clock } from '../../lib/subtitles'
import { useTitle } from '../../lib/useTitle'
import { locale, tr, trc } from '../../lib/i18n'
import { backdropUrl, moviesApi, type Episode, type Item, type Job, type Season } from './api'
import { dayOf, episodeCode, howLong, jobName, seasonName, soundName, titleOf, today, wordsName } from './names'
import { Bar, Credit, Face, FavoriteButton, Picture, Row, SeenButton, WantButton, itemLink, partSeen, useMark, watchLink } from './parts'
import { AwayGrid } from './PersonPage'
import MatchDialog from './MatchDialog'
import DiaryDialog from './DiaryDialog'
import WordsDialog from './WordsDialog'
import { KeepButton, KeepSeason } from './KeepButton'
import { StarPicker } from './Stars'

export default function ItemPage({ user }: { user: User }) {
  const { id = '' } = useParams()
  const q = useQuery({ queryKey: ['movies', 'item', id], queryFn: () => moviesApi.item(id) })
  const navigate = useNavigate()
  const item = q.data
  useTitle(item && titleOf(item))
  const [matching, setMatching] = useState(false)
  const back = backdropUrl(item ?? { id })
  return (
    <div className="relative">
      <header className="absolute inset-x-0 top-0 z-30 flex items-center gap-2 p-2 pt-[max(0.5rem,env(safe-area-inset-top))]">
        <IconButton label={tr('Back')} className="bg-ground/70 backdrop-blur" onClick={() => (window.history.state?.idx > 0 ? navigate(-1) : navigate('/movies'))}>
          <ArrowLeft className="h-5 w-5" />
        </IconButton>
        <span className="flex-1" />
        <Person />
      </header>
      {back && (
        <div aria-hidden className="relative h-[38vh] max-h-[26rem] overflow-hidden">
          <img src={back} alt="" className="h-full w-full object-cover object-[50%_25%]" onError={(e) => (e.currentTarget.style.visibility = 'hidden')} />
          <div className="absolute inset-0 bg-linear-to-t from-ground via-ground/30 to-transparent" />
        </div>
      )}
      <div className={cx('relative mx-auto max-w-5xl p-4', back ? '-mt-24' : 'pt-[calc(4rem+env(safe-area-inset-top))]')}>
        {q.isError ? <LoadError query={q} /> : !item ? <Spinner className="m-3" /> : <About item={item} user={user} onMatch={() => setMatching(true)} />}
      </div>
      {matching && item && <MatchDialog item={item} onClose={() => setMatching(false)} />}
    </div>
  )
}

function About({ item, user, onMatch }: { item: Item; user: User; onMatch: () => void }) {
  const film = item.kind === 'Movie' || item.kind === 'Episode'
  const facts = [item.kind === 'Episode' && episodeCode(item), item.year, film && item.seconds && howLong(item.seconds), item.official, item.genres?.slice(0, 3).join(', ')].filter(Boolean)
  return (
    <>
      <div className="flex gap-4 sm:gap-6">
        {item.kind !== 'Episode' && <Picture c={item} className="aspect-[2/3] w-28 shrink-0 self-start sm:w-48" />}
        <div className="min-w-0 flex-1 self-end">
          {item.showId && (
            <Link to={itemLink(item.showId)} className="text-read text-accent hover:underline">
              {item.show}
            </Link>
          )}
          <h1 className="text-2xl font-semibold break-words sm:text-3xl">{titleOf(item)}</h1>
          <p className="mt-1 flex flex-wrap items-center gap-x-2 text-read text-soft">
            {facts.map((x, i) => (
              <span key={i}>{x}</span>
            ))}
            {!!item.rating && (
              <span className="inline-flex items-center gap-1">
                <Star aria-label={tr('Rating')} className="h-3.5 w-3.5 fill-current text-warn" /> {item.rating.toLocaleString(locale, { maximumFractionDigits: 1 })}
              </span>
            )}
          </p>
        </div>
      </div>
      <Actions item={item} film={film} user={user} onMatch={onMatch} />
      {item.tagline && <p className="mt-4 text-soft italic">{item.tagline}</p>}
      {item.plot && <p className="mt-3 max-w-3xl leading-relaxed whitespace-pre-line text-soft">{item.plot}</p>}
      <Made item={item} />
      {item.seasons && <Seasons item={item} />}
      <Cast item={item} />
      <Saga item={item} />
      {item.file && !!item.file.chapters.length && <Chapters item={item} />}
      {item.file && <FileFacts item={item} user={user} />}
      {(item.people.length > 0 || !!item.links?.tmdb) && <Credit />}
    </>
  )
}

function Actions({ item, film, user, onMatch }: { item: Item; film: boolean; user: User; onMatch: () => void }) {
  const admin = user.role === 'admin'
  const [open, setOpen] = useState<'more' | 'diary' | 'words' | 'share'>()
  const [at, setAt] = useState({ x: 0, y: 0 })
  const name = item.show ? `${item.show} · ${titleOf(item)}` : titleOf(item)
  const navigate = useNavigate()
  const mark = useMark()
  const what = film ? item : item.next
  const going = !!what?.position
  return (
    <div className="mt-4 flex flex-wrap gap-2 max-sm:flex-col max-sm:flex-nowrap">
      {what && (
        <Button variant="primary" onClick={() => navigate(watchLink(what.id))}>
          <Play className="h-4 w-4 fill-current" />
          {film ? (going ? tr('Go on from {time}', { time: clock(item.position!) }) : tr('Play')) : going ? tr('Go on with {episode}', { episode: episodeCode(what) }) : tr('Play {episode}', { episode: episodeCode(what) })}
        </Button>
      )}
      {item.kind !== 'Season' && <StarPicker c={item} />}
      <div className="acts flex gap-2 sm:contents">
        {film && going && (
          <Button onClick={() => navigate(watchLink(item.id, true))}>
            <RotateCcw className="h-4 w-4" /> {tr('From the start')}
          </Button>
        )}
        <SeenButton c={item} />
        <FavoriteButton c={item} />
        {item.kind !== 'Season' && !item.seen && <WantButton c={item} />}
        {item.follow !== undefined && item.kind === 'Series' && (
          <Button aria-pressed={item.follow} title={item.follow ? tr('You are told of its new episodes, if you turned that on') : tr('You aren’t told of its new episodes')} onClick={() => mark(() => moviesApi.follow(item.id, !item.follow))}>
            {item.follow ? <Bell className="h-4 w-4 text-accent" /> : <BellOff className="h-4 w-4" />} {item.follow ? tr('Following') : tr('Follow')}
          </Button>
        )}
        <KeepButton item={item} />
        {item.file && (
          <Button onClick={() => setOpen('words')}>
            <Captions className="h-4 w-4" /> {tr('Subtitles')}
          </Button>
        )}
        {item.trailer && (
          <a href={`https://www.youtube.com/watch?v=${item.trailer}`} target="_blank" rel="noreferrer" className="press inline-flex min-h-11 items-center gap-2 rounded-control bg-lift px-4 text-read hover:bg-edge">
            <Clapperboard className="h-4 w-4" /> {tr('Trailer')}
          </a>
        )}
        {item.locked && (
          <span title={tr('Locked: Make room never offers it')} className="inline-flex min-h-11 items-center gap-2 px-2 text-read text-soft">
            <Lock className="h-4 w-4 text-accent" /> {tr('Locked')}
          </span>
        )}
        <div>
          <IconButton
            label={tr('More')}
            aria-expanded={open === 'more'}
            className="bg-lift"
            onClick={(e) => {
              const r = e.currentTarget.getBoundingClientRect()
              setAt({ x: r.left, y: r.bottom + 4 })
              setOpen(open === 'more' ? undefined : 'more')
            }}
          >
            <Ellipsis className="h-5 w-5" />
            <span aria-hidden className="sm:hidden">
              {tr('More')}
            </span>
          </IconButton>
          {open === 'more' && (
            <Menu label={tr('More')} at={at} onClose={() => setOpen((o) => (o === 'more' ? undefined : o))} className="w-64">
              <MenuItem icon={<Link2 className="h-5 w-5" />} onClick={() => setOpen('share')}>
                {tr('Share')}
              </MenuItem>
              {item.kind === 'Movie' && (
                <MenuItem icon={<CalendarDays className="h-5 w-5" />} onClick={() => setOpen('diary')}>
                  {tr('When I watched it')}
                </MenuItem>
              )}
              {admin && item.kind !== 'Season' && (
                <MenuItem icon={item.locked ? <LockOpen className="h-5 w-5" /> : <Lock className="h-5 w-5" />} title={tr('Lock: Make room never offers it')} onClick={() => (setOpen(undefined), mark(() => moviesApi.lock(item.id, !item.locked)))}>
                  {item.locked ? tr('Unlock') : trc('verb', 'Lock')}
                </MenuItem>
              )}
              {admin && item.kind !== 'Episode' && item.kind !== 'Season' && (
                <MenuItem icon={<ScanSearch className="h-5 w-5" />} onClick={() => (setOpen(undefined), onMatch())}>
                  {tr('Not this one?')}
                </MenuItem>
              )}
            </Menu>
          )}
        </div>
      </div>
      {open === 'diary' && <DiaryDialog c={item} onClose={() => setOpen(undefined)} />}
      {open === 'words' && <WordsDialog item={item} admin={admin} onClose={() => setOpen(undefined)} />}
      {open === 'share' && (
        <ShareDialog
          disk=""
          path={item.id}
          module="movies"
          name={name}
          isDir={false}
          days={30}
          note={film ? undefined : tr('It shows what is there when it is opened: episodes that arrive later too.')}
          done={tr('Anyone with this link can watch and download')}
          onClose={() => setOpen(undefined)}
        />
      )}
    </div>
  )
}

function Chapters({ item }: { item: Item }) {
  return (
    <details className="mt-6 text-read">
      <summary className="cursor-pointer text-soft">{tr('Chapters')}</summary>
      <ul className="mt-2 grid gap-x-6 sm:grid-cols-2">
        {item.file!.chapters.map((c, i) => (
          <li key={i}>
            <Link to={`${watchLink(item.id)}?at=${Math.floor(c.at)}`} className="flex min-h-10 items-center gap-3 rounded-mark px-2 hover:bg-lift">
              <span className="w-14 shrink-0 text-faint tabular-nums">{clock(c.at)}</span>
              <span className="min-w-0 truncate">{c.name || tr('Chapter {n}', { n: i + 1 })}</span>
            </Link>
          </li>
        ))}
      </ul>
    </details>
  )
}

function FileFacts({ item, user }: { item: Item; user: User }) {
  const f = item.file!
  const parts = [item.disk!, ...item.path!.split('/')]
  const name = parts.pop()!
  const rows: [string, string][] = [
    ...(f.video ? [[tr('Picture'), [f.video.codec.toUpperCase(), f.video.height && `${f.video.height}p`, f.video.range !== 'SDR' && f.video.range].filter(Boolean).join(' · ')] as [string, string]] : []),
    ...(f.audio.length ? [[tr('Sound'), f.audio.map(soundName).join('\n')] as [string, string]] : []),
    [tr('Subtitles'), [...f.subtitles.map(wordsName), ...f.inApps.map((w) => tr('{subtitles} (only in the apps)', { subtitles: wordsName(w) }))].join('\n') || trc('subtitles', 'None')],
    [tr('File'), `${name} · ${formatBytes(item.size!)}`],
  ]
  return (
    <section className="mt-8 text-read" aria-label={tr('About the file')}>
      <h2 className="mb-3 text-base font-semibold">{tr('About the file')}</h2>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-faint">{k}</dt>
            <dd className="min-w-0 break-words whitespace-pre-line">{v}</dd>
          </div>
        ))}
      </dl>
      {!partOf(user) && (
        <p className="mt-3 flex flex-wrap gap-4">
          <Link to={`/files/${parts.map(encodeURIComponent).join('/')}`} className="inline-flex items-center gap-2 text-accent hover:underline">
            <FolderOpen className="h-4 w-4" /> {tr('Open its folder')}
          </Link>
          <a href={rawUrl(item.disk!, item.path!, true)} className="inline-flex items-center gap-2 text-accent hover:underline">
            <Download className="h-4 w-4" /> {tr('Download')}
          </a>
        </p>
      )}
    </section>
  )
}

function Seasons({ item }: { item: Item }) {
  const [params, setParams] = useSearchParams()
  const all = item.seasons!
  const first = item.kind === 'Season' ? item.season : (item.next?.season ?? all[0]?.season)
  const at = params.has('season') ? Number(params.get('season')) : first
  const season = all.find((s) => s.season === at) ?? all[0]
  const mark = useMark()
  if (!season) return null
  const seen = season.episodes.every((e) => e.seen)
  const rows = [...season.episodes.map((e) => ({ n: e.episode ?? 0, e })), ...(season.away ?? []).map((away) => ({ n: away.episode, away }))].sort((a, b) => a.n - b.n)
  return (
    <section className="mt-6">
      <div className="mb-3 flex flex-wrap items-center gap-3">
        {all.length > 6 ? (
          <select aria-label={tr('Season')} className="field" value={season.season} onChange={(e) => setParams({ season: e.target.value }, { replace: true })}>
            {all.map((s) => (
              <option key={s.season} value={s.season}>
                {seasonName(s.season)}
              </option>
            ))}
          </select>
        ) : all.length > 1 ? (
          <Choice small label={tr('Season')} value={season.season} onChange={(n) => setParams({ season: String(n) }, { replace: true })} options={all.map((s) => [s.season, seasonName(s.season)] as const)} />
        ) : (
          <h2 className="font-semibold">{seasonName(season.season)}</h2>
        )}
        {season.episodes.length > 0 && (
          <Button small variant="ghost" onClick={() => mark(() => moviesApi.seen(season.id, !seen))}>
            <Check className="h-4 w-4" /> {seen ? tr('Mark the season as not seen') : tr('Mark the season as seen')}
          </Button>
        )}
        {item.keeps && <KeepSeason season={season} />}
      </div>
      {!season.episodes.length && <p className="rounded-card bg-raised p-4 text-read text-soft">{noneHere(season)}</p>}
      <ul className="space-y-1">{rows.map((r) => ('e' in r ? <EpisodeRow key={r.e.id} e={r.e} next={item.next?.id === r.e.id} /> : <AwayRow key={`away${r.n}`} a={r.away} />))}</ul>
    </section>
  )
}

function EpisodeRow({ e, next }: { e: Episode; next: boolean }) {
  const mark = useMark()
  const [open, setOpen] = useState(false)
  useEffect(() => setOpen(false), [e.id])
  return (
    <li className={cx('flex items-start gap-3 rounded-card p-2', next ? 'bg-raised' : 'hover:bg-raised')}>
      <Link to={watchLink(e.id)} aria-label={tr('Play {name}', { name: `${episodeCode(e)} ${e.title}` })} className="group shrink-0">
        <Picture c={e} small className="aspect-video w-28 sm:w-44">
          <span className="keep-dark relative rounded-full bg-black/60 p-2 text-white group-hover:bg-main">
            <Play className="h-4 w-4 fill-current" />
          </span>
          <Bar at={partSeen(e)} />
        </Picture>
      </Link>
      <div className="min-w-0 flex-1">
        <Link to={itemLink(e.id)} className="font-medium break-words hover:underline">
          {e.last ? `${e.episode}–${e.last}` : e.episode}. {titleOf(e)}
        </Link>
        {!!e.seconds && <p className="text-side text-faint">{howLong(e.seconds)}</p>}
        {e.plot && (
          <button className={cx('mt-1 block text-left text-read text-soft', !open && 'line-clamp-2')} aria-expanded={open} onClick={() => setOpen(!open)}>
            {e.plot}
          </button>
        )}
      </div>
      <IconButton label={e.seen ? tr('Mark as not seen') : tr('Mark as seen')} aria-pressed={!!e.seen} onClick={() => mark(() => moviesApi.seen(e.id, !e.seen))}>
        <Check className={cx('h-5 w-5', e.seen ? 'text-accent' : 'opacity-40')} />
      </IconButton>
    </li>
  )
}


function noneHere(s: Season) {
  if (s.aired && s.aired > today()) return tr('This season begins on {date}.', { date: dayOf(s.aired) })
  return s.count ? tr('This season isn’t here. It has {n}.', { n: count(s.count, 'episode') }) : tr('This season isn’t here.')
}

// An episode that isn't here: missing, or still to be shown.
function AwayRow({ a }: { a: NonNullable<Season['away']>[number] }) {
  const comes = !a.aired || a.aired > today()
  return (
    <li className="flex items-center gap-3 rounded-card p-2 text-faint">
      <span className="flex aspect-video w-28 shrink-0 items-center justify-center rounded-mark border border-dashed border-edge text-label sm:w-44">{comes ? tr('Not out yet') : tr('Not here')}</span>
      <span className="min-w-0 flex-1">
        <span className="block break-words">
          {a.episode}. {a.title || tr('Episode {n}', { n: a.episode })}
        </span>
        <span className="block text-side">{!a.aired ? tr('No date yet') : comes ? tr('Comes out on {date}', { date: dayOf(a.aired) }) : tr('Came out on {date}', { date: dayOf(a.aired) })}</span>
      </span>
    </li>
  )
}

const country = (code: string) => new Intl.DisplayNames([locale], { type: 'region' }).of(code) ?? code

// Who made it, when and where.
function Made({ item }: { item: Item }) {
  const by = (job: Job) => item.people.filter((p) => p.job === job)
  const row = (label: string, what: ReactNode) => (
    <div key={label} className="contents">
      <dt className="text-faint">{label}</dt>
      <dd className="min-w-0 break-words">{what}</dd>
    </div>
  )
  const names = (job: Job) =>
    by(job).map((p, i) => (
      <span key={p.id}>
        {i > 0 && ', '}
        <Link to={`/movies/p/${p.id}`} className="text-accent hover:underline">
          {p.name}
        </Link>
      </span>
    ))
  const links = [
    item.links?.imdb && ['IMDb', `https://www.imdb.com/title/${item.links.imdb}/`],
    item.links?.tmdb && ['TMDB', `https://www.themoviedb.org/${item.links.tmdb}`],
  ].filter(Boolean) as [string, string][]
  const rows = [
    ...(['Creator', 'Director', 'Writer'] as const).filter((j) => by(j).length).map((j) => row(jobName(j), names(j))),
    item.original && row(tr('Original title'), item.original),
    !!item.genres?.length && row(tr('Genre'), item.genres.join(', ')),
    item.released && row(tr('First shown'), dayOf(item.released)),
    item.coming && row(tr('Next episode'), `${episodeCode({ ...item, ...item.coming, title: '' })} · ${dayOf(item.coming.aired)}`),
    item.ended && row(tr('State'), tr('Ended: no more episodes')),
    !!item.countries?.length && row(trc('film', 'From'), item.countries.map(country).join(', ')),
    !!item.studios?.length && row(tr('Studio'), item.studios.join(', ')),
    links.length > 0 &&
      row(
        tr('More at'),
        links.map(([name, to], i) => (
          <span key={name}>
            {i > 0 && ' · '}
            <a href={to} target="_blank" rel="noreferrer" className="text-accent hover:underline">
              {name}
            </a>
          </span>
        )),
      ),
  ].filter(Boolean)
  return rows.length ? <dl className="mt-5 grid max-w-3xl grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-read">{rows}</dl> : null
}

function Cast({ item }: { item: Item }) {
  const all = item.people.filter((p) => p.job === 'Actor')
  if (!all.length) return null
  return (
    <section className="mt-8" aria-label={tr('Cast')}>
      <h2 className="mb-3 text-base font-semibold">{tr('Cast')}</h2>
      <ul className="-mx-4 flex snap-x gap-4 overflow-x-auto px-4 pb-2">
        {all.map((p) => (
          <li key={p.id} className="w-24 shrink-0 snap-start scroll-ml-4 text-center">
            <Link to={`/movies/p/${p.id}`} className="group block">
              <Face p={p} className="mx-auto h-20 w-20" />
              <span className="mt-1.5 line-clamp-2 text-read break-words text-ink group-hover:underline">{p.name}</span>
              <span className="line-clamp-2 text-label break-words text-faint">{p.role}</span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  )
}

// The collection a film is part of, and what of it isn't here.
function Saga({ item }: { item: Item }) {
  const [open, setOpen] = useState(false)
  const set = item.set
  const more = useQuery({ queryKey: ['movies', 'set-more', set?.id], queryFn: () => moviesApi.setMore(set!.id), enabled: open && !!set, staleTime: Infinity, retry: false })
  if (!set) return null
  return (
    <div className="mt-8">
      {set.films.length > 1 ? <Row title={set.name} all={set.films} /> : <h2 className="mb-3 text-base font-semibold">{set.name}</h2>}
      <details className="text-read" onToggle={(e) => setOpen(e.currentTarget.open)}>
        <summary className="cursor-pointer text-soft">{tr('Films of it that aren’t here')}</summary>
        <div className="mt-3">{more.isError ? <LoadError query={more} /> : !more.data ? <Spinner className="m-3" /> : <AwayGrid all={more.data} />}</div>
      </details>
    </div>
  )
}
