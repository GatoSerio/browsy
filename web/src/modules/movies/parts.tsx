import { useState, useSyncExternalStore, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { Bookmark, Check, Clock, Heart, Play, UserRound } from 'lucide-react'
import { Button, cx, errorText, useToast } from '../../components/ui'
import { locale, tr, trn } from '../../lib/i18n'
import { backdropUrl, faceUrl, moviesApi, pictureUrl, type Card } from './api'
import { titleOf, under } from './names'
import { Stars } from './Stars'

// What the pages of the Movies part are made of.

export const itemLink = (id: string) => `/movies/i/${id}`
export const watchLink = (id: string, start?: boolean) => `/movies/watch/${id}${start ? '?start' : ''}`

export const partSeen = (c: Card) => (c.seconds && c.position ? Math.min(1, c.position / c.seconds) : 0)

// Smaller posters, for more of them in each row. Kept on this device.
const SMALL = 'browsy.movies.smallPosters'
const told = new Set<() => void>()
export const useSmall = () => useSyncExternalStore((f) => (told.add(f), () => void told.delete(f)), () => !!localStorage.getItem(SMALL))
export function setSmall(on: boolean) {
  if (on) localStorage.setItem(SMALL, '1')
  else localStorage.removeItem(SMALL)
  told.forEach((f) => f())
}

export function Bar({ at }: { at: number }) {
  if (at <= 0) return null
  return (
    <span className="absolute inset-x-0 bottom-0 h-1 bg-black/70" role="img" aria-label={tr('{percent}% seen', { percent: Math.round(at * 100) })}>
      <span className="block h-full bg-accent" style={{ width: `${Math.max(2, at * 100)}%` }} />
    </span>
  )
}

// wide: a scene of a film rather than its poster, where there is one.
export function Picture({ c, small, wide, className, children }: { c: Card; small?: boolean; wide?: boolean; className?: string; children?: ReactNode }) {
  const [none, setNone] = useState('')
  const src = wide && c.kind !== 'Episode' && c.backdrop ? `${backdropUrl(c)}&size=small` : pictureUrl(c) + (small ? '&size=small' : '')
  return (
    <span className={cx('relative flex items-center justify-center overflow-hidden rounded-mark bg-raised', className)}>
      {none === src ? (
        <span aria-hidden className="line-clamp-5 p-3 text-center text-read text-soft">
          {titleOf(c)}
        </span>
      ) : (
        <img src={src} alt="" loading="lazy" decoding="async" onError={() => setNone(src)} className="absolute inset-0 h-full w-full object-cover" />
      )}
      {children}
    </span>
  )
}

function Badge({ label, children }: { label: string; children: ReactNode }) {
  return (
    <span title={label} aria-label={label} role="img" className="keep-dark absolute top-1.5 right-1.5 min-w-6 rounded-mark bg-black/70 p-1 text-center text-side text-white">
      {children}
    </span>
  )
}

// A film or a series, as its poster.
export function Tile({ c, under }: { c: Card; under?: ReactNode }) {
  const small = useSmall()
  return (
    <Link to={itemLink(c.id)} className="block min-w-0">
      <Picture c={c} small={small} className="aspect-[2/3] w-full">
        {c.seen ? (
          <Badge label={tr('Seen')}>
            <Check className="mx-auto h-3.5 w-3.5" />
          </Badge>
        ) : (
          !!c.unseen && <Badge label={trn(c.unseen, '{n} episode not seen', '{n} episodes not seen')}>{c.unseen.toLocaleString(locale)}</Badge>
        )}
        <Bar at={partSeen(c)} />
      </Picture>
      <span className={cx('break-words text-ink', small ? 'mt-1 line-clamp-1 text-label' : 'mt-1.5 line-clamp-2 text-read')}>{c.title}</span>
      {!small && c.year && <span className="block text-label text-faint">{c.year}</span>}
      {!small && !!c.stars && (
        <span className="mt-0.5 block">
          <Stars value={c.stars} />
        </span>
      )}
      {under && <span className="block text-label break-words text-faint">{under}</span>}
    </Link>
  )
}

// One to go on with: a press plays it, its name leads to its page.
export function Wide({ c }: { c: Card }) {
  const name = c.show ?? c.title
  return (
    <div className="min-w-0">
      <Link to={watchLink(c.id)} aria-label={tr('Play {name}', { name })} className="group block">
        <Picture c={c} wide className="aspect-video w-full">
          <span className="keep-dark relative rounded-full bg-black/60 p-3 text-white group-hover:bg-main">
            <Play className="h-5 w-5 fill-current" />
          </span>
          <Bar at={partSeen(c)} />
        </Picture>
      </Link>
      <Link to={itemLink(c.showId ?? c.id)} className="mt-1.5 block truncate text-read text-ink hover:underline">
        {name}
      </Link>
      <span className="block truncate text-label text-faint">{under(c)}</span>
    </div>
  )
}

export function Row({ title, all, wide, more }: { title: string; all: Card[]; wide?: boolean; more?: ReactNode }) {
  const small = useSmall()
  if (!all.length) return null
  return (
    <section aria-label={title} className="mb-6 min-w-0">
      <div className="mb-3 flex items-baseline justify-between gap-3">
        <h2 className="text-base font-semibold text-ink">{title}</h2>
        {more}
      </div>
      <ul className={cx('-mx-4 flex snap-x overflow-x-auto px-4 pb-2', small ? 'gap-2 sm:gap-3' : 'gap-4')}>
        {all.map((c) => (
          <li key={c.id} className={cx('shrink-0 snap-start scroll-ml-4', wide ? (small ? 'w-40 sm:w-52' : 'w-56 sm:w-64') : small ? 'w-18 sm:w-24' : 'w-28 sm:w-36')}>
            {wide ? <Wide c={c} /> : <Tile c={c} />}
          </li>
        ))}
      </ul>
    </section>
  )
}

export function Grid({ all, under }: { all: Card[]; under?: (c: Card) => ReactNode }) {
  const small = useSmall()
  return (
    <ul className={cx('grid', small ? 'grid-cols-[repeat(auto-fill,minmax(4rem,1fr))] gap-2 sm:grid-cols-[repeat(auto-fill,minmax(6rem,1fr))] sm:gap-3' : 'grid-cols-[repeat(auto-fill,minmax(6rem,1fr))] gap-3 sm:gap-4 sm:grid-cols-[repeat(auto-fill,minmax(9rem,1fr))]')}>
      {all.map((c) => (
        <li key={c.id} className="min-w-0">
          <Tile c={c} under={under?.(c)} />
        </li>
      ))}
    </ul>
  )
}

export function Face({ p, className }: { p: { id: number; name: string; picture?: string }; className?: string }) {
  const [bad, setBad] = useState(false)
  return (
    <span className={cx('flex shrink-0 items-center justify-center overflow-hidden rounded-full bg-raised text-faint', className)}>
      {p.picture && !bad ? <img src={faceUrl(p)} alt="" loading="lazy" decoding="async" className="h-full w-full object-cover object-top" onError={() => setBad(true)} /> : <UserRound className="h-2/5 w-2/5" />}
    </span>
  )
}

// Marks something, and has the pages say so.
export function useMark() {
  const qc = useQueryClient()
  const toast = useToast()
  return async (f: () => Promise<unknown>) => {
    try {
      await f()
      await qc.invalidateQueries({ queryKey: ['movies'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
}

export function SeenButton({ c }: { c: Card }) {
  const mark = useMark()
  return (
    <Button aria-pressed={!!c.seen} onClick={() => mark(() => moviesApi.seen(c.id, !c.seen))}>
      <Check className={cx('h-4 w-4', c.seen && 'text-accent')} /> {c.seen ? tr('Seen') : tr('Mark as seen')}
    </Button>
  )
}

export function FavoriteButton({ c }: { c: Card }) {
  const mark = useMark()
  return (
    <Button aria-pressed={!!c.favorite} aria-label={tr('Favourite')} title={c.favorite ? tr('Take out of favourites') : tr('Add to favourites')} onClick={() => mark(() => moviesApi.favorite(c.id, !c.favorite))}>
      <Heart className={cx('h-4 w-4', c.favorite && 'fill-current text-rose-400')} /> <span className="sm:hidden">{tr('Favourite')}</span>
    </Button>
  )
}

export function WantButton({ c }: { c: Card }) {
  const mark = useMark()
  return (
    <Button aria-pressed={!!c.want} onClick={() => mark(() => moviesApi.want(c.id, !c.want))}>
      <Bookmark className={cx('h-4 w-4', c.want && 'fill-current text-accent')} /> {tr('To watch')}
    </Button>
  )
}

// For someone who may watch at certain hours only.
export function HoursNote({ open, until }: { open: boolean; until?: number }) {
  if (open && !until) return null
  const at = until ? new Date(until * 1000) : undefined
  const soon = at && at.getTime() - Date.now() < 20 * 3600_000
  const when = at?.toLocaleString(locale, soon ? { hour: '2-digit', minute: '2-digit' } : { weekday: 'long', hour: '2-digit', minute: '2-digit' })
  if (open && !soon) return null
  return (
    <p role="status" className={cx('mb-4 flex items-center gap-3 rounded-card p-3 text-read', open ? 'bg-raised text-soft' : 'bg-warn-wash text-ink')}>
      <Clock className={cx('h-5 w-5 shrink-0', !open && 'text-warn')} />
      {open ? tr('You can watch until {when}.', { when: when! }) : when ? tr('You can’t watch now. You can again: {when}.', { when }) : tr('You can’t watch at this hour.')}
    </p>
  )
}

// Asked for by who gives the posters and descriptions.
export function Credit() {
  return (
    <p className="mt-8 text-side text-faint">
      <a href="https://www.themoviedb.org" target="_blank" rel="noreferrer" className="text-accent hover:underline">
        TMDB
      </a>{' '}
      · This product uses TMDB and the TMDB APIs but is not endorsed, certified, or otherwise approved by TMDB.
    </p>
  )
}
