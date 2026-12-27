import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, Input, LoadError, Modal, Spinner, Waiting, cx, errorText } from '../../components/ui'
import { Empty, count } from '../../components/Listing'
import { SONGS, coverUrl, musicApi, type About, type Song, type Wikipedia } from './api'
import { AlbumGrid, ArtistGrid, PlayBoth, RadioButton, Section, SongList, Star, useRun } from './parts'
import { Top } from './Top'

const FEW = 5

export default function ArtistPage({ id, admin }: { id: string; admin: boolean }) {
  const q = useQuery({ queryKey: ['music', 'artist', id], queryFn: () => musicApi.artist(id) })
  const about = useQuery({ queryKey: ['music', 'about', id], queryFn: () => musicApi.about(id), enabled: !!q.data?.wikipedia, staleTime: 10 * 60_000, refetchInterval: (x) => (x.state.data?.later ? 45_000 : false) })
  const [all, setAll] = useState(false)
  const [asking, setAsking] = useState<'who' | 'setup' | ''>('')
  if (q.isLoading) return <Waiting className="py-12" label="Loading the artist…" />
  if (q.isError || !q.data) return <LoadError query={q} />
  const { artist: a, top, albums, singles, compilations, appears, similar } = q.data
  const w = about.data
  // On other people's albums, only the songs they are in.
  const songs = async () => {
    const got: Song[] = []
    for (let more = true; more && got.length < 2000; ) {
      const next = await musicApi.findSongs({ artist: id, sort: 'artist' }, got.length, SONGS * 5)
      got.push(...next)
      more = next.length === SONGS * 5
    }
    return got
  }
  const own = albums.length + singles.length + compilations.length
  return (
    <>
      <Top round cover={coverUrl(w?.photo || a.coverArt)} title={a.name} lines={[[own > 0 && count(own, 'album'), count(q.data.songs, 'song')].filter(Boolean).join(' · ')]}>
        <PlayBoth id={id} get={songs}>
          <RadioButton id={id} />
          <Star id={id} />
        </PlayBoth>
      </Top>
      {about.isLoading && (
        <p role="status" className="mb-6 flex items-center gap-2 text-sm text-slate-400">
          <Spinner className="h-4 w-4" /> Asking Wikipedia
        </p>
      )}
      {w?.later && <p className="mb-6 text-sm text-slate-400">Wikipedia takes no more questions for now. Browsy asks again in a minute.</p>}
      {w && !w.later && (w.text || w.photoBy || admin) && <Biography w={w} admin={admin} onWho={() => setAsking('who')} />}
      {!q.data.wikipedia && admin && (
        <p className="mb-6 text-sm text-slate-400">
          Biographies and photos of the artists can come from Wikipedia.{' '}
          <button className="text-sky-300 hover:underline" onClick={() => setAsking('setup')}>
            Set it up
          </button>
        </p>
      )}
      {top.length > 0 && (
        <Section title="What you play most">
          <SongList songs={all ? top : top.slice(0, FEW)} id={`top:${id}`} />
          {top.length > FEW && !all && (
            <Button className="mt-2" onClick={() => setAll(true)}>
              Show more
            </Button>
          )}
        </Section>
      )}
      {(
        [
          ['Albums', albums],
          ['Singles and EPs', singles],
          ['Compilations', compilations],
          ['Also on', appears],
        ] as const
      ).map(
        ([title, list]) =>
          list.length > 0 && (
            <Section key={title} title={title}>
              <AlbumGrid albums={list} by={title === 'Also on'} />
            </Section>
          ),
      )}
      {similar.length > 0 && (
        <Section title="Similar, in your library">
          <ArtistGrid artists={similar} />
        </Section>
      )}
      {asking === 'who' && <WhoDialog id={id} name={a.name} onClose={() => setAsking('')} />}
      {asking === 'setup' && (
        <Modal title="Biographies and photos" onClose={() => setAsking('')}>
          <WikipediaSettings bare />
          <div className="mt-6 flex justify-end">
            <Button variant="primary" onClick={() => setAsking('')}>
              Done
            </Button>
          </div>
        </Modal>
      )}
    </>
  )
}

function Biography({ w, admin, onWho }: { w: About; admin: boolean; onWho: () => void }) {
  const [open, setOpen] = useState(false)
  const long = w.text.length > 420
  const link = (to: string, text: string) => (
    <a href={to} target="_blank" rel="noreferrer" className="text-sky-300 hover:underline">
      {text}
    </a>
  )
  return (
    <section aria-label="Biography" className="mb-8 max-w-3xl text-sm">
      {w.text && <p className={cx('leading-relaxed whitespace-pre-line text-slate-200', long && !open && 'line-clamp-5')}>{w.text}</p>}
      {long && (
        <button aria-expanded={open} className="py-1 text-sky-300 hover:underline" onClick={() => setOpen(!open)}>
          {open ? 'Read less' : 'Read more'}
        </button>
      )}
      <p className="mt-1 text-xs text-slate-400">
        {w.text && <>From {link(w.page, 'Wikipedia')}, CC BY-SA. </>}
        {w.photo && w.photoPage && (
          <>
            {link(w.photoPage, 'Photo')}
            {w.photoBy && `: ${w.photoBy}`}.{' '}
          </>
        )}
        {!w.known && 'Wikipedia doesn’t know them. '}
        {admin && (
          <button className="text-sky-300 hover:underline" onClick={onWho}>
            {w.known ? 'Not them?' : 'Look by another name'}
          </button>
        )}
      </p>
    </section>
  )
}

