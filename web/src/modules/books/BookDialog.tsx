import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Bookmark, BookOpen, Check, Download, Globe, Headphones, Pencil, Plus, Send, Undo2 } from 'lucide-react'
import { api, diskSource, type User } from '../../api'
import Preview from '../../components/Preview'
import { Button, Field, IconButton, Input, LoadError, Modal, Spinner, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { formatBytes, hours, parentOf } from '../../lib/format'
import { dropPlace } from '../../lib/place'
import { filesUrl } from '../../pages/Browser'
import { authorLink, booksApi, coverOnline, currentFile, downloadUrl, isAudio, leftOf, openUrl, seriesLink, started, type BookDetail, type BookFile, type Counted, type Found } from './api'
import { Cover } from './Cover'
import FindOnline from './FindOnline'
import { StarPicker } from './Stars'
import Listen from './Listen'
import { KindleHelp } from './ReadersDialog'
import { usePlace } from './usePlace'
import { Chip, chip } from '../../components/Choice'
import { count } from '../../lib/counts'
import { locale, tr } from '../../lib/i18n'

const nameOf = (path: string) => path.slice(path.lastIndexOf('/') + 1)
const FORMAT_LABEL = { epub: tr('E-book (EPUB)'), azw3: tr('E-book (AZW3)'), mobi: tr('E-book (MOBI)'), cbz: tr('Comic (CBZ)'), cbr: tr('Comic (CBR)'), pdf: 'PDF', m4b: tr('Audiobook'), mp3: tr('Audiobook (MP3)') }

function languageName(code: string) {
  try {
    return new Intl.DisplayNames([locale], { type: 'language' }).of(code) ?? code
  } catch {
    return code
  }
}

// go: straight on from where the person was.
export default function BookDialog({ id, go, onClose }: { id: number; go?: boolean; onClose: () => void }) {
  const book = useQuery({ queryKey: ['books', 'book', id], queryFn: () => booksApi.book(id) })
  const [open, setOpen] = useState<BookFile | null>(null)
  const [editing, setEditing] = useState(false)
  const b = book.data
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const place = usePlace(open)
  // With the place as it is now: another device may have gone on since.
  const read = async (f: BookFile) => {
    const now = await qc.fetchQuery({ queryKey: ['books', 'book', id], queryFn: () => booksApi.book(id) }).catch(() => null)
    setOpen(now?.files.find((x) => x.disk === f.disk && x.path === f.path) ?? f)
  }
  const gone = useRef(false)
  useEffect(() => {
    if (!go || gone.current || !b) return
    gone.current = true
    const f = currentFile(b)
    if (f) read(f)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [go, b])
  const mark = async (fn: () => Promise<BookDetail>) => {
    try {
      await fn()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    qc.invalidateQueries({ queryKey: ['books'] })
  }

  const close = () => {
    setOpen(null)
    // Once the last place has been sent.
    setTimeout(() => qc.invalidateQueries({ queryKey: ['books'] }), 300)
  }

  if (open?.tracks?.length) return <Listen file={open} title={b?.title ?? nameOf(open.path)} by={b?.authors.map((a) => a.name).join(', ') ?? ''} place={place} page={`/books?book=${id}&go=1`} onClose={close} />
  if (open)
    return (
      <Preview
        source={{ ...diskSource(open.disk), ...(open.convert && { raw: () => openUrl(open) }) }}
        location={`${open.disk}/${open.path}`}
        page={() => `/books?book=${id}&go=1`}
        folder={(p) => filesUrl(open.disk, p)}
        dir={parentOf(open.path)}
        files={[{ name: nameOf(open.path), isDir: false, size: open.size, mtime: new Date(open.mtime * 1000).toISOString() }]}
        name={nameOf(open.path)}
        onNavigate={() => {}}
        place={place}
        onClose={close}
        onDownload={() => window.location.assign(downloadUrl(open))}
      />
    )
  if (b && editing) return <EditDialog book={b} onClose={() => setEditing(false)} />
  return (
    <Modal title={b?.title ?? tr('Book')} onClose={onClose} wide="full">
      {book.isLoading && <Spinner className="m-6" />}
      {book.isError && !b && <LoadError query={book} />}
      {b && (
        <div className="flex flex-col gap-5 sm:flex-row lg:gap-8">
          <div className="w-32 shrink-0 self-start sm:w-44 lg:w-72">
            <Cover book={b} large />
          </div>
          <div className="min-w-0 flex-1 space-y-4 text-read">
            <div className="space-y-1">
              {b.authors.length > 0 && (
                <p className="flex flex-wrap gap-x-3 text-base">
                  {b.authors.map((a) => (
                    <Link key={a.id} to={authorLink(a.id, a.name)} className="text-accent hover:underline">
                      {a.name}
                    </Link>
                  ))}
                </p>
              )}
              {b.series && (
                <p>
                  <Link to={seriesLink(b.series)} className="text-accent hover:underline">
                    {b.series}
                  </Link>
                  {b.seriesIndex ? <span className="text-faint">{tr(', book {seriesIndex}', { seriesIndex: b.seriesIndex })}</span> : null}
                </p>
              )}
              <p className="text-faint">{[b.year, b.publisher, b.language && languageName(b.language), b.isbn && `ISBN ${b.isbn}`].filter(Boolean).join(' · ')}</p>
            </div>
            <ul className="space-y-2">
              {b.files.map((f) => (
                <li key={f.disk + '/' + f.path} className="flex items-center gap-2 rounded-control bg-lift/50 py-1.5 pr-1.5 pl-3">
                  <div className="min-w-0 flex-1">
                    <p>
                      {FORMAT_LABEL[f.format]} <span className="text-faint">{[formatBytes(f.size), f.tracks && count(f.tracks.length, 'file'), f.duration && hours(f.duration)].filter(Boolean).join(' · ')}</span>
                    </p>
                    {started(f) && <p className="text-side text-accent">{leftOf(f)}</p>}
                    {f.protected && <p className="text-side text-warn">{tr('Copy-protected: it opens only in the Kindle it was bought for')}</p>}
                    {f.place?.finished && <p className="text-side text-faint">{tr('Finished')}</p>}
                    {f.narrator && <p className="truncate text-side text-faint">{tr('Read by {narrator}', { narrator: f.narrator })}</p>}
                    <Link to={filesUrl(f.disk, f.folder ? f.path : parentOf(f.path))} className="block truncate text-side text-faint hover:text-accent" title={tr('Show in Files: {disk}/{path}', { disk: f.disk, path: f.path })}>
                      {f.disk}/{f.path}
                    </Link>
                  </div>
                  <SendButton file={f} />
                  <a href={downloadUrl(f)} aria-label={tr('Download {FORMAT_LABEL}', { FORMAT_LABEL: FORMAT_LABEL[f.format] })} title={f.folder ? tr('Download as a zip') : tr('Download')} className="inline-flex h-10 w-10 shrink-0 items-center justify-center rounded-control text-soft hover:bg-lift">
                    <Download className="h-4 w-4" />
                  </a>
                  {!f.protected && (
                    <Button variant="primary" onClick={() => read(f)}>
                      {isAudio(f) ? <Headphones className="h-4 w-4" /> : <BookOpen className="h-4 w-4" />}
                      {started(f) ? tr('Continue') : isAudio(f) ? tr('Listen') : tr('Read')}
                    </Button>
                  )}
                </li>
              ))}
            </ul>
            <div className="flex flex-wrap items-center gap-2">
              <StarPicker value={b.stars ?? 0} onChange={(stars) => mark(() => booksApi.setMine(b.id, { stars }))} />
              {!b.files.some((f) => started(f) || f.place?.finished) && (
                <Chip on={!!b.want} onClick={() => mark(() => booksApi.setMine(b.id, { want: !b.want }))}>
                  <Bookmark className={cx('h-4 w-4', b.want && 'fill-current')} /> {tr('To read')}
                </Chip>
              )}
              {!b.files.every((f) => f.place?.finished) && <Button onClick={() => mark(() => booksApi.finish(b.id))}>{tr('Mark as finished')}</Button>}
              {b.files.some((f) => f.place && (f.place.finished || f.place.progress > 0)) && (
                <Button
                  variant="ghost"
                  onClick={async () => {
                    const read = b.files.some((f) => f.place?.finished)
                    if (!(await dialogs.confirm({ title: tr('Forget your place in this book?'), message: read ? tr('It is no longer marked as finished, and the last time you finished it goes from My reading.') : tr('You start again from the first page.'), confirm: tr('Forget it'), danger: true }))) return
                    mark(() => {
                      b.files.forEach((f) => dropPlace(openUrl(f)))
                      return booksApi.forget(b.id)
                    })
                  }}
                >
                  {tr('Forget my place')}
                </Button>
              )}
            </div>
            <OnShelves book={b} />
            {b.description && <p className="max-w-prose leading-relaxed whitespace-pre-line text-soft">{b.description}</p>}
            {b.canEdit && (
              <Button onClick={() => setEditing(true)}>
                <Pencil className="h-4 w-4" /> {tr('Edit details')}
              </Button>
            )}
          </div>
        </div>
      )}
    </Modal>
  )
}

function OnShelves({ book }: { book: BookDetail }) {
  const shelves = useQuery({ queryKey: ['books', 'shelves'], queryFn: booksApi.shelves })
  const dialogs = useDialogs()
  const toast = useToast()
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  const run = async (fn: () => Promise<unknown>) => {
    setBusy(true)
    try {
      await fn()
      await qc.invalidateQueries({ queryKey: ['books'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
  }
  const admin = useQuery<User>({ queryKey: ['me'], queryFn: api.me }).data?.role === 'admin'
  // Others see where it is; only admins put it there.
  const shared = shelves.data?.filter((s) => s.shared && (admin || book.shelves.includes(s.id))) ?? []
  const shelf = (s: Counted) => {
    const on = book.shelves.includes(s.id)
    return s.shared && !admin ? (
      <span key={s.id} className={chip(on)}>
        {s.name}
      </span>
    ) : (
      <Chip key={s.id} on={on} disabled={busy} onClick={() => run(() => booksApi.shelve(s.id, book.id, !on))}>
        {s.name}
      </Chip>
    )
  }
  return (
    <div className="space-y-2">
      <div role="group" aria-label={tr('My shelves')} className="flex flex-wrap items-center gap-2">
        <span className="text-faint">{tr('My shelves')}</span>
        {shelves.data?.filter((s) => !s.shared).map(shelf)}
        <IconButton
          label={tr('New shelf with this book')}
          disabled={busy}
          onClick={async () => {
            const name = await dialogs.prompt({ title: tr('New shelf with this book'), label: tr('Name'), confirm: tr('Create') })
            if (name) run(async () => booksApi.shelve((await booksApi.addShelf(name)).id, book.id, true))
          }}
        >
          <Plus className="h-4 w-4" />
        </IconButton>
      </div>
      {shared.length > 0 && (
        <div role="group" aria-label={tr('Shelves for everyone')} className="flex flex-wrap items-center gap-2">
          <span className="text-faint">{tr('For everyone')}</span>
          {shared.map(shelf)}
        </div>
      )}
    </div>
  )
}

// Sends an e-book or PDF to the person's Kindle, asking for its address the
// first time.
function SendButton({ file }: { file: BookFile }) {
  const mail = useQuery({ queryKey: ['books', 'mail'], queryFn: booksApi.mail })
  const dialogs = useDialogs()
  const toast = useToast()
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  if (!mail.data?.from || !['epub', 'pdf', 'azw3', 'mobi'].includes(file.format) || file.protected) return null
  const { address, from } = mail.data
  return (
    <IconButton
      label={tr('Send {FORMAT_LABEL} to my Kindle', { FORMAT_LABEL: FORMAT_LABEL[file.format] })}
      disabled={busy}
      onClick={async () => {
        let to = address
        if (!to) {
          const typed = await dialogs.prompt({ title: tr('Send to my Kindle'), label: tr('Your Kindle’s e-mail address'), confirm: tr('Save and send'), message: <KindleHelp from={from} /> })
          if (!typed) return
          to = typed
        }
        setBusy(true)
        try {
          if (to !== address) qc.setQueryData(['books', 'mail'], await booksApi.setMail(to))
          toast(tr('Sending to {to}…', { to }))
          await booksApi.sendMail(file)
          toast(tr('Sent to {to}. It may take a few minutes to show there.', { to }))
        } catch (e) {
          toast(errorText(e), 'error')
        }
        setBusy(false)
      }}
    >
      {busy ? <Spinner className="h-4 w-4" /> : <Send className="h-4 w-4" />}
    </IconButton>
  )
}

// The fields a result can fill in. A series brings its number.
const OFFERED = ['cover', 'title', 'authors', 'series', 'publisher', 'isbn', 'year', 'language', 'description'] as const
type Offered = (typeof OFFERED)[number]

// A result as the form holds it.
const offered = (f: Found) => ({
  cover: f.cover ?? '',
  title: f.title,
  authors: f.authors.join('\n'),
  series: f.series ?? '',
  seriesIndex: f.seriesIndex ? String(f.seriesIndex) : '',
  publisher: f.publisher ?? '',
  isbn: f.isbn ?? '',
  year: f.year ? String(f.year) : '',
  language: f.language ?? '',
  description: (f.description ?? '').trim(),
})

function EditDialog({ book, onClose }: { book: BookDetail; onClose: () => void }) {
  const first = {
    title: book.title,
    authors: book.authors.map((a) => a.name).join('\n'),
    series: book.series ?? '',
    seriesIndex: book.seriesIndex ? String(book.seriesIndex) : '',
    year: book.year ? String(book.year) : '',
    language: book.language ?? '',
    publisher: book.publisher ?? '',
    isbn: book.isbn ?? '',
    description: book.description ?? '',
    cover: '', // as it is
  }
  const [v, setV] = useState(first)
  const [finding, setFinding] = useState(false)
  // A result set beside the form, and the form as it was then.
  const [offer, setOffer] = useState<{ found: Found; before: typeof first } | null>(null)
  const bar = useRef<HTMLDivElement>(null)
  useEffect(() => {
    bar.current?.scrollIntoView({ block: 'center' })
  }, [offer?.before])
  const got = offer && offered(offer.found)
  // What taking a field would change, or null when the result hasn't got it.
  const patch = (k: Offered): Partial<typeof first> | null => {
    if (!got?.[k]) return null
    if (k !== 'series') return { [k]: got[k] }
    // A series and its number go together.
    return { series: got.series, seriesIndex: got.seriesIndex || (got.series === v.series ? v.seriesIndex : '') }
  }
  const take = (ks: readonly Offered[]) => setV(Object.assign({ ...v }, ...ks.map(patch)))
  const beside = (k: Offered, label: string, now: React.ReactNode) => {
    if (!offer || !got) return now
    const p = patch(k)
    const keys = Object.keys(p ?? {}) as (keyof typeof first)[]
    const same = keys.every((x) => v[x].trim() === p![x])
    const taken = same && keys.some((x) => offer.before[x].trim() !== p![x])
    const text = k === 'series' ? [got.series, got.seriesIndex].filter(Boolean).join(', ') : got[k]
    return (
      <div key={k} role="group" aria-label={label} className="grid grid-cols-[2.5rem_1fr] gap-x-2 gap-y-1 lg:grid-cols-[minmax(0,1fr)_2.5rem_minmax(0,1fr)]">
        <div className="col-span-2 min-w-0 lg:col-span-1">{now}</div>
        <div className="lg:pt-6">
          {!p ? null : !same ? (
            <IconButton type="button" label={tr('Use this {label}', { label })} onClick={() => take([k])} className="text-accent!">
              <ArrowLeft className="h-5 w-5 max-lg:rotate-90" />
            </IconButton>
          ) : taken ? (
            <IconButton type="button" label={tr('Put back the {label}', { label })} onClick={() => setV(Object.assign({ ...v }, ...keys.map((x) => ({ [x]: offer.before[x] }))))}>
              <Undo2 className="h-5 w-5" />
            </IconButton>
          ) : (
            <Check aria-label={tr('The same')} className="m-2.5 h-5 w-5 text-faint" />
          )}
        </div>
        <div className="min-w-0 lg:pt-6">
          {k === 'cover' && p ? (
            <img
              src={coverOnline(got.cover)}
              alt={tr('Cover from {source}', { source: offer.found.source })}
              className="w-28 rounded-mark lg:w-40"
              // One that can't be had isn't on offer.
              onError={() => {
                setOffer({ ...offer, found: { ...offer.found, cover: undefined } })
                setV((x) => (x.cover === got.cover ? { ...x, cover: offer.before.cover } : x))
              }}
            />
          ) : (
            <p className={cx('max-h-60 min-h-11 overflow-y-auto rounded-control bg-lift/50 px-3 py-2.5 text-read break-words whitespace-pre-line', p && !same ? 'text-ink' : 'text-faint')}>{text || tr('Not given')}</p>
          )}
        </div>
      </div>
    )
  }
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const qc = useQueryClient()
  const run = async (fn: () => Promise<BookDetail>) => {
    setBusy(true)
    try {
      await fn()
      await qc.invalidateQueries({ queryKey: ['books'] })
      onClose()
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  const input = (k: keyof typeof v, label: string, props: React.ComponentProps<'input'> = {}) => (
    <Field label={label}>
      <Input value={v[k]} onChange={(e) => setV({ ...v, [k]: e.target.value })} {...props} />
    </Field>
  )
  const area = 'field w-full'
  const cover = (
    <div className="flex items-end gap-3">
      <div className="w-28 shrink-0 lg:w-40">
        {v.cover && v.cover !== 'file' ? <img src={coverOnline(v.cover)} alt={tr('New cover')} className="w-full rounded-mark" /> : <Cover key={v.cover} book={v.cover === 'file' ? { ...book, cover: 0 } : book} />}
      </div>
      {v.cover ? (
        <Button type="button" onClick={() => setV({ ...v, cover: '' })}>
          {tr('Keep the old cover')}
        </Button>
      ) : (
        !!book.cover && (
          <Button type="button" onClick={() => setV({ ...v, cover: 'file' })}>
            {tr('Use the file’s cover')}
          </Button>
        )
      )}
    </div>
  )
  return (
    <Modal title={tr('Edit details')} onClose={onClose} wide="full" dirty={JSON.stringify(v) !== JSON.stringify(first)}>
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault()
          run(() =>
            booksApi.edit(book.id, {
              ...v,
              authors: v.authors.split('\n').filter((a) => a.trim()),
              seriesIndex: Number(v.seriesIndex.replace(',', '.')) || 0,
              year: Number(v.year) || 0,
            }),
          )
        }}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-read text-faint">{tr('Everyone sees these details. The files change only when an admin writes them there.')}</p>
          {!offer && (
            <Button type="button" aria-expanded={finding} onClick={() => setFinding(!finding)}>
              <Globe className="h-4 w-4" /> {tr('Find online')}
            </Button>
          )}
        </div>
        {offer && (
          <div ref={bar} className="flex flex-wrap items-center gap-2 rounded-control bg-lift/50 p-3">
            <p role="status" className="mr-auto text-read">
              {tr('Beside what {source} has. Take what you want, then save.', { source: offer.found.source })}
            </p>
            <Button type="button" onClick={() => take(OFFERED)}>
              {tr('Use all')}
            </Button>
            <Button type="button" onClick={() => take(OFFERED.filter((k) => k !== 'cover' && !v[k].trim()))}>
              {tr('Only what’s missing')}
            </Button>
            <Button type="button" variant="ghost" onClick={() => setV(offer.before)}>
              {tr('Put all back')}
            </Button>
            <Button type="button" variant="ghost" onClick={() => setOffer(null)}>
              {tr('Other results')}
            </Button>
          </div>
        )}
        <div className={cx('space-y-3', !offer && 'lg:grid lg:grid-cols-[22rem_1fr] lg:gap-8 lg:space-y-0')}>
          <div className={cx('space-y-3', offer && 'hidden')}>
            {finding && <FindOnline book={book} start={{ title: v.title, author: v.authors.split('\n')[0], isbn: v.isbn }} onChoose={(found) => setOffer({ found, before: v })} />}
            {!offer && cover}
          </div>
          <div className="space-y-3">
            {offer && beside('cover', 'cover', <div className="lg:pt-6">{cover}</div>)}
            {beside('title', 'title', input('title', tr('Title'), { required: true }))}
            {beside(
              'authors',
              'authors',
              <Field label={tr('Authors, one per line')}>
                <textarea rows={2} value={v.authors} onChange={(e) => setV({ ...v, authors: e.target.value })} className={area} />
              </Field>,
            )}
            {beside(
              'series',
              'series',
              <div className="grid gap-3 sm:grid-cols-[1fr_8rem]">
                {input('series', tr('Series'))}
                {input('seriesIndex', tr('Number in it'), { inputMode: 'decimal' })}
              </div>,
            )}
            <div className={cx('grid gap-3', !offer && 'sm:grid-cols-2')}>
              {beside('publisher', 'publisher', input('publisher', tr('Publisher')))}
              {beside('isbn', 'ISBN', input('isbn', 'ISBN'))}
              {beside('year', 'year', input('year', tr('Year'), { inputMode: 'numeric' }))}
              {beside('language', 'language', input('language', tr('Language code, such as pt or en')))}
            </div>
            {beside(
              'description',
              'description',
              <Field label={tr('Description')}>
                <textarea rows={6} value={v.description} onChange={(e) => setV({ ...v, description: e.target.value })} className={cx(area, 'lg:h-60')} />
              </Field>,
            )}
          </div>
        </div>
        {error && (
          <p role="alert" className="text-read text-bad">
            {error}
          </p>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          {book.edited && (
            <Button type="button" className="mr-auto" disabled={busy} onClick={() => run(() => booksApi.unedit(book.id))}>
              {tr('Use the files’ details')}
            </Button>
          )}
          <Button type="button" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            {tr('Save')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
