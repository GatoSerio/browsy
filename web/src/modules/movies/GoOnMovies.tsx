import { useQuery } from '@tanstack/react-query'
import GoOn from '../../components/GoOn'
import { moviesApi } from './api'
import { Picture, partSeen, watchLink } from './parts'
import { under } from './names'

// The films and series you are in the middle of, first on Browsy's first page.
export default function GoOnMovies() {
  const { data } = useQuery({ queryKey: ['movies', 'home'], queryFn: moviesApi.home })
  return [...(data?.goOn ?? []), ...(data?.next ?? [])]
    .slice(0, 2)
    .map((c) => <GoOn key={c.id} to={watchLink(c.id)} picture={<Picture c={c} small className="h-14 w-14" />} title={c.show ?? c.title} sub={under(c)} progress={partSeen(c) || undefined} />)
}
