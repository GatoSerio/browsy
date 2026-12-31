import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Archive,
  ArrowDownAZ,
  ArrowLeftRight,
  ArrowLeft,
  ChefHat,
  ChevronRight,
  Copy,
  CopyPlus,
  Download,
  FilePlus,
  FolderInput,
  FolderOutput,
  FolderPlus,
  FolderUp,
  Images,
  Info,
  Link2,
  Merge,
  NotebookText,
  MoreVertical,
  PanelRight,
  LayoutGrid,
  List as ListIcon,
  Pencil,
  RefreshCw,
  ListFilter,
  ShieldCheck,
  Star,
  SquareCheck,
  Tag,
  Trash2,
  Upload,
} from 'lucide-react'
import { api, ApiError, diskSource, rawUrl, zipUrl, type Conflict, type Entry, type SharedFolder, type User } from '../api'
import { useEnqueue } from '../lib/activity'
import { useFavorites } from '../lib/favorites'
import { canOpenArchive, formatBytes, joinPath, kindOf, parentOf } from '../lib/format'
import { isCook, recipeTemplate } from '../lib/cooklang'
import { Button, IconButton, Menu, MenuItem, Modal, Spinner, Waiting, cx, errorText, useDialogs, useToast } from '../components/ui'
import { GridView, ListView } from '../components/FileViews'
import FolderPicker from '../components/FolderPicker'
import PathPicker from '../components/PathPicker'
import { compareUrl } from '../lib/urls'
import Preview from '../components/Preview'
import ShareDialog from '../components/ShareDialog'
import { CompressDialog, PropertiesDialog, VersionsDialog } from '../components/FileTools'
import FolderAccess from '../components/FolderAccess'
import DetailsPanel from '../components/DetailsPanel'
import TagsDialog from '../components/Tags'
import UploadRequestDialog from '../components/UploadRequestDialog'
import { useFolderTags } from '../lib/tags'
import { layerOpen } from '../lib/layers'
import { useTitle } from '../lib/useTitle'

// The editor brings CodeMirror with it: loaded when a file is first edited.
const TextEditor = lazy(() => import('../components/TextEditor'))
const RecipeLibrary = lazy(() => import('../components/RecipeLibrary'))
// Documents: notes with [[links]] and the PDF tools.
import { fold } from '../lib/fold'
const PdfTools = lazy(() => import('../components/PdfTools'))
import { QuickSwitcher, useNotesShortcut, type DocsHost } from '../components/Notes'
import { Chosen } from '../components/Dock'
import Person from '../components/Person'
import { locale, tr, trn } from '../lib/i18n'
import { count } from '../lib/counts'
const isPdf = (name: string) => /\.pdf$/i.test(name)
const PhotoLibrary = lazy(() => import('../components/PhotoLibrary'))

type SortKey = 'name' | 'size' | 'mtime'
type Sort = { key: SortKey; dir: 1 | -1 }

const collator = new Intl.Collator(locale, { numeric: true, sensitivity: 'base' })

export function filesUrl(disk: string, path: string) {
  const p = path ? '/' + path.split('/').map(encodeURIComponent).join('/') : ''
  return `/files/${encodeURIComponent(disk)}${p}`
}

function loadSort(): Sort {
  try {
    return JSON.parse(localStorage.getItem('browsy.sort') ?? '') as Sort
  } catch {
    return { key: 'name', dir: 1 }
  }
}

// Where a folder is seen from at the top level: inside My files, inside a
// shared folder, or else on its disk. Admins who see the home folders' disk
// still get My files for their own.
function viewBase(disk: string, path: string, user: User, shared: SharedFolder[]): { path: string; label: string } {
  const inside = (p: string) => path === p || path.startsWith(p + '/')
  if (user.home && user.home.disk === disk && inside(user.home.path)) return { path: user.home.path, label: tr('My files') }
  for (const f of shared) if (f.isDir && !f.hidden && f.disk === disk && inside(f.path)) return { path: f.path, label: f.name }
  return { path: '', label: disk }
}

