import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, ChevronRight, FilePlus, Link2, NotebookText, Search } from 'lucide-react'
import { api, ApiError, type NotesList } from '../api'
import { joinPath, parentOf } from '../lib/format'
import { fuzzy, resolve, scrollToHeading, setPendingHeading, stem, takePendingHeading } from '../lib/wikilinks'
import type { WikiOptions } from './Markdown'
import { Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'
import { rich, tr, trn } from '../lib/i18n'

const Markdown = lazy(() => import('./Markdown'))

// What the file list offers notes and PDF tools: where they are, and how to
// open another file.
export type DocsHost = {
  disk: string
  dir: string // the folder shown
  canWrite: boolean
  openPath: (path: string, opts?: { edit?: boolean }) => void // a disk path
  onChanged: () => void
  pdfTools?: (name: string) => void
}

const useNotes = (disk: string, path: string, enabled = true) =>
  useQuery({ queryKey: ['notes', disk, path], queryFn: () => api.notes(disk, path), staleTime: 30_000, enabled, retry: false })

// A name typed in a link, as a file name.
const fileStem = (s: string) =>
  s
    .replace(/[\\/:*?"<>|\x00-\x1f]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/^\.+/, '')

// createNote makes a note for a link that leads nowhere yet, with the
// folders on its way, and answers its disk path.
async function createNote(disk: string, dir: string, target: string): Promise<string> {
  const parts = target.replaceAll('\\', '/').split('/').map(fileStem).filter(Boolean)
  const name = parts.pop()
  if (!name) throw new Error(tr('That link has no name.'))
  let at = dir
  for (const p of parts) {
    try {
      await api.mkdir(disk, at, p)
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 409)) throw e
    }
    at = joinPath(at, p)
  }
  const file = /\.(md|markdown)$/i.test(name) ? name : `${name}.md`
  await api.newFile(disk, at, file, `# ${stem(file)}\n\n`)
  return joinPath(at, file)
}

// useWiki gives the Markdown view what it needs to show and follow links
// from the note at notePath.
function useWiki(host: DocsHost, notePath: string, list: NotesList | undefined, container: React.RefObject<HTMLElement | null>): WikiOptions {
  const dialogs = useDialogs()
  const toast = useToast()
  const qc = useQueryClient()
  return useMemo(() => {
    const paths = list?.notes.map((n) => n.path) ?? []
    const from = list?.note ?? ''
    return {
      exists: (t) => !list || resolve(t, from, paths) !== null,
      onOpen: async (target, heading) => {
        if (!target) {
          scrollToHeading(container.current, heading)
          return
        }
        if (!list) return
        const to = resolve(target, from, paths)
        if (to) {
          const full = joinPath(list.root, to)
          if (full === notePath) scrollToHeading(container.current, heading)
          else {
            setPendingHeading(full, heading)
            host.openPath(full)
          }
          return
        }
        // Not there yet: offer to make it. "folder/Name" goes from the notes
        // root, a plain name next to this note.
        const dir = target.includes('/') ? list.root : parentOf(notePath)
        const label = target.split('/').pop()
        const ok = await dialogs.confirm({
          title: tr('Create this note?'),
          message: (
            <>
              {rich('There’s no note called “{label}” yet. Make <b>{label2}.md</b> in {x} and open it to write?', { label, label2: fileStem(label ?? ''), x: target.includes('/') ? `“${joinPath(dir, parentOf(target)) || host.disk}”` : tr('this folder'), b: (x) => <b>{x}</b> })}
            </>
          ),
          confirm: tr('Create note'),
        })
        if (!ok) return
        try {
          const p = await createNote(host.disk, dir, target)
          qc.invalidateQueries({ queryKey: ['notes', host.disk] })
          host.onChanged()
          host.openPath(p, { edit: true })
        } catch (e) {
          toast(errorText(e), 'error')
        }
      },
    }
  }, [list, notePath, host, dialogs, toast, qc, container])
}

// NoteView is a Markdown note with its [[links]] followed, and the notes
// that link to it underneath.
export function NoteView({ host, name, mtime, text, resolveHref }: { host: DocsHost; name: string; mtime: string; text: string; resolveHref: (href: string) => string }) {
  const notePath = joinPath(host.dir, name)
  const notes = useNotes(host.disk, notePath)
  const ref = useRef<HTMLDivElement>(null)
  const wiki = useWiki(host, notePath, notes.data, ref)
  useEffect(() => {
    const h = takePendingHeading(notePath)
    if (h) requestAnimationFrame(() => scrollToHeading(ref.current, h))
  }, [notePath])
  return (
    <div ref={ref} className="min-h-0 flex-1 overflow-auto bg-ground p-4 text-soft">
      <div className="mx-auto max-w-3xl">
        <Suspense fallback={<Spinner className="h-6 w-6" />}>
          <Markdown text={text} resolve={resolveHref} wiki={wiki} />
        </Suspense>
        <BacklinksPanel host={host} notePath={notePath} mtime={mtime} />
      </div>
    </div>
  )
}

// For the editor: wiki options for its Markdown preview (links show as found
// or missing; following them is left to the preview) and the names offered
// after [[: a note's name, or its path where two notes share the name.
export function useEditorNotes(disk: string, notePath: string, enabled: boolean): { wiki?: WikiOptions; names: string[] } {
  const notes = useNotes(disk, notePath, enabled)
  return useMemo(() => {
    const list = notes.data
    if (!list) return { names: [] }
    const paths = list.notes.map((n) => n.path)
    const count = new Map<string, number>()
    for (const n of list.notes) count.set(stem(n.name).toLowerCase(), (count.get(stem(n.name).toLowerCase()) ?? 0) + 1)
    const names = list.notes
      .filter((n) => n.path !== list.note)
      .map((n) => ((count.get(stem(n.name).toLowerCase()) ?? 0) > 1 ? stem(n.path) : stem(n.name)))
    return { wiki: { exists: (t) => resolve(t, list.note, paths) !== null, onOpen: () => {} }, names }
  }, [notes.data])
}

function BacklinksPanel({ host, notePath, mtime }: { host: DocsHost; notePath: string; mtime: string }) {
  const [open, setOpen] = useState(true)
  const q = useQuery({ queryKey: ['backlinks', host.disk, notePath, mtime], queryFn: () => api.backlinks(host.disk, notePath), staleTime: 30_000, retry: false })
  const list = q.data?.backlinks ?? []
  return (
    <section aria-label={tr('Backlinks')} className="mt-10 border-t border-lift pt-3 text-read">
      <button onClick={() => setOpen((o) => !o)} className="flex items-center gap-1 text-faint hover:text-soft" aria-expanded={open}>
        {open ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />}
        <Link2 className="h-4 w-4" />
        {q.isLoading ? tr('Looking for links here…') : q.isError ? tr('Links here couldn’t be found') : list.length ? trn(list.length, 'Linked from {n} note', 'Linked from {n} notes') : tr('No other notes link here')}
      </button>
      {open && list.length > 0 && q.data && (
        <ul className="mt-2 space-y-2">
          {list.map((b) => {
            const full = joinPath(q.data.root, b.path)
            const folder = parentOf(b.path)
            return (
              <li key={b.path}>
                <button onClick={() => host.openPath(full)} className="w-full rounded-control border border-lift bg-raised/60 px-3 py-2 text-left hover:border-accent">
                  <span className="font-medium text-accent">{stem(b.name)}</span>
                  {folder && <span className="ml-2 text-side text-faint">{folder}</span>}
                  {b.lines.map((l) => (
                    <span key={l.line} className="mt-1 block truncate text-side text-faint" title={tr('Line {line}', { line: l.line })}>
                      {l.text}
                    </span>
                  ))}
                </button>
              </li>
            )
          })}
        </ul>
      )}
      {q.data?.truncated && <p className="mt-2 text-side text-faint">{tr('There are a lot of notes here; some weren’t looked at.')}</p>}
    </section>
  )
}

// useNotesShortcut calls open on Ctrl+K / Cmd+K.
export function useNotesShortcut(enabled: boolean, open: () => void) {
  const fn = useRef(open)
  fn.current = open
  useEffect(() => {
    if (!enabled) return
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') {
        if (e.target instanceof Element && e.target.closest('.cm-editor, [role=dialog] input')) return
        e.preventDefault()
        fn.current()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [enabled])
}

// A button (and Ctrl+K) that opens the quick switcher.
export function NotesButton({ host, from, className, shortcut = true }: { host: DocsHost; from: string; className?: string; shortcut?: boolean }) {
  const [open, setOpen] = useState(false)
  useNotesShortcut(shortcut && !open, () => setOpen(true))
  return (
    <>
      <button onClick={() => setOpen(true)} className={cx('flex items-center gap-1 rounded-mark px-1.5 py-0.5 hover:bg-lift hover:text-soft', className)} title={tr('Find a note (Ctrl+K)')}>
        <NotebookText className="h-3.5 w-3.5" /> {tr('Notes')}
      </button>
      {open && <QuickSwitcher host={host} from={from} onClose={() => setOpen(false)} />}
    </>
  )
}

const MAX_SHOWN = 50

// QuickSwitcher lists the notes in the notes root of from (a note or a
// folder), found by a few letters of their name; Enter opens one.
export function QuickSwitcher({ host, from, onClose }: { host: DocsHost; from: string; onClose: () => void }) {
  const notes = useNotes(host.disk, from)
  const toast = useToast()
  const qc = useQueryClient()
  const [text, setText] = useState('')
  const [sel, setSel] = useState(0)
  const listRef = useRef<HTMLUListElement>(null)
  const list = notes.data
  const items = useMemo(() => {
    if (!list) return []
    const all = list.notes.map((n) => ({ ...n, score: fuzzy(text, n.path) }))
    const found = all.filter((n) => n.score >= 0)
    if (text.trim()) found.sort((a, b) => b.score - a.score)
    else found.sort((a, b) => b.mtime.localeCompare(a.mtime)) // most recently changed first
    return found.slice(0, MAX_SHOWN)
  }, [list, text])
  const name = fileStem(text)
  const exact = items.some((n) => stem(n.name).toLowerCase() === name.toLowerCase())
  const canCreate = host.canWrite && !!name && !exact && !!list
  const count = items.length + (canCreate ? 1 : 0)
  // Notes are made in the folder shown when it's inside the notes root.
  const createDir = list && (host.dir === list.root || host.dir.startsWith(list.root ? list.root + '/' : '')) ? host.dir : (list?.root ?? host.dir)

  useEffect(() => setSel(0), [text])
  useEffect(() => {
    listRef.current?.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' })
  }, [sel])

  const choose = async (i: number) => {
    if (!list) return
    if (i < items.length) {
      onClose()
      host.openPath(joinPath(list.root, items[i].path))
      return
    }
    if (!canCreate) return
    try {
      const p = await createNote(host.disk, createDir, name)
      qc.invalidateQueries({ queryKey: ['notes', host.disk] })
      host.onChanged()
      onClose()
      host.openPath(p, { edit: true })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  const rootLabel = list ? (list.root ? list.root.split('/').pop() : host.disk) : ''
  return (
    <Modal title={tr('Find a note')} onClose={onClose}>
      {/* Keys pressed in the switcher stay here (not the preview behind it). */}
      <div
        onKeyDown={(e) => {
          e.stopPropagation()
          if (e.key === 'Escape') onClose()
        }}
      >
      <div className="relative">
        <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-faint" />
        <input
          autoFocus
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder={tr('Type part of a note’s name')}
          aria-label={tr('Note name')}
          aria-controls="note-switcher-list"
          className="field w-full pr-3 pl-9"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') {
              e.preventDefault()
              setSel((s) => Math.min(s + 1, count - 1))
            } else if (e.key === 'ArrowUp') {
              e.preventDefault()
              setSel((s) => Math.max(s - 1, 0))
            } else if (e.key === 'Enter') {
              e.preventDefault()
              choose(sel)
            }
          }}
        />
      </div>
      {notes.isLoading && <Spinner className="mx-auto my-6 h-6 w-6" />}
      {notes.isError && <p className="mt-4 text-read text-bad">{errorText(notes.error)}</p>}
      {list && (
        <>
          <ul ref={listRef} id="note-switcher-list" role="listbox" aria-label={tr('Notes')} className="mt-3 max-h-[50dvh] overflow-y-auto">
            {items.map((n, i) => {
              const folder = parentOf(n.path)
              return (
                <li key={n.path} role="option" aria-selected={i === sel}>
                  <button
                    onMouseEnter={() => setSel(i)}
                    onClick={() => choose(i)}
                    className={cx('flex w-full items-baseline gap-2 rounded-control px-3 py-2 text-left text-read', i === sel ? 'bg-wash text-ink' : 'text-soft')}
                  >
                    <span className="truncate font-medium">{stem(n.name)}</span>
                    {folder && <span className="ml-auto shrink-0 truncate text-side text-faint">{folder}</span>}
                  </button>
                </li>
              )
            })}
            {canCreate && (
              <li role="option" aria-selected={sel === items.length}>
                <button
                  onMouseEnter={() => setSel(items.length)}
                  onClick={() => choose(items.length)}
                  className={cx('flex w-full items-center gap-2 rounded-control px-3 py-2 text-left text-read', sel === items.length ? 'bg-wash text-ink' : 'text-soft')}
                >
                  <FilePlus className="h-4 w-4" /> {tr('Create “{name}”', { name })}
                </button>
              </li>
            )}
          </ul>
          {!items.length && !canCreate && <p className="py-6 text-center text-read text-faint">{list.notes.length ? tr('No note matches.') : tr('No notes here yet.')}</p>}
          <p className="mt-3 border-t border-lift pt-2 text-side text-faint">
            {list.marker
              ? tr('Notes in “{rootLabel}” and the folders inside it.', { rootLabel })
              : tr('Notes in “{rootLabel}” and the folders inside it. To link notes across a bigger folder, put an empty file named .notes in it.', { rootLabel })}
            {list.truncated && tr(' Not every note is listed: there are too many.')}
          </p>
        </>
      )}
      </div>
    </Modal>
  )
}
