import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, Pencil, Play, Plus, Trash2 } from 'lucide-react'
import { api, type CopyJob, type CopyJobInput, type Side } from '../api'
import { formatBytes, formatDate } from '../lib/format'
import PathPicker from './PathPicker'
import BackupCheck from './BackupCheck'
import { Button, Field, IconButton, Input, LoadError, Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'

const DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
const where = (disk: string, p: string) => (p ? `${disk}/${p}` : disk)
const hhmm = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`

function schedule(j: CopyJobInput) {
  const days = j.days === 127 ? 'Every day' : j.days === 62 ? 'Weekdays' : j.days === 65 ? 'Weekends' : DAYS.filter((_, i) => j.days & (1 << i)).join(', ')
  return `${days} at ${hhmm(j.atMinute)}`
}

const statusText: Record<CopyJob['lastStatus'], [string, string]> = {
  '': ['Not run yet', 'text-slate-400'],
  running: ['Running…', 'text-sky-300'],
  ok: ['Done', 'text-emerald-300'],
  partial: ['Done with problems', 'text-amber-300'],
  failed: ['Failed', 'text-red-400'],
}

// Admin: folders kept copied to another disk on a schedule (backups).
export default function CopyJobs() {
  const q = useQuery({ queryKey: ['copy-jobs'], queryFn: api.copyJobs, refetchInterval: (q) => (q.state.data?.some((j) => j.running || j.checking) ? 2000 : 30_000) })
  const [editing, setEditing] = useState<CopyJob | 'new' | null>(null)
  if (q.isLoading) return <Spinner className="m-8" />
  if (!q.data) return <LoadError query={q} />
  return (
    <div className="mx-auto max-w-4xl space-y-3 p-4 xl:max-w-none xl:columns-2 xl:gap-4 xl:space-y-0 xl:px-6 min-[1800px]:columns-3 xl:[&>*]:mb-4 xl:[&>*]:break-inside-avoid">
      <div className="flex flex-wrap items-center gap-3 xl:[column-span:all]">
        <p className="min-w-0 flex-1 text-sm text-slate-400">
          Keep a folder copied to another disk, at the times you choose. Only new and changed files are copied. Nothing is lost on the copy: older versions, and files a
          mirror removes, go to that disk’s trash. Every week each copy is also checked against the original (with alert email set up, you get a report).
        </p>
        <Button variant="primary" onClick={() => setEditing('new')}>
          <Plus className="h-4 w-4" /> New scheduled copy
        </Button>
      </div>
      {q.data?.length === 0 && <p className="rounded-xl xl:[column-span:all] border border-dashed border-slate-700 p-6 text-center text-slate-400">No scheduled copies yet.</p>}
      {q.data?.map((j) => (
        <JobCard key={j.id} job={j} onEdit={() => setEditing(j)} />
      ))}
      {editing && <JobForm job={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </div>
  )
}

function JobCard({ job, onEdit }: { job: CopyJob; onEdit: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const r = job.lastReport
  const [label, tone] = statusText[job.running ? 'running' : job.lastStatus]
  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn()
      toast(ok)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['copy-jobs'] })
  }
  return (
    <section className={cx('rounded-xl border border-slate-800 bg-slate-900 p-4', !job.enabled && 'opacity-60')}>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h2 className="min-w-0 flex-1 truncate font-semibold">{job.name}</h2>
        {!job.enabled && <span className="rounded bg-slate-800 px-2 py-0.5 text-xs text-slate-400">paused</span>}
        <span className="rounded bg-slate-800 px-2 py-0.5 text-xs text-slate-300">{job.mode === 'mirror' ? 'Mirror' : 'Copy'}</span>
        <IconButton label="Run now" disabled={job.running} onClick={() => act(() => api.runCopyJob(job.id), 'Started: see Activity for progress')}>
          <Play className="h-4 w-4" />
        </IconButton>
        <IconButton label="Edit" onClick={onEdit}>
          <Pencil className="h-4 w-4" />
        </IconButton>
        <IconButton
          label="Delete"
          onClick={async () => {
            const ok = await dialogs.confirm({ title: `Delete “${job.name}”?`, message: 'The schedule is removed. Files already copied stay where they are.', confirm: 'Delete', danger: true })
            if (ok) act(() => api.deleteCopyJob(job.id), 'Scheduled copy deleted')
          }}
        >
          <Trash2 className="h-4 w-4" />
        </IconButton>
      </div>
      <p className="mb-2 flex flex-wrap items-center gap-2 text-sm">
        <span className="break-all">{where(job.srcDisk, job.srcPath)}</span>
        <ArrowRight className="h-4 w-4 shrink-0 text-slate-500" />
        <span className="break-all">{where(job.dstDisk, job.dstPath)}</span>
      </p>
      <p className="text-xs text-slate-400">
        {schedule(job)}
        {job.enabled && job.nextRun && ` · next ${formatDate(job.nextRun)}`}
        {job.verify && ' · checks every copy'}
      </p>
      <div className="mt-3 rounded-lg bg-slate-950 px-3 py-2 text-sm">
        <span className={tone}>{label}</span>
        {job.lastStart && <span className="text-slate-500"> · {formatDate(job.lastEnd ?? job.lastStart)}</span>}
        {r && !job.running && job.lastStatus !== '' && (
          <p className="mt-1 text-xs text-slate-400">
            {r.copied} new, {r.updated} changed{job.mode === 'mirror' && `, ${r.removed} removed`}, {r.same.toLocaleString()} already up to date · {formatBytes(r.bytes)} copied
          </p>
        )}
        {r?.note && <p className="mt-1 text-xs text-amber-300">{r.note}</p>}
        {!job.running && r?.errors && r.errors.length > 0 && (
          <details className="mt-1 text-xs text-red-300">
            <summary className="cursor-pointer">
              {r.errorCount} {r.errorCount === 1 ? 'problem' : 'problems'}
            </summary>
            <ul className="mt-1 space-y-0.5 break-all">
              {r.errors.map((e, i) => (
                <li key={i}>{e}</li>
              ))}
              {r.errorCount > r.errors.length && <li>…and {r.errorCount - r.errors.length} more</li>}
            </ul>
          </details>
        )}
      </div>
      <BackupCheck job={job} />
    </section>
  )
}

function JobForm({ job, onClose }: { job: CopyJob | null; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const [f, setF] = useState<CopyJobInput>(
    job ?? { name: '', srcDisk: '', srcPath: '', dstDisk: '', dstPath: '', mode: 'copy', atMinute: 180, days: 127, verify: false, enabled: true },
  )
  const [before] = useState(f)
  const [picking, setPicking] = useState<'src' | 'dst' | null>(null)
  const [busy, setBusy] = useState(false)
  const set = (p: Partial<CopyJobInput>) => setF((x) => ({ ...x, ...p }))
  const ready = f.name.trim() && f.srcDisk && f.dstDisk && f.days > 0

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      if (job) await api.updateCopyJob(job.id, f)
      else await api.createCopyJob(f)
      toast(job ? 'Saved' : `Scheduled: ${schedule(f).toLowerCase()}`)
      qc.invalidateQueries({ queryKey: ['copy-jobs'] })
      onClose()
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  const pathButton = (side: 'src' | 'dst', disk: string, path: string) => (
    <button type="button" onClick={() => setPicking(side)} className="w-full rounded-lg border border-slate-700 px-3 py-2 text-left text-sm hover:border-slate-500">
      {disk ? <span className="break-all">{where(disk, path)}</span> : <span className="text-slate-500">Choose a folder…</span>}
    </button>
  )

  return (
    <Modal title={job ? `Edit “${job.name}”` : 'New scheduled copy'} onClose={onClose} dirty={JSON.stringify(f) !== JSON.stringify(before)} wide>
      <form onSubmit={save} className="space-y-4">
        <Field label="Name">
          <Input value={f.name} onChange={(e) => set({ name: e.target.value })} placeholder="Family photos to the backup disk" autoFocus required />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <span className="mb-1 block text-sm text-slate-400">Copy this folder</span>
            {pathButton('src', f.srcDisk, f.srcPath)}
          </div>
          <div>
            <span className="mb-1 block text-sm text-slate-400">Into this folder</span>
            {pathButton('dst', f.dstDisk, f.dstPath)}
          </div>
        </div>
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Mode">
          {(
            [
              ['copy', 'Copy', 'Adds new files and updates changed ones. Files deleted from the original stay in the copy.'],
              ['mirror', 'Mirror', 'Also removes from the copy what was deleted from the original (into that disk’s trash).'],
            ] as const
          ).map(([m, label, hint]) => (
            <button
              type="button"
              key={m}
              role="radio"
              aria-checked={f.mode === m}
              onClick={() => set({ mode: m })}
              className={cx('rounded-lg border p-3 text-left', f.mode === m ? 'border-sky-500 bg-sky-500/10' : 'border-slate-700 hover:border-slate-500')}
            >
              <div className="font-medium">{label}</div>
              <div className="text-xs text-slate-400">{hint}</div>
            </button>
          ))}
        </div>
        <div className="flex flex-wrap items-end gap-4">
          <Field label="At">
            <Input
              type="time"
              value={hhmm(f.atMinute)}
              onChange={(e) => {
                const [h, m] = e.target.value.split(':').map(Number)
                if (!isNaN(h) && !isNaN(m)) set({ atMinute: h * 60 + m })
              }}
              className="w-32"
            />
          </Field>
          <div>
            <span className="mb-1 block text-sm text-slate-400">On</span>
            <div className="flex gap-1">
              {DAYS.map((d, i) => (
                <button
                  type="button"
                  key={d}
                  aria-pressed={!!(f.days & (1 << i))}
                  onClick={() => set({ days: f.days ^ (1 << i) })}
                  className={cx('h-9 w-10 rounded-lg border text-xs', f.days & (1 << i) ? 'border-sky-500 bg-sky-950 text-slate-50' : 'border-slate-700 text-slate-400')}
                >
                  {d}
                </button>
              ))}
            </div>
          </div>
        </div>
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" checked={f.verify} onChange={(e) => set({ verify: e.target.checked })} className="mt-0.5 h-4 w-4 accent-sky-500" />
          <span>
            Check every copied file by reading it back
            <span className="block text-xs text-slate-500">Safer on old or failing disks; copying takes about twice as long.</span>
          </span>
        </label>
        {job && (
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={f.enabled} onChange={(e) => set({ enabled: e.target.checked })} className="h-4 w-4 accent-sky-500" />
            Run on schedule (untick to pause)
          </label>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!ready}>
            {job ? 'Save' : 'Create'}
          </Button>
        </div>
      </form>
      {picking && (
        <PathPicker
          title={picking === 'src' ? 'Folder to copy' : 'Where the copy goes'}
          mode="folder"
          initial={picking === 'src' ? (f.srcDisk ? { disk: f.srcDisk, path: f.srcPath } : undefined) : f.dstDisk ? { disk: f.dstDisk, path: f.dstPath } : undefined}
          onClose={() => setPicking(null)}
          onPick={(s: Side) => {
            if (picking === 'src') set({ srcDisk: s.disk, srcPath: s.path, name: f.name || (s.path.split('/').pop() || s.disk) + ' backup' })
            else set({ dstDisk: s.disk, dstPath: s.path })
            setPicking(null)
          }}
        />
      )}
    </Modal>
  )
}
