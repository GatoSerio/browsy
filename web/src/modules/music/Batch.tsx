import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Globe } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { ActionBar, Button, LoadError, cx, errorText, useToast } from '../../components/ui'
import { End } from '../../components/Listing'
import { albumLink, musicApi, offeredCover, type FoundField, type FoundRow, type Lack } from './api'
import { WordsDialog, useEdits } from './Edit'
import { Going, useWork } from '../../components/work'
import { listed, locale, tr, trServer, trn } from '../../lib/i18n'

// Looking up all that lacks a cover, year, genre or lyrics. Browsy does it in
// the background, and what it finds waits here to be saved.

const ALBUM_FIELDS = ['cover', 'year', 'genre']
const FIELD: Record<FoundField['field'], string> = { cover: tr('Cover'), year: tr('Year'), genre: tr('Genre'), lyrics: tr('Lyrics') }
const DAYS = 30 // what wasn't found is left out for as long (looked.go)

type Props = { lack: Lack; some: boolean; children: ReactNode }

// `children` is the list as it is, shown until there are answers.
export default function Batch(props: Props) {
  const edits = useEdits()
  return edits?.edits && (props.lack === 'lyrics' || ALBUM_FIELDS.includes(props.lack)) ? <LookUp {...props} /> : props.children
}

