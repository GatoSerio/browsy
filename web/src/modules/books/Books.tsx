import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, FolderPlus, Pencil, Search, Settings2, TabletSmartphone, Trash2, User as Person, Users, X } from 'lucide-react'
import { api, type User } from '../../api'
import FolderPicker from '../../components/FolderPicker'
import PageHeader from '../../components/PageHeader'
import { useSlidingList } from '../../lib/slide'
import ViewBar from '../../components/ViewBar'
import { Empty, End, Heading } from '../../components/Listing'
import { Button, IconButton, Input, LoadError, Modal, Spinner, Waiting, cx, errorText, selectCls, useDialogs, useToast } from '../../components/ui'
import { fold } from '../../lib/fold'
import { authorLink, booksApi, ranges, seriesLink } from './api'
import BookDialog from './BookDialog'
import { Cover } from './Cover'
import { Stars } from './Stars'
import ReadersDialog from './ReadersDialog'
import Details from './Details'
import Doubles from './Doubles'
import Tidy from './Tidy'
import TidyUp from './TidyUp'
import YearPage from './Year'
import { tr, trc, trn } from '../../lib/i18n'

const PAGE = 60
const VIEWS = [
  ['', tr('Books')],
  ['authors', tr('Authors')],
  ['series', trc('books', 'Series')],
  ['shelves', tr('Shelves')],
  ['year', tr('My reading')],
] as const
const FORMATS = [
  ['', tr('All formats')],
  ['epub,azw3,mobi', tr('E-books')],
  ['m4b,mp3', tr('Audiobooks')],
  ['cbz,cbr', tr('Comics')],
  ['pdf', tr('PDFs')],
] as const
const SORTS = [
  ['title', tr('Title')],
  ['author', tr('Author')],
  ['added', tr('Newest here')],
  ['year', tr('Year')],
  ['stars', tr('My stars')],
] as const
const STATES = [
  ['', tr('Read or not')],
  ['want', tr('To read')],
  ['reading', trc('books', 'Reading')],
  ['read', trc('books', 'Read')],
  ['unread', tr('Not read')],
] as const

// What admins put right, behind "Tidy up".
const TIDY = [
  ['order', tr('Put in order')],
  ['duplicates', tr('Books you have twice')],
  ['details', trc('books', 'Details')],
] as const

