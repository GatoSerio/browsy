import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { copyText } from '../lib/clipboard'
import { Bold, Carrot, Code, Columns2, CookingPot, Eye, FileCog, Heading, Italic, Link2, List, ListChecks, ListOrdered, MessageSquare, Pencil, Quote, Save, StickyNote, Timer, WandSparkles, X } from 'lucide-react'
import { accountLive, api, ApiError, linkLive, rawUrl, type LiveOpen, type LivePerson, type LiveTarget } from '../api'
import type { EditorView } from '@codemirror/view'
import { isCook } from '../lib/cooklang'
import { isCsv } from '../lib/csv'
import { canFormat, formatCode, FormatError, minimalChange } from '../lib/formatCode'
import { joinPath, joinRelative } from '../lib/format'
import { liveEditing, livePending, newClientID, type LiveInfo } from '../lib/live'
import Avatar from './Avatar'
import { useEditorNotes } from './Notes'
import { wikiComplete } from '../lib/wikiComplete'
import { Button, IconButton, Modal, Spinner, cx, errorText, useDialogs, useToast } from './ui'

const Markdown = lazy(() => import('./Markdown'))
const CodeEditor = lazy(() => import('./CodeEditor'))
const RecipeView = lazy(() => import('./RecipeView'))
const CsvTable = lazy(() => import('./CsvTable'))

export const isMarkdown = (name: string) => /\.(md|markdown)$/i.test(name)

type Mode = 'edit' | 'preview' | 'split'
type Tool = 'bold' | 'italic' | 'code' | 'h' | 'ul' | 'ol' | 'task' | 'quote' | 'link' | 'ing' | 'cw' | 'tm' | 'section' | 'note' | 'comment' | 'meta'

