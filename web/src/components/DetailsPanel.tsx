import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Download, ExternalLink, Files, Folder, Info, Link2, X } from 'lucide-react'
import { api, diskSource, rawUrl, thumbUrl, type Entry } from '../api'
import { browserImage, formatBytes, formatDate, hasThumb, joinPath, kindLabel, kindOf } from '../lib/format'
import FileIcon from './FileIcon'
import PhotoDetails from './PhotoDetails'
import { TagEditor } from './Tags'
import { Button, IconButton, Spinner } from './ui'

// Desktops: a panel beside the files, like Explorer's preview and details
// panes. It shows the one selected item (a preview and its details), a
// summary of several, or the folder itself when nothing is selected.
export default function DetailsPanel(props: {
  disk: string
  dir: string
  folderName: string
  entries: Entry[] // the whole folder, as listed
  selected: Entry[]
  onOpen: (e: Entry) => void
  onDownload: (names: string[]) => void
  onShare: (e: Entry) => void
  onProperties: (name: string) => void
  onClose: () => void
}) {
  const { disk, dir, folderName, entries, selected, onClose } = props
  return (
    <aside
      aria-label="Details"
      className="sticky top-[calc(3.5rem+env(safe-area-inset-top))] hidden h-[calc(100dvh-3.5rem-env(safe-area-inset-top)-var(--player-h,0px))] w-80 shrink-0 flex-col overflow-y-auto border-l border-slate-800 bg-slate-950 lg:flex xl:w-96"
    >
      <div className="flex h-12 shrink-0 items-center gap-2 border-b border-slate-800 pr-1 pl-4">
        <h2 className="flex-1 text-sm font-medium text-slate-300">Details</h2>
        <IconButton label="Hide details" onClick={onClose}>
          <X className="h-4 w-4" />
        </IconButton>
      </div>
      {selected.length === 1 ? (
        <One {...props} entry={selected[0]} />
      ) : selected.length > 1 ? (
        <Summary title={`${selected.length} items selected`} items={selected} />
      ) : (
        <Summary title={folderName} items={entries} folder={{ disk, dir }} hint="Click an item to see it here. Double-click opens it." />
      )}
    </aside>
  )
}

function One({ disk, dir, entry: e, onOpen, onDownload, onShare, onProperties }: Parameters<typeof DetailsPanel>[0] & { entry: Entry }) {
  const path = joinPath(dir, e.name)
  const kind = kindOf(e.name, e.isDir)
  // Created and last opened, and for a folder what is inside (counted on the server, cut short for huge ones).
  const stat = useQuery({ queryKey: ['stat', disk, path, e.mtime], queryFn: () => api.stat(disk, path), staleTime: 30_000 })
  const s = stat.data
  const rows: [string, React.ReactNode][] = [
    ['Type', kindLabel[kind] + (e.isLink ? ' (link)' : '')],
    [
      'Size',
      e.isDir ? (
        s ? (
          s.counted === false ? (
            <span className="text-slate-400">Not counted</span>
          ) : (
            `${formatBytes(s.size)}${s.complete === false ? ' or more' : ''}`
          )
        ) : stat.isLoading ? (
          <Spinner className="h-3.5 w-3.5" />
        ) : (
          '–'
        )
      ) : (
        formatBytes(e.size)
      ),
    ],
  ]
  if (e.isDir && s && s.counted !== false) rows.push(['Contains', `${(s.files ?? 0).toLocaleString()} files, ${(s.dirs ?? 0).toLocaleString()} folders`])
  rows.push(['Modified', formatDate(e.mtime)])
  if (s?.ctime) rows.push(['Changed', formatDate(s.ctime)])
  if (s?.atime) rows.push(['Opened', formatDate(s.atime)])
  rows.push(['Location', joinPath(disk, dir) || disk])

  return (
    <div className="space-y-4 p-4">
      <PreviewBox disk={disk} path={path} entry={e} kind={kind} />
      <div>
        <p className="text-sm font-medium break-all">{e.name}</p>
      </div>
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-slate-400">{k}</dt>
            <dd className="min-w-0 break-words text-slate-200">{v}</dd>
          </div>
        ))}
      </dl>
      <section aria-label="Tags and colour" className="border-t border-slate-800 pt-4">
        <TagEditor key={path} disk={disk} path={path} />
      </section>
      {kind === 'image' && <PhotoDetails url={diskSource(disk).photo(path)} className="border-t border-slate-800 pt-4" />}
      <div className="flex flex-wrap items-center gap-1">
        <Button variant="primary" className="mr-1" onClick={() => onOpen(e)}>
          {e.isDir ? <Folder className="h-4 w-4" /> : <ExternalLink className="h-4 w-4" />} Open
        </Button>
        <IconButton label="Download" onClick={() => onDownload([e.name])}>
          <Download className="h-4 w-4" />
        </IconButton>
        <IconButton label="Share" onClick={() => onShare(e)}>
          <Link2 className="h-4 w-4" />
        </IconButton>
        <IconButton label="Properties" onClick={() => onProperties(e.name)}>
          <Info className="h-4 w-4" />
        </IconButton>
      </div>
    </div>
  )
}

