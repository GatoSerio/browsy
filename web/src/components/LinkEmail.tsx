import { useQuery } from '@tanstack/react-query'
import { Mail } from 'lucide-react'
import { sharingApi } from '../api'
import { tr, trServer } from '../lib/i18n'

// "Email me when files arrive": offered only when email can reach the person.
export function useLinkEmail() {
  return useQuery({ queryKey: ['link-email'], queryFn: sharingApi.linkEmail, staleTime: 60_000 })
}

// The checkbox for emails about a link, or why there is none.
export function EmailOption({ checked, onChange, what }: { checked: boolean; onChange: (v: boolean) => void; what: string }) {
  const email = useLinkEmail()
  if (!email.data) return null
  return email.data.canEmail ? (
    <label className="flex items-start gap-2 text-read">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span>
        {what}
        <span className="block text-side text-faint">{tr('At most one email an hour for this link.')}</span>
      </span>
    </label>
  ) : (
    <p className="flex items-center gap-2 text-side text-faint">
      <Mail className="h-3.5 w-3.5 shrink-0" /> {tr('Emails about links: {reason}.', { reason: trServer(email.data.reason) })}
    </p>
  )
}

