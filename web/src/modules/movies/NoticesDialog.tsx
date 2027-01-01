import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Bell, BellOff } from 'lucide-react'
import { Button, LoadError, Modal, Spinner, errorText } from '../../components/ui'
import { locale, tr } from '../../lib/i18n'
import { pushOff, pushOn, pushState } from '../../lib/push'
import { moviesApi, type Notices } from './api'

// What someone wants to be told of, and where.
export default function NoticesDialog({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['movies', 'notices'], queryFn: moviesApi.notices })
  const here = useQuery({ queryKey: ['push'], queryFn: pushState })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const act = async (f: () => Promise<unknown>) => {
    setError('')
    setBusy(true)
    try {
      await f()
    } catch (e) {
      setError(errorText(e))
    }
    await Promise.all([qc.invalidateQueries({ queryKey: ['movies', 'notices'] }), qc.invalidateQueries({ queryKey: ['push'] })])
    setBusy(false)
  }
  const n = q.data
  const set = (c: Partial<Notices>) => {
    const to = { ...n!, ...c }
    qc.setQueryData(['movies', 'notices'], to) // at once; what the server has is asked for after
    void act(() => moviesApi.setNotices({ episodes: to.episodes, films: to.films, series: to.series, mail: to.mail, lang: locale }))
  }
  const box = (on: boolean, what: string, help: string, change: (on: boolean) => void, off?: boolean) => (
    <label className="flex items-start gap-3 py-2">
      <input type="checkbox" className="mt-1 h-4 w-4 accent-main" checked={on} disabled={busy || off} onChange={(e) => change(e.target.checked)} />
      <span>
        <span className="block">{what}</span>
        <span className="block text-side text-faint">{help}</span>
      </span>
    </label>
  )
  return (
    <Modal title={tr('Tell me what is new')} onClose={onClose}>
      {!n ? (
        q.isError ? <LoadError query={q} /> : <Spinner className="m-3" />
      ) : (
        <div className="text-read">
          {box(n.episodes, tr('New episodes'), tr('Of the series you watch, like or mean to watch. In a series’ page, the bell changes it for that one.'), (episodes) => set({ episodes }))}
          {box(n.films, tr('New films'), tr('Each film that arrives and you can see.'), (films) => set({ films }))}
          {box(n.series, tr('Series that go on, or end'), tr('When one you follow is renewed, a new season has a date, or it ends. It needs the key for The Movie Database.'), (series) => set({ series }))}
          <h3 className="mt-4 mb-1 font-semibold">{tr('Where')}</h3>
          <div className="flex flex-wrap items-center gap-3 py-2">
            <span className="min-w-48 flex-1">
              {here.data?.notices ? tr('This device shows them, also with Browsy closed.') : tr('This device doesn’t show them yet.')}
              {!!here.data && here.data.devices > (here.data.notices ? 1 : 0) && <span className="block text-side text-faint">{tr('Other devices of yours do.')}</span>}
            </span>
            <Button busy={busy} variant={here.data?.notices ? 'default' : 'primary'} onClick={() => act(() => (here.data?.notices ? pushOff('notices') : pushOn('notices')))}>
              {here.data?.notices ? <BellOff className="h-4 w-4" /> : <Bell className="h-4 w-4" />} {here.data?.notices ? tr('Turn off here') : tr('Turn on here')}
            </Button>
          </div>
          {n.canMail && box(n.mail && !!n.address, tr('By e-mail'), n.address || tr('Your account has no e-mail address yet: Account.'), (mail) => set({ mail }), !n.address)}
          <p className="mt-2 text-side text-faint">{tr('They come some minutes after the files arrive, all of a season at once. On an iPhone or iPad, add Browsy to the Home Screen first.')}</p>
        </div>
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
