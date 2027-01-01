import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Cake, Camera, Download, Globe, ListChecks, Lock, Mail, MapPin, MessageSquare, Pencil, Phone, Plus, Search, Settings, Smartphone, StickyNote, Trash2, Upload, UserRoundSearch, Users, X } from 'lucide-react'
import { contactsApi, type AddressBook, type CardAddress, type CardValue, type ContactInfo, type ContactList, type SavedContact, type User } from '../api'
import PageHeader from '../components/PageHeader'
import { AvatarEditor, colorFor, initials } from '../components/Avatar'
import { AppLogin, CopyRow, SetShares } from '../components/CalendarSettings'
import { Chip } from '../components/Choice'
import { End } from '../components/Listing'
import { ActionBar, Button, Field, IconButton, Input, LoadError, Modal, Waiting, cx, errorText, useDialogs, useToast } from '../components/ui'
import { fold } from '../lib/fold'
import { KINDS, ageOn, birthdayText, kindText, roleOf } from '../lib/people'
import { locale, rich, tr, trn } from '../lib/i18n'

// People, from address books that sync with phones and apps (CardDAV).

const LAST = 'browsy.contacts.last' // the book of the last new contact
const SHOWN = 200 // rows at a time
const MOST = 500 // at once, as on the server

// Which are shown: all, a book's (b3) or a group's (gFamily).
type Which = string

const useContacts = () => useQuery({ queryKey: ['contacts'], queryFn: contactsApi.list })
function useAgain() {
  const qc = useQueryClient()
  return () => Promise.all([qc.invalidateQueries({ queryKey: ['contacts'] }), qc.invalidateQueries({ queryKey: ['calendar-parts'] })])
}

export function Face({ c, size = 36 }: { c: SavedContact; size?: number }) {
  const [broken, setBroken] = useState(false)
  const style = { width: size, height: size, fontSize: Math.max(10, Math.round(size * 0.4)) }
  if (c.info.photo && !broken) return <img src={contactsApi.photoUrl(c)} alt="" loading="lazy" style={style} className="shrink-0 rounded-full bg-lift object-cover" onError={() => setBroken(true)} />
  return (
    <span aria-hidden style={{ ...style, background: colorFor(c.info.name) }} className="inline-flex shrink-0 items-center justify-center rounded-full font-semibold text-white select-none">
      {initials(c.info.name) || '?'}
    </span>
  )
}

export default function Contacts({ user }: { user: User }) {
  const q = useContacts()
  return (
    <div>
      {q.data ? (
        <Page list={q.data} user={user} />
      ) : (
        <>
          <PageHeader title={tr('Contacts')} />
          {q.isError ? <LoadError query={q} /> : <Waiting label={tr('Loading your contacts…')} className="py-16" />}
        </>
      )}
    </div>
  )
}

// What of a contact is searched in, without accents and capitals.
const textOf = (c: SavedContact) => {
  const i = c.info
  return fold(
    [i.name, i.nick, i.org, i.dept, i.title, i.note, ...(c.groups ?? []), ...(i.emails ?? []).map((v) => v.value), ...(i.links ?? []).map((v) => v.value), ...(i.addresses ?? []).flatMap((a) => [a.street, a.city, a.region, a.code, a.country])].join(' '),
  )
}
const digitsOf = (s: string) => s.replace(/\D/g, '')

