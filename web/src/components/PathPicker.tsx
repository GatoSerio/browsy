import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronRight, File, Folder } from 'lucide-react'
import { api, type Side } from '../api'
import { joinPath } from '../lib/format'
import { Button, Modal, Spinner, cx, errorText } from './ui'
import DiskIcon from './DiskIcon'

// Lets the user choose a folder (or a file, with mode "file") on any disk
// they can read. Used by compare.
export default function PathPicker({
  title,
  mode,
  initial,
  onClose,
  onPick,
}: {
  title: string
  mode: 'folder' | 'file'
  initial?: Side
  onClose: () => void
  onPick: (s: Side) => void
}) {
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const [disk, setDisk] = useState<string | null>(initial?.disk ?? null)
  const [path, setPath] = useState(initial?.path ?? '')
  const list = useQuery({ queryKey: ['list', disk, path], queryFn: () => api.list(disk!, path), enabled: !!disk })
  const entries = (list.data?.entries ?? [])
    .filter((e) => e.isDir || mode === 'file')
    .sort((a, b) => (a.isDir === b.isDir ? a.name.localeCompare(b.name) : a.isDir ? -1 : 1))

  return (
    <Modal title={title} onClose={onClose} wide>
      <div className="mb-2 flex min-h-10 flex-wrap items-center gap-1 text-sm">
        <button onClick={() => setDisk(null)} className="rounded px-2 py-1 hover:bg-slate-800">
          Disks
        </button>
        {disk && (
          <>
            <ChevronRight className="h-4 w-4 text-slate-600" />
            <button onClick={() => setPath('')} className="rounded px-2 py-1 hover:bg-slate-800">
              {disk}
            </button>
            {path
              .split('/')
              .filter(Boolean)
              .map((c, i, arr) => (
                <span key={i} className="flex items-center">
                  <ChevronRight className="h-4 w-4 text-slate-600" />
                  <button onClick={() => setPath(arr.slice(0, i + 1).join('/'))} className="rounded px-2 py-1 hover:bg-slate-800">
                    {c}
                  </button>
                </span>
              ))}
          </>
        )}
      </div>
      <div className="h-80 overflow-y-auto rounded-lg border border-slate-800">
        {!disk ? (
          (disks.data ?? [])
            .filter((d) => d.mounted)
            .map((d) => (
              <button
                key={d.name}
                onClick={() => {
                  setDisk(d.name)
                  setPath('')
                }}
                className="flex w-full items-center gap-3 border-b border-slate-900 px-3 py-2.5 text-left hover:bg-slate-800"
              >
                <DiskIcon disk={d} className="h-5 w-5" /> {d.name}
              </button>
            ))
        ) : list.isLoading ? (
          <Spinner className="m-4" />
        ) : list.isError ? (
          <p className="p-4 text-sm text-red-400">{errorText(list.error)}</p>
        ) : entries.length === 0 ? (
          <p className="p-4 text-sm text-slate-500">{mode === 'file' ? 'Empty folder' : 'No folders here'}</p>
        ) : (
          entries.map((e) => (
            <button
              key={e.name}
              onClick={() => (e.isDir ? setPath(joinPath(path, e.name)) : onPick({ disk, path: joinPath(path, e.name) }))}
              className={cx('flex w-full items-center gap-3 border-b border-slate-900 px-3 py-2.5 text-left hover:bg-slate-800')}
            >
              {e.isDir ? <Folder className="h-5 w-5 shrink-0 text-sky-400" /> : <File className="h-5 w-5 shrink-0 text-slate-400" />}
              <span className="truncate">{e.name}</span>
            </button>
          ))
        )}
      </div>
      <div className="mt-4 flex justify-end gap-2">
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        {mode === 'folder' && (
          <Button variant="primary" disabled={!disk} onClick={() => disk && onPick({ disk, path })}>
            Choose this folder
          </Button>
        )}
      </div>
    </Modal>
  )
}
