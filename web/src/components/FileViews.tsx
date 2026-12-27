import { useEffect, useMemo, useRef, useState } from 'react'
import { useWindowVirtualizer } from '@tanstack/react-virtual'
import { EllipsisVertical, Star } from 'lucide-react'
import { thumbUrl, type Entry } from '../api'
import { canOpenArchive, formatBytes, formatShortDate, hasThumb, joinPath, kindLabel, kindOf, type Kind } from '../lib/format'
import FileIcon from './FileIcon'
import VideoScrub from './VideoScrub'
import { useFavorites } from '../lib/favorites'
import { IconButton, Menu, MenuItem, Tick, cx } from './ui'
import { layerOpen } from '../lib/layers'
import { useSlidingList } from '../lib/slide'
import { TagChips } from './Tags'
import { labelDot, useFolderTags } from '../lib/tags'
import { tr, trn } from '../lib/i18n'

export type RowAction = 'download' | 'rename' | 'copy' | 'move' | 'delete' | 'compare' | 'share' | 'edit' | 'extract' | 'compress' | 'duplicate' | 'properties' | 'access' | 'favorite' | 'versions' | 'pdf' | 'tags' | 'request'

type ViewProps = {
  disk: string
  dir: string
  entries: Entry[]
  selected: Set<string>
  selecting: boolean
  canWrite: boolean
  canManage?: boolean // admins: set who can use a folder
  onOpen: (e: Entry) => void
  onToggle: (name: string, ev?: { shiftKey?: boolean }) => void
  // With the details panel open (desktops), a click selects just that item, as
  // in Explorer, and a double-click opens it.
  clickSelects?: boolean
  onPick?: (name: string) => void
  onAction: (a: RowAction, e: Entry) => void
  // The item the keyboard is on.
  cursor: string | null
  onCursor: (name: string) => void
  keysOff?: boolean // a file is open over the list
}