function Page({ list, user }: { list: ContactList; user: User }) {
  const [params, setParams] = useSearchParams()
  const [text, setText] = useState('')
  const [which, setWhich] = useState<Which>('')
  const [editing, setEditing] = useState<SavedContact | 'new' | null>(null)
  const [book, setBook] = useState<AddressBook | 'new' | null>(null)
  const [open, setOpen] = useState<'sides' | 'connect' | 'same' | null>(null)
  const [picked, setPicked] = useState<Set<number> | null>(null) // null: not choosing
  const [n, setN] = useState(SHOWN)
  useEffect(() => setN(SHOWN), [text, which])

  const { rows, groups } = useMemo(() => {
    const order = new Intl.Collator(locale, { sensitivity: 'base', numeric: true })
    const rows = list.contacts.map((c) => ({ c, text: textOf(c), phones: (c.info.phones ?? []).map((p) => digitsOf(p.value)) })).sort((a, b) => order.compare(a.c.info.name, b.c.info.name))
    const groups = new Map<string, number>(list.groups.map((g) => [g, 0]))
    for (const c of list.contacts) for (const g of c.groups ?? []) groups.set(g, (groups.get(g) ?? 0) + 1)
    return { rows, groups: [...groups].sort(([a], [b]) => order.compare(a, b)) }
  }, [list])

  const shown = useMemo(() => {
    const words = fold(text).split(/\s+/).filter(Boolean)
    const number = /^[\d\s+().-]{3,}$/.test(text.trim()) ? digitsOf(text) : ''
    return rows
      .filter(({ c }) => !which || (which[0] === 'b' ? c.book === Number(which.slice(1)) : c.groups?.includes(which.slice(1))))
      .filter((r) => (number && r.phones.some((p) => p.includes(number))) || words.every((w) => r.text.includes(w)))
      .map((r) => r.c)
  }, [rows, text, which])

  // ?c= is a contact, and ?card= one by its address (a suggestion's).
  const card = params.get('card')
  const one = list.contacts.find((c) => (card ? `${c.book}/${c.file}` === card : c.id === Number(params.get('c'))))
  const show = (c?: SavedContact) => setParams(c ? { c: String(c.id) } : {}, { replace: !!one && !!c })
  // Groups an iPhone keeps as contacts aren't counted.
  const books = useMemo(() => list.books.map((b) => ({ ...b, events: list.contacts.filter((c) => c.book === b.id).length })), [list])
  const writable = books.filter((b) => b.access !== 'read')
  const whichName = !which ? tr('All contacts') : which[0] === 'b' ? (books.find((b) => `b${b.id}` === which)?.name ?? '') : which.slice(1)

  const sides = (
    <Sides
      books={books}
      groups={groups}
      total={list.contacts.length}
      which={which}
      onWhich={(w) => {
        setWhich(w)
        setOpen(null)
        setPicked(null)
      }}
      onBook={(b) => {
        setOpen(null)
        setBook(b)
      }}
    />
  )
  return (
    <>
      <PageHeader title={tr('Contacts')}>
        <IconButton label={tr('Look for the same person twice')} onClick={() => setOpen('same')} className="max-sm:hidden">
          <UserRoundSearch className="h-5 w-5" />
        </IconButton>
        <IconButton label={tr('Connect your apps')} onClick={() => setOpen('connect')}>
          <Smartphone className="h-5 w-5" />
        </IconButton>
        <Button variant="primary" aria-label={tr('New contact')} disabled={!writable.length} onClick={() => setEditing('new')}>
          <Plus className="h-4 w-4" /> <span className="hidden sm:inline">{tr('Contact')}</span>
        </Button>
      </PageHeader>
      <div className="flex items-start gap-4 p-3 sm:p-4">
        <aside className="hidden w-56 shrink-0 xl:block">{sides}</aside>
        <div className={cx('min-w-0 flex-1 lg:max-w-md', one && 'max-lg:hidden')}>
          <div className="mb-2 flex gap-2">
            <label className="field flex min-w-0 flex-1 items-center gap-2">
              <Search className="h-4 w-4 shrink-0 text-faint" />
              <input type="search" value={text} onChange={(e) => setText(e.target.value)} placeholder={tr('Search contacts')} aria-label={tr('Search contacts')} className="min-w-0 flex-1 bg-transparent outline-none" />
            </label>
            <IconButton label={picked ? tr('Stop choosing') : tr('Choose several')} aria-pressed={!!picked} onClick={() => setPicked(picked ? null : new Set())} className={picked ? 'bg-wash text-accent' : ''}>
              <ListChecks className="h-5 w-5" />
            </IconButton>
          </div>
          <div className="mb-1 flex items-center gap-2 px-2 text-read">
            <button onClick={() => setOpen('sides')} className="min-w-0 truncate font-medium text-accent hover:underline xl:hidden">
              {whichName}
            </button>
            <span className="hidden min-w-0 truncate font-medium text-soft xl:inline">{whichName}</span>
            <span className="ml-auto shrink-0 text-side text-faint">{trn(shown.length, '{n} contact', '{n} contacts')}</span>
          </div>
          {picked && <Chosen picked={picked} setPicked={setPicked} shown={shown} list={list} groups={groups.map(([g]) => g)} group={which[0] === 'g' ? which.slice(1) : undefined} onMerged={(id) => setParams({ c: String(id) })} />}
          {!shown.length ? (
            list.contacts.length ? (
              <p className="py-10 text-center text-read text-faint">{tr('Nobody found.')}</p>
            ) : (
              <div className="space-y-3 py-10 text-center text-read text-faint">
                <p>{tr('No contacts yet. Connect your phone, or bring them from a file (.vcf) that your phone, Google or Outlook exports.')}</p>
                <div className="flex flex-wrap justify-center gap-2">
                  <Button onClick={() => setOpen('connect')}>
                    <Smartphone className="h-4 w-4" /> {tr('Connect your apps')}
                  </Button>
                  {writable[0] && <ImportButton book={writable[0]} />}
                </div>
              </div>
            )
          ) : (
            <ul>
              {shown.slice(0, n).map((c, i) => {
                const letter = initialOf(c)
                return (
                  <li key={c.id}>
                    {!text && (i === 0 || initialOf(shown[i - 1]) !== letter) && <h2 className="px-2 pt-3 pb-1 text-side font-semibold text-faint">{letter}</h2>}
                    <Row
                      c={c}
                      on={one?.id === c.id}
                      ticked={picked?.has(c.id)}
                      onClick={() => {
                        if (!picked) return show(c)
                        const s = new Set(picked)
                        if (!s.delete(c.id)) s.add(c.id)
                        setPicked(s)
                      }}
                    />
                  </li>
                )
              })}
            </ul>
          )}
          {n < shown.length && <End list={{ hasNextPage: true, isFetchingNextPage: false, fetchNextPage: () => setN((x) => x + SHOWN) }} />}
        </div>
        <div className={cx('min-w-0 flex-1 lg:sticky lg:top-[calc(4.5rem+env(safe-area-inset-top))]', !one && 'max-lg:hidden')}>
          {one ? <One key={one.id} c={one} book={books.find((b) => b.id === one.book)} many={books.length > 1} onBack={() => show()} onEdit={() => setEditing(one)} onGroup={(g) => (setWhich(`g${g}`), setText(''), show())} /> : <p className="py-24 text-center text-read text-faint">{tr('Choose a contact to see it here.')}</p>}
        </div>
      </div>
      {open === 'sides' && (
        <Modal title={tr('Show')} onClose={() => setOpen(null)}>
          {sides}
          <Button className="mt-3 w-full" onClick={() => setOpen('same')}>
            <UserRoundSearch className="h-4 w-4" /> {tr('Look for the same person twice')}
          </Button>
        </Modal>
      )}
      {open === 'connect' && <ConnectContacts list={list} onClose={() => setOpen(null)} />}
      {open === 'same' && <SamePeople list={list} onClose={() => setOpen(null)} />}
      {book && <BookSettings book={book === 'new' ? undefined : books.find((b) => b.id === book.id)} last={books.filter((b) => b.access === 'owner').length < 2} user={user} onClose={() => setBook(null)} />}
      {editing && (
        <ContactDialog
          c={editing === 'new' ? undefined : editing}
          books={writable}
          into={which[0] === 'b' ? Number(which.slice(1)) : undefined}
          groups={groups.map(([g]) => g)}
          inGroup={which[0] === 'g' ? which.slice(1) : undefined}
          onClose={() => setEditing(null)}
          onSaved={(id) => setParams({ c: String(id) }, { replace: true })}
        />
      )}
    </>
  )
}

