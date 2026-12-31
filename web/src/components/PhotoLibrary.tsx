import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { useWindowVirtualizer } from '@tanstack/react-virtual'
import { CalendarDays, Map as MapIcon } from 'lucide-react'
import { diskSource, photoTimeline, rawUrl, thumbUrl, type Entry, type TimelinePhoto } from '../api'
import { browserImage, joinPath, parentOf } from '../lib/format'
import { dayLabel, spanLabel, timeLabel } from '../lib/photos'
import FileIcon from './FileIcon'
import PhotoMap from './PhotoMap'
import Preview from './Preview'
import { Spinner, errorText } from './ui'
import Choice from './Choice'
import { locale, rich, tr } from '../lib/i18n'
import { filesUrl } from '../pages/Browser'

// The photos in a folder and the folders inside it: by date taken, grouped
// into events and days, or on a map.

type Mode = 'timeline' | 'map'

export default function PhotoLibrary({ disk, path }: { disk: string; path: string }) {
  const q = useQuery({
    queryKey: ['photos', disk, path],
    queryFn: () => photoTimeline(disk, path),
    // Photos not read yet: ask again until they all are.
    refetchInterval: (q) => (q.state.data?.pending ? 1500 : false),
    staleTime: 30_000,
  })
  const [mode, setModeState] = useState<Mode>(() => (localStorage.getItem('browsy.photos.mode') === 'map' ? 'map' : 'timeline'))
  const setMode = (m: Mode) => {
    setModeState(m)
    localStorage.setItem('browsy.photos.mode', m)
  }
  const [open, setOpen] = useState<string | null>(null)
  // Stable, so the preview keeps its keys while the page around it redraws.
  const close = useCallback(() => setOpen(null), [])
  const { key } = useLocation()
  useEffect(close, [key, close]) // its folder was opened from it
  const photos = useMemo(() => q.data?.photos ?? [], [q.data])
  const placed = useMemo(() => photos.filter((p) => p.lat !== undefined && p.lon !== undefined), [photos])
  // For the preview: the photos as files, in timeline order.
  const files = useMemo<Entry[]>(() => photos.map((p) => ({ name: p.name, isDir: false, size: p.size, mtime: p.mtime })), [photos])
  // On the map, the preview goes from place to place.
  const placedFiles = useMemo(() => {
    const on = new Set(placed.map((p) => p.name))
    return files.filter((f) => on.has(f.name))
  }, [files, placed])

  if (q.isPending)
    return (
      <div className="flex justify-center p-10">
        <Spinner className="h-7 w-7" />
      </div>
    )
  if (q.isError) return <p className="p-6 text-center text-bad">{errorText(q.error)}</p>
  const data = q.data!

  const n = (many: number) => <span className="text-side text-faint tabular-nums">{many.toLocaleString(locale)}</span>

  return (
    <div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 pt-2 pb-1">
        <Choice
          tabs
          label={tr('Show photos')}
          value={mode}
          onChange={setMode}
          options={[
            ['timeline', <>{rich('Timeline {n}', { n: n(photos.length) })}</>, <CalendarDays className="h-4 w-4" />],
            ['map', <>{rich('Map {n}', { n: n(placed.length) })}</>, <MapIcon className="h-4 w-4" />],
          ]}
        />
        <p className="text-side text-faint">
          {data.pending > 0 ? (
            <span className="inline-flex items-center gap-1.5">
              <Spinner className="h-3 w-3" /> {tr('Reading when and where photos were taken… {pending} to go', { pending: data.pending.toLocaleString(locale) })}
            </span>
          ) : data.more ? (
            tr('The newest {n} photos in this folder and the folders inside it.', { n: photos.length.toLocaleString(locale) })
          ) : (
            tr('Photos in this folder and the folders inside it.')
          )}
        </p>
      </div>
      {photos.length === 0 ? (
        <p className="p-10 text-center text-faint">{tr('There are no photos in this folder or the folders inside it.')}</p>
      ) : mode === 'timeline' ? (
        <TimelineGrid disk={disk} path={path} data={data} onOpen={setOpen} />
      ) : (
        <PhotoMap disk={disk} path={path} photos={placed} total={photos.length} onOpen={setOpen} />
      )}
      {open !== null && (
        <Preview
          source={diskSource(disk)}
          location={parentOf(joinPath(joinPath(disk, path), open))} // it may be in a folder inside
          folder={(p) => filesUrl(disk, p)}
          dir={path}
          files={mode === 'map' ? placedFiles : files}
          name={open}
          onNavigate={setOpen}
          onClose={close}
          onDownload={(name) => {
            const a = document.createElement('a')
            a.href = rawUrl(disk, joinPath(path, name), true)
            a.click()
          }}
        />
      )}
    </div>
  )
}

