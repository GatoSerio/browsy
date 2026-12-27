import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { musicApi } from './api'
import { AlbumTile } from './parts'

// On Browsy's first page: what you heard last, and what is new.
export default function HomeMusic() {
  return (
    <div className="xl:flex xl:gap-10">
      <Row title="Played lately" type="recent" />
      <Row title="New music" type="newest" />
    </div>
  )
}

function Row({ title, type }: { title: string; type: string }) {
  const { data } = useQuery({ queryKey: ['music', 'home', type], queryFn: () => musicApi.albums(type, 0, {}, 12) })
  if (!data?.length) return null
  return (
    <section className="mb-6 min-w-0 xl:flex-1" aria-label={title}>
      <div className="mb-3 flex items-baseline justify-between">
        <h2 className="text-sm font-medium tracking-wide text-slate-400 uppercase">{title}</h2>
        <Link to={`/music?sort=${type}`} className="text-sm text-sky-300 hover:underline">
          All music
        </Link>
      </div>
      <ul className="-mx-4 flex snap-x gap-4 overflow-x-auto px-4 pb-2">
        {data.map((a) => (
          <li key={a.id} className="w-28 shrink-0 snap-start scroll-ml-4 sm:w-32 xl:w-36">
            <AlbumTile a={a} />
          </li>
        ))}
      </ul>
    </section>
  )
}
