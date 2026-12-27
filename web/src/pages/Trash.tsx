import { useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { RotateCcw, SquareCheck, Trash2 } from 'lucide-react'
import { api, type User } from '../api'
import { formatBytes, formatDate, kindOf, parentOf } from '../lib/format'
import FileIcon from '../components/FileIcon'
import PageHeader from '../components/PageHeader'
import { Button, IconButton, Waiting, Tick, cx, errorText, useDialogs, useToast } from '../components/ui'
import { Chosen } from '../components/Dock'
import { useSlidingList } from '../lib/slide'
import { tr, trn } from '../lib/i18n'
import { count } from '../lib/counts'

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
  const rows = useRef<HTMLUListElement>(null)
  useSlidingList(rows, 'trash', items.map((t) => t.id))
  const ids = [...selected].filter((id) => items.some((i) => i.id === id))

  const restore = async (list: string[]) => {
    try {
      const r = await api.restore(list)
      toast(r.restored.length === 1 ? tr('Restored to {restored}', { restored: r.restored[0] }) : tr('Restored {n} items', { n: r.restored.length }))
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
      title: tr('Delete permanently?'),
      message: trn(n, '{n} item will be deleted for good. This cannot be undone.', '{n} items will be deleted for good. This cannot be undone.'),
      confirm: tr('Delete permanently'),
      danger: true,
    })
    if (!ok) return
    try {
      await api.purge(list)
      setSelected(new Set())
      toast(tr('Deleting… see Activity for progress'))
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  // Only for admins: it goes for every disk and everyone's deleted files.
  const setKeep = async (days: number) => {
    if (days > 0 && (keep === 0 || days < keep)) {
      const old = items.filter((t) => Date.now() - new Date(t.deletedAt).getTime() > days * 86400_000).length
      const ok = await dialogs.confirm({
        title: tr('Delete for good after {days} days?', { days }),
        message:
          tr('From now on, what has been in the trash that long is deleted by itself, for everyone and on every disk. This cannot be undone.') +
          (old ? trn(old, ' 1 item here is already older, and will be deleted within the hour.', ' {n} items here are already older, and will be deleted within the hour.') : ''),
        confirm: tr('Turn on'),
        danger: true,
      })
      if (!ok) return
    }
    try {
      await api.setTrashSettings({ keepDays: days })
      toast(days ? tr('The trash now keeps things for {days} days', { days }) : tr('The trash now keeps things until they are deleted'))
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
      <PageHeader title={tr('Trash')}>
        {items.length > 0 && !ids.length && (
          <Button variant="danger" onClick={() => purge('all')}>
            {tr('Empty trash')}
          </Button>
        )}
      </PageHeader>
      {ids.length > 0 && (
        <Chosen count={ids.length} onClear={() => setSelected(new Set())}>
          {ids.length < items.length && (
            <IconButton label={tr('Select all')} onClick={() => setSelected(new Set(items.map((t) => t.id)))}>
              <SquareCheck className="h-5 w-5" />
            </IconButton>
          )}
          <Button onClick={() => restore(ids)}>
            <RotateCcw className="h-4 w-4" /> {tr('Restore')}
          </Button>
          <Button variant="danger" onClick={() => purge(ids)}>
            <Trash2 className="h-4 w-4" /> {tr('Delete')}
          </Button>
        </Chosen>
      )}
      {trash.isLoading && <Waiting className="p-10" label={tr('Loading the trash…')} hint={tr('A disk that was asleep can take up to half a minute to wake up.')} />}
      {trash.isError && (
        <div className="p-10 text-center">
          <p className="text-bad">{errorText(trash.error)}</p>
          <Button className="mt-4" onClick={() => trash.refetch()} busy={trash.isFetching}>
            {tr('Try again')}
          </Button>
        </div>
      )}
      {trash.data && items.length === 0 && <p className="p-10 text-center text-faint">{tr('The trash is empty.')}</p>}
      {trash.data && settings.data && (items.length > 0 || me.role === 'admin') && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-raised px-3 py-2 text-side text-faint">
          <p>
            {items.length > 0 && `${count(items.length, 'item')}${size > 0 ? tr(' · {size} in files', { size: formatBytes(size) }) : ''} · `}
            {keep ? tr('deleted for good after {keep} days', { keep }) : tr('kept, taking up space, until someone deletes them for good')}
          </p>
          {me.role === 'admin' && (
            <label className="flex items-center gap-2 sm:ml-auto">
              {tr('Empty by itself')}
              <select
                value={keep}
                onChange={(e) => setKeep(Number(e.target.value))}
                className="field"
              >
                {[...new Set([...KEEP, keep])]
                  .sort((a, b) => a - b)
                  .map((d) => (
                    <option key={d} value={d}>
                      {d ? trn(d, 'after {n} day', 'after {n} days') : tr('never')}
                    </option>
                  ))}
              </select>
            </label>
          )}
        </div>
      )}
      {items.length > 0 && (
        <div className="hidden items-center gap-3 border-b border-lift px-3 py-2 text-side font-medium text-faint xl:flex" aria-hidden>
          <span className="w-4 shrink-0" />
          <span className="w-6 shrink-0" />
          <span className="min-w-0 flex-1">{tr('Name')}</span>
          <span className="w-[30%] shrink-0">{tr('Was in')}</span>
          <span className="w-36 shrink-0">{tr('Deleted')}</span>
          <span className="w-28 shrink-0">{tr('By')}</span>
          <span className="w-20 shrink-0 text-right">{tr('Size')}</span>
          <span className="w-10 shrink-0" />
        </div>
      )}
      <ul ref={rows}>
        {items.map((t) => (
          <li
            key={t.id}
            onClick={() => toggle(t.id)}
            className={cx('flex cursor-pointer items-center gap-3 border-b border-raised px-3 py-2', selected.has(t.id) ? 'bg-wash' : 'hover:bg-raised')}
          >
            <button
              role="checkbox"
              aria-checked={selected.has(t.id)}
              aria-label={tr('Select {name}', { name: t.name })}
              onClick={(e) => (e.stopPropagation(), toggle(t.id))}
              className="-m-3 shrink-0 p-3"
            >
              <Tick on={selected.has(t.id)} />
            </button>
            <FileIcon kind={kindOf(t.name, t.isDir)} />
            <div className="min-w-0 flex-1">
              <p className="truncate text-read">{t.name}</p>
              <p className="truncate text-side text-faint xl:hidden">
                {t.disk}/{t.originalPath} · {formatDate(t.deletedAt)}
                {t.deletedBy && tr(' · by {deletedBy}', { deletedBy: t.deletedBy })}
                {!t.isDir && ` · ${formatBytes(t.size)}`}
              </p>
            </div>
            {/* Desktops: the details in columns. */}
            <span className="hidden w-[30%] shrink-0 truncate text-side text-faint xl:block" title={`${t.disk}/${t.originalPath}`}>
              {t.disk}/{parentOf(t.originalPath)}
            </span>
            <span className="hidden w-36 shrink-0 text-side text-faint xl:block">{formatDate(t.deletedAt)}</span>
            <span className="hidden w-28 shrink-0 truncate text-side text-faint xl:block">{t.deletedBy}</span>
            <span className="hidden w-20 shrink-0 text-right text-side text-faint xl:block">{t.isDir ? '' : formatBytes(t.size)}</span>
            <IconButton
              label={tr('Restore')}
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