// The arrows, Home and End move from item to item, with Shift selecting on the
// way; Space selects, Enter opens, and the menu key (or Shift+F10) opens the
// item's menu.
function useListKeys(
  { entries, selected, onOpen, onToggle, clickSelects, onPick, cursor, onCursor, keysOff }: ViewProps,
  box: React.RefObject<HTMLDivElement | null>,
  cols: number,
  show: (index: number) => void,
  openMenu: (e: Entry, x: number, y: number) => void,
) {
  useEffect(() => {
    if (keysOff) return
    const onKey = (ev: KeyboardEvent) => {
      const on = ev.target as HTMLElement
      if (layerOpen() || ev.ctrlKey || ev.metaKey || ev.altKey || !entries.length || on.closest('input, textarea, select, [contenteditable], [role=dialog]')) return
      // Without a cursor yet, start from what is selected.
      const at = entries.findIndex((e) => e.name === cursor)
      const from = at >= 0 ? at : entries.findIndex((e) => selected.has(e.name))
      const step = { ArrowDown: cols, ArrowUp: -cols, ArrowRight: cols > 1 ? 1 : 0, ArrowLeft: cols > 1 ? -1 : 0 }[ev.key]
      let to = -1
      if (step) to = from < 0 ? 0 : Math.max(0, Math.min(entries.length - 1, from + step))
      else if (ev.key === 'Home') to = 0
      else if (ev.key === 'End') to = entries.length - 1
      if (to >= 0) {
        ev.preventDefault()
        box.current?.focus({ preventScroll: true }) // from a button clicked before, say
        const name = entries[to].name
        if (ev.shiftKey) for (let i = Math.min(to, Math.max(from, 0)); i <= Math.max(to, from); i++) selected.has(entries[i].name) || onToggle(entries[i].name)
        else if (clickSelects && onPick) onPick(name)
        onCursor(name)
        show(to)
        return
      }
      const e = entries[from]
      if (!e || (on !== document.body && on !== box.current)) return // Enter and Space on a button are its own
      if (ev.key === 'Enter') onOpen(e)
      else if (ev.key === ' ') onToggle(e.name, ev)
      else if (ev.key === 'ContextMenu' || (ev.key === 'F10' && ev.shiftKey)) {
        const r = document.getElementById(itemId(from))?.getBoundingClientRect()
        openMenu(e, r ? r.left + 60 : 100, r ? r.top + 30 : 100)
      } else return
      ev.preventDefault()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  })
}

const itemId = (i: number) => `file-${i}`

// What screen readers and the Tab key need to know of the list as a whole.
// A grid, as rows have buttons of their own: in a list box they would be lost.
function listProps({ entries, cursor, onCursor, selected }: ViewProps, cols = 1) {
  const at = entries.findIndex((e) => e.name === cursor)
  return {
    role: 'grid',
    'aria-rowcount': Math.ceil(entries.length / cols),
    'aria-label': tr('Files'),
    'aria-multiselectable': true,
    'aria-activedescendant': at >= 0 ? itemId(at) : undefined,
    tabIndex: 0,
    onFocus: (ev: React.FocusEvent) => {
      // Reached with the Tab key: show where the keyboard is.
      if (ev.target === ev.currentTarget && at < 0 && entries.length && ev.currentTarget.matches(':focus-visible')) onCursor((entries.find((e) => selected.has(e.name)) ?? entries[0]).name)
    },
  } as const
}

// What is read when the keyboard comes to it.
const spoken = (e: Entry) => [e.name, kindLabel[kindOf(e.name, e.isDir)], (!e.isDir || e.sized) && formatBytes(e.size), formatShortDate(e.mtime)].filter(Boolean).join(', ')

const cursorRing = 'outline-2 -outline-offset-2 outline-accent'

// Thumbnail with a file-type icon as fallback (and while loading fails).
export function Thumb({ disk, path, name, isDir, className, iconClass }: { disk: string; path: string; name: string; isDir: boolean; className: string; iconClass?: string }) {
  const kind: Kind = kindOf(name, isDir)
  const [failed, setFailed] = useState(false)
  useEffect(() => setFailed(false), [disk, path])
  if (!hasThumb(kind, name) || failed) return <FileIcon kind={kind} className={iconClass} />
  return <img src={thumbUrl(disk, path)} alt="" loading="lazy" decoding="async" draggable={false} onError={() => setFailed(true)} className={className} />
}

// Click opens, ctrl/shift-click or a click while selecting toggles, long-press
// (touch) selects, right-click opens the menu. With clickSelects, a click
// selects only that item and a double-click opens.
function useItemHandlers(
  { selecting, onOpen, onToggle, clickSelects, onPick }: Pick<ViewProps, 'selecting' | 'onOpen' | 'onToggle' | 'clickSelects' | 'onPick'>,
  openMenu: (e: Entry, x: number, y: number) => void,
) {
  const press = useRef<{ timer?: ReturnType<typeof setTimeout>; fired: boolean } | null>(null)
  return (e: Entry) => ({
    onClick: (ev: React.MouseEvent) => {
      if (press.current?.fired) return
      if (ev.ctrlKey || ev.metaKey || ev.shiftKey) onToggle(e.name, ev)
      else if (clickSelects && onPick) onPick(e.name)
      else if (selecting) onToggle(e.name, ev)
      else onOpen(e)
    },
    onDoubleClick: () => {
      if (clickSelects) onOpen(e)
    },
    onContextMenu: (ev: React.MouseEvent) => {
      ev.preventDefault()
      openMenu(e, ev.clientX, ev.clientY)
    },
    onTouchStart: () => {
      const p: { fired: boolean; timer?: ReturnType<typeof setTimeout> } = { fired: false }
      p.timer = setTimeout(() => {
        p.fired = true
        navigator.vibrate?.(20)
        onToggle(e.name)
      }, 450)
      press.current = p
    },
    onTouchEnd: () => press.current && clearTimeout(press.current.timer),
    onTouchMove: () => press.current && clearTimeout(press.current.timer),
  })
}

function FavStar({ className }: { className?: string }) {
  return <Star className={cx('inline h-3 w-3 fill-warn align-[-1px] text-warn', className)} aria-label={tr('Favorite')} />
}

const ROW = 60

export function ListView(props: ViewProps) {
  const { disk, dir, entries, selected, selecting, onToggle } = props
  const { isFavorite } = useFavorites()
  const tagsOf = useFolderTags(disk, dir)
  const names = useMemo(() => entries.map((e) => e.name), [entries])
  const ref = useRef<HTMLDivElement>(null)
  const [menu, setMenu] = useState<{ entry: Entry; x: number; y: number } | null>(null)
  const handlers = useItemHandlers(props, (entry, x, y) => setMenu({ entry, x, y }))
  const virt = useWindowVirtualizer({ count: entries.length, estimateSize: () => ROW, overscan: 12, scrollMargin: ref.current?.offsetTop ?? 0, scrollPaddingStart: 60, scrollPaddingEnd: 72 })
  useListKeys(props, ref, 1, (i) => virt.scrollToIndex(i), (entry, x, y) => setMenu({ entry, x, y }))
  useSlidingList(ref, `${disk}/${dir}`, names, (i) => [0, i * ROW])

  return (
    <div ref={ref} {...listProps(props)} className="relative outline-none" style={{ height: virt.getTotalSize() }}>
      {virt.getVirtualItems().map((v) => {
        const e = entries[v.index]
        const isSel = selected.has(e.name)
        return (
          <div
            key={e.name}
            data-index={v.index}
            data-slide={v.index}
            id={itemId(v.index)}
            role="row"
            aria-rowindex={v.index + 1}
            aria-selected={isSel}
            aria-label={spoken(e)}
            className={cx(
              props.cursor === e.name && cursorRing,
              'group absolute inset-x-0 flex h-[60px] cursor-pointer items-center gap-3 border-b border-raised px-2 select-none sm:px-3',
              isSel ? 'bg-wash' : 'hover:bg-raised',
            )}
            style={{ transform: `translateY(${v.start - virt.options.scrollMargin}px)` }}
            {...handlers(e)}
          >
            <div role="gridcell" className="contents">
              <button
                tabIndex={-1}
                aria-label={isSel ? tr('Deselect {name}', { name: e.name }) : tr('Select {name}', { name: e.name })}
                onClick={(ev) => {
                  ev.stopPropagation()
                  onToggle(e.name, ev)
                }}
                className={cx('h-10 w-6 shrink-0 items-center justify-center', selecting ? 'flex' : 'hidden sm:group-hover:flex')}
              >
                <Tick on={isSel} />
              </button>
            </div>
            <div role="gridcell" className="flex min-w-0 flex-1 items-center gap-3">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center">
                <Thumb disk={disk} path={joinPath(dir, e.name)} name={e.name} isDir={e.isDir} className="h-10 w-10 rounded-mark object-cover" />
              </div>
              <div className="min-w-0 flex-1">
                <p className="flex min-w-0 items-center text-read">
                  <span className="max-w-full shrink-0 truncate">{e.name}</span>
                  {e.isLink && <span className="ml-1 shrink-0 text-side text-faint">↪</span>}
                  {isFavorite(disk, joinPath(dir, e.name)) && <FavStar className="ml-1 shrink-0" />}
                  <TagChips {...tagsOf(e.name)} className="ml-1.5 overflow-hidden" narrow />
                </p>
                <p className="text-side text-faint sm:hidden">
                  {formatShortDate(e.mtime)}
                  {(!e.isDir || e.sized) && ` · ${formatBytes(e.size)}`}
                </p>
              </div>
            </div>
            <span role="gridcell" className="hidden w-32 shrink-0 truncate text-side text-faint xl:block">{kindLabel[kindOf(e.name, e.isDir)]}</span>
            <span
              role="gridcell"
              className="hidden w-24 shrink-0 text-right text-side text-faint sm:block"
              title={e.isDir && e.sized ? trn(e.files ?? 0, '{files} file, with everything inside', '{files} files, with everything inside', { files: e.files ?? 0 }) : undefined}
            >
              {!e.isDir || e.sized ? formatBytes(e.size) : ''}
            </span>
            <span role="gridcell" className="hidden w-32 shrink-0 text-right text-side text-faint md:block">{formatShortDate(e.mtime)}</span>
            <div role="gridcell" className="contents">
              <IconButton
                tabIndex={-1}
                label={tr('More actions')}
                onClick={(ev) => {
                  ev.stopPropagation()
                  const r = (ev.currentTarget as HTMLElement).getBoundingClientRect()
                  setMenu({ entry: e, x: r.right, y: r.bottom })
                }}
              >
                <EllipsisVertical className="h-5 w-5" />
              </IconButton>
            </div>
          </div>
        )
      })}
      {menu && (
        <RowMenu
          {...menu}
          canWrite={props.canWrite}
          canManage={props.canManage}
          favorite={isFavorite(disk, joinPath(dir, menu.entry.name))}
          onClose={() => setMenu(null)}
          onOpen={props.onOpen}
          onAction={props.onAction}
        />
      )}
    </div>
  )
}

const LABEL_H = 40

export function GridView(props: ViewProps) {
  const { disk, dir, entries, selected, selecting, onToggle } = props
  const { isFavorite } = useFavorites()
  const tagsOf = useFolderTags(disk, dir)
  const names = useMemo(() => entries.map((e) => e.name), [entries])
  const ref = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  const [menu, setMenu] = useState<{ entry: Entry; x: number; y: number } | null>(null)
  const handlers = useItemHandlers(props, (entry, x, y) => setMenu({ entry, x, y }))

  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setWidth(e.contentRect.width))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  const gap = 8
  const pad = 8
  const minCell = width < 640 ? 105 : 150 // three columns on phones
  const cols = Math.max(2, Math.floor((width - pad * 2 + gap) / (minCell + gap)))
  const cell = width ? (width - pad * 2 - gap * (cols - 1)) / cols : 150
  const rowH = cell + LABEL_H + gap
  const rows = Math.ceil(entries.length / cols)
  const virt = useWindowVirtualizer({ count: rows, estimateSize: () => rowH, overscan: 4, scrollMargin: ref.current?.offsetTop ?? 0, scrollPaddingStart: 60, scrollPaddingEnd: 72 })
  useListKeys(props, ref, cols, (i) => virt.scrollToIndex(Math.floor(i / cols)), (entry, x, y) => setMenu({ entry, x, y }))
  useEffect(() => virt.measure(), [rowH, virt])
  useSlidingList(ref, `${disk}/${dir}`, names, (i) => [pad + (i % cols) * (cell + gap), pad + Math.floor(i / cols) * rowH], width > 0)

  return (
    <div ref={ref} {...listProps(props, cols)} className="relative outline-none" style={{ height: virt.getTotalSize() + pad }}>
      {width > 0 &&
        virt.getVirtualItems().map((v) => (
          <div
            key={v.index}
            data-index={v.index}
            role="row"
            aria-rowindex={v.index + 1}
            className="absolute inset-x-0 flex"
            style={{ transform: `translateY(${v.start - virt.options.scrollMargin + pad}px)`, gap, paddingInline: pad }}
          >
            {entries.slice(v.index * cols, v.index * cols + cols).map((e, i) => {
              const isSel = selected.has(e.name)
              return (
                <div
                  key={e.name}
                  id={itemId(v.index * cols + i)}
                  data-slide={v.index * cols + i}
                  role="gridcell"
                  aria-selected={isSel}
                  aria-label={spoken(e)}
                  className={cx('group relative cursor-pointer rounded-control select-none', props.cursor === e.name && cursorRing)}
                  style={{ width: cell }}
                  {...handlers(e)}
                >
                  <div
                    className={cx(
                      'relative flex items-center justify-center overflow-hidden rounded-control bg-raised',
                      isSel ? 'ring-2 ring-accent' : 'group-hover:ring-1 group-hover:ring-edge',
                    )}
                    style={{ height: cell }}
                  >
                    <Thumb disk={disk} path={joinPath(dir, e.name)} name={e.name} isDir={e.isDir} className="h-full w-full object-cover" iconClass="h-14 w-14" />
                    {!e.isDir && kindOf(e.name) === 'video' && <VideoScrub disk={disk} path={joinPath(dir, e.name)} />}
                  </div>
                  <p className="mt-1 truncate px-0.5 text-side" title={e.name} style={{ height: LABEL_H - 8 }}>
                    {isFavorite(disk, joinPath(dir, e.name)) && <FavStar className="mr-1" />}
                    {labelDot(tagsOf(e.name)?.label) && (
                      <span className={cx('mr-1 inline-block h-2.5 w-2.5 rounded-full align-[-1px]', labelDot(tagsOf(e.name)?.label))} aria-label={tr('{label} label', { label: tagsOf(e.name)?.label })} />
                    )}
                    {e.name}
                    <span className="block text-tiny text-faint">{e.isDir && !e.sized ? formatShortDate(e.mtime) : formatBytes(e.size)}</span>
                  </p>
                  <button
                    tabIndex={-1}
                    aria-label={isSel ? tr('Deselect {name}', { name: e.name }) : tr('Select {name}', { name: e.name })}
                    onClick={(ev) => {
                      ev.stopPropagation()
                      onToggle(e.name, ev)
                    }}
                    className={cx('absolute top-1 left-1 h-8 w-8 items-center justify-center', selecting || isSel ? 'flex' : 'hidden sm:group-hover:flex')}
                  >
                    <Tick on={isSel} />
                  </button>
                </div>
              )
            })}
          </div>
        ))}
      {menu && (
        <RowMenu
          {...menu}
          canWrite={props.canWrite}
          canManage={props.canManage}
          favorite={isFavorite(disk, joinPath(dir, menu.entry.name))}
          onClose={() => setMenu(null)}
          onOpen={props.onOpen}
          onAction={props.onAction}
        />
      )}
    </div>
  )
}

