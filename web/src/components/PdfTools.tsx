import { useEffect, useMemo, useRef, useState } from 'react'
import * as pdfjs from 'pdfjs-dist'
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url'
import type { PDFDocument } from 'pdf-lib'
import { openLayer } from '../lib/layers'
import { ArrowLeft, ArrowRight, FilePlus2, FileText, Layers, RotateCcw, RotateCw, Scissors, SquarePen, Trash2, Undo2, X } from 'lucide-react'
import { api, rawUrl, type Entry, type Side } from '../api'
import { joinPath } from '../lib/format'
import { derivedName, parseRanges, rangeLabel } from '../lib/pdfPages'
import PathPicker from './PathPicker'
import { Button, IconButton, Menu, MenuItem, Spinner, cx, errorText, useDialogs, useToast } from './ui'

pdfjs.GlobalWorkerOptions.workerSrc = workerUrl

// PDF tools, all in the browser with pdf-lib (fetched the first time they're
// used): put pages of several PDFs together, turn, remove and reorder pages,
// split a PDF into several, and fill in its form. The result is always saved
// as a new file next to the original; the original is never changed.

const loadLib = () => import('pdf-lib')

type Source = { id: number; disk: string; path: string; name: string; bytes: Uint8Array; doc: pdfjs.PDFDocumentProxy }
type Page = { key: string; src: number; index: number; rotate: number } // rotate: added, in degrees
type Tab = 'pages' | 'split' | 'form'

let nextId = 1

async function loadSource(disk: string, path: string): Promise<Source> {
  const res = await fetch(rawUrl(disk, path), { credentials: 'same-origin' })
  if (!res.ok) throw new Error(`Couldn’t read “${path.split('/').pop()}” (${res.status})`)
  const bytes = new Uint8Array(await res.arrayBuffer())
  try {
    // pdf.js takes the buffer it's given, so it gets a copy.
    const doc = await pdfjs.getDocument({ data: bytes.slice() }).promise
    return { id: nextId++, disk, path, name: path.split('/').pop() ?? path, bytes, doc }
  } catch (e) {
    const name = (e as { name?: string })?.name
    if (name === 'PasswordException') throw new Error(`“${path.split('/').pop()}” is protected with a password, so it can’t be changed here.`)
    throw new Error(`“${path.split('/').pop()}” isn’t a PDF Browsy can read.`)
  }
}

async function libDoc(bytes: Uint8Array): Promise<PDFDocument> {
  const { PDFDocument } = await loadLib()
  try {
    return await PDFDocument.load(bytes)
  } catch (e) {
    if ((e as Error)?.name === 'EncryptedPDFError' || /encrypt/i.test(String(e))) throw new Error('This PDF is protected (encrypted), so it can’t be changed here.')
    throw e
  }
}

