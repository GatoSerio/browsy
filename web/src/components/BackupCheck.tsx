import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ShieldCheck } from 'lucide-react'
import { api, type CopyCheck, type CopyJob } from '../api'
import { formatBytes, formatDate } from '../lib/format'
import { Button, cx, errorText, useToast } from './ui'
import { locale, tr, trServer, trn } from '../lib/i18n'
import { count } from '../lib/counts'

const STATUS: Record<CopyCheck['status'], [string, string]> = {
  running: [tr('Checking…'), 'text-accent'],
  ok: [tr('The copy matches'), 'text-good'],
  problems: [tr('The copy doesn’t match'), 'text-warn'],
  unavailable: [tr('Couldn’t check'), 'text-warn'],
  failed: [tr('The check failed'), 'text-bad'],
}


function FileList({ title, items, total, tone }: { title: string; items?: string[]; total: number; tone: string }) {
  if (total === 0) return null
  return (
    <details className={cx('mt-1 text-side', tone)}>
      <summary className="cursor-pointer">{title}</summary>
      <ul className="mt-1 space-y-0.5 break-all text-soft">
        {(items ?? []).map((f) => (
          <li key={f}>{trServer(f)}</li>
        ))}
        {total > (items?.length ?? 0) && <li>{tr('…and {total} more', { total: (total - (items?.length ?? 0)).toLocaleString(locale) })}</li>}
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
      toast(tr('Checking the copy: see Activity for progress'))
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setStarting(false)
      qc.invalidateQueries({ queryKey: ['copy-jobs'] })
    }
  }
  const [label, tone] = c?.status ? STATUS[c.status] : [tr('Not checked yet'), 'text-faint']
  return (
    <div className="mt-2 rounded-control bg-ground px-3 py-2 text-read">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <ShieldCheck className="h-4 w-4 shrink-0 text-faint" aria-hidden />
        <span className="min-w-0 flex-1">
          <span className="text-faint">{tr('Backup check:')} </span>
          <span className={tone}>{label}</span>
          {c?.finishedAt && !job.checking && (
            <span className="text-faint">
              {' '}
              · {formatDate(c.finishedAt)}
              {c.scheduled && tr(' (weekly)')}
            </span>
          )}
        </span>
        <Button variant="ghost" small className="-my-1" onClick={start} busy={starting} disabled={job.checking || job.running}>
          {tr('Check now')}
        </Button>
      </div>
      {r && (
        <>
          {c?.status !== 'unavailable' && c?.status !== 'failed' && (
            <p className="mt-1 text-side text-faint">
              {r.sourceFiles === 0
                ? tr('The folder that is copied is empty.')
                : tr('{present} of {sourceFiles} found on the copy. {sampled} ({size}) compared byte for byte.', { present: count(r.present, 'file'), sourceFiles: r.sourceFiles.toLocaleString(locale), sampled: count(r.sampled, 'file'), size: formatBytes(r.sampleBytes) })}
              {r.missing + r.different + r.extra > 0 &&
                ` ${[r.missing && tr('{missing} missing', { missing: r.missing.toLocaleString(locale) }), r.different && tr('{different} different', { different: r.different.toLocaleString(locale) }), r.extra && tr('{extra} extra', { extra: r.extra.toLocaleString(locale) })].filter(Boolean).join(', ')}.`}
            </p>
          )}
          {r.newSince > 0 && <p className="mt-1 text-side text-faint">{tr('{newSince} changed since the last copy; the next copy takes them.', { newSince: count(r.newSince, 'file') })}</p>}
          {r.note && <p className="mt-1 text-side text-warn">{trServer(r.note)}</p>}
          <FileList title={tr('{missing} missing on the copy', { missing: count(r.missing, 'file') })} items={r.missingList} total={r.missing} tone="text-warn" />
          <FileList title={trn(r.different, '{n} file differs', '{n} files differ')} items={r.differentList} total={r.different} tone="text-warn" />
          <FileList
            title={tr('{extra} on the copy that the original no longer has', { extra: count(r.extra, 'item') })}
            items={r.extraList}
            total={r.extra}
            tone="text-warn"
          />
          <FileList title={trn(r.errorCount, '{n} problem reading', '{n} problems reading')} items={r.errors} total={r.errorCount} tone="text-bad" />
          <FileList title={tr('Files compared')} items={r.sampleList} total={r.sampled} tone="text-faint" />
        </>
      )}
    </div>
  )
}
