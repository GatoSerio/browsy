import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, FileInput, Globe, Square } from 'lucide-react'
import { Button, LoadError, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { booksApi, coverOnline, currentCover, type Lacking, type Suggestion, type Written } from './api'

const FIELD: Record<string, string> = { title: 'Title', authors: 'Authors', series: 'Series', year: 'Year', language: 'Language', publisher: 'Publisher', isbn: 'ISBN', description: 'Description', cover: 'Cover' }
const AT_ONCE = 10

// The library's details for many books (admins): what is missing found
// online, and what was corrected written to the disk.
export default function Details({ reading, mode, onMode, onBook }: { reading: boolean; mode: string; onMode: (m: string) => void; onBook: (id: number) => void }) {
  const tab = (m: string, label: string) => (
    <button aria-pressed={mode === m} onClick={() => onMode(m)} className={cx('min-h-10 rounded-md px-3 text-sm', mode === m ? 'bg-slate-700 text-slate-50' : 'text-slate-300 hover:text-slate-50')}>
      {label}
    </button>
  )
  return (
    <div>
      <div role="group" aria-label="What to do" className="mb-4 flex w-fit max-w-full flex-wrap rounded-lg border border-slate-700 p-0.5">
        {tab('', 'Find online')}
        {tab('beside', 'Save next to the books')}
        {tab('inside', 'Put inside the EPUBs')}
      </div>
      {mode === 'beside' || mode === 'inside' ? <Write key={mode} inside={mode === 'inside'} reading={reading} onBook={onBook} /> : <Many onBook={onBook} />}
    </div>
  )
}

function Write({ inside, reading, onBook }: { inside: boolean; reading: boolean; onBook: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const plan = useQuery({ queryKey: ['books', 'details', inside], queryFn: () => booksApi.writePlan(inside) })
  const [left, setLeft] = useState<Set<number>>(new Set()) // unticked
  const [trash, setTrash] = useState(false)
  const [progress, setProgress] = useState<{ done: number; of: number } | null>(null)
  const [failed, setFailed] = useState<Record<number, string>>({})
  if (plan.isLoading) return <Waiting className="py-12" label="Comparing with the files…" />
  if (!plan.data) return <LoadError query={plan} />
  const { files, total, others } = plan.data
  const ready = files.filter((f) => f.state === 'ready')
  const picked = ready.filter((f) => !left.has(f.id))

  const go = async () => {
    const list = picked
    const errors: Record<number, string> = {}
    let done = 0
    setProgress({ done: 0, of: list.length })
    try {
      for (let i = 0; i < list.length; i += AT_ONCE) {
        const r = await booksApi.writeDetails(inside, trash, list.slice(i, i + AT_ONCE))
        done += r.done
        r.failed.forEach((f) => (errors[f.id] = f.error))
        setProgress({ done: Math.min(i + AT_ONCE, list.length), of: list.length })
      }
    } catch (e) {
      toast(errorText(e), 'error')
    }
    // The files are read again in a moment; until then they'd be listed still.
    await new Promise((r) => setTimeout(r, 1500))
    await qc.invalidateQueries({ queryKey: ['books'] })
    setProgress(null)
    setFailed(errors)
    const bad = Object.keys(errors).length
    toast(`${done} ${done === 1 ? 'book' : 'books'} written${bad ? `, ${bad} not` : ''}`, bad ? 'error' : undefined)
  }
  return (
    <>
      <p className="mb-4 max-w-prose text-sm text-slate-400">
        {inside
          ? 'Puts the details, and the cover you chose, inside each EPUB, so that they go with it anywhere. The file as it was is kept for 30 days among its versions (in Files).'
          : 'Writes the details in a small .opf file with the book’s name, next to it. The book itself isn’t touched, and other programs, such as Calibre, can read it.'}{' '}
        Only books whose files say something else than the library are listed.
      </p>
      {inside && others > 0 && (
        <p className="mb-4 text-sm text-slate-400">
          {others} {others === 1 ? 'PDF or audiobook differs' : 'PDFs and audiobooks differ'} too: for those, save next to the book.
        </p>
      )}
      <div className="sticky top-0 z-10 -mx-4 mb-2 flex flex-wrap items-center gap-3 border-b border-slate-800 bg-slate-950 px-4 py-2 text-sm">
        {ready.length > 0 && (
          <label className="flex min-h-10 items-center gap-3">
            <input type="checkbox" className="h-4 w-4 accent-sky-500" disabled={!!progress} checked={picked.length > 0} onChange={() => setLeft(new Set(picked.length ? ready.map((f) => f.id) : []))} />
            {picked.length} of {ready.length} chosen
          </label>
        )}
        <span className="text-slate-400">{total === 0 ? 'The files say all that the library does.' : total > files.length && `The first ${files.length} of ${total} are shown`}</span>
        {total > 0 && (
          <div className="ml-auto flex flex-wrap items-center gap-3">
            {inside && (
              <label className="flex min-h-10 items-center gap-2 text-slate-300">
                <input type="checkbox" className="h-4 w-4 accent-sky-500" disabled={!!progress} checked={trash} onChange={(e) => setTrash(e.target.checked)} />
                Then move their .opf to the trash
              </label>
            )}
            <Button variant="primary" busy={!!progress} disabled={!picked.length || reading || plan.isFetching} onClick={go}>
              <FileInput className="h-4 w-4" /> {progress ? `${progress.done} of ${progress.of}` : `Write ${picked.length} ${picked.length === 1 ? 'book' : 'books'}`}
            </Button>
          </div>
        )}
      </div>
      <ul className="divide-y divide-slate-800">
        {files.map((f) => (
          <WriteRow
            key={f.id}
            f={f}
            on={f.state === 'ready' && !left.has(f.id)}
            busy={!!progress}
            error={failed[f.id]}
            onBook={() => onBook(f.book)}
            onFlip={() => setLeft((s) => (s.has(f.id) ? new Set([...s].filter((x) => x !== f.id)) : new Set(s).add(f.id)))}
          />
        ))}
      </ul>
    </>
  )
}

function WriteRow({ f, on, busy, error, onFlip, onBook }: { f: Written; on: boolean; busy: boolean; error?: string; onFlip: () => void; onBook: () => void }) {
  const why = error ?? (f.state === 'denied' ? 'You can’t change this file' : f.state === 'arriving' ? 'It changed just now: wait a minute' : '')
  return (
    <li className="flex gap-3 py-3 text-sm">
      <input type="checkbox" aria-label={`Write ${f.title}`} className="mt-1 h-4 w-4 shrink-0 accent-sky-500 disabled:opacity-30" checked={on} disabled={busy || f.state !== 'ready'} onChange={onFlip} />
      <div className="min-w-0 flex-1 lg:grid lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:gap-x-6">
        <div className="min-w-0">
          <BookName title={f.title} onBook={onBook} />
          <p className="text-xs break-words text-slate-500">
            {f.disk}/{f.to}
          </p>
          {why && <p className={cx('text-xs', error ? 'text-red-400' : 'text-amber-300')}>{why}</p>}
        </div>
        <dl className="grid grid-cols-[5.5rem_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-xs max-lg:mt-2">
          {f.changes.map((c) => (
            <Said key={c.field} field={c.field} from={c.from} to={c.field === 'cover' ? 'The one you chose' : c.to} />
          ))}
        </dl>
      </div>
    </li>
  )
}

const BookName = ({ title, onBook }: { title: string; onBook: () => void }) => (
  <button onClick={onBook} className="max-w-full text-left font-medium break-words hover:text-sky-300" title="See and change its details">
    {title}
  </button>
)

const oneLine = (s?: string) => s?.split('\n').filter(Boolean).join(', ')

function Said({ field, from, to }: { field: string; from?: string; to?: string }) {
  return (
    <div className="contents">
      <dt className="text-slate-500">{FIELD[field] ?? field}</dt>
      <dd className="line-clamp-3 break-words">
        {from && <span className="text-slate-500 line-through">{oneLine(from)}</span>} {to ? <span className="text-slate-200">{oneLine(to)}</span> : <span className="text-slate-400">nothing</span>}
      </dd>
    </div>
  )
}

type Answer = { changes?: Suggestion[]; note?: string; saved?: boolean }

// One book after the other: the catalogues are free and shared.
function Many({ onBook }: { onBook: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()
  const list = useQuery({ queryKey: ['books', 'lacking'], queryFn: booksApi.lacking, refetchOnWindowFocus: false })
  const names = useQuery({ queryKey: ['books', 'lookup-sources'], queryFn: booksApi.lookupSources }).data
  const [every, setEvery] = useState(false)
  const [asked, setAsked] = useState<Lacking[]>([]) // in the order they were
  const [answers, setAnswers] = useState<Record<number, Answer>>({})
  const [flipped, setFlipped] = useState<Set<string>>(new Set()) // "book field"
  const [running, setRunning] = useState(0) // how many were to be asked
  const [saving, setSaving] = useState(false)
  const stop = useRef(false)
  // Away from here nobody would see the answers.
  useEffect(
    () => () => {
      stop.current = true
    },
    [],
  )
  if (list.isLoading) return <Waiting className="py-12" label="Looking at the library…" />
  if (!list.data) return <LoadError query={list} />
  const todo = list.data.filter((b) => (every || b.missing.length > 0) && !answers[b.id])
  const on = (b: number, c: Suggestion) => c.missing !== flipped.has(`${b} ${c.field}`)
  const chosen = asked.filter((b) => !answers[b.id]?.saved && answers[b.id]?.changes?.some((c) => on(b.id, c)))

  const start = async () => {
    stop.current = false
    setRunning(todo.length)
    let silent = 0
    for (const b of todo) {
      if (stop.current) break
      let a: Answer
      try {
        const r = await booksApi.lookupMany(b.id)
        if (r.silent) {
          // Nobody answers: asking on would only make it worse.
          if (++silent >= 3) {
            toast(r.failed.some((f) => f.busy) ? 'The catalogues take no more questions for now. Go on later.' : 'None of the catalogues answers. Try again later.', 'error')
            break
          }
          continue
        }
        silent = 0
        a = { changes: r.changes, note: !r.found ? 'Not found with certainty: open it to search yourself' : !r.changes.length ? 'Nothing to add' : undefined }
      } catch (e) {
        a = { note: errorText(e) }
      }
      if (stop.current) break
      setAnswers((x) => ({ ...x, [b.id]: a }))
      setAsked((x) => [...x, b])
    }
    setRunning(0)
  }
  const save = async () => {
    const replaced = chosen.flatMap((b) => answers[b.id].changes!.filter((c) => !c.missing && c.from && on(b.id, c))).length
    if (replaced && !(await confirm({ title: 'Replace details?', message: `${replaced} ${replaced === 1 ? 'detail that a book has is' : 'details that books have are'} replaced by what you ticked.`, confirm: 'Save' }))) return
    setSaving(true)
    let saved = 0
    for (const b of chosen) {
      const cs = answers[b.id].changes!.filter((c) => on(b.id, c))
      let a: Answer
      try {
        await booksApi.takeMany(b.id, Object.fromEntries(cs.map((c) => [c.field, c.field === 'series' && c.seriesIndex ? c.to.slice(0, c.to.lastIndexOf(', ')) : c.to])), cs.find((c) => c.field === 'series')?.seriesIndex ?? 0)
        saved++
        a = { ...answers[b.id], changes: cs, saved: true }
      } catch (e) {
        a = { ...answers[b.id], note: errorText(e) }
      }
      setAnswers((x) => ({ ...x, [b.id]: a }))
    }
    await qc.invalidateQueries({ queryKey: ['books'] })
    setSaving(false)
    toast(`${saved} ${saved === 1 ? 'book' : 'books'} saved`)
  }
  const done = asked.length
  return (
    <>
      <p className="mb-4 max-w-prose text-sm text-slate-400">
        Asks {names?.length ? new Intl.ListFormat('en').format(names) : 'the catalogues'} about one book after the other, sending only its title, author or ISBN. What a book hasn’t got is ticked; what it says differently isn’t. What someone typed is never replaced. Nothing changes until you save.
      </p>
      <div className="sticky top-0 z-10 -mx-4 mb-2 flex flex-wrap items-center gap-3 border-b border-slate-800 bg-slate-950 px-4 py-2 text-sm">
        <label className="flex min-h-10 items-center gap-2">
          <input type="checkbox" className="h-4 w-4 accent-sky-500" disabled={!!running} checked={every} onChange={(e) => setEvery(e.target.checked)} />
          Also books with nothing missing
        </label>
        <span role="status" className="text-slate-400">
          {running ? `${done} looked up, ${todo.length} to go. Keep this page open.` : `${todo.length} to look up${done ? `, ${done} done` : ''}`}
        </span>
        <div className="ml-auto flex flex-wrap gap-2">
          {running ? (
            <Button onClick={() => (stop.current = true)}>
              <Square className="h-4 w-4" /> Stop
            </Button>
          ) : (
            <Button variant={chosen.length ? undefined : 'primary'} disabled={!todo.length || saving || names?.length === 0} onClick={start}>
              <Globe className="h-4 w-4" /> {done ? 'Go on' : 'Look them up'}
            </Button>
          )}
          {chosen.length > 0 && (
            <Button variant="primary" busy={saving} disabled={!!running} onClick={save}>
              <Check className="h-4 w-4" /> Save {chosen.length} {chosen.length === 1 ? 'book' : 'books'}
            </Button>
          )}
        </div>
      </div>
      <ul className="divide-y divide-slate-800">
        {asked.map((b) => {
          const a = answers[b.id]
          return (
            <li key={b.id} className={cx('py-3 text-sm lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] lg:gap-x-6', a.saved && 'opacity-60')}>
              <div className="min-w-0">
                <BookName title={b.title} onBook={() => onBook(b.id)} />
                <p className="text-xs text-slate-400">{b.authors.join(', ')}</p>
                {a.saved ? <p className="text-xs text-emerald-400">Saved</p> : a.note && <p className="text-xs text-slate-400">{a.note}</p>}
              </div>
              <ul className="space-y-1 max-lg:mt-2">
                {a.changes?.map((c) => (
                  <li key={c.field}>
                    <label className="flex gap-3 rounded-md py-1 hover:bg-slate-900">
                      <input
                        type="checkbox"
                        className="mt-0.5 h-4 w-4 shrink-0 accent-sky-500"
                        disabled={a.saved || saving}
                        checked={!!a.saved || on(b.id, c)}
                        onChange={() => setFlipped((s) => (s.has(`${b.id} ${c.field}`) ? new Set([...s].filter((x) => x !== `${b.id} ${c.field}`)) : new Set(s).add(`${b.id} ${c.field}`)))}
                      />
                      <span className="w-20 shrink-0 text-xs leading-5 text-slate-500">{FIELD[c.field] ?? c.field}</span>
                      <span className="min-w-0 flex-1 break-words">
                        {c.field === 'cover' ? (
                          <span className="flex items-end gap-3">
                            <img src={currentCover(b.id)} alt="The cover it has" loading="lazy" className="h-20 rounded opacity-60" onError={(e) => (e.currentTarget.style.display = 'none')} />
                            <img
                              src={coverOnline(c.to)}
                              alt="The cover found"
                              className="h-28 rounded"
                              // One that can't be had isn't on offer.
                              onError={() => setAnswers((x) => ({ ...x, [b.id]: { ...x[b.id], changes: x[b.id].changes?.filter((y) => y !== c) } }))}
                            />
                          </span>
                        ) : (
                          <span className="line-clamp-3">
                            {c.from && <span className="text-slate-500 line-through">{oneLine(c.from)}</span>} {oneLine(c.to)}
                          </span>
                        )}
                      </span>
                      <span className="shrink-0 text-xs leading-5 text-slate-500 max-sm:hidden">{c.source}</span>
                    </label>
                  </li>
                ))}
              </ul>
            </li>
          )
        })}
      </ul>
      {!!running && <Waiting className="my-4" label="Looking books up…" />}
    </>
  )
}
