import { useQuery } from '@tanstack/react-query'
import { Mail } from 'lucide-react'
import { sharingApi } from '../api'

// "Email me when files arrive": offered only when email can reach the person.
export function useLinkEmail() {
  return useQuery({ queryKey: ['link-email'], queryFn: sharingApi.linkEmail, staleTime: 60_000 })
}

// The checkbox for emails about a link, or why there is none.
export function EmailOption({ checked, onChange, what }: { checked: boolean; onChange: (v: boolean) => void; what: string }) {
  const email = useLinkEmail()
  if (!email.data) return null
  return email.data.canEmail ? (
    <label className="flex items-start gap-2 text-sm">
      <input type="checkbox" className="mt-1" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span>
        {what}
        <span className="block text-xs text-slate-500">At most one email an hour for this link.</span>
      </span>
    </label>
  ) : (
    <p className="flex items-center gap-2 text-xs text-slate-500">
      <Mail className="h-3.5 w-3.5 shrink-0" /> Emails about links: {email.data.reason}.
    </p>
  )
}