// An admin says which of those with the name it is.
function WhoDialog({ id, name, onClose }: { id: string; name: string; onClose: () => void }) {
  const [text, setText] = useState(name)
  const [asked, setAsked] = useState(name)
  const [busy, setBusy] = useState(false)
  const q = useQuery({ queryKey: ['music', 'who', id, asked], queryFn: () => musicApi.who(id, asked), staleTime: 60_000 })
  const qc = useQueryClient()
  const run = useRun()
  const pick = async (who: string) => {
    setBusy(true)
    await run(async () => {
      qc.setQueryData(['music', 'about', id], await musicApi.pickWho(id, who))
      qc.invalidateQueries({ queryKey: ['music'], predicate: (x) => x.queryKey[1] !== 'about' })
      onClose()
    })
    setBusy(false)
  }
  const row = 'flex min-h-12 w-full flex-col justify-center rounded-lg px-3 py-2 text-left text-sm hover:bg-slate-800 disabled:opacity-60'
  return (
    <Modal title={`Who is ${name}?`} onClose={onClose}>
      <form
        className="mb-3 flex gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (text.trim()) setAsked(text.trim())
        }}
      >
        <Input aria-label="Name to look for" value={text} onChange={(e) => setText(e.target.value)} />
        <Button type="submit">Look</Button>
      </form>
      {q.isLoading && <Waiting className="py-6" label="Asking Wikipedia…" />}
      {q.isError && <LoadError query={q} />}
      {q.data && !q.data.found.length && <Empty>No musician or band with that name.</Empty>}
      <ul>
        {q.data?.found.map((w) => (
          <li key={w.id}>
            <button disabled={busy} aria-current={w.id === q.data.now || undefined} className={cx(row, w.id === q.data.now && 'bg-sky-600/15')} onClick={() => pick(w.id)}>
              <span className="font-medium">{w.name}</span>
              <span className="text-slate-400">{w.about}</span>
            </button>
          </li>
        ))}
        <li>
          <button disabled={busy} className={row} onClick={() => pick('')}>
            None of them. Show no biography
          </button>
        </li>
      </ul>
    </Modal>
  )
}

const LANGS = ['pt', 'en', 'es', 'fr', 'de', 'it', 'ca', 'gl', 'nl', 'pl', 'sv', 'da', 'no', 'fi', 'ro', 'cs', 'el', 'tr', 'uk', 'ru', 'ja', 'ko', 'zh', 'ar']
const own = navigator.language.slice(0, 2).toLowerCase()
const named = (l: string) => {
  try {
    const s = new Intl.DisplayNames([l], { type: 'language' }).of(l) ?? l
    return s[0].toLocaleUpperCase(l) + s.slice(1)
  } catch {
    return l
  }
}

export function WikipediaSettings({ bare }: { bare?: boolean }) {
  const q = useQuery({ queryKey: ['music', 'wikipedia'], queryFn: musicApi.wikipedia })
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [contact, setContact] = useState<string | null>(null)
  const w = q.data
  if (q.isError) return <LoadError query={q} />
  if (!w) return <Spinner className="m-3" />
  const lang = w.lang || (LANGS.includes(own) ? own : 'en')
  const save = async (x: Partial<Wikipedia>) => {
    setBusy(true)
    setError('')
    try {
      qc.setQueryData(['music', 'wikipedia'], await musicApi.setWikipedia({ on: w.on, lang, contact: w.contact, ...x }))
      qc.removeQueries({ queryKey: ['music', 'about'] })
      qc.invalidateQueries({ queryKey: ['music'] })
      setContact(null)
    } catch (e) {
      setError(errorText(e))
    }
    setBusy(false)
  }
  return (
    <section aria-label="Biographies and photos" className={cx('space-y-3 text-sm', !bare && 'mt-6')}>
      {!bare && <h3 className="font-medium">Biographies and photos</h3>}
      <label className="flex items-start gap-3">
        <input type="checkbox" className="mt-0.5 h-4 w-4 shrink-0 accent-sky-500" checked={w.on} disabled={busy} onChange={(e) => save({ on: e.target.checked })} />
        <span>
          Get them from Wikipedia
          <span className="mt-1 block text-slate-400">Browsy asks Wikipedia about each artist in the library, once and one at a time, and keeps what comes. Only the artists’ names are sent. The apps show them too.</span>
        </span>
      </label>
      {w.on && (
        <>
          <label className="flex flex-wrap items-center gap-2">
            Language
            <select className="min-h-11 rounded-lg border border-slate-700 bg-slate-900 px-3" value={lang} disabled={busy} onChange={(e) => save({ lang: e.target.value })}>
              {LANGS.map((l) => (
                <option key={l} value={l}>
                  {named(l)}
                </option>
              ))}
            </select>
            <span className="text-slate-400">English where there is none</span>
          </label>
          <details>
            <summary className="cursor-pointer py-1 text-slate-300">Contact, optional</summary>
            <p className="my-2 text-slate-400">A web or e-mail address that goes with every question. Wikipedia may refuse less often a program that gives one.</p>
            <form
              className="flex gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                save({ contact: contact ?? w.contact })
              }}
            >
              <Input aria-label="Contact for Wikipedia" placeholder="https://… or name@…" value={contact ?? w.contact} onChange={(e) => setContact(e.target.value)} />
              <Button type="submit" busy={busy} disabled={contact === null || contact.trim() === w.contact}>
                Save
              </Button>
            </form>
          </details>
        </>
      )}
      {error && (
        <p role="alert" className="text-red-400">
          {error}
        </p>
      )}
    </section>
  )
}
