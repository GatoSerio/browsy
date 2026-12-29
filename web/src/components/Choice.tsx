import { useRef, type KeyboardEvent, type ReactNode } from 'react'
import { useSlide } from '../lib/move'
import { cx } from './ui'

// One of a few, all in sight. Choice is a bar, Chips are loose and may take
// several lines, and Cards say what each does.

type Value = string | number | boolean
type Option<T> = readonly [value: T, label: ReactNode, icon?: ReactNode]
type Props<T> = { label: string; value: T | undefined; options: readonly Option<T>[]; onChange: (v: T) => void; disabled?: boolean; className?: string }

// The arrows go from one to the next and choose it; Tab goes past them all.
function onKey(e: KeyboardEvent<HTMLElement>) {
  const all = [...e.currentTarget.querySelectorAll<HTMLElement>('[role=radio], [role=tab]')]
  const i = all.indexOf(e.target as HTMLElement)
  const to = { ArrowRight: i + 1, ArrowDown: i + 1, ArrowLeft: i - 1, ArrowUp: i - 1, Home: 0, End: all.length - 1 }[e.key]
  if (i < 0 || to === undefined || e.ctrlKey || e.metaKey || e.altKey) return
  e.preventDefault()
  e.stopPropagation()
  const next = all[(to + all.length) % all.length]
  next.focus()
  next.click()
}

function each<T extends Value>({ value, options, onChange, disabled }: Pick<Props<T>, 'value' | 'options' | 'onChange' | 'disabled'>, tabs?: boolean) {
  const none = !options.some(([v]) => v === value)
  return (v: T, i: number) => ({
    type: 'button' as const,
    role: tabs ? 'tab' : 'radio',
    [tabs ? 'aria-selected' : 'aria-checked']: v === value,
    tabIndex: v === value || (none && i === 0) ? 0 : -1,
    disabled,
    onClick: () => void (v !== value && onChange(v)),
  })
}

// What is chosen lies on it; it slides there from the one before.
export function Mark({ className = 'rounded-[9px] bg-edge' }: { className?: string }) {
  const mark = useRef<HTMLSpanElement>(null)
  useSlide(mark)
  return <span ref={mark} aria-hidden className={cx('absolute inset-0 -z-10', className)} />
}

// With `tabs` it changes what is shown below it rather than a setting. With
// `icons` a phone shows only those. `fill` gives each the same width.
export default function Choice<T extends Value>({ label, className, small, fill, tabs, icons, ...rest }: Props<T> & { small?: boolean; fill?: boolean; tabs?: boolean; icons?: boolean }) {
  const props = each(rest, tabs)
  return (
    <div role={tabs ? 'tablist' : 'radiogroup'} aria-label={label} onKeyDown={onKey} className={cx('relative isolate flex max-w-full overflow-x-auto rounded-control bg-lift/60 [scrollbar-width:none]', small ? 'p-0.5 text-side' : 'p-1 text-read', !fill && 'w-fit', className)}>
      {rest.options.map(([v, text, icon], i) => (
        <button
          key={String(v)}
          {...props(v, i)}
          title={icons && typeof text === 'string' ? text : undefined}
          className={cx('relative flex shrink-0 items-center justify-center gap-2 rounded-[9px] whitespace-nowrap disabled:opacity-50', small ? 'min-h-8 px-2.5' : 'min-h-9 px-3', fill && 'flex-1', v === rest.value ? 'text-ink' : 'text-soft hover:text-ink')}
        >
          {v === rest.value && <Mark />}
          {icon}
          {icons ? <span className="max-sm:sr-only">{text}</span> : text}
        </button>
      ))}
    </div>
  )
}

export const chip = (on: boolean) => cx('inline-flex min-h-10 max-w-full shrink-0 items-center gap-2 rounded-control px-3 text-read whitespace-nowrap disabled:opacity-50', on ? 'bg-wash text-accent' : 'bg-lift text-soft hover:text-ink')

// A chip that is on or off by itself.
export function Chip({ on, className, ...rest }: React.ButtonHTMLAttributes<HTMLButtonElement> & { on: boolean }) {
  return <button type="button" aria-pressed={on} className={cx('press', chip(on), className)} {...rest} />
}

export function Chips<T extends Value>({ label, title, hints, className, ...rest }: Props<T> & { title?: ReactNode; hints?: Record<string, string> }) {
  const props = each(rest)
  return (
    <div className={className}>
      {title && <p className="mb-1.5 text-read text-soft">{title}</p>}
      <div role="radiogroup" aria-label={label} onKeyDown={onKey} className="flex flex-wrap gap-2">
        {rest.options.map(([v, text, icon], i) => (
          <button key={String(v)} {...props(v, i)} title={hints?.[String(v)]} className={cx('press', chip(v === rest.value))}>
            {icon}
            {text}
          </button>
        ))}
      </div>
    </div>
  )
}

export function Cards<T extends Value>({ label, className, options, ...rest }: Omit<Props<T>, 'options'> & { options: readonly (readonly [value: T, label: ReactNode, hint: ReactNode])[] }) {
  const props = each({ ...rest, options })
  return (
    <div role="radiogroup" aria-label={label} onKeyDown={onKey} className={cx('grid gap-2 sm:grid-cols-2', className)}>
      {options.map(([v, text, hint], i) => (
        <button key={String(v)} {...props(v, i)} className={cx('rounded-control p-3 text-left', v === rest.value ? 'bg-wash' : 'bg-lift/60 hover:bg-lift')}>
          <span className={cx('block font-medium', v === rest.value && 'text-accent')}>{text}</span>
          <span className="block text-side text-soft">{hint}</span>
        </button>
      ))}
    </div>
  )
}
