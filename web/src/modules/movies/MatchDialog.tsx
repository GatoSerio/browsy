import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Button, Input, LoadError, Modal, Spinner } from '../../components/ui'
import { tr } from '../../lib/i18n'
import { moviesApi, type Card } from './api'
import { useMark } from './parts'

// Which film or series of The Movie Database this one is.
export default function MatchDialog({ item, onClose }: { item: Card; onClose: () => void }) {
  const [text, setText] = useState(item.title)
  const [asked, setAsked] = useState(item.title)
  const [busy, setBusy] = useState(false)
  const online = useQuery({ queryKey: ['movies', 'online'], queryFn: moviesApi.online })
  const hits = useQuery({ queryKey: ['movies', 'hits', item.id, asked], queryFn: () => moviesApi.hits(item.id, asked), enabled: !!online.data?.on, retry: false })
  const mark = useMark()
  const pick = async (tmdb: number) => {
    setBusy(true)
    await mark(() => moviesApi.match(item.id, tmdb))
    onClose()
  }
  return (
    <Modal title={tr('Which one is it?')} onClose={onClose}>
      {online.data && !online.data.on ? (
        <p className="text-read text-soft">{tr('Browsy can look up posters and descriptions once it has a key for The Movie Database: Movies, Settings.')}</p>
      ) : (
        <>
          <form className="mb-3 flex gap-2" onSubmit={(e) => (e.preventDefault(), setAsked(text.trim()))}>
            <Input type="search" aria-label={tr('Title')} value={text} onChange={(e) => setText(e.target.value)} />
            <Button type="submit" variant="primary">{tr('Search')}</Button>
          </form>
          <p className="mb-3 text-side text-faint">{tr('Not in the list? Paste the address of its page at IMDb or TMDB.')}</p>
          {hits.isError ? (
            <LoadError query={hits} />
          ) : !hits.data ? (
            <Spinner className="m-3" />
          ) : (
            <ul className="space-y-1">
              {hits.data.map((h) => (
                <li key={h.id}>
                  <button disabled={busy} className="w-full rounded-control p-2 text-left hover:bg-lift disabled:opacity-50" onClick={() => pick(h.id)}>
                    <span className="block font-medium">
                      {h.title} {!!h.year && <span className="font-normal text-faint">({h.year})</span>}
                    </span>
                    <span className="line-clamp-2 text-read text-faint">{h.plot}</span>
                  </button>
                </li>
              ))}
              {!hits.data.length && <li className="p-2 text-read text-faint">{tr('Nothing by that name.')}</li>}
            </ul>
          )}
          <Button className="mt-4" busy={busy} onClick={() => pick(0)}>
            {tr('None of these')}
          </Button>
        </>
      )}
    </Modal>
  )
}
