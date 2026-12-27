import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { musicApi } from './api'
import { AlbumTile } from './parts'
import { tr } from '../../lib/i18n'

// On Browsy's first page: what is new.
export default function HomeMusic() {
  const { data } = useQuery({ queryKey: ['music', 'home', 'newest'], queryFn: () => musicApi.albums('newest', 0, {}, 12) })
  if (!data?.length) return null
  return (
    <section className="mb-6 min-w-0" aria-label={tr('New music')}>
      <div className="mb-3 flex items-baseline justify-between">
        <h2 className="text-base font-semibold text-ink">{tr('New music')}</h2>
        <Link to="/music?sort=newest" className="text-read text-accent hover:underline">
          {tr('All music')}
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
