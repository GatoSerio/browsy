import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { strFromU8 } from 'fflate'
import { Bookmark, BookmarkCheck, BookOpenText, ChevronLeft, ChevronRight, List, Type } from 'lucide-react'
import { BookText } from '../lib/bookText'
import { openEpub, resolveHref, type Book } from '../lib/epub'
import { isSvg, rasterUrl, svgDataUrl } from '../lib/blobs'
import { loadPlace, savePlace, type Mark, type PlaceKeeper, type Progress } from '../lib/place'
import type { Bars } from '../lib/bars'
import { FONTS, WIDTHS, loadReaderPrefs, pageColours, saveReaderPrefs, type ReaderPrefs } from '../lib/readerPrefs'
import { cleanHtmlFragment } from '../lib/sanitize'
import { BookmarkList, useBookmarks } from './Bookmarks'
import { Failed, tool, useFileBytes, useReaderKeys } from './readerParts'
import ReaderSettings from './ReaderSettings'
import WordPanel from './WordPanel'
import { Spinner, cx } from './ui'

export function EpubReader({ url, size, place, bars }: { url: string; size: number; place?: PlaceKeeper; bars?: Bars }) {
  const { data, error } = useFileBytes(url, size)
  const [book, setBook] = useState<Book | null>(null)
  const [bad, setBad] = useState<string | null>(null)
  useEffect(() => {
    if (!data) return
    try {
      setBook(openEpub(data))
    } catch (e) {
      setBad(e instanceof Error ? e.message : 'This book couldn’t be opened.')
    }
  }, [data])
  if (error || bad) return <Failed error={error ?? bad!} />
  if (!book) return <Spinner className="h-8 w-8" />
  if (!book.chapters.length) return <Failed error="This book has no pages." />
  return <Reader book={book} placeKey={url} place={place} bars={bars} />
}

// chapterOf is a chapter, cleaned of scripts and styles, with its pictures
// and links pointing inside the book.
function chapterOf(book: Book, path: string, blobUrl: (path: string) => string | null): DocumentFragment | null {
  const raw = strFromU8(book.file(path) ?? new Uint8Array())
  let doc = new DOMParser().parseFromString(raw, 'application/xhtml+xml')
  if (doc.querySelector('parsererror')) doc = new DOMParser().parseFromString(raw, 'text/html')
  // Covers are often an SVG holding an <image>.
  doc.querySelectorAll('svg').forEach((svg) => {
    const im = Array.from(svg.getElementsByTagName('image'))[0]
    const href = im?.getAttribute('href') ?? im?.getAttributeNS('http://www.w3.org/1999/xlink', 'href')
    if (href) {
      const img = doc.createElement('img')
      img.setAttribute('src', href)
      svg.replaceWith(img)
    }
  })
  const body = doc.body ?? doc.documentElement
  // No classes: the book's own style sheets are dropped, and Browsy's
  // must not apply (lib/sanitize.ts).
  const frag = cleanHtmlFragment(body.innerHTML, {
    forbidTags: ['video', 'audio'],
    forbidAttr: ['class', 'width', 'height', 'align', 'bgcolor', 'color'],
  })
  frag?.querySelectorAll('img').forEach((img) => {
    const src = img.getAttribute('src')
    const u = src && !/^[a-z]+:/i.test(src) ? blobUrl(resolveHref(path, src)[0]) : null
    if (u) img.setAttribute('src', u)
    else img.remove()
  })
  frag?.querySelectorAll('a[href]').forEach((a) => {
    const href = a.getAttribute('href')!
    if (!/^(https?|mailto):/i.test(href)) {
      a.setAttribute('data-book-href', resolveHref(path, href).join('#'))
      a.removeAttribute('target')
    }
  })
  return frag
}

// Where to go in a chapter: to an offset of its text (0 to 1), a named
// spot, or its end.
type Spot = { frac?: number; anchor?: string; end?: boolean }
type Shown = { chapter: number; text: BookText }

