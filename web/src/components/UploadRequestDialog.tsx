import { useState } from 'react'
import { copyText } from '../lib/clipboard'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Lock, Mail, Trash2, X } from 'lucide-react'
import { EmailOption, useLinkEmail } from './LinkEmail'
import { api, sharingApi, type UploadRequest, type User } from '../api'
import { formatBytes, formatDate } from '../lib/format'
import { expiryText, requestUseText } from '../lib/links'
import { CopyButton, EXPIRY, privateOnly } from './ShareDialog'
import { Button, Field, IconButton, Input, Modal, Spinner, cx, errorText, useToast } from './ui'

export const requestUrl = (r: UploadRequest) => r.url ?? `${window.location.origin}/u/${r.token}`

export const requestOn = (r: UploadRequest) => !r.revoked && !r.expired

const MB = 1024 * 1024
const GB = 1024 * MB
const FILE_LIMITS: [number, string][] = [
  [0, 'Any size'],
  [10 * MB, '10 MB'],
  [100 * MB, '100 MB'],
  [GB, '1 GB'],
  [10 * GB, '10 GB'],
]
const TOTAL_LIMITS: [number, string][] = [
  [0, 'No limit'],
  [100 * MB, '100 MB'],
  [GB, '1 GB'],
  [10 * GB, '10 GB'],
  [50 * GB, '50 GB'],
]

function Pills<T extends string | number>({ label, value, options, onChange }: { label: string; value: T; options: [T, string][]; onChange: (v: T) => void }) {
  return (
    <fieldset>
      <legend className="mb-1.5 text-sm text-slate-300">{label}</legend>
      <div className="flex flex-wrap gap-2">
        {options.map(([v, l]) => (
          <button
            key={String(v)}
            type="button"
            aria-pressed={value === v}
            onClick={() => onChange(v)}
            className={cx('rounded-full border px-3 py-1.5 text-sm', value === v ? 'border-sky-500 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-300')}
          >
            {l}
          </button>
        ))}
      </div>
    </fieldset>
  )
}

