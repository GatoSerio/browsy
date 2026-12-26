import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { RotateCcw, SquareCheck, Trash2, X } from 'lucide-react'
import { api, type User } from '../api'
import { formatBytes, formatDate, kindOf, parentOf } from '../lib/format'
import FileIcon from '../components/FileIcon'
import PageHeader from '../components/PageHeader'
import { Button, IconButton, Waiting, cx, errorText, useDialogs, useToast } from '../components/ui'

// How long things stay in the trash, in days; 0 is until someone deletes them.
const KEEP = [0, 7, 30, 90, 365]

export default function Trash({ me }: { me: User }) {
  const settings = useQuery({ queryKey: ['trash-settings'], queryFn: api.trashSettings })
  const keep = settings.data?.keepDays ?? 0
  const trash = useQuery({ queryKey: ['trash'], queryFn: api.trash })
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const items = trash.data ?? []
  const ids = [...selected].filter((id) => items.some((i) => i.id === id))

  const restore = async (list: string[]) => {
    try {
      const r = await api.restore(list)
      toast(r.restored.length === 1 ? `Restored to ${r.restored[0]}` : `Restored ${r.restored.length} items`)
      setSelected(new Set())
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['trash'] })
    qc.invalidateQueries({ queryKey: ['list'] })
  }

  const size = items.reduce((n, t) => n + (t.isDir ? 0 : t.size), 0)

  const purge = async (list: string[] | 'all') => {
    const n = list === 'all' ? items.length : list.length
    const ok = await dialogs.confirm({
      title: 'Delete permanently?',
      message: `${n} item${n > 1 ? 's' : ''} will be deleted for good. This cannot be undone.`,
      confirm: 'Delete permanently',
      danger: true,
    })
    if (!ok) return
    try {
      await api.purge(list)
      setSelected(new Set())
      toast('Deleting… see Activity for progress')
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  // Only for admins: it goes for every disk and everyone's deleted files.
  const setKeep = async (days: number) => {
    if (days > 0 && (keep === 0 || days < keep)) {
      const old = items.filter((t) => Date.now() - new Date(t.deletedAt).getTime() > days * 86400_000).length
      const ok = await dialogs.confirm({
        title: `Delete for good after ${days} days?`,
        message:
          'From now on, what has been in the trash that long is deleted by itself, for everyone and on every disk. This cannot be undone.' +
          (old ? ` ${old === 1 ? '1 item here is' : `${old.toLocaleString()} items here are`} already older, and will be deleted within the hour.` : ''),
        confirm: 'Turn on',
        danger: true,
      })
      if (!ok) return
    }
    try {
      await api.setTrashSettings({ keepDays: days })
      toast(days ? `The trash now keeps things for ${days} days` : 'The trash now keeps things until they are deleted')
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['trash-settings'] })
  }

  const toggle = (id: string) =>
    setSelected((s) => {
      const n = new Set(s)
      if (n.has(id)) n.delete(id)
      else n.add(id)
      return n
    })

  return (
    <div>
      <PageHeader title={ids.length ? `${ids.length} selected` : 'Trash'}>
        {ids.length > 0 ? (
          <>
            <IconButton label="Clear selection" onClick={() => setSelected(new Set())}>
              <X className="h-5 w-5" />
            </IconButton>
            {ids.length < items.length && (
              <IconButton label="Select all" onClick={() => setSelected(new Set(items.map((t) => t.id)))}>
                <SquareCheck className="h-5 w-5" />
              </IconButton>
            )}
            <Button onClick={() => restore(ids)}>
              <RotateCcw className="h-4 w-4" /> Restore
            </Button>
            <Button variant="danger" onClick={() => purge(ids)}>
              <Trash2 className="h-4 w-4" /> <span className="hidden sm:inline">Delete</span>
            </Button>
          </>
        ) : (
          items.length > 0 && (
            <Button variant="danger" onClick={() => purge('all')}>
              Empty trash
            </Button>
          )
        )}
      </PageHeader>
      {trash.isLoading && <Waiting className="p-10" label="Loading the trash…" hint="A disk that was asleep can take up to half a minute to wake up." />}
      {trash.isError && (
        <div className="p-10 text-center">
          <p className="text-red-400">{errorText(trash.error)}</p>
          <Button className="mt-4" onClick={() => trash.refetch()} busy={trash.isFetching}>
            Try again
          </Button>
        </div>
      )}
      {trash.data && items.length === 0 && <p className="p-10 text-center text-slate-400">The trash is empty.</p>}
      {trash.data && settings.data && (items.length > 0 || me.role === 'admin') && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-slate-900 px-3 py-2 text-xs text-slate-400">
          <p>
            {items.length > 0 && `${items.length.toLocaleString()} item${items.length > 1 ? 's' : ''}${size > 0 ? ` · ${formatBytes(size)} in files` : ''} · `}
            {keep ? `deleted for good after ${keep} days` : 'kept, taking up space, until someone deletes them for good'}
          </p>
          {me.role === 'admin' && (
            <label className="flex items-center gap-2 sm:ml-auto">
              Empty by itself
              <select
                value={keep}
                onChange={(e) => setKeep(Number(e.target.value))}
                className="rounded border border-slate-700 bg-slate-900 px-2 py-1 text-slate-200"
              >
                {[...new Set([...KEEP, keep])]
                  .sort((a, b) => a - b)
                  .map((d) => (
                    <option key={d} value={d}>
                      {d ? `after ${d} days` : 'never'}
                    </option>
                  ))}
              </select>
            </label>
          )}
        </div>
      )}
      {items.length > 0 && (
        <div className="hidden items-center gap-3 border-b border-slate-800 px-3 py-2 text-xs font-medium text-slate-400 xl:flex" aria-hidden>
          <span className="w-4 shrink-0" />
          <span className="w-6 shrink-0" />
          <span className="min-w-0 flex-1">Name</span>
          <span className="w-[30%] shrink-0">Was in</span>
          <span className="w-36 shrink-0">Deleted</span>
          <span className="w-28 shrink-0">By</span>
          <span className="w-20 shrink-0 text-right">Size</span>
          <span className="w-10 shrink-0" />
        </div>
      )}
      <ul>
        {items.map((t) => (
          <li
            key={t.id}
            onClick={() => toggle(t.id)}
            className={cx('flex cursor-pointer items-center gap-3 border-b border-slate-900 px-3 py-2', selected.has(t.id) ? 'bg-sky-950/60' : 'hover:bg-slate-900')}
          >
            <button
              role="checkbox"
              aria-checked={selected.has(t.id)}
              aria-label={`Select ${t.name}`}
              onClick={(e) => (e.stopPropagation(), toggle(t.id))}
              className={cx('h-4 w-4 shrink-0 rounded border', selected.has(t.id) ? 'border-sky-400 bg-sky-500' : 'border-slate-500')}
            />
            <FileIcon kind={kindOf(t.name, t.isDir)} />
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm">{t.name}</p>
              <p className="truncate text-xs text-slate-500 xl:hidden">
                {t.disk}/{t.originalPath} · {formatDate(t.deletedAt)}
                {t.deletedBy && ` · by ${t.deletedBy}`}
                {!t.isDir && ` · ${formatBytes(t.size)}`}
              </p>
            </div>
            {/* Desktops: the details in columns. */}
            <span className="hidden w-[30%] shrink-0 truncate text-xs text-slate-400 xl:block" title={`${t.disk}/${t.originalPath}`}>
              {t.disk}/{parentOf(t.originalPath)}
            </span>
            <span className="hidden w-36 shrink-0 text-xs text-slate-400 xl:block">{formatDate(t.deletedAt)}</span>
            <span className="hidden w-28 shrink-0 truncate text-xs text-slate-400 xl:block">{t.deletedBy}</span>
            <span className="hidden w-20 shrink-0 text-right text-xs text-slate-400 xl:block">{t.isDir ? '' : formatBytes(t.size)}</span>
            <IconButton
              label="Restore"
              onClick={(e) => {
                e.stopPropagation()
                restore([t.id])
              }}
            >
              <RotateCcw className="h-5 w-5" />
            </IconButton>
          </li>
        ))}
      </ul>
    </div>
  )
}
