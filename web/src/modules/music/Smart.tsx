import { useState, type ReactNode } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { X } from 'lucide-react'
import { Button, Input, Modal, cx, errorText, selectCls } from '../../components/ui'
import { form, lasts, musicApi, type Params } from './api'
import { BPM_SORTS, QUALITY, SONG_SORTS, type Choice } from './choices'
import { chip } from '../../components/Choice'
import { tr } from '../../lib/i18n'
import { count } from '../../lib/counts'

// Playlists that choose their own songs. Their rules are what the song
// finder takes, written as in an address.

type Rules = Record<string, string> & { genre: string }
const SEP = '\n' // between genres, while editing
const read = (s: string): Rules => {
  const p = new URLSearchParams(s)
  return { ...Object.fromEntries([...p].filter(([k]) => k !== 'genre')), genre: p.getAll('genre').join(SEP) }
}
const params = (r: Rules): Params => ({ ...r, genre: r.genre ? r.genre.split(SEP) : undefined })
const write = (r: Rules) => form(params(r)).toString()

export function useSmart() {
  const { data, isSuccess } = useQuery({ queryKey: ['music', 'smart'], queryFn: musicApi.smart, staleTime: 60_000 })
  return Object.assign(new Map(data?.map((s) => [s.id, s.rules])), { ready: isSuccess })
}

const HEARD: Choice = [
  ['played=never', tr('Never heard')],
  ['played=yes', tr('Heard before')],
  ['lately=30', tr('Heard in the last month')],
  ['notLately=30', tr('Not heard for a month')],
  ['notLately=90', tr('Not heard for 3 months')],
  ['notLately=365', tr('Not heard for a year')],
]
const ADDED: Choice = [
  ['7', tr('New this week')],
  ['30', tr('New this month')],
  ['90', tr('New in 3 months')],
  ['365', tr('New this year')],
]
const RATING: Choice = [
  ['3', tr('3 stars or more')],
  ['4', tr('4 stars or more')],
  ['5', tr('5 stars')],
]
const SORTS: Choice = [['random', tr('Any, others each day')], ...SONG_SORTS]
const SIZES = [25, 50, 100, 200, 500, 1000]
const IDEAS = [
  [tr('Forgotten favourites'), 'starred=1&notLately=90&sort=random&size=50'],
  [tr('Never heard'), 'played=never&sort=random&size=50'],
  [tr('New here'), 'added=30&sort=newest&size=100'],
  [tr('For running'), 'bpmFrom=150&bpmTo=180&sort=random&size=50'],
  [tr('Most played'), 'played=yes&sort=frequent&size=50'],
] as const

const heardOf = (r: Rules) => (r.played ? `played=${r.played}` : r.lately ? `lately=${r.lately}` : r.notLately ? `notLately=${r.notLately}` : '')
const named = (all: Choice, v: string, other: string) => all.find(([k]) => k === v)?.[1] ?? other
const span = (a: string | undefined, b: string | undefined, unit = '') => (a && b ? (a === b ? a : tr('{from} to {to}', { from: a, to: b })) : a ? tr('from {from}', { from: a }) : tr('up to {size}', { size: b })) + unit

// What the rules say, in a line.
export function described(rules: string) {
  const r = read(rules)
  const heard = heardOf(r)
  return [
    r.genre && r.genre.split(SEP).join(tr(' or ')),
    (r.from || r.to) && span(r.from, r.to),
    (r.bpmFrom || r.bpmTo) && span(r.bpmFrom, r.bpmTo, ' BPM'),
    r.quality && named(QUALITY, r.quality, r.quality),
    r.starred && tr('Favourites'),
    r.rating && named(RATING, r.rating, tr('{rating} stars or more', { rating: r.rating })),
    heard && named(HEARD, heard, r.lately ? tr('Heard in the last {lately} days', { lately: r.lately }) : tr('Not heard for {notLately} days', { notLately: r.notLately })),
    r.added && named(ADDED, r.added, tr('New in {added} days', { added: r.added })),
    r.sort && r.sort !== 'random' && tr('sorted: {by}', { by: named([...SORTS, ...BPM_SORTS], r.sort, r.sort).toLowerCase() }),
    r.size && tr('up to {size}', { size: r.size }),
  ]
    .filter(Boolean)
    .join(' · ')
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="text-read">
      <p className="mb-1 text-soft">{label}</p>
      <div className="flex items-center gap-2">{children}</div>
    </div>
  )
}
function Pick({ label, any, all, value, onPick }: { label: string; any?: string; all: Choice; value: string; onPick: (v: string) => void }) {
  // What another version or a filter wrote is kept as it is.
  const known = !value || all.some(([v]) => v === value)
  return (
    <select aria-label={label} className={cx(selectCls, 'w-full min-w-0', any !== undefined && value && 'border-accent text-accent')} value={value} onChange={(e) => onPick(e.target.value)}>
      {any !== undefined && <option value="">{any}</option>}
      {!known && <option value={value}>{value}</option>}
      {all.map(([v, l]) => (
        <option key={v} value={v}>
          {l}
        </option>
      ))}
    </select>
  )
}

