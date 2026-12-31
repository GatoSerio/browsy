import { Star, StarHalf } from 'lucide-react'
import { cx } from '../../components/ui'
import { locale, tr } from '../../lib/i18n'
import { count } from '../../lib/counts'
import { moviesApi, type Card } from './api'
import { useMark } from './parts'

// Half a star is 1, as Letterboxd and Trakt count them.
const word = (n: number) => (n % 2 ? tr('{n} stars', { n: (n / 2).toLocaleString(locale) }) : count(n / 2, 'star'))

function One({ at, value, className }: { at: number; value: number; className: string }) {
  const full = value >= at * 2
  const half = !full && value === at * 2 - 1
  return (
    <span className={cx('relative block', className)}>
      <Star className={cx('h-full w-full', full ? 'fill-warn text-warn' : 'text-faint')} />
      {half && <StarHalf className="absolute inset-0 h-full w-full fill-warn text-warn" />}
    </span>
  )
}

// A person's own stars. The same one again takes half of it off, and then all.
export function StarPicker({ c }: { c: Card }) {
  const mark = useMark()
  const value = c.stars ?? 0
  const after = (n: number) => (value === n * 2 ? n * 2 - 1 : value === n * 2 - 1 ? 0 : n * 2)
  return (
    <div role="group" aria-label={tr('My stars')} title={tr('Press the same star again for half of it, and again to take them off')} className="flex items-center justify-center rounded-control bg-lift px-1.5 max-sm:gap-2 max-sm:bg-transparent">
      {[1, 2, 3, 4, 5].map((n) => (
        <button key={n} aria-label={after(n) ? word(after(n)) : tr('Take off')} onClick={() => mark(() => moviesApi.stars(c.id, after(n)))} className="inline-flex h-11 w-8 items-center justify-center rounded-control hover:bg-edge">
          <One at={n} value={value} className="h-5 w-5" />
        </button>
      ))}
      <span className="sr-only" role="status">
        {value ? word(value) : tr('No stars')}
      </span>
    </div>
  )
}

export function Stars({ value }: { value?: number }) {
  if (!value) return null
  return (
    <span role="img" aria-label={word(value)} className="flex">
      {[1, 2, 3, 4, 5].filter((n) => value >= n * 2 - 1).map((n) => (
        <One key={n} at={n} value={value} className="h-3 w-3" />
      ))}
    </span>
  )
}
