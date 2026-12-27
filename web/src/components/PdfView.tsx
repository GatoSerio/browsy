import { useEffect, useRef, useState } from 'react'
import { Bookmark, BookmarkCheck, List } from 'lucide-react'
import * as pdfjs from 'pdfjs-dist'
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url'
import type { Bars } from '../lib/bars'
import { loadPlace, savePlace, type PlaceKeeper } from '../lib/place'
import { BookmarkList, useBookmarks } from './Bookmarks'
import { Spinner, cx } from './ui'
import { useScrollZoom } from './Zoom'
import { locale, tr } from '../lib/i18n'

pdfjs.GlobalWorkerOptions.workerSrc = workerUrl

// Renders every page to a canvas, lazily as it scrolls into view. Works the
// same on phones, where browsers don't show PDFs inline.
export default function PdfView({ url, place, bars }: { url: string; place?: PlaceKeeper; bars?: Bars }) {
  const [doc, setDoc] = useState<pdfjs.PDFDocumentProxy | null>(null)
  const [error, setError] = useState('')
  const [ratio, setRatio] = useState('') // of its first page, which the others mostly share
  const scroller = useRef<HTMLDivElement>(null)
  const [page, setPage] = useState(1) // the one being read
  const [list, setList] = useState(false)
  const bookmarks = useBookmarks(place?.marks)
  const { zoom } = useScrollZoom(scroller, !!doc)
  useEffect(() => {
    const task = pdfjs.getDocument({ url, withCredentials: true })
    task.promise.then(async (d) => {
      const v = await d.getPage(1).then((p) => p.getViewport({ scale: 1 }), () => null)
      setRatio(v ? `${v.width} / ${v.height}` : '210 / 297')
      setDoc(d)
    }, (e) => setError(String(e?.message ?? e)))
    return () => {
      task.destroy()
    }
  }, [url])
  // The page at the top of the window, kept as you go.
  useEffect(() => {
    const sc = scroller.current
    if (!sc || !doc) return
    let t = 0
    let now: number | null = null
    const keep = () => {
      clearTimeout(t)
      if (now) savePlace(url, { at: now, progress: doc.numPages > 1 ? +((now - 1) / (doc.numPages - 1)).toFixed(4) : 0, finished: doc.numPages > 1 && now === doc.numPages }, place)
      now = null
    }
    const onScroll = () => {
      // The first that shows a good part of itself, or the last at the end.
      const top = sc.getBoundingClientRect().top
      const pages = Array.from(sc.children)
      const i = pages.findIndex((p) => p.getBoundingClientRect().bottom - top >= p.clientHeight * 0.4)
      now = i < 0 || sc.scrollTop + sc.clientHeight >= sc.scrollHeight - 4 ? pages.length : i + 1
      setPage(now)
      clearTimeout(t)
      t = window.setTimeout(keep, 400)
    }
    const at = Math.min(loadPlace(url, place)?.at ?? 1, doc.numPages)
    // Once the pages have their width.
    const first = window.setTimeout(() => {
      if (at > 1) sc.children[at - 1]?.scrollIntoView()
      setPage(at)
      sc.addEventListener('scroll', onScroll)
    }, 150)
    return () => {
      clearTimeout(first)
      sc.removeEventListener('scroll', onScroll)
      keep()
    }
  }, [doc, url, place])
  if (error) return <p className="p-6 text-center text-bad">{/password/i.test(error) ? tr('This PDF is protected with a password. Download it to open it with a PDF app.') : tr('Could not open this PDF: {error}', { error })}</p>
  if (!doc) return <Spinner className="h-8 w-8" />
  const pages = (
    <div ref={scroller} onClick={bars?.tap} className={cx('w-full overflow-auto bg-lift py-4', place?.marks ? 'min-h-0 flex-1' : 'h-full')}>
      {Array.from({ length: doc.numPages }, (_, i) => (
        <Page key={i} doc={doc} num={i + 1} ratio={ratio} zoom={zoom} />
      ))}
    </div>
  )
  if (!place?.marks) return pages
  const marked = bookmarks.marks.filter((m) => m.at === page)
  const tool = 'flex min-h-8 items-center gap-1 rounded-mark px-2 text-soft hover:bg-lift'
  return (
    <div className="relative flex h-full w-full flex-col">
      <div className={cx('flex items-center gap-1 border-b border-lift bg-ground px-2 py-1 text-side', bars?.hidden && 'hidden')}>
        <button className={cx(tool, list && 'bg-lift')} aria-expanded={list} onClick={() => setList((l) => !l)}>
          <List className="h-4 w-4" /> {tr('Bookmarks')}{bookmarks.marks.length > 0 && ` (${bookmarks.marks.length})`}
        </button>
        <span className="flex-1 text-center text-faint tabular-nums">
          {tr('{page} of {numPages}', { page, numPages: doc.numPages })}
        </span>
        <button
          className={cx(tool, marked.length > 0 && 'text-accent')}
          aria-pressed={marked.length > 0}
          aria-label={tr('Bookmark this page')}
          title={marked.length ? tr('Remove the bookmark') : tr('Bookmark this page')}
          onClick={() => {
            if (!marked.length) bookmarks.add({ at: page, frac: 0, label: tr('Page {page}', { page }) })
            else if (marked.length === 1 && !marked[0].note) bookmarks.remove(marked[0].id)
            else setList(true)
          }}
        >
          {marked.length ? <BookmarkCheck className="h-4 w-4" /> : <Bookmark className="h-4 w-4" />}
        </button>
      </div>
      <div className="relative flex min-h-0 flex-1 flex-col">
        {pages}
        {list && <div aria-hidden className="absolute inset-0 z-10" onClick={() => setList(false)} />}
        {list && (
          <nav aria-label={tr('Bookmarks')} className="enter-left absolute inset-y-0 left-0 z-10 w-80 max-w-[85%] overflow-y-auto border-r border-lift bg-ground p-2 shadow-xl">
            <BookmarkList
              bookmarks={bookmarks}
              where={(m) => new Date(m.created * 1000).toLocaleDateString(locale)}
              onGo={(m) => {
                scroller.current?.children[m.at - 1]?.scrollIntoView()
                setList(false)
              }}
            />
          </nav>
        )}
      </div>
    </div>
  )
}

