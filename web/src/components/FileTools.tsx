import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeftRight, Download, ExternalLink, Fingerprint, History, RotateCcw } from 'lucide-react'
import { api, rawUrl, versionUrl, type FileVersion } from '../api'
import { diffLines } from '../lib/diff'
import TextDiffView from './TextDiffView'
import { formatBytes, formatDate, joinPath, kindLabel, kindOf } from '../lib/format'
import { Button, Field, IconButton, Input, Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'
import { CopyButton } from './ShareDialog'

// Compress a selection into a zip or tar.gz in the same folder.
export function CompressDialog({ disk, dir, names, onClose, onStarted }: { disk: string; dir: string; names: string[]; onClose: () => void; onStarted: () => void }) {
  const [format, setFormat] = useState<'zip' | 'tar.gz'>('zip')
  const [name, setName] = useState(names.length === 1 ? names[0].replace(/\.[^./]+$/, '') : dir.split('/').pop() || disk)
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      const r = await api.archiveCreate(disk, dir, names, format, name.trim())
      toast(`Compressing to “${r.name}”… see Activity for progress`)
      onStarted()
      onClose()
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title={names.length === 1 ? `Compress “${names[0]}”` : `Compress ${names.length} items`} onClose={onClose}>
      <form onSubmit={submit} className="space-y-4">
        <Field label="Archive name">
          <div className="flex items-center gap-2">
            <Input value={name} onChange={(e) => setName(e.target.value)} autoFocus required />
            <span className="shrink-0 text-sm text-slate-400">.{format}</span>
          </div>
        </Field>
        <div className="grid grid-cols-2 gap-2" role="radiogroup" aria-label="Format">
          {(
            [
              ['zip', 'Zip', 'Opens anywhere (Windows, Mac, phones)'],
              ['tar.gz', 'tar.gz', 'Keeps Linux file details; usual on servers'],
            ] as const
          ).map(([f, label, hint]) => (
            <button
              type="button"
              key={f}
              role="radio"
              aria-checked={format === f}
              onClick={() => setFormat(f)}
              className={cx('rounded-lg border p-3 text-left', format === f ? 'border-sky-500 bg-sky-500/10' : 'border-slate-700 hover:border-slate-500')}
            >
              <div className="font-medium">{label}</div>
              <div className="text-xs text-slate-400">{hint}</div>
            </button>
          ))}
        </div>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!name.trim()}>
            Compress
          </Button>
        </div>
      </form>
    </Modal>
  )
}

