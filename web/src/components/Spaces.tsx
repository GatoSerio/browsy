import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Boxes, FolderOpen, Pencil, Plus, Shield, Trash2 } from 'lucide-react'
import { Link } from 'react-router'
import { api, type Space } from '../api'
import { filesUrl } from '../pages/Browser'
import { formatDate } from '../lib/format'
import { Button, IconButton, LoadError, Spinner, errorText, useDialogs, useToast } from './ui'

// Spaces: top-level folders admins make for a family or a project, inside
// the folder the compose file mounts for them (BROWSY_SPACES).
export default function Spaces() {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const q = useQuery({ queryKey: ['spaces'], queryFn: api.spaces })
  const info = q.data

  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn()
      toast(ok)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['spaces'] })
    qc.invalidateQueries({ queryKey: ['disks'] })
  }
  const create = async () => {
    const name = await dialogs.prompt({ title: 'New space', label: 'Name', confirm: 'Create', message: 'A folder at the top level, beside the disks. Nobody but admins sees it until you give access.' })
    if (name) act(() => api.createSpace(name), `Space “${name}” created`)
  }
  const rename = async (s: Space) => {
    const name = await dialogs.prompt({ title: `Rename “${s.name}”`, label: 'Name', value: s.name, confirm: 'Rename', message: 'Access, share links and favorites follow it. Sync apps see it as a new folder.' })
    if (name && name !== s.name) act(() => api.renameSpace(s.name, name), `Renamed to “${name}”`)
  }
  const remove = async (s: Space) => {
    const ok = await dialogs.confirm({
      title: `Delete “${s.name}”?`,
      message: (
        <>
          It disappears for everyone, with its access and share links. Its files are kept for 30 days in <code>{info?.folder}/.browsy-deleted</code> on the server, where only someone with access to the server can bring them back.
        </>
      ),
      confirm: 'Delete',
      danger: true,
    })
    if (ok) act(() => api.deleteSpace(s.name), `Space “${s.name}” deleted`)
  }

  if (q.isLoading) return <Spinner className="m-8" />
  if (!info) return <LoadError query={q} />
  return (
    <div className="mx-auto max-w-3xl space-y-4 p-4 xl:max-w-none xl:px-6">
      <p className="text-sm text-slate-400">
        Spaces are folders at the top level, beside the disks, for a family or a project. Give people access from <Shield className="inline h-3.5 w-3.5" /> “Who can use this folder” in Files.
      </p>
      {!info.enabled || info.problem ? (
        <div className="rounded-xl border border-slate-800 bg-slate-900 p-4 text-sm text-slate-300">
          <p className="mb-2 font-medium">{info.enabled ? 'Spaces aren’t ready' : 'Spaces are off'}</p>
          <p className="text-slate-400">
            {info.enabled ? info.problem : 'Mount a folder in the compose file under the disks folder, for example /srv/browsy-spaces:/mnt/disks/spaces, and set BROWSY_SPACES=spaces.'}
          </p>
        </div>
      ) : (
        <>
          <Button variant="primary" onClick={create}>
            <Plus className="h-4 w-4" /> New space
          </Button>
          {info.spaces.length === 0 ? (
            <p className="text-sm text-slate-500">No spaces yet.</p>
          ) : (
            <ul className="divide-y divide-slate-800 rounded-xl border border-slate-800 bg-slate-900 xl:grid xl:grid-cols-2 xl:gap-3 xl:divide-y-0 xl:border-0 xl:bg-transparent 2xl:grid-cols-3">
              {info.spaces.map((s) => (
                <li key={s.name} className="flex items-center gap-3 px-4 py-3 xl:rounded-xl xl:border xl:border-slate-800 xl:bg-slate-900">
                  <Boxes className="h-5 w-5 shrink-0 text-emerald-300" />
                  <div className="min-w-0 flex-1">
                    <p className="truncate">{s.name}</p>
                    {s.modified && <p className="text-xs text-slate-500">changed {formatDate(s.modified)}</p>}
                  </div>
                  <Link to={filesUrl(s.name, '')} className="flex min-h-10 min-w-10 items-center justify-center rounded-lg text-slate-400 hover:bg-slate-800 hover:text-slate-50" aria-label="Open">
                    <FolderOpen className="h-4 w-4" />
                  </Link>
                  <IconButton label="Rename" onClick={() => rename(s)}>
                    <Pencil className="h-4 w-4" />
                  </IconButton>
                  <IconButton label="Delete" onClick={() => remove(s)}>
                    <Trash2 className="h-4 w-4" />
                  </IconButton>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </div>
  )
}
