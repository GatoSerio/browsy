import { useState } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Target } from 'lucide-react'
import { Columns } from '../../components/charts'
import { Button, Field, IconButton, Input, LoadError, Modal, Waiting, cx, errorText, selectCls, useDialogs, useToast } from '../../components/ui'
import { hours } from '../../lib/format'
import { booksApi, type ReadYear } from './api'
import { Cover } from './Cover'
import { locale, tr, trc } from '../../lib/i18n'
import { count } from '../../lib/counts'

const month = (i: number, form: 'narrow' | 'long') => new Date(2000, i, 1).toLocaleDateString(locale, { month: form })
const long = (s: number) => (s < 60 ? tr('0 min') : hours(s))
const day = (d: string, year?: boolean) => new Date(`${d}T12:00`).toLocaleDateString(locale, { day: 'numeric', month: 'long', year: year ? 'numeric' : undefined })
const today = () => {
  const d = new Date()
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 10)
}
const sum = (l: number[]) => l.reduce((a, b) => a + b, 0)

// A person's own year of reading: the books, the time, and the goal.
export default function YearPage({ year, onYear, onBook }: { year?: number; onYear: (y: number) => void; onBook: (id: number) => void }) {
  const q = useQuery({ queryKey: ['books', 'year', year], queryFn: () => booksApi.year(year), placeholderData: keepPreviousData })
  const [editing, setEditing] = useState<ReadYear['books'][number] | 'new' | null>(null)
  const dialogs = useDialogs()
  const toast = useToast()
  const qc = useQueryClient()
  if (q.isLoading) return <Waiting className="py-12" label={tr('Adding it up…')} />
  if (q.isError || !q.data) return <LoadError query={q} />
  const y = q.data
  const n = y.books.length
  const thisYear = y.year === new Date().getFullYear()
  const setGoal = async () => {
    const v = await dialogs.prompt({ title: tr('Goal for {year}', { year: y.year }), label: tr('Books to read in the year; empty for no goal'), value: y.goal ? String(y.goal) : '', confirm: tr('Save') })
    if (v === null || v === undefined) return
    const books = v.trim() ? Number(v) : 0
    try {
      if (!Number.isInteger(books)) throw new Error(tr('Write a whole number.'))
      await booksApi.setGoal(y.year, books)
      await qc.invalidateQueries({ queryKey: ['books', 'year'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  // How many there would be by now, going steadily.
  const passed = thisYear ? (Date.now() - new Date(y.year, 0, 1).getTime()) / (new Date(y.year + 1, 0, 1).getTime() - new Date(y.year, 0, 1).getTime()) : 1
  const due = Math.floor(y.goal * passed)
  const time = y.read.map((r, i) => r + y.heard[i])
  const read = sum(y.read)
  const heard = sum(y.heard)
  const tiles = [
    [tr('Books finished'), n.toLocaleString(locale), null],
    [tr('Time'), long(read + heard), read > 0 && heard > 0 ? tr('{read} read, {heard} heard', { read: long(read), heard: long(heard) }) : null],
    [tr('Days'), y.days.toLocaleString(locale), y.most > 1 ? tr('{most} in a row at most', { most: y.most }) : null],
    ...(thisYear ? [[tr('Now'), y.streak ? tr('{streak} in a row', { streak: count(y.streak, 'day') }) : tr('Not yet'), y.today ? tr('{today} today', { today: long(y.today) }) : tr('nothing today')] as const] : []),
  ] as const
  return (
    <div className={cx(q.isPlaceholderData && 'opacity-60')}>
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <h2 className="text-2xl font-semibold">{tr('My {year}', { year: y.year })}</h2>
        {(y.years.length > 1 || !y.years.includes(y.year)) && (
          <select aria-label={tr('Year')} className={selectCls} value={y.year} onChange={(e) => onYear(Number(e.target.value))}>
            {(y.years.includes(y.year) ? y.years : [y.year, ...y.years]).map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        )}
      </div>
      <section aria-label={tr('Goal')} className="mb-6 flex max-w-2xl items-center gap-4 rounded-control bg-raised p-4">
        <Target className={cx('h-6 w-6 shrink-0', y.goal && n >= y.goal ? 'text-good' : 'text-accent')} />
        <div className="min-w-0 flex-1 text-read">
          {y.goal ? (
            <>
              <p className="font-medium">
                {tr('{n} of {goal}', { n, goal: count(y.goal, 'book') })}
              </p>
              <div className="my-2 h-2 overflow-hidden rounded-full bg-lift">
                <div className={cx('h-full rounded-full', n >= y.goal ? 'bg-good' : 'bg-accent')} style={{ width: `${Math.min(100, (n / y.goal) * 100)}%` }} />
              </div>
              <p className="text-side text-faint">{n >= y.goal ? tr('Done!') : !thisYear ? tr('Not this time.') : n > due ? tr('{n} ahead', { n: count(n - due, 'book') }) : n === due ? tr('Right on time') : tr('{due} behind', { due: count(due - n, 'book') })}</p>
            </>
          ) : (
            <p className="text-soft">{tr('How many books do you want to read in {year}?', { year: y.year })}</p>
          )}
        </div>
        <Button onClick={setGoal}>{y.goal ? tr('Change') : tr('Set a goal')}</Button>
      </section>
      <dl className="mb-8 grid max-w-5xl grid-cols-2 gap-3 lg:grid-cols-4">
        {tiles.map(([label, value, more]) => (
          <div key={label} className="rounded-control bg-raised p-4">
            <dt className="text-side text-faint">{label}</dt>
            <dd className="mt-1 text-xl font-semibold">{value}</dd>
            {more && <dd className="mt-0.5 text-side text-faint">{more}</dd>}
          </div>
        ))}
      </dl>
      {(n > 0 || read + heard > 0) && (
        <div className="mb-8 max-w-5xl gap-10 lg:grid lg:grid-cols-2">
          <section className="mb-6" aria-label={tr('Books by month')}>
            <h3 className="mb-3 text-base font-semibold text-ink">{tr('Books by month')}</h3>
            <Columns label={tr('Books finished by month')} rows={y.done.map((v, i) => ({ label: month(i, 'narrow'), long: month(i, 'long'), value: v }))} format={(v) => count(v, 'book')} />
          </section>
          <section className="mb-6" aria-label={tr('Time by month')}>
            <h3 className="mb-3 text-base font-semibold text-ink">{tr('Time by month')}</h3>
            <Columns label={tr('Time reading and listening by month')} rows={time.map((v, i) => ({ label: month(i, 'narrow'), long: month(i, 'long'), value: v }))} format={long} />
          </section>
        </div>
      )}
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-base font-semibold text-ink">{trc('books', 'Finished')}</h3>
        <Button onClick={() => setEditing('new')}>
          <Plus className="h-4 w-4" /> {tr('Add one read elsewhere')}
        </Button>
      </div>
      {!n && <p className="py-8 text-center text-read text-faint">{tr('No book finished in {year}. One you finish here, or mark as finished, comes to this list.', { year: y.year })}</p>}
      <ul className="grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-x-4 gap-y-6 sm:grid-cols-[repeat(auto-fill,minmax(9rem,1fr))]">
        {y.books.map((b) => {
          const words = (
            <>
              {b.book ? (
                <Cover book={b.book} />
              ) : (
                <span className="flex aspect-[2/3] w-full items-center justify-center rounded-mark bg-raised p-3">
                  <span aria-hidden className="line-clamp-6 text-center font-serif text-read text-soft">
                    {b.title}
                  </span>
                </span>
              )}
              <span className="mt-2 line-clamp-2 text-read font-medium group-hover:text-accent">{b.title}</span>
              <span className="line-clamp-1 text-side text-faint">{b.authors}</span>
            </>
          )
          return (
            <li key={b.id}>
              {b.book ? (
                <button className="group block w-full rounded-control text-left outline-offset-4" onClick={() => onBook(b.book!.id)}>
                  {words}
                </button>
              ) : (
                <div>{words}</div>
              )}
              <div className="flex items-center justify-between text-side text-faint">
                {day(b.day)}
                <IconButton label={tr('Change when you finished {title}', { title: b.title })} onClick={() => setEditing(b)}>
                  <Pencil className="h-3.5 w-3.5" />
                </IconButton>
              </div>
            </li>
          )
        })}
      </ul>
      {y.since && <p className="mt-8 text-side text-faint">{tr('Time is counted since {date}, for what you read and hear in Browsy. Only you see this page.', { date: day(y.since, true) })}</p>}
      {editing && (
        <Finished
          b={editing === 'new' ? undefined : editing}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null)
            qc.invalidateQueries({ queryKey: ['books', 'year'] })
          }}
        />
      )}
    </div>
  )
}

function Finished({ b, onClose, onDone }: { b?: ReadYear['books'][number]; onClose: () => void; onDone: () => void }) {
  const [title, setTitle] = useState('')
  const [authors, setAuthors] = useState('')
  const [when, setWhen] = useState(b?.day ?? today())
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true)
    setError('')
    try {
      await f()
      onDone()
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  return (
    <Modal title={b ? b.title : tr('A book read elsewhere')} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          run(() => (b ? booksApi.setFinished(b.id, when) : booksApi.addFinished({ title, authors, day: when })))
        }}
      >
        {!b && (
          <>
            <Field label={tr('Title')}>
              <Input value={title} required maxLength={500} onChange={(e) => setTitle(e.target.value)} />
            </Field>
            <Field label={tr('Author')}>
              <Input value={authors} maxLength={500} onChange={(e) => setAuthors(e.target.value)} />
            </Field>
          </>
        )}
        <Field label={tr('Finished on')}>
          <Input type="date" required max={today()} value={when} onChange={(e) => setWhen(e.target.value)} />
        </Field>
        {error && (
          <p role="alert" className="text-read text-bad">
            {error}
          </p>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          {b && (
            <Button type="button" variant="ghost" className="mr-auto" title={tr('The book itself stays as it is')} onClick={() => run(() => booksApi.dropFinished(b.id))}>
              {tr('Take off the list')}
            </Button>
          )}
          <Button type="button" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            {b ? tr('Save') : tr('Add')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
