import { CircleAlert, CircleCheck, CircleX, RotateCw, Upload as UploadIcon, X } from 'lucide-react'
import { api, type Job } from '../api'
import { useActivity, type UploadTask } from '../lib/activity'
import { formatBytes } from '../lib/format'
import { Button, IconButton, Modal, Spinner } from './ui'
import { locale, tr, trServer } from '../lib/i18n'

export default function ActivityPanel({ onClose }: { onClose: () => void }) {
  const { jobs, uploads, cancelUpload, retryUpload, clearFinished } = useActivity()
  const active = uploads.filter((u) => u.status === 'queued' || u.status === 'uploading')
  const finishedUploads = uploads.filter((u) => !(u.status === 'queued' || u.status === 'uploading'))
  const failed = uploads.filter((u) => u.status === 'failed')
  const empty = uploads.length === 0 && jobs.length === 0

  return (
    <Modal title={tr('Activity')} onClose={onClose} wide>
      {empty && <p className="py-6 text-center text-read text-faint">{tr('Nothing happening right now.')}</p>}
      {jobs.length > 0 && (
        <section className="mb-4">
          <h3 className="mb-2 text-side font-medium text-faint">{tr('Operations')}</h3>
          <ul className="space-y-2">
            {jobs.map((j) => (
              <JobRow key={j.id} job={j} />
            ))}
          </ul>
        </section>
      )}
      {uploads.length > 0 && (
        <section>
          <h3 className="mb-2 text-side font-medium text-faint">
            {tr('Uploads')} {active.length > 0 && tr('· {n} remaining', { n: active.length })}
          </h3>
          <ul className="space-y-2">
            {[...active, ...failed, ...finishedUploads.filter((u) => u.status !== 'failed')].slice(0, 200).map((u) => (
              <UploadRow key={u.key} task={u} onCancel={() => cancelUpload(u.key)} onRetry={() => retryUpload(u.key)} />
            ))}
          </ul>
        </section>
      )}
      {!empty && (
        <div className="mt-4 flex justify-end gap-2">
          {failed.length > 1 && <Button onClick={() => failed.forEach((u) => retryUpload(u.key))}>{tr('Retry {n} failed', { n: failed.length })}</Button>}
          <Button onClick={clearFinished}>{tr('Clear finished')}</Button>
        </div>
      )}
    </Modal>
  )
}

function StatusIcon({ status }: { status: string }) {
  if (status === 'done') return <CircleCheck className="h-5 w-5 shrink-0 text-good" />
  if (status === 'failed') return <CircleAlert className="h-5 w-5 shrink-0 text-bad" />
  if (status === 'cancelled' || status === 'skipped') return <CircleX className="h-5 w-5 shrink-0 text-faint" />
  if (status === 'queued') return <UploadIcon className="h-5 w-5 shrink-0 text-faint" />
  return <Spinner className="shrink-0 text-accent" />
}

function Bar({ done, total }: { done: number; total: number }) {
  const pct = total > 0 ? Math.min(100, (done / total) * 100) : 0
  return (
    <div className="mt-1 h-1.5 overflow-hidden rounded-mark bg-lift">
      <div className="h-full bg-accent transition-[width]" style={{ width: `${pct}%` }} />
    </div>
  )
}

const STATUS: Record<Job['status'], string> = { queued: tr('Waiting its turn'), running: tr('On its way'), done: tr('Done'), failed: tr('Failed'), cancelled: tr('Stopped') }

function JobRow({ job }: { job: Job }) {
  const live = job.status === 'queued' || job.status === 'running'
  return (
    <li className="flex items-start gap-3 rounded-control bg-ground p-3">
      <StatusIcon status={job.status} />
      <div className="min-w-0 flex-1">
        <p className="truncate text-read">{trServer(job.title)}</p>
        <p className="text-side text-faint">
          {job.status === 'failed'
            ? trServer(job.error)
            : job.bytesTotal > 0
              ? tr('{size} of {size2} · {filesDone}/{filesTotal} files', { size: formatBytes(job.bytesDone), size2: formatBytes(job.bytesTotal), filesDone: job.filesDone, filesTotal: job.filesTotal })
              : live && job.filesTotal > 0
                ? tr('{n} of {of}', { n: job.filesDone.toLocaleString(locale), of: job.filesTotal.toLocaleString(locale) })
                : STATUS[job.status]}
        </p>
        {live && <Bar done={job.bytesTotal ? job.bytesDone : job.filesDone} total={job.bytesTotal || job.filesTotal} />}
      </div>
      {live && (
        <IconButton label={tr('Cancel')} onClick={() => api.cancelJob(job.id)}>
          <X className="h-4 w-4" />
        </IconButton>
      )}
    </li>
  )
}

function UploadRow({ task, onCancel, onRetry }: { task: UploadTask; onCancel: () => void; onRetry: () => void }) {
  const live = task.status === 'queued' || task.status === 'uploading'
  return (
    <li className="flex items-start gap-3 rounded-control bg-ground p-3">
      <StatusIcon status={task.status} />
      <div className="min-w-0 flex-1">
        <p className="truncate text-read">{task.name}</p>
        <p className="truncate text-side text-faint">
          {task.status === 'failed'
            ? task.error
            : task.status === 'skipped'
              ? tr('skipped, already exists')
              : tr('{size} of {size2} → {disk}/{dir}', { size: formatBytes(task.sent), size2: formatBytes(task.file.size), disk: task.disk, dir: task.dir })}
        </p>
        {task.status === 'uploading' && <Bar done={task.sent} total={task.file.size} />}
      </div>
      {live && (
        <IconButton label={tr('Cancel upload')} onClick={onCancel}>
          <X className="h-4 w-4" />
        </IconButton>
      )}
      {task.status === 'failed' && (
        <IconButton label={tr('Try again')} onClick={onRetry}>
          <RotateCw className="h-4 w-4" />
        </IconButton>
      )}
    </li>
  )
}
