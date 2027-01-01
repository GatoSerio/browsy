import { lazy, Suspense, useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ChevronLeft, ChevronRight, Download, FileCog, Info, Link2, Maximize, Minimize, Pencil, Trash2, X } from 'lucide-react'
import type { Entry, FileSource } from '../api'
import { isCook, isPantry } from '../lib/cooklang'
import { isMealPlan } from '../lib/mealplan'
import { langOf } from '../lib/codeLangs'
import { decodeText, isCsv } from '../lib/csv'
import type { RecipeImages } from './RecipeView'
import type { Folder, KitchenCtx } from './Kitchen'
import { browserImage, canOpenArchive, formatBytes, formatDate, isComic, isEpub, isFont, isModel, joinPath, joinRelative, kindOf, maybeUnsupported, officePreview, parentOf } from '../lib/format'
import type { PlaceKeeper } from '../lib/place'
import { useBars, type Bars } from '../lib/bars'
import { loadReaderPrefs } from '../lib/readerPrefs'
import FileIcon from './FileIcon'
import { Button, IconButton, Spinner, cx } from './ui'
import { Zoom, usePinchedPicture } from './Zoom'
import { openLayer } from '../lib/layers'
import { useTitle } from '../lib/useTitle'
import { NotesButton, NoteView, type DocsHost } from './Notes'
import Choice from './Choice'
import { locale, tr } from '../lib/i18n'

const PdfView = lazy(() => import('./PdfView'))
const OfficeView = lazy(() => import('./OfficeView'))
const Markdown = lazy(() => import('./Markdown'))
const ArchiveView = lazy(() => import('./ArchiveView'))
const RecipeWithPantry = lazy(() => import('./Kitchen').then((m) => ({ default: m.RecipeWithPantry })))
const MealPlanView = lazy(() => import('./Kitchen').then((m) => ({ default: m.MealPlanView })))
const PantryView = lazy(() => import('./Kitchen').then((m) => ({ default: m.PantryView })))
const CodeEditor = lazy(() => import('./CodeEditor'))
const PhotoDetails = lazy(() => import('./PhotoDetails'))
const CsvTable = lazy(() => import('./CsvTable'))
const AudioPlayer = lazy(() => import('./MediaPlayers').then((m) => ({ default: m.AudioPlayer })))
const VideoPlayer = lazy(() => import('./MediaPlayers').then((m) => ({ default: m.VideoPlayer })))
const MusicDetails = lazy(() => import('./MediaPlayers').then((m) => ({ default: m.MusicDetails })))
const ContactsView = lazy(() => import('./RichViews').then((m) => ({ default: m.ContactsView })))
const CalendarView = lazy(() => import('./RichViews').then((m) => ({ default: m.CalendarView })))
const TrackView = lazy(() => import('./RichViews').then((m) => ({ default: m.TrackView })))
const DiffView = lazy(() => import('./RichViews').then((m) => ({ default: m.DiffView })))
const NotebookView = lazy(() => import('./RichViews').then((m) => ({ default: m.NotebookView })))
const EpubReader = lazy(() => import('./EpubReader').then((m) => ({ default: m.EpubReader })))
const ComicReader = lazy(() => import('./BookView').then((m) => ({ default: m.ComicReader })))
const FontView = lazy(() => import('./FontView'))
const ModelView = lazy(() => import('./ModelView'))
const CookSource = lazy(() => import('./RecipeView').then((m) => ({ default: m.CookSource })))

const isMarkdown = (name: string) => /\.(md|markdown)$/i.test(name)

const TEXT_LIMIT = 512 * 1024

// Books and comics have readers of their own. Those browsers can't open by
// themselves only where something can (the library's).
const readerFor = (name: string, place?: PlaceKeeper) =>
  isEpub(name) || (place && /\.(azw3|mobi)$/i.test(name)) ? EpubReader : isComic(name) || (place && /\.cbr$/i.test(name)) ? ComicReader : null

