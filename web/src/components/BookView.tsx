import { useEffect, useMemo, useRef, useState } from 'react'
import { strFromU8, unzipSync } from 'fflate'
import { ArrowLeftRight, Bookmark, BookmarkCheck, BookOpen, Columns2, List } from 'lucide-react'
import { rasterUrl } from '../lib/blobs'
import { loadPlace, savePlace, type PlaceKeeper } from '../lib/place'
import type { Bars } from '../lib/bars'
import { BookmarkList, useBookmarks } from './Bookmarks'
import { Failed, tool, useFileBytes, useReaderKeys } from './readerParts'
import { Spinner, cx } from './ui'
import { Zoom, useScrollZoom } from './Zoom'
import { locale, tr } from '../lib/i18n'

// ---- Comics (.cbz) ----

const IMAGE = /\.(jpe?g|png|gif|webp|avif|bmp)$/i
const natural = new Intl.Collator(locale, { numeric: true, sensitivity: 'base' })

export function ComicReader({ url, size, place, bars }: { url: string; size: number; place?: PlaceKeeper; bars?: Bars }) {
  const { data, error } = useFileBytes(url, size)
  const comic = useMemo(() => {
    if (!data) return null
    try {
      const names: string[] = []
      let info: string | undefined
      unzipSync(data, {
        filter: (f) => {
          const base = f.name.split('/').pop() ?? ''
          if (IMAGE.test(f.name) && !f.name.startsWith('__MACOSX/') && !base.startsWith('.')) names.push(f.name)
          if (base.toLowerCase() === 'comicinfo.xml') info = f.name
          return false
        },
      })
      names.sort(natural.compare)
      let title: string | undefined
      let rtl = false
      if (info) {
        const doc = new DOMParser().parseFromString(strFromU8(unzipSync(data, { filter: (f) => f.name === info })[info]), 'application/xml')
        const get = (n: string) => doc.getElementsByTagName(n)[0]?.textContent?.trim()
        title = [get('Series'), get('Number') && `#${get('Number')}`, get('Title')].filter(Boolean).join(' · ') || undefined
        rtl = get('Manga') === 'YesAndRightToLeft'
      }
      return { names, title, rtl }
    } catch {
      return { names: [] as string[], title: undefined, rtl: false, broken: true }
    }
  }, [data])
  if (error) return <Failed error={error} />
  if (!comic || !data) return <Spinner className="h-8 w-8" />
  if (!comic.names.length) return <Failed error={'broken' in comic ? tr('This comic couldn’t be opened.') : tr('There are no pictures in this comic.')} />
  return <ComicPages data={data} names={comic.names} title={comic.title} defaultRtl={comic.rtl} placeKey={url} place={place} bars={bars} />
}

