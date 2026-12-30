import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { Button, Field, IconButton, Input, LoadError, Modal, Spinner, errorText } from '../../components/ui'
import { tr } from '../../lib/i18n'
import { moviesApi, type Card } from './api'
import { titleOf, today } from './names'

const dayAt = (at: number) => new Date(at * 1000).toLocaleDateString('sv') // 2026-12-30, by this clock

// The days someone watched a film: they make their year.
export default function DiaryDialog({ c, onClose }: { c: Card; onClose: () => void }) {
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['movies', 'diary', c.id], queryFn: () => moviesApi.seenOn(c.id) })
  const [day, setDay] = useState(today())
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true)
    setError('')
    try {
      await f()
    } catch (e) {
      setError(errorText(e))
    }
    await qc.invalidateQueries({ queryKey: ['movies'] })
    setBusy(false)
  }
  return (
    <Modal title={tr('When I watched {title}', { title: titleOf(c) })} onClose={onClose}>
      {q.isError ? (
        <LoadError query={q} />
      ) : !q.data ? (
        <Spinner className="m-3" />
      ) : (
        <>
          {!q.data.length && <p className="mb-4 text-read text-faint">{tr('No day yet. One you watch here to the end comes by itself.')}</p>}
          <ul className="mb-4 space-y-2">
            {q.data.map((x) => (
              <li key={x.id} className="flex items-center gap-2">
                <Input type="date" aria-label={tr('Watched on')} required max={today()} defaultValue={dayAt(x.at)} disabled={busy} onChange={(e) => e.target.value && e.target.value.length === 10 && e.target.value <= today() && e.target.value > '1900' && void run(() => moviesApi.moveSeen(x.id, e.target.value))} />
                <IconButton label={tr('Take this day off')} disabled={busy} onClick={() => run(() => moviesApi.dropSeen(x.id))}>
                  <Trash2 className="h-4 w-4" />
                </IconButton>
              </li>
            ))}
          </ul>
          <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => (e.preventDefault(), void run(() => moviesApi.addSeen(c.id, day)))}>
            <div className="min-w-40 flex-1">
              <Field label={tr('Another day')}>
                <Input type="date" required max={today()} value={day} onChange={(e) => setDay(e.target.value)} />
              </Field>
            </div>
            <Button type="submit" busy={busy}>
              <Plus className="h-4 w-4" /> {tr('Add')}
            </Button>
          </form>
        </>
      )}
      {error && (
        <p role="alert" className="mt-3 text-read text-bad">
          {error}
        </p>
      )}
      <div className="mt-6 flex justify-end">
        <Button variant="primary" onClick={onClose}>
          {tr('Done')}
        </Button>
      </div>
    </Modal>
  )
}
