import { useState } from 'react'
import { BookOpen } from 'lucide-react'
import type { SuggestedItem } from '../../api'
import { IconButton } from '../../components/ui'
import BookDialog from './BookDialog'
import { tr } from '../../lib/i18n'

// The book a suggestion is about: its cover, and to read it.
export default function Check({ item }: { item: SuggestedItem }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <IconButton label={tr('Open {title}', { title: item.name })} onClick={() => setOpen(true)}>
        <BookOpen className="h-5 w-5" />
      </IconButton>
      {open && <BookDialog id={Number(item.key)} onClose={() => setOpen(false)} />}
    </>
  )
}
