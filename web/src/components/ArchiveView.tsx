import { useEffect, useMemo, useRef, useState } from 'react'
import { openLayer } from '../lib/layers'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft, Download, FolderOutput, X } from 'lucide-react'
import { api, archiveEntryUrl, type ArchiveEntry } from '../api'
import { formatBytes, formatShortDate, kindOf } from '../lib/format'
import FileIcon from './FileIcon'
import { Button, IconButton, Spinner, cx, errorText, useToast } from './ui'
import { Zoom } from './Zoom'
import { count } from '../lib/counts'
import { tr } from '../lib/i18n'

// Looks inside an archive: browse its folders, preview or download a file,
// and extract everything or a selection (to a new folder next to it).
export default function ArchiveView({ disk, path, canWrite, onExtracted }: { disk: string; path: string; canWrite: boolean; onExtracted?: () => void }) {
  const q = useQuery({ queryKey: ['archive', disk, path], queryFn: () => api.archiveList(disk, path), retry: false })
  const [dir, setDir] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [viewing, setViewing] = useState<ArchiveEntry | null>(null)
  const [busy, setBusy] = useState(false)
  const toast = useToast()

  // Children of the current folder, folders first.
  const children = useMemo(() => {
    const all = q.data?.entries ?? []
    const prefix = dir ? dir + '/' : ''
    return all
      .filter((e) => e.name.startsWith(prefix) && !e.name.slice(prefix.length).includes('/') && e.name !== dir)
      .sort((a, b) => (a.isDir === b.isDir ? a.name.localeCompare(b.name, undefined, { numeric: true }) : a.isDir ? -1 : 1))
  }, [q.data, dir])

  useEffect(() => setSelected(new Set()), [dir])

  const extract = async (entries: string[]) => {
    setBusy(true)
    try {
      const r = await api.archiveExtract(disk, path, entries)
      toast(tr('Extracting to “{folder}”… see Activity for progress', { folder: r.folder }))
      setSelected(new Set())
      onExtracted?.()
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy(false)
    }
  }

  if (q.isLoading)
    return (
      <div className="flex flex-col items-center gap-3 text-faint">
        <Spinner className="h-8 w-8" />
        <p className="text-read">{tr('Reading the archive…')}</p>
      </div>
    )
  if (q.isError) return <p className="p-6 text-center text-bad">{errorText(q.error)}</p>
  const data = q.data!
  const name = (e: ArchiveEntry) => e.name.slice(e.name.lastIndexOf('/') + 1)

  return (
    <div className="flex h-full w-full flex-col bg-ground">
      <div className="flex flex-wrap items-center gap-2 border-b border-lift px-3 py-2 text-read">
        {dir && (
          <IconButton label={tr('Up')} onClick={() => setDir(dir.includes('/') ? dir.slice(0, dir.lastIndexOf('/')) : '')}>
            <ArrowLeft className="h-5 w-5" />
          </IconButton>
        )}
        <div className="min-w-0 flex-1">
          <p className="truncate font-medium">{dir || tr('Archive contents')}</p>
          <p className="text-side text-faint">
            {`${data.format.name.toUpperCase()} · ${count(data.files, 'file')}`}
            {data.totalSize > 0 && tr(' · {size} unpacked', { size: formatBytes(data.totalSize) })}
            {data.truncated && tr(' · only the first entries are shown')}
          </p>
        </div>
        {canWrite && (
          <Button variant="primary" busy={busy} onClick={() => extract(selected.size ? [...selected] : [])}>
            <FolderOutput className="h-4 w-4" /> {selected.size ? tr('Extract {size} selected', { size: selected.size }) : tr('Extract all')}
          </Button>
        )}
      </div>
      <ul className="min-h-0 flex-1 divide-y divide-raised overflow-auto pb-[env(safe-area-inset-bottom)]">
        {children.length === 0 && <li className="p-6 text-center text-faint">{tr('Empty folder')}</li>}
        {children.map((e) => (
          <li key={e.name} className="flex items-center gap-2 px-2 hover:bg-raised">
            {canWrite && (
              <input
                type="checkbox"
                aria-label={tr('Select {x}', { x: name(e) })}
               checked={selected.has(e.name)}
                onChange={() =>
                  setSelected((s) => {
                    const n = new Set(s)
                    if (n.has(e.name)) n.delete(e.name)
                    else n.add(e.name)
                    return n
                  })
                }
                className="h-5 w-5 shrink-0 accent-accent"
              />
            )}
            <button onClick={() => (e.isDir ? setDir(e.name) : setViewing(e))} className="flex min-w-0 flex-1 items-center gap-3 py-2.5 text-left">
              <FileIcon kind={kindOf(e.name, e.isDir)} className="h-8 w-8 shrink-0" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-read">{name(e)}</span>
                <span className="block text-side text-faint">
                  {e.isDir ? tr('Folder') : e.size >= 0 ? formatBytes(e.size) : tr('Size unknown')}
                  {e.mtime && !e.mtime.startsWith('0001') && ` · ${formatShortDate(e.mtime)}`}
                </span>
              </span>
            </button>
            {!e.isDir && (
              <a href={archiveEntryUrl(disk, path, e.name, true)} aria-label={tr('Download {x}', { x: name(e) })} className="rounded-control p-2.5 text-soft hover:bg-lift">
                <Download className="h-5 w-5" />
              </a>
            )}
          </li>
        ))}
      </ul>
      {viewing && <EntryViewer disk={disk} path={path} entry={viewing} onClose={() => setViewing(null)} />}
    </div>
  )
}