export default function PdfTools({
  disk,
  dir,
  names,
  pdfs,
  onClose,
  onSaved,
}: {
  disk: string
  dir: string
  names: string[] // PDFs in dir to start with (several: merge them)
  pdfs: Entry[] // the PDFs in dir, to add
  onClose: () => void
  onSaved: (names: string[]) => void
}) {
  const toast = useToast()
  const dialogs = useDialogs()
  const [sources, setSources] = useState<Source[]>([])
  const [pages, setPages] = useState<Page[]>([])
  const [history, setHistory] = useState<Page[][]>([])
  const [savedPages, setSavedPages] = useState<Page[] | null>(null) // as last saved
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [tab, setTab] = useState<Tab>('pages')
  const [busy, setBusy] = useState(false)
  const [adding, setAdding] = useState<'menu' | 'picker' | null>(null)
  const root = useRef<HTMLDivElement>(null)
  const opened = useRef<Source[]>([])
  const [filled, setFilled] = useState(false) // answers typed in the form
  const libDocs = useRef(new Map<number, Promise<PDFDocument>>()) // read once each: splitting takes from them many times
  const started = useRef(false)

  const addSources = async (list: Side[]) => {
    setLoading(true)
    try {
      const loaded: Source[] = []
      for (const s of list) loaded.push(await loadSource(s.disk, s.path))
      opened.current.push(...loaded)
      setSources((old) => [...old, ...loaded])
      const more = loaded.flatMap((s) => Array.from({ length: s.doc.numPages }, (_, i) => ({ key: `${s.id}:${i}`, src: s.id, index: i, rotate: 0 })))
      if (pages.length) setHistory((h) => [...h, pages])
      setPages((old) => [...old, ...more])
    } catch (e) {
      if (sources.length) toast(errorText(e), 'error')
      else setError(errorText(e))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    // Shortcuts of the folder behind wait while this is open.
    if (started.current) return
    started.current = true
    addSources(names.map((n) => ({ disk, path: joinPath(dir, n) })))
    // Loaded once, for the files the tools were opened with.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  // Pages turned, moved or removed, or a form filled in, and not saved.
  const dirty = (history.length > 0 && pages !== savedPages) || filled
  const leave = async () => {
    if (dirty && !(await dialogs.confirm({ title: 'Close without saving?', message: 'Your changes here aren’t saved as a new PDF yet.', confirm: 'Discard', danger: true }))) return
    onClose()
  }
  const keys = useRef<(e: KeyboardEvent) => void>(() => {})
  keys.current = (e) => {
    if (e.key === 'Escape') void leave()
    else if ((e.ctrlKey || e.metaKey) && e.key === 'z' && tab === 'pages' && !(e.target instanceof HTMLInputElement)) {
      e.preventDefault()
      undo()
    }
  }
  useEffect(() => {
    root.current?.focus()
    const layer = openLayer()
    // On the window: removing a page takes the focus away with its button.
    const onKey = (e: KeyboardEvent) => layer.isTop() && keys.current(e)
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      layer.close()
    }
  }, [])
  useEffect(() => () => opened.current.forEach((s) => s.doc.loadingTask.destroy()), [])

  const change = (next: Page[]) => {
    setHistory((h) => [...h.slice(-50), pages])
    setPages(next)
  }
  const undo = () => {
    const prev = history[history.length - 1]
    if (!prev) return
    setHistory((h) => h.slice(0, -1))
    setPages(prev)
  }

  const first = sources[0]
  const merging = sources.length > 1
  const srcOf = (id: number) => sources.find((s) => s.id === id)!

  // save asks for a name (unless given) and saves bytes as a new PDF in dir.
  const save = async (bytes: Uint8Array, suggested: string, ask = true): Promise<string | null> => {
    let name = suggested
    if (ask) {
      const n = await dialogs.prompt({ title: 'Save as a new PDF', label: 'Name', value: suggested, confirm: 'Save', selectStem: true, message: 'The original stays as it is. If the name is taken, a number is added.' })
      if (!n) return null
      name = /\.pdf$/i.test(n) ? n : `${n}.pdf`
    }
    const r = await api.saveNew(disk, dir, name, new Blob([bytes as BlobPart], { type: 'application/pdf' }))
    return r.name
  }

  // build makes a PDF of the given pages, in order, turned as shown.
  const build = async (list: Page[]): Promise<Uint8Array> => {
    const { PDFDocument, degrees } = await loadLib()
    const out = await PDFDocument.create()
    const copied = new Map<string, Awaited<ReturnType<PDFDocument['copyPages']>>[number]>()
    for (const s of sources) {
      const wanted = [...new Set(list.filter((p) => p.src === s.id).map((p) => p.index))]
      if (!wanted.length) continue
      if (!libDocs.current.has(s.id)) libDocs.current.set(s.id, libDoc(s.bytes))
      const doc = await libDocs.current.get(s.id)!
      const got = await out.copyPages(doc, wanted)
      wanted.forEach((idx, i) => copied.set(`${s.id}:${idx}`, got[i]))
    }
    for (const p of list) {
      const page = copied.get(`${p.src}:${p.index}`)!
      if (p.rotate) page.setRotation(degrees((((page.getRotation().angle + p.rotate) % 360) + 360) % 360))
      out.addPage(page)
    }
    return out.save()
  }

  const savePages = async () => {
    if (!pages.length) return
    setBusy(true)
    try {
      const bytes = await build(pages)
      const name = await save(bytes, derivedName(first.name, merging ? 'merged' : 'edited'))
      if (name) {
        toast(`Saved as “${name}”`)
        setSavedPages(pages)
        onSaved([name])
      }
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div
      ref={root}
      tabIndex={-1}
      role="dialog"
      aria-label="PDF tools"
      className="enter-fade fixed inset-0 z-50 flex flex-col bg-slate-950 outline-none"
    >
      <header className="flex items-center gap-1 border-b border-slate-800 px-2 pt-[env(safe-area-inset-top)]">
        <IconButton label="Close" onClick={leave}>
          <X className="h-5 w-5" />
        </IconButton>
        <div className="min-w-0 flex-1 px-1 py-2">
          <p className="truncate text-sm font-medium">{merging ? `Merge ${sources.length} PDFs` : (first?.name ?? names[0])}</p>
          <p className="text-xs text-slate-400">
            PDF tools · {pages.length} {pages.length === 1 ? 'page' : 'pages'}
          </p>
        </div>
        <div className="flex rounded-lg border border-slate-700 p-0.5 text-sm" role="tablist" aria-label="Tool">
          {(
            [
              ['pages', 'Pages', <Layers key="i" className="h-4 w-4" />],
              ['split', 'Split', <Scissors key="i" className="h-4 w-4" />],
              ...(merging ? [] : [['form', 'Fill form', <SquarePen key="i" className="h-4 w-4" />]]),
            ] as [Tab, string, React.ReactNode][]
          ).map(([t, label, icon]) => (
            <button key={t} role="tab" aria-selected={tab === t} onClick={() => setTab(t)} className={cx('flex items-center gap-1.5 rounded-md px-2 py-1', tab === t ? 'bg-slate-700 text-slate-50' : 'text-slate-300 hover:text-slate-50')}>
              {icon}
              <span className="max-sm:sr-only">{label}</span>
            </button>
          ))}
        </div>
      </header>

      {error ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
          <p className="text-red-400">{error}</p>
          <Button onClick={onClose}>Close</Button>
        </div>
      ) : !sources.length ? (
        <div className="flex flex-1 items-center justify-center">
          <Spinner className="h-8 w-8" />
        </div>
      ) : (
        <>
          {tab === 'pages' && (
            <>
              <div className="flex flex-wrap items-center gap-2 border-b border-slate-800 px-3 py-2 text-sm">
                <div className="relative">
                  <Button onClick={() => setAdding(adding === 'menu' ? null : 'menu')} aria-expanded={adding === 'menu'} busy={loading}>
                    <FilePlus2 className="h-4 w-4" /> Add a PDF
                  </Button>
                  {adding === 'menu' && (
                    <Menu label="PDFs to add" onClose={() => setAdding((a) => (a === 'menu' ? null : a))} className="left-0 mt-1 max-h-72 w-64">
                      {pdfs.map((p) => (
                        <MenuItem
                          key={p.name}
                          icon={<FileText className="h-4 w-4 shrink-0 text-red-400" />}
                          onClick={() => {
                            setAdding(null)
                            addSources([{ disk, path: joinPath(dir, p.name) }])
                          }}
                        >
                          <span className="truncate">{p.name}</span>
                        </MenuItem>
                      ))}
                      <MenuItem onClick={() => setAdding('picker')} className="text-sky-400">
                        From another folder…
                      </MenuItem>
                    </Menu>
                  )}
                </div>
                <Button variant="ghost" onClick={undo} disabled={!history.length}>
                  <Undo2 className="h-4 w-4" /> Undo
                </Button>
                <Button variant="ghost" onClick={() => change(pages.map((p) => ({ ...p, rotate: (p.rotate + 90) % 360 })))} disabled={!pages.length} title="Turn every page to the right">
                  <RotateCw className="h-4 w-4" /> Turn all
                </Button>
                <span className="text-xs text-slate-500 max-md:hidden">Drag pages to reorder them, or click a page’s number.</span>
                <Button variant="primary" className="ml-auto" onClick={savePages} busy={busy} disabled={!pages.length}>
                  Save as new PDF
                </Button>
              </div>
              <PageGrid pages={pages} sources={sources} showSource={merging} onChange={change} srcOf={srcOf} />
            </>
          )}
          {/* Kept while on another tab, with what was typed. */}
          <div className={tab === 'split' ? 'contents' : 'hidden'}>
            <SplitPanel key={pages.length} pages={pages} name={first.name} build={build} save={save} onSaved={onSaved} onDone={() => setSavedPages(pages)} />
          </div>
          {!merging && (
            <div className={tab === 'form' ? 'contents' : 'hidden'}>
              <FormPanel source={first} save={save} onSaved={onSaved} onFilled={setFilled} />
            </div>
          )}
        </>
      )}

      {adding === 'picker' && (
        <PathPicker
          title="Add a PDF"
          mode="file"
          initial={{ disk, path: dir }}
          onClose={() => setAdding(null)}
          onPick={(s) => {
            setAdding(null)
            if (!/\.pdf$/i.test(s.path)) toast('That isn’t a PDF.', 'error')
            else addSources([s])
          }}
        />
      )}
    </div>
  )
}

function PageGrid({ pages, sources, showSource, onChange, srcOf }: { pages: Page[]; sources: Source[]; showSource: boolean; onChange: (p: Page[]) => void; srcOf: (id: number) => Source }) {
  const [drag, setDrag] = useState<string | null>(null)
  const [over, setOver] = useState<string | null>(null)
  const move = (from: number, to: number) => {
    if (to < 0 || to >= pages.length || from === to) return
    const next = pages.slice()
    const [p] = next.splice(from, 1)
    next.splice(to, 0, p)
    onChange(next)
  }
  const dialogs = useDialogs()
  const moveTo = async (i: number) => {
    const v = await dialogs.prompt({ title: `Move page ${i + 1}`, label: `To place (1 to ${pages.length})`, value: String(i + 1), confirm: 'Move' })
    const n = Math.round(Number(v))
    if (v && n >= 1) move(i, Math.min(n, pages.length) - 1)
  }
  const set = (i: number, p: Partial<Page>) => onChange(pages.map((x, j) => (j === i ? { ...x, ...p } : x)))
  if (!pages.length) return <p className="p-10 text-center text-slate-400">No pages left. Undo, or add a PDF.</p>
  return (
    <ol className="grid min-h-0 flex-1 auto-rows-min grid-cols-[repeat(auto-fill,minmax(150px,1fr))] gap-3 overflow-y-auto p-3 pb-[calc(1rem+env(safe-area-inset-bottom))]">
      {pages.map((p, i) => {
        const s = srcOf(p.src)
        return (
          <li
            key={p.key}
            draggable
            onDragStart={(e) => {
              setDrag(p.key)
              e.dataTransfer.effectAllowed = 'move'
            }}
            onDragEnd={() => {
              setDrag(null)
              setOver(null)
            }}
            onDragOver={(e) => {
              if (!drag) return
              e.preventDefault()
              setOver(p.key)
            }}
            onDrop={(e) => {
              e.preventDefault()
              const from = pages.findIndex((x) => x.key === drag)
              if (from >= 0) move(from, i)
              setDrag(null)
              setOver(null)
            }}
            aria-label={`Page ${i + 1}`}
            className={cx(
              'flex flex-col rounded-xl border bg-slate-900 p-2',
              over === p.key && drag !== p.key ? 'border-sky-500' : 'border-slate-800',
              drag === p.key && 'opacity-40',
            )}
          >
            <Thumb doc={s.doc} index={p.index} rotate={p.rotate} />
            <div className="mt-1 flex items-baseline justify-between gap-1 text-xs">
              <button title="Move to another place" aria-label={`Page ${i + 1}: move to another place`} onClick={() => moveTo(i)} className="rounded px-1.5 font-medium text-slate-200 underline decoration-slate-600 underline-offset-2 hover:bg-slate-800">
                {i + 1}
              </button>
              <span className="truncate text-slate-500" title={s.name}>
                {showSource || sources.length > 1 ? `${s.name.replace(/\.pdf$/i, '')} · ${p.index + 1}` : p.index !== i ? `was ${p.index + 1}` : ''}
              </span>
            </div>
            <div className="mt-1 flex justify-between">
              <PageBtn label="Turn left" onClick={() => set(i, { rotate: (p.rotate + 270) % 360 })}>
                <RotateCcw className="h-4 w-4" />
              </PageBtn>
              <PageBtn label="Turn right" onClick={() => set(i, { rotate: (p.rotate + 90) % 360 })}>
                <RotateCw className="h-4 w-4" />
              </PageBtn>
              <PageBtn label="Move earlier" onClick={() => move(i, i - 1)} disabled={i === 0}>
                <ArrowLeft className="h-4 w-4" />
              </PageBtn>
              <PageBtn label="Move later" onClick={() => move(i, i + 1)} disabled={i === pages.length - 1}>
                <ArrowRight className="h-4 w-4" />
              </PageBtn>
              <PageBtn label="Remove page" onClick={() => onChange(pages.filter((_, j) => j !== i))}>
                <Trash2 className="h-4 w-4 text-red-400" />
              </PageBtn>
            </div>
          </li>
        )
      })}
    </ol>
  )
}

function PageBtn({ label, children, ...rest }: React.ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return (
    <button aria-label={label} title={label} className="flex h-8 w-8 items-center justify-center rounded-md text-slate-300 hover:bg-slate-800 disabled:opacity-30" {...rest}>
      {children}
    </button>
  )
}

// Thumbnails are drawn once per page and kept while the tools are open.
const thumbs = new WeakMap<pdfjs.PDFDocumentProxy, Map<number, string>>()

function Thumb({ doc, index, rotate }: { doc: pdfjs.PDFDocumentProxy; index: number; rotate: number }) {
  const ref = useRef<HTMLDivElement>(null)
  const cached = thumbs.get(doc)?.get(index)
  const [url, setUrl] = useState(cached ?? '')
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    if (url || !ref.current) return
    const io = new IntersectionObserver(([e]) => e.isIntersecting && setVisible(true), { rootMargin: '400px' })
    io.observe(ref.current)
    return () => io.disconnect()
  }, [url])
  useEffect(() => {
    if (!visible || url) return
    let cancelled = false
    let task: ReturnType<pdfjs.PDFPageProxy['render']> | null = null
    doc.getPage(index + 1).then(async (page) => {
      if (cancelled) return
      const base = page.getViewport({ scale: 1 })
      const scale = (260 / Math.max(base.width, base.height)) * Math.min(window.devicePixelRatio || 1, 2)
      const viewport = page.getViewport({ scale })
      const canvas = document.createElement('canvas')
      canvas.width = Math.ceil(viewport.width)
      canvas.height = Math.ceil(viewport.height)
      task = page.render({ canvas, viewport })
      try {
        await task.promise
      } catch {
        return
      }
      const u = canvas.toDataURL('image/png')
      if (!thumbs.has(doc)) thumbs.set(doc, new Map())
      thumbs.get(doc)!.set(index, u)
      if (!cancelled) setUrl(u)
    })
    return () => {
      cancelled = true
      task?.cancel()
    }
  }, [visible, url, doc, index])
  return (
    <div ref={ref} className="flex aspect-square items-center justify-center overflow-hidden rounded-lg bg-slate-800/60">
      {url ? (
        <img src={url} alt="" draggable={false} className="max-h-[92%] max-w-[92%] bg-white shadow transition-transform" style={{ transform: rotate ? `rotate(${rotate}deg)` : undefined }} />
      ) : (
        <Spinner className="h-5 w-5" />
      )}
    </div>
  )
}

