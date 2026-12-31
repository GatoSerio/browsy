import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { Info, Play, Star } from 'lucide-react'
import { cx } from '../../components/ui'
import { glide } from '../../lib/motion'
import { locale, tr } from '../../lib/i18n'
import { backdropUrl, pictureUrl, type Card, type Home } from './api'
import { episodeCode, howLong, titleOf } from './names'
import { itemLink, partSeen, watchLink } from './parts'

const SHOWN = 5

// What stands at the top of For you: what one was watching first, then what
// one means to see and what is new.
export function spotlit({ goOn, next, want, films, shows }: Home): Card[] {
  const seen = new Set<string>()
  return [...goOn.slice(0, 2), ...next.slice(0, 1), ...want.slice(0, 1), ...films.slice(0, 3), ...shows.slice(0, 2)]
    .filter((c) => c.backdrop || c.kind === 'Episode')
    .filter((c) => !seen.has(c.showId ?? c.id) && seen.add(c.showId ?? c.id))
    .slice(0, SHOWN)
}

// One at a time, over the whole width; a finger moves to the next.
export default function Spotlight({ all }: { all: Card[] }) {
  const list = useRef<HTMLUListElement>(null)
  const [at, setAt] = useState(0)
  useEffect(() => {
    const io = new IntersectionObserver((es) => es.forEach((e) => e.isIntersecting && setAt([...list.current!.children].indexOf(e.target))), { root: list.current, threshold: 0.6 })
    for (const x of list.current!.children) io.observe(x)
    return () => io.disconnect()
  }, [all.length])
  const go = (i: number) => list.current!.scrollTo({ left: i * list.current!.clientWidth, behavior: glide() })
  return (
    <section aria-label={tr('Highlights')} className="keep-dark relative -mx-4 -mt-[calc(4.5rem+env(safe-area-inset-top))] mb-4 text-ink sm:mt-0 sm:mb-6 xl:-mx-6 sm:rounded-card sm:mx-0 xl:mx-0">
      <ul ref={list} className="flex snap-x snap-mandatory overflow-x-auto [scrollbar-width:none] sm:rounded-card">
        {all.map((c, i) => (
          <li key={c.id} inert={i !== at} className="relative w-full shrink-0 snap-center snap-always">
            <Slide c={c} first={i === 0} />
          </li>
        ))}
      </ul>
      {all.length > 1 && (
        <div className="absolute inset-x-0 bottom-0 flex justify-center sm:inset-x-auto sm:right-4 sm:bottom-2">
          {all.map((c, i) => (
            <button key={c.id} aria-label={titleOf(c)} aria-current={i === at || undefined} onClick={() => go(i)} className="px-1 py-2">
              <span className={cx('block h-1.5 rounded-full transition-all', i === at ? 'w-5 bg-ink' : 'w-1.5 bg-ink/40')} />
            </button>
          ))}
        </div>
      )}
    </section>
  )
}

function Slide({ c, first }: { c: Card; first: boolean }) {
  const [none, setNone] = useState(false)
  const film = c.kind === 'Movie' || c.kind === 'Episode'
  const part = partSeen(c)
  const left = c.seconds && c.position ? c.seconds - c.position : 0
  const facts = [c.kind === 'Episode' ? `${episodeCode(c)} · ${titleOf(c)}` : c.year, left ? tr('{time} left', { time: howLong(left) }) : film && c.seconds ? howLong(c.seconds) : '', c.genres?.slice(0, 2).join(', ')].filter(Boolean)
  return (
    <div className="relative flex h-[min(62dvh,30rem)] flex-col justify-end sm:h-[min(48dvh,26rem)]">
      {!none && <img src={c.backdrop ? backdropUrl(c) : pictureUrl(c)} alt="" loading={first ? 'eager' : 'lazy'} decoding="async" onError={() => setNone(true)} className="absolute inset-0 h-full w-full object-cover object-[50%_25%]" />}
      <span aria-hidden className="spotlight-shade absolute inset-0" />
      <div className="relative flex flex-col items-center gap-3 px-6 pb-9 text-center sm:max-w-2xl sm:items-start sm:pb-7 sm:text-left">
        <h2 className="line-clamp-2 text-2xl font-bold text-balance [text-shadow:0_1px_12px_rgb(0_0_0/0.7)] sm:text-4xl">
          <Link to={itemLink(c.showId ?? c.id)}>{c.show ?? titleOf(c)}</Link>
        </h2>
        <p className="flex flex-wrap items-center justify-center gap-x-3 text-read text-soft [text-shadow:0_1px_8px_rgb(0_0_0/0.8)] sm:justify-start">
          {facts.map((x, i) => (
            <span key={i} className="line-clamp-1">
              {x}
            </span>
          ))}
          {!!c.rating && (
            <span className="inline-flex items-center gap-1">
              <Star aria-label={tr('Rating')} className="h-3.5 w-3.5 fill-current text-warn" /> {c.rating.toLocaleString(locale, { maximumFractionDigits: 1 })}
            </span>
          )}
        </p>
        {part > 0 && (
          <span className="h-1 w-48 overflow-hidden rounded-full bg-white/25" role="img" aria-label={tr('{percent}% seen', { percent: Math.round(part * 100) })}>
            <span className="block h-full bg-accent" style={{ width: `${part * 100}%` }} />
          </span>
        )}
        <div className="flex gap-2">
          {film && (
            <Link to={watchLink(c.id)} className="press inline-flex min-h-11 items-center gap-2 rounded-full bg-ink px-6 font-semibold text-ground hover:bg-soft">
              <Play className="h-5 w-5 fill-current" /> {part > 0 ? tr('Go on') : tr('Play')}
            </Link>
          )}
          <Link to={itemLink(c.id)} className="press inline-flex min-h-11 items-center gap-2 rounded-full bg-white/20 px-5 font-medium backdrop-blur hover:bg-white/30">
            <Info className="h-5 w-5" /> {tr('Details')}
          </Link>
        </div>
      </div>
    </div>
  )
}
