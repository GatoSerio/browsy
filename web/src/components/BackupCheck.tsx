import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ShieldCheck } from 'lucide-react'
import { api, type CopyCheck, type CopyJob } from '../api'
import { formatBytes, formatDate } from '../lib/format'
import { Button, cx, errorText, useToast } from './ui'

const STATUS: Record<CopyCheck['status'], [string, string]> = {
  running: ['Checking…', 'text-sky-300'],
  ok: ['The copy matches', 'text-emerald-300'],
  problems: ['The copy doesn’t match', 'text-amber-300'],
  unavailable: ['Couldn’t check', 'text-amber-300'],
  failed: ['The check failed', 'text-red-400'],
}

const n = (v: number, one: string, many: string) => `${v.toLocaleString()} ${v === 1 ? one : many}`

function FileList({ title, items, total, tone }: { title: string; items?: string[]; total: number; tone: string }) {
  if (total === 0) return null
  return (
    <details className={cx('mt-1 text-xs', tone)}>
      <summary className="cursor-pointer">{title}</summary>
      <ul className="mt-1 space-y-0.5 break-all text-slate-300">
        {(items ?? []).map((f) => (
          <li key={f}>{f}</li>
        ))}
        {total > (items?.length ?? 0) && <li>…and {(total - (items?.length ?? 0)).toLocaleString()} more</li>}
      </ul>
    </details>
  )
}

// The backup check of one scheduled copy: its last result and "Check now".
export default function BackupCheck({ job }: { job: CopyJob }) {
  const qc = useQueryClient()
  const toast = useToast()
  const [starting, setStarting] = useState(false)
  const c = job.checking ? { ...job.lastCheck, status: 'running' as const } : job.lastCheck
  const r = job.checking ? undefined : c?.report
  const start = async () => {
    setStarting(true)
    try {
      await api.checkCopyJob(job.id)
      toast('Checking the copy: see Activity for progress')
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setStarting(false)
      qc.invalidateQueries({ queryKey: ['copy-jobs'] })
    }
  }
  const [label, tone] = c?.status ? STATUS[c.status] : ['Not checked yet', 'text-slate-400']
  return (
    <div className="mt-2 rounded-lg bg-slate-950 px-3 py-2 text-sm">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <ShieldCheck className="h-4 w-4 shrink-0 text-slate-400" aria-hidden />
        <span className="min-w-0 flex-1">
          <span className="text-slate-400">Backup check: </span>
          <span className={tone}>{label}</span>
          {c?.finishedAt && !job.checking && (
            <span className="text-slate-500">
              {' '}
              · {formatDate(c.finishedAt)}
              {c.scheduled && ' (weekly)'}
            </span>
          )}
        </span>
        <Button variant="ghost" className="-my-1 min-h-8 px-2 py-1 text-xs" onClick={start} busy={starting} disabled={job.checking || job.running}>
          Check now
        </Button>
      </div>
      {r && (
        <>
          {c?.status !== 'unavailable' && c?.status !== 'failed' && (
            <p className="mt-1 text-xs text-slate-400">
              {r.sourceFiles === 0
                ? 'The folder that is copied is empty.'
                : `${n(r.present, 'file', 'files')} of ${r.sourceFiles.toLocaleString()} found on the copy. ${n(r.sampled, 'file', 'files')} (${formatBytes(r.sampleBytes)}) compared byte for byte.`}
              {r.missing + r.different + r.extra > 0 &&
                ` ${[r.missing && `${r.missing.toLocaleString()} missing`, r.different && `${r.different.toLocaleString()} different`, r.extra && `${r.extra.toLocaleString()} extra`].filter(Boolean).join(', ')}.`}
            </p>
          )}
          {r.newSince > 0 && <p className="mt-1 text-xs text-slate-500">{n(r.newSince, 'file', 'files')} changed since the last copy; the next copy takes them.</p>}
          {r.note && <p className="mt-1 text-xs text-amber-300">{r.note}</p>}
          <FileList title={`${n(r.missing, 'file', 'files')} missing on the copy`} items={r.missingList} total={r.missing} tone="text-amber-300" />
          <FileList title={`${n(r.different, 'file differs', 'files differ')}`} items={r.differentList} total={r.different} tone="text-amber-300" />
          <FileList
            title={`${n(r.extra, 'item', 'items')} on the copy that the original no longer has`}
            items={r.extraList}
            total={r.extra}
            tone="text-amber-300"
          />
          <FileList title={n(r.errorCount, 'problem reading', 'problems reading')} items={r.errors} total={r.errorCount} tone="text-red-300" />
          <FileList title="Files compared" items={r.sampleList} total={r.sampled} tone="text-slate-400" />
        </>
      )}
    </div>
  )
}
