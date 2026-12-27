import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { FileInput } from 'lucide-react'
import { Button, LoadError, Waiting, cx, errorText, useToast } from '../../components/ui'
import { musicApi, type InsideSong } from './api'
import { LABELS } from './Edit'
import { writeInside } from './inside'
import { Empty } from './parts'
import { Heading } from './Top'

// Corrections that only Browsy knows, to write in the files (admins).
export default function Inside() {
  const qc = useQueryClient()
  const toast = useToast()
  const plan = useQuery({ queryKey: ['music', 'inside'], queryFn: () => musicApi.insideLook() })
  const [left, setLeft] = useState<Set<string>>(new Set()) // unticked
  const [progress, setProgress] = useState('')
  const [failed, setFailed] = useState<Record<string, string>>({})
  const { songs = [], total = 0, others = 0 } = plan.data ?? {}
  const ready = songs.filter((s) => s.state === 'ready')
  const picked = ready.filter((s) => !left.has(s.id))

  const go = async () => {
    setProgress('…')
    try {
      const r = await writeInside(picked, (n, of) => setProgress(`${n} of ${of}`))
      setFailed(r.errors)
      const bad = r.failed.length
      toast(`${r.done.toLocaleString()} ${r.done === 1 ? 'song' : 'songs'} written${bad ? `, ${bad} not` : ''}`, bad ? 'error' : undefined)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await qc.invalidateQueries({ queryKey: ['music'] })
    setProgress('')
  }
  return (
    <>
      <Heading back="/music?view=tidy">Save inside the files</Heading>
      <p className="mt-1 mb-4 max-w-2xl text-sm text-slate-400">
        Writes your corrections, and the covers you chose, in the songs themselves, so that other programs see them too. The sound and all other tags stay exactly as they are, and each result is compared with the old file before it takes its place. The old file is kept among its versions (in Files), which takes space until they are cleared.
      </p>
      {others > 0 && (
        <p className="mb-4 text-sm text-slate-400">
          {others.toLocaleString()} more {others === 1 ? 'has' : 'have'} corrections, but details can only be written in MP3, FLAC and M4A. Theirs stay in Browsy.
        </p>
      )}
      {plan.isLoading && <Waiting className="py-12" label="Comparing with the files…" />}
      {plan.isError && !plan.data && <LoadError query={plan} />}
      {plan.data && !total && <Empty>The files say all that Browsy does.</Empty>}
      {total > 0 && (
        <div className="sticky top-0 z-10 -mx-4 mb-2 flex flex-wrap items-center gap-3 border-b border-slate-800 bg-slate-950 px-4 py-2 text-sm">
          <label className="flex min-h-10 items-center gap-3">
            <input type="checkbox" className="h-4 w-4 accent-sky-500" disabled={!!progress || !ready.length} checked={picked.length > 0} onChange={() => setLeft(new Set(picked.length ? ready.map((s) => s.id) : []))} />
            {picked.length.toLocaleString()} of {ready.length.toLocaleString()} chosen
          </label>
          {total > songs.length && <span className="text-slate-400">The first {songs.length} of {total.toLocaleString()} are shown</span>}
          <Button variant="primary" className="ml-auto" busy={!!progress} disabled={!picked.length || plan.isFetching} onClick={go}>
            <FileInput className="h-4 w-4" /> {progress || `Write ${picked.length.toLocaleString()} ${picked.length === 1 ? 'song' : 'songs'}`}
          </Button>
        </div>
      )}
      <ul className="divide-y divide-slate-800">
        {songs.map((s) => (
          <Row key={s.id} s={s} on={s.state === 'ready' && !left.has(s.id)} busy={!!progress} error={failed[s.id]} onFlip={() => setLeft((x) => (x.has(s.id) ? new Set([...x].filter((i) => i !== s.id)) : new Set(x).add(s.id)))} />
        ))}
      </ul>
    </>
  )
}

function Row({ s, on, busy, error, onFlip }: { s: InsideSong; on: boolean; busy: boolean; error?: string; onFlip: () => void }) {
  const why = error ?? (s.state === 'denied' ? 'You can’t change this file' : s.state === 'arriving' ? 'It changed just now: look again in a minute' : '')
  return (
    <li className="flex gap-3 py-3 text-sm">
      <input type="checkbox" aria-label={`Write ${s.title}`} className="mt-1 h-4 w-4 shrink-0 accent-sky-500 disabled:opacity-30" checked={on} disabled={busy || s.state !== 'ready'} onChange={onFlip} />
      <div className="min-w-0 flex-1 lg:grid lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:gap-x-6">
        <div className="min-w-0">
          <p className="font-medium break-words">{s.title}</p>
          <p className="break-words text-slate-300">{s.artist.replace(/; /g, ', ')}</p>
          <p className="text-xs break-words text-slate-500">
            {s.disk}/{s.path}
          </p>
          {why && <p className={cx('text-xs', error ? 'text-red-400' : 'text-amber-300')}>{why}</p>}
        </div>
        <dl className="grid grid-cols-[6rem_minmax(0,1fr)] content-start gap-x-3 gap-y-0.5 text-xs max-lg:mt-2">
          {s.changes.map((c) => (
            <div key={c.field} className="contents">
              <dt className="text-slate-500">{c.field === 'cover' ? 'Cover' : LABELS[c.field]}</dt>
              <dd className="break-words text-slate-300">
                {c.field === 'cover' ? (
                  'The one you chose'
                ) : (
                  <>
                    {c.from && <del className="text-slate-500">{c.from}</del>} {c.to || <span className="text-slate-400">Taken out</span>}
                  </>
                )}
              </dd>
            </div>
          ))}
        </dl>
      </div>
    </li>
  )
}
