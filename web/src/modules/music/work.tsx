import { useCallback, useEffect, useRef } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Square } from 'lucide-react'
import { api } from '../../api'
import { Button, Spinner } from '../../components/ui'
import { useActivity } from '../../lib/activity'
import { musicApi, type WorkKind } from './api'
import { locale, tr } from '../../lib/i18n'

// Long work goes on in Browsy after one leaves the page. The page asks how
// far it is while it is open.

const EVERY = 2000 // ms

export type Work = ReturnType<typeof useWork>

// onStep: some more is done. onGone: these are, and went well.
export function useWork(kind: WorkKind, { onStep, onGone }: { onStep?: () => void; onGone?: (keys: string[]) => void } = {}) {
  const qc = useQueryClient()
  const { jobs } = useActivity()
  const job = jobs.find((j) => j.type === `m:music:${kind}` && (j.status === 'queued' || j.status === 'running'))
  const now = useQuery({ queryKey: ['music', 'work', kind], queryFn: () => musicApi.work(kind) }).data
  const on = useRef({ onStep, onGone })
  on.current = { onStep, onGone }

  const asked = useRef(Date.now())
  const at = job && `${job.id} ${job.filesDone} ${job.filesTotal}`
  const ask = useCallback(() => {
    asked.current = Date.now()
    qc.invalidateQueries({ queryKey: ['music', 'work', kind] })
    on.current.onStep?.()
  }, [qc, kind])
  useEffect(() => {
    if (!at) return
    const t = setTimeout(ask, Math.max(0, asked.current + EVERY - Date.now()))
    return () => clearTimeout(t)
  }, [at, ask])

  const had = useRef<string[]>([])
  useEffect(() => {
    if (!now) return
    const left = new Set(now.left)
    const gone = now.stopped ? [] : had.current.filter((k) => !left.has(k) && !now.failed[k])
    had.current = now.left
    if (gone.length) on.current.onGone?.(gone)
  }, [now])

  return { job, waits: new Set(now?.left), failed: now?.failed ?? {}, ask }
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