function LookUp({ lack, some, children }: Props) {
  const words = lack === 'lyrics'
  const qc = useQueryClient()
  const toast = useToast()
  const places = useEdits()?.places.filter((p) => p.on && p.for === (words ? 'lyrics' : 'details and covers'))
  const key = ['music', 'found', lack]
  const list = useInfiniteQuery({
    queryKey: key,
    queryFn: ({ pageParam }) => musicApi.found(lack, pageParam),
    initialPageParam: '',
    getNextPageParam: (last, all) => (all.reduce((n, p) => n + p.rows.length, 0) < all[0].n ? last.rows.at(-1)?.id : undefined),
  })
  const onStep = () => void qc.invalidateQueries({ queryKey: key })
  const look = useWork('music', words ? 'look-lyrics' : 'look-albums', { onStep })
  const save = useWork('music', 'save', { onStep })
  const [left, setLeft] = useState<Record<string, string[]>>({}) // unticked: answer → fields
  const [again, setAgain] = useState(false)
  const [busy, setBusy] = useState('')
  const [writing, setWriting] = useState('')

  const pages = list.data?.pages ?? []
  const { n = 0, none = 0, last = '', lacking = 0, unknown = [] } = pages[0] ?? {}
  const rows = pages.flatMap((p) => p.rows)
  const working = look.job ?? save.job
  const todo = Math.max(0, lacking - n - (again ? 0 : none))
  const off = (r: FoundRow, f: FoundField) => !!left[r.id]?.includes(f.field)
  const chosen = n - rows.filter((r) => r.found.every((f) => off(r, f))).length
  const flip = (r: FoundRow, f: FoundField) => setLeft((x) => ({ ...x, [r.id]: off(r, f) ? x[r.id].filter((k) => k !== f.field) : [...(x[r.id] ?? []), f.field] }))

  const run = async (name: string, what: () => Promise<unknown>) => {
    setBusy(name)
    try {
      await what()
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy('')
  }
  const start = () =>
    run('look', async () => {
      const r = await musicApi.look(lack, again)
      if (!r.n) toast(tr('All of them were looked up lately. Tick the box to look again.'))
      look.added([])
      setAgain(false)
    })
  const keep = () =>
    run('save', async () => {
      await musicApi.saveFound(lack, last, left)
      save.added([])
    })

  const name = (r: FoundRow) => {
    const cls = 'max-w-full text-left font-medium break-words hover:text-accent'
    return words ? (
      <button onClick={() => setWriting(r.key)} className={cls} title={tr('See and change its lyrics')}>
        {r.title}
      </button>
    ) : (
      <Link to={albumLink(r.key)} className={cls}>
        {r.title}
      </Link>
    )
  }
  return (
    <>
      {(some || n > 0) && (
        <>
          <p className="mb-4 max-w-2xl text-read text-faint">
            {!places?.length
              ? tr('An admin has turned off every place to look.')
              : words
                ? tr('For all: sends the title and artist of one song after the other to {x}. Only lyrics of the same song and length are taken, and nothing is saved until you press Save.', { x: listed(places.map((p) => p.name)) })
                : tr('For all: sends the title and artist of one album after the other to {x}. Only what is missing is filled in, cover, year and genre at once, and nothing is saved until you press Save.', { x: listed(places.map((p) => p.name)) })}
          </p>
          <ActionBar>
            {look.job && <Going work={look} />}
            {save.job && <Going work={save} />}
            {!working && none > 0 && (
              <label className="flex min-h-10 items-center gap-3">
                <input type="checkbox" checked={again} onChange={(e) => setAgain(e.target.checked)} />
                {tr('Also those not found in the last {n} days', { n: DAYS })}
              </label>
            )}
            {!working && list.data && <span className="text-faint">{tr('{n} to look up', { n: todo.toLocaleString(locale) })}</span>}
            <div className="ml-auto flex flex-wrap gap-2">
              {!look.job && (
                <Button variant={n ? undefined : 'primary'} busy={busy === 'look'} disabled={!!busy || !places?.length || !todo} onClick={start}>
                  <Globe className="h-4 w-4" /> {n + none ? tr('Go on') : tr('Look them all up')}
                </Button>
              )}
              {!save.job && n > 0 && (
                <Button variant="primary" busy={busy === 'save'} disabled={!!busy || !chosen} onClick={keep}>
                  <Check className="h-4 w-4" /> {words ? trn(chosen, 'Save {n} song', 'Save {n} songs') : trn(chosen, 'Save {n} album', 'Save {n} albums')}
                </Button>
              )}
            </div>
          </ActionBar>
        </>
      )}
      {list.isError && !list.data && <LoadError query={list} />}
      {!n && !working && children}
      <ul className="divide-y divide-lift">
        {rows.map((r) => {
          const waits = save.waits.has(r.id)
          return (
            <li key={r.id} className={cx('enter-fade py-3 text-read lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] lg:gap-x-6', waits && 'opacity-60')}>
              <div className="min-w-0">
                {name(r)}
                <p className="text-side break-words text-faint">{r.artist}</p>
                {waits ? <p className="text-side text-faint">{tr('Waiting its turn')}</p> : r.error && <p className="text-side text-bad">{trServer(r.error)}</p>}
              </div>
              <ul className="space-y-1 max-lg:mt-2">
                {r.found.map((c) => (
                  <li key={c.field}>
                    <label className="flex gap-3 rounded-mark py-1 hover:bg-raised">
                      <input type="checkbox" disabled={waits} checked={!off(r, c)} onChange={() => flip(r, c)} />
                      <span className="w-14 shrink-0 text-side leading-5 text-faint">{FIELD[c.field]}</span>
                      <span className="min-w-0 flex-1 break-words">
                        {c.field === 'cover' ? <Artwork src={offeredCover(c.value)} lazy className="h-28 w-28 rounded-mark" /> : c.field === 'lyrics' ? <span className="line-clamp-3 whitespace-pre-line text-soft">{c.value.replace(/^\[[^\]]*\] ?/gm, '').trim()}</span> : c.value}
                      </span>
                      <span className="shrink-0 text-side leading-5 text-faint max-sm:hidden">{c.field === 'lyrics' ? (c.timed ? tr('follows the singing') : tr('without times')) : c.source}</span>
                    </label>
                  </li>
                ))}
              </ul>
            </li>
          )
        })}
      </ul>
      {rows.length > 0 && <End list={list} />}
      {none > 0 && (
        <details className="mt-4 text-read">
          <summary className="cursor-pointer text-faint">{trn(none, '{n} not found with certainty. Open it to search yourself', '{n} not found with certainty. Open them to search yourself')}</summary>
          <ul className="mt-2 space-y-1">
            {unknown.map((r) => (
              <li key={r.id} className="break-words">
                {name(r)} <span className="text-side text-faint">{r.artist}</span>
              </li>
            ))}
          </ul>
        </details>
      )}
      {writing && <WordsDialog id={writing} onClose={() => setWriting('')} />}
    </>
  )
}
