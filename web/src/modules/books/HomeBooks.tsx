import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { cx } from '../../components/ui'
import { booksApi, currentFile, leftOf, type Book } from './api'
import { Cover } from './Cover'

// On Browsy's first page: what you are in the middle of, and what is new.
export default function HomeBooks() {
  const home = useQuery({ queryKey: ['books', 'home'], queryFn: booksApi.home })
  if (!home.data) return null
  return (
    <div className="xl:flex xl:gap-10">
      <Row title="Continue" books={home.data.reading} resume />
      <Row title="Next in your series" books={home.data.next} />
      <Row title="New books" books={home.data.added} />
    </div>
  )
}

function Row({ title, books, resume }: { title: string; books: Book[]; resume?: boolean }) {
  if (!books.length) return null
  return (
    <section className={cx('mb-6 min-w-0', resume ? 'xl:max-w-1/2 xl:shrink-0' : 'xl:flex-1')} aria-label={title}>
      <div className="mb-3 flex items-baseline justify-between">
        <h2 className="text-read font-medium tracking-wide text-faint uppercase">{title}</h2>
        {title === 'New books' && (
          <Link to="/books?sort=added" className="text-read text-accent hover:underline">
            All books
          </Link>
        )}
      </div>
      <ul className="-mx-4 flex snap-x gap-4 overflow-x-auto px-4 pb-2">
        {books.map((b) => {
          const f = currentFile(b)
          return (
            <li key={b.id} className="w-28 shrink-0 snap-start scroll-ml-4 sm:w-32 xl:w-36">
              <Link to={`/books?book=${b.id}${resume ? '&go=1' : ''}`} className="group block rounded-control outline-offset-4">
                <Cover book={b} />
                <span className="mt-2 line-clamp-2 text-read font-medium group-hover:text-accent">{b.title}</span>
                <span className="line-clamp-1 text-side text-faint">{resume && f ? leftOf(f) : b.authors.map((a) => a.name).join(', ')}</span>
              </Link>
            </li>
          )
        })}
      </ul>
    </section>
  )
}