export default function SmartDialog({ list, rules, onClose, onDone }: { list?: { id: string; name: string; rules: string }; rules?: string; onClose: () => void; onDone?: (id: string) => void }) {
  const first = list?.rules ?? rules
  const [r, setR] = useState(() => {
    const got = read(first ?? 'sort=random')
    return { ...got, sort: got.sort || 'title', size: got.size || '100' } as Rules
  })
  const [start] = useState(() => write(r))
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const qc = useQueryClient()
  const by = useQuery({ queryKey: ['music', 'by'], queryFn: musicApi.findBy, staleTime: 60_000 }).data
  const genres = useQuery({ queryKey: ['music', 'genres'], queryFn: musicApi.genres, staleTime: 60_000 }).data
  const text = write(r)
  const now = useQuery({ queryKey: ['music', 'songs', 'smart', text], queryFn: () => musicApi.findSongs(params(r), 0, Number(r.size)), placeholderData: keepPreviousData })
  const set = (more: Record<string, string>) => setR((old) => ({ ...old, ...more }) as Rules)
  const number = (k: string, label: string, most: number) => <Input type="number" inputMode="numeric" min={1} max={most} aria-label={label} placeholder={/from$/i.test(k) ? tr('From') : tr('To')} value={r[k] ?? ''} onChange={(e) => set({ [k]: e.target.value.replace(/\D/g, '').slice(0, String(most).length) })} />
  const picked = r.genre ? r.genre.split(SEP) : []
  const save = async () => {
    setBusy(true)
    setError('')
    try {
      const id = list ? (await musicApi.changeSmart(list.id, text), list.id) : (await musicApi.newSmart(name.trim(), text)).id
      await Promise.all(['smart', 'playlists', 'playlist'].map((k) => qc.invalidateQueries({ queryKey: ['music', k] })))
      onClose()
      onDone?.(id)
    } catch (e) {
      setError(errorText(e))
      setBusy(false)
    }
  }
  return (
    <Modal title={list ? tr('What songs “{name}” has', { name: list.name }) : tr('New smart playlist')} dirty={text !== start || !!name.trim()} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          if (list || name.trim()) save()
        }}
      >
        <p className="mb-4 text-read text-faint">{tr('Say what songs it has. It keeps itself up to date, here and in your music apps.')}</p>
        <div className="two space-y-4">
          <div className="space-y-4">
            {!list && (
              <Row label={tr('Name')}>
                <Input aria-label={tr('Name')} maxLength={200} value={name} onChange={(e) => setName(e.target.value)} />
              </Row>
            )}
            {!list && first === undefined && (
              <div role="group" aria-label={tr('Ideas')} className="flex flex-wrap gap-2">
                {IDEAS.filter(([, x]) => by?.bpm || !x.includes('bpm')).map(([n, x]) => (
                  <button
                    key={n}
                    type="button"
                    aria-pressed={text === write(read(x))}
                    className={chip(text === write(read(x)))}
                    onClick={() => {
                      setR(read(x))
                      if (!name.trim() || IDEAS.some(([o]) => o === name)) setName(n)
                    }}
                  >
                    {n}
                  </button>
                ))}
              </div>
            )}
            <Row label={tr('Genre')}>
              <Pick label={tr('Add a genre')} any={picked.length ? tr('Or also…') : tr('Any')} all={(genres ?? []).filter((g) => !picked.includes(g.value)).map((g) => [g.value, g.value] as const)} value="" onPick={(v) => v && set({ genre: [...picked, v].join(SEP) })} />
            </Row>
            {picked.length > 0 && (
              <ul className="-mt-2 flex flex-wrap gap-2">
                {picked.map((g) => (
                  <li key={g}>
                    <button type="button" aria-label={tr('Without {x}', { x: g })} className={chip(true)} onClick={() => set({ genre: picked.filter((x) => x !== g).join(SEP) })}>
                      {g} <X className="h-3.5 w-3.5" />
                    </button>
                  </li>
                ))}
              </ul>
            )}
            <Row label={tr('Year')}>
              {number('from', tr('Year from'), 9999)}
              {number('to', tr('Year to'), 9999)}
            </Row>
            {(by?.bpm || r.bpmFrom || r.bpmTo) && (
              <Row label={tr('Beats per minute')}>
                {number('bpmFrom', tr('Beats per minute, from'), 999)}
                {number('bpmTo', tr('Beats per minute, to'), 999)}
              </Row>
            )}
          </div>
          <div className="space-y-4">
            <Row label={tr('Yours')}>
              <Pick label={tr('Favourites')} any={tr('Favourite or not')} all={[['1', tr('Favourites')]]} value={r.starred ?? ''} onPick={(v) => set({ starred: v })} />
              <Pick label={tr('Stars')} any={tr('Any stars')} all={RATING} value={r.rating ?? ''} onPick={(v) => set({ rating: v })} />
            </Row>
            <Row label={tr('Heard')}>
              <Pick
                label={tr('Heard')}
                any={tr('Heard or not')}
                all={HEARD}
                value={heardOf(r)}
                onPick={(v) => {
                  const [k, x] = v.split('=')
                  set({ played: '', lately: '', notLately: '', ...(k && { [k]: x }) })
                }}
              />
            </Row>
            <Row label={tr('In the library')}>
              <Pick label={tr('Since when')} any={tr('Since ever')} all={ADDED} value={r.added ?? ''} onPick={(v) => set({ added: v })} />
              <Pick label={tr('Quality')} any={tr('Any quality')} all={QUALITY} value={r.quality ?? ''} onPick={(v) => set({ quality: v })} />
            </Row>
            <Row label={tr('Which first, and how many at most')}>
              <Pick label={tr('Which first')} all={[...SORTS, ...(by?.bpm ? BPM_SORTS : [])]} value={r.sort} onPick={(v) => set({ sort: v })} />
              <div className="w-28 shrink-0">
                <Pick label={tr('How many at most')} all={SIZES.map((n) => [String(n), String(n)] as const)} value={r.size} onPick={(v) => set({ size: v })} />
              </div>
            </Row>
          </div>
        </div>
        <div role="status" className={cx('mt-4 min-h-10 rounded-control bg-ground px-3 py-2 text-read', now.isPlaceholderData && 'opacity-60')}>
          {now.isError ? (
            <span className="text-bad">{errorText(now.error)}</span>
          ) : (
            now.data && (
              <>
                {now.data.length ? tr('Now: {n}, {x}', { n: count(now.data.length, 'song'), x: lasts(now.data.reduce((s, x) => s + x.duration, 0)) }) : tr('No song is like that now.')}
                <span className="line-clamp-1 text-side text-faint">{now.data.slice(0, 6).map((x) => x.title).join(' · ')}</span>
              </>
            )
          )}
        </div>
        {error && (
          <p role="alert" className="mt-3 text-read text-bad">
            {error}
          </p>
        )}
        <div className="mt-4 flex flex-wrap justify-end gap-2">
          {list && (
            <Button
              type="button"
              variant="ghost"
              className="mr-auto"
              title={tr('It keeps the songs it has now, and you change them by hand')}
              onClick={async () => {
                setBusy(true)
                try {
                  await musicApi.smartStop(list.id)
                  await Promise.all(['smart', 'playlists', 'playlist'].map((k) => qc.invalidateQueries({ queryKey: ['music', k] })))
                  onClose()
                } catch (e) {
                  setError(errorText(e))
                  setBusy(false)
                }
              }}
            >
              {tr('Make it a normal playlist')}
            </Button>
          )}
          <Button type="button" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!list && !name.trim()}>
            {list ? tr('Save') : tr('Create')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