export default function Preview(props: {
  source: FileSource
  location: string // shown in the details panel
  dir: string
  files: Entry[]
  name: string
  onNavigate: (name: string) => void
  onClose: () => void
  onDownload: (name: string) => void
  onEdit?: (name: string) => void // text files: open in the editor
  onShare?: (name: string) => void
  onDelete?: (name: string) => void
  archive?: { disk: string; canWrite: boolean; onExtracted: () => void } // look inside archives (disk files only)
  docs?: DocsHost // notes with [[links]] and the PDF tools (disk files only)
  kitchen?: KitchenCtx // recipes: the pantry and meal plan can be changed (disk files only)
  place?: PlaceKeeper // books and audiobooks: also keeps where you are
  page?: (name: string) => string | undefined // the address that shows a file, for the player's bar
  folder?: (path: string) => string // the address of a folder in Files
}) {
  const { source, location, dir, files, name, onNavigate, onClose, onDownload, onEdit, onShare, onDelete, archive, docs, kitchen, place, page, folder } = props
  const idx = files.findIndex((f) => f.name === name)
  const file = files[idx]
  const [showInfo, setShowInfo] = useState(false)
  const prev = idx > 0 ? files[idx - 1] : null
  const next = idx >= 0 && idx < files.length - 1 ? files[idx + 1] : null
  const touch = useRef<{ x: number; y: number } | null>(null)
  const reads = !!readerFor(name, place) || kindOf(name) === 'pdf'
  const opensFull = useMemo(() => reads && loadReaderPrefs().full, [reads])
  const { bars, native, enter, leave, finger } = useBars(name, opensFull)

  useTitle(name)
  const box = useRef<HTMLDivElement>(null)
  const layer = useRef<ReturnType<typeof openLayer>>(undefined)
  const picture = usePinchedPicture(box, !!file)
  useEffect(() => {
    layer.current = openLayer()
    if (!box.current?.contains(document.activeElement)) box.current?.focus()
    return () => layer.current?.close()
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!layer.current?.isTop()) return // a dialog is open over it
      // Keys typed in the code view (moving its cursor, its search box) are its own.
      const inCode = e.target instanceof Element && e.target.closest('.cm-editor')
      if (inCode && (e.key !== 'Escape' || e.target.closest('.cm-panel'))) return
      if (e.key === 'Escape') {
        if (bars.hidden) return leave()
        if (showInfo) return setShowInfo(false)
        onClose()
      }
      if (e.key.toLowerCase() === 'f' && !e.ctrlKey && !e.metaKey && !e.altKey && reads && !(e.target as Element).closest?.('input, textarea, select')) return bars.hidden ? leave() : enter()
      if (e.key === 'ArrowLeft' && prev) onNavigate(prev.name)
      if (e.key === 'ArrowRight' && next) onNavigate(next.name)
      if (e.key === 'Delete' && onDelete && file && !(e.target as Element).closest?.('input, textarea, select')) onDelete(file.name)
    }
    window.addEventListener('keydown', onKey)
    document.body.style.overflow = 'hidden'
    return () => {
      window.removeEventListener('keydown', onKey)
      document.body.style.overflow = ''
    }
  }, [prev, next, file, onClose, onNavigate, onDelete, bars.hidden, enter, leave, reads, showInfo])

  if (!file) {
    return (
      <div className="keep-dark fixed inset-0 z-50 flex flex-col items-center justify-center gap-4 bg-black">
        <p className="text-soft">{tr('“{name}” is no longer in this folder.', { name })}</p>
        <Button onClick={onClose}>{tr('Close')}</Button>
      </div>
    )
  }

  const url = source.raw(joinPath(dir, file.name))
  const big = source.thumb(joinPath(dir, file.name), 1600)
  const officeUrl = source.office(joinPath(dir, file.name))
  const kind = kindOf(file.name)

  return (
    <div
      ref={box}
      role="dialog"
      aria-label={tr('Preview of {name}', { name: file.name })}
      tabIndex={-1}
      className="enter-fade fixed inset-0 z-50 flex flex-col bg-black outline-none"
      onPointerDownCapture={(e) => (finger.current = e.pointerType === 'touch' || e.pointerType === 'pen')}
      onTouchStart={(e) => (touch.current = { x: e.touches[0].clientX, y: e.touches[0].clientY })}
      onTouchEnd={(e) => {
        if (!touch.current || reads || kind === 'text' || kind === 'document' || kind === 'archive') return
        const dx = e.changedTouches[0].clientX - touch.current.x
        const dy = e.changedTouches[0].clientY - touch.current.y
        touch.current = null
        if (Math.abs(dx) > 60 && Math.abs(dx) > Math.abs(dy) * 1.5) {
          if (dx < 0 && next) onNavigate(next.name)
          if (dx > 0 && prev) onNavigate(prev.name)
        } else if (dy > 120 && Math.abs(dy) > Math.abs(dx) * 1.5) {
          onClose() // swipe down to close
        }
      }}
    >
      {picture}
      {bars.hidden && (
        <button
          aria-label={tr('Show the buttons')}
          title={tr('Leave full screen (Esc)')}
          onClick={leave}
          className="keep-dark absolute top-[max(0.75rem,env(safe-area-inset-top))] right-3 z-30 rounded-full bg-black/60 p-2 text-white opacity-30 hover:opacity-100 focus-visible:opacity-100 pointer-coarse:sr-only"
        >
          <Minimize className="h-5 w-5" />
        </button>
      )}
      <header className={cx('keep-dark flex items-center gap-1 bg-black/80 px-2 pt-[env(safe-area-inset-top)] text-ink', bars.hidden && 'hidden')}>
        <IconButton label={tr('Close')} onClick={onClose}>
          <X className="h-5 w-5" />
        </IconButton>
        <div className="min-w-0 flex-1 px-1">
          <p className="truncate text-read font-medium">{file.name}</p>
          <p className="truncate text-side text-faint">
            {tr('{idx} of {n} · {size}', { idx: idx + 1, n: files.length, size: formatBytes(file.size) })}
          </p>
        </div>
        {onEdit && kind === 'text' && (
          <IconButton label={tr('Edit')} onClick={() => onEdit(file.name)}>
            <Pencil className="h-5 w-5" />
          </IconButton>
        )}
        {reads && (
          <button
            aria-label={native ? tr('Leave full screen') : tr('Full screen')}
            title={`${native ? tr('Leave full screen') : tr('Full screen')} (F)`}
            onClick={native ? leave : enter}
            className="flex h-10 min-w-10 shrink-0 items-center justify-center gap-2 rounded-control px-2 text-read text-soft hover:bg-lift"
          >
            {native ? <Minimize className="h-5 w-5" /> : <Maximize className="h-5 w-5" />}
            <span className="max-sm:hidden">{native ? tr('Leave full screen') : tr('Full screen')}</span>
          </button>
        )}
        {docs?.pdfTools && kind === 'pdf' && (
          <IconButton label={tr('PDF tools')} onClick={() => docs.pdfTools!(file.name)}>
            <FileCog className="h-5 w-5" />
          </IconButton>
        )}
        {onShare && (
          <IconButton label={tr('Share')} onClick={() => onShare(file.name)}>
            <Link2 className="h-5 w-5" />
          </IconButton>
        )}
        {onDelete && (
          <IconButton label={tr('Move to trash')} onClick={() => onDelete(file.name)}>
            <Trash2 className="h-5 w-5" />
          </IconButton>
        )}
        <IconButton label={tr('Details')} onClick={() => setShowInfo((s) => !s)}>
          <Info className="h-5 w-5" />
        </IconButton>
        <IconButton label={tr('Download')} onClick={() => onDownload(file.name)}>
          <Download className="h-5 w-5" />
        </IconButton>
      </header>

      <div className="relative flex min-h-0 flex-1 items-center justify-center">
        {/* key forces a fresh element (and stops playback) when moving to another file */}
        <Body
          key={file.name}
          kind={kind}
          url={url}
          big={big}
          officeUrl={officeUrl}
          file={file}
          media={{ source, dir, files, onNavigate }}
          onDownload={() => onDownload(file.name)}
          recipeImages={isCook(file.name) ? recipeImages(files, file.name, (n) => source.raw(joinPath(dir, n))) : undefined}
          kitchen={kitchen}
          place={place}
          page={page}
          bars={bars}
          archiveView={
            archive && canOpenArchive(file.name) ? (
              <Suspense fallback={<Spinner className="h-8 w-8" />}>
                <ArchiveView disk={archive.disk} path={joinPath(dir, file.name)} canWrite={archive.canWrite} onExtracted={archive.onExtracted} />
              </Suspense>
            ) : undefined
          }
          resolve={(href) => {
            const p = joinRelative(dir, href)
            return p === null ? '#' : source.raw(p)
          }}
          docs={docs}
        />
        {prev && !bars.hidden && (
          <button
            aria-label={tr('Previous')}
            onClick={() => onNavigate(prev.name)}
            className="absolute top-1/2 left-2 hidden -translate-y-1/2 rounded-full bg-black/60 p-2 text-white hover:bg-black/80 sm:block"
          >
            <ChevronLeft className="h-6 w-6" />
          </button>
        )}
        {next && !bars.hidden && (
          <button
            aria-label={tr('Next')}
            onClick={() => onNavigate(next.name)}
            className="absolute top-1/2 right-2 hidden -translate-y-1/2 rounded-full bg-black/60 p-2 text-white hover:bg-black/80 sm:block"
          >
            <ChevronRight className="h-6 w-6" />
          </button>
        )}
        {showInfo && <div aria-hidden className="absolute inset-0 z-20" onClick={() => setShowInfo(false)} />}
        {showInfo && (
          <div className="absolute right-2 bottom-2 left-2 z-20 max-h-[calc(100%-1rem)] overflow-y-auto rounded-card bg-raised/95 p-4 text-read sm:left-auto sm:w-80">
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
              <dt className="text-faint">{tr('Name')}</dt>
              <dd className="break-all">{file.name}</dd>
              <dt className="text-faint">{tr('Size')}</dt>
              <dd>
                {tr('{size} ({size2} bytes)', { size: formatBytes(file.size), size2: file.size.toLocaleString(locale) })}
              </dd>
              <dt className="text-faint">{tr('Modified')}</dt>
              <dd>{formatDate(file.mtime)}</dd>
              <dt className="text-faint">{tr('Location')}</dt>
              <dd className="break-all">
                {folder ? (
                  <Link to={folder(parentOf(joinPath(dir, file.name)))} title={tr('Open its folder in Files')} className="text-accent hover:underline">
                    {location}
                  </Link>
                ) : (
                  location
                )}
              </dd>
            </dl>
            {kind === 'audio' && (
              <Suspense fallback={null}>
                <MusicDetails url={source.tags(joinPath(dir, file.name))} className="mt-3 border-t border-lift pt-3" />
              </Suspense>
            )}
            {kind === 'image' && (
              <Suspense fallback={null}>
                <PhotoDetails url={source.photo(joinPath(dir, file.name))} className="mt-3 border-t border-lift pt-3" />
              </Suspense>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

function Body({
  kind,
  url,
  big,
  officeUrl,
  file,
  media,
  onDownload,
  resolve,
  archiveView,
  recipeImages,
  docs,
  kitchen,
  place,
  page,
  bars,
}: {
  kind: ReturnType<typeof kindOf>
  url: string
  big: string
  officeUrl: string
  file: Entry
  media: { source: FileSource; dir: string; files: Entry[]; onNavigate: (name: string) => void }
  onDownload: () => void
  resolve: (href: string) => string
  archiveView?: React.ReactNode
  recipeImages?: RecipeImages
  docs?: DocsHost
  kitchen?: KitchenCtx
  place?: PlaceKeeper
  page?: (name: string) => string | undefined
  bars: Bars
}) {
  const [failed, setFailed] = useState(false)
  // Images the browser can't decode (HEIC, TIFF, RAW) are shown as a large
  // JPEG made by the server; that is also the fallback if decoding fails.
  const [useBig, setUseBig] = useState(kind === 'image' && !browserImage(file.name))
  if (failed && kind === 'video')
    return (
      <div className="flex flex-col items-center gap-4 p-6 text-center">
        <img src={big} alt="" className="max-h-[50dvh] max-w-full rounded-mark" onError={(e) => (e.currentTarget.style.display = 'none')} />
        <p className="text-soft">{tr('Your browser can’t play this video format.')}</p>
        <button onClick={onDownload} className="rounded-control bg-main px-4 py-2 text-read text-white">
          {tr('Download ({size})', { size: formatBytes(file.size) })}
        </button>
      </div>
    )
  if (failed) return <NoPreview file={file} onDownload={onDownload} reason={tr('Your browser can’t show this format.')} />
  const reader = readerFor(file.name, place)
  if (reader) {
    const Reader = reader
    return (
      <Suspense fallback={<Spinner className="h-8 w-8" />}>
        <Reader url={url} size={file.size} place={place} bars={bars} />
      </Suspense>
    )
  }
  if (isModel(file.name))
    return (
      <Suspense fallback={<Spinner className="h-8 w-8" />}>
        <ModelView url={url} name={file.name} size={file.size} resolve={resolve} />
      </Suspense>
    )
  if (isFont(file.name))
    return (
      <Suspense fallback={<Spinner className="h-8 w-8" />}>
        <FontView url={url} name={file.name} size={file.size} />
      </Suspense>
    )
  switch (kind) {
    case 'image':
      return (
        <Zoom>
          <img
            src={useBig ? big : url}
            alt={file.name}
            onError={() => (useBig ? setFailed(true) : setUseBig(true))}
            className="max-h-full max-w-full object-contain"
          />
        </Zoom>
      )
    case 'video':
      return (
        <Suspense fallback={<Spinner className="h-8 w-8" />}>
          <VideoPlayer {...media} file={file} poster={big} onFailed={() => setFailed(true)} />
        </Suspense>
      )
    case 'audio':
      return (
        <Suspense fallback={<Spinner className="h-8 w-8" />}>
          <AudioPlayer {...media} place={place} page={page} file={file} onFailed={() => setFailed(true)} />
        </Suspense>
      )
    case 'pdf':
      return (
        <Suspense fallback={<Spinner className="h-8 w-8" />}>
          <PdfView url={url} place={place} bars={bars} />
        </Suspense>
      )
    case 'text':
      return <TextView url={url} size={file.size} name={file.name} markdown={isMarkdown(file.name) && !isMealPlan(file.name)} resolve={resolve} recipeImages={recipeImages} docs={docs} mtime={file.mtime} folder={media} kitchen={kitchen} />
    case 'archive':
      return archiveView ?? <NoPreview file={file} onDownload={onDownload} reason={canOpenArchive(file.name) ? undefined : tr('Browsy can look inside zip and tar archives, not this kind.')} />
    case 'document':
      if (!officePreview(file.name)) return <NoPreview file={file} onDownload={onDownload} reason={tr('Older Office formats can’t be previewed.')} />
      return (
        <Suspense fallback={<Spinner className="h-8 w-8" />}>
          <OfficeView url={officeUrl} onDownload={onDownload} />
        </Suspense>
      )
    default:
      return <NoPreview file={file} onDownload={onDownload} />
  }
}

function NoPreview({ file, onDownload, reason }: { file: Entry; onDownload: () => void; reason?: string }) {
  return (
    <div className="flex flex-col items-center gap-4 p-6 text-center">
      <FileIcon kind={kindOf(file.name)} className="h-20 w-20" />
      <p className="text-soft">{reason ?? tr('No preview for this kind of file.')}</p>
      {maybeUnsupported(file.name) && <p className="text-read text-faint">{tr('This format often needs a dedicated app.')}</p>}
      <Button variant="primary" onClick={onDownload}>
        <Download className="h-4 w-4" /> {tr('Download ({size})', { size: formatBytes(file.size) })}
      </Button>
    </div>
  )
}

// Files with a view of their own beside the text: a table, a recipe, an
// address book…
type Rich = { kind: 'csv' | 'cook' | 'mealplan' | 'pantry' | 'contacts' | 'calendar' | 'track' | 'diff' | 'notebook'; label: string; textLabel?: string }
function richFor(name: string): Rich | null {
  const e = name.slice(name.lastIndexOf('.') + 1).toLowerCase()
  if (isCsv(name)) return { kind: 'csv', label: tr('Table') }
  if (isCook(name)) return { kind: 'cook', label: tr('Recipe'), textLabel: tr('Code') }
  if (isMealPlan(name)) return { kind: 'mealplan', label: tr('Meal plan') }
  if (isPantry(name)) return { kind: 'pantry', label: tr('Pantry') }
  if (['vcf', 'vcard'].includes(e)) return { kind: 'contacts', label: tr('Contacts') }
  if (['ics', 'ical', 'ifb'].includes(e)) return { kind: 'calendar', label: tr('Calendar') }
  if (['gpx', 'kml', 'geojson'].includes(e)) return { kind: 'track', label: tr('Map') }
  if (['diff', 'patch'].includes(e)) return { kind: 'diff', label: tr('Changes') }
  if (e === 'ipynb') return { kind: 'notebook', label: tr('Notebook') }
  return null
}
// Those that need the whole file to make sense are read further.
const RICH_LIMIT = 16 * 1024 * 1024

function TextView({
  url,
  size,
  name,
  markdown,
  resolve,
  recipeImages,
  docs,
  mtime,
  folder,
  kitchen,
}: {
  url: string
  size: number
  name: string
  markdown: boolean
  resolve: (href: string) => string
  recipeImages?: RecipeImages
  docs?: DocsHost
  mtime: string
  folder: Folder
  kitchen?: KitchenCtx
}) {
  const rich = richFor(name)
  const limit = rich && rich.kind !== 'csv' && rich.kind !== 'cook' ? RICH_LIMIT : TEXT_LIMIT
  const truncated = size > limit
  const [text, setText] = useState<string | null>(null)
  const [wrap, setWrap] = useState(true)
  const [formatted, setFormatted] = useState(true)
  useEffect(() => {
    const ctl = new AbortController()
    fetch(url, { headers: { Range: `bytes=0-${limit - 1}` }, signal: ctl.signal })
      .then((r) => r.arrayBuffer())
      // UTF-8, or the older Windows encoding that Excel and old programs write.
      .then((b) => setText(decodeText(b, size > limit).text))
      .catch(() => {})
    return () => ctl.abort()
  }, [url, size, limit])
  if (text === null) return <Spinner className="h-8 w-8" />
  const showRich = !!rich && formatted
  const showMarkdown = markdown && formatted
  const asText = !showRich && !showMarkdown
  return (
    <div className="flex h-full w-full flex-col">
      <div className="flex items-center gap-3 border-b border-lift bg-ground px-3 py-1 text-side text-faint">
        {rich && <ViewTabs value={formatted} onChange={setFormatted} labels={[rich.label, rich.textLabel ?? tr('Text')]} />}
        {markdown && (
          <label className="flex items-center gap-1">
            <input type="checkbox" checked={formatted} onChange={(e) => setFormatted(e.target.checked)} /> {tr('Formatted')}
          </label>
        )}
        {asText && (
          <label className="flex items-center gap-1">
            <input type="checkbox" checked={wrap} onChange={(e) => setWrap(e.target.checked)} /> {tr('Wrap lines')}
          </label>
        )}
        {truncated && (
          <span>
            {tr('Showing the first {size} of {size2}', { size: formatBytes(limit), size2: formatBytes(size) })}
          </span>
        )}
        {asText && langOf(name) && <span className="ml-auto max-sm:hidden">{tr('Ctrl+F to search')}</span>}
        {markdown && docs && <NotesButton host={docs} from={joinPath(docs.dir, name)} className="ml-auto" />}
      </div>
      <Suspense fallback={<Spinner className="h-6 w-6" />}>
        {showRich ? (
          <div className="min-h-0 flex-1">
            <RichBody rich={rich!} text={text} name={name} truncated={truncated} resolve={resolve} recipeImages={recipeImages} folder={folder} kitchen={kitchen} onText={setText} />
          </div>
        ) : showMarkdown && docs ? (
          <NoteView host={docs} name={name} mtime={mtime} text={text} resolveHref={resolve} />
        ) : showMarkdown ? (
          <div className="min-h-0 flex-1 overflow-auto bg-ground p-4 text-soft">
            <div className="mx-auto max-w-3xl">
              <Markdown text={text} resolve={resolve} />
            </div>
          </div>
        ) : rich?.kind === 'cook' ? (
          <CookSource text={text} wrap={wrap} />
        ) : langOf(name) ? (
          // Coloured as in the editor, read-only (search with Ctrl+F).
          <div className="min-h-0 flex-1">
            <CodeEditor value={text} name={name} readOnly wrap={wrap} onChange={() => {}} />
          </div>
        ) : (
          <pre className={cx('min-h-0 flex-1 overflow-auto bg-ground p-4 font-mono text-side leading-relaxed text-soft sm:text-read', wrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre')}>{text}</pre>
        )}
      </Suspense>
    </div>
  )
}

function RichBody({
  rich,
  text,
  name,
  truncated,
  resolve,
  recipeImages,
  folder,
  kitchen,
  onText,
}: {
  rich: Rich
  text: string
  name: string
  truncated: boolean
  resolve: (href: string) => string
  recipeImages?: RecipeImages
  folder: Folder
  kitchen?: KitchenCtx
  onText: (text: string) => void // the view saved the file
}) {
  switch (rich.kind) {
    case 'csv':
      return <CsvTable text={text} name={name} truncated={truncated} />
    case 'cook':
      return (
        <div className="h-full overflow-auto bg-ground px-4 pb-[calc(1rem+env(safe-area-inset-bottom))]">
          <div className="mx-auto max-w-5xl pt-4">
            <RecipeWithPantry text={text} name={name} images={recipeImages} resolve={resolve} folder={folder} kitchen={kitchen} />
          </div>
        </div>
      )
    case 'mealplan':
      return <MealPlanView text={text} name={name} folder={folder} kitchen={kitchen} onSaved={onText} />
    case 'pantry':
      return <PantryView text={text} />
    case 'contacts':
      return <ContactsView text={text} truncated={truncated} />
    case 'calendar':
      return <CalendarView text={text} />
    case 'track':
      return <TrackView text={text} name={name} />
    case 'diff':
      return <DiffView text={text} />
    case 'notebook':
      return <NotebookView text={text} />
  }
}

// Cooklang's photos: Recipe.jpg next to Recipe.cook, and Recipe.3.jpg for step 3.
function recipeImages(files: Entry[], name: string, url: (name: string) => string): RecipeImages {
  const stem = name.replace(/\.cook$/i, '').toLowerCase()
  const out: RecipeImages = { steps: {} }
  for (const f of files) {
    const m = f.name.match(/^(.*?)(?:\.(\d+))?\.(jpe?g|png|webp|avif|gif)$/i)
    if (!m || m[1].toLowerCase() !== stem) continue
    if (m[2]) out.steps![+m[2]] = url(f.name)
    else out.main ??= url(f.name)
  }
  return out
}

// Two views of one file: formatted (a recipe, a table) or as written.
function ViewTabs({ value, onChange, labels }: { value: boolean; onChange: (v: boolean) => void; labels: [string, string] }) {
  return (
    <Choice small tabs label={tr('View')} value={value} onChange={onChange} options={[[true, labels[0]], [false, labels[1]]]} />
  )
}