// Request files…: a link for people without an account to upload into a
// folder, without seeing what is in it.
export default function UploadRequestDialog({ disk, path, name, onClose }: { disk: string; path: string; name: string; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const existing = useQuery({ queryKey: ['upload-requests', disk, path], queryFn: () => sharingApi.uploadRequests({ disk, path }), staleTime: 0 })
  const limits = useQuery<User>({ queryKey: ['me'], queryFn: api.me }).data?.limits
  const maxDays = limits?.linkMaxDays ?? 0
  const needPassword = limits?.linkPassword ?? false
  const expiry = EXPIRY.filter(([d]) => !maxDays || (d > 0 && d <= maxDays))
  if (maxDays && !expiry.some(([d]) => d === maxDays)) expiry.push([maxDays, `${maxDays} days`])
  const [days, setDays] = useState(maxDays && maxDays < 7 ? maxDays : 7)
  const [label, setLabel] = useState('')
  const [maxFile, setMaxFile] = useState(0)
  const [maxBytes, setMaxBytes] = useState(0)
  const [nameMode, setNameMode] = useState<'folder' | 'prefix'>('folder')
  const [usePassword, setUsePassword] = useState(false)
  const [password, setPassword] = useState('')
  const [notify, setNotify] = useState(false)
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<UploadRequest | null>(null)

  const create = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      const r = await sharingApi.createUploadRequest({
        disk,
        path,
        label: label.trim() || undefined,
        expiresDays: days,
        maxFile,
        maxBytes,
        nameMode,
        notify,
        password: usePassword || needPassword ? password : undefined,
      })
      setCreated(r)
      qc.invalidateQueries({ queryKey: ['upload-requests'] })
      copyText(requestUrl(r))
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  const others = (existing.data ?? []).filter((r) => r.id !== created?.id)

  return (
    <Modal title={`Request files into “${name}”`} onClose={onClose}>
      {created ? (
        <div className="space-y-3">
          <p className="text-sm text-slate-300">
            Anyone with this link can upload files into this folder{created.hasPassword ? ' after entering the password' : ''}. They can’t see what is in it,
            and nothing is ever replaced: a name already used gets a number. {expiryText(created.expiresAt)}.
          </p>
          {privateOnly(created) && (
            <p className="rounded-lg border border-amber-700/60 bg-amber-950/40 p-3 text-sm text-amber-200">
              This link uses the address you’re on ({window.location.host}), which only works on your own network or tailnet. To ask anyone, ask an admin to
              set <code className="font-mono">BROWSY_SHARE_URL</code> to Browsy’s public address.
            </p>
          )}
          <Input readOnly value={requestUrl(created)} onFocus={(e) => e.currentTarget.select()} aria-label="Upload link" className="font-mono text-sm" />
          <div className="flex justify-end gap-2">
            <CopyButton text={requestUrl(created)} />
            <Button variant="primary" onClick={onClose}>
              Done
            </Button>
          </div>
        </div>
      ) : limits && !limits.shareLinks ? (
        <p className="text-sm text-slate-400">Links are turned off for you. Ask an admin if you need one.</p>
      ) : (
        <form onSubmit={create} className="space-y-4">
          <p className="text-sm text-slate-400">
            Make a link for people without a Browsy account to send you files. They only see the title and can’t see or change what is already here. Files
            count toward your space.
          </p>
          <div className="two space-y-4">
            <div className="space-y-4">
              <Field label="Title they see">
                <Input value={label} onChange={(e) => setLabel(e.target.value)} placeholder={name} maxLength={100} />
              </Field>
              <Pills label="Link works for" value={days} options={expiry} onChange={setDays} />
              {maxDays > 0 && <p className="-mt-2 text-xs text-slate-500">Your links can last at most {maxDays} days.</p>}
              <Pills label="Largest file" value={maxFile} options={FILE_LIMITS} onChange={setMaxFile} />
              <Pills label="All files together" value={maxBytes} options={TOTAL_LIMITS} onChange={setMaxBytes} />
            </div>
            <div className="space-y-4">
              <fieldset>
                <legend className="mb-1.5 text-sm text-slate-300">When they give their name</legend>
                <div className="space-y-1.5 text-sm">
                  <label className="flex items-center gap-2">
                    <input type="radio" name="nameMode" checked={nameMode === 'folder'} onChange={() => setNameMode('folder')} /> Put their files in a folder with their name
                  </label>
                  <label className="flex items-center gap-2">
                    <input type="radio" name="nameMode" checked={nameMode === 'prefix'} onChange={() => setNameMode('prefix')} /> Put their name in front of each file’s name
                  </label>
                </div>
              </fieldset>
              {needPassword ? (
                <p className="text-xs text-slate-500">Your links need a password.</p>
              ) : (
                <label className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={usePassword} onChange={(e) => setUsePassword(e.target.checked)} /> Require a password
                </label>
              )}
              {(usePassword || needPassword) && (
                <Field label="Password for the link">
                  <Input type="text" value={password} onChange={(e) => setPassword(e.target.value)} minLength={8} required autoComplete="off" placeholder="At least 8 characters" />
                </Field>
              )}
              <EmailOption checked={notify} onChange={setNotify} what="Email me when files are uploaded" />
            </div>
          </div>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" busy={busy}>
              Create link
            </Button>
          </div>
        </form>
      )}

      {existing.isLoading ? (
        <Spinner className="mt-4" />
      ) : (
        others.length > 0 && (
          <div className="mt-5 border-t border-slate-800 pt-4">
            <h3 className="mb-2 text-sm font-medium text-slate-300">Upload links to this folder</h3>
            <ul className="space-y-3">
              {others.map((r) => (
                <li key={r.id}>
                  <RequestSummary r={r} />
                  <RequestActions r={r} compact />
                </li>
              ))}
            </ul>
          </div>
        )
      )}
    </Modal>
  )
}

export function RequestSummary({ r }: { r: UploadRequest }) {
  const on = requestOn(r)
  return (
    <div className="min-w-0 text-sm">
      <p className={cx('truncate', !on && 'text-slate-500')}>
        {r.hasPassword && <Lock className="mr-1 inline h-3.5 w-3.5" aria-label="Password" />}
        {r.notify && <Mail className="mr-1 inline h-3.5 w-3.5" aria-label="Emails you" />}
        {r.label || r.name}
        {r.revoked && <span className="ml-1 text-amber-300">· Turned off</span>}
      </p>
      <p className={cx('text-xs', r.expired ? 'text-amber-300' : 'text-slate-500')}>
        {expiryText(r.expiresAt, r.expired)}
        {r.maxFile > 0 && ` · files up to ${formatBytes(r.maxFile)}`}
        {r.maxBytes > 0 && ` · ${formatBytes(r.maxBytes)} in all`}
      </p>
      <p className="text-xs text-slate-500">{requestUseText(r)}</p>
    </div>
  )
}

// Copy, turn off or on, extend, emails and delete, for one upload link.
export function RequestActions({ r, compact, onDelete }: { r: UploadRequest; compact?: boolean; onDelete?: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const email = useLinkEmail()
  const [showOpen, setShowOpen] = useState(false)
  const update = async (b: Parameters<typeof sharingApi.updateUploadRequest>[1]) => {
    await sharingApi.updateUploadRequest(r.id, b).catch((e) => toast(errorText(e), 'error'))
    qc.invalidateQueries({ queryKey: ['upload-requests'] })
  }
  return (
    <>
      <div className={cx('flex flex-wrap items-center gap-1', compact && 'mt-1')}>
        {requestOn(r) && <CopyButton text={requestUrl(r)} label="Copy" />}
        <Button variant="ghost" onClick={() => update({ revoked: !r.revoked })}>
          {r.revoked ? 'Turn on' : 'Turn off'}
        </Button>
        {r.expired && (
          <Button variant="ghost" onClick={() => update({ expiresDays: 7 })}>
            Extend 7 days
          </Button>
        )}
        {(r.notify || email.data?.canEmail) && (
          <Button variant="ghost" onClick={() => update({ notify: !r.notify })}>
            {r.notify ? 'Stop emails' : 'Email me'}
          </Button>
        )}
        {r.open > 0 && (
          <Button variant="ghost" aria-expanded={showOpen} onClick={() => setShowOpen(!showOpen)}>
            {r.open} unfinished
          </Button>
        )}
        {onDelete && (
          <IconButton label="Delete upload link" onClick={onDelete}>
            <Trash2 className="h-4 w-4 text-red-400" />
          </IconButton>
        )}
      </div>
      {showOpen && r.open > 0 && <OpenUploads r={r} />}
    </>
  )
}

// Uploads through the link that haven't finished: they count toward the
// link's limit until they finish, are cancelled, or stay idle for hours.
function OpenUploads({ r }: { r: UploadRequest }) {
  const qc = useQueryClient()
  const toast = useToast()
  const list = useQuery({ queryKey: ['upload-requests', 'open', r.id], queryFn: () => sharingApi.requestUploads(r.id), staleTime: 0 })
  const cancel = async (upload: string) => {
    await sharingApi.cancelRequestUpload(r.id, upload).catch((e) => toast(errorText(e), 'error'))
    qc.invalidateQueries({ queryKey: ['upload-requests'] })
  }
  if (list.isLoading) return <Spinner className="mt-2" />
  const items = list.data ?? []
  return (
    <div className="mt-2 rounded-lg border border-slate-800 p-2 text-sm">
      <p className="mb-1 text-xs text-slate-500">Unfinished uploads. Cancel the ones nobody is sending any more.</p>
      <ul className="divide-y divide-slate-800">
        {items.map((u) => (
          <li key={u.id} className="flex items-center gap-2 py-1">
            <div className="min-w-0 flex-1">
              <p className="truncate">{u.name}</p>
              <p className="text-xs text-slate-500">
                {formatBytes(u.received)} of {formatBytes(u.size)} · last sent {formatDate(u.activeAt)}
              </p>
            </div>
            <IconButton label={`Cancel ${u.name}`} onClick={() => cancel(u.id)}>
              <X className="h-4 w-4" />
            </IconButton>
          </li>
        ))}
      </ul>
      {items.length > 1 && (
        <Button variant="ghost" onClick={() => cancel('all')}>
          Cancel all
        </Button>
      )}
    </div>
  )
}
