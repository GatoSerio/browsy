import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Boxes, FolderOpen, Pencil, Plus, Shield, Trash2 } from 'lucide-react'
import { Link } from 'react-router'
import { api, type Space } from '../api'
import { filesUrl } from '../pages/Browser'
import { formatDate } from '../lib/format'
import { Button, IconButton, LoadError, Spinner, errorText, useDialogs, useToast } from './ui'
import { rich, tr } from '../lib/i18n'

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
    const name = await dialogs.prompt({ title: tr('New space'), label: tr('Name'), confirm: tr('Create'), message: tr('A folder at the top level, beside the disks. Nobody but admins sees it until you give access.') })
    if (name) act(() => api.createSpace(name), tr('Space “{name}” created', { name }))
  }
  const rename = async (s: Space) => {
    const name = await dialogs.prompt({ title: tr('Rename “{name}”', { name: s.name }), label: tr('Name'), value: s.name, confirm: tr('Rename'), message: tr('Access, share links and favorites follow it. Sync apps see it as a new folder.') })
    if (name && name !== s.name) act(() => api.renameSpace(s.name, name), tr('Renamed to “{name}”', { name }))
  }
  const remove = async (s: Space) => {
    const ok = await dialogs.confirm({
      title: tr('Delete “{name}”?', { name: s.name }),
      message: (
        <>
          {rich('It disappears for everyone, with its access and share links. Its files are kept for 30 days in <code>{folder}/.browsy-deleted</code> on the server, where only someone with access to the server can bring them back.', { folder: info?.folder, code: (x) => <code>{x}</code> })}
        </>
      ),
      confirm: tr('Delete'),
      danger: true,
    })
    if (ok) act(() => api.deleteSpace(s.name), tr('Space “{name}” deleted', { name: s.name }))
  }

  if (q.isLoading) return <Spinner className="m-8" />
  if (!info) return <LoadError query={q} />
  return (
    <div className="mx-auto max-w-3xl space-y-4 p-4 xl:max-w-none xl:px-6">
      <p className="text-read text-faint">
        {tr('Spaces are folders at the top level, beside the disks, for a family or a project. Give people access from')} <Shield className="inline h-3.5 w-3.5" /> {tr('“Who can use this folder” in Files.')}
      </p>
      {!info.enabled || info.problem ? (
        <div className="rounded-card bg-raised p-4 text-read text-soft">
          <p className="mb-2 font-medium">{info.enabled ? tr('Spaces aren’t ready') : tr('Spaces are off')}</p>
          <p className="text-faint">
            {info.enabled ? info.problem : tr('Mount a folder in the compose file under the disks folder, for example /srv/browsy-spaces:/mnt/disks/spaces, and set BROWSY_SPACES=spaces.')}
          </p>
        </div>
      ) : (
        <>
          <Button variant="primary" onClick={create}>
            <Plus className="h-4 w-4" /> {tr('New space')}
          </Button>
          {info.spaces.length === 0 ? (
            <p className="text-read text-faint">{tr('No spaces yet.')}</p>
          ) : (
            <ul className="divide-y divide-lift rounded-card bg-raised xl:grid xl:grid-cols-2 xl:gap-3 xl:divide-y-0 xl:border-0 xl:bg-transparent 2xl:grid-cols-3">
              {info.spaces.map((s) => (
                <li key={s.name} className="flex items-center gap-3 px-4 py-3 xl:rounded-card xl:border xl:border-lift xl:bg-raised">
                  <Boxes className="h-5 w-5 shrink-0 text-good" />
                  <div className="min-w-0 flex-1">
                    <p className="truncate">{s.name}</p>
                    {s.modified && <p className="text-side text-faint">{tr('changed {date}', { date: formatDate(s.modified) })}</p>}
                  </div>
                  <Link to={filesUrl(s.name, '')} className="flex min-h-10 min-w-10 items-center justify-center rounded-control text-faint hover:bg-lift hover:text-ink" aria-label={tr('Open')}>
                    <FolderOpen className="h-4 w-4" />
                  </Link>
                  <IconButton label={tr('Rename')} onClick={() => rename(s)}>
                    <Pencil className="h-4 w-4" />
                  </IconButton>
                  <IconButton label={tr('Delete')} onClick={() => remove(s)}>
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
