import { useState } from 'react'
import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { Check, Search, Settings2, Tv } from 'lucide-react'
import { thumbUrl, type User } from '../../api'
import PageHeader from '../../components/PageHeader'
import { Button, IconButton, Input, LoadError, Spinner } from '../../components/ui'
import { fold } from '../../lib/fold'
import { locale, tr } from '../../lib/i18n'
import { FoldersDialog, TvDialog } from './Dialogs'
import { moviesApi, type Film } from './api'

const fileUrl = (f: Film) => {
  const parts = [f.disk, ...f.path.split('/')]
  const name = parts.pop()!
  return `/files/${parts.map(encodeURIComponent).join('/')}?view=${encodeURIComponent(name)}`
}

function Tile({ f }: { f: Film }) {
  const [none, setNone] = useState(false)
  const at = f.seconds > 0 ? f.position / f.seconds : 0
  return (
    <Link to={fileUrl(f)} className="block min-w-0">
      <span className="relative flex aspect-[2/3] items-center justify-center overflow-hidden rounded-mark bg-raised">
        {none ? (
          <span aria-hidden className="line-clamp-6 p-3 text-center text-read text-soft">
            {f.title}
          </span>
        ) : (
          <img src={thumbUrl(f.disk, f.poster || f.path, 600)} alt="" loading="lazy" decoding="async" onError={() => setNone(true)} className="absolute inset-0 h-full w-full object-cover" />
        )}
        {f.seen && (
          <span title={tr('Seen')} className="keep-dark absolute top-1.5 right-1.5 rounded-mark bg-black/70 p-1 text-white">
            <Check className="h-3.5 w-3.5" aria-label={tr('Seen')} />
          </span>
        )}
        {at > 0 && (
          <span className="absolute inset-x-0 bottom-0 h-1 bg-black/70" role="img" aria-label={tr('{percent}% seen', { percent: Math.round(at * 100) })}>
            <span className="block h-full bg-accent" style={{ width: `${Math.max(2, at * 100)}%` }} />
          </span>
        )}
      </span>
      <span className="mt-1.5 line-clamp-2 text-read break-words text-ink">{f.title}</span>
      {f.year && <span className="block text-label text-faint">{f.year}</span>}
    </Link>
  )
}

export default function Movies({ user }: { user: User }) {
  const [folders, setFolders] = useState(false)
  const [tv, setTv] = useState(false)
  const [text, setText] = useState('')
  const list = useQuery({ queryKey: ['movies', 'films'], queryFn: moviesApi.films, refetchInterval: (q) => (q.state.data?.todo ? 3000 : 30_000) })
  const admin = user.role === 'admin'
  const words = fold(text).split(/\s+/).filter(Boolean)
  const films = list.data?.films.filter((f) => words.every((w) => fold(`${f.title} ${f.year ?? ''}`).includes(w))) ?? []
  return (
    <div>
      <PageHeader title={tr('Movies')}>
        <Button onClick={() => setTv(true)}>
          <Tv className="h-4 w-4" /> <span className="max-sm:sr-only">{tr('Connect a TV')}</span>
        </Button>
        {admin && (
          <IconButton label={tr('Movie folders')} onClick={() => setFolders(true)}>
            <Settings2 className="h-5 w-5" />
          </IconButton>
        )}
      </PageHeader>
      <div className="p-4">
        {list.isLoading ? (
          <Spinner className="m-3" />
        ) : list.isError && !list.data ? (
          <LoadError query={list} />
        ) : !list.data?.setUp ? (
          <div className="mx-auto max-w-md py-16 text-center">
            <p className="mb-2 font-medium">{tr('No library yet')}</p>
            {admin ? (
              <>
                <p className="mb-4 text-read text-faint">{tr('Choose the folders with your movies. They show here and in the Jellyfin app on your TV; the files stay where they are.')}</p>
                <Button variant="primary" onClick={() => setFolders(true)}>
                  {tr('Choose folders')}
                </Button>
              </>
            ) : (
              <p className="text-read text-faint">{tr('An admin still has to choose the folders with the movies.')}</p>
            )}
          </div>
        ) : (
          <>
            <p className="mb-4 text-read text-faint">{tr('This part is a trial: it is for watching on a TV, and only for movies. Series are left out.')}</p>
            <div className="mb-4 flex flex-wrap items-center gap-3">
              <div className="relative min-w-36 flex-1 sm:max-w-sm">
                <Search className="pointer-events-none absolute top-3.5 left-3 h-4 w-4 text-faint" />
                <Input type="search" aria-label={tr('Search movies')} placeholder={tr('Search movies')} value={text} onChange={(e) => setText(e.target.value)} className="pl-9" />
              </div>
              {list.data.todo > 0 && (
                <span role="status" className="flex items-center gap-2 text-read text-faint">
                  <Spinner className="h-4 w-4" /> {tr('Reading movies, {left} to go', { left: list.data.todo.toLocaleString(locale) })}
                </span>
              )}
            </div>
            {films.length ? (
              <ul className="grid grid-cols-[repeat(auto-fill,minmax(7rem,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(9rem,1fr))]">
                {films.map((f) => (
                  <li key={f.id} className="min-w-0">
                    <Tile f={f} />
                  </li>
                ))}
              </ul>
            ) : (
              <p className="py-16 text-center text-read text-faint">{text ? tr('No movie by that name.') : tr('No movies here yet. New ones show some seconds after they arrive.')}</p>
            )}
          </>
        )}
      </div>
      {folders && <FoldersDialog onClose={() => setFolders(false)} />}
      {tv && <TvDialog user={user} onClose={() => setTv(false)} />}
    </div>
  )
}