// Full-screen editor for a text file. Markdown files get a formatted preview
// (side by side on wide screens, a tab on phones) and a small toolbar.
//
// Plain UTF-8 text is edited live (lib/live.ts): everyone who has the file
// open sees the others' changes and cursors as they type, and the file is
// saved a moment after typing stops. Other text files keep a Save button,
// and a save over someone else's is caught (the "changed meanwhile" choice).
//
// With link, a guest on an edit link edits the shared file (disk and dir
// are then unused): live only, as the name they gave.
export default function TextEditor({
  disk,
  dir,
  name,
  link,
  onClose,
}: {
  disk: string
  dir: string
  name: string
  link?: { token: string; guest: string }
  onClose: () => void
}) {
  const path = joinPath(dir, name)
  const md = isMarkdown(name)
  const cook = isCook(name)
  const csv = isCsv(name)
  const previewable = md || cook || csv
  // Notes: [[links]] in the preview, and note names offered after [[.
  const notes = useEditorNotes(disk, path, md && !link)
  const noteNames = useRef<string[]>([])
  noteNames.current = notes.names
  const wikiExt = useMemo(() => (md && !link ? wikiComplete(() => noteNames.current) : []), [md, link])
  const toast = useToast()
  const dialogs = useDialogs()
  const cm = useRef<EditorView | null>(null)
  const [doc, setDoc] = useState<{ etag: string; saved: string; canWrite: boolean } | null>(null)
  const [text, setText] = useState('')
  const [loadError, setLoadError] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [conflict, setConflict] = useState(false)
  const client = useRef(newClientID())
  const [live, setLive] = useState<(LiveOpen & { target: LiveTarget }) | null>(null)
  const [info, setInfo] = useState<LiveInfo | null>(null)
  const [unsent, setUnsent] = useState<string | null>(null) // typed here, lost when the session restarted
  const [hiddenNote, setHiddenNote] = useState('')
  const wide = typeof window !== 'undefined' && window.matchMedia('(min-width: 1024px)').matches
  const [mode, setMode] = useState<Mode>(previewable && wide ? 'split' : 'edit')
  // Live: typed here and not on the server yet (the server saves what it has).
  const dirty = live ? !!info?.pending : doc !== null && text !== doc.saved

  const load = useCallback(async () => {
    setLoadError(null)
    try {
      let l: LiveOpen & { target: LiveTarget }
      if (link) {
        const g = await api.linkLiveOpen(link.token, client.current, link.guest)
        l = { ...g, target: linkLive(link.token, g.guestToken) }
      } else {
        l = { ...(await api.liveOpen(disk, path, client.current)), target: accountLive }
      }
      setLive(l)
      setInfo({ people: l.people, status: l.status, note: l.note, unsaved: l.unsaved, pending: false, canWrite: l.canWrite, offline: false })
      setDoc({ etag: '', saved: l.doc, canWrite: l.canWrite })
      setText(l.doc)
      return
    } catch (e) {
      // Not plain UTF-8: the editor without live editing (not for guests).
      if (link || !(e instanceof ApiError && e.status === 415 && e.data.live === false)) return setLoadError(errorText(e))
    }
    try {
      const d = await api.textGet(disk, path)
      setLive(null)
      setDoc({ etag: d.etag, saved: d.content, canWrite: d.canWrite })
      setText(d.content)
    } catch (e) {
      setLoadError(errorText(e))
    }
  }, [disk, path, link])

  const onInfo = useCallback((i: Partial<LiveInfo>) => setInfo((cur) => cur && { ...cur, ...i }), [])
  // Where the cursor was (line and column), for the reopened file.
  const keepCursor = useRef<{ line: number; col: number } | null>(null)
  const onReset = useCallback(
    (lost: string | null) => {
      if (lost !== null) setUnsent(lost)
      const v = cm.current
      if (v) {
        const line = v.state.doc.lineAt(v.state.selection.main.head)
        keepCursor.current = { line: line.number, col: v.state.selection.main.head - line.from }
      }
      load()
    },
    [load],
  )
  const liveExt = useMemo(
    () =>
      live &&
      liveEditing({ target: live.target, session: live.session, client: client.current, version: live.version, rev: live.rev, people: live.people, onInfo, onReset }),
    [live, onInfo, onReset],
  )
  useEffect(() => {
    load()
  }, [load])

  const save = useCallback(
    async (force = false) => {
      if (!doc || saving) return
      setSaving(true)
      try {
        const r = await api.textSave(disk, path, text, doc.etag, force)
        setDoc({ ...doc, etag: r.etag, saved: text })
        setConflict(false)
        toast('Saved')
      } catch (e) {
        if (e instanceof ApiError && e.status === 409 && e.data.conflict) setConflict(true)
        else toast(errorText(e), 'error')
      } finally {
        setSaving(false)
      }
    },
    [doc, saving, disk, path, text, toast],
  )

  const saveCopy = async (content = text) => {
    const dot = name.lastIndexOf('.')
    const stem = dot > 0 ? name.slice(0, dot) : name
    const ext = dot > 0 ? name.slice(dot) : ''
    for (let i = 1; i < 100; i++) {
      const copy = `${stem} (my copy${i > 1 ? ' ' + i : ''})${ext}`
      try {
        await api.newFile(disk, dir, copy, content)
        setConflict(false)
        setUnsent(null)
        setDoc(doc && { ...doc, saved: text }) // nothing unsaved any more
        toast(`Saved as “${copy}”`)
        return
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 409)) return toast(errorText(e), 'error')
      }
    }
  }

  const close = useCallback(async () => {
    // Live: give what was just typed a moment to reach the server, which saves it.
    for (let i = 0; live && i < 30 && livePending(cm.current); i++) await new Promise((r) => setTimeout(r, 100))
    if ((live ? livePending(cm.current) : dirty) && !(await dialogs.confirm({ title: 'Discard changes?', message: 'Your changes to this file are not saved.', confirm: 'Discard', danger: true }))) return
    onClose()
  }, [live, dirty, dialogs, onClose])

  const saveNow = useCallback(async () => {
    if (!live) return save()
    try {
      const r = await api.liveSave(live.target, live.session, client.current)
      if (r.status === 'error') toast(r.note || 'Not saved', 'error')
      else toast('Saved')
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }, [live, save, toast])

  // Tidies the whole file (Prettier). Applied as one change, the smallest
  // that does it, so it can be undone and others' cursors stay put.
  const [formatting, setFormatting] = useState(false)
  const formattable = canFormat(name)
  const tidy = useCallback(async () => {
    const v = cm.current
    if (!v || formatting) return
    setFormatting(true)
    try {
      const before = v.state.doc.toString()
      const after = await formatCode(name, before)
      // Someone typed meanwhile (live editing): don't format over it.
      if (v.state.doc.toString() !== before) return toast('The file changed while formatting. Try again.', 'error')
      const change = minimalChange(before, after)
      if (!change) return toast('Already tidy')
      v.dispatch({ changes: change, scrollIntoView: true, userEvent: 'format' })
      toast('Formatted')
    } catch (e) {
      toast(e instanceof FormatError ? e.message : errorText(e), 'error')
    } finally {
      setFormatting(false)
    }
  }, [name, formatting, toast])

  // Ctrl/Cmd+S saves; Shift+Alt+F formats; the page warns before leaving with unsaved changes.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
        e.preventDefault()
        if (live ? info?.canWrite : doc?.canWrite) saveNow()
      }
      if (e.shiftKey && e.altKey && e.code === 'KeyF' && formattable && (live ? info?.canWrite : doc?.canWrite)) {
        e.preventDefault()
        tidy()
      }
    }
    const onUnload = (e: BeforeUnloadEvent) => {
      if (dirty) e.preventDefault()
    }
    window.addEventListener('keydown', onKey)
    window.addEventListener('beforeunload', onUnload)
    document.body.style.overflow = 'hidden'
    return () => {
      window.removeEventListener('keydown', onKey)
      window.removeEventListener('beforeunload', onUnload)
      document.body.style.overflow = ''
    }
  }, [saveNow, dirty, doc, live, info?.canWrite, formattable, tidy])

  // Wraps the selection (or inserts at the start of each selected line).
  const format = (kind: Tool) => {
    const v = cm.current
    if (!v) return
    const value = v.state.doc.toString()
    const { from: a, to: b } = v.state.selection.main
    const sel = value.slice(a, b)
    let from = a
    let insert = ''
    let cursorA = a
    let cursorB = b
    const wrap = (l: string, r = l, placeholder = 'text') => {
      const inner = sel || placeholder
      insert = l + inner + r
      cursorA = a + l.length
      cursorB = cursorA + inner.length
    }
    const prefix = (p: (i: number) => string) => {
      from = value.lastIndexOf('\n', a - 1) + 1
      insert = value.slice(from, b).split('\n').map((l, i) => p(i) + l).join('\n')
      // Cursor at the end of the changed lines, so typing goes on from there.
      cursorA = cursorB = from + insert.length
    }
    if (kind === 'bold') wrap('**')
    if (kind === 'italic') wrap('_')
    if (kind === 'code') sel.includes('\n') ? wrap('```\n', '\n```', 'code') : wrap('`', '`', 'code')
    if (kind === 'link') wrap('[', '](https://)', 'link text')
    if (kind === 'h') prefix(() => '## ')
    if (kind === 'ul') prefix(() => '- ')
    if (kind === 'ol') prefix((i) => `${i + 1}. `)
    if (kind === 'task') prefix(() => '- [ ] ')
    if (kind === 'quote') prefix(() => '> ')
    // Cooklang: ingredient, cookware and timer around the selection (or a
    // placeholder to type over), section, note and comment lines, metadata.
    if (kind === 'ing') wrap('@', '{}', 'ingredient')
    if (kind === 'ing' && !sel) {
      insert = '@ingredient{1%g}'
      cursorA = a + 1
      cursorB = cursorA + 'ingredient'.length
    }
    if (kind === 'cw') wrap('#', '{}', 'pan')
    // With a selection, the cursor goes between the braces, for the amount.
    if ((kind === 'ing' || kind === 'cw') && sel) cursorA = cursorB = a + sel.length + 2
    if (kind === 'tm') {
      insert = `~{${sel || '10'}%minutes}`
      cursorA = a + 2
      cursorB = cursorA + (sel || '10').length
    }
    if (kind === 'section') {
      from = value.lastIndexOf('\n', a - 1) + 1
      insert = `== ${value.slice(from, b).trim() || 'Section'} ==`
      cursorA = from + 3
      cursorB = cursorA + insert.length - 6
    }
    if (kind === 'note') prefix(() => '> ')
    if (kind === 'comment') prefix(() => '-- ')
    if (kind === 'meta') {
      if (value.startsWith('---\n')) {
        v.dispatch({ selection: { anchor: 4 }, scrollIntoView: true })
        return v.focus()
      }
      from = 0
      insert = `---\ntitle: ${name.replace(/\.cook$/i, '')}\nservings: 4\ntags: []\nsource: \n---\n\n`
      cursorA = cursorB = insert.length
      v.dispatch({ changes: { from: 0, to: 0, insert }, selection: { anchor: cursorA }, scrollIntoView: true })
      return v.focus()
    }
    v.dispatch({ changes: { from, to: b, insert }, selection: { anchor: cursorA, head: cursorB }, scrollIntoView: true })
    v.focus()
  }

  const resolve = useCallback(
    (href: string) => {
      const p = joinRelative(dir, href)
      return p === null || link ? '#' : rawUrl(disk, p)
    },
    [disk, dir, link],
  )

  const readOnly = live ? !info?.canWrite : !doc?.canWrite
  const status = !doc
    ? 'Opening…'
    : live && info
      ? info.offline
        ? 'Reconnecting…'
        : info.status === 'error'
          ? 'Not saved'
          : readOnly
            ? 'Read-only'
            : info.pending || info.unsaved
              ? 'Saving…'
              : 'Saved'
      : readOnly
        ? 'Read-only'
        : saving
          ? 'Saving…'
          : dirty
            ? 'Unsaved changes'
            : 'Saved'
  // The others here, once each (someone may have it open twice).
  const others: LivePerson[] = []
  for (const p of info?.people ?? []) {
    if (p.client === client.current) continue
    const i = others.findIndex((o) => o.userId === p.userId)
    if (i < 0) others.push(p)
    else if (p.canWrite) others[i] = p
  }
  const note = live && info?.note && info.note !== hiddenNote ? info.note : ''
  const showEdit = mode !== 'preview'
  const showPreview = previewable && mode !== 'edit'
  const cookTools: [Tool, string, React.ReactNode][] = [
    ['ing', 'Ingredient (@)', <Carrot className="h-4 w-4" />],
    ['cw', 'Cookware (#)', <CookingPot className="h-4 w-4" />],
    ['tm', 'Timer (~)', <Timer className="h-4 w-4" />],
    ['section', 'Section (==)', <Heading className="h-4 w-4" />],
    ['note', 'Note (>)', <StickyNote className="h-4 w-4" />],
    ['comment', 'Comment (--)', <MessageSquare className="h-4 w-4" />],
    ['meta', 'Title, servings and tags', <FileCog className="h-4 w-4" />],
  ]
  const mdTools: [Tool, string, React.ReactNode][] = [
    ['h', 'Heading', <Heading className="h-4 w-4" />],
    ['bold', 'Bold', <Bold className="h-4 w-4" />],
    ['italic', 'Italic', <Italic className="h-4 w-4" />],
    ['ul', 'Bulleted list', <List className="h-4 w-4" />],
    ['ol', 'Numbered list', <ListOrdered className="h-4 w-4" />],
    ['task', 'Checklist', <ListChecks className="h-4 w-4" />],
    ['quote', 'Quote', <Quote className="h-4 w-4" />],
    ['code', 'Code', <Code className="h-4 w-4" />],
    ['link', 'Link', <Link2 className="h-4 w-4" />],
  ]

  return (
    <div role="dialog" aria-label={`Editing ${name}`} className="enter-fade fixed inset-0 z-50 flex flex-col bg-slate-950 text-left">
      <header className="flex items-center gap-1 border-b border-slate-800 px-2 pt-[env(safe-area-inset-top)]">
        <IconButton label="Close editor" onClick={close}>
          <X className="h-5 w-5" />
        </IconButton>
        <div className="min-w-0 flex-1 px-1 py-2">
          <p className="truncate text-sm font-medium">{name}</p>
          <p className={cx('text-xs', info?.status === 'error' || info?.offline ? 'text-amber-400' : 'text-slate-400')}>{status}</p>
        </div>
        {others.length > 0 && (
          <div className="mr-1 flex items-center -space-x-2" aria-label={`Also here: ${others.map((p) => p.name).join(', ')}`}>
            {others.slice(0, 4).map((p) => (
              <span key={p.userId} title={`${p.name}${p.guest ? ' (guest)' : ''} is here${p.canWrite ? '' : ', viewing'}`}>
                <Avatar id={p.userId} name={p.name} version={p.avatar} size={28} className="ring-2 ring-slate-950" />
              </span>
            ))}
            {others.length > 4 && <span className="flex h-7 w-7 items-center justify-center rounded-full bg-slate-700 text-xs ring-2 ring-slate-950">+{others.length - 4}</span>}
          </div>
        )}
        {formattable && !readOnly && doc && mode !== 'preview' && (
          <Button className="mr-1" busy={formatting} onClick={tidy} title="Tidy the layout of the whole file (Shift+Alt+F)">
            <WandSparkles className="h-4 w-4" /> <span className="max-sm:hidden">Format</span>
          </Button>
        )}
        {previewable && (
          <div className="flex rounded-lg border border-slate-700 p-0.5" role="tablist" aria-label="View">
            {(
              [
                ['edit', 'Edit', <Pencil className="h-4 w-4" />],
                ...(wide ? [['split', 'Side by side', <Columns2 className="h-4 w-4" />]] : []),
                ['preview', 'Preview', <Eye className="h-4 w-4" />],
              ] as [Mode, string, React.ReactNode][]
            ).map(([m, label, icon]) => (
              <button
                key={m}
                role="tab"
                aria-selected={mode === m}
                aria-label={label}
                title={label}
                onClick={() => setMode(m)}
                className={cx('flex h-9 items-center gap-1.5 rounded-md px-2.5 text-sm', mode === m ? 'bg-slate-700 text-slate-50' : 'text-slate-400 hover:text-slate-200')}
              >
                {icon}
                <span className="max-sm:hidden">{label}</span>
              </button>
            ))}
          </div>
        )}
        {!readOnly && !live && (
          <Button variant="primary" className="ml-1" busy={saving} disabled={!dirty} onClick={() => save()}>
            <Save className="h-4 w-4" /> <span className="max-sm:hidden">Save</span>
          </Button>
        )}
      </header>

      {note && (
        <div role="status" className={cx('flex items-start gap-2 border-b px-3 py-2 text-sm', info?.status === 'error' ? 'border-amber-900 bg-amber-950/60 text-amber-200' : 'border-sky-900 bg-sky-950/60 text-sky-200')}>
          <p className="flex-1">{note}</p>
          {info?.status !== 'error' && (
            <button aria-label="Dismiss" onClick={() => setHiddenNote(note)} className="text-slate-400 hover:text-slate-200">
              <X className="h-4 w-4" />
            </button>
          )}
        </div>
      )}

      {(md || cook) && showEdit && !readOnly && (
        <div className="flex gap-0.5 overflow-x-auto border-b border-slate-800 px-2 py-1" role="toolbar" aria-label="Formatting">
          {(cook ? cookTools : mdTools).map(([k, label, icon]) => (
            <button key={k} aria-label={label} title={label} onClick={() => format(k)} className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-slate-300 hover:bg-slate-800">
              {icon}
            </button>
          ))}
        </div>
      )}

      {loadError ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
          <p className="text-red-400">{loadError}</p>
          <Button onClick={onClose}>Close</Button>
        </div>
      ) : !doc ? (
        <div className="flex flex-1 items-center justify-center">
          <Spinner className="h-8 w-8" />
        </div>
      ) : (
        <div className="flex min-h-0 flex-1">
          {showEdit && (
            <div className={cx('min-h-0 flex-1', showPreview && 'border-r border-slate-800')}>
              <Suspense
                fallback={
                  <div className="flex h-full items-center justify-center">
                    <Spinner className="h-6 w-6" />
                  </div>
                }
              >
                {live && liveExt ? (
                  <CodeEditor
                    key={live.session}
                    value={live.doc}
                    name={name}
                    readOnly={readOnly}
                    autoFocus={!readOnly}
                    onChange={setText}
                    onReady={(v) => {
                      cm.current = v
                      const k = keepCursor.current
                      if (v && k) {
                        const line = v.state.doc.line(Math.min(k.line, v.state.doc.lines))
                        v.dispatch({ selection: { anchor: line.from + Math.min(k.col, line.length) }, scrollIntoView: true })
                        keepCursor.current = null
                      }
                    }}
                    extensions={[liveExt, wikiExt]}
                  />
                ) : (
                  <CodeEditor value={text} name={name} readOnly={readOnly} autoFocus={!readOnly} onChange={setText} onReady={(v) => (cm.current = v)} extensions={wikiExt} />
                )}
              </Suspense>
            </div>
          )}
          {showPreview && csv && (
            <div className="min-h-0 flex-1">
              <Suspense fallback={<Spinner className="h-6 w-6" />}>
                <CsvTable text={text} name={name} />
              </Suspense>
            </div>
          )}
          {showPreview && !csv && (
            <div className="min-h-0 flex-1 overflow-auto p-4 pb-[calc(1rem+env(safe-area-inset-bottom))] text-slate-200">
              <div className="mx-auto max-w-3xl">
                <Suspense fallback={<Spinner className="h-6 w-6" />}>
                  {cook ? <RecipeView text={text} name={name} resolve={link ? undefined : resolve} /> : <Markdown text={text} resolve={resolve} wiki={notes.wiki} />}
                </Suspense>
              </div>
            </div>
          )}
        </div>
      )}

      {unsent !== null && (
        <Modal title="Your last changes didn’t get through" onClose={() => setUnsent(null)}>
          <p className="text-sm text-slate-300">
            “{name}” was opened again (it changed somewhere else, or the connection to Browsy was reset) before what you typed last reached it. The file now shows the
            latest saved text.
          </p>
          <div className="mt-4 grid gap-2">
            {link ? (
              <ChoiceButton
                title="Copy mine"
                hint="Your text goes to the clipboard, to paste where you like"
                onClick={() =>
                  void copyText(unsent).then((ok) => {
                    if (!ok) return toast('Copying was not allowed', 'error')
                    setUnsent(null)
                    toast('Copied')
                  })
                }
              />
            ) : (
              <ChoiceButton title="Save mine as a copy" hint="Your text goes in a new file next to this one" onClick={() => saveCopy(unsent)} />
            )}
            <ChoiceButton title="Discard mine" hint="Keep the file as it is now" onClick={() => setUnsent(null)} />
          </div>
        </Modal>
      )}

      {conflict && (
        <Modal title="The file changed meanwhile" onClose={() => setConflict(false)}>
          <p className="text-sm text-slate-300">Someone (or another device) saved “{name}” after you opened it. What should happen to your version?</p>
          <div className="mt-4 grid gap-2">
            <ChoiceButton title="Save mine as a copy" hint="Both versions are kept" onClick={() => saveCopy()} />
            <ChoiceButton title="Replace theirs with mine" hint="Their changes are lost" onClick={() => save(true)} />
            <ChoiceButton
              title="Discard mine and reload"
              hint="Your changes are lost"
              onClick={() => {
                setConflict(false)
                setDoc(null)
                load()
              }}
            />
          </div>
        </Modal>
      )}
    </div>
  )
}

function ChoiceButton({ title, hint, onClick }: { title: string; hint: string; onClick: () => void }) {
  return (
    <button onClick={onClick} className="rounded-lg border border-slate-700 p-3 text-left hover:border-sky-500">
      <div className="font-medium">{title}</div>
      <div className="text-xs text-slate-400">{hint}</div>
    </button>
  )
}
