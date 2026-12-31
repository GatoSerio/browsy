import { useCallback, useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Square } from 'lucide-react'
import { api, request } from '../api'
import { Button, Spinner } from './ui'
import { useActivity } from '../lib/activity'
import { locale, tr } from '../lib/i18n'

// Long work goes on in Browsy after one leaves the page (module/works). The
// page asks how far it is while it is open.

const EVERY = 2000 // ms

// The kinds of work there are, and where each part of Browsy tells of them.
type Kinds = {
  music: 'copies' | 'inside' | 'names' | 'save' | 'look-albums' | 'look-lyrics'
  books: 'duplicates' | 'tidy' | 'beside' | 'inside' | 'look' | 'save'
  movies: 'order' | 'clean'
  files: 'dupes' | 'similar' | 'suggestions' | 'suggestions-undo'
}
const AT: Record<keyof Kinds, string> = { music: '/api/m/music/work', books: '/api/m/books/admin/work', movies: '/api/m/movies/admin/work', files: '/api/work' }

// left and failed are by what the page knows each thing by; left has the
// first of the n.
type WorkNow = { left: string[]; n: number; failed: Record<string, string>; stopped: boolean }

export type Work = ReturnType<typeof useWork>

// onStep: some more is done. onGone: these are, and went well.
export function useWork<M extends keyof Kinds>(of: M, kind: Kinds[M], { onStep, onGone }: { onStep?: () => void; onGone?: (keys: string[]) => void } = {}) {
  const qc = useQueryClient()
  const { jobs } = useActivity()
  const job = jobs.find((j) => j.type === `m:${of}:${kind}` && (j.status === 'queued' || j.status === 'running'))
  const now = useQuery({ queryKey: [of, 'work', kind], queryFn: () => request<WorkNow>('GET', `${AT[of]}?kind=${kind}`) }).data
  const on = useRef({ onStep, onGone })
  on.current = { onStep, onGone }

  const had = useRef<string[]>([]) // what waited, when last asked
  const asked = useRef(Date.now())
  const at = job && `${job.id} ${job.filesDone} ${job.filesTotal}`
  const ask = useCallback(() => {
    asked.current = Date.now()
    qc.invalidateQueries({ queryKey: [of, 'work', kind] })
    on.current.onStep?.()
  }, [qc, of, kind])
  useEffect(() => {
    if (!at) return
    const t = setTimeout(ask, Math.max(0, asked.current + EVERY - Date.now()))
    return () => clearTimeout(t)
  }, [at, ask])

  useEffect(() => {
    if (!now) return
    const left = new Set(now.left)
    const gone = now.stopped ? [] : had.current.filter((k) => !left.has(k) && !now.failed[k])
    had.current = now.left
    if (gone.length) on.current.onGone?.(gone)
  }, [now])

  // These were just added: some may be done before Browsy is asked again.
  const added = (keys: (string | number)[]) => {
    had.current = [...had.current, ...keys.map(String)]
    ask()
  }

  return { job, waits: new Set(now?.left), failed: now?.failed ?? {}, added }
}

// What is chosen of a list that may go on after what is shown. ready are all
// that can be done: they are chosen unless taken out. The others only by hand.
export function usePick<I extends string | number, T extends { id: I; state: string }>(shown: (T & { id: I })[], ready: number) {
  const none = { all: true, flipped: new Set<I>() }
  const [pick, setPick] = useState(none)
  const flipped = shown.filter((x) => pick.flipped.has(x.id))
  const out = flipped.filter((x) => x.state === 'ready')
  const also = flipped.filter((x) => x.state !== 'ready')
  const n = pick.all ? ready - out.length + also.length : flipped.length
  const ids = (xs: T[]) => xs.map((x) => x.id)
  return {
    n,
    on: (x: T) => (pick.all && x.state === 'ready') !== pick.flipped.has(x.id),
    flip: (x: T) => setPick((p) => ({ ...p, flipped: p.flipped.has(x.id) ? new Set([...p.flipped].filter((i) => i !== x.id)) : new Set(p.flipped).add(x.id) })),
    toggle: () => setPick({ all: n === 0, flipped: new Set() }),
    reset: () => setPick(none),
    asked: pick.all ? { except: ids(out), also: ids(also) } : { only: ids(flipped) },
  }
}

// How far it is, and a way to stop it.
export function Going({ work }: { work: Work }) {
  const j = work.job
  if (!j) return null
  return (
    <>
      <span role="status" className="flex min-w-0 flex-1 items-center gap-3 text-soft">
        <Spinner className="h-4 w-4 shrink-0" />
        <span className="min-w-0">
          {j.filesTotal ? tr('{n} of {of}', { n: j.filesDone.toLocaleString(locale), of: j.filesTotal.toLocaleString(locale) }) : tr('Waiting its turn')} <span className="text-faint">{tr('You can leave this page, it goes on.')}</span>
        </span>
      </span>
      <Button onClick={() => api.cancelJob(j.id)}>
        <Square className="h-4 w-4" /> {tr('Stop')}
      </Button>
    </>
  )
}
