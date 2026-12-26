import { useEffect, useMemo, useRef, useState } from 'react'
import { strFromU8, unzipSync } from 'fflate'
import { ArrowLeftRight, BookOpen, Columns2 } from 'lucide-react'
import { rasterUrl } from '../lib/blobs'
import { loadPlace, savePlace } from '../lib/place'
import { Failed, tool, useFileBytes, useReaderKeys } from './readerParts'
import { Spinner, cx } from './ui'

// ---- Comics (.cbz) ----

const IMAGE = /\.(jpe?g|png|gif|webp|avif|bmp)$/i
const natural = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

export function ComicReader({ url, size }: { url: string; size: number }) {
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
  if (!comic.names.length) return <Failed error={'broken' in comic ? 'This comic couldn’t be opened.' : 'There are no pictures in this comic.'} />
  return <ComicPages data={data} names={comic.names} title={comic.title} defaultRtl={comic.rtl} placeKey={url} />
}

function ComicPages({ data, names, title, defaultRtl, placeKey }: { data: Uint8Array; names: string[]; title?: string; defaultRtl: boolean; placeKey: string }) {
  const [page, setPage] = useState(() => Math.min(loadPlace(placeKey)?.at ?? 0, names.length - 1))
  const [spread, setSpread] = useState(() => localStorage.getItem('browsy.comic.spread') === '1' && window.innerWidth >= 900)
  const [rtl, setRtl] = useState(defaultRtl)
  const [fitWidth, setFitWidth] = useState(false)
  const cache = useRef(new Map<string, string>())
  const touch = useRef<number | null>(null)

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
    savePlace(placeKey, { at: n, progress: names.length > 1 ? n / (names.length - 1) : 0 })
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
  const pages = rtl ? [...shown].reverse() : shown

  return (
    <div className="flex h-full w-full flex-col">
      <div className="flex flex-wrap items-center gap-1 border-b border-slate-800 bg-slate-950 px-2 py-1 text-xs">
        <span className="min-w-0 flex-1 truncate px-1 text-slate-300">{title}</span>
        <button className={cx(tool, fitWidth && 'bg-slate-800')} aria-pressed={fitWidth} onClick={() => setFitWidth((f) => !f)}>
          <ArrowLeftRight className="h-4 w-4" /> Fit width
        </button>
        <button
          className={cx(tool, spread && 'bg-slate-800', 'max-sm:hidden')}
          aria-pressed={spread}
          onClick={() => {
            localStorage.setItem('browsy.comic.spread', spread ? '0' : '1')
            setSpread(!spread)
          }}
        >
          <Columns2 className="h-4 w-4" /> Two pages
        </button>
        <button className={cx(tool, rtl && 'bg-slate-800')} aria-pressed={rtl} onClick={() => setRtl((r) => !r)} title="Right to left, as in manga">
          <BookOpen className="h-4 w-4" /> Right to left
        </button>
      </div>
      <div
        className={cx('relative min-h-0 flex-1 select-none', fitWidth ? 'overflow-y-auto' : 'flex items-center justify-center overflow-hidden')}
        onTouchStart={(e) => (touch.current = e.touches[0].clientX)}
        onTouchEnd={(e) => {
          if (touch.current === null) return
          const dx = e.changedTouches[0].clientX - touch.current
          touch.current = null
          if (Math.abs(dx) > 50) ((dx < 0) !== rtl ? forward : backward)()
        }}
        onClick={(e) => {
          const r = e.currentTarget.getBoundingClientRect()
          const x = (e.clientX - r.left) / r.width
          if (x > 0.65) (rtl ? backward : forward)()
          else if (x < 0.35) (rtl ? forward : backward)()
        }}
      >
        <div className={cx('flex justify-center', fitWidth ? 'w-full' : 'h-full w-full items-center')}>
          {pages.map((i) => (
            <img
              key={names[i]}
              src={src(i)}
              alt={`Page ${i + 1}`}
              draggable={false}
              className={cx(fitWidth ? 'h-auto' : 'max-h-full object-contain', pages.length > 1 ? (fitWidth ? 'w-1/2' : 'max-w-[50%]') : fitWidth ? 'w-full max-w-5xl' : 'max-w-full')}
            />
          ))}
        </div>
      </div>
      <div className="flex items-center gap-3 border-t border-slate-800 bg-slate-950 px-3 py-1.5 text-xs text-slate-400">
        <span className="tabular-nums">
          {shown.map((i) => i + 1).join('–')} of {names.length}
        </span>
        <input type="range" min={0} max={names.length - 1} value={first} onChange={(e) => go(+e.target.value)} className="flex-1" style={{ direction: rtl ? 'rtl' : 'ltr' }} aria-label="Page" />
      </div>
    </div>
  )
}