const TEXT_PEEK = 16 * 1024

// A quick look: pictures, the first frame or page, a player, or the start of a text file.
function PreviewBox({ disk, path, entry, kind }: { disk: string; path: string; entry: Entry; kind: ReturnType<typeof kindOf> }) {
  const [failed, setFailed] = useState(false)
  useEffect(() => setFailed(false), [disk, path])
  const box = 'flex aspect-[4/3] w-full items-center justify-center overflow-hidden rounded-lg border border-slate-800 bg-slate-900'
  const icon = (
    <div className={box}>
      <FileIcon kind={kind} className="h-16 w-16" />
    </div>
  )
  if (kind === 'text') return <TextPeek disk={disk} path={path} size={entry.size} />
  if (failed || entry.isDir) return icon
  if (kind === 'video')
    return (
      <video key={path} src={rawUrl(disk, path)} poster={thumbUrl(disk, path, 1600)} controls preload="none" className="aspect-video w-full rounded-lg bg-black" onError={() => setFailed(true)} />
    )
  if (kind === 'audio')
    return (
      <div className="space-y-2">
        <img src={thumbUrl(disk, path)} alt="" className="mx-auto max-h-48 rounded-lg" onError={(ev) => (ev.currentTarget.style.display = 'none')} />
        <audio key={path} src={rawUrl(disk, path)} controls preload="none" className="w-full" />
      </div>
    )
  if (hasThumb(kind, entry.name) || browserImage(entry.name))
    return (
      <div className={box}>
        <img key={path} src={thumbUrl(disk, path, 1600)} alt="" className="max-h-full max-w-full object-contain" onError={() => setFailed(true)} />
      </div>
    )
  return icon
}

function TextPeek({ disk, path, size }: { disk: string; path: string; size: number }) {
  const q = useQuery({
    queryKey: ['peek', disk, path, size],
    queryFn: async ({ signal }) => {
      const r = await fetch(rawUrl(disk, path), { headers: { Range: `bytes=0-${TEXT_PEEK - 1}` }, signal })
      if (!r.ok) throw new Error(String(r.status))
      const buf = await r.arrayBuffer()
      return new TextDecoder().decode(buf.slice(0, TEXT_PEEK))
    },
    staleTime: 30_000,
  })
  return (
    <pre className="max-h-80 min-h-24 overflow-hidden rounded-lg border border-slate-800 bg-slate-900 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-words text-slate-300">
      {q.isLoading ? <Spinner className="h-4 w-4" /> : q.isError ? <span className="text-slate-500">Can’t show a preview.</span> : q.data || <span className="text-slate-500">Empty file</span>}
      {q.data && size > TEXT_PEEK && <span className="block text-slate-500">…</span>}
    </pre>
  )
}

function Summary({ title, items, folder, hint }: { title: string; items: Entry[]; folder?: { disk: string; dir: string }; hint?: string }) {
  const dirs = items.filter((i) => i.isDir).length
  const files = items.length - dirs
  const bytes = items.reduce((n, i) => n + (i.isDir ? 0 : i.size), 0)
  // Up to six thumbnails of the pictures in it.
  const pics = folder ? items.filter((i) => !i.isDir && hasThumb(kindOf(i.name), i.name)).slice(0, 6) : []
  return (
    <div className="space-y-4 p-4">
      <div className="flex items-center gap-3">
        {folder ? <Folder className="h-10 w-10 shrink-0 text-sky-400" /> : <Files className="h-10 w-10 shrink-0 text-sky-400" />}
        <p className="min-w-0 flex-1 text-sm font-medium break-all">{title}</p>
      </div>
      {pics.length > 0 && folder && (
        <div className="grid grid-cols-3 gap-1.5">
          {pics.map((p) => (
            <img key={p.name} src={thumbUrl(folder.disk, joinPath(folder.dir, p.name))} alt="" loading="lazy" className="aspect-square w-full rounded object-cover" onError={(ev) => (ev.currentTarget.style.visibility = 'hidden')} />
          ))}
        </div>
      )}
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
        <dt className="text-slate-400">Folders</dt>
        <dd>{dirs.toLocaleString()}</dd>
        <dt className="text-slate-400">Files</dt>
        <dd>{files.toLocaleString()}</dd>
        <dt className="text-slate-400">{folder ? 'Files’ size' : 'Size'}</dt>
        <dd>
          {formatBytes(bytes)}
          {dirs > 0 && <span className="text-slate-500"> without the folders</span>}
        </dd>
        {folder && (
          <>
            <dt className="text-slate-400">Location</dt>
            <dd className="break-all">{joinPath(folder.disk, folder.dir) || folder.disk}</dd>
          </>
        )}
      </dl>
      {hint && <p className="text-xs text-slate-500">{hint}</p>}
    </div>
  )
}
