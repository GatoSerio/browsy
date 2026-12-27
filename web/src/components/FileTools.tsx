import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeftRight, Download, ExternalLink, Fingerprint, History, RotateCcw } from 'lucide-react'
import { api, rawUrl, versionUrl, type FileVersion } from '../api'
import { diffLines } from '../lib/diff'
import TextDiffView from './TextDiffView'
import { formatBytes, formatDate, joinPath, kindLabel, kindOf } from '../lib/format'
import { Button, Field, IconButton, Input, Modal, Spinner, errorText, useDialogs, useToast } from './ui'
import { CopyButton } from './ShareDialog'
import { Cards } from './Choice'
import { count } from '../lib/counts'
import { locale, tr } from '../lib/i18n'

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
      toast(tr('Compressing to “{name}”… see Activity for progress', { name: r.name }))
      onStarted()
      onClose()
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title={names.length === 1 ? tr('Compress “{names}”', { names: names[0] }) : tr('Compress {n} items', { n: names.length })} onClose={onClose}>
      <form onSubmit={submit} className="space-y-4">
        <Field label={tr('Archive name')}>
          <div className="flex items-center gap-2">
            <Input value={name} onChange={(e) => setName(e.target.value)} autoFocus required />
            <span className="shrink-0 text-read text-faint">.{format}</span>
          </div>
        </Field>
        <Cards
          label={tr('Format')}
          value={format}
          onChange={setFormat}
          options={[
            ['zip', 'Zip', tr('Opens anywhere (Windows, Mac, phones)')],
            ['tar.gz', 'tar.gz', tr('Keeps Linux file details; usual on servers')],
          ]}
        />
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!name.trim()}>
            {tr('Compress')}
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
    <Modal title={tr('Properties')} onClose={onClose}>
      {q.isLoading && <Spinner className="mx-auto h-6 w-6" />}
      {q.isError && <p className="text-bad">{errorText(q.error)}</p>}
      {s && (
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-read">
          <dt className="text-faint">{tr('Name')}</dt>
          <dd className="break-all">{s.name}</dd>
          <dt className="text-faint">{tr('Type')}</dt>
          <dd>
            {s.archive ? tr('{name} archive', { name: s.archive.name.toUpperCase() }) : kindLabel[kindOf(s.name, s.isDir)]}
            {s.isLink && tr(' (link)')}
          </dd>
          <dt className="text-faint">{tr('Size')}</dt>
          <dd>
            {s.counted === false ? (
              <span className="text-faint">{tr('Not counted: some folders inside are closed to you.')}</span>
            ) : (
              <>
                {formatBytes(s.size)} <span className="text-faint">{tr('({size} bytes)', { size: s.size.toLocaleString(locale) })}</span>
              </>
            )}
            {s.isDir && s.complete === false && <span className="block text-side text-warn">{tr('At least: the folder is too big to count in time.')}</span>}
          </dd>
          {s.isDir && s.counted !== false && (
            <>
              <dt className="text-faint">{tr('Contains')}</dt>
              <dd>
                {`${count(s.files ?? 0, 'file')}, ${count(s.dirs ?? 0, 'folder')}`}
              </dd>
            </>
          )}
          <dt className="text-faint">{tr('Modified')}</dt>
          <dd>{formatDate(s.mtime)}</dd>
          <dt className="text-faint">{tr('Location')}</dt>
          <dd className="break-all">{joinPath(disk, dir) || disk}</dd>
          {!s.isDir && (
            <>
              <dt className="text-faint">{tr('SHA-256')}</dt>
              <dd className="min-w-0">
                {sum.state === 'idle' && (
                  <Button onClick={checksum}>
                    <Fingerprint className="h-4 w-4" /> {tr('Calculate')}
                  </Button>
                )}
                {sum.state === 'busy' && (
                  <span className="flex items-center gap-2 text-faint">
                    <Spinner className="h-4 w-4" /> {tr('Reading {size}…', { size: formatBytes(s.size) })}
                  </span>
                )}
                {sum.state === 'done' && (
                  <span className="flex items-center gap-2">
                    <code className="min-w-0 flex-1 break-all font-mono text-side">{sum.value}</code>
                    <CopyButton text={sum.value!} label={tr('Copy')} />
                  </span>
                )}
                {sum.state === 'error' && <span className="text-bad">{sum.value}</span>}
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
      title: tr('Restore this version?'),
      message: tr('“{name}” goes back to how it was before {when}. The current file is kept as a version, so you can undo this.', { name, when }),
      confirm: tr('Restore'),
    })
    if (!ok) return
    try {
      await api.restoreVersion(disk, path, id)
      toast(tr('Restored {name}', { name }))
      qc.invalidateQueries({ queryKey: ['versions', disk, path] })
      qc.invalidateQueries({ queryKey: ['list', disk, dir] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  return (
    <Modal title={tr('Versions of {name}', { name })} onClose={onClose} wide>
      <p className="-mt-2 mb-4 text-side text-faint">
        {tr('Kept when a save replaces the file (the editor, the network drive, the sync apps), for 30 days, the last 20. Files over 1 GB aren’t kept.')}
      </p>
      {q.isLoading && <Spinner className="mx-auto h-6 w-6" />}
      {q.isError && <p className="text-bad">{errorText(q.error)}</p>}
      {q.data && q.data.length === 0 && (
        <p className="flex items-center gap-2 py-6 text-read text-faint">
          <History className="h-5 w-5" /> {tr('No older versions yet.')}
        </p>
      )}
      {q.data && q.data.length > 0 && kindOf(name) === 'text' && <CompareVersions disk={disk} path={path} versions={q.data} />}
      {q.data && q.data.length > 0 && (
        <ul className="divide-y divide-lift rounded-control bg-lift/50">
          {q.data.map((v) => {
            const when = formatDate(v.created)
            return (
              <li key={v.id} className="flex items-center gap-2 px-3 py-2">
                <span className="min-w-0 flex-1">
                  <span className="block text-read">{tr('Replaced {when}', { when })}</span>
                  <span className="block truncate text-side text-faint">
                    {v.by ? tr('by {by} · ', { by: v.by }) : ''}
                    {tr('{size} · last changed {date}', { size: formatBytes(v.size), date: formatDate(v.mtime) })}
                  </span>
                </span>
                <a href={versionUrl(disk, path, v.id)} target="_blank" rel="noreferrer" aria-label={tr('Open')} title={tr('Open')} className="rounded-control p-2 text-soft hover:bg-lift">
                  <ExternalLink className="h-4 w-4" />
                </a>
                <a href={versionUrl(disk, path, v.id, true)} aria-label={tr('Download')} title={tr('Download')} className="rounded-control p-2 text-soft hover:bg-lift">
                  <Download className="h-4 w-4" />
                </a>
                {canWrite && (
                  <IconButton label={tr('Restore')} onClick={() => restore(v.id, when)}>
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
    if (id === 'current') return tr('Now')
    const v = versions.find((x) => x.id === id)
    return v ? tr('Before {date}', { date: formatDate(v.created) }) : id
  }
  const sizeOf = (id: string) => versions.find((x) => x.id === id)?.size ?? 0
  const diff = useQuery({
    queryKey: ['version-diff', disk, path, shown?.a, shown?.b],
    enabled: !!shown,
    staleTime: Infinity,
    queryFn: async () => {
      const get = async (id: string) => {
        const res = await fetch(id === 'current' ? rawUrl(disk, path) : versionUrl(disk, path, id))
        if (!res.ok) throw new Error(tr('Could not read the file'))
        return (await res.text()).replace(/\r\n/g, '\n').split('\n')
      }
      const [ta, tb] = await Promise.all([get(shown!.a), get(shown!.b)])
      return diffLines(ta, tb)
    },
  })
  const options = [{ id: 'current', text: tr('Now (the current file)') }, ...versions.map((v) => ({ id: v.id, text: tr('Before {date}{x}', { date: formatDate(v.created), x: v.by ? ` (${v.by})` : '' }) }))]
  const tooBig = (shown && (sizeOf(shown.a) > DIFF_LIMIT || sizeOf(shown.b) > DIFF_LIMIT)) || false
  const select = (value: string, set: (v: string) => void, aria: string) => (
    <select aria-label={aria} value={value} onChange={(e) => set(e.target.value)} className="field min-w-0 flex-1">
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
        {select(a, setA, tr('Compare this version'))}
        <ArrowLeftRight className="h-4 w-4 shrink-0 text-faint" />
        {select(b, setB, tr('with this one'))}
        <Button onClick={() => setShown({ a, b })} disabled={a === b}>
          {tr('Compare')}
        </Button>
      </div>
      {shown &&
        (tooBig ? (
          <p className="text-read text-faint">{tr('These versions are too large to compare line by line.')}</p>
        ) : diff.isLoading ? (
          <Spinner />
        ) : diff.isError ? (
          <p className="text-read text-bad">{errorText(diff.error)}</p>
        ) : !diff.data ? (
          <p className="text-read text-faint">{tr('They differ in too many lines to show.')}</p>
        ) : diff.data.every((l) => l.op === ' ') ? (
          <p className="text-read text-faint">{tr('These two are the same.')}</p>
        ) : (
          <TextDiffView lines={diff.data} before={label(shown.a)} after={label(shown.b)} />
        ))}
    </section>
  )
}