function initialOf(c: SavedContact): string {
  const l = fold(c.info.name.trim())[0]?.toUpperCase() ?? ''
  return /\p{L}/u.test(l) ? l : '#'
}

function Row({ c, on, ticked, onClick }: { c: SavedContact; on: boolean; ticked?: boolean; onClick: () => void }) {
  const below = roleOf(c.info) || c.info.phones?.[0]?.value || c.info.emails?.[0]?.value
  return (
    <button onClick={onClick} aria-current={on || undefined} aria-pressed={ticked} className={cx('flex w-full items-center gap-3 rounded-control px-2 py-1.5 text-left hover:bg-lift/60', (on || ticked) && 'bg-lift')}>
      {ticked !== undefined && <input type="checkbox" tabIndex={-1} readOnly checked={ticked} className="pointer-events-none" aria-hidden />}
      <Face c={c} />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-read">{c.info.name}</span>
        {below && <span className="block truncate text-side text-faint">{below}</span>}
      </span>
    </button>
  )
}

function Sides({ books, groups, total, which, onWhich, onBook }: { books: AddressBook[]; groups: [string, number][]; total: number; which: Which; onWhich: (w: Which) => void; onBook: (b: AddressBook | 'new') => void }) {
  const row = (w: Which, name: string, n: number, more?: ReactNode) => (
    <li key={w} className="flex items-center">
      <button onClick={() => onWhich(w)} aria-current={w === which || undefined} className={cx('flex min-h-10 min-w-0 flex-1 items-center gap-2 rounded-control px-2 text-left text-read hover:bg-lift/60', w === which ? 'bg-lift text-ink' : 'text-soft')}>
        <span className="min-w-0 flex-1 truncate">{name}</span>
        <span className="text-side text-faint">{n.toLocaleString(locale)}</span>
      </button>
      {more}
    </li>
  )
  return (
    <div className="rounded-card bg-raised p-2">
      <ul>{row('', tr('All contacts'), total)}</ul>
      <div className="mt-2 flex items-center px-2">
        <h2 className="flex-1 text-read font-medium text-soft">{tr('Address books')}</h2>
        <IconButton label={tr('New address book')} onClick={() => onBook('new')}>
          <Plus className="h-4 w-4" />
        </IconButton>
      </div>
      <ul>
        {books.map((b) =>
          row(
            `b${b.id}`,
            b.access === 'owner' ? b.name : `${b.name} (${b.owner})`,
            b.events ?? 0,
            <>
              {b.access === 'read' ? <Lock className="ml-1 h-3.5 w-3.5 text-faint" aria-label={tr('Read only')} /> : b.shares?.length ? <Users className="ml-1 h-3.5 w-3.5 text-faint" aria-label={tr('Shared')} /> : null}
              <IconButton label={tr('Settings for {name}', { name: b.name })} onClick={() => onBook(b)}>
                <Settings className="h-4 w-4" />
              </IconButton>
            </>,
          ),
        )}
      </ul>
      {groups.length > 0 && (
        <>
          <h2 className="mt-2 mb-1 px-2 text-read font-medium text-soft">{tr('Groups')}</h2>
          <ul>{groups.map(([g, n]) => row(`g${g}`, g, n))}</ul>
        </>
      )}
    </div>
  )
}

// ---- one contact ----

