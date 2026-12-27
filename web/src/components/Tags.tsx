import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Ban, Check, Plus, Tag, X } from 'lucide-react'
import { sharingApi, type ItemTags, type LabelColor } from '../api'
import { LABELS, labelDot, parseTags } from '../lib/tags'
import { Button, Modal, Spinner, cx, errorText, useToast } from './ui'
import { chip } from './Choice'
import { tr } from '../lib/i18n'

// A file's colour label as a dot, and its tags as chips (file list, search).
// With narrow, phones show only the dot.
export function TagChips({ tags, label, max = 3, className, narrow }: { tags?: string[]; label?: string; max?: number; className?: string; narrow?: boolean }) {
  const dot = labelDot(label)
  if (!dot && !tags?.length) return null
  const shown = (tags ?? []).slice(0, max)
  const more = (tags?.length ?? 0) - shown.length
  return (
    <span className={cx('inline-flex min-w-0 items-center gap-1 align-middle', className)}>
      {dot && <span className={cx('inline-block h-2.5 w-2.5 shrink-0 rounded-full', dot)} aria-label={tr('{label} label', { label })} title={tr('{label} label', { label })} />}
      {shown.map((t) => (
        <span key={t} className={cx('max-w-[8rem] truncate rounded-full bg-lift px-1.5 py-px text-tiny leading-4 text-soft', narrow && 'max-sm:hidden')}>
          {t}
        </span>
      ))}
      {more > 0 && <span className={cx('text-tiny text-faint', narrow && 'max-sm:hidden')}>+{more}</span>}
    </span>
  )
}

function ColorPicker({ value, onChange, keep }: { value: LabelColor | '' | null; onChange: (c: LabelColor | '' | null) => void; keep?: boolean }) {
  return (
    <div role="radiogroup" aria-label={tr('Colour label')} className="flex flex-wrap items-center gap-1.5">
      {keep && (
        <button
          type="button"
          role="radio"
          aria-checked={value === null}
          onClick={() => onChange(null)}
          className={chip(value === null)}
        >
          {tr('Leave as is')}
        </button>
      )}
      <button
        type="button"
        role="radio"
        aria-checked={value === ''}
        aria-label={tr('No label')}
        title={tr('No label')}
        onClick={() => onChange('')}
        className={cx('flex h-8 w-8 items-center justify-center rounded-full bg-lift text-faint', value === '' && 'ring-2 ring-accent')}
      >
        <Ban className="h-4 w-4" />
      </button>
      {LABELS.map((l) => (
        <button
          key={l.color}
          type="button"
          role="radio"
          aria-checked={value === l.color}
          aria-label={l.name}
          title={l.name}
          onClick={() => onChange(l.color)}
          className={cx('flex h-8 w-8 items-center justify-center rounded-full', value === l.color && `ring-2 ring-offset-2 ring-offset-raised ${l.ring}`)}
        >
          <span className={cx('flex h-6 w-6 items-center justify-center rounded-full', l.dot)}>{value === l.color && <Check className="h-4 w-4 text-black" />}</span>
        </button>
      ))}
    </div>
  )
}