function RowMenu({
  entry,
  x,
  y,
  canWrite,
  canManage,
  favorite,
  onClose,
  onOpen,
  onAction,
}: {
  entry: Entry
  x: number
  y: number
  canWrite: boolean
  canManage?: boolean
  favorite: boolean
  onClose: () => void
  onOpen: (e: Entry) => void
  onAction: (a: RowAction, e: Entry) => void
}) {
  const items: [string, () => void, boolean?][] = [
    [entry.isDir ? tr('Open') : tr('Preview'), () => onOpen(entry)],
    ...(kindOf(entry.name, entry.isDir) === 'text' ? ([[canWrite ? tr('Edit') : tr('Open in editor'), () => onAction('edit', entry)]] as [string, () => void][]) : []),
    ...(!entry.isDir && /\.pdf$/i.test(entry.name) ? ([[tr('PDF tools…'), () => onAction('pdf', entry)]] as [string, () => void][]) : []),
    [favorite ? tr('Remove from favorites') : tr('Add to favorites'), () => onAction('favorite', entry)],
    [tr('Tags and colour…'), () => onAction('tags', entry)],
    [entry.isDir ? tr('Download as zip') : tr('Download'), () => onAction('download', entry)],
    [tr('Share…'), () => onAction('share', entry)],
    ...(entry.isDir && canWrite ? ([[tr('Request files…'), () => onAction('request', entry)]] as [string, () => void][]) : []),
    [tr('Copy to…'), () => onAction('copy', entry)],
    [tr('Compare with…'), () => onAction('compare', entry)],
    ...(canWrite
      ? ([
          ...(!entry.isDir && canOpenArchive(entry.name) ? [[tr('Extract here'), () => onAction('extract', entry)]] : []),
          [tr('Compress…'), () => onAction('compress', entry)],
          [tr('Duplicate'), () => onAction('duplicate', entry)],
          [tr('Move to…'), () => onAction('move', entry)],
          [tr('Rename'), () => onAction('rename', entry)],
          [tr('Move to trash'), () => onAction('delete', entry), true],
        ] as [string, () => void, boolean?][])
      : []),
    ...(canManage && entry.isDir ? ([[tr('Who can use it…'), () => onAction('access', entry)]] as [string, () => void][]) : []),
    ...(!entry.isDir ? ([[tr('Versions…'), () => onAction('versions', entry)]] as [string, () => void][]) : []),
    [tr('Properties'), () => onAction('properties', entry)],
  ]
  return (
    <Menu onClose={onClose} label={tr('Actions for {name}', { name: entry.name })} at={{ x, y }} className="w-52">
      <p className="truncate border-b border-lift px-3 py-2 text-side text-faint">{entry.name}</p>
      {items.map(([label, fn, danger]) => (
        <MenuItem
          key={label}
          danger={danger}
          onClick={(ev) => {
            ev.stopPropagation()
            onClose()
            fn()
          }}
        >
          {label}
        </MenuItem>
      ))}
    </Menu>
  )
}