export default function Browser({ user }: { user: User }) {
  const params = useParams()
  const disk = params.disk!
  const path = (params['*'] ?? '').replace(/\/+$/, '')
  const navigate = useNavigate()
  const [search, setSearch] = useSearchParams()
  // Files open over the folder, each in its own step of the browser's history.
  // Closing goes back past those steps, so that Back then leaves the folder
  // instead of opening the file again. A page that started on a file (a link,
  // a search result) has none.
  const location = useLocation()
  const steps = (location.state as { steps?: number } | null)?.steps ?? 0
  const openFile = useCallback((q: Record<string, string>) => setSearch(q, { state: { steps: steps + 1 } }), [setSearch, steps])
  const swapFile = useCallback((q: Record<string, string>) => setSearch(q, { replace: true, state: { steps } }), [setSearch, steps])
  const closeFile = useCallback(() => (steps ? navigate(-steps) : setSearch({}, { replace: true })), [navigate, setSearch, steps])
  const viewing = search.get('view')
  const editing = search.get('edit')
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const enqueue = useEnqueue()
  const { isFavorite, toggle: toggleFavorite } = useFavorites()
  const shared = useQuery({ queryKey: ['shared-with-me'], queryFn: api.sharedWithMe, enabled: user.role !== 'admin', staleTime: 60_000 })
  // A file looked at for a moment goes to Recent (not each photo swiped past).
  const opened = viewing ?? editing
  useEffect(() => {
    if (!opened) return
    const t = setTimeout(() => {
      api
        .recentOpened(disk, joinPath(path, opened))
        .then(() => qc.invalidateQueries({ queryKey: ['recent'] }))
        .catch(() => {})
    }, 1500)
    return () => clearTimeout(t)
  }, [disk, path, opened, qc])

  // Folder sizes still being worked out on the server: ask again shortly.
  const list = useQuery({ queryKey: ['list', disk, path], queryFn: () => api.list(disk, path), refetchInterval: (q) => (q.state.data?.sizesPending ? 1500 : false) })
  const [sort, setSortState] = useState<Sort>(loadSort)
  const [view, setViewState] = useState<'list' | 'grid'>(() => (localStorage.getItem('browsy.view') === 'grid' ? 'grid' : 'list'))
  const setView = (v: 'list' | 'grid') => {
    setViewState(v)
    localStorage.setItem('browsy.view', v)
  }
  const FilesView = view === 'grid' ? GridView : ListView
  // Folders of recipes can be shown as a library of cards.
  const [library, setLibraryState] = useState(() => localStorage.getItem('browsy.recipes') === '1')
  const setLibrary = (on: boolean) => {
    setLibraryState(on)
    localStorage.setItem('browsy.recipes', on ? '1' : '0')
  }
  // The details panel, on screens wide enough for it (1024 px and up).
  const [details, setDetailsState] = useState(() => localStorage.getItem('browsy.details') === '1')
  const toggleDetails = () => {
    setDetailsState(!details)
    localStorage.setItem('browsy.details', details ? '0' : '1')
  }
  const wide = useWide()
  const panelOn = details && wide
  const [filter, setFilter] = useState('')
  const [showFilter, setShowFilter] = useState(false)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [anchor, setAnchor] = useState<string | null>(null)
  const [cursor, setCursor] = useState<string | null>(null) // where the keyboard is
  const [picker, setPicker] = useState<{ op: 'copy' | 'move'; names: string[] } | null>(null)
  const [comparing, setComparing] = useState<Entry | null>(null)
  const [sharing, setSharing] = useState<Entry | null>(null)
  const [compressing, setCompressing] = useState<string[] | null>(null)
  const [props, setProps] = useState<string | null>(null)
  const [versionsOf, setVersionsOf] = useState<string | null>(null)
  const [accessOf, setAccessOf] = useState<string | null>(null) // admins: folder whose access is open
  const [tagging, setTagging] = useState<string[] | null>(null) // names whose tags are being changed
  const [requesting, setRequesting] = useState<Entry | null>(null) // folder to ask for files into
  const tagsOf = useFolderTags(disk, path)
  const [selMore, setSelMore] = useState(false)
  const [folderMore, setFolderMore] = useState(false) // phones: the folder's less used buttons
  const [uploadConflict, setUploadConflict] = useState<{ files: { file: File; name: string }[]; clashes: string[] } | null>(null)
  const [dragging, setDragging] = useState(false)
  const fileInput = useRef<HTMLInputElement>(null)
  const folderInput = useRef<HTMLInputElement>(null)

  // Reset per-folder state when the folder changes.
  useEffect(() => {
    setSelected(new Set())
    setCursor(null)
    setFilter('')
    setShowFilter(false)
  }, [disk, path])

  // What is gone (deleted elsewhere, moved) is no longer selected.
  useEffect(() => {
    if (!list.data) return
    const there = new Set(list.data.entries.map((e) => e.name))
    setSelected((s) => ([...s].every((n) => there.has(n)) ? s : new Set([...s].filter((n) => there.has(n)))))
  }, [list.data])

  // A closed filter filters nothing.
  const toggleFilter = () => {
    setFilter('')
    setShowFilter(!showFilter)
  }

  const setSort = (s: Sort) => {
    setSortState(s)
    localStorage.setItem('browsy.sort', JSON.stringify(s))
  }

  const entries = useMemo(() => {
    const all = list.data?.entries ?? []
    const f = fold(filter.trim())
    const shown = f ? all.filter((e) => fold(e.name).includes(f)) : all
    // Dates read once, not at every comparison.
    const at = new Map(sort.key === 'mtime' ? shown.map((e) => [e, Date.parse(e.mtime)]) : [])
    return [...shown].sort((a, b) => {
      if (a.isDir !== b.isDir) return a.isDir ? -1 : 1
      let c = 0
      if (sort.key === 'size') c = a.size - b.size
      else if (sort.key === 'mtime') c = at.get(a)! - at.get(b)!
      if (c === 0) c = collator.compare(a.name, b.name)
      return c * sort.dir
    })
  }, [list.data, filter, sort])

  const canWrite = list.data?.canWrite ?? false
  const recipeFolder = (list.data?.entries ?? []).some((e) => !e.isDir && isCook(e.name)) || /recip|receit|recet|rezept|cook|cozinha|kitchen/i.test(path.split('/').pop() || disk)
  // Folders of photos can be shown by date taken, or on a map (?photos=1).
  const photoFolder = (list.data?.entries ?? []).some((e) => !e.isDir && kindOf(e.name) === 'image') || /photo|foto|picture|pics|camera|dcim|imag|bilder|album/i.test(path.split('/').pop() || disk)
  const photosOn = search.get('photos') === '1' && photoFolder && !filter
  const libraryOn = library && recipeFolder && !filter && !photosOn
  const selNames = entries.filter((e) => selected.has(e.name)).map((e) => e.name)
  const selecting = selNames.length > 0

  const refresh = useCallback(() => qc.invalidateQueries({ queryKey: ['list', disk, path] }), [qc, disk, path])

  // ---- documents: notes and PDF tools ----
  const [pdfTools, setPdfTools] = useState<string[] | null>(null)
  const [switcher, setSwitcher] = useState(false)
  const hasNotes = (list.data?.entries ?? []).some((e) => !e.isDir && /\.(md|markdown)$/i.test(e.name))
  useNotesShortcut(!viewing && !editing && !switcher && !pdfTools, () => setSwitcher(true))
  const docs = useMemo<DocsHost>(
    () => ({
      disk,
      dir: path,
      canWrite,
      openPath: (p, o) => {
        const dir = parentOf(p)
        const name = p.slice(dir ? dir.length + 1 : 0)
        const q: Record<string, string> = o?.edit ? { edit: name } : { view: name }
        if (dir === path) openFile(q)
        else navigate(`${filesUrl(disk, dir)}?${new URLSearchParams(q)}`)
      },
      onChanged: refresh,
      pdfTools: (name) => {
        closeFile()
        setPdfTools([name])
      },
    }),
    [disk, path, canWrite, openFile, closeFile, navigate, refresh],
  )

  const open = (e: Entry) => {
    if (e.isDir) navigate(filesUrl(disk, joinPath(path, e.name)))
    else openFile({ view: e.name })
  }

  const toggle = (name: string, ev?: { shiftKey?: boolean }) => {
    setSelected((prev) => {
      const next = new Set(prev)
      if (ev?.shiftKey && anchor) {
        const a = entries.findIndex((e) => e.name === anchor)
        const b = entries.findIndex((e) => e.name === name)
        if (a >= 0 && b >= 0) {
          for (let i = Math.min(a, b); i <= Math.max(a, b); i++) next.add(entries[i].name)
          return next
        }
      }
      if (next.has(name)) next.delete(name)
      else next.add(name)
      return next
    })
    setAnchor(name)
  }

  // ---- actions ----
  const run = async (fn: () => Promise<unknown>, ok?: string) => {
    try {
      await fn()
      if (ok) toast(ok)
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      refresh()
    }
  }

  const newFolder = async () => {
    const name = await dialogs.prompt({ title: tr('New folder'), label: tr('Folder name'), confirm: tr('Create') })
    if (name) run(() => api.mkdir(disk, path, name))
  }

  // A new text file opens straight in the editor.
  const newFile = async () => {
    const name = await dialogs.prompt({
      title: tr('New text file'),
      label: tr('File name'),
      value: 'Notes.md',
      confirm: tr('Create'),
      selectStem: true,
      message: tr('End the name with .md for Markdown, or .cook for a recipe.'),
    })
    if (!name) return
    try {
      // A new recipe starts with an example of how one is written.
      await api.newFile(disk, path, name, isCook(name) ? recipeTemplate(name) : '')
      refresh()
      openFile({ edit: name })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }

  const rename = async (name: string) => {
    const to = await dialogs.prompt({ title: tr('Rename'), label: tr('New name'), value: name, confirm: tr('Rename'), selectStem: true })
    if (to && to !== name)
      run(async () => {
        await api.rename(disk, path, name, to)
        setSelected(new Set())
      })
  }

  const remove = async (names: string[]) => {
    const what = names.length === 1 ? `“${names[0]}”` : tr('{n} items', { n: names.length })
    const ok = await dialogs.confirm({
      title: tr('Move to trash?'),
      message: <>{tr('{what} will be moved to the trash. You can restore it from the Trash page.', { what })}</>,
      confirm: tr('Move to trash'),
      danger: true,
      undoable: true,
    })
    if (!ok) return false
    let done = false
    await run(async () => {
      const { trashIds } = await api.remove(disk, path, names)
      done = true
      setSelected(new Set())
      toast(names.length === 1 ? tr('Moved to trash') : tr('{n} items moved to trash', { n: names.length }), 'info', { label: tr('Undo'), run: () => undo(trashIds) })
    })
    return done
  }

  const undo = async (ids: string[]) => {
    try {
      const { restored } = await api.restore(ids)
      toast(restored.length === 1 ? tr('Put back') : tr('{n} items put back', { n: restored.length }))
    } catch (e) {
      toast(errorText(e), 'error')
    }
    for (const key of ['list', 'trash']) qc.invalidateQueries({ queryKey: [key] })
  }

  // From the preview: goes on to the next file (or the one before).
  const removeOpen = async (name: string) => {
    const files = entries.filter((e) => !e.isDir)
    const i = files.findIndex((e) => e.name === name)
    const then = files[i + 1] ?? files[i - 1]
    if (!(await remove([name]))) return
    if (then) swapFile({ view: then.name })
    else closeFile()
  }

  const extract = (name: string) =>
    run(async () => {
      const r = await api.archiveExtract(disk, joinPath(path, name))
      toast(tr('Extracting to “{folder}”… see Activity for progress', { folder: r.folder }))
    })

  // A copy in the same folder, named "name (1).ext".
  const duplicate = (names: string[]) =>
    run(async () => {
      await api.transfer({ op: 'copy', disk, dir: path, names, destDisk: disk, destDir: path, conflict: 'rename' })
      setSelected(new Set())
    }, tr('Duplicating… see Activity for progress'))

  const download = (names: string[]) => {
    const one = entries.find((e) => e.name === names[0])
    const url = names.length === 1 && one && !one.isDir ? rawUrl(disk, joinPath(path, names[0]), true) : zipUrl(disk, path, names)
    const a = document.createElement('a')
    a.href = url
    a.rel = 'noopener'
    document.body.appendChild(a)
    a.click()
    a.remove()
  }

  const startUpload = (files: { file: File; name: string }[]) => {
    if (!files.length) return
    if (!canWrite) return toast(list.data?.readOnly ? tr('This disk is mounted read-only') : tr('You have read-only access to this disk'), 'error')
    const existing = new Set(list.data?.entries.map((e) => e.name))
    const clashes = [...new Set(files.map((f) => f.name.split('/')[0]).filter((n) => existing.has(n)))]
    if (clashes.length) setUploadConflict({ files, clashes })
    else enqueue(disk, path, files, 'rename')
  }

  const onPick = (fl: FileList | null) => {
    if (!fl) return
    startUpload([...fl].map((f) => ({ file: f, name: f.webkitRelativePath || f.name })))
  }

  // ---- drag and drop (desktop) ----
  const onDrop = async (e: React.DragEvent) => {
    e.preventDefault()
    setDragging(false)
    if (viewing || editing || !e.dataTransfer.types.includes('Files')) return
    const items = [...e.dataTransfer.items]
    const entriesDT = items.map((i) => i.webkitGetAsEntry?.()).filter(Boolean) as FileSystemEntry[]
    if (entriesDT.length) startUpload(await readDropped(entriesDT))
    else startUpload([...e.dataTransfer.files].map((f) => ({ file: f, name: f.name })))
  }

  // One folder up, or to the top level from where the folder starts there.
  const up = () => navigate(path && path !== base.path ? filesUrl(disk, parentOf(path)) : matchMedia('(min-width: 48rem)').matches ? '/' : '/files')

  // ---- keyboard shortcuts ----
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (viewing || editing || (e.target as HTMLElement).closest('input, textarea, select, [role=dialog]') || layerOpen()) return
      const names = selNames.length ? selNames : cursor && entries.some((x) => x.name === cursor) ? [cursor] : []
      if ((e.ctrlKey || e.metaKey) && e.key === 'a') {
        e.preventDefault()
        setSelected(new Set(entries.map((x) => x.name)))
      } else if (e.key === 'Escape') {
        setSelected(new Set())
        setCursor(null)
      } else if (e.key === 'Delete' && names.length && canWrite) remove(names)
      else if (e.key === 'F2' && names.length === 1 && canWrite) rename(names[0])
      else if (e.key === 'Backspace') up()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  })

  // The breadcrumbs start where the folder is seen from the top level: My
  // files, a shared folder, or the disk.
  const base = viewBase(disk, path, user, shared.data ?? [])
  const inner = path.slice(base.path.length).replace(/^\//, '')
  const crumbs = inner ? inner.split('/') : []
  const title = crumbs.length ? crumbs[crumbs.length - 1] : base.label
  useTitle(viewing || editing ? undefined : title)
  // Buttons only some folders have. On a phone, more than one would leave no
  // room for the folder's name; the menu beside them has them all.
  const special = [hasNotes, recipeFolder, photoFolder].filter(Boolean).length > 1 ? 'max-sm:hidden' : 'max-[23rem]:hidden'
  const sortLabel = { name: tr('Name'), size: tr('Size'), mtime: tr('Date') }[sort.key]

  return (
    <div
      className="relative min-h-dvh"
      onDragOver={(e) => {
        // Always taken, or the browser would leave Browsy to open the file.
        if (!e.dataTransfer.types.includes('Files')) return
        e.preventDefault()
        if (canWrite && !viewing && !editing) setDragging(true)
      }}
      onDragLeave={(e) => !e.currentTarget.contains(e.relatedTarget as Node | null) && setDragging(false)}
      onDrop={onDrop}
    >
      {/* Header */}
      <header className="sticky top-0 z-30 border-b border-lift bg-ground/95 pt-[env(safe-area-inset-top)] backdrop-blur">
          <div className="flex h-14 items-center gap-1 px-2">
            <IconButton label={tr('Up')} onClick={up} className="md:hidden">
              <ArrowLeft className="h-5 w-5" />
            </IconButton>
            <h1 className="min-w-0 flex-1 truncate px-1 text-base font-semibold md:hidden">{title}</h1>
            <nav aria-label={tr('Breadcrumbs')} className="hidden min-w-0 flex-1 items-center text-read md:flex">
              <Link to={filesUrl(disk, base.path)} className="shrink-0 rounded-mark px-2 py-1 font-medium hover:bg-lift">
                {base.label}
              </Link>
              {crumbs.map((c, i) => (
                <span key={i} className="flex min-w-0 items-center">
                  <ChevronRight className="h-4 w-4 shrink-0 text-faint" />
                  <Link to={filesUrl(disk, [base.path, ...crumbs.slice(0, i + 1)].filter(Boolean).join('/'))} className="truncate rounded-mark px-2 py-1 hover:bg-lift">
                    {c}
                  </Link>
                </span>
              ))}
            </nav>
            <IconButton label={tr('Filter this folder')} aria-pressed={showFilter} onClick={toggleFilter} className="max-sm:hidden">
              <ListFilter className="h-5 w-5" />
            </IconButton>
            <IconButton label={isFavorite(disk, path) ? tr('Remove from favorites') : tr('Add to favorites')} onClick={() => toggleFavorite(disk, path, title, true)} className="max-sm:hidden">
              <Star className={cx('h-5 w-5', isFavorite(disk, path) && 'fill-warn text-warn')} />
            </IconButton>
            <SortMenu sort={sort} setSort={setSort} label={sortLabel} />
            {hasNotes && (
              <IconButton label={tr('Find a note (Ctrl+K)')} onClick={() => setSwitcher(true)} className={special}>
                <NotebookText className="h-5 w-5" />
              </IconButton>
            )}
            {recipeFolder && (
              <IconButton label={libraryOn ? tr('Show files') : tr('Show as a recipe library')} aria-pressed={libraryOn} onClick={() => (photosOn && setSearch({}), setLibrary(!libraryOn))} className={special}>
                <ChefHat className={cx('h-5 w-5', libraryOn && 'text-accent')} />
              </IconButton>
            )}
            {photoFolder && (
              <IconButton label={photosOn ? tr('Show files') : tr('Show photos by date and on a map')} aria-pressed={photosOn} onClick={() => setSearch(photosOn ? {} : { photos: '1' })} className={special}>
                <Images className={cx('h-5 w-5', photosOn && 'text-accent')} />
              </IconButton>
            )}
            <IconButton label={view === 'grid' ? tr('List view') : tr('Grid view')} onClick={() => (setLibrary(false), photosOn && setSearch({}), setView(view === 'grid' ? 'list' : 'grid'))} className="max-sm:hidden">
              {view === 'grid' ? <ListIcon className="h-5 w-5" /> : <LayoutGrid className="h-5 w-5" />}
            </IconButton>
            {user.role === 'admin' && (
              <IconButton label={tr('Who can use this folder')} onClick={() => setAccessOf(path)} className="max-sm:hidden">
                <ShieldCheck className="h-5 w-5" />
              </IconButton>
            )}
            <IconButton label={details ? tr('Hide details') : tr('Show details')} aria-pressed={details} onClick={toggleDetails} className="max-lg:hidden">
              <PanelRight className={cx('h-5 w-5', details && 'text-accent')} />
            </IconButton>
            <IconButton label={tr('Refresh')} onClick={refresh} className="max-sm:hidden">
              <RefreshCw className={cx('h-5 w-5', list.isFetching && 'animate-spin')} />
            </IconButton>
            {canWrite && (
              <>
                <IconButton label={tr('New folder')} onClick={newFolder} className="max-sm:hidden">
                  <FolderPlus className="h-5 w-5" />
                </IconButton>
                <IconButton label={tr('New text file')} onClick={newFile} className="max-sm:hidden">
                  <FilePlus className="h-5 w-5" />
                </IconButton>
                <IconButton label={tr('Upload folder')} onClick={() => folderInput.current?.click()} className="max-sm:hidden">
                  <FolderUp className="h-5 w-5" />
                </IconButton>
                <Button variant="primary" className="ml-1 max-sm:hidden" onClick={() => fileInput.current?.click()}>
                  <Upload className="h-4 w-4" /> {tr('Upload')}
                </Button>
              </>
            )}
            {/* Phones: what doesn't fit in the bar beside the folder's own views. */}
            <div className="relative sm:hidden">
              <IconButton label={tr('More for this folder')} aria-expanded={folderMore} onClick={() => setFolderMore((v) => !v)}>
                <MoreVertical className="h-5 w-5" />
              </IconButton>
              {folderMore && (
                  <Menu label={tr('More for this folder')} onClose={() => setFolderMore(false)} className="top-11 right-0 w-56">
                    {(
                      [
                        [tr('Filter this folder'), <ListFilter className="h-5 w-5" />, toggleFilter],
                        ...(hasNotes ? [[tr('Find a note'), <NotebookText className="h-5 w-5" />, () => setSwitcher(true)]] : []),
                        ...(recipeFolder ? [[libraryOn ? tr('Show files') : tr('Show as a recipe library'), <ChefHat className="h-5 w-5" />, () => (photosOn && setSearch({}), setLibrary(!libraryOn))]] : []),
                        ...(photoFolder ? [[photosOn ? tr('Show files') : tr('Photos by date and on a map'), <Images className="h-5 w-5" />, () => setSearch(photosOn ? {} : { photos: '1' })]] : []),
                        [
                          isFavorite(disk, path) ? tr('Remove from favorites') : tr('Add to favorites'),
                          <Star className={cx('h-5 w-5', isFavorite(disk, path) && 'fill-warn text-warn')} />,
                          () => toggleFavorite(disk, path, title, true),
                        ],
                        [
                          view === 'grid' ? tr('List view') : tr('Grid view'),
                          view === 'grid' ? <ListIcon className="h-5 w-5" /> : <LayoutGrid className="h-5 w-5" />,
                          () => (setLibrary(false), photosOn && setSearch({}), setView(view === 'grid' ? 'list' : 'grid')),
                        ],
                        ...(canWrite
                          ? [
                              [tr('New folder'), <FolderPlus className="h-5 w-5" />, newFolder],
                              [tr('New text file'), <FilePlus className="h-5 w-5" />, newFile],
                            ]
                          : []),
                        ...(user.role === 'admin' ? [[tr('Who can use this folder'), <ShieldCheck className="h-5 w-5" />, () => setAccessOf(path)]] : []),
                      ] as [string, React.ReactNode, () => void][]
                    ).map(([label, icon, run]) => (
                      <MenuItem key={label} icon={icon} onClick={() => (setFolderMore(false), run())}>
                        {label}
                      </MenuItem>
                    ))}
                  </Menu>
              )}
            </div>
            <Person />
          </div>
        {showFilter && (
          <div className="px-3 pb-2">
            <input
              autoFocus
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              onKeyDown={(e) => e.key === 'Escape' && toggleFilter()}
              placeholder={tr('Filter by name…')}
              aria-label={tr('Filter by name')}
              className="field w-full"
            />
          </div>
        )}
      </header>

      {selecting && (
        <Chosen count={selNames.length} onClear={() => setSelected(new Set())}>
          {(() => {
            // On phones only the main actions fit; the rest go in "More".
            const pair = selNames.length === 2 ? selNames.map((n) => entries.find((e) => e.name === n)) : []
            const [x, y] = pair
            const actions: { label: string; icon: React.ReactNode; run: () => void; main?: boolean; danger?: boolean }[] = [
              { label: tr('Select all'), icon: <SquareCheck className="h-5 w-5" />, run: () => setSelected(new Set(entries.map((e) => e.name))) },
              { label: tr('Download'), icon: <Download className="h-5 w-5" />, run: () => download(selNames), main: true },
              ...(x && y && x.isDir === y.isDir
                ? [
                    {
                      label: tr('Compare'),
                      icon: <ArrowLeftRight className="h-5 w-5" />,
                      run: () => navigate(compareUrl(x.isDir ? 'dir' : 'file', { disk, path: joinPath(path, x.name) }, { disk, path: joinPath(path, y.name) })),
                    },
                  ]
                : []),
              ...(selNames.length >= 2 && selNames.every(isPdf)
                ? [{ label: tr('Merge PDFs'), icon: <Merge className="h-5 w-5" />, run: () => setPdfTools(selNames) }]
                : []),
              ...(selNames.length === 1
                ? [{ label: tr('Share'), icon: <Link2 className="h-5 w-5" />, run: () => setSharing(entries.find((e) => e.name === selNames[0]) ?? null), main: true }]
                : []),
              { label: tr('Tags…'), icon: <Tag className="h-5 w-5" />, run: () => setTagging(selNames) },
              { label: tr('Copy to…'), icon: <Copy className="h-5 w-5" />, run: () => setPicker({ op: 'copy', names: selNames }) },
              ...(selNames.length === 1 ? [{ label: tr('Properties'), icon: <Info className="h-5 w-5" />, run: () => setProps(selNames[0]) }] : []),
              ...(canWrite
                ? [
                    ...(selNames.length === 1 && canOpenArchive(selNames[0]) && !entries.find((e) => e.name === selNames[0])?.isDir
                      ? [{ label: tr('Extract here'), icon: <FolderOutput className="h-5 w-5" />, run: () => extract(selNames[0]) }]
                      : []),
                    { label: tr('Compress…'), icon: <Archive className="h-5 w-5" />, run: () => setCompressing(selNames) },
                    { label: tr('Duplicate'), icon: <CopyPlus className="h-5 w-5" />, run: () => duplicate(selNames) },
                    { label: tr('Move to…'), icon: <FolderInput className="h-5 w-5" />, run: () => setPicker({ op: 'move', names: selNames }) },
                    ...(selNames.length === 1 ? [{ label: tr('Rename'), icon: <Pencil className="h-5 w-5" />, run: () => rename(selNames[0]) }] : []),
                    { label: tr('Move to trash'), icon: <Trash2 className="h-5 w-5 text-bad" />, run: () => remove(selNames), main: true, danger: true },
                  ]
                : []),
            ]
            const more = actions.filter((a) => !a.main)
            return (
              <>
                {actions.map((a) => (
                  <IconButton key={a.label} label={a.label} onClick={a.run} className={a.main ? undefined : 'max-lg:hidden'}>
                    {a.icon}
                  </IconButton>
                ))}
                <div className="relative lg:hidden">
                  <IconButton label={tr('More for selection')} aria-expanded={selMore} onClick={() => setSelMore((v) => !v)}>
                    <MoreVertical className="h-5 w-5" />
                  </IconButton>
                  {selMore && (
                    <Menu label={tr('More for selection')} onClose={() => setSelMore(false)} className="right-0 bottom-12 w-52">
                      {more.map((a) => (
                        <MenuItem key={a.label} icon={a.icon} danger={a.danger} onClick={() => (setSelMore(false), a.run())}>
                          {a.label}
                        </MenuItem>
                      ))}
                    </Menu>
                  )}
                </div>
              </>
            )
          })()}
        </Chosen>
      )}

      <input ref={fileInput} type="file" multiple hidden onChange={(e) => (onPick(e.target.files), (e.target.value = ''))} />
      <input
        ref={folderInput}
        type="file"
        hidden
        {...{ webkitdirectory: '', directory: '' }}
        onChange={(e) => (onPick(e.target.files), (e.target.value = ''))}
      />

      {/* Body, with the details panel beside it */}
      <div className="lg:flex lg:items-start">
        <div className="min-w-0 flex-1">
          {list.isLoading && (
            <Waiting
              className="p-10"
              label={tr('Reading the folder…')}
              hint={list.failureCount > 0 ? tr('The server didn’t answer; trying again.') : tr('A disk that was asleep can take up to half a minute to wake up, and a folder with many files takes longer the first time.')}
            />
          )}
          {list.isError && (
            <div className="p-6 text-center">
              {list.error instanceof ApiError && list.error.status === 404 ? (
                <>
                  <p className="font-medium">{tr('This folder isn’t here')}</p>
                  <p className="mt-1 text-read text-faint">{tr('It may have been moved, renamed or deleted, or its disk isn’t connected.')}</p>
                  <Button className="mt-4" onClick={up}>
                    {path && path !== base.path ? tr('Go to the folder above') : tr('Go to all disks')}
                  </Button>
                </>
              ) : (
                <>
                  <p className="text-bad">{errorText(list.error)}</p>
                  <Button className="mt-4" onClick={() => list.refetch()} busy={list.isFetching}>
                    {tr('Try again')}
                  </Button>
                </>
              )}
            </div>
          )}
          {list.data?.passThrough && (
            <p className="mx-3 mt-2 rounded-control bg-raised px-3 py-2 text-side text-faint">{tr('Only the folders shared with you are shown here.')}</p>
          )}
          {list.data && libraryOn && (
            <Suspense
              fallback={
                <div className="flex justify-center p-10">
                  <Spinner className="h-7 w-7" />
                </div>
              }
            >
              <RecipeLibrary
                disk={disk}
                path={path}
                entries={list.data.entries}
                canWrite={canWrite}
                onOpen={(dir, name) => (dir ? navigate(`${filesUrl(disk, joinPath(path, dir))}?${new URLSearchParams({ view: name })}`) : openFile({ view: name }))}
                onImported={(name) => {
                  refresh()
                  openFile({ view: name })
                }}
              />
            </Suspense>
          )}
          {list.data && photosOn && (
            <Suspense
              fallback={
                <div className="flex justify-center p-10">
                  <Spinner className="h-7 w-7" />
                </div>
              }
            >
              <PhotoLibrary disk={disk} path={path} />
            </Suspense>
          )}
          {list.data && !libraryOn && !photosOn && entries.length === 0 && (
            <p className="p-10 text-center text-faint">{filter ? tr('No matches in this folder.') : tr('This folder is empty.')}</p>
          )}
          {list.data && !libraryOn && !photosOn && entries.length > 0 && (
            <FilesView
              disk={disk}
              dir={path}
              entries={entries}
              selected={selected}
              selecting={selecting}
              canWrite={canWrite}
              canManage={user.role === 'admin'}
              onOpen={open}
              onToggle={toggle}
              clickSelects={panelOn}
              cursor={cursor}
              onCursor={(name) => {
                setCursor(name)
                setAnchor(name)
              }}
              keysOff={!!viewing || !!editing}
              onPick={(name) => {
                setCursor(null)
                setSelected(new Set([name]))
                setAnchor(name)
              }}
              onAction={(action, e) => {
                if (action === 'download') download([e.name])
                if (action === 'rename') rename(e.name)
                if (action === 'delete') remove([e.name])
                if (action === 'copy' || action === 'move') setPicker({ op: action, names: [e.name] })
                if (action === 'compare') setComparing(e)
                if (action === 'share') setSharing(e)
                if (action === 'edit') openFile({ edit: e.name })
                if (action === 'extract') extract(e.name)
                if (action === 'compress') setCompressing([e.name])
                if (action === 'duplicate') duplicate([e.name])
                if (action === 'properties') setProps(e.name)
                if (action === 'versions') setVersionsOf(e.name)
                if (action === 'access') setAccessOf(joinPath(path, e.name))
                if (action === 'favorite') toggleFavorite(disk, joinPath(path, e.name), e.name, e.isDir)
                if (action === 'pdf') setPdfTools([e.name])
                if (action === 'tags') setTagging([e.name])
                if (action === 'request') setRequesting(e)
              }}
            />
          )}
          {list.data && (
            <p className="px-4 py-6 text-center text-side text-faint">
              {count(list.data.entries.filter((e) => e.isDir).length, 'folder')} · {count(list.data.entries.filter((e) => !e.isDir).length, 'file')} ·{' '}
              {formatBytes(list.data.entries.reduce((s, e) => s + e.size, 0))}
              {!canWrite && !list.data.passThrough && (list.data?.readOnly ? tr(' · mounted read-only') : tr(' · read-only'))}
            </p>
          )}
        </div>
        {panelOn && (
          <DetailsPanel
            disk={disk}
            dir={path}
            folderName={title}
            entries={list.data?.entries ?? []}
            selected={entries.filter((e) => selected.has(e.name))}
            onOpen={open}
            onDownload={download}
            onShare={setSharing}
            onProperties={setProps}
            onClose={toggleDetails}
          />
        )}
      </div>

      {/* Mobile upload button */}
      {canWrite && !selecting && (
        <button
          onClick={() => fileInput.current?.click()}
          aria-label={tr('Upload')}
          className="press fixed right-4 bottom-[calc(var(--nav-h)+env(safe-area-inset-bottom)+var(--dock-h,0px)+1rem)] z-30 flex h-14 w-14 items-center justify-center rounded-window bg-main text-white shadow-lg sm:hidden"
        >
          <Upload className="h-6 w-6" />
        </button>
      )}

      {dragging && (
        <div className="pointer-events-none fixed inset-0 z-40 m-3 flex items-center justify-center rounded-window border-2 border-dashed border-accent bg-wash">
          <p className="rounded-control bg-raised px-4 py-2 text-lg">{tr('Drop to upload to {title}', { title })}</p>
        </div>
      )}

      {picker && (
        <FolderPicker
          op={picker.op}
          count={picker.names.length}
          initialDisk={disk}
          initialPath={path}
          onClose={() => setPicker(null)}
          onPick={async (destDisk, destDir, conflict) => {
            setPicker(null)
            await run(async () => {
              await api.transfer({ op: picker.op, disk, dir: path, names: picker.names, destDisk, destDir, conflict })
              setSelected(new Set())
            }, picker.op === 'copy' ? tr('Copying… see Activity for progress') : tr('Moving… see Activity for progress'))
          }}
        />
      )}

      {comparing && (
        <PathPicker
          title={tr('Compare “{name}” with…', { name: comparing.name })}
          mode={comparing.isDir ? 'folder' : 'file'}
          initial={{ disk, path }}
          onClose={() => setComparing(null)}
          onPick={(other) => {
            setComparing(null)
            navigate(compareUrl(comparing.isDir ? 'dir' : 'file', { disk, path: joinPath(path, comparing.name) }, other))
          }}
        />
      )}

      {uploadConflict && (
        <Modal title={tr('Some items already exist')} onClose={() => setUploadConflict(null)}>
          <p className="mb-2 text-read text-soft">
            {trn(uploadConflict.clashes.length, '“{clashes}” already exists in this folder. What should happen?', '{n} items already exist in this folder. What should happen?', { clashes: uploadConflict.clashes[0] })}
          </p>
          <div className="mt-4 grid gap-2">
            {(
              [
                ['rename', tr('Keep both'), tr('Uploaded copies get a number, like “photo (1).jpg”')],
                ['overwrite', tr('Replace'), tr('Existing files go to the trash')],
                ['skip', tr('Skip'), tr('Upload only the new items')],
              ] as [Conflict, string, string][]
            ).map(([c, label, hint]) => (
              <button
                key={c}
                onClick={() => {
                  enqueue(disk, path, uploadConflict.files, c)
                  setUploadConflict(null)
                }}
                className="rounded-control bg-lift/50 p-3 text-left hover:bg-lift"
              >
                <div className="font-medium">{label}</div>
                <div className="text-side text-faint">{hint}</div>
              </button>
            ))}
          </div>
        </Modal>
      )}

      {viewing && list.data && (
        <Preview
          source={diskSource(disk)}
          location={joinPath(disk, path)}
          page={(name) => `${filesUrl(disk, path)}?view=${encodeURIComponent(name)}`}
          folder={(p) => filesUrl(disk, p)}
          dir={path}
          files={entries.filter((e) => !e.isDir)}
          name={viewing}
          onNavigate={(name) => swapFile({ view: name })}
          onClose={closeFile}
          onDownload={(name) => download([name])}
          onEdit={(name) => swapFile({ edit: name })}
          onShare={(name) => setSharing(entries.find((e) => e.name === name) ?? null)}
          onDelete={canWrite ? removeOpen : undefined}
          archive={{ disk, canWrite, onExtracted: refresh }}
          docs={docs}
          kitchen={{ disk, canWrite, onChanged: refresh, open: (dir, name) => navigate(`${filesUrl(disk, joinPath(path, dir))}?${new URLSearchParams({ view: name })}`) }}
        />
      )}

      {/* After the preview, to open over it. */}
      {sharing && (
        <ShareDialog disk={disk} path={joinPath(path, sharing.name)} name={sharing.name} isDir={sharing.isDir} onClose={() => setSharing(null)} />
      )}

      {compressing && (
        <CompressDialog
          disk={disk}
          dir={path}
          names={compressing}
          onClose={() => setCompressing(null)}
          onStarted={() => setSelected(new Set())}
        />
      )}

      {accessOf !== null && <FolderAccess disk={disk} path={accessOf} onClose={() => setAccessOf(null)} />}
      {tagging && <TagsDialog disk={disk} dir={path} names={tagging} current={tagsOf} onClose={() => setTagging(null)} />}
      {requesting && <UploadRequestDialog disk={disk} path={joinPath(path, requesting.name)} name={requesting.name} onClose={() => setRequesting(null)} />}
      {props && <PropertiesDialog disk={disk} dir={path} name={props} onClose={() => setProps(null)} />}
      {versionsOf && <VersionsDialog disk={disk} dir={path} name={versionsOf} canWrite={canWrite} onClose={() => setVersionsOf(null)} />}

      {pdfTools && (
        <Suspense fallback={null}>
          <PdfTools
            disk={disk}
            dir={path}
            names={pdfTools}
            pdfs={entries.filter((e) => !e.isDir && isPdf(e.name))}
            onClose={() => setPdfTools(null)}
            onSaved={() => {
              refresh()
              setSelected(new Set())
            }}
          />
        </Suspense>
      )}
      {switcher && <QuickSwitcher host={docs} from={path} onClose={() => setSwitcher(false)} />}

      {editing && (
        <Suspense
          fallback={
            <div className="fixed inset-0 z-50 flex items-center justify-center bg-ground">
              <Spinner className="h-8 w-8" />
            </div>
          }
        >
          <TextEditor
            disk={disk}
            dir={path}
            name={editing}
            onClose={() => {
              closeFile()
              refresh()
            }}
          />
        </Suspense>
      )}
    </div>
  )
}


