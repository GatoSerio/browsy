import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Lock, LockOpen, Plug, Unplug } from 'lucide-react'
import { api, ApiError, type MountDisk, type MountMode } from '../api'
import { formatBytes } from '../lib/format'
import { Button, Input, Modal, cx, errorText, useToast } from './ui'
import { CopyButton } from './ShareDialog'
import { rich, tr, trServer } from '../lib/i18n'

type Action = MountMode | 'unmount'

const VERB: Record<Action, string> = { ro: tr('Mount read-only'), rw: tr('Mount writable'), unmount: tr('Unmount') }

function stateText(d: MountDisk) {
  if (d.other) return tr('Something else is mounted at this disk’s folder ({other}); Browsy leaves it alone.', { other: d.other })
  if (d.mounted) return d.mode === 'ro' ? tr('Mounted read-only: nobody can change files on it.') : tr('Mounted writable.')
  if (d.present) return d.wanted === 'off' ? tr('Plugged in, not mounted. Safe to unplug.') : tr('Plugged in, not mounted.')
  return tr('Not plugged in.')
}

// Mount, switch and unmount one disk through browsy-mounter (admins only).
// Shows nothing when the helper isn't installed or doesn't manage this disk.
export default function MountControls({ disk }: { disk: string }) {
  const q = useQuery({ queryKey: ['mounts'], queryFn: api.mounts, refetchInterval: 10_000 })
  const [confirm, setConfirm] = useState<Action | null>(null)
  const d = q.data?.disks?.find((x) => x.name === disk)
  if (!q.data?.available) return null
  if (q.data.error) return <p className="mx-4 mt-3 rounded-control bg-warn-wash p-3 text-read text-warn">{tr('Mount helper: {error}', { error: trServer(q.data.error) })}</p>
  if (!d) return null

  const canRW = d.modes.includes('rw') && !d.noRW
  const actions: { a: Action; label: string; icon: React.ReactNode; primary?: boolean }[] = []
  if (!d.other && d.present) {
    if (!d.mounted) {
      actions.push({ a: 'ro', label: tr('Mount read-only'), icon: <Lock className="h-4 w-4" />, primary: true })
      if (canRW) actions.push({ a: 'rw', label: tr('Mount writable'), icon: <LockOpen className="h-4 w-4" /> })
    } else {
      if (d.mode === 'ro' && canRW) actions.push({ a: 'rw', label: tr('Make writable'), icon: <LockOpen className="h-4 w-4" /> })
      if (d.mode === 'rw') actions.push({ a: 'ro', label: tr('Make read-only'), icon: <Lock className="h-4 w-4" /> })
      actions.push({ a: 'unmount', label: tr('Unmount'), icon: <Unplug className="h-4 w-4" /> })
    }
  }

  return (
    <section className="mx-4 mt-3 rounded-card bg-raised p-4">
      <div className="flex flex-wrap items-center gap-3">
        <Plug className={cx('h-5 w-5 shrink-0', d.mounted ? 'text-good' : 'text-faint')} aria-hidden />
        <div className="min-w-0 flex-1">
          <p className="text-read text-soft">{stateText(d)}</p>
          {d.fs && <p className="text-side text-faint">{d.fs.toUpperCase()}{d.noRW && ` · ${d.noRW}`}</p>}
          {d.problem && <p className="mt-1 text-side text-warn">{tr('Automatic mount failed: {problem}', { problem: d.problem })}</p>}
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
  const title = switching ? (action === 'rw' ? tr('Make writable') : tr('Make read-only')) : VERB[action]

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await api.mountAction(disk.name, action, password)
      await Promise.all(['mounts', 'disks', 'health', 'list'].map((k) => qc.invalidateQueries({ queryKey: [k] })))
      toast(action === 'unmount' ? tr('{name} unmounted: safe to unplug', { name: disk.name }) : action === 'ro' ? tr('{name} is read-only', { name: disk.name }) : tr('{name} is writable', { name: disk.name }))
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
        <p className="text-read text-soft">
          {action === 'unmount'
            ? tr('The disk disappears from Browsy until it is mounted again. Uploads and copies to it must have finished.')
            : action === 'rw'
              ? tr('Everyone with write access to this disk will be able to change and delete files on it.')
              : tr('Nobody will be able to change files on it, whatever their access.')}
        </p>
        <Input type="password" autoFocus autoComplete="current-password" placeholder={tr('Your password')} aria-label={tr('Your password')} value={password} onChange={(e) => setPassword(e.target.value)} />
        {error && (
          <div className="rounded-control bg-bad-wash p-3 text-read text-bad" role="alert">
            <p>{error.msg}</p>
            {error.users && (
              <>
                <ul className="mt-2 list-disc space-y-0.5 pl-5 font-mono text-side">
                  {error.users.map((u) => (
                    <li key={u}>{u}</li>
                  ))}
                </ul>
                <p className="mt-2 text-side text-bad">{tr('Close what’s using it (a copy, a sync, a terminal open in a folder on it) and try again.')}</p>
              </>
            )}
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {tr('Cancel')}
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
    <section className="mb-6 rounded-card bg-raised p-4">
      <h2 className="text-read font-medium text-soft">{tr('Plugged in, not set up')}</h2>
      <p className="mt-1 text-side text-faint">
        {rich('To manage one from Browsy, add its line to <code>/etc/browsy-mounter.conf</code> on the server and restart the helper (<code2>sudo systemctl restart browsy-mounter</code2>).', { code: (x) => <code className="font-mono">{x}</code>, code2: (x) => <code className="font-mono">{x}</code> })}
      </p>
      <ul className="mt-3 divide-y divide-lift">
        {list.map((u) => (
          <li key={u.uuid} className="flex flex-wrap items-center gap-2 py-2">
            <div className="min-w-0 flex-1">
              <p className="text-read">
                {u.label || u.device} <span className="text-side text-faint">· {u.fs.toUpperCase()} · {formatBytes(u.size)}{u.mountedAt && tr(' · now mounted at {mountedAt}', { mountedAt: u.mountedAt })}</span>
              </p>
              <code className="block truncate font-mono text-side text-faint">{u.line}</code>
            </div>
            <CopyButton text={u.line} label={tr('Copy line')} />
          </li>
        ))}
      </ul>
    </section>
  )
}
