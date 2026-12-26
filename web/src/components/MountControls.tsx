import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Lock, LockOpen, Plug, Unplug } from 'lucide-react'
import { api, ApiError, type MountDisk, type MountMode } from '../api'
import { formatBytes } from '../lib/format'
import { Button, Input, Modal, cx, errorText, useToast } from './ui'
import { CopyButton } from './ShareDialog'

type Action = MountMode | 'unmount'

const VERB: Record<Action, string> = { ro: 'Mount read-only', rw: 'Mount writable', unmount: 'Unmount' }

function stateText(d: MountDisk) {
  if (d.other) return `Something else is mounted at this disk’s folder (${d.other}); Browsy leaves it alone.`
  if (d.mounted) return d.mode === 'ro' ? 'Mounted read-only: nobody can change files on it.' : 'Mounted writable.'
  if (d.present) return d.wanted === 'off' ? 'Plugged in, not mounted. Safe to unplug.' : 'Plugged in, not mounted.'
  return 'Not plugged in.'
}

// Mount, switch and unmount one disk through browsy-mounter (admins only).
// Shows nothing when the helper isn't installed or doesn't manage this disk.
export default function MountControls({ disk }: { disk: string }) {
  const q = useQuery({ queryKey: ['mounts'], queryFn: api.mounts, refetchInterval: 10_000 })
  const [confirm, setConfirm] = useState<Action | null>(null)
  const d = q.data?.disks?.find((x) => x.name === disk)
  if (!q.data?.available) return null
  if (q.data.error) return <p className="mx-4 mt-3 rounded-lg border border-amber-700/60 bg-amber-950/40 p-3 text-sm text-amber-200">Mount helper: {q.data.error}</p>
  if (!d) return null

  const canRW = d.modes.includes('rw') && !d.noRW
  const actions: { a: Action; label: string; icon: React.ReactNode; primary?: boolean }[] = []
  if (!d.other && d.present) {
    if (!d.mounted) {
      actions.push({ a: 'ro', label: 'Mount read-only', icon: <Lock className="h-4 w-4" />, primary: true })
      if (canRW) actions.push({ a: 'rw', label: 'Mount writable', icon: <LockOpen className="h-4 w-4" /> })
    } else {
      if (d.mode === 'ro' && canRW) actions.push({ a: 'rw', label: 'Make writable', icon: <LockOpen className="h-4 w-4" /> })
      if (d.mode === 'rw') actions.push({ a: 'ro', label: 'Make read-only', icon: <Lock className="h-4 w-4" /> })
      actions.push({ a: 'unmount', label: 'Unmount', icon: <Unplug className="h-4 w-4" /> })
    }
  }

  return (
    <section className="mx-4 mt-3 rounded-xl border border-slate-800 bg-slate-900 p-4">
      <div className="flex flex-wrap items-center gap-3">
        <Plug className={cx('h-5 w-5 shrink-0', d.mounted ? 'text-emerald-400' : 'text-slate-500')} aria-hidden />
        <div className="min-w-0 flex-1">
          <p className="text-sm text-slate-200">{stateText(d)}</p>
          {d.fs && <p className="text-xs text-slate-500">{d.fs.toUpperCase()}{d.noRW && ` · ${d.noRW}`}</p>}
          {d.problem && <p className="mt-1 text-xs text-amber-300">Automatic mount failed: {d.problem}</p>}
        </div>
        <div className="flex flex-wrap gap-2">
          {actions.map((x) => (
            <Button key={x.a} variant={x.primary ? 'primary' : 'default'} onClick={() => setConfirm(x.a)}>
              {x.icon} {x.label}
            </Button>
          ))}
        </div>
      </div>
      {confirm && <ConfirmMount disk={d} action={confirm} onClose={() => setConfirm(null)} />}
    </section>
  )
}

function ConfirmMount({ disk, action, onClose }: { disk: MountDisk; action: Action; onClose: () => void }) {
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<{ msg: string; users?: string[] } | null>(null)
  const qc = useQueryClient()
  const toast = useToast()
  const switching = disk.mounted && action !== 'unmount'
  const title = switching ? (action === 'rw' ? 'Make writable' : 'Make read-only') : VERB[action]

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.mountAction(disk.name, action, password)
      await Promise.all(['mounts', 'disks', 'health', 'list'].map((k) => qc.invalidateQueries({ queryKey: [k] })))
      toast(action === 'unmount' ? `${disk.name} unmounted: safe to unplug` : `${disk.name} is ${action === 'ro' ? 'read-only' : 'writable'}`)
      onClose()
    } catch (err) {
      const users = err instanceof ApiError && Array.isArray(err.data.busy) ? (err.data.busy as string[]) : undefined
      setError({ msg: errorText(err), users })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={`${title}: ${disk.name}`} onClose={onClose}>
      <form onSubmit={submit} className="space-y-4">
        <p className="text-sm text-slate-300">
          {action === 'unmount'
            ? 'The disk disappears from Browsy until it is mounted again. Uploads and copies to it must have finished.'
            : action === 'rw'
              ? 'Everyone with write access to this disk will be able to change and delete files on it.'
              : 'Nobody will be able to change files on it, whatever their access.'}
        </p>
        <Input type="password" autoFocus autoComplete="current-password" placeholder="Your password" aria-label="Your password" value={password} onChange={(e) => setPassword(e.target.value)} />
        {error && (
          <div className="rounded-lg border border-red-800/60 bg-red-950/40 p-3 text-sm text-red-200" role="alert">
            <p>{error.msg}</p>
            {error.users && (
              <>
                <ul className="mt-2 list-disc space-y-0.5 pl-5 font-mono text-xs">
                  {error.users.map((u) => (
                    <li key={u}>{u}</li>
                  ))}
                </ul>
                <p className="mt-2 text-xs text-red-300">Close what’s using it (a copy, a sync, a terminal open in a folder on it) and try again.</p>
              </>
            )}
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!password}>
            {title}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

// USB disks plugged in that the helper doesn't manage yet, with the line to
// add to its config. Browsy never edits that file itself.
export function UnknownDisks() {
  const q = useQuery({ queryKey: ['mounts'], queryFn: api.mounts, refetchInterval: 10_000 })
  const list = q.data?.unknown ?? []
  if (!q.data?.available || list.length === 0) return null
  return (
    <section className="mb-6 rounded-xl border border-slate-800 bg-slate-900 p-4">
      <h2 className="text-sm font-medium text-slate-200">Plugged in, not set up</h2>
      <p className="mt-1 text-xs text-slate-400">
        To manage one from Browsy, add its line to <code className="font-mono">/etc/browsy-mounter.conf</code> on the server and restart the helper (
        <code className="font-mono">sudo systemctl restart browsy-mounter</code>).
      </p>
      <ul className="mt-3 divide-y divide-slate-800">
        {list.map((u) => (
          <li key={u.uuid} className="flex flex-wrap items-center gap-2 py-2">
            <div className="min-w-0 flex-1">
              <p className="text-sm">
                {u.label || u.device} <span className="text-xs text-slate-500">· {u.fs.toUpperCase()} · {formatBytes(u.size)}{u.mountedAt && ` · now mounted at ${u.mountedAt}`}</span>
              </p>
              <code className="block truncate font-mono text-xs text-slate-400">{u.line}</code>
            </div>
            <CopyButton text={u.line} label="Copy line" />
          </li>
        ))}
      </ul>
    </section>
  )
}
