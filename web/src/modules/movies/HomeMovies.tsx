import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { tr } from '../../lib/i18n'
import { moviesApi } from './api'
import { Row } from './parts'

// On Browsy's first page: what is new.
export default function HomeMovies() {
  const { data } = useQuery({ queryKey: ['movies', 'home'], queryFn: moviesApi.home })
  const all = [...(data?.films ?? []), ...(data?.shows ?? [])].sort((a, b) => b.added - a.added).slice(0, 12)
  return (
    <Row
      title={tr('New films and series')}
      all={all}
      more={
        <Link to="/movies" className="text-read text-accent hover:underline">
          {tr('All movies')}
        </Link>
      }
    />
  )
}
