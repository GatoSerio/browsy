import { useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { ArrowLeft } from 'lucide-react'
import { IconButton, LoadError, Spinner } from '../../components/ui'
import Person from '../../components/Person'
import { useTitle } from '../../lib/useTitle'
import { tr } from '../../lib/i18n'
import { awayUrl, moviesApi, type Away } from './api'
import { dayOf, jobName } from './names'
import { Credit, Face, Grid } from './parts'

// Someone who is in a film or made one, and what else of theirs is here.
export default function PersonPage() {
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const q = useQuery({ queryKey: ['movies', 'person', id], queryFn: () => moviesApi.person(id) })
  const [open, setOpen] = useState(false)
  const more = useQuery({ queryKey: ['movies', 'person-more', id], queryFn: () => moviesApi.personMore(id), enabled: open, staleTime: Infinity, retry: false })
  const p = q.data
  useTitle(p?.name)
  return (
    <div className="mx-auto max-w-5xl p-4">
      <header className="-mx-2 mb-4 flex items-center pt-[env(safe-area-inset-top)]">
        <IconButton label={tr('Back')} onClick={() => (window.history.state?.idx > 0 ? navigate(-1) : navigate('/movies'))}>
          <ArrowLeft className="h-5 w-5" />
        </IconButton>
        <span className="flex-1" />
        <Person />
      </header>
      {q.isError ? (
        <LoadError query={q} />
      ) : !p ? (
        <Spinner className="m-3" />
      ) : (
        <>
          <div className="mb-6 flex items-center gap-4">
            <Face p={{ id: p.id, name: p.name, picture: p.picture ? '1' : undefined }} className="h-28 w-28 sm:h-36 sm:w-36" />
            <div className="min-w-0">
              <h1 className="text-2xl font-semibold break-words sm:text-3xl">{p.name}</h1>
              <p className="text-read text-soft">{[...new Set(p.here.flatMap((c) => c.as.map((a) => jobName(a.job))))].join(' · ')}</p>
            </div>
          </div>
          <h2 className="mb-3 font-semibold">{tr('Here')}</h2>
          <Grid all={p.here} under={(c) => p.here.find((h) => h.id === c.id)?.as.map((a) => a.role || jobName(a.job)).join(', ')} />
          {p.online && (
            <details className="mt-8" onToggle={(e) => setOpen(e.currentTarget.open)}>
              <summary className="cursor-pointer font-semibold">{tr('About them, and what isn’t here')}</summary>
              {more.isError ? (
                <LoadError query={more} />
              ) : !more.data ? (
                <Spinner className="m-3" />
              ) : (
                <div className="mt-3">
                  <p className="text-read text-faint">
                    {[more.data.born && tr('Born {date}', { date: dayOf(more.data.born) }), more.data.place, more.data.died && tr('Died {date}', { date: dayOf(more.data.died) })].filter(Boolean).join(' · ')}
                  </p>
                  {more.data.bio && <p className="mt-2 mb-6 max-w-3xl leading-relaxed text-soft">{more.data.bio}</p>}
                  <AwayGrid all={more.data.films} />
                </div>
              )}
            </details>
          )}
          <Credit />
        </>
      )}
    </div>
  )
}

// Films and series that aren't here: each leads to its page at TMDB.
export function AwayGrid({ all }: { all: Away[] }) {
  if (!all.length) return <p className="text-read text-faint">{tr('Nothing more: it is all here.')}</p>
  return (
    <ul className="grid grid-cols-[repeat(auto-fill,minmax(7rem,1fr))] gap-4 sm:grid-cols-[repeat(auto-fill,minmax(9rem,1fr))]">
      {all.map((a) => (
        <li key={a.kind + a.id} className="min-w-0">
          <a href={`https://www.themoviedb.org/${a.kind}/${a.id}`} target="_blank" rel="noreferrer" className="group block">
            <span className="relative flex aspect-[2/3] items-center justify-center overflow-hidden rounded-mark bg-raised p-3 text-center text-read text-soft">
              {a.title}
              {a.poster && <img src={awayUrl(a)} alt="" loading="lazy" decoding="async" className="absolute inset-0 h-full w-full object-cover opacity-50 group-hover:opacity-100 group-focus-visible:opacity-100" onError={(e) => (e.currentTarget.style.visibility = 'hidden')} />}
            </span>
            <span className="mt-1.5 line-clamp-2 text-read break-words text-soft group-hover:underline">{a.title}</span>
            <span className="block truncate text-label text-faint">{[a.year, a.role].filter(Boolean).join(' · ')}</span>
          </a>
        </li>
      ))}
    </ul>
  )
}