// Details of a file or folder, with an on-demand SHA-256 (to check a copy or a download).
export function PropertiesDialog({ disk, dir, name, onClose }: { disk: string; dir: string; name: string; onClose: () => void }) {
  const path = joinPath(dir, name)
  const q = useQuery({ queryKey: ['stat', disk, path], queryFn: () => api.stat(disk, path) })
  const [sum, setSum] = useState<{ state: 'idle' | 'busy' | 'done' | 'error'; value?: string }>({ state: 'idle' })
  const ctl = useRef<AbortController | null>(null)
  useEffect(() => () => ctl.current?.abort(), [])
  const s = q.data

  const checksum = async () => {
    ctl.current = new AbortController()
    setSum({ state: 'busy' })
    try {
      const r = await api.checksum(disk, path, ctl.current.signal)
      setSum({ state: 'done', value: r.sha256 })
    } catch (e) {
      if ((e as Error).name !== 'AbortError') setSum({ state: 'error', value: errorText(e) })
    }
  }

  return (
    <Modal title="Properties" onClose={onClose}>
      {q.isLoading && <Spinner className="mx-auto h-6 w-6" />}
      {q.isError && <p className="text-red-400">{errorText(q.error)}</p>}
      {s && (
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
          <dt className="text-slate-400">Name</dt>
          <dd className="break-all">{s.name}</dd>
          <dt className="text-slate-400">Type</dt>
          <dd>
            {s.archive ? `${s.archive.name.toUpperCase()} archive` : kindLabel[kindOf(s.name, s.isDir)]}
            {s.isLink && ' (link)'}
          </dd>
          <dt className="text-slate-400">Size</dt>
          <dd>
            {s.counted === false ? (
              <span className="text-slate-400">Not counted: some folders inside are closed to you.</span>
            ) : (
              <>
                {formatBytes(s.size)} <span className="text-slate-500">({s.size.toLocaleString()} bytes)</span>
              </>
            )}
            {s.isDir && s.complete === false && <span className="block text-xs text-amber-300">At least: the folder is too big to count in time.</span>}
          </dd>
          {s.isDir && s.counted !== false && (
            <>
              <dt className="text-slate-400">Contains</dt>
              <dd>
                {(s.files ?? 0).toLocaleString()} files, {(s.dirs ?? 0).toLocaleString()} folders
              </dd>
            </>
          )}
          <dt className="text-slate-400">Modified</dt>
          <dd>{formatDate(s.mtime)}</dd>
          <dt className="text-slate-400">Location</dt>
          <dd className="break-all">{joinPath(disk, dir) || disk}</dd>
          {!s.isDir && (
            <>
              <dt className="text-slate-400">SHA-256</dt>
              <dd className="min-w-0">
                {sum.state === 'idle' && (
                  <Button onClick={checksum}>
                    <Fingerprint className="h-4 w-4" /> Calculate
                  </Button>
                )}
                {sum.state === 'busy' && (
                  <span className="flex items-center gap-2 text-slate-400">
                    <Spinner className="h-4 w-4" /> Reading {formatBytes(s.size)}…
                  </span>
                )}
                {sum.state === 'done' && (
                  <span className="flex items-center gap-2">
                    <code className="min-w-0 flex-1 break-all font-mono text-xs">{sum.value}</code>
                    <CopyButton text={sum.value!} label="Copy" />
                  </span>
                )}
                {sum.state === 'error' && <span className="text-red-400">{sum.value}</span>}
              </dd>
            </>
          )}
        </dl>
      )}
    </Modal>
  )
}

