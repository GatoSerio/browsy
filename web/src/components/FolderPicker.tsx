import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronRight, Folder, FolderPlus, User as UserIcon, Users } from 'lucide-react'
import { api, type Conflict, type User } from '../api'
import { shownDisks } from '../lib/disks'
import { joinPath, parentOf } from '../lib/format'
import { Button, IconButton, Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'
import DiskIcon from './DiskIcon'

// Lets the user choose a destination folder on any disk they can write to, or
// (op 'choose') any folder they can read.
export default function FolderPicker(props: {
  op: 'copy' | 'move' | 'save' | 'choose'
  title?: string // instead of “Move 2 items to…”
  count: number
  initialDisk: string
  initialPath: string
  onClose: () => void
  onPick: (disk: string, dir: string, conflict: Conflict) => void
}) {
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const me = useQuery<User>({ queryKey: ['me'], queryFn: api.me })
  const home = me.data?.home
  // Disks with a folder the user may write to: whole disks, and disks where
  // only some folders are open (the listing then says where writing is allowed).
  const choose = props.op === 'choose'
  const writable = shownDisks((disks.data ?? []).filter((d) => d.mounted && (choose || (!d.readOnly && d.access === 'write'))))
  // Shared folders the user may change.
  const shared = useQuery({ queryKey: ['shared-with-me'], queryFn: api.sharedWithMe })
  const sharedWritable = (shared.data ?? []).filter((f) => f.isDir && f.access === 'write' && !f.hidden)
  const [disk, setDisk] = useState<string | null>((disks.data ?? []).some((d) => d.name === props.initialDisk && d.mounted && !d.readOnly) ? props.initialDisk : null)
  const [path, setPath] = useState(props.initialPath)
  const [conflict, setConflict] = useState<Conflict>('rename')
  const dialogs = useDialogs()
  const toast = useToast()
  const qc = useQueryClient()
  const list = useQuery({ queryKey: ['list', disk, path], queryFn: () => api.list(disk!, path), enabled: !!disk })
  const folders = (list.data?.entries ?? []).filter((e) => e.isDir).sort((a, b) => a.name.localeCompare(b.name))

  const mkdir = async () => {
    const name = await dialogs.prompt({ title: 'New folder', label: 'Folder name', confirm: 'Create' })
    if (!name || !disk) return
    try {
      await api.mkdir(disk, path, name)
      await qc.invalidateQueries({ queryKey: ['list', disk, path] })
      setPath(joinPath(path, name))
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  const verb = props.op === 'copy' ? 'Copy' : props.op === 'save' ? 'Save' : choose ? 'Choose' : 'Move'
  const sameFolder = props.op === 'move' && disk === props.initialDisk && path === props.initialPath
  const canWrite = choose ? !!list.data : !!list.data?.canWrite && !list.data.readOnly

  return (
    <Modal title={props.title ?? `${verb} ${props.count} item${props.count > 1 ? 's' : ''} to…`} onClose={props.onClose} wide>
      <div className="mb-2 flex min-h-10 flex-wrap items-center gap-1 text-read">
        <button onClick={() => setDisk(null)} className="rounded-mark px-2 py-1 hover:bg-lift">
          Disks
        </button>
        {disk && (
          <>
            <ChevronRight className="h-4 w-4 text-faint" />
            <button onClick={() => setPath('')} className="rounded-mark px-2 py-1 hover:bg-lift">
              {disk}
            </button>
            {path.split('/').filter(Boolean).map((c, i, arr) => (
              <span key={i} className="flex items-center">
                <ChevronRight className="h-4 w-4 text-faint" />
                <button onClick={() => setPath(arr.slice(0, i + 1).join('/'))} className="rounded-mark px-2 py-1 hover:bg-lift">
                  {c}
                </button>
              </span>
            ))}
          </>
        )}
        <span className="flex-1" />
        {disk && canWrite && (
          <IconButton label="New folder" onClick={mkdir}>
            <FolderPlus className="h-5 w-5" />
          </IconButton>
        )}
      </div>

      <div className="h-72 overflow-y-auto rounded-control border border-lift bg-ground">
        {!disk && home && (
          <button
            onClick={() => {
              setDisk(home.disk)
              setPath(home.path)
            }}
            className="flex w-full items-center gap-3 px-3 py-3 text-left text-read hover:bg-raised"
          >
            <UserIcon className="h-5 w-5 text-accent" /> My files
          </button>
        )}
        {!disk &&
          writable.map((d) => (
            <button
              key={d.name}
              onClick={() => {
                setDisk(d.name)
                setPath('')
              }}
              className="flex w-full items-center gap-3 px-3 py-3 text-left text-read hover:bg-raised"
            >
              <DiskIcon disk={d} className="h-5 w-5" /> {d.name}
            </button>
          ))}
        {!disk &&
          sharedWritable.map((f) => (
            <button
              key={f.disk + '/' + f.path}
              onClick={() => {
                setDisk(f.disk)
                setPath(f.path)
              }}
              className="flex w-full items-center gap-3 px-3 py-3 text-left text-read hover:bg-raised"
            >
              <Users className="h-5 w-5 text-accent" /> <span className="truncate">{f.name}</span>
            </button>
          ))}
        {disk && list.isLoading && <Spinner className="m-4" />}
        {disk && path && (
          <button onClick={() => setPath(parentOf(path))} className="flex w-full items-center gap-3 px-3 py-3 text-left text-read text-faint hover:bg-raised">
            <Folder className="h-5 w-5" /> ..
          </button>
        )}
        {disk &&
          folders.map((f) => (
            <button
              key={f.name}
              onClick={() => setPath(joinPath(path, f.name))}
              className="flex w-full items-center gap-3 px-3 py-3 text-left text-read hover:bg-raised"
            >
              <Folder className="h-5 w-5 text-accent" /> <span className="truncate">{f.name}</span>
            </button>
          ))}
        {disk && list.data && folders.length === 0 && <p className="p-4 text-read text-faint">No sub-folders.</p>}
        {disk && list.isError && <p className="p-4 text-read text-bad">{errorText(list.error)}</p>}
      </div>

      {!choose && <fieldset className="mt-4">
        <legend className="mb-2 text-read text-faint">If an item already exists there</legend>
        <div className="flex flex-wrap gap-2">
          {(
            [
              ['rename', 'Keep both'],
              ['overwrite', 'Replace (old one to trash)'],
              ['skip', 'Skip'],
            ] as [Conflict, string][]
          ).map(([c, label]) => (
            <button
              key={c}
              type="button"
              onClick={() => setConflict(c)}
              className={cx('rounded-control border px-3 py-2 text-read', conflict === c ? 'border-accent bg-wash text-accent' : 'border-edge')}
            >
              {label}
            </button>
          ))}
        </div>
      </fieldset>}

      <div className="mt-5 flex items-center justify-end gap-2">
        {disk && list.data && !canWrite && <span className="mr-auto text-side text-faint">You can’t add files to this folder. Open one you can.</span>}
        <Button onClick={props.onClose}>Cancel</Button>
        <Button variant="primary" disabled={!disk || sameFolder || !canWrite} onClick={() => disk && props.onPick(disk, path, conflict)}>
          {choose ? 'Choose this folder' : `${verb} here`}
        </Button>
      </div>
    </Modal>
  )
}
