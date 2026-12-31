import { useEffect, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { FileInput } from 'lucide-react'
import { ActionBar, Button, LoadError, Waiting, cx, errorText, useToast } from '../../components/ui'
import { Empty, Heading } from '../../components/Listing'
import { musicApi, type InsideSong } from './api'
import { LABELS } from './Edit'
import { Going, useWork } from '../../components/work'
import { locale, tr, trServer, trn } from '../../lib/i18n'

// Corrections that only Browsy knows, to write in the files (admins).
export default function Inside() {
  const qc = useQueryClient()
  const toast = useToast()
  const plan = useQuery({ queryKey: ['music', 'inside'], queryFn: () => musicApi.insideLook() })
  const [pick, setPick] = useState({ all: true, but: new Set<string>() })
  const [busy, setBusy] = useState(false)
  const work = useWork('music', 'inside', {
    onGone: (ids) => {
      const gone = new Set(ids)
      qc.setQueryData<typeof plan.data>(['music', 'inside'], (old) => {
        if (!old) return old
        const songs = old.songs.filter((s) => !gone.has(s.id))
        return { ...old, songs, total: old.total - (old.songs.length - songs.length), ready: old.ready - (old.songs.length - songs.length) }
      })
    },
  })
  const { songs = [], total = 0, ready = 0, others = 0 } = plan.data ?? {}
  const n = pick.all ? ready - pick.but.size : pick.but.size
  const few = !!work.job && songs.length < 20 && total > songs.length
  useEffect(() => {
    if (few) qc.invalidateQueries({ queryKey: ['music', 'inside'] })
  }, [few, qc])

  const flip = (id: string) => setPick((x) => ({ ...x, but: x.but.has(id) ? new Set([...x.but].filter((i) => i !== id)) : new Set(x.but).add(id) }))
  const go = async () => {
    setBusy(true)
    try {
      await musicApi.insideAll({ [pick.all ? 'except' : 'only']: [...pick.but] })
      work.added(songs.filter((s) => s.state === 'ready' && pick.all !== pick.but.has(s.id)).map((s) => s.id))
      setPick({ all: true, but: pick.all ? pick.but : new Set() })
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
  }
  return (
    <>
      <Heading back="/music?view=tidy">{tr('Save inside the files')}</Heading>
      <p className="mt-1 mb-4 max-w-2xl text-read text-faint">
        {tr('Writes your corrections, and the covers you chose, in the songs themselves, so that other programs see them too. The sound and all other tags stay exactly as they are, and each result is compared with the old file before it takes its place. The old file is kept among its versions (in Files), which takes space until they are cleared.')}
      </p>
      {others > 0 && (
        <p className="mb-4 text-read text-faint">
          {trn(others, '{n} more has corrections, but details can only be written in MP3, FLAC and M4A. Theirs stay in Browsy.', '{n} more have corrections, but details can only be written in MP3, FLAC and M4A. Theirs stay in Browsy.')}
        </p>
      )}
      {plan.isLoading && <Waiting className="py-12" label={tr('Comparing with the files…')} />}
      {plan.isError && !plan.data && <LoadError query={plan} />}
      {plan.data && !total && <Empty>{tr('The files say all that Browsy does.')}</Empty>}
      {total > 0 && (
        <ActionBar>
          {work.job ? (
            <Going work={work} />
          ) : (
            <>
              <label className="flex min-h-10 items-center gap-3">
                <input type="checkbox" disabled={busy || !ready} checked={n > 0} onChange={() => setPick({ all: n === 0, but: new Set() })} />
                {tr('{n} of {n2} chosen', { n: n.toLocaleString(locale), n2: ready.toLocaleString(locale) })}
              </label>
              {total > songs.length && <span className="text-faint">{tr('The first {n} of {total} are shown', { n: songs.length, total: total.toLocaleString(locale) })}</span>}
              <Button variant="primary" className="ml-auto" busy={busy} disabled={!n || plan.isFetching} onClick={go}>
                <FileInput className="h-4 w-4" /> {trn(n, 'Write {n} song', 'Write {n} songs')}
              </Button>
            </>
          )}
        </ActionBar>
      )}
      <ul className="divide-y divide-lift">
        {songs.map((s) => (
          <Row key={s.id} s={s} on={work.job ? work.waits.has(s.id) : s.state === 'ready' && pick.all !== pick.but.has(s.id)} busy={busy || !!work.job} error={work.waits.has(s.id) ? undefined : trServer(work.failed[s.id])} onFlip={() => flip(s.id)} />
        ))}
      </ul>
    </>
  )
}

function Row({ s, on, busy, error, onFlip }: { s: InsideSong; on: boolean; busy: boolean; error?: string; onFlip: () => void }) {
  const why = error || (s.state === 'denied' ? tr('You can’t change this file') : s.state === 'arriving' ? tr('It changed just now: look again in a minute') : '')
  return (
    <li className="flex gap-3 py-3 text-read">
      <input type="checkbox" aria-label={tr('Write {title}', { title: s.title })} checked={on} disabled={busy || s.state !== 'ready'} onChange={onFlip} />
      <div className="min-w-0 flex-1 lg:grid lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:gap-x-6">
        <div className="min-w-0">
          <p className="font-medium break-words">{s.title}</p>
          <p className="break-words text-soft">{s.artist.replace(/; /g, ', ')}</p>
          <p className="text-side break-words text-faint">
            {s.disk}/{s.path}
          </p>
          {why && <p className={cx('text-side', error ? 'text-bad' : 'text-warn')}>{why}</p>}
        </div>
        <dl className="grid grid-cols-[6rem_minmax(0,1fr)] content-start gap-x-3 gap-y-0.5 text-side max-lg:mt-2">
          {s.changes.map((c) => (
            <div key={c.field} className="contents">
              <dt className="text-faint">{c.field === 'cover' ? tr('Cover') : LABELS[c.field]}</dt>
              <dd className="break-words text-soft">
                {c.field === 'cover' ? (
                  tr('The one you chose')
                ) : (
                  <>
                    {c.from && <del className="text-faint">{c.from}</del>} {c.to || <span className="text-faint">{tr('Taken out')}</span>}
                  </>
                )}
              </dd>
            </div>
          ))}
        </dl>
      </div>
    </li>
  )
}