// Older versions of a file: open, download or restore one.
export function VersionsDialog({ disk, dir, name, canWrite, onClose }: { disk: string; dir: string; name: string; canWrite: boolean; onClose: () => void }) {
  const path = joinPath(dir, name)
  const q = useQuery({ queryKey: ['versions', disk, path], queryFn: () => api.versions(disk, path) })
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const restore = async (id: string, when: string) => {
    const ok = await dialogs.confirm({
      title: 'Restore this version?',
      message: `“${name}” goes back to how it was before ${when}. The current file is kept as a version, so you can undo this.`,
      confirm: 'Restore',
    })
    if (!ok) return
    try {
      await api.restoreVersion(disk, path, id)
      toast(`Restored ${name}`)
      qc.invalidateQueries({ queryKey: ['versions', disk, path] })
      qc.invalidateQueries({ queryKey: ['list', disk, dir] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  return (
    <Modal title={`Versions of ${name}`} onClose={onClose} wide>
      <p className="-mt-2 mb-4 text-xs text-slate-500">
        Kept when a save replaces the file (the editor, the network drive, the sync apps), for 30 days, the last 20. Files over 1 GB aren’t kept.
      </p>
      {q.isLoading && <Spinner className="mx-auto h-6 w-6" />}
      {q.isError && <p className="text-red-400">{errorText(q.error)}</p>}
      {q.data && q.data.length === 0 && (
        <p className="flex items-center gap-2 py-6 text-sm text-slate-400">
          <History className="h-5 w-5" /> No older versions yet.
        </p>
      )}
      {q.data && q.data.length > 0 && kindOf(name) === 'text' && <CompareVersions disk={disk} path={path} versions={q.data} />}
      {q.data && q.data.length > 0 && (
        <ul className="divide-y divide-slate-800 rounded-lg border border-slate-800">
          {q.data.map((v) => {
            const when = formatDate(v.created)
            return (
              <li key={v.id} className="flex items-center gap-2 px-3 py-2">
                <span className="min-w-0 flex-1">
                  <span className="block text-sm">Replaced {when}</span>
                  <span className="block truncate text-xs text-slate-500">
                    {v.by ? `by ${v.by} · ` : ''}
                    {formatBytes(v.size)} · last changed {formatDate(v.mtime)}
                  </span>
                </span>
                <a href={versionUrl(disk, path, v.id)} target="_blank" rel="noreferrer" aria-label="Open" title="Open" className="rounded-lg p-2 text-slate-300 hover:bg-slate-800">
                  <ExternalLink className="h-4 w-4" />
                </a>
                <a href={versionUrl(disk, path, v.id, true)} aria-label="Download" title="Download" className="rounded-lg p-2 text-slate-300 hover:bg-slate-800">
                  <Download className="h-4 w-4" />
                </a>
                {canWrite && (
                  <IconButton label="Restore" onClick={() => restore(v.id, when)}>
                    <RotateCcw className="h-4 w-4" />
                  </IconButton>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </Modal>
  )
}

const DIFF_LIMIT = 2 * 1024 * 1024

// Compare two versions of a text file, or a version with the file as it is now.
function CompareVersions({ disk, path, versions }: { disk: string; path: string; versions: FileVersion[] }) {
  // Newest first; "current" is the file itself.
  const [a, setA] = useState(versions[0].id)
  const [b, setB] = useState('current')
  const [shown, setShown] = useState<{ a: string; b: string } | null>(null)
  const label = (id: string) => {
    if (id === 'current') return 'Now'
    const v = versions.find((x) => x.id === id)
    return v ? `Before ${formatDate(v.created)}` : id
  }
  const sizeOf = (id: string) => versions.find((x) => x.id === id)?.size ?? 0
  const diff = useQuery({
    queryKey: ['version-diff', disk, path, shown?.a, shown?.b],
    enabled: !!shown,
    staleTime: Infinity,
    queryFn: async () => {
      const get = async (id: string) => {
        const res = await fetch(id === 'current' ? rawUrl(disk, path) : versionUrl(disk, path, id))
        if (!res.ok) throw new Error('Could not read the file')
        return (await res.text()).replace(/\r\n/g, '\n').split('\n')
      }
      const [ta, tb] = await Promise.all([get(shown!.a), get(shown!.b)])
      return diffLines(ta, tb)
    },
  })
  const options = [{ id: 'current', text: 'Now (the current file)' }, ...versions.map((v) => ({ id: v.id, text: `Before ${formatDate(v.created)}${v.by ? ` (${v.by})` : ''}` }))]
  const tooBig = (shown && (sizeOf(shown.a) > DIFF_LIMIT || sizeOf(shown.b) > DIFF_LIMIT)) || false
  const select = (value: string, set: (v: string) => void, aria: string) => (
    <select aria-label={aria} value={value} onChange={(e) => set(e.target.value)} className="h-10 min-w-0 flex-1 rounded-lg border border-slate-700 bg-slate-900 px-2 text-sm">
      {options.map((o) => (
        <option key={o.id} value={o.id}>
          {o.text}
        </option>
      ))}
    </select>
  )
  return (
    <section className="mb-4 space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        {select(a, setA, 'Compare this version')}
        <ArrowLeftRight className="h-4 w-4 shrink-0 text-slate-500" />
        {select(b, setB, 'with this one')}
        <Button onClick={() => setShown({ a, b })} disabled={a === b}>
          Compare
        </Button>
      </div>
      {shown &&
        (tooBig ? (
          <p className="text-sm text-slate-400">These versions are too large to compare line by line.</p>
        ) : diff.isLoading ? (
          <Spinner />
        ) : diff.isError ? (
          <p className="text-sm text-red-400">{errorText(diff.error)}</p>
        ) : !diff.data ? (
          <p className="text-sm text-slate-400">They differ in too many lines to show.</p>
        ) : diff.data.every((l) => l.op === ' ') ? (
          <p className="text-sm text-slate-400">These two are the same.</p>
        ) : (
          <TextDiffView lines={diff.data} before={label(shown.a)} after={label(shown.b)} />
        ))}
    </section>
  )
}
