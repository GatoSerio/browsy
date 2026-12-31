import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, Link2, Trash2, Unlink } from 'lucide-react'
import { ActionBar, Button, LoadError, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { formatBytes, hours } from '../../lib/format'
import { booksApi, isAudio, type Book, type DoubleFile, type Doubles as Group } from './api'
import { Cover } from './Cover'
import Choice from '../../components/Choice'
import { Going, useWork } from '../../components/work'
import { tr, trServer, trn } from '../../lib/i18n'

const WHY = {
  identical: tr('The same file more than once'),
  isbn: tr('The same ISBN'),
  title: tr('The same title and author'),
  similar: tr('Almost the same title: look closely'),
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
  const work = useWork('books', 'duplicates', {
    onGone: (keys) => {
      const gone = new Set(keys)
      qc.setQueryData<typeof list.data>(['books', 'duplicates'], (old) => {
        if (!old) return old
        const groups = old.groups.filter((g) => !gone.has(idOf(g)))
        return { ...old, groups, total: old.total - (old.groups.length - groups.length) }
      })
    },
  })
  // The next ones, when those shown are nearly done.
  const few = !!work.job && !!list.data && list.data.groups.length < 10 && list.data.total > list.data.groups.length
  useEffect(() => {
    if (few) qc.invalidateQueries({ queryKey: ['books', 'duplicates'] })
  }, [few, qc])

  const run = async (name: string, what: () => Promise<unknown>, said?: string) => {
    setBusy(name)
    try {
      await what()
      if (said) {
        toast(said)
        await qc.invalidateQueries({ queryKey: ['books'] })
      }
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy('')
  }

  if (list.isLoading) return <Waiting className="py-12" label={tr('Comparing the books…')} />
  if (!list.data) return <LoadError query={list} />
  const { groups, total } = list.data
  // Those that are nothing but copies, also those not shown; but not where
  // someone has chosen otherwise.
  const touched = groups.filter((g) => g.why === 'identical' && g.files.some((f) => flipped.has(f.id)))
  const others = touched.flatMap(spare)
  const easy = {
    groups: list.data.easy.groups - touched.filter((g) => spare(g).length > 0).length,
    files: list.data.easy.files - others.length,
    size: list.data.easy.size - others.reduce((n, f) => n + f.size, 0),
  }

  const all = async () => {
    const ok = await confirm({
      title: trn(easy.files, 'Move {n} identical copy to the trash?', 'Move {n} identical copies to the trash?'),
      message: tr('One of each stays. This is about {size}, freed when the trash is emptied.', { size: formatBytes(easy.size) }),
      confirm: tr('Move to the trash'),
      danger: true,
    })
    if (ok)
      await run('all', async () => {
        await booksApi.trashSpare(touched.map(idOf))
        work.added(groups.filter((g) => g.why === 'identical' && !touched.includes(g) && spare(g).length > 0).map(idOf))
      })
  }
  const trash = (g: Group, keep: DoubleFile[], out: DoubleFile[]) =>
    run(idOf(g), async () => {
      await booksApi.trashDoubles(keep.map((f) => f.id), out.map((f) => f.id))
      work.added([idOf(g)])
    })

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="min-w-60 flex-1 text-read text-faint">
          {total === 0
            ? tr('No book is here twice.')
            : trn(total, '{n} book seems to be here more than once{x}. Choose what stays: the rest goes to the trash, and what people had in it (shelves, and their place in an identical file) passes to the one that stays.', '{n} books seem to be here more than once{x}. Choose what stays: the rest goes to the trash, and what people had in it (shelves, and their place in an identical file) passes to the one that stays.', { x: total > groups.length ? tr('; the first {n} are shown', { n: groups.length }) : '' })}
        </p>
        {!work.job && easy.groups > 1 && (
          <Button busy={busy === 'all'} disabled={!!busy || reading} onClick={all}>
            <Copy className="h-4 w-4" /> {tr('Keep one of each identical ({n} to the trash)', { n: easy.files })}
          </Button>
        )}
      </div>
      {work.job && (
        <ActionBar>
          <Going work={work} />
        </ActionBar>
      )}
      <ul className="space-y-6">
        {groups.map((g) => {
          const usual = spare(g)
          const goes = (f: DoubleFile) => !f.locked && usual.includes(f) !== flipped.has(f.id)
          const out = g.files.filter(goes)
          const keep = g.files.filter((f) => !goes(f))
          const orphan = out.find((f) => !keep.some((k) => k.format === f.format))
          const loses = out.some((f) => !keep.some((k) => k.format === f.format && k.audience === f.audience))
          const name = idOf(g)
          const waits = work.waits.has(name)
          const off = !!busy || reading || waits
          return (
            <li key={name} className="rounded-card bg-raised p-3 sm:p-4" aria-label={g.files[0].title}>
              <div className="mb-3 flex flex-wrap items-center gap-2">
                <h2 className="min-w-48 flex-1 text-read font-medium">{g.join && g.why !== 'isbn' ? tr('An e-book and an audiobook that may be one book') : WHY[g.why]}</h2>
                {booksOf(g).length > 1 && (
                  <Button variant="ghost" disabled={off} onClick={() => run(name, () => booksApi.distinctDoubles(booksOf(g)), tr('They won’t be shown together again'))}>
                    <Unlink className="h-4 w-4" /> {g.why === 'identical' ? tr('Keep them all') : tr('Not the same book')}
                  </Button>
                )}
                {g.join ? (
                  <Button variant="primary" busy={busy === name} disabled={off} onClick={() => run(name, () => booksApi.joinDoubles(booksOf(g)), tr('They are one book now'))}>
                    <Link2 className="h-4 w-4" /> {tr('Make them one book')}
                  </Button>
                ) : (
                  <Button
                    variant="primary"
                    busy={busy === name || waits}
                    disabled={off || !out.length || !!orphan}
                    onClick={() => trash(g, keep, out)}
                  >
                    <Trash2 className="h-4 w-4" /> {waits ? tr('Waiting its turn') : out.length ? tr('Move {n} to the trash', { n: out.length }) : tr('Choose what goes')}
                  </Button>
                )}
              </div>
              {!waits && work.failed[name] && <p className="mb-3 text-read text-bad">{trServer(work.failed[name])}</p>}
              {orphan && <p className="mb-3 text-read text-warn">{tr('One {format} has to stay.', { format: orphan.format.toUpperCase() })}</p>}
              {g.join && g.files.some((f) => f.audience !== g.files[0].audience) && <p className="mb-3 text-read text-warn">{tr('Not the same people can open them all. As one book, whoever can open one of them sees the details of all.')}</p>}
              {!orphan && loses && <p className="mb-3 text-read text-warn">{tr('Not the same people can open the one that stays: someone may lose this book.')}</p>}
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
    [tr('Author'), (x) => x.authors.join(', ')],
    [tr('Series'), (x) => x.series && x.series + (x.seriesIndex ? ` ${x.seriesIndex}` : '')],
    [tr('Year'), (x) => (x.year ? String(x.year) : undefined)],
    [tr('Publisher'), (x) => x.publisher],
    [tr('Language'), (x) => x.language],
    ['ISBN', (x) => x.isbn],
    [tr('Narrator'), (x) => x.narrator],
    [tr('Length'), (x) => (x.duration ? hours(x.duration) : undefined)],
  ]
  return (
    <li className={cx('flex min-w-0 flex-col gap-3 rounded-control p-3', goes ? 'bg-bad-wash/60' : 'bg-lift/50')}>
      <div className="flex min-w-0 flex-1 gap-3">
        <div className={cx('w-20 shrink-0', goes && 'opacity-50')}>
          <Cover book={book} />
        </div>
        <div className="min-w-0 flex-1 text-read">
          <button onClick={onBook} className="max-w-full text-left font-medium break-words hover:text-accent" title={tr('See and change its details')}>
            {f.title}
          </button>
          <p className="text-soft">
            {isAudio(f) ? tr('Audiobook ({format})', { format: f.format.toUpperCase() }) : f.format.toUpperCase()}, {formatBytes(f.size)}
            {biggest && <span className="text-faint"> {tr('(the largest)')}</span>}
          </p>
          <dl className="mt-1 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 text-side">
            {rows.map(([label, of]) =>
              group.files.some(of) ? (
                <div key={label} className="contents">
                  <dt className="text-faint">{label}</dt>
                  <dd className={cx('break-words', group.files.some((x) => (of(x) ?? '') !== (of(f) ?? '')) ? 'text-accent' : 'text-faint')}>{of(f) || '–'}</dd>
                </div>
              ) : null,
            )}
          </dl>
          <p className="mt-1 text-side break-words text-faint">
            {f.disk}/{f.path}
          </p>
          <p className="text-side text-faint">{[f.incoming && tr('Among the new books'), f.edited && tr('Details corrected by hand')].filter(Boolean).join(' · ')}</p>
        </div>
      </div>
      {choose &&
        (f.locked ? (
          <p className="text-side text-faint">{tr('You can’t change this file: it stays.')}</p>
        ) : (
          <Choice fill label={`${f.disk}/${f.path}`} value={goes} disabled={off} onChange={onFlip} options={[[false, tr('Keep'), <Check className="h-4 w-4" />], [true, tr('Trash'), <Trash2 className="h-4 w-4" />]]} />
        ))}
    </li>
  )
}
