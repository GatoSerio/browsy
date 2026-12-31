import { useState } from 'react'
import { BookOpen, LibraryBig } from 'lucide-react'
import { Link } from 'react-router'
import type { SuggestedItem } from '../../api'
import { IconButton } from '../../components/ui'
import BookDialog from './BookDialog'
import { tr } from '../../lib/i18n'

// The book a suggestion is about: its cover, and to read it. For a name,
// the books found by it.
export default function Check({ kind, item }: { kind: string; item: SuggestedItem }) {
  const [open, setOpen] = useState(false)
  if (kind === 'name') {
    const [{ from, to }] = item.changes
    return (
      <Link to={`/books?${new URLSearchParams({ q: item.state === 'done' ? to : from.split('; ')[0] })}`} aria-label={tr('Show its books')} title={tr('Show its books')} className="press inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:bg-lift">
        <LibraryBig className="h-5 w-5" />
      </Link>
    )
  }
  return (
    <>
      <IconButton label={tr('Open {title}', { title: item.name })} onClick={() => setOpen(true)}>
        <BookOpen className="h-5 w-5" />
      </IconButton>
      {open && <BookDialog id={Number(item.key)} onClose={() => setOpen(false)} />}
    </>
  )
}
