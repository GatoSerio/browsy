import { Star } from 'lucide-react'
import { cx } from '../../components/ui'

const word = (n: number) => `${n} ${n === 1 ? 'star' : 'stars'}`

// A person's own stars for a book; pressing the same one again takes them off.
export function StarPicker({ value, onChange }: { value: number; onChange: (n: number) => void }) {
  return (
    <div role="group" aria-label="My stars" className="-ml-2 flex">
      {[1, 2, 3, 4, 5].map((n) => (
        <button
          key={n}
          aria-label={n === value ? `${word(n)}, take off` : word(n)}
          aria-pressed={n === value}
          title={n === value ? 'Take off' : word(n)}
          onClick={() => onChange(n === value ? 0 : n)}
          className="inline-flex h-10 w-9 items-center justify-center rounded-lg hover:bg-slate-800"
        >
          <Star className={cx('h-5 w-5', n <= value ? 'fill-amber-300 text-amber-300' : 'text-slate-500')} />
        </button>
      ))}
    </div>
  )
}

export function Stars({ value }: { value?: number }) {
  if (!value) return null
  return (
    <span role="img" aria-label={word(value)} className="mt-0.5 flex text-amber-300">
      {Array.from({ length: value }, (_, i) => (
        <Star key={i} className="h-3 w-3 fill-current" />
      ))}
    </span>
  )
}
