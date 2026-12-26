import { useTitle } from '../lib/useTitle'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { Bookmark, ChevronDown, FolderSearch, Pencil, Search as SearchIcon, Trash2, X } from 'lucide-react'
import { api, sharingApi, type Hit, type SearchParams } from '../api'
import { formatBytes, formatShortDate } from '../lib/format'
import { LABELS } from '../lib/tags'
import { Thumb } from '../components/FileViews'
import { TagChips } from '../components/Tags'
import { Button, IconButton, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { filesUrl } from './Browser'

const PAGE = 100

const KINDS: [string, string][] = [
  ['', 'All'],
  ['folder', 'Folders'],
  ['image', 'Images'],
  ['video', 'Videos'],
  ['audio', 'Audio'],
  ['pdf', 'PDFs'],
  ['text', 'Text'],
  ['document', 'Documents'],
  ['archive', 'Archives'],
]
// Sizes: a number is the smallest size (min), "<n" the largest (max).
const SIZES: [string, string][] = [
  ['', 'Any size'],
  ['<1048576', 'Under 1 MB'],
  ['<10485760', 'Under 10 MB'],
  ['10485760', 'Over 10 MB'],
  ['104857600', 'Over 100 MB'],
  ['1073741824', 'Over 1 GB'],
]
// The filters a saved search keeps (savedsearch.go lists the same).
const SAVED_KEYS = ['q', 'in', 'kind', 'disk', 'min', 'max', 'days', 'year', 'from', 'to', 'sort', 'tag', 'label']
const thisYear = new Date().getFullYear()
const YEARS: [string, string][] = Array.from({ length: 12 }, (_, i) => [`y${thisYear - i}`, String(thisYear - i)])

// The time filter as unix seconds: the last N days, a year, or a range of
// dates (from and to included), in this device's time zone.
function timeRange(p: { days?: string; year?: string; from?: string; to?: string }): { after: string; before: string } {
  const secs = (d: Date) => String(Math.floor(d.getTime() / 1000))
  if (p.year && /^\d{4}$/.test(p.year)) return { after: secs(new Date(Number(p.year), 0, 1)), before: secs(new Date(Number(p.year) + 1, 0, 1)) }
  if (p.from || p.to) {
    const day = (v: string, plus = 0) => {
      const [y, m, d] = v.split('-').map(Number)
      return y && m && d ? secs(new Date(y, m - 1, d + plus)) : ''
    }
    return { after: p.from ? day(p.from) : '', before: p.to ? day(p.to, 1) : '' }
  }
  if (p.days) return { after: String(Math.floor(Date.now() / 1000) - Number(p.days) * 86400), before: '' }
  return { after: '', before: '' }
}
const DATES: [string, string][] = [
  ['', 'Any time'],
  ['1', 'Last 24 hours'],
  ['7', 'Last 7 days'],
  ['30', 'Last 30 days'],
  ['365', 'Last year'],
]
const SORTS: [string, string][] = [
  ['', 'Best match'],
  ['-mtime', 'Newest'],
  ['mtime', 'Oldest'],
  ['-size', 'Largest'],
  ['name', 'Name'],
]

export default function Search() {
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const q = params.get('q') ?? ''
  const kind = params.get('kind') ?? ''
  const disk = params.get('disk') ?? ''
  const minSize = params.get('min') ?? ''
  const maxSize = params.get('max') ?? ''
  const days = params.get('days') ?? ''
  const year = params.get('year') ?? ''
  const from = params.get('from') ?? ''
  const to = params.get('to') ?? ''
  const tag = params.get('tag') ?? ''
  const label = params.get('label') ?? ''
  const sort = params.get('sort') ?? ''
  const inContent = params.get('in') === 'content'
  const savedId = Number(params.get('saved') ?? 0)
  const tags = useQuery({ queryKey: ['tags', 'all'], queryFn: sharingApi.tags, staleTime: 30_000 })
  const saved = useQuery({ queryKey: ['saved-searches'], queryFn: sharingApi.savedSearches, staleTime: 60_000 })
  const smart = saved.data?.find((x) => x.id === savedId)
  const [text, setText] = useState(q)
  const input = useRef<HTMLInputElement>(null)
  const disks = useQuery({ queryKey: ['disks'], queryFn: api.disks })
  const info = useQuery({ queryKey: ['index'], queryFn: api.indexInfo, refetchInterval: (qr) => (qr.state.data?.disks.some((d) => d.status === 'scanning') ? 3000 : false) })

  // Start from the URL as it is right now (not as of the render that created
  // this function), so a delayed keystroke update cannot undo a filter chosen
  // in the meantime. React Router's functional form does not guarantee that.
  const set = (k: string, v: string) => setMany({ [k]: v })
  const setMany = (kv: Record<string, string>) => {
    const next = new URLSearchParams(window.location.search)
    for (const [k, v] of Object.entries(kv)) {
      if (v) next.set(k, v)
      else next.delete(k)
    }
    setParams(next, { replace: true })
  }

  // Search as you type, 250 ms after the last keystroke.
  useEffect(() => {
    if (text === q) return
    const t = setTimeout(() => set('q', text.trim() ? text : ''), 250)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text])
  useEffect(() => setText(q), [q])

  const { after, before } = useMemo(() => timeRange({ days, year, from, to }), [days, year, from, to])
  const query: SearchParams = {
    q,
    kind,
    disk,
    minSize,
    maxSize: maxSize || undefined,
    after,
    before: before || undefined,
    sort,
    tag: tag || undefined,
    label: label || undefined,
    limit: String(PAGE),
    in: inContent ? 'content' : undefined,
  }
  // Content search needs words; name search can also just filter.
  const active = inContent ? !!q.trim() : !!(q.trim() || kind || minSize || maxSize || days || year || from || to || tag || label || sort)
  const when = year ? `y${year}` : from || to ? 'range' : days
  const sizeValue = minSize || (maxSize ? `<${maxSize}` : '')
  // The filters as they are now, to save.
  const current = Object.fromEntries(SAVED_KEYS.map((k) => [k, params.get(k) ?? '']).filter(([, v]) => v))
  const changed = !!smart && JSON.stringify(Object.entries(current).sort()) !== JSON.stringify(Object.entries(smart.params).sort())
  const qc = useQueryClient()
  const dialogs = useDialogs()
  const toast = useToast()
  const saveSearch = async () => {
    const name = await dialogs.prompt({ title: 'Save this search', label: 'Name', value: suggestName(current), confirm: 'Save', message: 'It shows in the sidebar as a smart folder, with what matches at the time you open it.' })
    if (!name) return
    try {
      const ss = await sharingApi.saveSearch(name, current)
      qc.invalidateQueries({ queryKey: ['saved-searches'] })
      setMany({ saved: String(ss.id) })
      toast(`Saved “${ss.name}”`)
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  const results = useInfiniteQuery({
    queryKey: ['search', query],
    queryFn: ({ pageParam }) => api.search({ ...query, offset: String(pageParam) }),
    initialPageParam: 0,
    getNextPageParam: (last, all) => {
      const loaded = all.reduce((n, p) => n + p.hits.length, 0)
      return last.hits.length === PAGE && loaded < last.total ? loaded : undefined
    },
    enabled: active,
    staleTime: 0, // the index changes all the time; always ask again
    placeholderData: (prev) => prev,
  })
  const hits = results.data?.pages.flatMap((p) => p.hits) ?? []
  const first = results.data?.pages[0]

  const open = (h: Hit) => {
    if (h.isDir) navigate(filesUrl(h.disk, h.path))
    else navigate(`${filesUrl(h.disk, h.parent)}?view=${encodeURIComponent(h.name)}`)
  }

  useTitle(q ? `“${q}”` : 'Search')
  const indexed = info.data?.disks.reduce((n, d) => n + d.files, 0) ?? 0
  const content = info.data?.content
  const scanning = info.data?.disks.filter((d) => d.status === 'scanning') ?? []

  return (
    <div>
      <header className="sticky top-0 z-30 border-b border-slate-800 bg-slate-950/95 pt-[env(safe-area-inset-top)] backdrop-blur">
        <form
          className="flex flex-wrap items-center gap-2 px-3 py-2"
          onSubmit={(e) => {
            e.preventDefault()
            set('q', text)
            input.current?.blur() // hides the phone keyboard
          }}
        >
          <div className="relative min-w-60 flex-1">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-3 h-5 w-5 -translate-y-1/2 text-slate-500" />
            <input
              ref={input}
              type="search"
              enterKeyHint="search"
              autoFocus={!q}
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder={inContent ? 'Search inside documents…' : 'Search all disks…'}
              aria-label={inContent ? 'Search inside documents' : 'Search all disks'}
              className="h-11 w-full rounded-xl border border-slate-700 bg-slate-900 pr-10 pl-10 text-base outline-none focus:border-sky-500 [&::-webkit-search-cancel-button]:appearance-none"
            />
            {text && (
              <button type="button" aria-label="Clear" onClick={() => (setText(''), set('q', ''))} className="absolute top-1/2 right-0 flex h-10 w-10 -translate-y-1/2 items-center justify-center text-slate-400">
                <X className="h-5 w-5" />
              </button>
            )}
          </div>
          {content?.enabled && (
            <div role="radiogroup" aria-label="Search in" className="flex shrink-0 rounded-xl border border-slate-700 p-0.5 text-sm max-sm:w-full max-sm:[&>button]:flex-1 max-sm:[&>button]:py-1.5">
              {[
                ['', 'Names'],
                ['content', 'Contents'],
              ].map(([v, label]) => (
                <button
                  key={v}
                  type="button"
                  role="radio"
                  aria-checked={(v === 'content') === inContent}
                  onClick={() => set('in', v)}
                  className={cx('rounded-lg px-3 py-2', (v === 'content') === inContent ? 'bg-sky-900 text-sky-100' : 'text-slate-400 hover:text-slate-200')}
                >
                  {label}
                </button>
              ))}
            </div>
          )}
        </form>
        <div className="flex gap-2 overflow-x-auto px-3 pb-2 [scrollbar-width:none]">
          {KINDS.filter(([v]) => !inContent || ['', 'text', 'pdf', 'document'].includes(v)).map(([v, label]) => (
            <button
              key={v}
              onClick={() => set('kind', v)}
              className={cx('shrink-0 rounded-full border px-3 py-1.5 text-sm', kind === v ? 'border-sky-500 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-300')}
            >
              {label}
            </button>
          ))}
        </div>
        <div className="flex gap-2 overflow-x-auto px-3 pb-2 [scrollbar-width:none]">
          <Select label="Disk" value={disk} onChange={(v) => set('disk', v)} options={[['', 'All disks'], ...(disks.data ?? []).map((d) => [d.name, d.name] as [string, string])]} />
          <Select label="Size" value={sizeValue} onChange={(v) => setMany(v.startsWith('<') ? { min: '', max: v.slice(1) } : { min: v, max: '' })} options={SIZES} />
          <Select
            label="Modified"
            value={when}
            onChange={(v) =>
              setMany(
                v === 'range'
                  ? { days: '', year: '', from: from || new Date(Date.now() - 30 * 86400_000).toISOString().slice(0, 10), to }
                  : v.startsWith('y')
                    ? { days: '', year: v.slice(1), from: '', to: '' }
                    : { days: v, year: '', from: '', to: '' },
              )
            }
            options={[...DATES, ...YEARS, ['range', 'Between dates…']]}
          />
          {(tags.data?.length ?? 0) > 0 && (
            <Select label="Tag" value={tag} onChange={(v) => set('tag', v)} options={[['', 'Any tag'], ...tags.data!.map((t) => [t.tag, `#${t.tag}`] as [string, string])]} />
          )}
          <Select label="Colour" value={label} onChange={(v) => set('label', v)} options={[['', 'Any colour'], ...LABELS.map((l) => [l.color, l.name] as [string, string])]} />
          <Select label="Sort" value={sort} onChange={(v) => set('sort', v)} options={SORTS} />
          {active && !smart && (
            <button onClick={saveSearch} className="ml-auto flex shrink-0 items-center gap-1.5 rounded-full border border-slate-700 px-3 py-1.5 text-sm text-slate-300 hover:border-sky-500">
              <Bookmark className="h-4 w-4" /> Save search
            </button>
          )}
        </div>
        {when === 'range' && (
          <div className="flex flex-wrap items-center gap-2 px-3 pb-2 text-sm text-slate-300">
            <label className="flex items-center gap-2">
              From
              <input type="date" value={from} max={to || undefined} onChange={(e) => set('from', e.target.value)} className="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1" />
            </label>
            <label className="flex items-center gap-2">
              to
              <input type="date" value={to} min={from || undefined} onChange={(e) => set('to', e.target.value)} className="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1" />
            </label>
          </div>
        )}
        {smart ? (
          <div className="flex items-center gap-1 border-t border-slate-800 px-3 py-1.5">
            <FolderSearch className="h-4 w-4 shrink-0 text-sky-400" />
            <span className="min-w-0 flex-1 truncate text-sm font-medium">{smart.name}</span>
            {changed && (
              <Button
                variant="ghost"
                className="min-h-8 py-1"
                onClick={async () => {
                  await sharingApi.updateSavedSearch(smart.id, { params: current }).catch((e) => toast(errorText(e), 'error'))
                  qc.invalidateQueries({ queryKey: ['saved-searches'] })
                  toast('Saved the new filters')
                }}
              >
                Save changes
              </Button>
            )}
            <IconButton
              label="Rename saved search"
              className="h-8 w-8"
              onClick={async () => {
                const name = await dialogs.prompt({ title: 'Rename saved search', label: 'Name', value: smart.name, confirm: 'Rename' })
                if (!name) return
                await sharingApi.updateSavedSearch(smart.id, { name }).catch((e) => toast(errorText(e), 'error'))
                qc.invalidateQueries({ queryKey: ['saved-searches'] })
              }}
            >
              <Pencil className="h-4 w-4" />
            </IconButton>
            <IconButton
              label="Delete saved search"
              className="h-8 w-8"
              onClick={async () => {
                const ok = await dialogs.confirm({ title: `Delete “${smart.name}”?`, message: 'Only the saved search goes; no files are touched.', confirm: 'Delete', danger: true })
                if (!ok) return
                await sharingApi.deleteSavedSearch(smart.id).catch((e) => toast(errorText(e), 'error'))
                qc.invalidateQueries({ queryKey: ['saved-searches'] })
                setMany({ saved: '' })
              }}
            >
              <Trash2 className="h-4 w-4 text-red-400" />
            </IconButton>
          </div>
        ) : null}
      </header>

      {!active && inContent && (
        <div className="mx-auto max-w-lg p-6 text-center text-sm text-slate-400">
          <p>Search the text inside {content ? content.files.toLocaleString() : ''} text files, PDFs and Office documents.</p>
          {content && content.pending > 0 && (
            <p className="mt-1">
              Still reading {content.pending.toLocaleString()} of them; results grow as that finishes.
            </p>
          )}
          <p className="mt-1">Only the first 256 KB of text of each file is searched. Scanned PDFs without a text layer can’t be searched.</p>
        </div>
      )}
      {!active && !inContent && (
        <div className="mx-auto max-w-lg p-6 text-center text-sm text-slate-400">
          <p>
            Search names and folders across {indexed.toLocaleString()} indexed files{scanning.length > 0 && ' (indexing in progress…)'}.
          </p>
          <p className="mt-1">Every word must match the start of a word: “holi 2023” finds “Holidays 2023”.</p>
          <div className="mt-5 flex flex-wrap justify-center gap-2">
            <Button onClick={() => setParams({ sort: '-mtime' })}>Recent files</Button>
            <Button onClick={() => setParams({ sort: '-size', min: '104857600' })}>Largest files</Button>
            <Button onClick={() => setParams({ kind: 'video', sort: '-size' })}>Videos</Button>
            <Button onClick={() => setParams({ kind: 'image', sort: '-mtime' })}>Latest photos</Button>
            <Button onClick={() => setParams({ kind: 'image', year: String(thisYear) })}>Photos from {thisYear}</Button>
            <Button onClick={() => setParams({ kind: 'pdf', min: '10485760' })}>PDFs over 10 MB</Button>
          </div>
          <p className="mt-4">
            Type <span className="font-mono text-slate-300">tag:holidays</span> to find what you tagged, or <span className="font-mono whitespace-nowrap text-slate-300">tag:"summer trip"</span> for a tag with spaces. Save a search to keep it in the sidebar as a smart folder.
          </p>
        </div>
      )}

      {active && results.isLoading && <Spinner className="m-8" />}
      {results.isError && <p className="p-6 text-red-400">{errorText(results.error)}</p>}
      {active && first && (
        <p className="px-4 pt-3 pb-1 text-xs text-slate-500">
          {first.total === 0 ? 'No results' : `${first.more ? 'More than ' : ''}${first.total.toLocaleString()} result${first.total === 1 ? '' : 's'}`} · {first.tookMs} ms
          {scanning.length > 0 && ` · still indexing ${scanning.map((s) => s.disk).join(', ')}`}
        </p>
      )}
      <ul className={cx(results.isPlaceholderData && 'opacity-60')}>
        {hits.map((h) => (
          <li key={h.disk + '/' + h.path}>
            <button onClick={() => open(h)} className="flex w-full items-center gap-3 border-b border-slate-900 px-3 py-2 text-left hover:bg-slate-900">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center">
                <Thumb disk={h.disk} path={h.path} name={h.name} isDir={h.isDir} className="h-10 w-10 rounded object-cover" />
              </div>
              <div className="min-w-0 flex-1">
                <p className="flex min-w-0 items-center text-sm">
                  <span className="max-w-full shrink-0 truncate">{inContent ? h.name : <Highlight text={h.name} query={q} />}</span>
                  <TagChips tags={h.tags} label={h.label} className="ml-1.5 overflow-hidden" narrow />
                </p>
                <p className="truncate text-xs text-slate-500">
                  {h.disk}/{h.parent} · {formatShortDate(h.mtime)}
                  {!h.isDir && ` · ${formatBytes(h.size)}`}
                </p>
                {h.snippet && (
                  <p className="mt-0.5 line-clamp-2 text-xs text-slate-300">
                    <Snippet text={h.snippet} />
                  </p>
                )}
              </div>
            </button>
          </li>
        ))}
      </ul>
      {results.hasNextPage && (
        <div className="flex justify-center p-4">
          <Button busy={results.isFetchingNextPage} onClick={() => results.fetchNextPage()}>
            Show more
          </Button>
        </div>
      )}
    </div>
  )
}

function Select({ label, value, onChange, options }: { label: string; value: string; onChange: (v: string) => void; options: [string, string][] }) {
  return (
    <label className={cx('relative flex shrink-0 items-center rounded-full border text-sm', value ? 'border-sky-500 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-300')}>
      <span className="sr-only">{label}</span>
      <select value={value} onChange={(e) => onChange(e.target.value)} className="appearance-none bg-transparent py-1.5 pr-8 pl-3 outline-none">
        {options.map(([v, l]) => (
          <option key={v} value={v} className="bg-slate-900">
            {l}
          </option>
        ))}
      </select>
      <ChevronDown className="pointer-events-none absolute right-2 h-4 w-4" />
    </label>
  )
}

// Bolds the parts of a name that start with one of the searched words.
function Highlight({ text, query }: { text: string; query: string }) {
  const words = query
    .toLowerCase()
    .split(/[\s_.\-]+/)
    .filter(Boolean)
  if (!words.length) return <>{text}</>
  const norm = (s: string) => s.normalize('NFD').replace(/\p{Diacritic}/gu, '').toLowerCase()
  const n = norm(text)
  const marks = new Array(text.length).fill(false)
  for (const w of words) {
    const nw = norm(w)
    let i = n.indexOf(nw)
    while (i >= 0) {
      const atWordStart = i === 0 || !/[\p{L}\p{N}]/u.test(n[i - 1])
      if (atWordStart) for (let k = i; k < i + nw.length && k < marks.length; k++) marks[k] = true
      i = n.indexOf(nw, i + 1)
    }
  }
  const parts: { s: string; m: boolean }[] = []
  for (let i = 0; i < text.length; i++) {
    const last = parts[parts.length - 1]
    if (last && last.m === marks[i]) last.s += text[i]
    else parts.push({ s: text[i], m: marks[i] })
  }
  return (
    <>
      {parts.map((p, i) =>
        p.m ? (
          <mark key={i} className="rounded-sm bg-sky-900/70 text-sky-100">
            {p.s}
          </mark>
        ) : (
          <span key={i}>{p.s}</span>
        ),
      )}
    </>
  )
}

// Content matches come marked with \x01 … \x02 by the server.
function Snippet({ text }: { text: string }) {
  return (
    <>
      {text.split('\x01').map((part, i) => {
        if (i === 0) return <span key={i}>{part}</span>
        const [m, rest] = part.split('\x02')
        return (
          <span key={i}>
            <mark className="rounded-sm bg-sky-900/70 text-sky-100">{m}</mark>
            {rest}
          </span>
        )
      })}
    </>
  )
}

// A name for a search being saved, from its filters: "Photos from 2025", "PDFs over 10 MB".
function suggestName(p: Record<string, string>): string {
  const kinds: Record<string, string> = { folder: 'Folders', image: 'Photos', video: 'Videos', audio: 'Audio', pdf: 'PDFs', text: 'Text files', document: 'Documents', archive: 'Archives' }
  const parts = [p.q ? `“${p.q}”` : '', p.kind ? kinds[p.kind] ?? p.kind : !p.q ? 'Files' : '']
  if (p.tag) parts.push(`tagged ${p.tag}`)
  if (p.label) parts.push(`in ${p.label}`)
  if (p.min) parts.push(`over ${formatBytes(Number(p.min))}`)
  if (p.max) parts.push(`under ${formatBytes(Number(p.max))}`)
  if (p.year) parts.push(`from ${p.year}`)
  if (p.days) parts.push(`from the last ${p.days === '1' ? 'day' : `${p.days} days`}`)
  if (p.from || p.to) parts.push([p.from && `from ${p.from}`, p.to && `to ${p.to}`].filter(Boolean).join(' '))
  if (p.disk) parts.push(`on ${p.disk}`)
  return parts.filter(Boolean).join(' ').slice(0, 80)
}