function SortMenu({ sort, setSort, label }: { sort: Sort; setSort: (s: Sort) => void; label: string }) {
  const [open, setOpen] = useState(false)
  return (
    <div className="relative">
      <IconButton label={tr('Sort: {label}', { label })} onClick={() => setOpen((o) => !o)}>
        <ArrowDownAZ className="h-5 w-5" />
      </IconButton>
      {open && (
          <Menu label={tr('Sort by')} onClose={() => setOpen(false)} className="right-0 mt-1 w-44">
            {(['name', 'mtime', 'size'] as SortKey[]).map((k) => (
              <MenuItem
                key={k}
                onClick={() => {
                  setSort({ key: k, dir: sort.key === k ? (-sort.dir as 1 | -1) : k === 'name' ? 1 : -1 })
                  setOpen(false)
                }}
                className={cx('justify-between', sort.key === k && 'text-accent')}
              >
                {{ name: tr('Name'), size: tr('Size'), mtime: tr('Date modified') }[k]}
                {sort.key === k && <span>{sort.dir === 1 ? '↑' : '↓'}</span>}
              </MenuItem>
            ))}
          </Menu>
      )}
    </div>
  )
}

// Reads dropped files and folders (recursively) with their relative paths.
async function readDropped(roots: FileSystemEntry[]): Promise<{ file: File; name: string }[]> {
  const out: { file: File; name: string }[] = []
  const walk = async (entry: FileSystemEntry, prefix: string): Promise<void> => {
    if (entry.isFile) {
      const file = await new Promise<File>((res, rej) => (entry as FileSystemFileEntry).file(res, rej))
      out.push({ file, name: prefix + entry.name })
    } else if (entry.isDirectory) {
      const reader = (entry as FileSystemDirectoryEntry).createReader()
      // readEntries returns results in batches until it returns an empty list.
      for (;;) {
        const batch = await new Promise<FileSystemEntry[]>((res, rej) => reader.readEntries(res, rej))
        if (!batch.length) break
        for (const child of batch) await walk(child, prefix + entry.name + '/')
      }
    }
  }
  for (const r of roots) await walk(r, '')
  return out
}

// True on screens at least 1024 px wide, where the details panel fits.
function useWide() {
  const q = '(min-width: 64rem)'
  const [wide, setWide] = useState(() => window.matchMedia(q).matches)
  useEffect(() => {
    const m = window.matchMedia(q)
    const on = () => setWide(m.matches)
    m.addEventListener('change', on)
    return () => m.removeEventListener('change', on)
  }, [])
  return wide
}