function Reader({ book, placeKey, place, bars }: { book: Book; placeKey: string; place?: PlaceKeeper; bars?: Bars }) {
  const saved = useMemo(() => loadPlace(placeKey, place), [placeKey, place])
  const [chapter, setChapter] = useState(() => Math.min(saved?.at ?? 0, book.chapters.length - 1))
  const [prefs, setPrefs] = useState(loadReaderPrefs)
  const [side, setSide] = useState<'contents' | 'bookmarks' | null>(null)
  const [settings, setSettings] = useState(false)
  const [word, setWord] = useState<string | null>(null)
  const [picked, setPicked] = useState<{ text: string; frac: number } | null>(null) // selected text
  const [box, setBox] = useState({ w: 0, h: 0 }) // the room there is
  const [shown, setShown] = useState<Shown | null>(null) // the chapter drawn
  const [page, setPage] = useState({ n: 0, of: 1 })
  const [turning, setTurning] = useState(false) // animate
  const [view, setView] = useState<{ chapter: number; from: number; to: number; progress: number } | null>(null) // what is on screen
  const bookmarks = useBookmarks(place?.marks)

  const scroller = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLElement>(null)
  const here = useRef<Spot>({ frac: saved?.frac }) // where the person is in the chapter
  const pageNow = useRef(0)
  const seated = useRef(0) // the page or height that put on screen: moving on changes it
  const quiet = useRef(true) // not yet where it was left: nothing to keep
  const pointer = useRef('mouse')
  const touch = useRef<{ x: number; y: number } | null>(null)

  const urls = useRef(new Map<string, string>())
  useEffect(() => {
    const map = urls.current
    return () => {
      map.forEach((u) => u.startsWith('blob:') && URL.revokeObjectURL(u))
      map.clear()
    }
  }, [])
  // Pictures in the book: raster ones as blob: URLs, SVG ones as data: URLs
  // (an SVG blob opened in its own tab would run its scripts as Browsy),
  // anything else not at all.
  const blobUrl = useCallback(
    (path: string) => {
      let u = urls.current.get(path)
      if (!u) {
        const f = book.file(path)
        if (!f) return null
        const made = isSvg(path) ? svgDataUrl(f) : rasterUrl(f as BlobPart, path)
        if (!made) return null
        u = made
        urls.current.set(path, u)
      }
      return u
    },
    [book],
  )

  // ---- the page ----

  const rem = useMemo(() => parseFloat(getComputedStyle(document.documentElement).fontSize) || 16, [])
  const paged = prefs.pages
  const measure = WIDTHS[prefs.width] * rem * (prefs.size / 100)
  // Two pages side by side where both have a good width.
  const columns = paged && box.w > box.h && box.w >= Math.max(900, 2 * Math.min(measure, 26 * rem * (prefs.size / 100))) ? 2 : 1
  const margin = Math.floor(Math.max(box.w < 600 ? 20 : 36, (box.w / columns - measure) / 2))

  useLayoutEffect(() => {
    const sc = scroller.current!
    const read = () => setBox((b) => (b.w === sc.clientWidth && b.h === sc.clientHeight ? b : { w: sc.clientWidth, h: sc.clientHeight }))
    read()
    const ro = new ResizeObserver(read)
    ro.observe(sc)
    return () => ro.disconnect()
  }, [])

  useEffect(() => {
    const el = content.current!
    let gone = false
    quiet.current = true
    const frag = chapterOf(book, book.chapters[chapter], blobUrl)
    el.replaceChildren(...(frag ? [frag] : []))
    setPicked(null)
    // Once its pictures have their size, or soon.
    const pictures = Promise.all(Array.from(el.querySelectorAll('img'), (i) => i.decode().catch(() => {})))
    Promise.race([pictures, new Promise((r) => setTimeout(r, 1500))]).then(() => {
      if (!gone) setShown({ chapter, text: new BookText(el) })
    })
    return () => {
      gone = true
    }
  }, [book, chapter, blobUrl])

  // How much of the book comes before each chapter, by its text.
  const before = useMemo(() => {
    let n = 0
    const sums = [0]
    for (const c of book.chapters) sums.push((n += book.file(c)?.length ?? 0))
    return sums.map((s) => s / (n || 1))
  }, [book])

  // Which page something is on.
  const pageOf = useCallback((r: DOMRect) => Math.floor((r.left - content.current!.getBoundingClientRect().left + margin + 1) / box.w), [margin, box.w])

  const turnTo = useCallback((n: number, animate: boolean) => {
    pageNow.current = n
    setTurning(animate)
    setPage((p) => ({ ...p, n }))
  }, [])

  // ---- keeping the place ----

  const next = useRef<{ p: Progress; timer: number } | null>(null)
  const keep = useCallback(() => {
    if (!next.current) return
    clearTimeout(next.current.timer)
    savePlace(placeKey, next.current.p, place)
    next.current = null
  }, [placeKey, place])
  useEffect(() => keep, [keep])

  // settle notes what is on screen now.
  const settle = useCallback(() => {
    const sc = scroller.current
    if (!sc || !shown || shown.chapter !== chapter || quiet.current || !box.w) return
    const { text } = shown
    let from: number, to: number, atEnd: boolean, whole: boolean
    if (paged) {
      const n = pageNow.current
      const of = Math.max(1, Math.ceil((content.current!.scrollWidth + 2 * margin - 2) / box.w))
      from = text.first((r) => pageOf(r) >= n)
      to = text.first((r) => pageOf(r) > n)
      atEnd = n + 1 >= of
      whole = of === 1
    } else {
      const top = sc.getBoundingClientRect().top
      from = text.first((r) => r.bottom > top + 4)
      to = text.first((r) => r.top > top + sc.clientHeight - 4)
      const room = sc.scrollHeight - sc.clientHeight
      whole = room <= 4
      atEnd = sc.scrollTop >= room - 4
      if (sc.scrollTop <= 2) from = 0
    }
    if (paged && pageNow.current === 0) from = 0
    const frac = text.length ? +(from / text.length).toFixed(6) : 0
    // Only moving changes the place. A new size of letters starts the page
    // elsewhere, and going by that would creep back a little each time.
    const moved = Math.abs((paged ? pageNow.current : sc.scrollTop) - seated.current) > (paged ? 0 : 2)
    if (moved || here.current.frac === undefined) here.current = { frac }
    const at = here.current.frac!
    // Of the first chapter, often a cover, being seen whole isn't reading.
    const part = atEnd && !(whole && chapter === 0) ? 1 : frac
    const progress = +Math.min(1, before[chapter] + (before[chapter + 1] - before[chapter]) * part).toFixed(4)
    setView({ chapter, from: frac, to: text.length ? to / text.length : 1, progress })
    if (next.current) clearTimeout(next.current.timer)
    next.current = { p: { at: chapter, frac: at, progress, finished: progress >= 0.985 }, timer: window.setTimeout(keep, 400) }
  }, [shown, chapter, paged, margin, box.w, pageOf, before, keep])

  // seat goes to a spot of the chapter drawn.
  const seat = useCallback(
    (spot: Spot, animate = false) => {
      const sc = scroller.current
      const el = content.current
      if (!sc || !el || !shown || !box.w) return
      const target = spot.anchor ? el.querySelector(`[id="${CSS.escape(spot.anchor)}"], [name="${CSS.escape(spot.anchor)}"]`) : null
      const rect = target ? (target.getClientRects()[0] ?? target.getBoundingClientRect()) : spot.frac ? shown.text.rect(Math.round(spot.frac * shown.text.length)) : null
      if (paged) {
        const of = Math.max(1, Math.ceil((el.scrollWidth + 2 * margin - 2) / box.w))
        const n = spot.end || (spot.frac ?? 0) >= 1 ? of - 1 : rect ? pageOf(rect) : 0
        setPage({ n: 0, of })
        turnTo(Math.min(of - 1, Math.max(0, n)), animate)
      } else {
        sc.scrollTop = spot.end || (spot.frac ?? 0) >= 1 ? sc.scrollHeight : rect ? sc.scrollTop + rect.top - sc.getBoundingClientRect().top - (target ? 16 : 2) : 0
      }
      seated.current = paged ? pageNow.current : sc.scrollTop
      quiet.current = false
    },
    [shown, paged, margin, box.w, pageOf, turnTo],
  )

  // Drawn anew, by another chapter, size or way of reading: back to where
  // the person was.
  const look = [prefs.size, prefs.font, prefs.spacing, prefs.width, prefs.justify, prefs.pages].join()
  useLayoutEffect(() => {
    if (!shown || shown.chapter !== chapter) return
    seat(here.current)
    // After what this sets has been drawn.
    const t = window.setTimeout(settle, 60)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown, look, box.w, box.h, margin, columns])

  // A page turned.
  useEffect(() => {
    if (!paged) return
    const t = window.setTimeout(settle, 30)
    return () => clearTimeout(t)
  }, [page.n, paged, settle])
  useEffect(() => {
    const sc = scroller.current
    if (!sc || paged) return
    let t = 0
    const onScroll = () => {
      clearTimeout(t)
      t = window.setTimeout(settle, 120)
    }
    sc.addEventListener('scroll', onScroll)
    return () => {
      // Left while still moving.
      clearTimeout(t)
      sc.removeEventListener('scroll', onScroll)
    }
  }, [paged, settle])

  // ---- going about ----

  const open = (i: number, spot: Spot) => {
    if (i < 0 || i >= book.chapters.length) return
    setPicked(null)
    if (i === chapter) {
      here.current = spot
      seat(spot)
      setTimeout(settle, 60)
      return
    }
    settle()
    keep()
    here.current = spot
    quiet.current = true
    setChapter(i)
  }
  const goTo = (href: string) => {
    const [p, anchor] = href.split('#')
    open(
      book.chapters.findIndex((c) => c.toLowerCase() === p.toLowerCase()),
      anchor ? { anchor } : {},
    )
  }
  const forward = () => {
    if (quiet.current) return
    const sc = scroller.current!
    setPicked(null)
    if (paged) {
      if (pageNow.current + 1 < page.of) turnTo(pageNow.current + 1, true)
      else open(chapter + 1, {})
    } else if (sc.scrollTop + sc.clientHeight >= sc.scrollHeight - 4) open(chapter + 1, {})
    else sc.scrollBy({ top: sc.clientHeight * 0.9, behavior: 'smooth' })
  }
  const back = () => {
    if (quiet.current) return
    const sc = scroller.current!
    setPicked(null)
    if (paged) {
      if (pageNow.current > 0) turnTo(pageNow.current - 1, true)
      else open(chapter - 1, { end: true })
    } else if (sc.scrollTop <= 4) open(chapter - 1, { end: true })
    else sc.scrollBy({ top: -sc.clientHeight * 0.9, behavior: 'smooth' })
  }
  useReaderKeys((e) => {
    if (e.key === 'Escape') {
      if (word) setWord(null)
      else if (settings) setSettings(false)
      else if (side) setSide(null)
      else return false
      return true
    }
    // A button in use keeps its own keys.
    if (e.key === ' ' && e.target instanceof Element && e.target.closest('button, a, summary')) return false
    if (['ArrowRight', 'PageDown', ' '].includes(e.key) && !e.shiftKey) forward()
    else if (['ArrowLeft', 'PageUp'].includes(e.key) || (e.key === ' ' && e.shiftKey)) back()
    else return false
    return true
  })
  // The wheel turns pages, one for each push of it.
  const wheel = useRef({ forward, back })
  wheel.current = { forward, back }
  useEffect(() => {
    const sc = scroller.current
    if (!sc || !paged) return
    let last = 0
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey) return // zooming
      const d = Math.abs(e.deltaY) > Math.abs(e.deltaX) ? e.deltaY : e.deltaX
      const now = Date.now()
      const pause = now - last
      if (Math.abs(d) < 8) return
      if (pause < 350) return
      last = now
      if (d > 0) wheel.current.forward()
      else wheel.current.back()
    }
    sc.addEventListener('wheel', onWheel, { passive: true })
    return () => sc.removeEventListener('wheel', onWheel)
  }, [paged])

  // ---- words and bookmarks ----

  // Selected text can be looked up or marked. Double-clicking or holding a
  // word selects it.
  useEffect(() => {
    let t = 0
    const onSelect = () => {
      clearTimeout(t)
      t = window.setTimeout(() => {
        const s = document.getSelection()
        const text = s?.toString().replace(/\u00ad/g, '').replace(/\s+/g, ' ').trim()
        if (!s || !s.rangeCount || !text || !shown || !content.current?.contains(s.anchorNode)) return setPicked(null)
        const r = s.getRangeAt(0)
        const from = shown.text.offsetOf(r.startContainer, r.startOffset)
        if (from === null) return setPicked(null)
        setPicked({ text, frac: shown.text.length ? Math.min(1, from / shown.text.length) : 0 })
      }, 200)
    }
    document.addEventListener('selectionchange', onSelect)
    return () => {
      clearTimeout(t)
      document.removeEventListener('selectionchange', onSelect)
    }
  }, [shown])
  // The dictionary has words, and a few expressions.
  const term = picked && place?.word && picked.text.length <= 60 && picked.text.split(' ').length <= 4 && /\p{L}/u.test(picked.text) ? picked.text.replace(/^[^\p{L}\p{N}]+|[^\p{L}\p{N}]+$/gu, '') : null

  const seen = view?.chapter === chapter ? view : null
  const marked = seen ? bookmarks.marks.filter((m) => m.at === chapter && m.frac >= seen.from - 1e-6 && (m.frac < seen.to || seen.to >= 1)) : []
  const mark = async (frac: number, text?: string) => {
    if (!shown) return
    const label = text || shown.text.excerpt(Math.round(frac * shown.text.length)) || labelOf(chapter) || `Part ${chapter + 1}`
    await bookmarks.add({ at: chapter, frac: +frac.toFixed(6), label: label.slice(0, 200) })
  }
  const toggleMark = () => {
    if (!seen) return
    if (!marked.length) mark(seen.from)
    // One with a note, or more than one, is removed from the list.
    else if (marked.length === 1 && !marked[0].note) bookmarks.remove(marked[0].id)
    else setSide('bookmarks')
  }

  // ---- drawing ----

  const setPref = (p: Partial<ReaderPrefs>) => {
    const n = { ...prefs, ...p }
    setPrefs(n)
    saveReaderPrefs(n)
  }
  const places = useMemo(() => book.toc.map((t) => book.chapters.findIndex((c) => c.toLowerCase() === t.href.split('#')[0].toLowerCase())), [book])
  const tocAt = (i: number) => {
    const own = places.indexOf(i)
    if (own >= 0) return book.toc[own]
    return book.toc[places.reduce((best, p, j) => (p >= 0 && p <= i && (best < 0 || p >= places[best]) ? j : best), -1)]
  }
  const labelOf = (i: number) => tocAt(i)?.label
  const current = tocAt(chapter)
  const goMark = (m: Mark) => {
    open(Math.min(m.at, book.chapters.length - 1), { frac: m.frac })
    closeSide()
  }
  // On a wide window it stands beside the text, and stays.
  const closeSide = () => !window.matchMedia('(min-width: 64rem)').matches && setSide(null)
  const tabs = [book.toc.length > 0 && 'contents', !!place?.marks && 'bookmarks'].filter(Boolean) as ('contents' | 'bookmarks')[]
  const pad = Math.round(Math.min(40, box.h * 0.05))
  const type: React.CSSProperties = {
    fontSize: `${(prefs.size / 100) * 1.125}rem`,
    fontFamily: FONTS[prefs.font].css,
    lineHeight: prefs.spacing,
    textAlign: prefs.justify ? 'justify' : undefined,
  }
  const percent = seen ? `${Math.round(seen.progress * 100)}%` : ''

  return (
    <div className="flex h-full w-full flex-col">
      <div className={cx('flex items-center gap-1 border-b border-slate-800 bg-slate-950 px-2 py-1 text-xs', bars?.hidden && 'hidden')}>
        {tabs.length > 0 && (
          <button className={cx(tool, 'min-h-8', side && 'bg-slate-800')} onClick={() => setSide((s) => (s ? null : tabs[0]))} aria-expanded={!!side} aria-label={tabs.length > 1 ? 'Contents and bookmarks' : 'Contents'}>
            <List className="h-4 w-4" /> <span className="max-sm:hidden">Contents</span>
          </button>
        )}
        <span className="min-w-0 flex-1 truncate px-1 text-slate-400">
          <span className="text-slate-200">{book.title}</span>
          {book.author && ` · ${book.author}`}
          {current && <span className="max-sm:hidden"> · {current.label}</span>}
        </span>
        <span className="px-1 text-slate-400 tabular-nums">{percent}</span>
        {place?.marks && (
          <button className={cx(tool, 'min-h-8', marked.length > 0 && 'text-sky-400')} aria-pressed={marked.length > 0} disabled={!seen} onClick={toggleMark} title={marked.length ? 'Remove the bookmark' : 'Bookmark this page'} aria-label="Bookmark this page">
            {marked.length ? <BookmarkCheck className="h-4 w-4" /> : <Bookmark className="h-4 w-4" />}
          </button>
        )}
        <button className={cx(tool, 'min-h-8', settings && 'bg-slate-800')} aria-expanded={settings} onClick={() => setSettings((s) => !s)} title="Letters, colours and pages" aria-label="How the book looks">
          <Type className="h-4 w-4" />
        </button>
      </div>
      <div className="relative flex min-h-0 flex-1">
        {(settings || side) && (
          // A tap outside closes them. The contents stay beside a wide page.
          <div
            aria-hidden
            className={cx('absolute inset-0 z-10', !settings && 'lg:hidden')}
            onClick={() => {
              setSettings(false)
              closeSide()
            }}
          />
        )}
        {side && (
          <nav aria-label={side === 'contents' ? 'Contents' : 'Bookmarks'} className="enter-left absolute inset-y-0 left-0 z-10 flex w-80 max-w-[85%] shrink-0 flex-col border-r border-slate-800 bg-slate-950 text-sm shadow-xl lg:static lg:shadow-none">
            {tabs.length > 1 && (
              <div className="flex gap-1 border-b border-slate-800 p-1" role="tablist">
                {tabs.map((t) => (
                  <button key={t} role="tab" aria-selected={side === t} onClick={() => setSide(t)} className={cx('min-h-8 flex-1 rounded-md px-2', side === t ? 'bg-slate-800 text-slate-50' : 'text-slate-400')}>
                    {t === 'contents' ? 'Contents' : `Bookmarks${bookmarks.marks.length ? ` (${bookmarks.marks.length})` : ''}`}
                  </button>
                ))}
              </div>
            )}
            <div className="min-h-0 flex-1 overflow-y-auto p-2">
              {side === 'bookmarks' ? (
                <BookmarkList bookmarks={bookmarks} where={(m) => labelOf(m.at) || `Part ${m.at + 1}`} onGo={goMark} />
              ) : (
                book.toc.map((t, i) => (
                  <button
                    key={i}
                    onClick={() => {
                      goTo(t.href)
                      closeSide()
                    }}
                    style={{ paddingLeft: `${0.5 + t.depth}rem` }}
                    className={cx('block w-full rounded px-2 py-1 text-left hover:bg-slate-800', t === current ? 'text-sky-300' : 'text-slate-300')}
                  >
                    {t.label || '—'}
                  </button>
                ))
              )}
            </div>
          </nav>
        )}
        <div className={cx('book-page relative flex min-w-0 flex-1 flex-col', bars?.hidden && 'pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]')} style={pageColours(prefs)}>
          <div
            ref={scroller}
            data-paged={paged || undefined}
            className={cx('min-h-0 flex-1', paged ? 'book-paged' : 'overflow-y-auto')}
            onPointerDown={(e) => (pointer.current = e.pointerType)}
            onTouchStart={(e) => (touch.current = e.touches.length === 1 ? { x: e.touches[0].clientX, y: e.touches[0].clientY } : null)}
            onTouchEnd={(e) => {
              const from = touch.current
              touch.current = null
              if (!paged || !from || document.getSelection()?.toString()) return
              const dx = e.changedTouches[0].clientX - from.x
              if (Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(e.changedTouches[0].clientY - from.y) * 1.5) (dx < 0 ? forward : back)()
            }}
            onClick={(e) => {
              const link = (e.target as HTMLElement).closest('a')
              if (link) {
                const href = link.getAttribute('data-book-href')
                if (href) {
                  e.preventDefault()
                  goTo(href)
                }
                return
              }
              if (document.getSelection()?.toString()) return
              if (word) return setWord(null)
              if (picked) return
              if (!paged) return bars?.tap()
              // A finger turns at either side; the mouse only in the margins,
              // as it also picks words.
              const r = e.currentTarget.getBoundingClientRect()
              const edge = pointer.current === 'mouse' ? margin : r.width * 0.25
              if (e.clientX - r.left > r.width - edge) forward()
              else if (e.clientX - r.left < edge) back()
              else bars?.tap()
            }}
          >
            <article
              ref={content}
              lang={book.language}
              className={cx('book', !paged && 'mx-auto box-content px-5 py-8', paged && turning && 'motion-safe:transition-transform motion-safe:duration-200')}
              style={
                paged
                  ? {
                      ...type,
                      width: Math.max(1, box.w - 2 * margin),
                      height: Math.max(1, box.h - 2 * pad),
                      margin: `${pad}px ${margin}px`,
                      columnCount: columns,
                      columnGap: 2 * margin,
                      transform: `translateX(${-page.n * box.w}px)`,
                      ['--page-h' as string]: `${box.h - 2 * pad}px`,
                    }
                  : { ...type, maxWidth: `min(${measure}px, 100% - 2.5rem)` }
              }
            />
          </div>
          {/* How far the book is, when nothing else says it. */}
          {bars?.hidden && seen && <span aria-hidden className="absolute bottom-0 left-0 h-0.5 bg-[var(--book-muted)] opacity-60" style={{ width: `${seen.progress * 100}%` }} />}
          {/* Always at the bottom of the screen, however short the chapter. */}
          <div className={cx('flex items-center justify-between px-2 pb-[max(0.25rem,env(safe-area-inset-bottom))] text-xs', bars?.hidden && 'hidden')}>
            <button className="book-nav" aria-label={paged ? 'Previous page' : 'Previous chapter'} disabled={chapter === 0 && (!paged || page.n === 0)} onClick={() => (paged ? back() : open(chapter - 1, {}))}>
              <ChevronLeft className="h-5 w-5" /> {!paged && 'Previous'}
            </button>
            <span className="book-muted min-w-0 truncate tabular-nums">
              {labelOf(chapter) && <span className="max-sm:hidden">{labelOf(chapter)} · </span>}
              {paged ? `${page.n + 1} of ${page.of}` : `${chapter + 1} of ${book.chapters.length}`}
            </span>
            <button className="book-nav" aria-label={paged ? 'Next page' : 'Next chapter'} disabled={chapter + 1 >= book.chapters.length && (!paged || page.n + 1 >= page.of)} onClick={() => (paged ? forward() : open(chapter + 1, {}))}>
              {!paged && 'Next'} <ChevronRight className="h-5 w-5" />
            </button>
          </div>
          {picked && !word && (term || place?.marks) && (
            <div className="absolute inset-x-0 bottom-[calc(2.5rem+env(safe-area-inset-bottom))] z-10 flex justify-center px-3">
              {/* The selection must outlive the press. */}
              <div className="enter-rise flex max-w-full items-center gap-1 rounded-xl border border-slate-700 bg-slate-900 p-1 text-sm text-slate-100 shadow-2xl" onMouseDown={(e) => e.preventDefault()}>
                {term && (
                  <button className="flex min-h-10 min-w-0 items-center gap-2 rounded-lg px-3 hover:bg-slate-800" onClick={() => setWord(term)}>
                    <BookOpenText className="h-4 w-4 shrink-0 text-sky-400" /> <span className="truncate">Meaning of “{term}”</span>
                  </button>
                )}
                {place?.marks && (
                  <button
                    className="flex min-h-10 shrink-0 items-center gap-2 rounded-lg px-3 hover:bg-slate-800"
                    onClick={async () => {
                      await mark(picked.frac, picked.text)
                      document.getSelection()?.removeAllRanges()
                    }}
                  >
                    <Bookmark className="h-4 w-4 text-sky-400" /> Bookmark
                  </button>
                )}
              </div>
            </div>
          )}
          {word && place?.word && <WordPanel key={word} word={word} language={book.language} ask={place.word} onClose={() => setWord(null)} />}
        </div>
        {settings && <ReaderSettings prefs={prefs} set={setPref} />}
      </div>
    </div>
  )
}
