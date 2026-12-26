import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api'
import PageHeader from '../components/PageHeader'
import Markdown from '../components/Markdown'
import { latest, markSeen, unseen } from '../lib/changelog'
import { releases } from '../lib/releases'
import { cx } from '../components/ui'

function formatDay(d: string) {
  const t = Date.parse(d + 'T12:00:00')
  return isNaN(t) ? d : new Date(t).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' })
}

export default function WhatsNew() {
  const server = useQuery({ queryKey: ['version'], queryFn: api.version, staleTime: 60_000 })
  // Releases that are new to this browser: worked out once, before marking them seen.
  const [fresh] = useState(() => new Set(unseen()))
  useEffect(() => markSeen(), [])

  return (
    <div>
      <PageHeader title="What’s new" />
      <div className="mx-auto max-w-2xl space-y-4 p-4 xl:max-w-none xl:px-6 xl:columns-2 xl:gap-4 xl:space-y-0 2xl:columns-3 xl:[&>*]:mb-4 xl:[&>*]:break-inside-avoid">
        <p className="text-sm text-slate-400 xl:[column-span:all]">
          You’re using Browsy <span className="font-medium text-slate-100">{server.data?.version ?? latest}</span>.
        </p>
        {releases.map((r) => (
          <section key={r.version} className={cx('rounded-xl border bg-slate-900 p-4', fresh.has(r.version) ? 'border-sky-700' : 'border-slate-800')}>
            <header className="mb-2 flex flex-wrap items-baseline gap-2">
              <h2 className="text-lg font-semibold">{r.version}</h2>
              {fresh.has(r.version) && <span className="rounded bg-sky-600 px-2 py-0.5 text-xs font-medium text-white">New</span>}
              <span className="flex-1" />
              {r.date && <time className="text-xs text-slate-500">{formatDay(r.date)}</time>}
            </header>
            <Markdown text={r.notes} className="text-sm" />
          </section>
        ))}
      </div>
    </div>
  )
}
