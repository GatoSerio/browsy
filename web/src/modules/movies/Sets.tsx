import { useQuery } from '@tanstack/react-query'
import { LoadError, Spinner } from '../../components/ui'
import { Empty, Heading } from '../../components/Listing'
import { tr } from '../../lib/i18n'
import { moviesApi } from './api'
import { Row } from './parts'

// The films that go together: sagas with more than one here.
export default function Sets() {
  const q = useQuery({ queryKey: ['movies', 'sets'], queryFn: moviesApi.sets })
  return (
    <>
      <Heading back="/movies/films">{tr('Collections')}</Heading>
      <div className="h-4" />
      {q.isLoading && <Spinner className="m-3" />}
      {q.isError && !q.data && <LoadError query={q} />}
      {q.data && !q.data.length && <Empty>{tr('No two films here are of the same collection.')}</Empty>}
      {q.data?.map((s) => <Row key={s.id} title={s.name} all={s.films} />)}
    </>
  )
}