// A file from inside the archive: shown if the browser can, else downloaded.
function EntryViewer({ disk, path, entry, onClose }: { disk: string; path: string; entry: ArchiveEntry; onClose: () => void }) {
  const url = archiveEntryUrl(disk, path, entry.name)
  const kind = kindOf(entry.name)
  const name = entry.name.slice(entry.name.lastIndexOf('/') + 1)
  const [text, setText] = useState<string | null>(null)
  const close = useRef(onClose)
  close.current = onClose
  // The keys of the archive behind (Escape, Delete) wait until this closes.
  useEffect(() => {
    const layer = openLayer()
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || !layer.isTop()) return
      e.stopPropagation()
      close.current()
    }
    window.addEventListener('keydown', onKey, true)
    return () => {
      window.removeEventListener('keydown', onKey, true)
      layer.close()
    }
  }, [])
  useEffect(() => {
    if (kind !== 'text') return
    const ctl = new AbortController()
    fetch(url, { signal: ctl.signal })
      .then((r) => r.text())
      .then((t) => setText(t.slice(0, 512 * 1024)))
      .catch(() => {})
    return () => ctl.abort()
  }, [url, kind])

  let body: React.ReactNode
  if (kind === 'image') body = <Zoom><img src={url} alt={name} className="max-h-full max-w-full object-contain" /></Zoom>
  else if (kind === 'video') body = <video src={url} controls autoPlay className="max-h-full max-w-full" />
  else if (kind === 'audio') body = <audio src={url} controls autoPlay />
  else if (kind === 'text')
    body = text === null ? <Spinner className="h-8 w-8" /> : <pre className="h-full w-full overflow-auto whitespace-pre-wrap break-words p-4 font-mono text-side text-soft sm:text-read">{text}</pre>
  else
    body = (
      <div className="flex flex-col items-center gap-4 p-6 text-center">
        <FileIcon kind={kind} className="h-20 w-20" />
        <p className="text-soft">{tr('No preview for this kind of file.')}</p>
        <a href={archiveEntryUrl(disk, path, entry.name, true)} className="rounded-control bg-main px-4 py-2 text-white">
          {tr('Download')} {entry.size >= 0 && `(${formatBytes(entry.size)})`}
        </a>
      </div>
    )

  return (
    <div role="dialog" aria-label={tr('Preview of {name}', { name })} className="enter-fade keep-dark fixed inset-0 z-[60] flex flex-col bg-black text-ink">
      <header className="flex items-center gap-1 px-2 pt-[env(safe-area-inset-top)]">
        <IconButton label={tr('Back to the archive')} onClick={onClose}>
          <X className="h-5 w-5" />
        </IconButton>
        <p className="min-w-0 flex-1 truncate px-1 text-read font-medium">{name}</p>
        <a href={archiveEntryUrl(disk, path, entry.name, true)} aria-label={tr('Download')} className="rounded-control p-2.5 hover:bg-lift">
          <Download className="h-5 w-5" />
        </a>
      </header>
      <div className={cx('flex min-h-0 flex-1 items-center justify-center', kind === 'text' && 'items-stretch')}>{body}</div>
    </div>
  )
}