type Row = { kind: 'event'; label: string; sub: string } | { kind: 'day'; label: string } | { kind: 'photos'; from: number; to: number }

const EVENT_H = 52
const DAY_H = 34

function TimelineGrid({ disk, path, data, onOpen }: { disk: string; path: string; data: { photos: TimelinePhoto[]; events: { from: string; to: string; start: number; count: number; days: { date: string; start: number; count: number }[] }[] }; onOpen: (name: string) => void }) {
  const ref = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(([e]) => setWidth(e.contentRect.width))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const gap = 4
  const pad = 12
  const minCell = width < 640 ? 96 : 140
  const cols = Math.max(3, Math.floor((width - pad * 2 + gap) / (minCell + gap)))
  const cell = width ? (width - pad * 2 - gap * (cols - 1)) / cols : minCell

  const rows = useMemo(() => {
    const out: Row[] = []
    for (const ev of data.events) {
      const n = ev.count === 1 ? tr('1 photo') : tr('{count} photos', { count: ev.count.toLocaleString(locale) })
      const oneDay = ev.days.length === 1
      out.push({ kind: 'event', label: oneDay ? dayLabel(ev.days[0].date) : spanLabel(ev.from, ev.to), sub: oneDay ? n : tr('{n} · {n2} days', { n, n2: ev.days.length }) })
      for (const d of ev.days) {
        if (!oneDay) out.push({ kind: 'day', label: dayLabel(d.date) })
        for (let i = d.start; i < d.start + d.count; i += cols) out.push({ kind: 'photos', from: i, to: Math.min(i + cols, d.start + d.count) })
      }
    }
    return out
  }, [data, cols])

  const size = (i: number) => (rows[i].kind === 'event' ? EVENT_H : rows[i].kind === 'day' ? DAY_H : cell + gap)
  const virt = useWindowVirtualizer({ count: rows.length, estimateSize: size, overscan: 6, scrollMargin: ref.current?.offsetTop ?? 0 })
  useEffect(() => virt.measure(), [cell, rows, virt])

  return (
    <div ref={ref} className="relative" style={{ height: virt.getTotalSize() + pad }}>
      {width > 0 &&
        virt.getVirtualItems().map((v) => {
          const r = rows[v.index]
          const style = { transform: `translateY(${v.start - virt.options.scrollMargin}px)`, height: v.size, paddingInline: pad }
          if (r.kind === 'event')
            return (
              <div key={v.index} className="absolute inset-x-0 flex items-end gap-2 pb-2" style={style}>
                <h2 className="truncate text-base font-semibold text-ink">{r.label}</h2>
                <span className="shrink-0 pb-0.5 text-side text-faint">{r.sub}</span>
              </div>
            )
          if (r.kind === 'day')
            return (
              <div key={v.index} className="absolute inset-x-0 flex items-end pb-1.5 text-read text-faint" style={style}>
                {r.label}
              </div>
            )
          return (
            <div key={v.index} className="absolute inset-x-0 flex" style={{ ...style, gap }}>
              {data.photos.slice(r.from, r.to).map((p) => (
                <Tile key={p.name} disk={disk} path={joinPath(path, p.name)} photo={p} size={cell} onOpen={() => onOpen(p.name)} />
              ))}
            </div>
          )
        })}
    </div>
  )
}

function Tile({ disk, path, photo, size, onOpen }: { disk: string; path: string; photo: TimelinePhoto; size: number; onOpen: () => void }) {
  // Without a thumbnail (no image tools on the server), the photo itself
  // when the browser can show it.
  const [src, setSrc] = useState<'thumb' | 'raw' | 'none'>('thumb')
  const title = `${photo.name}\n${photo.exact ? tr('Taken') : tr('Saved')} ${dayLabel(photo.taken.slice(0, 10))}, ${timeLabel(photo.taken)}`
  return (
    <button onClick={onOpen} title={title} aria-label={photo.name} className="overflow-hidden rounded-mark bg-raised outline-accent hover:opacity-90 focus-visible:outline-2" style={{ width: size, height: size }}>
      {src === 'none' ? (
        <span className="flex h-full w-full items-center justify-center">
          <FileIcon kind="image" className="h-10 w-10" />
        </span>
      ) : (
        <img
          src={src === 'thumb' ? thumbUrl(disk, path) : rawUrl(disk, path)}
          alt=""
          loading="lazy"
          decoding="async"
          draggable={false}
          onError={() => setSrc(src === 'thumb' && browserImage(path) ? 'raw' : 'none')}
          className="h-full w-full object-cover"
        />
      )}
    </button>
  )
}
