import { CircleAlert, CircleCheck, CircleX, RotateCw, Upload as UploadIcon, X } from 'lucide-react'
import { api, type Job } from '../api'
import { useActivity, type UploadTask } from '../lib/activity'
import { formatBytes } from '../lib/format'
import { Button, IconButton, Modal, Spinner } from './ui'

export default function ActivityPanel({ onClose }: { onClose: () => void }) {
  const { jobs, uploads, cancelUpload, retryUpload, clearFinished } = useActivity()
  const active = uploads.filter((u) => u.status === 'queued' || u.status === 'uploading')
  const finishedUploads = uploads.filter((u) => !(u.status === 'queued' || u.status === 'uploading'))
  const failed = uploads.filter((u) => u.status === 'failed')
  const empty = uploads.length === 0 && jobs.length === 0

  return (
    <Modal title="Activity" onClose={onClose} wide>
      {empty && <p className="py-6 text-center text-sm text-slate-400">Nothing happening right now.</p>}
      {jobs.length > 0 && (
        <section className="mb-4">
          <h3 className="mb-2 text-xs font-medium uppercase tracking-wide text-slate-500">Operations</h3>
          <ul className="space-y-2">
            {jobs.map((j) => (
              <JobRow key={j.id} job={j} />
            ))}
          </ul>
        </section>
      )}
      {uploads.length > 0 && (
        <section>
          <h3 className="mb-2 text-xs font-medium uppercase tracking-wide text-slate-500">
            Uploads {active.length > 0 && `· ${active.length} remaining`}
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
          {failed.length > 1 && <Button onClick={() => failed.forEach((u) => retryUpload(u.key))}>Retry {failed.length} failed</Button>}
          <Button onClick={clearFinished}>Clear finished</Button>
        </div>
      )}
    </Modal>
  )
}

function StatusIcon({ status }: { status: string }) {
  if (status === 'done') return <CircleCheck className="h-5 w-5 shrink-0 text-emerald-400" />
  if (status === 'failed') return <CircleAlert className="h-5 w-5 shrink-0 text-red-400" />
  if (status === 'cancelled' || status === 'skipped') return <CircleX className="h-5 w-5 shrink-0 text-slate-500" />
  if (status === 'queued') return <UploadIcon className="h-5 w-5 shrink-0 text-slate-500" />
  return <Spinner className="shrink-0 text-sky-400" />
}

function Bar({ done, total }: { done: number; total: number }) {
  const pct = total > 0 ? Math.min(100, (done / total) * 100) : 0
  return (
    <div className="mt-1 h-1.5 overflow-hidden rounded bg-slate-800">
      <div className="h-full bg-sky-500 transition-[width]" style={{ width: `${pct}%` }} />
    </div>
  )
}

function JobRow({ job }: { job: Job }) {
  const live = job.status === 'queued' || job.status === 'running'
  return (
    <li className="flex items-start gap-3 rounded-lg bg-slate-950 p-3">
      <StatusIcon status={job.status} />
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm">{job.title}</p>
        <p className="text-xs text-slate-400">
          {job.status === 'failed'
            ? job.error
            : job.bytesTotal > 0
              ? `${formatBytes(job.bytesDone)} of ${formatBytes(job.bytesTotal)} · ${job.filesDone}/${job.filesTotal} files`
              : job.status}
        </p>
        {live && <Bar done={job.bytesTotal ? job.bytesDone : job.filesDone} total={job.bytesTotal || job.filesTotal} />}
      </div>
      {live && (
        <IconButton label="Cancel" onClick={() => api.cancelJob(job.id)}>
          <X className="h-4 w-4" />
        </IconButton>
      )}
    </li>
  )
}

function UploadRow({ task, onCancel, onRetry }: { task: UploadTask; onCancel: () => void; onRetry: () => void }) {
  const live = task.status === 'queued' || task.status === 'uploading'
  return (
    <li className="flex items-start gap-3 rounded-lg bg-slate-950 p-3">
      <StatusIcon status={task.status} />
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm">{task.name}</p>
        <p className="truncate text-xs text-slate-400">
          {task.status === 'failed'
            ? task.error
            : task.status === 'skipped'
              ? 'skipped, already exists'
              : `${formatBytes(task.sent)} of ${formatBytes(task.file.size)} → ${task.disk}/${task.dir}`}
        </p>
        {task.status === 'uploading' && <Bar done={task.sent} total={task.file.size} />}
      </div>
      {live && (
        <IconButton label="Cancel upload" onClick={onCancel}>
          <X className="h-4 w-4" />
        </IconButton>
      )}
      {task.status === 'failed' && (
        <IconButton label="Try again" onClick={onRetry}>
          <RotateCw className="h-4 w-4" />
        </IconButton>
      )}
    </li>
  )
}
