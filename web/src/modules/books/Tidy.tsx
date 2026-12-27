import { useEffect, useState } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, FolderDown, FolderInput } from 'lucide-react'
import FolderPicker from '../../components/FolderPicker'
import { ActionBar, Button, Input, LoadError, Spinner, Waiting, cx, errorText, selectCls, useDialogs, useToast } from '../../components/ui'
import { booksApi, type Move, type MoveState } from './api'

const WHY: Partial<Record<MoveState, string>> = {
  audience: 'Other people have access to that folder: moving it changes who can open it',
  taken: 'Something has that name already: perhaps the same book twice',
  arriving: 'Still arriving: wait a minute',
  denied: 'You can’t change this file or that folder',
}
const movable = (m: Move) => m.state === 'ready' || m.state === 'audience'
const AT_ONCE = 20

// Files put in their place by a pattern (admins). Everything that would
// move is listed first.
export default function Tidy({ reading, incoming, onIncoming, onBook }: { reading: boolean; incoming: boolean; onIncoming: (on: boolean) => void; onBook: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [typed, setTyped] = useState<string | null>(null) // null: the one saved
  const [pattern, setPattern] = useState('')
  const [folder, setFolder] = useState(0)
  // What was changed by hand: files moved unless someone else would see them.
  const [flipped, setFlipped] = useState<Set<number>>(new Set())
  const [progress, setProgress] = useState<{ done: number; of: number } | null>(null)
  const [failed, setFailed] = useState<Record<number, string>>({})
  const [picking, setPicking] = useState(false)
  useEffect(() => {
    if (typed === null) return
    const t = setTimeout(() => setPattern(typed.trim()), 400)
    return () => clearTimeout(t)
  }, [typed])
  useEffect(() => {
    setFlipped(new Set())
    setFailed({})
  }, [incoming, pattern, folder])

  const folders = useQuery({ queryKey: ['books', 'folders'], queryFn: booksApi.folders })
  const drops = folders.data?.filter((f) => f.incoming) ?? []
  const homes = folders.data?.filter((f) => !f.incoming) ?? []
  const ask = { pattern, incoming, folder }
  const plan = useQuery({
    queryKey: ['books', 'tidy', ask],
    queryFn: () => booksApi.tidyPlan(ask),
    placeholderData: keepPreviousData,
    refetchInterval: incoming && !progress ? 10_000 : false,
    retry: false,
  })
  const waiting = typed !== null && typed.trim() !== pattern
  const p = plan.data
  const chosen = (m: Move) => movable(m) && (m.state === 'ready') !== flipped.has(m.id)
  const picked = p?.moves.filter(chosen) ?? []

  const go = async () => {
    // What is on the screen, whatever changes meanwhile.
    const list = picked
    const n = `${list.length.toLocaleString()} ${list.length === 1 ? 'file' : 'files'}`
    if (!(await dialogs.confirm({ title: `Move ${n}?`, message: `They are moved and renamed on the disk as the list shows. There is no way to undo it at once.${incoming ? '' : ' If another program, such as Calibre, manages these folders, it loses track of them.'}`, confirm: `Move ${n}` }))) return
    const as = { pattern: p!.pattern, incoming, folder: p!.folder }
    const errors: Record<number, string> = {}
    let moved = 0
    setProgress({ done: 0, of: list.length })
    try {
      for (let i = 0; i < list.length; i += AT_ONCE) {
        const r = await booksApi.tidyMove(as, list.slice(i, i + AT_ONCE))
        moved += r.moved
        r.failed.forEach((f) => (errors[f.id] = f.error))
        setProgress({ done: Math.min(i + AT_ONCE, list.length), of: list.length })
      }
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await qc.invalidateQueries({ queryKey: ['books'] })
    setProgress(null)
    setFlipped(new Set())
    setFailed(errors)
    const bad = Object.keys(errors).length
    toast(`${moved} ${moved === 1 ? 'file' : 'files'} moved${bad ? `, ${bad} not` : ''}`, bad ? 'error' : undefined)
  }

  if (picking)
    return (
      <FolderPicker
        op="choose"
        title="Choose a folder for new books"
        count={1}
        initialDisk={homes[0]?.disk ?? ''}
        initialPath={homes[0]?.path ?? ''}
        onClose={() => setPicking(false)}
        onPick={async (disk, dir) => {
          setPicking(false)
          try {
            await booksApi.addFolder(disk, dir, true)
          } catch (e) {
            toast(errorText(e), 'error')
          }
          qc.invalidateQueries({ queryKey: ['books'] })
        }}
      />
    )
  const tab = (on: boolean, label: string, to: boolean) => (
    <button aria-pressed={on} onClick={() => onIncoming(to)} disabled={!!progress} className={cx('min-h-10 rounded-md px-3 text-sm', on ? 'bg-slate-700 text-slate-50' : 'text-slate-300 hover:text-slate-50')}>
      {label}
    </button>
  )
  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div role="group" aria-label="Which files" className="flex rounded-lg border border-slate-700 p-0.5">
          {tab(incoming, 'New books', true)}
          {tab(!incoming, 'The whole library', false)}
        </div>
        <p className="min-w-60 flex-1 text-sm text-slate-400">
          {incoming ? (drops.length ? `Books put in ${drops.map((d) => [d.disk, d.path].filter(Boolean).join('/')).join(' or ')} wait here. Check their details, then move them to the library.` : 'A folder to drop new books in, from any program. They wait here until you check them and move them to the library.') : 'Renames and moves the files so that they follow the pattern. If Calibre or another program manages these folders, don’t use this: it would lose track of them.'}
        </p>
        {incoming && folders.data && (
          <Button variant={drops.length ? 'ghost' : 'primary'} onClick={() => setPicking(true)}>
            <FolderDown className="h-4 w-4" /> {drops.length ? 'Another folder' : 'Choose the folder'}
          </Button>
        )}
      </div>
      {incoming && !drops.length ? null : (
        <>
          <div className="mb-4 flex flex-wrap items-end gap-3">
            <label className="min-w-64 flex-1">
              <span className="mb-1 block text-sm text-slate-400">Where each file goes, and its name</span>
              <Input value={typed ?? p?.pattern ?? ''} disabled={!!progress} spellCheck={false} onChange={(e) => setTyped(e.target.value)} className="font-mono" />
            </label>
            {p && (typed ?? p.pattern) !== p.default && (
              <Button disabled={!!progress} onClick={() => setTyped(p.default)}>
                Use the default
              </Button>
            )}
            {incoming && homes.length > 1 && (
              <label>
                <span className="mb-1 block text-sm text-slate-400">In</span>
                <select className={selectCls} disabled={!!progress} value={folder || p?.folder || ''} onChange={(e) => setFolder(Number(e.target.value))}>
                  {homes.map((h) => (
                    <option key={h.id} value={h.id}>
                      {[h.disk, h.path].filter(Boolean).join('/')}
                    </option>
                  ))}
                </select>
              </label>
            )}
          </div>
          <p className="-mt-2 mb-4 text-xs break-words text-slate-500">
            {p?.fields.map((f) => `{${f}}`).join(' ')}. A / makes a folder. What is between &lt; &gt; is left out when the book doesn’t say it.
          </p>
          {plan.isLoading && <Waiting className="py-12" label="Working it out…" />}
          {plan.isError && !waiting && (typed !== null ? <p role="alert" className="mb-4 text-sm text-red-400">{errorText(plan.error)}</p> : <LoadError query={plan} />)}
          {p && !plan.isError && (
            <div className={cx((waiting || plan.isPlaceholderData) && 'opacity-60')}>
              <ActionBar>
                {p.moves.some(movable) && (
                  <label className="flex min-h-10 items-center gap-3 text-sm">
                    <input
                      type="checkbox"
                      className="h-4 w-4 accent-sky-500"
                      disabled={!!progress}
                      checked={picked.length > 0}
                      onChange={() => setFlipped(new Set(picked.length ? p.moves.filter((m) => m.state === 'ready').map((m) => m.id) : []))}
                    />
                    {picked.length} of {p.moves.filter(movable).length} chosen
                  </label>
                )}
                <span className="text-sm text-slate-400">
                  {p.total === 0 ? (incoming ? 'No new books are waiting.' : 'Every file is in its place.') : `${p.total} to move${p.total > p.moves.length ? `, the first ${p.moves.length} shown` : ''}`}
                  {!incoming && p.total > 0 && `, ${p.inPlace} in place`}
                </span>
                {p.total > 0 && (
                  <Button variant="primary" className="ml-auto" busy={!!progress} disabled={!picked.length || waiting || plan.isPlaceholderData || reading} onClick={go}>
                    <FolderInput className="h-4 w-4" />
                    {progress ? `${progress.done} of ${progress.of}` : `Move ${picked.length} ${picked.length === 1 ? 'file' : 'files'}`}
                  </Button>
                )}
              </ActionBar>
              <ul className="divide-y divide-slate-800">
                {p.moves.map((m) => (
                  <Row key={m.id} m={m} on={chosen(m)} busy={!!progress} error={failed[m.id]} onBook={() => onBook(m.book)} onFlip={() => setFlipped((s) => (s.has(m.id) ? new Set([...s].filter((x) => x !== m.id)) : new Set(s).add(m.id)))} />
                ))}
              </ul>
              {progress && <Spinner className="mx-auto my-4" />}
            </div>
          )}
        </>
      )}
    </div>
  )
}

function Row({ m, on, busy, error, onFlip, onBook }: { m: Move; on: boolean; busy: boolean; error?: string; onFlip: () => void; onBook: () => void }) {
  const cut = m.to.lastIndexOf('/') + 1
  const why = error ?? WHY[m.state]
  return (
    <li className="flex gap-3 py-2 text-sm">
      <input type="checkbox" aria-label={`Move ${m.title}`} className="mt-1 h-4 w-4 shrink-0 accent-sky-500 disabled:opacity-30" checked={on} disabled={busy || !movable(m)} onChange={onFlip} />
      <div className="min-w-0 flex-1 lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] lg:gap-x-6">
        <div className="min-w-0">
          <button onClick={onBook} className="max-w-full text-left font-medium break-words hover:text-sky-300" title="See and change its details">
            {m.title}
          </button>
          <p className="text-xs break-words text-slate-500">
            {m.disk}/{m.from}
          </p>
        </div>
        <div className={cx('flex min-w-0 gap-2 max-lg:mt-1', !movable(m) && 'opacity-60')}>
          <ArrowRight aria-label="goes to" className="mt-0.5 h-4 w-4 shrink-0 text-slate-500 max-lg:rotate-90" />
          <div className="min-w-0">
            <p className="break-words">
              <span className="text-slate-400">
                {m.toDisk}/{m.to.slice(0, cut)}
              </span>
              {m.to.slice(cut)}
            </p>
            {m.tracks && <p className="text-xs text-slate-500">A folder with its {m.tracks} MP3s</p>}
            {m.along > 0 && <p className="text-xs text-slate-500">{m.along === 1 ? 'With 1 file that goes with it' : `With ${m.along} files that go with it`}</p>}
          </div>
        </div>
        {why && <p className={cx('text-xs lg:col-start-2 lg:pl-6', error ? 'text-red-400' : 'text-amber-300')}>{why}</p>}
      </div>
    </li>
  )
}