// Typing a tag: Enter or a comma adds it; the person's other tags are offered.
function TagInput({ onAdd, exclude }: { onAdd: (tags: string[]) => void; exclude: string[] }) {
  const [text, setText] = useState('')
  const all = useQuery({ queryKey: ['tags', 'all'], queryFn: sharingApi.tags, staleTime: 30_000 })
  const lower = new Set(exclude.map((t) => t.toLowerCase()))
  const t = text.trim().toLowerCase()
  const suggestions = (all.data ?? []).filter((x) => !lower.has(x.tag.toLowerCase()) && (!t || x.tag.toLowerCase().includes(t))).slice(0, 8)
  const add = (v: string) => {
    const tags = parseTags(v)
    if (tags.length) onAdd(tags)
    setText('')
  }
  return (
    <div>
      <div className="flex gap-2">
        <input
          value={text}
          onChange={(e) => (e.target.value.includes(',') ? add(e.target.value) : setText(e.target.value))}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              add(text)
            }
          }}
          placeholder={tr('Add a tag…')}
          aria-label={tr('Add a tag')}
          maxLength={60}
          className="h-10 min-w-0 flex-1 rounded-control border border-edge bg-ground px-3 text-base outline-none focus:border-accent sm:text-read"
        />
        <Button type="button" onClick={() => add(text)} disabled={!text.trim()} aria-label={tr('Add tag')}>
          <Plus className="h-4 w-4" />
        </Button>
      </div>
      {suggestions.length > 0 && (
        <div className="mt-2 flex flex-wrap gap-1.5">
          {suggestions.map((s) => (
            <button key={s.tag} type="button" onClick={() => add(s.tag)} className="rounded-mark bg-lift px-2 py-1 text-side text-soft hover:text-ink">
              + {s.tag}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function Chip({ text, onRemove, struck }: { text: string; onRemove: () => void; struck?: boolean }) {
  return (
    <span className={cx('inline-flex items-center gap-1 rounded-full bg-lift py-0.5 pr-1 pl-2.5 text-read', struck && 'text-faint line-through')}>
      {text}
      <button type="button" aria-label={struck ? tr('Keep {text}', { text }) : tr('Remove {text}', { text })} onClick={onRemove} className="rounded-full p-0.5 text-faint hover:bg-edge hover:text-ink">
        <X className="h-3.5 w-3.5" />
      </button>
    </span>
  )
}

// Tags and the colour label of one item, saved as they change.
export function TagEditor({ disk, path, compact }: { disk: string; path: string; compact?: boolean }) {
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['tags', 'item', disk, path], queryFn: () => sharingApi.itemTags(disk, path) })
  const save = async (b: { tags?: string[]; label?: LabelColor | '' }) => {
    const prev = q.data
    if (prev) qc.setQueryData<ItemTags>(['tags', 'item', disk, path], { tags: b.tags ?? prev.tags, label: b.label ?? prev.label })
    try {
      const next = await sharingApi.setItemTags({ disk, path, ...b })
      qc.setQueryData(['tags', 'item', disk, path], next)
    } catch (e) {
      toast(errorText(e), 'error')
      qc.invalidateQueries({ queryKey: ['tags', 'item', disk, path] })
    }
    qc.invalidateQueries({ queryKey: ['tags', 'folder'] })
    qc.invalidateQueries({ queryKey: ['tags', 'all'] })
  }
  if (q.isLoading) return <Spinner className="h-4 w-4" />
  if (q.isError) return <p className="text-read text-bad">{errorText(q.error)}</p>
  const cur = q.data!
  return (
    <div className={cx('space-y-3', compact && 'space-y-2')}>
      <div>
        {!compact && <h3 className="mb-1.5 text-read text-faint">{tr('Colour')}</h3>}
        <ColorPicker value={cur.label} onChange={(c) => c !== null && save({ label: c })} />
      </div>
      <div>
        {!compact && <h3 className="mb-1.5 text-read text-faint">{tr('Tags')}</h3>}
        {cur.tags.length > 0 && (
          <div className="mb-2 flex flex-wrap gap-1.5">
            {cur.tags.map((t) => (
              <Chip key={t} text={t} onRemove={() => save({ tags: cur.tags.filter((x) => x !== t) })} />
            ))}
          </div>
        )}
        <TagInput exclude={cur.tags} onAdd={(add) => save({ tags: [...cur.tags, ...add] })} />
      </div>
    </div>
  )
}

// Tags… for one item, or for several selected ones at once.
export default function TagsDialog({
  disk,
  dir,
  names,
  current,
  onClose,
}: {
  disk: string
  dir: string
  names: string[]
  current: (name: string) => ItemTags | undefined
  onClose: () => void
}) {
  const qc = useQueryClient()
  const toast = useToast()
  const one = names.length === 1
  const [add, setAdd] = useState<string[]>([])
  const [remove, setRemove] = useState<Set<string>>(new Set())
  const [label, setLabel] = useState<LabelColor | '' | null>(null)
  const [busy, setBusy] = useState(false)
  // The tags on any of them, to take off.
  const existing = useMemo(() => {
    const seen = new Map<string, string>()
    for (const n of names) for (const t of current(n)?.tags ?? []) if (!seen.has(t.toLowerCase())) seen.set(t.toLowerCase(), t)
    return [...seen.values()]
  }, [names, current])

  if (one)
    return (
      <Modal title={tr('Tags for “{names}”', { names: names[0] })} onClose={onClose}>
        <TagEditor disk={disk} path={dir ? `${dir}/${names[0]}` : names[0]} />
        <p className="mt-4 text-side text-faint">{tr('Only you see your tags and colours. Search for them with tag:name.')}</p>
        <div className="mt-4 flex justify-end">
          <Button variant="primary" onClick={onClose}>
            {tr('Done')}
          </Button>
        </div>
      </Modal>
    )

  const apply = async () => {
    setBusy(true)
    try {
      const r = await sharingApi.batchTags({ disk, dir, names, add, remove: [...remove], label: label ?? undefined })
      toast(tr('Tags changed on {changed} items', { changed: r.changed }))
      qc.invalidateQueries({ queryKey: ['tags'] })
      onClose()
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title={tr('Tags for {n} items', { n: names.length })} onClose={onClose}>
      <div className="space-y-4">
        <div>
          <h3 className="mb-1.5 text-read text-faint">{tr('Colour')}</h3>
          <ColorPicker value={label} onChange={setLabel} keep />
        </div>
        <div>
          <h3 className="mb-1.5 flex items-center gap-1.5 text-read text-faint">
            <Tag className="h-4 w-4" /> {tr('Add tags')}
          </h3>
          {add.length > 0 && (
            <div className="mb-2 flex flex-wrap gap-1.5">
              {add.map((t) => (
                <Chip key={t} text={t} onRemove={() => setAdd(add.filter((x) => x !== t))} />
              ))}
            </div>
          )}
          <TagInput exclude={add} onAdd={(tags) => setAdd([...add, ...tags.filter((t) => !add.some((a) => a.toLowerCase() === t.toLowerCase()))])} />
        </div>
        {existing.length > 0 && (
          <div>
            <h3 className="mb-1.5 text-read text-faint">{tr('Take off')}</h3>
            <div className="flex flex-wrap gap-1.5">
              {existing.map((t) => (
                <Chip
                  key={t}
                  text={t}
                  struck={remove.has(t)}
                  onRemove={() =>
                    setRemove((s) => {
                      const n = new Set(s)
                      if (n.has(t)) n.delete(t)
                      else n.add(t)
                      return n
                    })
                  }
                />
              ))}
            </div>
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button variant="primary" busy={busy} disabled={!add.length && !remove.size && label === null} onClick={apply}>
            {tr('Apply to {n} items', { n: names.length })}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