const placeOf = (a: CardAddress) => [a.street, [a.code, a.city].filter(Boolean).join(' '), a.region, a.country].filter(Boolean).join('\n')
const webOf = (v: string) => (/^https?:\/\//i.test(v) ? v : /^[a-z][a-z0-9+.-]*:/i.test(v) ? '' : `https://${v}`)

function One({ c, book, many, onBack, onEdit, onGroup }: { c: SavedContact; book?: AddressBook; many: boolean; onBack: () => void; onEdit: () => void; onGroup: (g: string) => void }) {
  const toast = useToast()
  const { confirm } = useDialogs()
  const again = useAgain()
  const [photo, setPhoto] = useState(false)
  const [broken, setBroken] = useState(false)
  const i = c.info
  const mine = book?.access !== 'read'
  const remove = async () => {
    if (!(await confirm({ title: tr('Delete contact'), message: tr('Delete “{name}”? Apps that sync it lose it too.', { name: i.name }), confirm: tr('Delete'), danger: true }))) return
    try {
      await contactsApi.remove(c)
      onBack()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await again()
  }
  const line = (key: string, Icon: typeof Phone, body: ReactNode, kind?: string, more?: ReactNode) => (
    <li key={key} className="flex items-start gap-3 px-4 py-2.5">
      <Icon className="mt-0.5 h-4 w-4 shrink-0 text-faint" />
      <span className="min-w-0 flex-1 break-words whitespace-pre-line">{body}</span>
      {kind && <span className="shrink-0 text-side text-faint">{kindText(kind)}</span>}
      {more}
    </li>
  )
  const age = i.birthday ? ageOn(i.birthday) : undefined
  return (
    <article className="rounded-card bg-raised pb-2">
      <div className="flex items-center gap-1 p-2">
        <IconButton label={tr('Back to all')} onClick={onBack}>
          <ArrowLeft className="h-5 w-5 lg:hidden" />
          <X className="h-5 w-5 max-lg:hidden" />
        </IconButton>
        <span className="flex-1" />
        <a href={contactsApi.vcfUrl(c)} download aria-label={tr('Save as a file')} title={tr('Save as a file')} className="press inline-flex h-11 w-11 items-center justify-center rounded-control text-soft hover:bg-lift">
          <Download className="h-5 w-5" />
        </a>
        {mine && (
          <>
            <IconButton label={tr('Delete')} onClick={remove}>
              <Trash2 className="h-5 w-5" />
            </IconButton>
            <Button onClick={onEdit}>
              <Pencil className="h-4 w-4" /> {tr('Edit')}
            </Button>
          </>
        )}
      </div>
      <div className="flex flex-col items-center gap-1 px-4 pb-4 text-center">
        <button disabled={!mine} onClick={() => setPhoto(true)} aria-label={tr('Change the picture')} title={mine ? tr('Change the picture') : undefined} className="group relative rounded-full">
          <Face c={c} size={96} />
          {mine && (
            <span className="absolute right-0 bottom-0 flex h-8 w-8 items-center justify-center rounded-full bg-lift text-soft group-hover:text-ink">
              <Camera className="h-4 w-4" />
            </span>
          )}
        </button>
        <h2 className="mt-2 max-w-full text-lg font-semibold break-words">{i.name}</h2>
        {i.nick && <p className="text-read text-soft">“{i.nick}”</p>}
        {roleOf(i) && <p className="max-w-full text-read break-words text-soft">{[roleOf(i), i.dept].filter(Boolean).join(' · ')}</p>}
        {!!c.groups?.length && (
          <div className="mt-2 flex flex-wrap justify-center gap-1.5">
            {c.groups.map((g) => (
              <button key={g} onClick={() => onGroup(g)} className="rounded-full bg-wash px-3 py-1 text-side text-accent hover:underline">
                {g}
              </button>
            ))}
          </div>
        )}
      </div>
      <ul className="divide-y divide-lift border-y border-lift text-read">
        {i.phones?.map((p, k) =>
          line(
            `p${k}`,
            Phone,
            <a href={`tel:${p.value.replace(/[^\d+*#]/g, '')}`} className="text-accent hover:underline">
              {p.value}
            </a>,
            p.type,
            <a href={`sms:${p.value.replace(/[^\d+]/g, '')}`} aria-label={tr('Send a message to {x}', { x: p.value })} title={tr('Send a message')} className="-my-1 rounded-mark p-1.5 text-soft hover:bg-lift">
              <MessageSquare className="h-4 w-4" />
            </a>,
          ),
        )}
        {i.emails?.map((v, k) =>
          line(
            `e${k}`,
            Mail,
            <a href={`mailto:${encodeURIComponent(v.value).replace(/%40/g, '@')}`} className="text-accent hover:underline">
              {v.value}
            </a>,
            v.type,
          ),
        )}
        {i.addresses?.map((a, k) =>
          line(
            `a${k}`,
            MapPin,
            <a href={`https://www.openstreetmap.org/search?query=${encodeURIComponent(placeOf(a).replace(/\n/g, ', '))}`} target="_blank" rel="noreferrer" className="hover:text-accent hover:underline" title={tr('Look for it on OpenStreetMap')}>
              {placeOf(a)}
            </a>,
            a.type,
          ),
        )}
        {i.links?.map((v, k) =>
          line(
            `l${k}`,
            Globe,
            webOf(v.value) ? (
              <a href={webOf(v.value)} target="_blank" rel="noreferrer" className="text-accent hover:underline">
                {v.value}
              </a>
            ) : (
              v.value
            ),
            v.type,
          ),
        )}
        {i.birthday && line('b', Cake, `${birthdayText(i.birthday)}${age !== undefined ? ` (${trn(age, '{n} year old', '{n} years old')})` : ''}`)}
        {i.note && line('n', StickyNote, i.note)}
      </ul>
      {many && book && <p className="px-4 pt-3 text-side text-faint">{tr('In {name}', { name: book.access === 'owner' ? book.name : `${book.name} (${book.owner})` })}</p>}
      {photo && (
        <AvatarEditor
          title={tr('Picture of {name}', { name: i.name })}
          src={i.photo && !broken ? contactsApi.photoUrl(c) : undefined}
          onSave={async (img) => {
            setBroken(false)
            await contactsApi.setPhoto(c.id, img)
            await again()
          }}
          onRemove={async () => {
            await contactsApi.setPhoto(c.id)
            await again()
          }}
          onClose={() => setPhoto(false)}
        />
      )}
    </article>
  )
}

// ---- several at once ----

function Chosen({ picked, setPicked, shown, list, groups, group, onMerged }: { picked: Set<number>; setPicked: (s: Set<number> | null) => void; shown: SavedContact[]; list: ContactList; groups: string[]; group?: string; onMerged: (id: number) => void }) {
  const toast = useToast()
  const dialogs = useDialogs()
  const again = useAgain()
  const [busy, setBusy] = useState(false)
  const [naming, setNaming] = useState(false)
  const cards = list.contacts.filter((c) => picked.has(c.id))
  const ids = cards.map((c) => c.id)
  const all = shown.length > 0 && shown.every((c) => picked.has(c.id))
  const locked = new Set(list.books.filter((b) => b.access === 'read').map((b) => b.id))
  const no = !cards.length || cards.some((c) => locked.has(c.book)) || cards.length > MOST
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true)
    try {
      await f()
      setPicked(null)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
    await again()
  }
  const remove = async () => {
    if (!(await dialogs.confirm({ title: tr('Delete contacts'), message: trn(cards.length, 'Delete {n} contact? Apps that sync it lose it too.', 'Delete {n} contacts? Apps that sync them lose them too.'), confirm: tr('Delete'), danger: true }))) return
    await act(async () => {
      for (const c of cards) await contactsApi.remove(c)
    })
  }
  const merge = async () => {
    if (!(await dialogs.confirm({ title: tr('Merge contacts'), message: tr('{names} become one contact, with what all of them have.', { names: cards.map((c) => `“${c.info.name}”`).join(', ') }), confirm: tr('Merge') }))) return
    await act(async () => onMerged((await contactsApi.merge(ids)).id))
  }
  return (
    <ActionBar>
      <label className="flex min-h-10 items-center gap-2">
        <input type="checkbox" checked={all} onChange={() => setPicked(new Set(all ? [] : shown.map((c) => c.id)))} />
        {trn(cards.length, '{n} chosen', '{n} chosen')}
      </label>
      <span className="ml-auto flex flex-wrap gap-1">
        <Button small disabled={no || busy} onClick={() => setNaming(true)}>
          {tr('To a group')}
        </Button>
        {group && (
          <Button small disabled={no || busy} onClick={() => act(() => contactsApi.group(ids, group, false))}>
            {tr('Out of {group}', { group })}
          </Button>
        )}
        <Button small disabled={no || busy || cards.length < 2 || cards.length > 50} onClick={merge}>
          {tr('Merge')}
        </Button>
        <Button small variant="ghost" className="text-bad" disabled={no} busy={busy} onClick={remove}>
          {tr('Delete')}
        </Button>
      </span>
      {naming && (
        <Modal title={tr('Put in a group')} onClose={() => setNaming(false)}>
          <GroupPicker
            groups={groups}
            onPick={(g) => {
              setNaming(false)
              void act(() => contactsApi.group(ids, g, true))
            }}
          />
        </Modal>
      )}
    </ActionBar>
  )
}

function GroupPicker({ groups, onPick }: { groups: string[]; onPick: (g: string) => void }) {
  const [name, setName] = useState('')
  const use = () => name.trim() && (onPick(name.trim()), setName(''))
  return (
    <div>
      {groups.length > 0 && (
        <div className="mb-3 flex flex-wrap gap-2">
          {groups.map((g) => (
            <Chip key={g} on={false} onClick={() => onPick(g)}>
              {g}
            </Chip>
          ))}
        </div>
      )}
      <div className="flex gap-2">
        <Input
          value={name}
          maxLength={200}
          onChange={(e) => setName(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Enter') return
            e.preventDefault()
            use()
          }}
          placeholder={tr('New group')}
          aria-label={tr('New group')}
        />
        <Button type="button" disabled={!name.trim()} onClick={use}>
          {tr('Add')}
        </Button>
      </div>
    </div>
  )
}

// ---- making and changing one ----

const PHONE_KINDS = ['mobile', 'home', 'work', 'main', 'fax', 'pager', 'other']
const PLACE_KINDS = ['home', 'work', 'other']
type Keyed<T> = T & { key: number }
let keys = 0
const keyed = <T,>(l: T[] | undefined): Keyed<T>[] => (l ?? []).map((x) => ({ ...x, key: ++keys }))

function KindSelect({ value, kinds, onChange }: { value: string; kinds: string[]; onChange: (v: string) => void }) {
  const dialogs = useDialogs()
  return (
    <select
      value={value}
      aria-label={tr('Kind')}
      onChange={async (e) => {
        if (e.target.value !== '…') return onChange(e.target.value)
        const own = await dialogs.prompt({ title: tr('Your own words'), label: tr('What it is for'), value: value in KINDS ? '' : value })
        if (own?.trim()) onChange(own.trim())
      }}
      className="field w-32 shrink-0"
    >
      <option value="">{tr('No kind')}</option>
      {[...new Set([...kinds, ...(value ? [value] : [])])].map((k) => (
        <option key={k} value={k}>
          {kindText(k)}
        </option>
      ))}
      <option value="…">{tr('Your own…')}</option>
    </select>
  )
}

function Values({ title, add, type, kinds, first, value, onChange }: { title: string; add: string; type: 'tel' | 'email' | 'url'; kinds: string[]; first: string; value: Keyed<CardValue>[]; onChange: (v: Keyed<CardValue>[]) => void }) {
  return (
    <section>
      <h3 className="mb-1 text-read text-faint">{title}</h3>
      {value.map((v) => {
        const set = (p: Partial<CardValue>) => onChange(value.map((x) => (x === v ? { ...x, ...p } : x)))
        return (
          <div key={v.key} className="mb-1.5 flex items-center gap-1">
            <KindSelect value={v.type} kinds={kinds} onChange={(type) => set({ type })} />
            <Input type={type === 'url' ? 'text' : type} inputMode={type} value={v.value} maxLength={2000} aria-label={title} onChange={(e) => set({ value: e.target.value })} />
            <IconButton type="button" label={tr('Remove {x}', { x: v.value })} onClick={() => onChange(value.filter((x) => x !== v))}>
              <X className="h-4 w-4" />
            </IconButton>
          </div>
        )
      })}
      <button type="button" onClick={() => onChange([...value, { key: ++keys, type: value.length ? 'other' : first, value: '' }])} className="flex items-center gap-1.5 py-1 text-read text-accent hover:underline">
        <Plus className="h-4 w-4" /> {add}
      </button>
    </section>
  )
}

function ContactDialog({ c, books, into, groups, inGroup, onClose, onSaved }: { c?: SavedContact; books: AddressBook[]; into?: number; groups: string[]; inGroup?: string; onClose: () => void; onSaved: (id: number) => void }) {
  const toast = useToast()
  const again = useAgain()
  const [from] = useState(() => {
    const i = c?.info ?? { name: '' }
    const [, y = '', m = '', d = ''] = /^(\d{4}|-)-(\d\d)-(\d\d)$/.exec(i.birthday ?? '') ?? []
    // Some apps write only the whole name.
    const split = !i.first && !i.last && !i.middle && i.name && i.name !== i.org ? /^(.*?)(?:\s+(\S+))?$/.exec(i.name.trim()) : null
    const last = Number(localStorage.getItem(LAST))
    return {
      prefix: i.prefix ?? '',
      first: split?.[1] ?? i.first ?? '',
      middle: i.middle ?? '',
      last: split?.[2] ?? i.last ?? '',
      suffix: i.suffix ?? '',
      nick: i.nick ?? '',
      org: i.org ?? '',
      dept: i.dept ?? '',
      title: i.title ?? '',
      phones: c ? keyed(i.phones) : keyed([{ type: 'mobile', value: '' }]),
      emails: c ? keyed(i.emails) : keyed([{ type: 'home', value: '' }]),
      links: keyed(i.links),
      addresses: keyed(i.addresses),
      day: d && String(Number(d)),
      month: m && String(Number(m)),
      year: y === '-' ? '' : y,
      note: i.note ?? '',
      groups: c ? (c.groups ?? []) : inGroup ? [inGroup] : [],
      book: c?.book ?? books.find((b) => b.id === into)?.id ?? books.find((b) => b.id === last)?.id ?? books[0].id,
    }
  })
  const [f, setF] = useState(from)
  const [all, setAll] = useState(!!(from.prefix || from.middle || from.suffix || from.nick || from.dept))
  const [busy, setBusy] = useState(false)
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }))
  const plain = (key: 'prefix' | 'first' | 'middle' | 'last' | 'suffix' | 'nick' | 'org' | 'dept' | 'title', label: string, focus?: boolean) => (
    <Field label={label}>
      <Input value={f[key]} maxLength={300} autoFocus={focus} autoComplete="off" onChange={(e) => set({ [key]: e.target.value })} />
    </Field>
  )

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    const old = c?.info.birthday
    let birthday: string | undefined
    if (f.day === from.day && f.month === from.month && f.year === from.year) birthday = old // also one that isn't a date
    else if (f.day || f.month || f.year) {
      if (!f.day || !f.month) return toast(tr('Give the day and the month of the birthday.'), 'error')
      const [d, m, y] = [Number(f.day), Number(f.month), Number(f.year || 2000)]
      if (new Date(y, m - 1, d).getDate() !== d) return toast(tr('That birthday isn’t a date.'), 'error')
      birthday = `${f.year ? f.year.padStart(4, '0') : '-'}-${String(m).padStart(2, '0')}-${String(d).padStart(2, '0')}`
    }
    const bare = <T extends object>(l: Keyed<T>[]) => l.map(({ key: _, ...v }) => v as unknown as T)
    const info: ContactInfo = {
      name: c?.info.name ?? '',
      prefix: f.prefix,
      first: f.first,
      middle: f.middle,
      last: f.last,
      suffix: f.suffix,
      nick: f.nick,
      org: f.org,
      dept: f.dept,
      title: f.title,
      phones: bare<CardValue>(f.phones),
      emails: bare<CardValue>(f.emails),
      links: bare<CardValue>(f.links),
      addresses: bare<CardAddress>(f.addresses),
      birthday,
      note: f.note,
    }
    setBusy(true)
    try {
      const { id } = await contactsApi.save(c?.id, { ...info, book: f.book, etag: c?.etag, groups: f.groups })
      if (!c) localStorage.setItem(LAST, String(f.book))
      await again()
      onSaved(id)
      onClose()
    } catch (err) {
      toast(errorText(err), 'error')
      setBusy(false)
      void again()
    }
  }

  return (
    <Modal title={c ? tr('Edit contact') : tr('New contact')} onClose={onClose} wide dirty={f !== from && JSON.stringify(f) !== JSON.stringify(from)}>
      <form onSubmit={save}>
        <div className="two space-y-4">
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-3">
              {all && plain('prefix', tr('Before the name (Dr.)'))}
              {plain('first', tr('First name'), !c)}
              {all && plain('middle', tr('Middle names'))}
              {plain('last', tr('Last name'))}
              {all && plain('suffix', tr('After the name (Jr.)'))}
              {all && plain('nick', tr('Nickname'))}
              {plain('org', tr('Company'))}
              {all && plain('dept', tr('Department'))}
              {plain('title', tr('Job title'))}
            </div>
            {!all && (
              <button type="button" onClick={() => setAll(true)} className="text-read text-accent hover:underline">
                {tr('More about the name')}
              </button>
            )}
            <Values title={tr('Phones')} add={tr('Add a phone')} type="tel" kinds={PHONE_KINDS} first="mobile" value={f.phones} onChange={(phones) => set({ phones })} />
            <Values title={tr('E-mail')} add={tr('Add an e-mail address')} type="email" kinds={PLACE_KINDS} first="home" value={f.emails} onChange={(emails) => set({ emails })} />
          </div>
          <div className="tall space-y-4">
            <section>
              <h3 className="mb-1 text-read text-faint">{tr('Birthday')}</h3>
              <div className="flex gap-2">
                <Input type="number" min={1} max={31} value={f.day} onChange={(e) => set({ day: e.target.value })} placeholder={tr('Day')} aria-label={tr('Day of the birthday')} className="w-auto min-w-0 flex-1" />
                <select value={f.month} onChange={(e) => set({ month: e.target.value })} aria-label={tr('Month of the birthday')} className="field min-w-0 flex-2">
                  <option value="">{tr('Month')}</option>
                  {Array.from({ length: 12 }, (_, m) => (
                    <option key={m} value={m + 1}>
                      {new Date(2000, m, 1).toLocaleDateString(locale, { month: 'long' })}
                    </option>
                  ))}
                </select>
                <Input type="number" min={1800} max={2200} value={f.year} onChange={(e) => set({ year: e.target.value })} placeholder={tr('Year')} aria-label={tr('Year of the birthday, if known')} className="w-auto min-w-0 flex-1" />
              </div>
            </section>
            <section>
              <h3 className="mb-1 text-read text-faint">{tr('Addresses')}</h3>
              {f.addresses.map((a) => {
                const change = (p: Partial<CardAddress>) => set({ addresses: f.addresses.map((x) => (x === a ? { ...x, ...p } : x)) })
                const part = (key: 'code' | 'city' | 'region' | 'country', label: string) => <Input value={a[key]} maxLength={300} placeholder={label} aria-label={label} onChange={(e) => change({ [key]: e.target.value })} />
                return (
                  <div key={a.key} className="mb-3 space-y-1.5 rounded-control border border-lift p-2">
                    <div className="flex items-center justify-between">
                      <KindSelect value={a.type} kinds={PLACE_KINDS} onChange={(type) => change({ type })} />
                      <IconButton type="button" label={tr('Remove the address')} onClick={() => set({ addresses: f.addresses.filter((x) => x !== a) })}>
                        <X className="h-4 w-4" />
                      </IconButton>
                    </div>
                    <textarea value={a.street} rows={2} maxLength={1000} placeholder={tr('Street and number')} aria-label={tr('Street and number')} onChange={(e) => change({ street: e.target.value })} className="field w-full" />
                    <div className="grid grid-cols-2 gap-1.5">
                      {part('code', tr('Postcode'))}
                      {part('city', tr('City'))}
                      {part('region', tr('Region'))}
                      {part('country', tr('Country'))}
                    </div>
                  </div>
                )
              })}
              <button type="button" onClick={() => set({ addresses: [...f.addresses, { key: ++keys, type: 'home', street: '', city: '', region: '', code: '', country: '' }] })} className="flex items-center gap-1.5 py-1 text-read text-accent hover:underline">
                <Plus className="h-4 w-4" /> {tr('Add an address')}
              </button>
            </section>
            <Values title={tr('Links')} add={tr('Add a link')} type="url" kinds={PLACE_KINDS} first="" value={f.links} onChange={(links) => set({ links })} />
            <section>
              <h3 className="mb-1 text-read text-faint">{tr('Groups')}</h3>
              {f.groups.length > 0 && (
                <div className="mb-3 flex flex-wrap gap-2">
                  {f.groups.map((g) => (
                    <Chip key={g} on aria-label={tr('Take out of {group}', { group: g })} onClick={() => set({ groups: f.groups.filter((x) => x !== g) })}>
                      {g} <X className="h-3.5 w-3.5" />
                    </Chip>
                  ))}
                </div>
              )}
              <GroupPicker groups={groups.filter((g) => !f.groups.includes(g))} onPick={(g) => set({ groups: [...new Set([...f.groups, g])] })} />
            </section>
            <Field label={tr('Notes')}>
              <textarea value={f.note} onChange={(e) => set({ note: e.target.value })} rows={3} maxLength={50000} className="field w-full" />
            </Field>
            {books.length > 1 && (
              <Field label={tr('Address book')}>
                <select value={f.book} onChange={(e) => set({ book: Number(e.target.value) })} className="field w-full">
                  {books.map((b) => (
                    <option key={b.id} value={b.id}>
                      {b.access === 'owner' ? b.name : `${b.name} (${b.owner})`}
                    </option>
                  ))}
                </select>
              </Field>
            )}
          </div>
        </div>
        <div className="mt-4 flex justify-end gap-2">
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

// ---- address books ----

function ImportButton({ book, onDone }: { book: AddressBook; onDone?: () => void }) {
  const toast = useToast()
  const again = useAgain()
  const file = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState(false)
  return (
    <>
      <input
        ref={file}
        type="file"
        accept=".vcf,.vcard,text/vcard,text/x-vcard"
        className="hidden"
        aria-hidden
        onChange={async (e) => {
          const f = e.target.files?.[0]
          e.target.value = ''
          if (!f) return
          setBusy(true)
          try {
            const r = await contactsApi.import(book.id, f)
            toast([trn(r.added, '{n} contact added', '{n} contacts added'), r.there && trn(r.there, '{n} was there already', '{n} were there already'), r.bad && trn(r.bad, '{n} couldn’t be read', '{n} couldn’t be read')].filter(Boolean).join(' · '))
            await again()
            onDone?.()
          } catch (err) {
            toast(errorText(err), 'error')
          }
          setBusy(false)
        }}
      />
      <Button busy={busy} onClick={() => file.current?.click()}>
        <Upload className="h-4 w-4" /> {tr('Bring from a file')}
      </Button>
    </>
  )
}

function BookSettings({ book, last, user, onClose }: { book?: AddressBook; last: boolean; user: User; onClose: () => void }) {
  const toast = useToast()
  const dialogs = useDialogs()
  const again = useAgain()
  const [name, setName] = useState(book?.name ?? '')
  const [busy, setBusy] = useState(false)
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true)
    try {
      await f()
      await again()
      onClose()
    } catch (e) {
      toast(errorText(e), 'error')
      setBusy(false)
    }
  }
  const files = book && (
    <section className="mt-5 border-t border-lift pt-4">
      <h3 className="mb-3 text-read font-medium text-soft">{tr('Files')}</h3>
      <div className="flex flex-wrap gap-2">
        {book.access !== 'read' && <ImportButton book={book} onDone={onClose} />}
        <a href={contactsApi.exportUrl(book.id)} download className="press inline-flex min-h-11 items-center gap-2 rounded-control bg-lift px-4 py-2 text-read font-medium hover:bg-edge">
          <Download className="h-4 w-4" /> {tr('Save all as a file')}
        </a>
      </div>
    </section>
  )
  const address = book && (
    <section className="mt-5 border-t border-lift pt-4">
      <CopyRow label={tr('Address for apps')} value={book.carddav} />
    </section>
  )
  if (book && book.access !== 'owner')
    return (
      <Modal title={book.name} onClose={onClose}>
        <p className="text-read text-soft">{rich('Shared with you by {owner}, {x}.', { owner: <span className="font-medium">{book.owner}</span>, x: book.access === 'write' ? tr('to read and change') : tr('to read only') })}</p>
        {files}
        {address}
      </Modal>
    )
  return (
    <Modal title={book ? tr('Address book settings') : tr('New address book')} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void act(() => (book ? contactsApi.renameBook(book.id, name) : contactsApi.newBook(name)))
        }}
        className="flex items-end gap-2"
      >
        <div className="flex-1">
          <Field label={tr('Name')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} autoFocus={!book} />
          </Field>
        </div>
        <Button type="submit" variant="primary" busy={busy} disabled={name === book?.name}>
          {book ? tr('Save') : tr('Create')}
        </Button>
      </form>
      {book && (
        <>
          <SetShares shares={book.shares ?? []} user={user} hint={tr('They see it in Browsy and in their apps for contacts.')} share={(b) => contactsApi.share(book.id, b)} unshare={(id) => contactsApi.unshare(book.id, id)} onChanged={again} />
          {files}
          {address}
          {!last && (
            <section className="mt-5 border-t border-lift pt-4">
              <Button
                variant="ghost"
                className="text-bad"
                disabled={busy}
                onClick={async () => {
                  if (await dialogs.confirm({ title: tr('Delete address book'), message: tr("Delete “{name}”{x}? Apps that sync it lose it too. This can't be undone.", { name: book.name, x: book.events ? trn(book.events, ' and its {n} contact', ' and its {n} contacts') : '' }), confirm: tr('Delete'), danger: true })) void act(() => contactsApi.removeBook(book.id))
                }}
              >
                <Trash2 className="h-4 w-4" /> {tr('Delete address book')}
              </Button>
            </section>
          )}
        </>
      )}
    </Modal>
  )
}