export default function Books({ user }: { user: User }) {
  const [params, setParams] = useSearchParams()
  const p = (k: string) => params.get(k) ?? ''
  const [setup, setSetup] = useState(false)
  const [readers, setReaders] = useState(false)
  const qc = useQueryClient()
  const view = p('view')
  const tidying = TIDY.find(([v]) => v === view)?.[1]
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
      <PageHeader title={tr('Books')}>
        <Button onClick={() => setReaders(true)}>
          <TabletSmartphone className="h-4 w-4" /> <span className="max-sm:sr-only">{tr('E-readers')}</span>
        </Button>
        {user.role === 'admin' && (
          <IconButton label={tr('Library folders')} onClick={() => setSetup(true)}>
            <Settings2 className="h-5 w-5" />
          </IconButton>
        )}
      </PageHeader>
      <div className="p-4">
        <div className="mb-4 flex flex-wrap items-center gap-2">
          <ViewBar
            views={[...VIEWS, ...(user.role === 'admin' && status.data?.setUp ? [['tidy', tr('Tidy up')] as const] : [])].map(([v, label]) => ({
              to: v ? `/books?view=${v}` : '/books',
              on: !inside && (view === v || (v === 'tidy' && !!tidying)),
              label:
                v === 'tidy' && status.data?.arrived ? (
                  <>
                    {label}
                    <span className="ml-2 rounded-full bg-main px-1.5 text-side text-white" title={tr('New books to put in the library')}>
                      {status.data.arrived}
                    </span>
                  </>
                ) : (
                  label
                ),
            }))}
          />
          {reading && (
            <span role="status" className="flex items-center gap-2 text-read text-faint">
              <Spinner className="h-4 w-4" />
              {status.data!.todo > 0 ? tr('Reading books, {done} of {todo}', { done, todo: status.data!.todo }) : tr('Looking for books')}
            </span>
          )}
        </div>
        {tidying && !inside && user.role === 'admin' && (
          <div className="mb-4">
            <Heading back="/books?view=tidy">{tidying}</Heading>
          </div>
        )}
        {status.isError && !status.data ? (
          <LoadError query={status} />
        ) : status.data && !status.data.setUp && !reading ? (
          <div className="mx-auto max-w-md py-16 text-center">
            <p className="mb-2 font-medium">{tr('No library yet')}</p>
            {user.role === 'admin' ? (
              <>
                <p className="mb-4 text-read text-faint">{tr('Choose the folders with your books. E-books (EPUB, AZW3, MOBI, PDF), comics (CBZ, CBR) and audiobooks (M4B, folders of MP3s) in them show here; the files stay where they are.')}</p>
                <Button variant="primary" onClick={() => setSetup(true)}>
                  {tr('Choose folders')}
                </Button>
              </>
            ) : (
              <p className="text-read text-faint">{tr('An admin still has to choose the folders with the books.')}</p>
            )}
          </div>
        ) : view === 'authors' && !inside ? (
          <NameList kind="authors" to={(a) => authorLink(a.id!, a.name)} />
        ) : view === 'series' && !inside ? (
          <NameList kind="series" to={(s) => seriesLink(s.name)} />
        ) : view === 'shelves' && !inside ? (
          <Shelves />
        ) : view === 'year' && !inside ? (
          <YearPage year={Number(p('year')) || undefined} onYear={(y) => set({ year: String(y) })} onBook={(id) => set({ book: String(id) }, { push: true })} />
        ) : view === 'tidy' && !inside && user.role === 'admin' ? (
          <TidyUp arrived={status.data?.arrived ?? 0} />
        ) : view === 'details' && !inside && user.role === 'admin' ? (
          <Details reading={reading} mode={p('do')} onMode={(m) => set({ do: m })} onBook={(id) => set({ book: String(id) }, { push: true })} />
        ) : view === 'duplicates' && !inside && user.role === 'admin' ? (
          <Doubles reading={reading} onBook={(id) => set({ book: String(id) }, { push: true })} />
        ) : view === 'order' && !inside && user.role === 'admin' ? (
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
  const bookLink = (id: number) => {
    const to = new URLSearchParams(params)
    to.set('book', String(id))
    return `/books?${to}`
  }

  const books = list.data?.pages.flatMap((x) => x.books) ?? []
  const total = list.data?.pages[0]?.total ?? 0
  const shelf = useRef<HTMLUListElement>(null)
  useSlidingList(shelf, 'books', books.map((b) => String(b.id)))
  return (
    <>
      {heading && (
        <div className="mb-3 flex items-center gap-1">
          <h2 className="min-w-0 truncate text-lg font-semibold">{heading}</h2>
          <IconButton label={tr('Show all')} onClick={onLeave}>
            <X className="h-4 w-4" />
          </IconButton>
        </div>
      )}
      {about && (
        <div className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-2 text-read text-faint">
          {!!about.next && <Button onClick={() => set({ book: String(about.next) }, { push: true })}>{about.read ? tr('Next to read') : tr('Start with the first')}</Button>}
          <span>
            {tr('{read} of {books} read', { read: about.read, books: about.books })}
          </span>
          {!!about.missing?.length && <span>{tr('Not here: {missing}', { missing: ranges(about.missing) })}</span>}
        </div>
      )}
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <div className="relative w-full sm:w-auto sm:max-w-sm sm:min-w-52 sm:flex-1">
          <Search className="pointer-events-none absolute top-3.5 left-3 h-4 w-4 text-faint" />
          <Input type="search" aria-label={tr('Search books')} placeholder={tr('Title, author, series or ISBN')} value={text} onChange={(e) => setText(e.target.value)} className="pl-9" />
        </div>
        <select aria-label={tr('Format')} className={selectCls} value={format} onChange={(e) => set({ format: e.target.value })}>
          {FORMATS.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        <select aria-label={tr('Read or not')} className={selectCls} value={state} onChange={(e) => set({ state: e.target.value })}>
          {STATES.map(([v, l]) => (
            <option key={v} value={v}>
              {l}
            </option>
          ))}
        </select>
        {!series && (
          <select aria-label={tr('Sort by')} className={selectCls} value={sort} onChange={(e) => set({ sort: e.target.value })}>
            {SORTS.map(([v, l]) => (
              <option key={v} value={v}>
                {l}
              </option>
            ))}
          </select>
        )}
        {list.data && (
          <span className="text-read text-faint">
            {total} {trn(total, 'book', 'books')}
          </span>
        )}
      </div>
      {list.isLoading && <Waiting className="py-12" label={tr('Loading books…')} />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !books.length && <Empty>{q || format || state ? tr('No books match.') : tr('No books here.')}</Empty>}
      <ul ref={shelf} className={cx('grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-x-4 gap-y-5', list.isPlaceholderData && 'opacity-60')}>
        {books.map((b) => (
          <li key={b.id}>
            <Link to={bookLink(b.id)} className="group block w-full rounded-control text-left outline-offset-4">
              <Cover book={b} />
              <span className="mt-2 line-clamp-2 text-read font-medium group-hover:text-accent">{b.title}</span>
              <span className="line-clamp-1 text-side text-faint">{b.authors.map((a) => a.name).join(', ')}</span>
              {b.series && (
                <span className="line-clamp-1 text-side text-faint">
                  {b.series}
                  {b.seriesIndex ? ` ${b.seriesIndex}` : ''}
                </span>
              )}
              <Stars value={b.stars} />
            </Link>
          </li>
        ))}
      </ul>
      <End list={list} />
    </>
  )
}

type Name = { id?: number; name: string; books: number; read?: number; missing?: number[] }

function NameList({ kind, to }: { kind: 'authors' | 'series'; to: (c: Name) => string }) {
  const list = useQuery<Name[]>({ queryKey: ['books', kind], queryFn: kind === 'authors' ? booksApi.authors : booksApi.series })
  const [filter, setFilter] = useState('')
  const f = fold(filter.trim())
  const shown = (list.data ?? []).filter((c) => fold(c.name).includes(f))
  if (list.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (list.isError) return <LoadError query={list} />
  return (
    <>
      <Input type="search" aria-label={kind === 'authors' ? tr('Find an author') : tr('Find a series')} placeholder={kind === 'authors' ? tr('Find an author') : tr('Find a series')} value={filter} onChange={(e) => setFilter(e.target.value)} className="mb-4 sm:max-w-sm" />
      {!shown.length && <Empty>{f ? tr('Nothing matches.') : kind === 'authors' ? tr('No authors yet.') : tr('None of the books says it is part of a series.')}</Empty>}
      <ul className="grid gap-x-6 sm:grid-cols-2 lg:grid-cols-3">
        {shown.map((c) => (
          <li key={c.id || c.name} className="border-b border-lift">
            <Link to={to(c)} className="flex min-h-11 w-full items-center gap-3 px-1 py-2 text-left text-read hover:text-accent">
              <span className="min-w-0 flex-1">
                <span className="block truncate">{c.name}</span>
                {!!c.missing?.length && <span className="block truncate text-side text-faint">{tr('Not here: {missing}', { missing: ranges(c.missing) })}</span>}
              </span>
              <span className="text-side text-faint">{c.read ? tr('{read} of {books} read', { read: c.read, books: c.books }) : c.books}</span>
            </Link>
          </li>
        ))}
      </ul>
    </>
  )
}

function Shelves() {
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
  if (list.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (list.isError) return <LoadError query={list} />
  const add = async (shared: boolean) => {
    const name = await dialogs.prompt({ title: shared ? tr('New shelf for everyone') : tr('New shelf'), label: tr('Name'), confirm: tr('Create') })
    if (name) run(() => booksApi.addShelf(name, shared || undefined))
  }
  const part = (shared: boolean) => {
    const own = list.data!.filter((s) => !!s.shared === shared)
    const change = !shared || admin
    if (shared && !own.length && !admin) return null
    return (
      <section aria-label={shared ? tr('For everyone') : tr('My shelves')}>
        <h2 className="mb-1 font-medium">{shared ? tr('For everyone') : tr('My shelves')}</h2>
        <p className="mb-3 text-read text-faint">{!shared ? tr('Nobody else sees these.') : admin ? tr('Admins choose what is on them. Each person sees only the books they can open.') : tr('Chosen by your admins.')}</p>
        <ul className="mb-4">
          {own.map((s) => (
            <li key={s.id} className="flex items-center border-b border-lift">
              <Link to={`/books?shelf=${s.id}&name=${encodeURIComponent(s.name)}`} className="flex min-h-11 min-w-0 flex-1 items-center gap-3 px-1 py-2 text-left text-read hover:text-accent">
                <span className="min-w-0 flex-1 truncate">{s.name}</span>
                <span className="text-side text-faint">{s.books}</span>
              </Link>
              {admin && (
                <IconButton
                  label={shared ? tr('Make {name} only mine', { name: s.name }) : tr('Show {name} to everyone', { name: s.name })}
                  onClick={async () => {
                    if (await dialogs.confirm(shared ? { title: tr('Make “{name}” only yours?', { name: s.name }), message: tr('Others stop seeing it.'), confirm: tr('Only mine') } : { title: tr('Show “{name}” to everyone?', { name: s.name }), message: tr('Everyone sees its name and the books on it that they can open.'), confirm: tr('Show to everyone') })) run(() => booksApi.changeShelf(s.id, { shared: !shared }))
                  }}
                >
                  {shared ? <Person className="h-4 w-4" /> : <Users className="h-4 w-4" />}
                </IconButton>
              )}
              {change && (
                <>
                  <IconButton
                    label={tr('Rename {name}', { name: s.name })}
                    onClick={async () => {
                      const name = await dialogs.prompt({ title: tr('Rename shelf'), label: tr('Name'), value: s.name, confirm: tr('Rename') })
                      if (name && name !== s.name) run(() => booksApi.changeShelf(s.id, { name }))
                    }}
                  >
                    <Pencil className="h-4 w-4" />
                  </IconButton>
                  <IconButton
                    label={tr('Delete {name}', { name: s.name })}
                    onClick={async () => {
                      if (await dialogs.confirm({ title: tr('Delete the shelf “{name}”?', { name: s.name }), message: tr('{x}The books on it stay in the library.', { x: shared ? tr('It goes for everyone. ') : '' }), confirm: tr('Delete'), danger: true })) run(() => booksApi.deleteShelf(s.id))
                    }}
                  >
                    <Trash2 className="h-4 w-4" />
                  </IconButton>
                </>
              )}
            </li>
          ))}
        </ul>
        {change && <Button onClick={() => add(shared)}>{shared ? tr('New shelf for everyone') : tr('New shelf')}</Button>}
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
        title={tr('Choose a folder with books')}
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
    <Modal title={tr('Library folders')} onClose={onClose}>
      <div className="two">
        <div>
          <p className="mb-3 text-read text-faint">{tr('E-books (EPUB, AZW3, MOBI, PDF), comics (CBZ, CBR) and audiobooks (M4B, folders of MP3s) in these folders, and the folders inside them, are the library. Don’t choose a folder with music: each of its albums would be a book. People see the books they can already open in Files.')}</p>
          {list.isLoading && <Spinner className="m-3" />}
          {list.isError && <LoadError query={list} />}
          <ul className="mb-4">
            {list.data?.map((f) => (
              <li key={f.id} className="flex items-center gap-3 border-b border-lift py-1 text-read">
                <Folder className="h-5 w-5 shrink-0 text-accent" />
                <span className="min-w-0 flex-1 break-words">
                  {[f.disk, f.path].filter(Boolean).join('/')}
                  {f.incoming && <span className="block text-side text-faint">{tr('For new books, until you put them in the library')}</span>}
                </span>
                <IconButton label={tr('Take {path} out of the library', { path: f.path || f.disk })} title={tr('Take out of the library; its files are not touched')} onClick={() => run(() => booksApi.removeFolder(f.id))}>
                  <X className="h-4 w-4" />
                </IconButton>
              </li>
            ))}
          </ul>
          <Button className="mb-4" onClick={() => setPicking(true)}>
            <FolderPlus className="h-4 w-4" /> {tr('Add folder')}
          </Button>
        </div>
        <Sources />
      </div>
      <div className="flex justify-end gap-2">
        <Button variant="primary" onClick={onClose}>
          {tr('Done')}
        </Button>
      </div>
    </Modal>
  )
}

const SOURCE_NOTES: Record<string, React.ReactNode> = {
  openlibrary: tr('Free and open. Needs nothing.'),
  google: tr('Often refuses without a key. Make a free one in the Google Cloud console: turn on the Books API, then create an API key.'),
  apple: tr('E-books and audiobooks in Apple’s shop. Has no publisher or language.'),
  audible: tr('For audiobooks: narrators, series and covers. Reads the service its own apps use, which isn’t promised to others.'),
  wiktionary: tr('Not for details: what a word means, for anyone who asks while reading. Only that word is sent.'),
  goodreads: tr('Has no access for programs, so Browsy reads its web pages, one to three for each book you look up. Its terms don’t allow robots: turning it on is your choice. It may stop working or refuse you at any time.'),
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
    <details open={wide} className="mb-4 text-read text-faint">
      <summary className="cursor-pointer py-2 text-soft">{tr('What Browsy asks online ({n} on)', { n: list.data.filter((s) => s.on).length })}</summary>
      <ul className="divide-y divide-lift">
        {list.data.map((s) => (
          <li key={s.id} className="space-y-2 py-3">
            <label className="flex min-h-9 items-center gap-3 font-medium text-soft">
              <input type="checkbox" checked={s.on} disabled={busy} onChange={(e) => set(s.id, { on: e.target.checked })} />
              {s.name}
            </label>
            <p className="text-side">{SOURCE_NOTES[s.id]}</p>
            {s.on && s.region && (
              <label className="flex items-center gap-2">
                {tr('Shop')}
                {s.regions ? (
                  <select className="field" value={s.region} disabled={busy} onChange={(e) => set(s.id, { region: e.target.value })}>
                    {s.regions.map((r) => (
                      <option key={r} value={r}>
                        {s.name.toLowerCase()}.{r}
                      </option>
                    ))}
                  </select>
                ) : (
                  <OneField key={s.region} label={tr('{name} country, two letters', { name: s.name })} start={s.region} busy={busy} onSave={(region) => set(s.id, { region })} />
                )}
              </label>
            )}
            {s.on && s.takesKey && (
              <div className="flex gap-2">
                <OneField key={String(s.hasKey)} label={tr('{name} key', { name: s.name })} secret placeholder={s.hasKey ? tr('Set. Type a new one to replace it') : tr('Key')} busy={busy} onSave={(key) => set(s.id, { key })} />
                {s.hasKey && (
                  <Button type="button" disabled={busy} onClick={() => set(s.id, { key: '' })}>
                    {tr('Remove')}
                  </Button>
                )}
              </div>
            )}
            {s.on && s.takesContact && (
              <div className="space-y-1">
                <p className="text-side">{tr('Contact, optional: a web or e-mail address. {name} may refuse less often a program that gives one. It is sent with every word, so {name} can tell which words come from here. Empty, Browsy only gives its own name.', { name: s.name })}</p>
                <div className="flex gap-2">
                  <OneField key={s.contact ?? ''} label={tr('Contact for {name}', { name: s.name })} start={s.contact} placeholder={tr('https://… or name@…')} busy={busy} onSave={(contact) => set(s.id, { contact })} />
                  {s.contact && (
                    <Button type="button" disabled={busy} onClick={() => set(s.id, { contact: '' })}>
                      {tr('Remove')}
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
        {tr('Save')}
      </Button>
    </form>
  )
}