function ComicPages({ data, names, title, defaultRtl, placeKey, place, bars }: { data: Uint8Array; names: string[]; title?: string; defaultRtl: boolean; placeKey: string; place?: PlaceKeeper; bars?: Bars }) {
  const [page, setPage] = useState(() => Math.min(loadPlace(placeKey, place)?.at ?? 0, names.length - 1))
  const [spread, setSpread] = useState(() => localStorage.getItem('browsy.comic.spread') === '1' && window.innerWidth >= 900)
  const [rtl, setRtl] = useState(defaultRtl)
  const [fitWidth, setFitWidth] = useState(false)
  const [list, setList] = useState(false)
  const bookmarks = useBookmarks(place?.marks)
  const cache = useRef(new Map<string, string>())
  const touch = useRef<number | null>(null)
  const scroller = useRef<HTMLDivElement>(null)
  const wide = useScrollZoom(scroller, fitWidth)

  useEffect(() => {
    const c = cache.current
    return () => c.forEach((u) => URL.revokeObjectURL(u))
  }, [])
  const src = (i: number) => {
    const name = names[i]
    if (!name) return undefined
    let u = cache.current.get(name)
    if (!u) {
      const bytes = unzipSync(data, { filter: (f) => f.name === name })[name]
      if (!bytes) return undefined
      const made = rasterUrl(bytes as BlobPart, name)
      if (!made) return undefined
      u = made
      cache.current.set(name, u)
      // Keep the pages around this one.
      if (cache.current.size > 12) {
        const [first, firstUrl] = cache.current.entries().next().value!
        URL.revokeObjectURL(firstUrl)
        cache.current.delete(first)
      }
    }
    return u
  }

  // In a spread the first page (the cover) is alone, then pages go in
  // pairs: 2–3, 4–5…
  const first = spread && page > 0 && page % 2 === 0 ? page - 1 : page
  const shown = spread && first > 0 && first + 1 < names.length ? [first, first + 1] : [first]
  const go = (p: number) => {
    const n = Math.max(0, Math.min(names.length - 1, p))
    setPage(n)
    wide.reset()
    const last = names.length > 1 && (n === names.length - 1 || (spread && n === names.length - 2 && n % 2 === 1))
    savePlace(placeKey, { at: n, progress: last ? 1 : names.length > 1 ? n / (names.length - 1) : 0, finished: last }, place)
  }
  const forward = () => go(first + (spread ? (first === 0 ? 1 : 2) : 1))
  const backward = () => go(first - (spread ? (first <= 1 ? 1 : 2) : 1))
  useEffect(() => {
    // Ready the next pages.
    for (const i of [page + 1, page + 2]) {
      const u = src(i)
      if (u) new Image().src = u
    }
  })
  useReaderKeys((e) => {
    if (e.key === 'ArrowRight') (rtl ? backward : forward)()
    else if (e.key === 'ArrowLeft') (rtl ? forward : backward)()
    else if (e.key === ' ' || e.key === 'PageDown') forward()
    else if (e.key === 'PageUp') backward()
    else if (e.key === 'Home') go(0)
    else if (e.key === 'End') go(names.length - 1)
    else return false
    return true
  })
  const marked = bookmarks.marks.filter((m) => shown.includes(m.at))
  const pages = rtl ? [...shown].reverse() : shown

  return (
    <div className="flex h-full w-full flex-col">
      <div className={cx('flex flex-wrap items-center gap-1 border-b border-lift bg-ground px-2 py-1 text-side', bars?.hidden && 'hidden')}>
        {place?.marks && (
          <button className={cx(tool, list && 'bg-lift')} aria-expanded={list} onClick={() => setList((l) => !l)}>
            <List className="h-4 w-4" /> {tr('Bookmarks')}{bookmarks.marks.length > 0 && ` (${bookmarks.marks.length})`}
          </button>
        )}
        <span className="min-w-0 flex-1 truncate px-1 text-soft">{title}</span>
        <button className={cx(tool, fitWidth && 'bg-lift')} aria-pressed={fitWidth} onClick={() => {
            wide.reset()
            setFitWidth((f) => !f)
          }}>
          <ArrowLeftRight className="h-4 w-4" /> {tr('Fit width')}
        </button>
        <button
          className={cx(tool, spread && 'bg-lift', 'max-sm:hidden')}
          aria-pressed={spread}
          onClick={() => {
            localStorage.setItem('browsy.comic.spread', spread ? '0' : '1')
            setSpread(!spread)
          }}
        >
          <Columns2 className="h-4 w-4" /> {tr('Two pages')}
        </button>
        <button className={cx(tool, rtl && 'bg-lift')} aria-pressed={rtl} onClick={() => setRtl((r) => !r)} title={tr('Right to left, as in manga')}>
          <BookOpen className="h-4 w-4" /> {tr('Right to left')}
        </button>
        {place?.marks && (
          <button
            className={cx(tool, marked.length > 0 && 'text-accent')}
            aria-pressed={marked.length > 0}
            aria-label={tr('Bookmark this page')}
            title={marked.length ? tr('Remove the bookmark') : tr('Bookmark this page')}
            onClick={() => {
              if (!marked.length) bookmarks.add({ at: first, frac: 0, label: tr('Page {first}', { first: first + 1 }) })
              else if (marked.length === 1 && !marked[0].note) bookmarks.remove(marked[0].id)
              else setList(true)
            }}
          >
            {marked.length ? <BookmarkCheck className="h-4 w-4" /> : <Bookmark className="h-4 w-4" />}
          </button>
        )}
      </div>
      <div className="relative flex min-h-0 flex-1 flex-col">
        {list && <div aria-hidden className="absolute inset-0 z-10" onClick={() => setList(false)} />}
        {list && (
          <nav aria-label={tr('Bookmarks')} className="enter-left absolute inset-y-0 left-0 z-10 w-80 max-w-[85%] overflow-y-auto border-r border-lift bg-ground p-2 shadow-xl">
            <BookmarkList
              bookmarks={bookmarks}
              where={(m) => new Date(m.created * 1000).toLocaleDateString(locale)}
              onGo={(m) => {
                go(m.at)
                setList(false)
              }}
            />
          </nav>
        )}
        <div
          ref={scroller}
          className={cx('relative min-h-0 flex-1 select-none', fitWidth ? 'overflow-auto' : 'flex items-center justify-center overflow-hidden')}
          onTouchStart={(e) => (touch.current = e.touches[0].clientX)}
          onTouchEnd={(e) => {
            if (touch.current === null) return
            const dx = e.changedTouches[0].clientX - touch.current
            touch.current = null
            if (wide.ours()) return
            if (Math.abs(dx) > 50) ((dx < 0) !== rtl ? forward : backward)()
          }}
          onClick={(e) => {
            if (wide.ours()) return bars?.tap()
            const r = e.currentTarget.getBoundingClientRect()
            const x = (e.clientX - r.left) / r.width
            if (x > 0.65) (rtl ? backward : forward)()
            else if (x < 0.35) (rtl ? forward : backward)()
            else bars?.tap()
          }}
        >
          {fitWidth ? (
            <div data-page className={cx('mx-auto flex w-[calc(100%*var(--zoom,1))]', pages.length === 1 && 'max-w-[calc(64rem*var(--zoom,1))]')}>
              {pages.map((i) => (
                <img key={names[i]} src={src(i)} alt={tr('Page {x}', { x: i + 1 })} draggable={false} className={cx('h-auto min-w-0', pages.length > 1 ? 'w-1/2' : 'w-full')} />
              ))}
            </div>
          ) : (
            <Zoom key={first} tapping onTap={bars?.tap}>
              {pages.map((i) => (
                <img key={names[i]} src={src(i)} alt={tr('Page {x}', { x: i + 1 })} draggable={false} className={cx('max-h-full object-contain', pages.length > 1 ? 'max-w-[50%]' : 'max-w-full')} />
              ))}
            </Zoom>
          )}
        </div>
      </div>
      <div className={cx('flex items-center gap-3 border-t border-lift bg-ground px-3 pt-1.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] text-side text-faint', bars?.hidden && 'hidden')}>
        <span className="tabular-nums">
          {tr('{shown} of {n}', { shown: shown.map((i) => i + 1).join('–'), n: names.length })}
        </span>
        <input type="range" min={0} max={names.length - 1} value={first} onChange={(e) => go(+e.target.value)} className="flex-1" style={{ direction: rtl ? 'rtl' : 'ltr' }} aria-label={tr('Page')} />
      </div>
    </div>
  )
}
