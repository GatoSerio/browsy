import { useState } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Target } from 'lucide-react'
import { Columns } from '../../components/charts'
import { Button, Field, IconButton, Input, LoadError, Modal, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { hours } from '../../lib/format'
import { booksApi, type ReadYear } from './api'
import { Cover } from './Cover'

const count = (n: number, one: string) => `${n.toLocaleString()} ${n === 1 ? one : `${one}s`}`
const month = (i: number, form: 'narrow' | 'long') => new Date(2000, i, 1).toLocaleDateString(undefined, { month: form })
const long = (s: number) => (s < 60 ? '0 min' : hours(s))
const day = (d: string, year?: boolean) => new Date(`${d}T12:00`).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: year ? 'numeric' : undefined })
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
  if (q.isLoading) return <Waiting className="py-12" label="Adding it up…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const y = q.data
  const n = y.books.length
  const thisYear = y.year === new Date().getFullYear()
  const setGoal = async () => {
    const v = await dialogs.prompt({ title: `Goal for ${y.year}`, label: 'Books to read in the year; empty for no goal', value: y.goal ? String(y.goal) : '', confirm: 'Save' })
    if (v === null || v === undefined) return
    const books = v.trim() ? Number(v) : 0
    try {
      if (!Number.isInteger(books)) throw new Error('Write a whole number.')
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
    ['Books finished', n.toLocaleString(), null],
    ['Time', long(read + heard), read > 0 && heard > 0 ? `${long(read)} read, ${long(heard)} heard` : null],
    ['Days', y.days.toLocaleString(), y.most > 1 ? `${y.most} in a row at most` : null],
    ...(thisYear ? [['Now', y.streak ? `${count(y.streak, 'day')} in a row` : 'Not yet', y.today ? `${long(y.today)} today` : 'nothing today'] as const] : []),
  ] as const
  return (
    <div className={cx(q.isPlaceholderData && 'opacity-60')}>
      <div className="mb-6 flex flex-wrap items-center gap-3">
        <h2 className="text-2xl font-semibold">My {y.year}</h2>
        {(y.years.length > 1 || !y.years.includes(y.year)) && (
          <select aria-label="Year" className="h-11 rounded-lg border border-slate-700 bg-slate-950 px-2 text-sm" value={y.year} onChange={(e) => onYear(Number(e.target.value))}>
            {(y.years.includes(y.year) ? y.years : [y.year, ...y.years]).map((x) => (
              <option key={x}>{x}</option>
            ))}
          </select>
        )}
      </div>
      <section aria-label="Goal" className="mb-6 flex max-w-2xl items-center gap-4 rounded-lg border border-slate-800 bg-slate-900 p-4">
        <Target className={cx('h-6 w-6 shrink-0', y.goal && n >= y.goal ? 'text-emerald-400' : 'text-sky-400')} />
        <div className="min-w-0 flex-1 text-sm">
          {y.goal ? (
            <>
              <p className="font-medium">
                {n} of {count(y.goal, 'book')}
              </p>
              <div className="my-2 h-2 overflow-hidden rounded-full bg-slate-800">
                <div className={cx('h-full rounded-full', n >= y.goal ? 'bg-emerald-500' : 'bg-sky-500')} style={{ width: `${Math.min(100, (n / y.goal) * 100)}%` }} />
              </div>
              <p className="text-xs text-slate-400">{n >= y.goal ? 'Done!' : !thisYear ? 'Not this time.' : n > due ? `${count(n - due, 'book')} ahead` : n === due ? 'Right on time' : `${count(due - n, 'book')} behind`}</p>
            </>
          ) : (
            <p className="text-slate-300">How many books do you want to read in {y.year}?</p>
          )}
        </div>
        <Button onClick={setGoal}>{y.goal ? 'Change' : 'Set a goal'}</Button>
      </section>
      <dl className="mb-8 grid max-w-5xl grid-cols-2 gap-3 lg:grid-cols-4">
        {tiles.map(([label, value, more]) => (
          <div key={label} className="rounded-lg border border-slate-800 bg-slate-900 p-4">
            <dt className="text-xs text-slate-400">{label}</dt>
            <dd className="mt-1 text-xl font-semibold">{value}</dd>
            {more && <dd className="mt-0.5 text-xs text-slate-400">{more}</dd>}
          </div>
        ))}
      </dl>
      {(n > 0 || read + heard > 0) && (
        <div className="mb-8 max-w-5xl gap-10 lg:grid lg:grid-cols-2">
          <section className="mb-6" aria-label="Books by month">
            <h3 className="mb-3 text-sm font-medium tracking-wide text-slate-400 uppercase">Books by month</h3>
            <Columns label="Books finished by month" rows={y.done.map((v, i) => ({ label: month(i, 'narrow'), long: month(i, 'long'), value: v }))} format={(v) => count(v, 'book')} />
          </section>
          <section className="mb-6" aria-label="Time by month">
            <h3 className="mb-3 text-sm font-medium tracking-wide text-slate-400 uppercase">Time by month</h3>
            <Columns label="Time reading and listening by month" rows={time.map((v, i) => ({ label: month(i, 'narrow'), long: month(i, 'long'), value: v }))} format={long} />
          </section>
        </div>
      )}
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-medium tracking-wide text-slate-400 uppercase">Finished</h3>
        <Button onClick={() => setEditing('new')}>
          <Plus className="h-4 w-4" /> Add one read elsewhere
        </Button>
      </div>
      {!n && <p className="py-8 text-center text-sm text-slate-400">No book finished in {y.year}. One you finish here, or mark as finished, comes to this list.</p>}
      <ul className="grid grid-cols-[repeat(auto-fill,minmax(8rem,1fr))] gap-x-4 gap-y-6 sm:grid-cols-[repeat(auto-fill,minmax(9rem,1fr))]">
        {y.books.map((b) => {
          const words = (
            <>
              {b.book ? (
                <Cover book={b.book} />
              ) : (
                <span className="flex aspect-[2/3] w-full items-center justify-center rounded-md bg-slate-900 p-3">
                  <span aria-hidden className="line-clamp-6 text-center font-serif text-sm text-slate-300">
                    {b.title}
                  </span>
                </span>
              )}
              <span className="mt-2 line-clamp-2 text-sm font-medium group-hover:text-sky-300">{b.title}</span>
              <span className="line-clamp-1 text-xs text-slate-400">{b.authors}</span>
            </>
          )
          return (
            <li key={b.id}>
              {b.book ? (
                <button className="group block w-full rounded-lg text-left outline-offset-4" onClick={() => onBook(b.book!.id)}>
                  {words}
                </button>
              ) : (
                <div>{words}</div>
              )}
              <div className="flex items-center justify-between text-xs text-slate-400">
                {day(b.day)}
                <IconButton label={`Change when you finished ${b.title}`} onClick={() => setEditing(b)}>
                  <Pencil className="h-3.5 w-3.5" />
                </IconButton>
              </div>
            </li>
          )
        })}
      </ul>
      {y.since && <p className="mt-8 text-xs text-slate-400">Time is counted since {day(y.since, true)}, for what you read and hear in Browsy. Only you see this page.</p>}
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
    <Modal title={b ? b.title : 'A book read elsewhere'} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          run(() => (b ? booksApi.setFinished(b.id, when) : booksApi.addFinished({ title, authors, day: when })))
        }}
      >
        {!b && (
          <>
            <Field label="Title">
              <Input value={title} required maxLength={500} onChange={(e) => setTitle(e.target.value)} />
            </Field>
            <Field label="Author">
              <Input value={authors} maxLength={500} onChange={(e) => setAuthors(e.target.value)} />
            </Field>
          </>
        )}
        <Field label="Finished on">
          <Input type="date" required max={today()} value={when} onChange={(e) => setWhen(e.target.value)} />
        </Field>
        {error && (
          <p role="alert" className="text-sm text-red-400">
            {error}
          </p>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          {b && (
            <Button type="button" variant="ghost" className="mr-auto" title="The book itself stays as it is" onClick={() => run(() => booksApi.dropFinished(b.id))}>
              Take off the list
            </Button>
          )}
          <Button type="button" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            {b ? 'Save' : 'Add'}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