// ---- the same person twice ----

function SamePeople({ list, onClose }: { list: ContactList; onClose: () => void }) {
  const q = useQuery({ queryKey: ['contacts', 'same'], queryFn: contactsApi.duplicates, staleTime: 0 })
  const again = useAgain()
  const toast = useToast()
  const [busy, setBusy] = useState(-1)
  const by = new Map(list.contacts.map((c) => [c.id, c]))
  const sets = (q.data ?? []).map((l) => l.flatMap((id) => by.get(id) ?? [])).filter((l) => l.length > 1)
  const act = async (i: number, f: () => Promise<unknown>) => {
    setBusy(i)
    try {
      await f()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await again()
    setBusy(-1)
  }
  return (
    <Modal title={tr('The same person twice?')} onClose={onClose} wide>
      {q.isPending ? (
        <Waiting label={tr('Looking…')} className="py-8" />
      ) : q.isError ? (
        <LoadError query={q} />
      ) : !sets.length ? (
        <p className="py-6 text-center text-read text-faint">{tr('Nobody seems to be here twice.')}</p>
      ) : (
        <>
          <p className="mb-3 text-read text-soft">{tr('These have the same name, or a like one and the same number or address. Merging keeps what all of them have.')}</p>
          <ul className="space-y-3">
            {sets.map((l, i) => (
              <li key={l.map((c) => c.id).join()} className="rounded-control border border-lift p-3">
                <ul className="grid gap-3 sm:grid-cols-2">
                  {l.map((c) => (
                    <li key={c.id} className="flex items-start gap-3 text-read">
                      <Face c={c} />
                      <span className="min-w-0 flex-1">
                        <span className="block font-medium break-words">{c.info.name}</span>
                        {[roleOf(c.info), ...(c.info.phones ?? []).map((v) => v.value), ...(c.info.emails ?? []).map((v) => v.value)].filter(Boolean).map((v, k) => (
                          <span key={k} className="block text-side break-words text-faint">
                            {v}
                          </span>
                        ))}
                      </span>
                    </li>
                  ))}
                </ul>
                <div className="mt-3 flex flex-wrap justify-end gap-2">
                  <Button variant="ghost" disabled={busy >= 0} onClick={() => act(i, () => contactsApi.apart(l.map((c) => c.id)))}>
                    {tr('Not the same')}
                  </Button>
                  <Button variant="primary" busy={busy === i} disabled={busy >= 0} onClick={() => act(i, () => contactsApi.merge(l.map((c) => c.id)))}>
                    {tr('Merge')}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
    </Modal>
  )
}

// ---- how to connect apps ----

function ConnectContacts({ list, onClose }: { list: ContactList; onClose: () => void }) {
  const server = list.carddav.replace(/\/carddav\/$/, '')
  const host = server.replace(/^https?:\/\//, '')
  return (
    <Modal title={tr('Connect your apps')} onClose={onClose} wide>
      {!list.apps ? (
        <p className="text-read text-warn">{tr('Your account may only use the web app. Ask your admin to let you use apps.')}</p>
      ) : (
        <div className="two space-y-4 text-read">
          <div className="space-y-4">
            <p className="text-soft">{tr('Phones and apps sync contacts with Browsy over CardDAV, both ways. Each signs in with your username and an app password, never your own password.')}</p>
            <AppLogin server={list.carddav} username={list.username} app={tr('Contacts app')} />
          </div>
          <dl className="tall space-y-3">
            <div>
              <dt className="font-medium">{tr('iPhone and iPad')}</dt>
              <dd className="text-faint">{tr('Settings, Apps, Contacts, Contacts Accounts, Add Account, Other, Add CardDAV Account. Server: {host}. New contacts go to the account chosen as Default Account there.', { host })}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('Mac')}</dt>
              <dd className="text-faint">{tr('Contacts, Settings, Accounts, +, Other Contacts Account, CardDAV, Account type Manual. Server address: {server}.', { server })}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('Android')}</dt>
              <dd className="text-faint">{tr("Install DAVx⁵ (free on F-Droid, paid on Google Play), choose Login with URL and user name, and give the server above. Your contacts show in the phone's own app. If DAVx⁵ syncs your Browsy calendars already, refresh its list and tick the address books.")}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('eM Client, Thunderbird')}</dt>
              <dd className="text-faint">{tr('Add a CardDAV account or address book with the server above; they find your address books.')}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('Outlook and Google')}</dt>
              <dd className="text-faint">{tr('They can’t sync CardDAV by themselves. Export your contacts there as a vCard file (.vcf) and bring it here in the settings of an address book.')}</dd>
            </div>
          </dl>
        </div>
      )}
    </Modal>
  )
}