function SplitPanel({
  pages,
  name,
  build,
  save,
  onSaved,
  onDone,
}: {
  pages: Page[]
  name: string
  build: (list: Page[]) => Promise<Uint8Array>
  save: (bytes: Uint8Array, name: string, ask?: boolean) => Promise<string | null>
  onSaved: (names: string[]) => void
  onDone: () => void // every part was saved
}) {
  const toast = useToast()
  const [mode, setMode] = useState<'each' | 'ranges'>('ranges')
  const [text, setText] = useState(() => (pages.length > 1 ? `1-${Math.ceil(pages.length / 2)}, ${Math.ceil(pages.length / 2) + 1}-${pages.length}` : '1'))
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState(0)
  const ranges = useMemo(() => (mode === 'each' ? pages.map((_, i) => ({ from: i + 1, to: i + 1 })) : parseRanges(text, pages.length)), [mode, text, pages])
  const bad = typeof ranges === 'string' ? ranges : ''
  const list = typeof ranges === 'string' ? [] : ranges
  const run = async () => {
    setBusy(true)
    setDone(0)
    const saved: string[] = []
    try {
      for (const r of list) {
        const bytes = await build(pages.slice(r.from - 1, r.to))
        const n = await save(bytes, derivedName(name, rangeLabel(r)), false)
        if (n) saved.push(n)
        setDone((d) => d + 1)
      }
      toast(`Saved ${saved.length} ${saved.length === 1 ? 'file' : 'files'}`)
      onSaved(saved)
      onDone()
    } catch (e) {
      toast(errorText(e), 'error')
      if (saved.length) onSaved(saved)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="min-h-0 flex-1 overflow-y-auto p-4">
      <div className="mx-auto max-w-xl space-y-4">
        <p className="text-sm text-slate-300">Make several PDFs from this one. Pages are counted as they are in Pages, with your changes there. The original stays as it is.</p>
        <fieldset className="space-y-2 text-sm">
          <label className="flex items-start gap-2">
            <input type="radio" name="split" checked={mode === 'ranges'} onChange={() => setMode('ranges')} className="mt-1" />
            <span className="flex-1">
              By ranges of pages, one file each
              {mode === 'ranges' && (
                <input
                  value={text}
                  onChange={(e) => setText(e.target.value)}
                  aria-label="Page ranges"
                  placeholder="1-3, 4, 5-"
                  className="mt-2 h-11 w-full rounded-lg border border-slate-700 bg-slate-950 px-3 text-base text-slate-100 outline-none focus:border-sky-500 sm:text-sm"
                />
              )}
            </span>
          </label>
          <label className="flex items-center gap-2">
            <input type="radio" name="split" checked={mode === 'each'} onChange={() => setMode('each')} /> Every page as its own file
          </label>
        </fieldset>
        {bad ? (
          <p className="text-sm text-amber-400">{bad}</p>
        ) : (
          <div className="rounded-xl border border-slate-800 bg-slate-900 p-3 text-sm">
            <p className="mb-1 text-slate-400">
              {list.length} {list.length === 1 ? 'file' : 'files'} will be made in this folder:
            </p>
            <ul className="max-h-48 overflow-y-auto">
              {list.slice(0, 200).map((r, i) => (
                <li key={i} className="truncate">
                  {derivedName(name, rangeLabel(r))}
                </li>
              ))}
            </ul>
          </div>
        )}
        <Button variant="primary" onClick={run} busy={busy} disabled={!!bad || !list.length}>
          <Scissors className="h-4 w-4" /> {busy ? `Saving ${done + 1} of ${list.length}…` : `Split into ${list.length} ${list.length === 1 ? 'file' : 'files'}`}
        </Button>
      </div>
    </div>
  )
}

type FieldInfo = {
  name: string
  label: string
  kind: 'text' | 'check' | 'dropdown' | 'radio' | 'list' | 'other'
  value: string | boolean | string[]
  options: string[]
  multiline: boolean
  readOnly: boolean
}

async function readForm(bytes: Uint8Array): Promise<FieldInfo[]> {
  const lib = await loadLib()
  const doc = await libDoc(bytes)
  const form = doc.getForm()
  return form.getFields().map((f): FieldInfo => {
    const base = { name: f.getName(), label: f.getName().split('.').pop() ?? f.getName(), options: [] as string[], multiline: false, readOnly: f.isReadOnly() }
    if (f instanceof lib.PDFTextField) return { ...base, kind: 'text', value: f.getText() ?? '', multiline: f.isMultiline() }
    if (f instanceof lib.PDFCheckBox) return { ...base, kind: 'check', value: f.isChecked() }
    if (f instanceof lib.PDFDropdown) return { ...base, kind: 'dropdown', value: f.getSelected()[0] ?? '', options: f.getOptions() }
    if (f instanceof lib.PDFRadioGroup) return { ...base, kind: 'radio', value: f.getSelected() ?? '', options: f.getOptions() }
    if (f instanceof lib.PDFOptionList) return { ...base, kind: 'list', value: f.getSelected(), options: f.getOptions() }
    return { ...base, kind: 'other', value: '', readOnly: true }
  })
}

function FormPanel({ source, save, onSaved, onFilled }: { onFilled: (filled: boolean) => void; source: Source; save: (bytes: Uint8Array, name: string) => Promise<string | null>; onSaved: (names: string[]) => void }) {
  const toast = useToast()
  const [fields, setFields] = useState<FieldInfo[] | null>(null)
  const [error, setError] = useState('')
  const [values, setValues] = useState<Record<string, FieldInfo['value']>>({})
  const [flatten, setFlatten] = useState(false)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    readForm(source.bytes).then(
      (f) => {
        setFields(f)
        setValues(Object.fromEntries(f.map((x) => [x.name, x.value])))
      },
      (e) => setError(errorText(e)),
    )
  }, [source])
  const set = (name: string, v: FieldInfo['value']) => {
    setValues((old) => ({ ...old, [name]: v }))
    onFilled(true)
  }

  const run = async () => {
    if (!fields) return
    setBusy(true)
    try {
      const lib = await loadLib()
      const doc = await libDoc(source.bytes)
      const form = doc.getForm()
      for (const f of form.getFields()) {
        const v = values[f.getName()]
        if (v === undefined || f.isReadOnly()) continue
        if (f instanceof lib.PDFTextField) f.setText((v as string) || undefined)
        else if (f instanceof lib.PDFCheckBox) (v ? f.check() : f.uncheck())
        else if (f instanceof lib.PDFDropdown) (v ? f.select(v as string) : f.clear())
        else if (f instanceof lib.PDFRadioGroup) (v ? f.select(v as string) : f.clear())
        else if (f instanceof lib.PDFOptionList) ((v as string[]).length ? f.select(v as string[]) : f.clear())
      }
      if (flatten) form.flatten()
      let bytes: Uint8Array
      try {
        bytes = await doc.save()
      } catch (e) {
        if (/WinAnsi|cannot encode/i.test(String(e))) throw new Error('Some of the text uses letters the form’s font can’t show. Try without them.')
        throw e
      }
      const name = await save(bytes, derivedName(source.name, 'filled'))
      if (name) {
        toast(`Saved as “${name}”`)
        onFilled(false)
        onSaved([name])
      }
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy(false)
    }
  }

  if (error) return <p className="p-6 text-center text-red-400">{error}</p>
  if (!fields) return <Spinner className="mx-auto mt-10 h-8 w-8" />
  if (!fields.length)
    return (
      <div className="p-10 text-center text-slate-400">
        <p>This PDF has no form to fill in.</p>
        <p className="mt-1 text-sm text-slate-500">Only forms made with fields (AcroForm) can be filled here.</p>
      </div>
    )
  const input = 'w-full rounded-lg border border-slate-700 bg-slate-950 px-3 text-base text-slate-100 outline-none focus:border-sky-500 disabled:opacity-50 sm:text-sm'
  return (
    <div className="min-h-0 flex-1 overflow-y-auto p-4 pb-[calc(1rem+env(safe-area-inset-bottom))]">
      <form
        className="mx-auto max-w-xl space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          run()
        }}
      >
        <p className="text-sm text-slate-300">
          {fields.length} {fields.length === 1 ? 'field' : 'fields'}. The filled form is saved as a new PDF; the original stays as it is.
        </p>
        {fields.map((f) => {
          const v = values[f.name]
          const id = `pdf-field-${f.name}`
          return (
            <div key={f.name}>
              {f.kind === 'check' ? (
                <label className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={!!v} disabled={f.readOnly} onChange={(e) => set(f.name, e.target.checked)} className="h-4 w-4" />
                  {f.label}
                </label>
              ) : f.kind === 'radio' ? (
                <fieldset>
                  <legend className="mb-1 text-sm text-slate-400">{f.label}</legend>
                  <div className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
                    {f.options.map((o) => (
                      <label key={o} className="flex items-center gap-1.5">
                        <input type="radio" name={id} checked={v === o} disabled={f.readOnly} onChange={() => set(f.name, o)} /> {o}
                      </label>
                    ))}
                  </div>
                </fieldset>
              ) : (
                <label className="block">
                  <span className="mb-1 block text-sm text-slate-400">{f.label}</span>
                  {f.kind === 'text' && f.multiline && <textarea value={v as string} disabled={f.readOnly} onChange={(e) => set(f.name, e.target.value)} rows={4} className={cx(input, 'py-2')} />}
                  {f.kind === 'text' && !f.multiline && <input value={v as string} disabled={f.readOnly} onChange={(e) => set(f.name, e.target.value)} className={cx(input, 'h-11')} />}
                  {f.kind === 'dropdown' && (
                    <select value={v as string} disabled={f.readOnly} onChange={(e) => set(f.name, e.target.value)} className={cx(input, 'h-11')}>
                      <option value="">—</option>
                      {f.options.map((o) => (
                        <option key={o}>{o}</option>
                      ))}
                    </select>
                  )}
                  {f.kind === 'list' && (
                    <select multiple value={v as string[]} disabled={f.readOnly} onChange={(e) => set(f.name, [...e.target.selectedOptions].map((o) => o.value))} className={cx(input, 'py-1')}>
                      {f.options.map((o) => (
                        <option key={o}>{o}</option>
                      ))}
                    </select>
                  )}
                  {f.kind === 'other' && <span className="text-xs text-slate-500">This kind of field (a signature or button) can’t be filled here.</span>}
                </label>
              )}
            </div>
          )
        })}
        <label className="flex items-start gap-2 border-t border-slate-800 pt-4 text-sm">
          <input type="checkbox" checked={flatten} onChange={(e) => setFlatten(e.target.checked)} className="mt-0.5 h-4 w-4" />
          <span>
            Flatten
            <span className="block text-xs text-slate-500">The answers become part of the page and can’t be changed afterwards.</span>
          </span>
        </label>
        <Button type="submit" variant="primary" busy={busy}>
          Save filled PDF
        </Button>
      </form>
    </div>
  )
}
