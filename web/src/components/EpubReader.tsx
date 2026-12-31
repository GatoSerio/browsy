import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { strFromU8 } from 'fflate'
import { Bookmark, BookmarkCheck, BookOpenText, ChevronLeft, ChevronRight, List, Search, Trash2, Type, Volume2 } from 'lucide-react'
import { canSpeak, sentences, useAloud, type Sentence } from '../lib/aloud'
import { BookText } from '../lib/bookText'
import { chapterText, findIn, wanted, type ChapterText, type Hit } from '../lib/bookFind'
import { openEpub, resolveHref, type Book } from '../lib/epub'
import { isSvg, rasterUrl, svgDataUrl } from '../lib/blobs'
import { hours } from '../lib/format'
import { readStretch, readingPace } from '../lib/pace'
import { COLOURS, loadPlace, savePlace, type Colour, type Mark, type PlaceKeeper, type Progress } from '../lib/place'
import type { Bars } from '../lib/bars'
import { FONTS, WIDTHS, loadReaderPrefs, pageColours, saveReaderPrefs, type ReaderPrefs } from '../lib/readerPrefs'
import { cleanHtmlFragment } from '../lib/sanitize'
import { glide } from '../lib/motion'
import AloudBar from './AloudBar'
import BookFind, { type Finding } from './BookFind'
import { BookmarkList, Colours, useBookmarks } from './Bookmarks'
import { Failed, tool, useFileBytes, useReaderKeys } from './readerParts'
import ReaderSettings from './ReaderSettings'
import WordPanel from './WordPanel'
import { IconButton, Spinner, cx } from './ui'
import Choice from './Choice'
import { tr } from '../lib/i18n'

