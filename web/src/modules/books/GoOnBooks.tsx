import { useQuery } from '@tanstack/react-query'
import GoOn from '../../components/GoOn'
import { booksApi, currentFile, leftOf } from './api'
import { Cover } from './Cover'

// The books you are in the middle of, first on Browsy's first page.
export default function GoOnBooks() {
  const home = useQuery({ queryKey: ['books', 'home'], queryFn: booksApi.home })
  return (home.data?.reading ?? []).slice(0, 4).map((b) => {
    const f = currentFile(b)
    return <GoOn key={b.id} to={`/books?book=${b.id}&go=1`} picture={<Cover book={b} plain />} title={b.title} sub={f ? leftOf(f) : b.authors.map((a) => a.name).join(', ')} progress={f?.place?.progress} />
  })
}
