import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { booksApi, type Book } from './api'
import { Cover } from './Cover'
import { tr } from '../../lib/i18n'

// On Browsy's first page: what comes next in your series, and what is new.
export default function HomeBooks() {
  const home = useQuery({ queryKey: ['books', 'home'], queryFn: booksApi.home })
  if (!home.data) return null
  return (
    <div className="xl:flex xl:gap-10">
      <Row title={tr('Next in your series')} books={home.data.next} />
      <Row title={tr('New books')} books={home.data.added} />
    </div>
  )
}

function Row({ title, books }: { title: string; books: Book[] }) {
  if (!books.length) return null
  return (
    <section className="mb-6 min-w-0 xl:flex-1" aria-label={title}>
      <div className="mb-3 flex items-baseline justify-between">
        <h2 className="text-base font-semibold text-ink">{title}</h2>
        {title === tr('New books') && (
          <Link to="/books?sort=added" className="text-read text-accent hover:underline">
            {tr('All books')}
          </Link>
        )}
      </div>
      <ul className="-mx-4 flex snap-x gap-4 overflow-x-auto px-4 pb-2">
        {books.map((b) => (
          <li key={b.id} className="w-28 shrink-0 snap-start scroll-ml-4 sm:w-32 xl:w-36">
            <Link to={`/books?book=${b.id}`} className="group block rounded-control outline-offset-4">
              <Cover book={b} />
              <span className="mt-2 line-clamp-2 text-read font-medium group-hover:text-accent">{b.title}</span>
              <span className="line-clamp-1 text-side text-faint">{b.authors.map((a) => a.name).join(', ')}</span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  )
}