export function EpubReader({ url, size, place, bars }: { url: string; size: number; place?: PlaceKeeper; bars?: Bars }) {
  const { data, error } = useFileBytes(url, size)
  const [book, setBook] = useState<Book | null>(null)
  const [bad, setBad] = useState<string | null>(null)
  useEffect(() => {
    if (!data) return
    try {
      setBook(openEpub(data))
    } catch (e) {
      setBad(e instanceof Error ? e.message : tr('This book couldn’t be opened.'))
    }
  }, [data])
  if (error || bad) return <Failed error={error ?? bad!} />
  if (!book) return <Spinner className="h-8 w-8" />
  if (!book.chapters.length) return <Failed error={tr('This book has no pages.')} />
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
type Spot = { frac?: number; anchor?: string; end?: boolean; within?: boolean } // within: not right at the top
type Shown = { chapter: number; text: BookText }

// Passages are painted over the text without touching it, where the browser
// can (index.css has the colours). Elsewhere they are only in the list.
const paints = typeof Highlight !== 'undefined' && typeof CSS !== 'undefined' && 'highlights' in CSS
function paint(name: string, ranges: (Range | null)[]) {
  if (!paints) return
  const real = ranges.filter((r): r is Range => !!r)
  if (!real.length) return void CSS.highlights.delete(name)
  const h = new Highlight(...real)
  h.priority = name === 'browsy-aloud' ? 3 : name === 'browsy-hit' ? 2 : name === 'browsy-found' ? 1 : 0
  CSS.highlights.set(name, h)
}

// About how many characters each chapter has, without drawing it.
function sizes(book: Book): number[] {
  return book.chapters.map((c) => {
    const raw = strFromU8(book.file(c) ?? new Uint8Array())
    return raw.slice(Math.max(0, raw.search(/<body/i))).replace(/<[^>]*>/g, '').replace(/\s+/g, ' ').length
  })
}
const MOST_HITS = 500
const about = (seconds: number) => (seconds < 60 ? tr('under a minute') : hours(seconds))

function Reader({ book, placeKey, place, bars }: { book: Book; placeKey: string; place?: PlaceKeeper; bars?: Bars }) {
  const saved = useMemo(() => loadPlace(placeKey, place), [placeKey, place])
  const [chapter, setChapter] = useState(() => Math.min(saved?.at ?? 0, book.chapters.length - 1))
  const [prefs, setPrefs] = useState(loadReaderPrefs)
  const [side, setSide] = useState<'contents' | 'bookmarks' | 'find' | null>(null)
  const [settings, setSettings] = useState(false)
  const [word, setWord] = useState<string | null>(null)
  const [picked, setPicked] = useState<{ text: string; from: number; to: number } | null>(null) // selected text, by its offsets
  const [box, setBox] = useState({ w: 0, h: 0 }) // the room there is
  const [shown, setShown] = useState<Shown | null>(null) // the chapter drawn
  const [page, setPage] = useState({ n: 0, of: 1 })
  const [turning, setTurning] = useState(false) // animate
  const [view, setView] = useState<{ chapter: number; from: number; to: number; progress: number } | null>(null) // what is on screen
  const bookmarks = useBookmarks(place?.marks)
  const [litId, setLit] = useState<number | null>(null) // the highlight pressed
  const lit = bookmarks.marks.find((m) => m.id === litId)
  const [query, setQuery] = useState('')
  const [found, setFound] = useState<Finding | null>(null)
  const [hit, setHit] = useState<Hit | null>(null) // the one gone to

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
    setLit(null)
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

  const aloudRef = useRef(false) // being read aloud: says nothing of how fast the person reads
  // From when and where the page on screen has been read.
  const reading = useRef<{ chapter: number; from: number; since: number } | null>(null)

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
    // One page on, read at the pace of whoever turned it.
    const was = reading.current
    if (!was || was.chapter !== chapter || was.from !== from) {
      const screen = Math.max(1, to - from)
      if (was?.chapter === chapter && from > was.from && from - was.from < screen * 1.5 && document.visibilityState === 'visible' && !aloudRef.current) readStretch(from - was.from, (Date.now() - was.since) / 1000)
      reading.current = { chapter, from, since: Date.now() }
    }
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
        sc.scrollTop = spot.end || (spot.frac ?? 0) >= 1 ? sc.scrollHeight : rect ? sc.scrollTop + rect.top - sc.getBoundingClientRect().top - (target ? 16 : spot.within ? sc.clientHeight / 4 : 2) : 0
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
    else sc.scrollBy({ top: sc.clientHeight * 0.9, behavior: glide() })
  }
  const back = () => {
    if (quiet.current) return
    const sc = scroller.current!
    setPicked(null)
    if (paged) {
      if (pageNow.current > 0) turnTo(pageNow.current - 1, true)
      else open(chapter - 1, { end: true })
    } else if (sc.scrollTop <= 4) open(chapter - 1, { end: true })
    else sc.scrollBy({ top: -sc.clientHeight * 0.9, behavior: glide() })
  }
  useReaderKeys((e) => {
    if (e.key === 'Escape') {
      if (word) setWord(null)
      else if (lit) setLit(null)
      else if (settings) setSettings(false)
      else if (side) setSide(null)
      else if (aloud.now) aloud.stop()
      else return false
      return true
    }
    if (e.key === '/') {
      setSide('find')
      return true
    }
    // A button in use keeps its own keys.
    if (e.key === ' ' && e.target instanceof Element && e.target.closest('button, a, summary')) return false
    if (e.key === ' ' && aloud.now) {
      aloud.toggle()
      return true
    }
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

  // ---- searching ----

  const texts = useRef(new Map<number, ChapterText>())
  const textOf = useCallback(
    (i: number) => {
      let c = texts.current.get(i)
      if (!c) {
        const frag = chapterOf(book, book.chapters[i], () => null)
        c = chapterText(frag ?? document.createDocumentFragment())
        texts.current.set(i, c)
      }
      return c
    },
    [book],
  )
  useEffect(() => {
    const q = wanted(query)
    setHit(null)
    if (q.length < 2) return setFound(null)
    let gone = false
    const t = setTimeout(async () => {
      const hits: Hit[] = []
      let drawn = Date.now()
      setFound({ query: q, hits: [], busy: true, more: false })
      for (let i = 0; i < book.chapters.length && hits.length < MOST_HITS; i++) {
        hits.push(...findIn(textOf(i), i, q, MOST_HITS - hits.length))
        // A long book is searched bit by bit, showing what there is.
        if (Date.now() - drawn > 60) {
          setFound({ query: q, hits: [...hits], busy: true, more: false })
          await new Promise((r) => setTimeout(r))
          if (gone) return
          drawn = Date.now()
        }
      }
      setFound({ query: q, hits, busy: false, more: hits.length >= MOST_HITS })
    }, 250)
    return () => {
      gone = true
      clearTimeout(t)
    }
  }, [query, book, textOf])
  // What was found, in the chapter drawn, while the search is open or one
  // of its places is being looked at.
  useEffect(() => {
    const here = shown && found && (side === 'find' || hit) ? found.hits.filter((h) => h.chapter === shown.chapter) : []
    paint('browsy-found', here.filter((h) => h !== hit).map((h) => shown!.text.range(h.from, h.to)))
    paint('browsy-hit', here.filter((h) => h === hit).map((h) => shown!.text.range(h.from, h.to)))
  }, [shown, found, side, hit])

  // ---- reading aloud ----

  const said = useRef(new Map<number, Sentence[]>())
  const sentencesOf = useCallback(
    (i: number) => {
      let s = said.current.get(i)
      if (!s) said.current.set(i, (s = sentences(textOf(i), book.language)))
      return s
    },
    [textOf, book],
  )
  const aloud = useAloud({ chapters: book.chapters.length, sentencesOf, language: book.language })
  aloudRef.current = !!aloud.now
  const readFrom = (offset: number) => {
    setSettings(false)
    document.getSelection()?.removeAllRanges()
    const list = sentencesOf(chapter)
    const n = list.findIndex((s) => s.to > offset)
    if (n >= 0) aloud.start(chapter, n)
    else aloud.start(chapter + 1, 0)
  }
  // The page goes along with the voice.
  const follow = useRef(open)
  follow.current = open
  const { now } = aloud
  useEffect(() => {
    if (now && now.chapter !== chapter) follow.current(now.chapter, {})
    const s = now && shown?.chapter === now.chapter && now.chapter === chapter ? sentencesOf(chapter)[now.n] : undefined
    paint('browsy-aloud', s ? [shown!.text.range(s.from, s.to)] : [])
    const sc = scroller.current
    if (!s || !sc || !box.w) return
    const r = shown!.text.rect(s.from)
    if (!r) return
    if (paged) {
      const n = pageOf(r)
      if (n !== pageNow.current && n >= 0) turnTo(n, true)
    } else {
      const top = r.top - sc.getBoundingClientRect().top
      if (top < 0 || top > sc.clientHeight * 0.7) sc.scrollTo({ top: sc.scrollTop + top - sc.clientHeight / 5, behavior: glide() })
    }
    // Turning by hand is let be until the next sentence.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [now?.chapter, now?.n, shown, chapter, paged, box.w])

  // ---- highlights ----

  useEffect(() => {
    for (const c of COLOURS)
      paint(
        `browsy-${c}`,
        shown ? bookmarks.marks.filter((m) => m.colour === c && m.at === shown.chapter).map((m) => shown.text.range(Math.round(m.frac * shown.text.length), Math.round(m.upto! * shown.text.length))) : [],
      )
  }, [shown, bookmarks.marks])
  useEffect(() => () => ['found', 'hit', 'aloud', ...COLOURS].forEach((c) => paint(`browsy-${c}`, [])), [])
  // The highlight under a point of the page.
  const litAt = (x: number, y: number) => {
    if (!shown || !paints) return
    return bookmarks.marks.findLast((m) => {
      if (!m.colour || m.at !== shown.chapter) return false
      const r = shown.text.range(Math.round(m.frac * shown.text.length), Math.round(m.upto! * shown.text.length))
      return r && Array.from(r.getClientRects()).some((b) => x >= b.left && x <= b.right && y >= b.top && y <= b.bottom)
    })
  }
  const highlight = async (colour: Colour) => {
    if (!shown || !picked || !shown.text.length) return
    const { from, to, text } = picked
    if (await bookmarks.add({ at: chapter, frac: +(from / shown.text.length).toFixed(9), upto: +Math.min(1, to / shown.text.length).toFixed(9), colour, label: text.slice(0, 5000) })) document.getSelection()?.removeAllRanges()
  }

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
        const to = shown.text.offsetOf(r.endContainer, r.endOffset)
        if (from === null) return setPicked(null)
        setLit(null)
        setPicked({ text, from, to: Math.max(from + 1, to ?? shown.text.length) })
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
  const marked = seen ? bookmarks.marks.filter((m) => !m.colour && m.at === chapter && m.frac >= seen.from - 1e-6 && (m.frac < seen.to || seen.to >= 1)) : []
  const mark = async (frac: number, text?: string) => {
    if (!shown) return
    const label = text || shown.text.excerpt(Math.round(frac * shown.text.length)) || labelOf(chapter) || tr('Part {chapter}', { chapter: chapter + 1 })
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
  const partOf = (i: number) => labelOf(i) || tr('Part {x}', { x: i + 1 })
  const current = tocAt(chapter)
  const goMark = (m: Mark) => {
    open(Math.min(m.at, book.chapters.length - 1), { frac: m.frac, within: !!m.colour })
    closeSide()
  }
  const goHit = (h: Hit) => {
    const { length } = texts.current.get(h.chapter)!
    setHit(h)
    open(h.chapter, { frac: length ? h.from / length : 0, within: true })
    closeSide()
  }
  // How long the rest takes to read, at this person's pace.
  const chars = useMemo(() => sizes(book), [book])
  const left = useMemo(() => {
    if (!seen) return null
    const here = chars[seen.chapter] * (1 - seen.from)
    const cps = readingPace()
    return { chapter: here / cps, book: (here + chars.slice(seen.chapter + 1).reduce((a, b) => a + b, 0)) / cps }
  }, [seen, chars])
  // On a wide window it stands beside the text, and stays.
  const closeSide = () => !window.matchMedia('(min-width: 64rem)').matches && setSide(null)
  const tabs = [book.toc.length > 0 && 'contents', !!place?.marks && 'bookmarks', 'find'].filter(Boolean) as ('contents' | 'bookmarks' | 'find')[]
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
      <div className={cx('flex items-center gap-1 border-b border-lift bg-ground px-2 py-1 text-side', bars?.hidden && 'hidden')}>
        {tabs.length > 0 && (
          <button className={cx(tool, 'min-h-8', side && side !== 'find' && 'bg-lift')} onClick={() => setSide((s) => (s && s !== 'find' ? null : tabs[0]))} aria-expanded={!!side && side !== 'find'} aria-label={place?.marks ? tr('Contents and bookmarks') : tr('Contents')}>
            <List className="h-4 w-4" /> <span className="max-sm:hidden">{tr('Contents')}</span>
          </button>
        )}
        <span className="min-w-0 flex-1 truncate px-1 text-faint">
          <span className="text-soft">{book.title}</span>
          {book.author && ` · ${book.author}`}
          {current && <span className="max-sm:hidden"> · {current.label}</span>}
        </span>
        <span className="px-1 text-faint tabular-nums" title={left ? tr('About {book} to the end of the book', { book: about(left.book) }) : undefined}>
          {percent}
          {left && seen!.progress < 0.985 && <span className="max-sm:hidden"> {tr('· {book} left', { book: about(left.book) })}</span>}
        </span>
        <button className={cx(tool, 'min-h-8', side === 'find' && 'bg-lift')} aria-expanded={side === 'find'} onClick={() => setSide((s) => (s === 'find' ? null : 'find'))} title={tr('Search this book')} aria-label={tr('Search this book')}>
          <Search className="h-4 w-4" />
        </button>
        {canSpeak && (
          <button className={cx(tool, 'min-h-8', aloud.now && 'text-accent')} aria-pressed={!!aloud.now} disabled={!seen} onClick={() => (aloud.now ? aloud.stop() : readFrom(Math.round(seen!.from * shown!.text.length)))} title={tr('Read aloud')} aria-label={tr('Read aloud')}>
            <Volume2 className="h-4 w-4" />
          </button>
        )}
        {place?.marks && (
          <button className={cx(tool, 'min-h-8', marked.length > 0 && 'text-accent')} aria-pressed={marked.length > 0} disabled={!seen} onClick={toggleMark} title={marked.length ? tr('Remove the bookmark') : tr('Bookmark this page')} aria-label={tr('Bookmark this page')}>
            {marked.length ? <BookmarkCheck className="h-4 w-4" /> : <Bookmark className="h-4 w-4" />}
          </button>
        )}
        <button className={cx(tool, 'min-h-8', settings && 'bg-lift')} aria-expanded={settings} onClick={() => setSettings((s) => !s)} title={tr('Letters, colours and pages')} aria-label={tr('How the book looks')}>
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
          <nav aria-label={side === 'contents' ? tr('Contents') : side === 'find' ? tr('Search') : tr('Bookmarks')} className="enter-left absolute inset-y-0 left-0 z-10 flex w-80 max-w-[85%] shrink-0 flex-col border-r border-lift bg-ground text-read shadow-xl lg:static lg:shadow-none">
            {tabs.length > 1 && (
              <div className="p-2">
                <Choice small fill tabs label={tr('Beside the book')} value={side} onChange={setSide} options={tabs.map((t) => [t, t === 'contents' ? tr('Contents') : t === 'find' ? tr('Search') : tr('Bookmarks{x}', { x: bookmarks.marks.length ? ` (${bookmarks.marks.length})` : '' })] as const)} />
              </div>
            )}
            <div className="min-h-0 flex-1 overflow-y-auto p-2">
              {side === 'contents' && left && (
                <p className="px-2 pb-2 text-side text-faint">
                  {tr('{percent} read, about {book} left', { percent, book: about(left.book) })}
                </p>
              )}
              {side === 'bookmarks' ? (
                <BookmarkList bookmarks={bookmarks} title={book.title} where={(m) => partOf(m.at)} onGo={goMark} />
              ) : side === 'find' ? (
                <BookFind text={query} onText={setQuery} found={found} at={hit} where={partOf} onGo={goHit} />
              ) : (
                book.toc.map((t, i) => (
                  <button
                    key={i}
                    onClick={() => {
                      goTo(t.href)
                      closeSide()
                    }}
                    style={{ paddingLeft: `${0.5 + t.depth}rem` }}
                    className={cx('block w-full rounded-mark px-2 py-1 text-left hover:bg-lift', t === current ? 'text-accent' : 'text-soft')}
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
            tabIndex={paged ? undefined : 0}
            className={cx('min-h-0 flex-1', paged ? 'book-paged' : 'overflow-y-auto outline-none')}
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
              if (lit) return setLit(null)
              const m = litAt(e.clientX, e.clientY)
              if (m) return setLit(m.id)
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
          {aloud.now && <AloudBar aloud={aloud} language={book.language} />}
          {/* How far the book is, when nothing else says it. */}
          {bars?.hidden && seen && <span aria-hidden className="absolute bottom-0 left-0 h-0.5 bg-[var(--book-muted)] opacity-60" style={{ width: `${seen.progress * 100}%` }} />}
          {/* Always at the bottom of the screen, however short the chapter. */}
          <div className={cx('flex items-center justify-between px-2 pb-[max(0.25rem,env(safe-area-inset-bottom))] text-side', bars?.hidden && 'hidden')}>
            <button className="book-nav" aria-label={paged ? tr('Previous page') : tr('Previous chapter')} disabled={chapter === 0 && (!paged || page.n === 0)} onClick={() => (paged ? back() : open(chapter - 1, {}))}>
              <ChevronLeft className="h-5 w-5" /> {!paged && tr('Previous')}
            </button>
            <span className="book-muted min-w-0 truncate tabular-nums">
              {labelOf(chapter) && <span className="max-sm:hidden">{labelOf(chapter)} · </span>}
              {paged ? tr('{n} of {of}', { n: page.n + 1, of: page.of }) : tr('{chapter} of {n}', { chapter: chapter + 1, n: book.chapters.length })}
              {left && (paged ? page.n + 1 < page.of : seen!.to < 1) && tr(' · {chapter} left here', { chapter: about(left.chapter) })}
            </span>
            <button className="book-nav" aria-label={paged ? tr('Next page') : tr('Next chapter')} disabled={chapter + 1 >= book.chapters.length && (!paged || page.n + 1 >= page.of)} onClick={() => (paged ? forward() : open(chapter + 1, {}))}>
              {!paged && tr('Next')} <ChevronRight className="h-5 w-5" />
            </button>
          </div>
          {lit && !picked && !word && (
            <LitPanel key={lit.id} mark={lit} onColour={(colour) => bookmarks.change(lit.id, { colour })} onNote={(note) => bookmarks.change(lit.id, { note })} onRemove={() => bookmarks.remove(lit.id)} onClose={() => setLit(null)} />
          )}
          {picked && !word && (term || place?.marks || canSpeak) && (
            <div className="absolute inset-x-0 bottom-[calc(2.5rem+env(safe-area-inset-bottom))] z-10 flex justify-center px-3">
              {/* The selection must outlive the press. */}
              <div className="enter-rise flex max-w-full flex-wrap items-center justify-center gap-1 rounded-card border border-edge bg-raised p-1 text-read text-ink shadow-2xl" onMouseDown={(e) => e.preventDefault()}>
                {term && (
                  <button className="flex min-h-10 min-w-0 items-center gap-2 rounded-control px-3 hover:bg-lift" onClick={() => setWord(term)}>
                    <BookOpenText className="h-4 w-4 shrink-0 text-accent" /> <span className="truncate">{tr('Meaning of “{term}”', { term })}</span>
                  </button>
                )}
                {place?.marks && <Colours onPick={highlight} />}
                {canSpeak && (
                  <button className="flex min-h-10 shrink-0 items-center gap-2 rounded-control px-3 hover:bg-lift" title={tr('Read aloud from here')} aria-label={tr('Read aloud from here')} onClick={() => readFrom(picked.from)}>
                    <Volume2 className="h-4 w-4 text-accent" />
                  </button>
                )}
                {place?.marks && (
                  <button
                    className="flex min-h-10 shrink-0 items-center gap-2 rounded-control px-3 hover:bg-lift"
                    onClick={async () => {
                      await mark(shown?.text.length ? Math.min(1, picked.from / shown.text.length) : 0, picked.text)
                      document.getSelection()?.removeAllRanges()
                    }}
                  >
                    <Bookmark className="h-4 w-4 text-accent" /> <span className="max-sm:sr-only">{tr('Bookmark')}</span>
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

// A highlight that was pressed: its colour, a note, or away with it.
function LitPanel({ mark, onColour, onNote, onRemove, onClose }: { mark: Mark; onColour: (c: Colour) => void; onNote: (note: string) => Promise<boolean>; onRemove: () => void; onClose: () => void }) {
  const [note, setNote] = useState(mark.note ?? '')
  return (
    <section aria-label={tr('Highlight')} className="enter-rise absolute inset-x-0 bottom-0 z-20 space-y-2 rounded-t-card border-t border-edge bg-raised p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] text-read text-soft shadow-2xl sm:right-4 sm:bottom-4 sm:left-auto sm:w-96 sm:rounded-card sm:border">
      <div className="flex items-center">
        <Colours value={mark.colour} onPick={onColour} />
        <span className="flex-1" />
        <IconButton label={tr('Remove this highlight')} onClick={onRemove}>
          <Trash2 className="h-4 w-4" />
        </IconButton>
      </div>
      <textarea aria-label={tr('Note')} placeholder={tr('Write a note')} rows={3} maxLength={1000} value={note} onChange={(e) => setNote(e.target.value)} className="field w-full" />
      <div className="flex justify-end gap-2">
        <button className="min-h-9 rounded-mark px-3 text-soft hover:bg-lift" onClick={onClose}>
          {tr('Close')}
        </button>
        {note.trim() !== (mark.note ?? '') && (
          <button className="min-h-9 rounded-mark bg-main px-3 text-white" onClick={async () => (await onNote(note.trim())) && onClose()}>
            {tr('Save note')}
          </button>
        )}
      </div>
    </section>
  )
}
