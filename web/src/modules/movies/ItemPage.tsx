import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, Check, Download, FolderOpen, Play, RotateCcw, ScanSearch, Star } from 'lucide-react'
import { rawUrl, type User } from '../../api'
import { Button, IconButton, LoadError, Spinner, cx } from '../../components/ui'
import Choice from '../../components/Choice'
import Person from '../../components/Person'
import { formatBytes } from '../../lib/format'
import { clock } from '../../lib/subtitles'
import { useTitle } from '../../lib/useTitle'
import { locale, tr } from '../../lib/i18n'
import { backdropUrl, moviesApi, type Episode, type Item } from './api'
import { episodeCode, howLong, seasonName, soundName, titleOf, wordsName } from './names'
import { Bar, FavoriteButton, Picture, SeenButton, itemLink, partSeen, useMark, watchLink } from './parts'
import MatchDialog from './MatchDialog'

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
      <Actions item={item} film={film} admin={user.role === 'admin'} onMatch={onMatch} />
      {item.tagline && <p className="mt-4 text-soft italic">{item.tagline}</p>}
      {item.plot && <p className="mt-3 max-w-3xl leading-relaxed whitespace-pre-line text-soft">{item.plot}</p>}
      {item.file && !!item.file.chapters.length && <Chapters item={item} />}
      {item.file && <FileFacts item={item} user={user} />}
      {item.seasons && <Seasons item={item} />}
    </>
  )
}

function Actions({ item, film, admin, onMatch }: { item: Item; film: boolean; admin: boolean; onMatch: () => void }) {
  const navigate = useNavigate()
  const what = film ? item : item.next
  const going = !!what?.position
  return (
    <div className="mt-4 flex flex-wrap gap-2">
      {what && (
        <Button variant="primary" onClick={() => navigate(watchLink(what.id))}>
          <Play className="h-4 w-4 fill-current" />
          {film ? (going ? tr('Go on from {time}', { time: clock(item.position!) }) : tr('Play')) : going ? tr('Go on with {episode}', { episode: episodeCode(what) }) : tr('Play {episode}', { episode: episodeCode(what) })}
        </Button>
      )}
      {film && going && (
        <Button onClick={() => navigate(watchLink(item.id, true))}>
          <RotateCcw className="h-4 w-4" /> {tr('From the start')}
        </Button>
      )}
      <SeenButton c={item} />
      <FavoriteButton c={item} />
      {admin && item.kind !== 'Episode' && item.kind !== 'Season' && (
        <Button onClick={onMatch}>
          <ScanSearch className="h-4 w-4" /> {tr('Not this one?')}
        </Button>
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
    ...(f.subtitles.length ? [[tr('Subtitles'), f.subtitles.map(wordsName).join('\n')] as [string, string]] : []),
    [tr('File'), `${name} · ${formatBytes(item.size!)}`],
  ]
  return (
    <details className="mt-4 text-read">
      <summary className="cursor-pointer text-soft">{tr('About the file')}</summary>
      <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-faint">{k}</dt>
            <dd className="min-w-0 break-words whitespace-pre-line">{v}</dd>
          </div>
        ))}
      </dl>
      {!user.only && (
        <p className="mt-3 flex flex-wrap gap-4">
          <Link to={`/files/${parts.map(encodeURIComponent).join('/')}`} className="inline-flex items-center gap-2 text-accent hover:underline">
            <FolderOpen className="h-4 w-4" /> {tr('Open its folder')}
          </Link>
          <a href={rawUrl(item.disk!, item.path!, true)} className="inline-flex items-center gap-2 text-accent hover:underline">
            <Download className="h-4 w-4" /> {tr('Download')}
          </a>
        </p>
      )}
    </details>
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
        <Button small variant="ghost" onClick={() => mark(() => moviesApi.seen(season.id, !seen))}>
          <Check className="h-4 w-4" /> {seen ? tr('Mark the season as not seen') : tr('Mark the season as seen')}
        </Button>
      </div>
      <ul className="space-y-1">
        {season.episodes.map((e) => (
          <EpisodeRow key={e.id} e={e} next={item.next?.id === e.id} />
        ))}
      </ul>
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
