import { Clapperboard, ExternalLink } from 'lucide-react'
import { Link } from 'react-router'
import type { SuggestedItem } from '../../api'
import { tr } from '../../lib/i18n'

const look = 'press inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:bg-lift'

// The film a suggestion is about: its page, to play it, and the one an agent
// says it is.
export default function Check({ item }: { item: SuggestedItem }) {
  const [{ field, to }] = item.changes
  const there = field === 'movie' || field === 'tv' ? /#(\d+)$/.exec(to)?.[1] : undefined
  return (
    <>
      <Link to={`/movies/i/${item.key}`} className={look} aria-label={tr('Open {title}', { title: item.name })} title={tr('Open {title}', { title: item.name })}>
        <Clapperboard className="h-5 w-5" />
      </Link>
      {there && (
        <a href={`https://www.themoviedb.org/${field}/${there}`} target="_blank" rel="noreferrer" className={look} aria-label={tr('See it at The Movie Database')} title={tr('See it at The Movie Database')}>
          <ExternalLink className="h-5 w-5" />
        </a>
      )}
    </>
  )
}
