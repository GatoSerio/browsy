import { ContactRound } from 'lucide-react'
import type { SuggestedItem } from '../api'
import { tr } from '../lib/i18n'
import { CheckLink } from './CheckEvent'

// The contact a suggestion is about, or the first of those to merge.
export default function CheckContact({ item }: { item: SuggestedItem }) {
  return (
    <CheckLink to={`/contacts?card=${encodeURIComponent(item.key.split(' + ')[0])}`} label={tr('Open the contact')}>
      <ContactRound className="h-6 w-6" />
    </CheckLink>
  )
}