// How far from the window pages are kept drawn, on both sides. A page in full
// size takes megabytes: a long PDF drawn whole would run a phone out of memory.
const KEEP = '1200px 0px'

// The most pixels one page is drawn with. An iPhone draws nothing at all above
// 16 million.
const PIXELS = 8e6

function Page({ doc, num, ratio, zoom }: { doc: pdfjs.PDFDocumentProxy; num: number; ratio: string; zoom: number }) {
  const box = useRef<HTMLDivElement>(null)
  const sheet = useRef<HTMLDivElement>(null)
  const [near, setNear] = useState(num <= 2)
  const [size, setSize] = useState<{ width: number; height: number } | null>(null) // of the page, once read
  const [room, setRoom] = useState(0) // the width there is, before any zoom
  useEffect(() => {
    const el = box.current!
    const sc = el.parentElement!
    const io = new IntersectionObserver(([e]) => setNear(e.isIntersecting), { root: sc, rootMargin: KEEP })
    const ro = new ResizeObserver(() => setRoom(sc.clientWidth))
    io.observe(el)
    ro.observe(sc)
    return () => {
      io.disconnect()
      ro.disconnect()
    }
  }, [])
  const width = Math.min(Math.max(room - 16, 0), 1000)
  useEffect(() => {
    if (!near) sheet.current?.replaceChildren()
    if (!near || !width) return
    let task: ReturnType<pdfjs.PDFPageProxy['render']> | null = null
    let cancelled = false
    doc.getPage(num).then(
      (page) => {
        const on = sheet.current
        if (cancelled || !on) return
        const base = page.getViewport({ scale: 1 })
        setSize({ width: base.width, height: base.height })
        const sharp = (width / base.width) * zoom * (window.devicePixelRatio || 1)
        const viewport = page.getViewport({ scale: Math.min(sharp, Math.sqrt(PIXELS / (base.width * base.height))) })
        const canvas = document.createElement('canvas')
        canvas.className = 'block h-full w-full'
        canvas.width = viewport.width
        canvas.height = viewport.height
        // The one there is stays until the sharper one is done.
        if (!on.firstChild) on.replaceChildren(canvas)
        task = page.render({ canvas, viewport })
        task.promise.then(() => !cancelled && on.replaceChildren(canvas), () => {})
      },
      () => {},
    )
    return () => {
      cancelled = true
      task?.cancel()
    }
  }, [doc, num, near, width, zoom])
  return (
    <div ref={box} className="mb-4 flex w-max min-w-full justify-center px-2" aria-label={tr('Page {num} of {numPages}', { num, numPages: doc.numPages })} role="img">
      <div ref={sheet} data-page className="shrink-0 bg-white shadow-lg" style={{ width: `calc(${width ? `${width}px` : 'min(100vw - 1rem, 1000px)'} * var(--zoom, 1))`, aspectRatio: size ? `${size.width} / ${size.height}` : ratio }} />
    </div>
  )
}
