import { Link, useLocation } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { FolderSearch } from 'lucide-react'
import { sharingApi, type SavedSearch } from '../api'

// Saved searches, shown as smart folders: each opens the search page with
// its filters, listing what matches now.

export const savedUrl = (s: SavedSearch) => `/search?${new URLSearchParams({ ...s.params, saved: String(s.id) })}`

export function useSavedSearches() {
  return useQuery({ queryKey: ['saved-searches'], queryFn: sharingApi.savedSearches, staleTime: 60_000 })
}

export function SidebarSmartFolders({ linkClass }: { linkClass: (a: { isActive: boolean }) => string }) {
  const saved = useSavedSearches()
  const loc = useLocation()
  const open = loc.pathname === '/search' ? new URLSearchParams(loc.search).get('saved') : null
  if (!saved.data?.length) return null
  return (
    <>
      <div className="mt-3 mb-1 px-3 text-xs font-medium uppercase tracking-wide text-slate-500">Smart folders</div>
      {saved.data.map((s) => (
        <Link key={s.id} to={savedUrl(s)} className={linkClass({ isActive: open === String(s.id) })} title={s.name}>
          <FolderSearch className="h-4 w-4 text-sky-400" />
          <span className="min-w-0 flex-1 truncate">{s.name}</span>
        </Link>
      ))}
    </>
  )
}

export function HomeSmartFolders({ Section }: { Section: (p: { title: string; children: React.ReactNode }) => React.ReactNode }) {
  const saved = useSavedSearches()
  if (!saved.data?.length) return null
  return (
    <Section title="Smart folders">
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
        {saved.data.map((s) => (
          <li key={s.id}>
            <Link to={savedUrl(s)} className="flex items-center gap-3 rounded-xl border border-slate-800 bg-slate-900 p-3 hover:border-slate-600">
              <FolderSearch className="h-5 w-5 shrink-0 text-sky-400" />
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium">{s.name}</span>
                <span className="block truncate text-xs text-slate-400">Saved search</span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </Section>
  )
}
