import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, FolderPlus, Pencil, Search, Settings2, TabletSmartphone, Trash2, User as Person, Users, X } from 'lucide-react'
import { api, type User } from '../../api'
import FolderPicker from '../../components/FolderPicker'
import PageHeader from '../../components/PageHeader'
import { Button, IconButton, Input, LoadError, Modal, Spinner, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { fold } from '../../lib/fold'
import { booksApi, ranges, type Counted } from './api'
import BookDialog from './BookDialog'
import { Cover } from './Cover'
import { Stars } from './Stars'
import ReadersDialog from './ReadersDialog'
import Details from './Details'
import Doubles from './Doubles'
import Tidy from './Tidy'
import YearPage from './Year'

const PAGE = 60
const VIEWS = [
  ['', 'Books'],
  ['authors', 'Authors'],
  ['series', 'Series'],
  ['shelves', 'Shelves'],
  ['year', 'My reading'],
] as const
const FORMATS = [
  ['', 'All formats'],
  ['epub,azw3,mobi', 'E-books'],
  ['m4b,mp3', 'Audiobooks'],
  ['cbz,cbr', 'Comics'],
  ['pdf', 'PDFs'],
] as const
const SORTS = [
  ['title', 'Title'],
  ['author', 'Author'],
  ['added', 'Newest here'],
  ['year', 'Year'],
  ['stars', 'My stars'],
] as const
const STATES = [
  ['', 'Read or not'],
  ['want', 'To read'],
  ['reading', 'Reading'],
  ['read', 'Read'],
  ['unread', 'Not read'],
] as const

const selectCls = 'h-11 rounded-lg border border-slate-700 bg-slate-950 px-2 text-sm text-slate-100'

// On a phone the bar of views is wider than the screen: the chosen one is
// scrolled into it, without moving the page.
const inSight = (el: HTMLElement | null) => {
  const bar = el?.parentElement
  if (!el || !bar) return
  const a = el.getBoundingClientRect()
  const b = bar.getBoundingClientRect()
  if (a.right > b.right) bar.scrollLeft += a.right - b.right + 4
  else if (a.left < b.left) bar.scrollLeft -= b.left - a.left + 4
}

export default function Books({ user }: { user: User }) {
  const [params, setParams] = useSearchParams()
  const p = (k: string) => params.get(k) ?? ''
  const [setup, setSetup] = useState(false)
  const [readers, setReaders] = useState(false)
  const qc = useQueryClient()
  const view = p('view')
  // Within one author, series or shelf: its name shows above the books.
  const inside = (['author', 'series', 'shelf'] as const).find((k) => params.has(k))

  const status = useQuery({ queryKey: ['books', 'status'], queryFn: booksApi.status, refetchInterval: (q) => (q.state.data?.reading ? 1500 : 60_000) })
  const reading = status.data?.reading ?? false
  const done = status.data?.done ?? 0
  // Books show up while the library is being read, and once it is done.
  const batch = Math.floor(done / 50)
  useEffect(() => {
    if (status.data) qc.invalidateQueries({ queryKey: ['books'], predicate: (q) => q.queryKey[1] !== 'status' })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reading, batch])

  // From the address as it is now: a delayed keystroke mustn't undo a filter.
  const set = (kv: Record<string, string>, opts?: { push?: boolean }) => {
    const next = new URLSearchParams(window.location.search)
    for (const [k, v] of Object.entries(kv)) v ? next.set(k, v) : next.delete(k)
    setParams(next, { replace: !opts?.push })
  }

  return (
    <div>
      <PageHeader title="Books">
        <Button onClick={() => setReaders(true)}>
          <TabletSmartphone className="h-4 w-4" /> E-readers
        </Button>
        {user.role === 'admin' && (
          <IconButton label="Library folders" onClick={() => setSetup(true)}>
            <Settings2 className="h-5 w-5" />
          </IconButton>
        )}
      </PageHeader>
      <div className="p-4">
        <div className="mb-4 flex flex-wrap items-center gap-2">
          <nav aria-label="Library" className="flex max-w-full overflow-x-auto rounded-lg border border-slate-700 p-0.5 text-sm">
            {[...VIEWS, ...(user.role === 'admin' && status.data?.setUp ? [['tidy', 'Put in order'] as const, ['duplicates', 'Duplicates'] as const, ['details', 'Details'] as const] : [])].map(([v, label]) => {
              const on = !inside && view === v
              return (
                <button
                  key={v}
                  aria-current={on ? 'page' : undefined}
                  ref={on ? inSight : undefined}
                  onClick={() => setParams(v ? { view: v } : {})}
                  className={cx('min-h-10 shrink-0 rounded-md px-3', on ? 'bg-slate-700 text-slate-50' : 'text-slate-300 hover:text-slate-50')}
                >
                  {label}
                  {v === 'tidy' && !!status.data?.arrived && (
                    <span className="ml-2 rounded-full bg-sky-600 px-1.5 text-xs text-white" title="New books to put in the library">
                      {status.data.arrived}
                    </span>
                  )}
                </button>
              )
            })}
          </nav>
          {reading && (
            <span role="status" className="flex items-center gap-2 text-sm text-slate-400">
              <Spinner className="h-4 w-4" />
              {status.data!.todo > 0 ? `Reading books, ${done} of ${status.data!.todo}` : 'Looking for books'}
            </span>
          )}
        </div>
        {status.isError && !status.data ? (
          <LoadError query={status} />
        ) : status.data && !status.data.setUp && !reading ? (
          <div className="mx-auto max-w-md py-16 text-center">
            <p className="mb-2 font-medium">No library yet</p>
            {user.role === 'admin' ? (
              <>
                <p className="mb-4 text-sm text-slate-400">Choose the folders with your books. E-books (EPUB, AZW3, MOBI, PDF), comics (CBZ, CBR) and audiobooks (M4B, folders of MP3s) in them show here; the files stay where they are.</p>
                <Button variant="primary" onClick={() => setSetup(true)}>
                  Choose folders
                </Button>
              </>
            ) : (
              <p className="text-sm text-slate-400">An admin still has to choose the folders with the books.</p>
            )}
          </div>
        ) : view === 'authors' && !inside ? (
          <NameList kind="authors" onOpen={(a) => setParams({ author: String(a.id), name: a.name })} />
        ) : view === 'series' && !inside ? (
          <NameList kind="series" onOpen={(s: { name: string }) => setParams({ series: s.name })} />
        ) : view === 'shelves' && !inside ? (
          <Shelves onOpen={(s) => setParams({ shelf: String(s.id), name: s.name })} />
        ) : view === 'year' && !inside ? (
          <YearPage year={Number(p('year')) || undefined} onYear={(y) => set({ year: String(y) })} onBook={(id) => set({ book: String(id) }, { push: true })} />
        ) : view === 'details' && !inside && user.role === 'admin' ? (
          <Details reading={reading} mode={p('do')} onMode={(m) => set({ do: m })} onBook={(id) => set({ book: String(id) }, { push: true })} />
        ) : view === 'duplicates' && !inside && user.role === 'admin' ? (
          <Doubles reading={reading} onBook={(id) => set({ book: String(id) }, { push: true })} />
        ) : view === 'tidy' && !inside && user.role === 'admin' ? (
          <Tidy reading={reading} incoming={p('from') !== 'library'} onIncoming={(on) => set({ from: on ? '' : 'library' })} onBook={(id) => set({ book: String(id) }, { push: true })} />
        ) : (
          <Grid
            key={inside ? inside + p(inside) : ''}
            params={params}
            set={set}
            heading={inside === 'series' ? p('series') : inside ? p('name') : ''}
            onLeave={() => setParams({ view: inside === 'author' ? 'authors' : inside === 'shelf' ? 'shelves' : 'series' })}
          />
        )}
      </div>
      {Number(p('book')) > 0 && (
        <BookDialog
          id={Number(p('book'))}
          go={p('go') === '1'}
          onClose={() => set({ book: '', go: '' })}
          onAuthor={(a) => setParams({ author: String(a.id), name: a.name })}
          onSeries={(s) => setParams({ series: s })}
        />
      )}
      {readers && <ReadersDialog onClose={() => setReaders(false)} />}
      {setup && <FoldersDialog onClose={() => setSetup(false)} />}
    </div>
  )
}

function Grid({ params, set, heading, onLeave }: { params: URLSearchParams; set: (kv: Record<string, string>, opts?: { push?: boolean }) => void; heading: string; onLeave: () => void }) {
  const q = params.get('q') ?? ''
  const format = params.get('format') ?? ''
  const state = params.get('state') ?? ''
  const series = params.get('series') ?? undefined
  const all = useQuery({ queryKey: ['books', 'series'], queryFn: booksApi.series, enabled: !!series })
  const about = series ? all.data?.find((s) => fold(s.name) === fold(series)) : undefined
  const sort = series ? 'series' : (params.get('sort') ?? 'title')
  const [text, setText] = useState(q)
  useEffect(() => setText(q), [q])
  useEffect(() => {
    if (text === q) return
    const t = setTimeout(() => set({ q: text.trim() ? text : '' }), 250)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text])

  const query = { q: q || undefined, format: format || undefined, state: state || undefined, author: params.get('author') ?? undefined, series, shelf: params.get('shelf') ?? undefined, sort, limit: String(PAGE) }
  const list = useInfiniteQuery({
    queryKey: ['books', 'list', query],
    queryFn: ({ pageParam }) => booksApi.list({ ...query, offset: String(pageParam) }),
    initialPageParam: 0,
    getNextPageParam: (last, all) => {
      const n = all.reduce((s, x) => s + x.books.length, 0)
      return last.books.length && n < last.total ? n : undefined
    },
    placeholderData: keepPreviousData,
  })
  // The next page loads as its end comes near.
  const end = useRef<HTMLDivElement>(null)
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = list
  useEffect(() => {
    if (!end.current || !hasNextPage || isFetchingNextPage) return
    const io = new IntersectionObserver((es) => es[0].isIntersecting && fetchNextPage(), { rootMargin: '600px' })
    io.observe(end.current)
    return () => io.disconnect()
  }, [hasNextPage, isFetchingNextPage, fetchNextPage])

  const books = list.data?.pages.flatMap((x) => x.books) ?? []
  const total = list.data?.pages[0]?.total ?? 0
  return (
    <>
      {heading && (
        <div className="mb-3 flex items-center gap-1">
          <h2 className="min-w-0 truncate text-lg font-semibold">{heading}</h2>
          <IconButton label="Show all" onClick={onLeave}>
            <X className="h-4 w-4" />
          </IconButton>
        </div>
      )}
      {about && (
        <div className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-slate-400">
          {!!about.next && <Button onClick={() => set({ book: String(about.next) }, { push: true })}>{about.read ? 'Next to read' : 'Start with the first'}</Button>}
          <span>
            {about.read} of {about.books} read
          </span>
          {!!about.missing?.length && <span>Not here: {ranges(about.missing)}</span>}
        </div>
      )}
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <div className="relative w-full sm:w-auto sm:max-w-sm sm:min-w-52 sm:flex-1">
          <Search className="pointer-events-none absolute top-3.5 left-3 h-4 w-4 text-slate-500" />
          <Input type="search" aria-label="Search books" placeholder="Title, author, series or ISBN" value={text} onChange={(e) => setText(e.target.value)} className="pl-9" />
        </div>
        <select aria-label="Format" className={selectCls} value={format} onChange={(e) => set({ format: e.target.value })}>
          {FORMATS.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        <select aria-label="Read or not" className={selectCls} value={state} onChange={(e) => set({ state: e.target.value })}>
          {STATES.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        {!series && (
          <select aria-label="Sort by" className={selectCls} value={sort} onChange={(e) => set({ sort: e.target.value })}>
            {SORTS.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        )}
        {list.data && (
          <span className="text-sm text-slate-400">
            {total} {total === 1 ? 'book' : 'books'}
          </span>
        )}
      </div>
      {list.isLoading && <Waiting className="py-12" label="Loading books…" />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !books.length && <p className="py-12 text-center text-sm text-slate-400">{q || format || state ? 'No books match.' : 'No books here.'}</p>}
      <ul className={cx('grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-x-4 gap-y-5', list.isPlaceholderData && 'opacity-60')}>
        {books.map((b) => (
          <li key={b.id}>
            <button onClick={() => set({ book: String(b.id) }, { push: true })} className="group block w-full rounded-lg text-left outline-offset-4">
              <Cover book={b} />
              <span className="mt-2 line-clamp-2 text-sm font-medium group-hover:text-sky-300">{b.title}</span>
              <span className="line-clamp-1 text-xs text-slate-400">{b.authors.map((a) => a.name).join(', ')}</span>
              {b.series && (
                <span className="line-clamp-1 text-xs text-slate-500">
                  {b.series}
                  {b.seriesIndex ? ` ${b.seriesIndex}` : ''}
                </span>
              )}
              <Stars value={b.stars} />
            </button>
          </li>
        ))}
      </ul>
      <div ref={end} className="flex h-16 items-center justify-center">
        {isFetchingNextPage && <Spinner />}
      </div>
    </>
  )
}

type Name = { id?: number; name: string; books: number; read?: number; missing?: number[] }

function NameList({ kind, onOpen }: { kind: 'authors' | 'series'; onOpen: (c: Name) => void }) {
  const list = useQuery<Name[]>({ queryKey: ['books', kind], queryFn: kind === 'authors' ? booksApi.authors : booksApi.series })
  const [filter, setFilter] = useState('')
  const f = fold(filter.trim())
  const shown = (list.data ?? []).filter((c) => fold(c.name).includes(f))
  if (list.isLoading) return <Waiting className="py-12" label="Loading…" />
  if (list.isError) return <LoadError query={list} />
  return (
    <>
      <Input type="search" aria-label={`Find ${kind}`} placeholder={kind === 'authors' ? 'Find an author' : 'Find a series'} value={filter} onChange={(e) => setFilter(e.target.value)} className="mb-4 sm:max-w-sm" />
      {!shown.length && <p className="py-12 text-center text-sm text-slate-400">{f ? 'Nothing matches.' : kind === 'authors' ? 'No authors yet.' : 'None of the books says it is part of a series.'}</p>}
      <ul className="grid gap-x-6 sm:grid-cols-2 lg:grid-cols-3">
        {shown.map((c) => (
          <li key={c.id || c.name} className="border-b border-slate-800">
            <button onClick={() => onOpen(c)} className="flex min-h-11 w-full items-center gap-3 px-1 py-2 text-left text-sm hover:text-sky-300">
              <span className="min-w-0 flex-1">
                <span className="block truncate">{c.name}</span>
                {!!c.missing?.length && <span className="block truncate text-xs text-slate-500">Not here: {ranges(c.missing)}</span>}
              </span>
              <span className="text-xs text-slate-500">{c.read ? `${c.read} of ${c.books} read` : c.books}</span>
            </button>
          </li>
        ))}
      </ul>
    </>
  )
}

function Shelves({ onOpen }: { onOpen: (c: Counted) => void }) {
  const list = useQuery({ queryKey: ['books', 'shelves'], queryFn: booksApi.shelves })
  const admin = useQuery<User>({ queryKey: ['me'], queryFn: api.me }).data?.role === 'admin'
  const dialogs = useDialogs()
  const toast = useToast()
  const qc = useQueryClient()
  const run = async (fn: () => Promise<unknown>) => {
    try {
      await fn()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['books'] })
  }
  if (list.isLoading) return <Waiting className="py-12" label="Loading…" />
  if (list.isError) return <LoadError query={list} />
  const add = async (shared: boolean) => {
    const name = await dialogs.prompt({ title: shared ? 'New shelf for everyone' : 'New shelf', label: 'Name', confirm: 'Create' })
    if (name) run(() => booksApi.addShelf(name, shared || undefined))
  }
  const part = (shared: boolean) => {
    const own = list.data!.filter((s) => !!s.shared === shared)
    const change = !shared || admin
    if (shared && !own.length && !admin) return null
    return (
      <section aria-label={shared ? 'For everyone' : 'My shelves'}>
        <h2 className="mb-1 font-medium">{shared ? 'For everyone' : 'My shelves'}</h2>
        <p className="mb-3 text-sm text-slate-400">{!shared ? 'Nobody else sees these.' : admin ? 'Admins choose what is on them. Each person sees only the books they can open.' : 'Chosen by your admins.'}</p>
        <ul className="mb-4">
          {own.map((s) => (
            <li key={s.id} className="flex items-center border-b border-slate-800">
              <button onClick={() => onOpen(s)} className="flex min-h-11 min-w-0 flex-1 items-center gap-3 px-1 py-2 text-left text-sm hover:text-sky-300">
                <span className="min-w-0 flex-1 truncate">{s.name}</span>
                <span className="text-xs text-slate-500">{s.books}</span>
              </button>
              {admin && (
                <IconButton
                  label={shared ? `Make ${s.name} only mine` : `Show ${s.name} to everyone`}
                  onClick={async () => {
                    if (await dialogs.confirm(shared ? { title: `Make “${s.name}” only yours?`, message: 'Others stop seeing it.', confirm: 'Only mine' } : { title: `Show “${s.name}” to everyone?`, message: 'Everyone sees its name and the books on it that they can open.', confirm: 'Show to everyone' })) run(() => booksApi.changeShelf(s.id, { shared: !shared }))
                  }}
                >
                  {shared ? <Person className="h-4 w-4" /> : <Users className="h-4 w-4" />}
                </IconButton>
              )}
              {change && (
                <>
                  <IconButton
                    label={`Rename ${s.name}`}
                    onClick={async () => {
                      const name = await dialogs.prompt({ title: 'Rename shelf', label: 'Name', value: s.name, confirm: 'Rename' })
                      if (name && name !== s.name) run(() => booksApi.changeShelf(s.id, { name }))
                    }}
                  >
                    <Pencil className="h-4 w-4" />
                  </IconButton>
                  <IconButton
                    label={`Delete ${s.name}`}
                    onClick={async () => {
                      if (await dialogs.confirm({ title: `Delete the shelf “${s.name}”?`, message: `${shared ? 'It goes for everyone. ' : ''}The books on it stay in the library.`, confirm: 'Delete', danger: true })) run(() => booksApi.deleteShelf(s.id))
                    }}
                  >
                    <Trash2 className="h-4 w-4" />
                  </IconButton>
                </>
              )}
            </li>
          ))}
        </ul>
        {change && <Button onClick={() => add(shared)}>{shared ? 'New shelf for everyone' : 'New shelf'}</Button>}
      </section>
    )
  }
  return (
    <div className="grid max-w-xl gap-8 lg:max-w-5xl lg:grid-cols-2">
      {part(false)}
      {part(true)}
    </div>
  )
}

// Which folders are the library (admins).
function FoldersDialog({ onClose }: { onClose: () => void }) {
  const list = useQuery({ queryKey: ['books', 'folders'], queryFn: booksApi.folders })
  const [picking, setPicking] = useState(false)
  const toast = useToast()
  const qc = useQueryClient()
  const run = async (fn: () => Promise<unknown>) => {
    try {
      await fn()
      qc.invalidateQueries({ queryKey: ['books'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  if (picking)
    return (
      <FolderPicker
        op="choose"
        title="Choose a folder with books"
        count={1}
        initialDisk=""
        initialPath=""
        onClose={() => setPicking(false)}
        onPick={(disk, dir) => {
          setPicking(false)
          run(() => booksApi.addFolder(disk, dir))
        }}
      />
    )
  return (
    <Modal title="Library folders" onClose={onClose}>
      <div className="two">
        <div>
          <p className="mb-3 text-sm text-slate-400">E-books (EPUB, AZW3, MOBI, PDF), comics (CBZ, CBR) and audiobooks (M4B, folders of MP3s) in these folders, and the folders inside them, are the library. Don’t choose a folder with music: each of its albums would be a book. People see the books they can already open in Files.</p>
          {list.isLoading && <Spinner className="m-3" />}
          {list.isError && <LoadError query={list} />}
          <ul className="mb-4">
            {list.data?.map((f) => (
              <li key={f.id} className="flex items-center gap-3 border-b border-slate-800 py-1 text-sm">
                <Folder className="h-5 w-5 shrink-0 text-sky-400" />
                <span className="min-w-0 flex-1 break-words">
                  {[f.disk, f.path].filter(Boolean).join('/')}
                  {f.incoming && <span className="block text-xs text-slate-400">For new books, until you put them in the library</span>}
                </span>
                <IconButton label={`Take ${f.path || f.disk} out of the library`} title="Take out of the library; its files are not touched" onClick={() => run(() => booksApi.removeFolder(f.id))}>
                  <X className="h-4 w-4" />
                </IconButton>
              </li>
            ))}
          </ul>
          <Button className="mb-4" onClick={() => setPicking(true)}>
            <FolderPlus className="h-4 w-4" /> Add folder
          </Button>
        </div>
        <Sources />
      </div>
      <div className="flex justify-end gap-2">
        <Button variant="primary" onClick={onClose}>
          Done
        </Button>
      </div>
    </Modal>
  )
}

const SOURCE_NOTES: Record<string, React.ReactNode> = {
  openlibrary: 'Free and open. Needs nothing.',
  google: 'Often refuses without a key. Make a free one in the Google Cloud console: turn on the Books API, then create an API key.',
  apple: 'E-books and audiobooks in Apple’s shop. Has no publisher or language.',
  audible: 'For audiobooks: narrators, series and covers. Reads the service its own apps use, which isn’t promised to others.',
  wiktionary: 'Not for details: what a word means, for anyone who asks while reading. Only that word is sent.',
  goodreads: 'Has no access for programs, so Browsy reads its web pages, one to three for each book you look up. Its terms don’t allow robots: turning it on is your choice. It may stop working or refuse you at any time.',
}

// Where Find online looks.
function Sources() {
  const [wide] = useState(() => window.matchMedia('(min-width: 64rem)').matches) // there is room beside the folders
  const list = useQuery({ queryKey: ['books', 'settings'], queryFn: booksApi.settings })
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const qc = useQueryClient()
  const set = async (id: string, v: Parameters<typeof booksApi.setSource>[1]) => {
    setBusy(true)
    try {
      qc.setQueryData(['books', 'settings'], await booksApi.setSource(id, v))
      qc.invalidateQueries({ queryKey: ['books', 'lookup-sources'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
  }
  if (!list.data) return null
  return (
    <details open={wide} className="mb-4 text-sm text-slate-400">
      <summary className="cursor-pointer py-2 text-slate-300">What Browsy asks online ({list.data.filter((s) => s.on).length} on)</summary>
      <ul className="divide-y divide-slate-800">
        {list.data.map((s) => (
          <li key={s.id} className="space-y-2 py-3">
            <label className="flex min-h-9 items-center gap-3 font-medium text-slate-200">
              <input type="checkbox" className="h-4 w-4 accent-sky-500" checked={s.on} disabled={busy} onChange={(e) => set(s.id, { on: e.target.checked })} />
              {s.name}
            </label>
            <p className="text-xs">{SOURCE_NOTES[s.id]}</p>
            {s.on && s.region && (
              <label className="flex items-center gap-2">
                Shop
                {s.regions ? (
                  <select className="min-h-9 rounded-lg border border-slate-700 bg-slate-950 px-2" value={s.region} disabled={busy} onChange={(e) => set(s.id, { region: e.target.value })}>
                    {s.regions.map((r) => (
                      <option key={r} value={r}>
                        {s.name.toLowerCase()}.{r}
                      </option>
                    ))}
                  </select>
                ) : (
                  <OneField key={s.region} label={`${s.name} country, two letters`} start={s.region} busy={busy} onSave={(region) => set(s.id, { region })} />
                )}
              </label>
            )}
            {s.on && s.takesKey && (
              <div className="flex gap-2">
                <OneField key={String(s.hasKey)} label={`${s.name} key`} secret placeholder={s.hasKey ? 'Set. Type a new one to replace it' : 'Key'} busy={busy} onSave={(key) => set(s.id, { key })} />
                {s.hasKey && (
                  <Button type="button" disabled={busy} onClick={() => set(s.id, { key: '' })}>
                    Remove
                  </Button>
                )}
              </div>
            )}
            {s.on && s.takesContact && (
              <div className="space-y-1">
                <p className="text-xs">Contact, optional: a web or e-mail address. {s.name} may refuse less often a program that gives one. It is sent with every word, so {s.name} can tell which words come from here. Empty, Browsy only gives its own name.</p>
                <div className="flex gap-2">
                  <OneField key={s.contact ?? ''} label={`Contact for ${s.name}`} start={s.contact} placeholder="https://… or name@…" busy={busy} onSave={(contact) => set(s.id, { contact })} />
                  {s.contact && (
                    <Button type="button" disabled={busy} onClick={() => set(s.id, { contact: '' })}>
                      Remove
                    </Button>
                  )}
                </div>
              </div>
            )}
          </li>
        ))}
      </ul>
    </details>
  )
}

function OneField({ label, start = '', secret, placeholder, busy, onSave }: { label: string; start?: string; secret?: boolean; placeholder?: string; busy: boolean; onSave: (v: string) => void }) {
  const [v, setV] = useState(start)
  return (
    <form
      className="flex flex-1 gap-2"
      onSubmit={(e) => {
        e.preventDefault()
        onSave(v)
      }}
    >
      <Input aria-label={label} type={secret ? 'password' : 'text'} autoComplete="off" placeholder={placeholder} value={v} onChange={(e) => setV(e.target.value)} required />
      <Button type="submit" disabled={busy || v === start}>
        Save
      </Button>
    </form>
  )
}
