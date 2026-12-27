import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, Link2, Trash2, Unlink } from 'lucide-react'
import { Button, LoadError, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { formatBytes, hours } from '../../lib/format'
import { booksApi, isAudio, type Book, type DoubleFile, type Doubles as Group } from './api'
import { Cover } from './Cover'

const WHY = {
  identical: 'The same file more than once',
  isbn: 'The same ISBN',
  title: 'The same title and author',
  similar: 'Almost the same title: look closely',
}
const booksOf = (g: Group) => [...new Set(g.files.map((f) => f.book))]
const idOf = (g: Group) => g.files.map((f) => f.id).join('-')

// What goes unless someone says otherwise: of identical files, all but the
// first, if the same people can open that one.
function spare(g: Group) {
  const kept = new Map<number, DoubleFile>()
  return g.files.filter((f) => {
    if (!f.same) return false
    const first = kept.get(f.same)
    if (!first) kept.set(f.same, f)
    return !!first && !f.locked && f.audience === first.audience
  })
}

// Books that are there more than once (admins): identical files, other
// copies, and an e-book and audiobook that belong together.
export default function Doubles({ reading, onBook }: { reading: boolean; onBook: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()
  const list = useQuery({ queryKey: ['books', 'duplicates'], queryFn: booksApi.doubles })
  const [flipped, setFlipped] = useState<Set<number>>(new Set())
  const [busy, setBusy] = useState('') // which group, or "all"
  const [done, setDone] = useState(0)

  const run = async (name: string, what: () => Promise<unknown>, said: string) => {
    setBusy(name)
    try {
      await what()
      toast(said)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await qc.invalidateQueries({ queryKey: ['books'] })
    setBusy('')
  }

  if (list.isLoading) return <Waiting className="py-12" label="Comparing the books…" />
  if (!list.data) return <LoadError query={list} />
  const { groups, total } = list.data
  // Only those that are nothing but copies, and that nobody touched.
  const easy = groups.filter((g) => g.why === 'identical' && spare(g).length > 0 && !g.files.some((f) => flipped.has(f.id)))
  const easyFiles = easy.flatMap(spare)

  const all = async () => {
    const ok = await confirm({
      title: `Move ${easyFiles.length} identical ${easyFiles.length === 1 ? 'copy' : 'copies'} to the trash?`,
      message: `One of each stays. This is about ${formatBytes(easyFiles.reduce((n, f) => n + f.size, 0))}, freed when the trash is emptied.`,
      confirm: 'Move to the trash',
      danger: true,
    })
    if (!ok) return
    setBusy('all')
    setDone(0)
    let moved = 0
    const errors: string[] = []
    for (const [i, g] of easy.entries()) {
      const out = spare(g)
      try {
        await booksApi.trashDoubles(g.files.filter((f) => !out.includes(f)).map((f) => f.id), out.map((f) => f.id))
        moved += out.length
      } catch (e) {
        errors.push(`${g.files[0].title}: ${errorText(e)}`)
      }
      setDone(i + 1)
    }
    await qc.invalidateQueries({ queryKey: ['books'] })
    setBusy('')
    if (moved) toast(`${moved} ${moved === 1 ? 'copy' : 'copies'} moved to the trash`)
    if (errors.length) toast(errors.length === 1 ? errors[0] : `${errors.length} weren’t moved. ${errors[0]}`, 'error')
  }

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="min-w-60 flex-1 text-sm text-slate-400">
          {total === 0
            ? 'No book is here twice.'
            : `${total} ${total === 1 ? 'book seems' : 'books seem'} to be here more than once${total > groups.length ? `; the first ${groups.length} are shown` : ''}. Choose what stays: the rest goes to the trash, and what people had in it (shelves, and their place in an identical file) passes to the one that stays.`}
        </p>
        {easy.length > 1 && (
          <Button busy={busy === 'all'} disabled={!!busy || reading} onClick={all}>
            <Copy className="h-4 w-4" /> {busy === 'all' ? `${done} of ${easy.length}` : `Keep one of each identical (${easyFiles.length} to the trash)`}
          </Button>
        )}
      </div>
      <ul className="space-y-6">
        {groups.map((g) => {
          const usual = spare(g)
          const goes = (f: DoubleFile) => !f.locked && usual.includes(f) !== flipped.has(f.id)
          const out = g.files.filter(goes)
          const keep = g.files.filter((f) => !goes(f))
          const orphan = out.find((f) => !keep.some((k) => k.format === f.format))
          const loses = out.some((f) => !keep.some((k) => k.format === f.format && k.audience === f.audience))
          const name = idOf(g)
          const off = !!busy || reading
          return (
            <li key={name} className="rounded-xl border border-slate-800 p-3 sm:p-4" aria-label={g.files[0].title}>
              <div className="mb-3 flex flex-wrap items-center gap-2">
                <h2 className="min-w-48 flex-1 text-sm font-medium">{g.join && g.why !== 'isbn' ? 'An e-book and an audiobook that may be one book' : WHY[g.why]}</h2>
                {booksOf(g).length > 1 && (
                  <Button variant="ghost" disabled={off} onClick={() => run(name, () => booksApi.distinctDoubles(booksOf(g)), 'They won’t be shown together again')}>
                    <Unlink className="h-4 w-4" /> {g.why === 'identical' ? 'Keep them all' : 'Not the same book'}
                  </Button>
                )}
                {g.join ? (
                  <Button variant="primary" busy={busy === name} disabled={off} onClick={() => run(name, () => booksApi.joinDoubles(booksOf(g)), 'They are one book now')}>
                    <Link2 className="h-4 w-4" /> Make them one book
                  </Button>
                ) : (
                  <Button
                    variant="primary"
                    busy={busy === name}
                    disabled={off || !out.length || !!orphan}
                    onClick={() => run(name, () => booksApi.trashDoubles(keep.map((f) => f.id), out.map((f) => f.id)), `${out.length} moved to the trash`)}
                  >
                    <Trash2 className="h-4 w-4" /> {out.length ? `Move ${out.length} to the trash` : 'Choose what goes'}
                  </Button>
                )}
              </div>
              {orphan && <p className="mb-3 text-sm text-amber-300">One {orphan.format.toUpperCase()} has to stay.</p>}
              {g.join && g.files.some((f) => f.audience !== g.files[0].audience) && <p className="mb-3 text-sm text-amber-300">Not the same people can open them all. As one book, whoever can open one of them sees the details of all.</p>}
              {!orphan && loses && <p className="mb-3 text-sm text-amber-300">Not the same people can open the one that stays: someone may lose this book.</p>}
              <ul className={cx('grid gap-3 md:grid-cols-2', g.files.length > 2 && 'xl:grid-cols-3')}>
                {g.files.map((f) => (
                  <Card key={f.id} f={f} group={g} goes={goes(f)} choose={!g.join} off={off} onBook={() => onBook(f.book)} onFlip={() => setFlipped((s) => (s.has(f.id) ? new Set([...s].filter((x) => x !== f.id)) : new Set(s).add(f.id)))} />
                ))}
              </ul>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

function Card({ f, group, goes, choose, off, onFlip, onBook }: { f: DoubleFile; group: Group; goes: boolean; choose: boolean; off: boolean; onFlip: () => void; onBook: () => void }) {
  const book: Book = { id: f.book, title: f.title, authors: [], cover: f.cover, files: [f] }
  const like = group.files.filter((x) => x.format === f.format)
  const biggest = like.length > 1 && !f.same && like.every((x) => x === f || x.size < f.size)
  // A detail is marked when the files don't agree on it.
  const rows: [string, (x: DoubleFile) => string | undefined][] = [
    ['Author', (x) => x.authors.join(', ')],
    ['Series', (x) => x.series && x.series + (x.seriesIndex ? ` ${x.seriesIndex}` : '')],
    ['Year', (x) => (x.year ? String(x.year) : undefined)],
    ['Publisher', (x) => x.publisher],
    ['Language', (x) => x.language],
    ['ISBN', (x) => x.isbn],
    ['Narrator', (x) => x.narrator],
    ['Length', (x) => (x.duration ? hours(x.duration) : undefined)],
  ]
  return (
    <li className={cx('flex min-w-0 flex-col gap-3 rounded-lg border p-3', goes ? 'border-red-900 bg-red-950/20' : 'border-slate-700')}>
      <div className="flex min-w-0 flex-1 gap-3">
        <div className={cx('w-20 shrink-0', goes && 'opacity-50')}>
          <Cover book={book} />
        </div>
        <div className="min-w-0 flex-1 text-sm">
          <button onClick={onBook} className="max-w-full text-left font-medium break-words hover:text-sky-300" title="See and change its details">
            {f.title}
          </button>
          <p className="text-slate-300">
            {isAudio(f) ? `Audiobook (${f.format.toUpperCase()})` : f.format.toUpperCase()}, {formatBytes(f.size)}
            {biggest && <span className="text-slate-400"> (the largest)</span>}
          </p>
          <dl className="mt-1 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 text-xs">
            {rows.map(([label, of]) =>
              group.files.some(of) ? (
                <div key={label} className="contents">
                  <dt className="text-slate-500">{label}</dt>
                  <dd className={cx('break-words', group.files.some((x) => (of(x) ?? '') !== (of(f) ?? '')) ? 'text-sky-300' : 'text-slate-400')}>{of(f) || '–'}</dd>
                </div>
              ) : null,
            )}
          </dl>
          <p className="mt-1 text-xs break-words text-slate-500">
            {f.disk}/{f.path}
          </p>
          <p className="text-xs text-slate-400">{[f.incoming && 'Among the new books', f.edited && 'Details corrected by hand'].filter(Boolean).join(' · ')}</p>
        </div>
      </div>
      {choose &&
        (f.locked ? (
          <p className="text-xs text-slate-400">You can’t change this file: it stays.</p>
        ) : (
          <div role="group" aria-label={`${f.disk}/${f.path}`} className="grid grid-cols-2 rounded-lg border border-slate-700 p-0.5 text-sm">
            <button aria-pressed={!goes} disabled={off} onClick={() => goes && onFlip()} className={cx('flex min-h-10 items-center justify-center gap-2 rounded-md', !goes ? 'bg-slate-700 text-slate-50' : 'text-slate-400 hover:text-slate-50')}>
              <Check className="h-4 w-4" /> Keep
            </button>
            <button aria-pressed={goes} disabled={off} onClick={() => !goes && onFlip()} className={cx('flex min-h-10 items-center justify-center gap-2 rounded-md', goes ? 'bg-red-900 text-red-50' : 'text-slate-400 hover:text-slate-50')}>
              <Trash2 className="h-4 w-4" /> Trash
            </button>
          </div>
        ))}
    </li>
  )
}
