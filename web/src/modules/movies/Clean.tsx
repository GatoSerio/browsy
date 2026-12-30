import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Lock, Trash2 } from 'lucide-react'
import { Button, LoadError, Tick, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { Empty, Heading } from '../../components/Listing'
import { formatBytes, formatShortDate } from '../../lib/format'
import { count } from '../../lib/counts'
import { locale, tr, trn, trServer } from '../../lib/i18n'
import { moviesApi, type Done, type Goes, type Kept } from './api'
import { episodeCode, seasonName, titleOf } from './names'
import { Picture, useMark } from './parts'

const DAYS = [0, 7, 30, 90, 180]

const KEPT: Record<Kept, (n: number) => string> = {
  favorite: (n) => trn(n, '{n} is a favourite of someone', '{n} are favourites of someone'),
  locked: (n) => trn(n, '{n} is locked', '{n} are locked'),
  want: (n) => trn(n, '{n} someone means to watch', '{n} someone means to watch'),
  going: (n) => trn(n, '{n} someone is in the middle of', '{n} someone is in the middle of'),
  waiting: (n) => trn(n, '{n} episode someone else hasn’t reached yet', '{n} episodes someone else hasn’t reached yet'),
  recent: (n) => trn(n, '{n} was seen only a short time ago', '{n} were seen only a short time ago'),
}

type Group = { key: string; name: string; under: string; size: number; films: Goes[] }

// Films alone, and episodes by season; what takes the most room comes first.
function groups(films: Goes[]): Group[] {
  const all = new Map<string, Group>()
  for (const f of films) {
    const key = f.showId ? `${f.showId} ${f.season}` : f.id
    const g = all.get(key) ?? { key, name: f.show ?? titleOf(f), under: f.showId ? seasonName(f.season) : f.year ? String(f.year) : '', size: 0, films: [] }
    g.size += f.size
    g.films.push(f)
    all.set(key, g)
  }
  return [...all.values()].sort((a, b) => b.size - a.size)
}

// What was seen and nobody holds on to: it can go to the trash.
export default function Clean() {
  const qc = useQueryClient()
  const toast = useToast()
  const mark = useMark()
  const { confirm } = useDialogs()
  const [days, setDays] = useState(7)
  const [out, setOut] = useState<ReadonlySet<string>>(new Set())
  const [left, setLeft] = useState(0)
  const q = useQuery({ queryKey: ['movies', 'goes', days], queryFn: () => moviesApi.goes(days) })
  const all = useMemo(() => groups(q.data?.films ?? []), [q.data])
  const chosen = all.filter((g) => out.has(g.key))
  const size = chosen.reduce((n, g) => n + g.size, 0)
  const toggle = (key: string) => setOut((o) => (o.has(key) ? new Set([...o].filter((k) => k !== key)) : new Set([...o, key])))

  const go = async () => {
    const ids = chosen.flatMap((g) => g.films.map((f) => f.id))
    const ok = await confirm({
      title: tr('Move {n} to the trash?', { n: count(ids.length, 'file') }),
      message: tr('Their subtitles and pictures go along. This is about {size}, freed when the trash is emptied; until then, you can bring them back from there.', { size: formatBytes(size) }),
      confirm: tr('Move to the trash'),
      danger: true,
    })
    if (!ok) return
    const sum: Done = { gone: 0, freed: 0, failed: [] }
    try {
      for (let i = 0; i < ids.length; i += 10) {
        setLeft(ids.length - i)
        const d = await moviesApi.clean(days, ids.slice(i, i + 10))
        sum.gone += d.gone
        sum.failed.push(...d.failed)
      }
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setLeft(0)
    setOut(new Set())
    await qc.invalidateQueries({ queryKey: ['movies'] })
    if (sum.gone) toast(trn(sum.gone, 'Moved {n} file to the trash', 'Moved {n} files to the trash'))
    if (sum.failed.length) toast(`${sum.failed[0].title}: ${trServer(sum.failed[0].why)}`, 'error')
  }
  const kept = Object.entries(q.data?.kept ?? {}) as [Kept, number][]
  return (
    <>
      <Heading back="/movies/tidy">{tr('Make room')}</Heading>
      <p className="mt-1 mb-4 max-w-2xl text-read text-faint">{tr('What was seen here and nobody holds on to. Nothing goes by itself: choose, and it goes to the trash. Lock a film or series, here or on its page, for it never to be offered.')}</p>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <label className="flex items-center gap-2 text-read">
          {tr('Seen')}
          <select className="field" value={days} onChange={(e) => (setOut(new Set()), setDays(Number(e.target.value)))}>
            {DAYS.map((d) => (
              <option key={d} value={d}>
                {d ? tr('more than {days} ago', { days: count(d, 'day') }) : tr('at any time')}
              </option>
            ))}
          </select>
        </label>
        {all.length > 0 && (
          <Button variant="ghost" onClick={() => setOut(out.size === all.length ? new Set() : new Set(all.map((g) => g.key)))}>
            {out.size === all.length ? tr('Select none') : tr('Select all')}
          </Button>
        )}
      </div>
      {q.isLoading && <Waiting className="py-12" label={tr('Looking through the library…')} />}
      {q.isError && !q.data && <LoadError query={q} />}
      {q.data && !all.length && <Empty>{tr('Nothing seen that can go')}</Empty>}
      <ul className="divide-y divide-lift">
        {all.map((g) => (
          <Row key={g.key} g={g} on={out.has(g.key)} onToggle={() => toggle(g.key)} onLock={() => mark(() => moviesApi.lock(g.films[0].showId ?? g.films[0].id, true))} />
        ))}
      </ul>
      {kept.length > 0 && (
        <div className="mt-6 text-read text-faint">
          <p>{tr('Seen too, but these stay:')}</p>
          <ul className="list-disc pl-5">
            {kept.map(([why, n]) => (
              <li key={why}>{KEPT[why](n)}</li>
            ))}
          </ul>
        </div>
      )}
      {chosen.length > 0 && (
        <div className="sticky bottom-[calc(1rem+env(safe-area-inset-bottom))] mt-6 flex flex-wrap items-center gap-3 rounded-card border border-edge bg-raised p-3 shadow-lg">
          <span className="min-w-32 flex-1 text-read" role="status">
            {left ? tr('{n} to go', { n: left.toLocaleString(locale) }) : `${count(chosen.reduce((n, g) => n + g.films.length, 0), 'file')} · ${formatBytes(size)}`}
          </span>
          <Button variant="danger" busy={left > 0} onClick={go}>
            <Trash2 className="h-4 w-4" /> {tr('Move to the trash')}
          </Button>
        </div>
      )}
    </>
  )
}

function Row({ g, on, onToggle, onLock }: { g: Group; on: boolean; onToggle: () => void; onLock: () => void }) {
  const last = Math.max(...g.films.map((f) => f.last))
  const by = Math.max(...g.films.map((f) => f.by))
  const eps = g.films[0].showId ? g.films : []
  return (
    <li className="flex items-center gap-3 py-2">
      <button type="button" role="checkbox" aria-checked={on} aria-label={`${g.name} ${g.under}`} onClick={onToggle} className="flex min-w-0 flex-1 items-center gap-3 text-left">
        <Tick on={on} />
        <Picture c={g.films[0]} small className={cx('shrink-0', g.films[0].wide ? 'aspect-video w-20' : 'aspect-[2/3] w-12')} />
        <span className="min-w-0 flex-1 text-read">
          <span className="font-medium break-words">{g.name}</span> <span className="text-faint">{g.under}</span>
          <span className="block text-side text-faint">
            {[formatBytes(g.size), eps.length > 0 && (eps.length > 1 ? count(eps.length, 'episode') : episodeCode(eps[0])), trn(by, 'seen by {n} person', 'seen by {n} people'), last > 0 && formatShortDate(new Date(last * 1000).toISOString())].filter(Boolean).join(' · ')}
          </span>
        </span>
      </button>
      <Button variant="ghost" className="shrink-0" aria-label={tr('Lock {name}', { name: g.name })} title={g.films[0].showId ? tr('Lock the whole series: it is never offered here') : tr('Lock: it is never offered here')} onClick={onLock}>
        <Lock className="h-4 w-4" />
      </Button>
    </li>
  )
}
