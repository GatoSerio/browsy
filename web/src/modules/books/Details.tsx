import { useEffect, useState } from 'react'
import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, FileInput, Globe } from 'lucide-react'
import { ActionBar, Button, LoadError, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { booksApi, coverOnline, currentCover, type Answer, type Suggestion, type Written } from './api'
import Choice from '../../components/Choice'
import { End } from '../../components/Listing'
import { Going, usePick, useWork } from '../../components/work'
import { listed, locale, tr, trServer, trn } from '../../lib/i18n'

const FIELD: Record<string, string> = { title: tr('Title'), authors: tr('Authors'), series: tr('Series'), year: tr('Year'), language: tr('Language'), publisher: tr('Publisher'), isbn: 'ISBN', description: tr('Description'), cover: tr('Cover') }
const DAYS = 30 // what had nothing new is left out for as long (refresh.go)

// The library's details for many books (admins): what is missing found
// online, and what was corrected written to the disk.
export default function Details({ reading, mode, onMode, onBook }: { reading: boolean; mode: string; onMode: (m: string) => void; onBook: (id: number) => void }) {
  return (
    <div>
      <Choice label={tr('What to do')} className="mb-4" value={mode} onChange={onMode} options={[['', tr('Find online')], ['beside', tr('Save beside')], ['inside', tr('Save inside')]]} />
      {mode === 'beside' || mode === 'inside' ? <Write key={mode} inside={mode === 'inside'} reading={reading} onBook={onBook} /> : <Many onBook={onBook} />}
    </div>
  )
}

function Write({ inside, reading, onBook }: { inside: boolean; reading: boolean; onBook: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const key = ['books', 'details', inside]
  const plan = useQuery({ queryKey: key, queryFn: () => booksApi.writePlan(inside) })
  const [trash, setTrash] = useState(false)
  const [busy, setBusy] = useState(false)
  const work = useWork('books', inside ? 'inside' : 'beside', {
    onGone: (ids) => {
      const gone = new Set(ids)
      qc.setQueryData<typeof plan.data>(key, (old) => {
        if (!old) return old
        const files = old.files.filter((f) => !gone.has(String(f.id)))
        const n = old.files.length - files.length
        return { ...old, files, total: old.total - n, ready: old.ready - n }
      })
    },
  })
  const { files = [], total = 0, ready = 0, others = 0 } = plan.data ?? {}
  const pick = usePick(files, ready)
  // The next ones, when those shown are nearly done.
  const few = !!work.job && files.length < 20 && total > files.length
  useEffect(() => {
    if (few) qc.invalidateQueries({ queryKey: ['books', 'details'] })
  }, [few, qc])
  if (plan.isLoading) return <Waiting className="py-12" label={tr('Comparing with the files…')} />
  if (!plan.data) return <LoadError query={plan} />

  const go = async () => {
    setBusy(true)
    try {
      await booksApi.writeDetails({ inside, trashOpf: trash, ...pick.asked })
      work.added(files.filter(pick.on).map((f) => f.id))
      pick.reset()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
  }
  return (
    <>
      <p className="mb-4 max-w-prose text-read text-faint">
        {tr('{x} Only books whose files say something else than the library are listed.', { x: inside
          ? tr('Puts the details, and the cover you chose, inside each EPUB, so that they go with it anywhere. The file as it was is kept for 30 days among its versions (in Files).')
          : tr('Writes the details in a small .opf file with the book’s name, next to it. The book itself isn’t touched, and other programs, such as Calibre, can read it.') })}
      </p>
      {inside && others > 0 && (
        <p className="mb-4 text-read text-faint">
          {trn(others, '{n} PDF or audiobook differs too: for those, use Save beside.', '{n} PDFs and audiobooks differ too: for those, use Save beside.')}
        </p>
      )}
      <ActionBar>
        {work.job ? (
          <Going work={work} />
        ) : (
          <>
            {ready > 0 && (
              <label className="flex min-h-10 items-center gap-3">
                <input type="checkbox" disabled={busy} checked={pick.n > 0} onChange={pick.toggle} />
                {tr('{n} of {n2} chosen', { n: pick.n.toLocaleString(locale), n2: ready.toLocaleString(locale) })}
              </label>
            )}
            <span className="text-faint">{total === 0 ? tr('The files say all that the library does.') : total > files.length && tr('The first {n} of {total} are shown', { n: files.length, total: total.toLocaleString(locale) })}</span>
            {total > 0 && (
              <div className="ml-auto flex flex-wrap items-center gap-3">
                {inside && (
                  <label className="flex min-h-10 items-center gap-2 text-soft">
                    <input type="checkbox" disabled={busy} checked={trash} onChange={(e) => setTrash(e.target.checked)} />
                    {tr('Then move their .opf to the trash')}
                  </label>
                )}
                <Button variant="primary" busy={busy} disabled={!pick.n || reading || plan.isFetching} onClick={go}>
                  <FileInput className="h-4 w-4" /> {trn(pick.n, 'Write {n} book', 'Write {n} books')}
                </Button>
              </div>
            )}
          </>
        )}
      </ActionBar>
      <ul className="divide-y divide-lift">
        {files.map((f) => {
          const waits = work.waits.has(String(f.id))
          return <WriteRow key={f.id} f={f} on={work.job ? waits : pick.on(f)} busy={busy || !!work.job} error={waits ? undefined : trServer(work.failed[f.id])} onBook={() => onBook(f.book)} onFlip={() => pick.flip(f)} />
        })}
      </ul>
    </>
  )
}

function WriteRow({ f, on, busy, error, onFlip, onBook }: { f: Written; on: boolean; busy: boolean; error?: string; onFlip: () => void; onBook: () => void }) {
  const why = error || (f.state === 'denied' ? tr('You can’t change this file') : f.state === 'arriving' ? tr('It changed just now: wait a minute') : '')
  return (
    <li className="flex gap-3 py-3 text-read">
      <input type="checkbox" aria-label={tr('Write {title}', { title: f.title })} checked={on} disabled={busy || f.state !== 'ready'} onChange={onFlip} />
      <div className="min-w-0 flex-1 lg:grid lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:gap-x-6">
        <div className="min-w-0">
          <BookName title={f.title} onBook={onBook} />
          <p className="text-side break-words text-faint">
            {f.disk}/{f.to}
          </p>
          {why && <p className={cx('text-side', error ? 'text-bad' : 'text-warn')}>{why}</p>}
        </div>
        <dl className="grid grid-cols-[5.5rem_minmax(0,1fr)] gap-x-3 gap-y-0.5 text-side max-lg:mt-2">
          {f.changes.map((c) => (
            <Said key={c.field} field={c.field} from={c.from} to={c.field === 'cover' ? tr('The one you chose') : c.to} />
          ))}
        </dl>
      </div>
    </li>
  )
}

const BookName = ({ title, onBook }: { title: string; onBook: () => void }) => (
  <button onClick={onBook} className="max-w-full text-left font-medium break-words hover:text-accent" title={tr('See and change its details')}>
    {title}
  </button>
)

const oneLine = (s?: string) => s?.split('\n').filter(Boolean).join(', ')

function Said({ field, from, to }: { field: string; from?: string; to?: string }) {
  return (
    <div className="contents">
      <dt className="text-faint">{FIELD[field] ?? field}</dt>
      <dd className="line-clamp-3 break-words">
        {from && <span className="text-faint line-through">{oneLine(from)}</span>} {to ? <span className="text-soft">{oneLine(to)}</span> : <span className="text-faint">{tr('nothing')}</span>}
      </dd>
    </div>
  )
}

// Looking many up. Browsy does it in the background, one book after the other,
// for the catalogues are free and shared; what it finds waits here.
function Many({ onBook }: { onBook: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()
  const [every, setEvery] = useState(false)
  const [again, setAgain] = useState(false)
  const list = useInfiniteQuery({
    queryKey: ['books', 'looked', every],
    queryFn: ({ pageParam }) => booksApi.looked(every, pageParam),
    initialPageParam: 0,
    getNextPageParam: (last, all) => (all.reduce((n, p) => n + p.rows.length, 0) < (all[0].n ?? 0) ? last.rows.at(-1)?.id : undefined),
    placeholderData: keepPreviousData,
  })
  const names = useQuery({ queryKey: ['books', 'lookup-sources'], queryFn: booksApi.lookupSources }).data
  const onStep = () => void qc.invalidateQueries({ queryKey: ['books', 'looked'] })
  const look = useWork('books', 'look', { onStep })
  const save = useWork('books', 'save', { onStep })
  const [flipped, setFlipped] = useState<Record<number, string[]>>({}) // answer → fields
  const [lost, setLost] = useState<Set<number>>(new Set()) // covers that can't be had
  const [busy, setBusy] = useState('')
  if (list.isLoading) return <Waiting className="py-12" label={tr('Looking at the library…')} />
  if (!list.data) return <LoadError query={list} />

  const { n = 0, chosen: usual = 0, none = 0, last = 0, todo: fresh = 0, rested = 0, unknown = [] } = list.data.pages[0]
  const rows = list.data.pages.flatMap((p) => p.rows)
  const working = !!look.job || !!save.job
  const todo = fresh + (again ? rested : 0)
  const on = (a: Answer, c: Suggestion) => c.missing !== !!flipped[a.id]?.includes(c.field)
  const flip = (a: Answer, field: string) => setFlipped((x) => ({ ...x, [a.id]: x[a.id]?.includes(field) ? x[a.id].filter((f) => f !== field) : [...(x[a.id] ?? []), field] }))
  // Also of those not shown, but for what was changed here.
  const chosen = usual + rows.reduce((k, a) => k + Number(a.changes.some((c) => on(a, c))) - Number(a.changes.some((c) => c.missing)), 0)

  const run = async (name: string, what: () => Promise<unknown>) => {
    setBusy(name)
    try {
      await what()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy('')
  }
  const start = () =>
    run('look', async () => {
      await booksApi.lookAll(every, again)
      look.added([])
      setAgain(false)
    })
  const keep = async () => {
    const replaced = rows.flatMap((a) => a.changes.filter((c) => !c.missing && c.from && on(a, c))).length
    if (replaced && !(await confirm({ title: tr('Replace details?'), message: trn(replaced, '{n} detail that a book has is replaced by what you ticked.', '{n} details that books have are replaced by what you ticked.'), confirm: tr('Save') }))) return
    await run('save', async () => {
      await booksApi.saveLooked(last, flipped)
      save.added([])
    })
  }
  const forget = async () => {
    if (!(await confirm({ title: tr('Discard what was found?'), message: tr('What is listed here goes away without being saved. The books stay as they are, and aren’t looked up again for {n} days unless you ask.', { n: DAYS }), confirm: tr('Discard') }))) return
    await run('forget', async () => {
      await booksApi.forgetLooked(last)
      await qc.invalidateQueries({ queryKey: ['books', 'looked'] })
    })
  }
  return (
    <>
      <p className="mb-4 max-w-prose text-read text-faint">
        {tr('Asks {x} about one book after the other, sending only its title, author or ISBN. What a book hasn’t got is ticked; what it says differently isn’t. What someone typed is never replaced. Nothing changes until you save.', { x: names?.length ? listed(names) : tr('the catalogues') })}
      </p>
      <ActionBar>
        {look.job && <Going work={look} />}
        {save.job && <Going work={save} />}
        {!working && (
          <>
            <label className="flex min-h-10 items-center gap-2">
              <input type="checkbox" checked={every} onChange={(e) => setEvery(e.target.checked)} />
              {tr('Also books with nothing missing')}
            </label>
            {rested > 0 && (
              <label className="flex min-h-10 items-center gap-2">
                <input type="checkbox" checked={again} onChange={(e) => setAgain(e.target.checked)} />
                {tr('Also those looked up in the last {n} days', { n: DAYS })}
              </label>
            )}
            <span className="text-faint">{tr('{n} to look up', { n: todo.toLocaleString(locale) })}</span>
          </>
        )}
        <div className="ml-auto flex flex-wrap gap-2">
          {!working && n > 0 && (
            <Button variant="ghost" busy={busy === 'forget'} disabled={!!busy} onClick={forget}>
              {tr('Discard')}
            </Button>
          )}
          {!look.job && (
            <Button variant={chosen ? undefined : 'primary'} busy={busy === 'look'} disabled={!todo || !!busy || names?.length === 0} onClick={start}>
              <Globe className="h-4 w-4" /> {n + rested ? tr('Go on') : tr('Look them up')}
            </Button>
          )}
          {!save.job && chosen > 0 && (
            <Button variant="primary" busy={busy === 'save'} disabled={!!busy} onClick={keep}>
              <Check className="h-4 w-4" /> {trn(chosen, 'Save {n} book', 'Save {n} books')}
            </Button>
          )}
        </div>
      </ActionBar>
      <ul className="divide-y divide-lift">
        {rows.map((a) => {
          const waits = save.waits.has(String(a.id))
          return (
            <li key={a.id} className={cx('enter-fade py-3 text-read lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] lg:gap-x-6', waits && 'opacity-60')}>
              <div className="min-w-0">
                <BookName title={a.title} onBook={() => onBook(a.book)} />
                <p className="text-side text-faint">{a.authors.join(', ')}</p>
                {waits ? <p className="text-side text-faint">{tr('Waiting its turn')}</p> : a.error && <p className="text-side text-bad">{trServer(a.error)}</p>}
              </div>
              <ul className="space-y-1 max-lg:mt-2">
                {a.changes
                  .filter((c) => c.field !== 'cover' || !lost.has(a.id))
                  .map((c) => (
                    <li key={c.field}>
                      <label className="flex gap-3 rounded-mark py-1 hover:bg-raised">
                        <input type="checkbox" disabled={waits} checked={on(a, c)} onChange={() => flip(a, c.field)} />
                        <span className="w-20 shrink-0 text-side leading-5 text-faint">{FIELD[c.field] ?? c.field}</span>
                        <span className="min-w-0 flex-1 break-words">
                          {c.field === 'cover' ? (
                            <span className="flex items-end gap-3">
                              <img src={currentCover(a.book)} alt={tr('The cover it has')} loading="lazy" className="h-20 rounded-mark opacity-60" onError={(e) => (e.currentTarget.style.display = 'none')} />
                              <img
                                src={coverOnline(c.to)}
                                alt={tr('The cover found')}
                                loading="lazy"
                                className="h-28 rounded-mark"
                                // One that can't be had isn't on offer.
                                onError={() => {
                                  setLost((x) => new Set(x).add(a.id))
                                  if (on(a, c)) flip(a, 'cover')
                                }}
                              />
                            </span>
                          ) : (
                            <span className="line-clamp-3">
                              {c.from && <span className="text-faint line-through">{oneLine(c.from)}</span>} {oneLine(c.to)}
                            </span>
                          )}
                        </span>
                        <span className="shrink-0 text-side leading-5 text-faint max-sm:hidden">{c.source}</span>
                      </label>
                    </li>
                  ))}
              </ul>
            </li>
          )
        })}
      </ul>
      {rows.length > 0 && <End list={list} />}
      {none > 0 && (
        <details className="mt-4 text-read">
          <summary className="cursor-pointer text-faint">{trn(none, '{n} not found with certainty. Open it to search yourself', '{n} not found with certainty. Open them to search yourself')}</summary>
          <ul className="mt-2 space-y-1">
            {unknown.map((a) => (
              <li key={a.id} className="break-words">
                <BookName title={a.title} onBook={() => onBook(a.book)} /> <span className="text-side text-faint">{a.authors.join(', ')}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  )
}
