import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, Pencil, Play, Plus, Trash2 } from 'lucide-react'
import { api, type CopyJob, type CopyJobInput, type Side } from '../api'
import { formatBytes, formatDate } from '../lib/format'
import PathPicker from './PathPicker'
import BackupCheck from './BackupCheck'
import { Button, Field, IconButton, Input, LoadError, Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'
import { Cards, Chip } from './Choice'
import { locale, tr, trServer, trn } from '../lib/i18n'

const DAYS = [tr('Sun'), tr('Mon'), tr('Tue'), tr('Wed'), tr('Thu'), tr('Fri'), tr('Sat')]
const where = (disk: string, p: string) => (p ? `${disk}/${p}` : disk)
const hhmm = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`

function schedule(j: CopyJobInput) {
  const days = j.days === 127 ? tr('Every day') : j.days === 62 ? tr('Weekdays') : j.days === 65 ? tr('Weekends') : DAYS.filter((_, i) => j.days & (1 << i)).join(', ')
  return tr('{days} at {time}', { days, time: hhmm(j.atMinute) })
}

const statusText: Record<CopyJob['lastStatus'], [string, string]> = {
  '': [tr('Not run yet'), 'text-faint'],
  running: [tr('Running…'), 'text-accent'],
  ok: [tr('Done'), 'text-good'],
  partial: [tr('Done with problems'), 'text-warn'],
  failed: [tr('Failed'), 'text-bad'],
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
        <p className="min-w-60 flex-1 text-read text-faint">
          {tr('Keep a folder copied to another disk, at the times you choose. Only new and changed files are copied. Nothing is lost on the copy: older versions, and files a mirror removes, go to that disk’s trash. Every week each copy is also checked against the original (with alert email set up, you get a report).')}
        </p>
        <Button variant="primary" onClick={() => setEditing('new')}>
          <Plus className="h-4 w-4" /> {tr('New scheduled copy')}
        </Button>
      </div>
      {q.data?.length === 0 && <p className="rounded-card xl:[column-span:all] border border-dashed border-edge p-6 text-center text-faint">{tr('No scheduled copies yet.')}</p>}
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
    <section className={cx('rounded-card border border-lift bg-raised p-4', !job.enabled && 'opacity-60')}>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h2 className="min-w-0 flex-1 truncate font-semibold">{job.name}</h2>
        {!job.enabled && <span className="rounded-mark bg-lift px-2 py-0.5 text-side text-faint">{tr('paused')}</span>}
        <span className="rounded-mark bg-lift px-2 py-0.5 text-side text-soft">{job.mode === 'mirror' ? tr('Mirror') : tr('Copy')}</span>
        <IconButton label={tr('Run now')} disabled={job.running} onClick={() => act(() => api.runCopyJob(job.id), tr('Started: see Activity for progress'))}>
          <Play className="h-4 w-4" />
        </IconButton>
        <IconButton label={tr('Edit')} onClick={onEdit}>
          <Pencil className="h-4 w-4" />
        </IconButton>
        <IconButton
          label={tr('Delete')}
          onClick={async () => {
            const ok = await dialogs.confirm({ title: tr('Delete “{name}”?', { name: job.name }), message: tr('The schedule is removed. Files already copied stay where they are.'), confirm: tr('Delete'), danger: true })
            if (ok) act(() => api.deleteCopyJob(job.id), tr('Scheduled copy deleted'))
          }}
        >
          <Trash2 className="h-4 w-4" />
        </IconButton>
      </div>
      <p className="mb-2 flex flex-wrap items-center gap-2 text-read">
        <span className="break-all">{where(job.srcDisk, job.srcPath)}</span>
        <ArrowRight className="h-4 w-4 shrink-0 text-faint" />
        <span className="break-all">{where(job.dstDisk, job.dstPath)}</span>
      </p>
      <p className="text-side text-faint">
        {schedule(job)}
        {job.enabled && job.nextRun && tr(' · next {date}', { date: formatDate(job.nextRun) })}
        {job.verify && tr(' · checks every copy')}
      </p>
      <div className="mt-3 rounded-control bg-ground px-3 py-2 text-read">
        <span className={tone}>{label}</span>
        {job.lastStart && <span className="text-faint"> · {formatDate(job.lastEnd ?? job.lastStart)}</span>}
        {r && !job.running && job.lastStatus !== '' && (
          <p className="mt-1 text-side text-faint">
            {tr('{copied} new, {updated} changed{mode}, {same} already up to date · {size} copied', { copied: r.copied, updated: r.updated, mode: job.mode === 'mirror' && tr(', {removed} removed', { removed: r.removed }), same: r.same.toLocaleString(locale), size: formatBytes(r.bytes) })}
          </p>
        )}
        {r?.note && <p className="mt-1 text-side text-warn">{trServer(r.note)}</p>}
        {!job.running && r?.errors && r.errors.length > 0 && (
          <details className="mt-1 text-side text-bad">
            <summary className="cursor-pointer">
              {r.errorCount} {trn(r.errorCount, 'problem', 'problems')}
            </summary>
            <ul className="mt-1 space-y-0.5 break-all">
              {r.errors.map((e, i) => (
                <li key={i}>{trServer(e)}</li>
              ))}
              {r.errorCount > r.errors.length && <li>{tr('…and {errorCount} more', { errorCount: r.errorCount - r.errors.length })}</li>}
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
      toast(job ? tr('Saved') : tr('Scheduled: {x}', { x: schedule(f).toLowerCase() }))
      qc.invalidateQueries({ queryKey: ['copy-jobs'] })
      onClose()
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  const pathButton = (side: 'src' | 'dst', disk: string, path: string) => (
    <button type="button" onClick={() => setPicking(side)} className="field w-full text-left">
      {disk ? <span className="break-all">{where(disk, path)}</span> : <span className="text-faint">{tr('Choose a folder…')}</span>}
    </button>
  )

  return (
    <Modal title={job ? tr('Edit “{name}”', { name: job.name }) : tr('New scheduled copy')} onClose={onClose} dirty={JSON.stringify(f) !== JSON.stringify(before)} wide>
      <form onSubmit={save} className="space-y-4">
        <Field label={tr('Name')}>
          <Input value={f.name} onChange={(e) => set({ name: e.target.value })} placeholder={tr('Family photos to the backup disk')} autoFocus required />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <span className="mb-1 block text-read text-faint">{tr('Copy this folder')}</span>
            {pathButton('src', f.srcDisk, f.srcPath)}
          </div>
          <div>
            <span className="mb-1 block text-read text-faint">{tr('Into this folder')}</span>
            {pathButton('dst', f.dstDisk, f.dstPath)}
          </div>
        </div>
        <Cards
          label={tr('Mode')}
          value={f.mode}
          onChange={(mode) => set({ mode })}
          options={[
            ['copy', tr('Copy'), tr('Adds new files and updates changed ones. Files deleted from the original stay in the copy.')],
            ['mirror', tr('Mirror'), tr('Also removes from the copy what was deleted from the original (into that disk’s trash).')],
          ]}
        />
        <div className="flex flex-wrap items-end gap-4">
          <Field label={tr('At')}>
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
            <span className="mb-1 block text-read text-faint">{tr('On')}</span>
            <div className="flex flex-wrap gap-1">
              {DAYS.map((d, i) => (
                <Chip key={d} on={!!(f.days & (1 << i))} onClick={() => set({ days: f.days ^ (1 << i) })}>
                  {d}
                </Chip>
              ))}
            </div>
          </div>
        </div>
        <label className="flex items-start gap-2 text-read">
          <input type="checkbox" checked={f.verify} onChange={(e) => set({ verify: e.target.checked })}  />
          <span>
            {tr('Check every copied file by reading it back')}
            <span className="block text-side text-faint">{tr('Safer on old or failing disks; copying takes about twice as long.')}</span>
          </span>
        </label>
        {job && (
          <label className="flex items-center gap-2 text-read">
            <input type="checkbox" checked={f.enabled} onChange={(e) => set({ enabled: e.target.checked })}  />
            {tr('Run on schedule (untick to pause)')}
          </label>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!ready}>
            {job ? tr('Save') : tr('Create')}
          </Button>
        </div>
      </form>
      {picking && (
        <PathPicker
          title={picking === 'src' ? tr('Folder to copy') : tr('Where the copy goes')}
          mode="folder"
          initial={picking === 'src' ? (f.srcDisk ? { disk: f.srcDisk, path: f.srcPath } : undefined) : f.dstDisk ? { disk: f.dstDisk, path: f.dstPath } : undefined}
          onClose={() => setPicking(null)}
          onPick={(s: Side) => {
            if (picking === 'src') set({ srcDisk: s.disk, srcPath: s.path, name: f.name || (s.path.split('/').pop() || s.disk) + ' ' + tr('backup') })
            else set({ dstDisk: s.disk, dstPath: s.path })
            setPicking(null)
          }}
        />
      )}
    </Modal>
  )
}
