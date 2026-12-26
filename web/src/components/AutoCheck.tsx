import { useEffect, useRef } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { api, type AutoCheckKind } from '../api'
import { formatDate } from '../lib/format'
import { errorText, useToast } from './ui'

// AutoCheck shows whether the results of a scan are kept up to date as files
// change, with a switch to turn that off. Nothing shows before the first scan.
// lastScan changes whenever a scan someone started begins or ends.
export default function AutoCheck({ kind, lastScan }: { kind: AutoCheckKind; lastScan?: string }) {
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({
    queryKey: ['autocheck', kind],
    queryFn: () => api.autoCheck(kind),
    refetchInterval: (query) => (query.state.data?.running ? 5000 : 30000),
  })
  const info = q.data

  useEffect(() => {
    qc.invalidateQueries({ queryKey: ['autocheck', kind] })
  }, [lastScan, kind, qc])

  // A finished check changes the results: show them.
  const seen = useRef<string | undefined>(undefined)
  useEffect(() => {
    const at = info?.checkedAt
    if (seen.current !== undefined && at !== seen.current) qc.invalidateQueries({ queryKey: [kind] })
    seen.current = at ?? ''
  }, [info?.checkedAt, kind, qc])

  if (!info) return null
  const toggle = async (enabled: boolean) => {
    try {
      qc.setQueryData(['autocheck', kind], await api.setAutoCheck(kind, enabled))
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
  let status = ''
  if (info.enabled) {
    if (info.running) status = 'Checking changed files…'
    else if (info.pending) status = 'Files changed; checking them soon'
    else if (info.checkedAt) status = `Up to date · checked ${formatDate(info.checkedAt)}`
  } else if (info.checkedAt) {
    status = `Last checked ${formatDate(info.checkedAt)}; later changes need a new scan`
  }
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-slate-400">
      <label className="flex cursor-pointer items-center gap-2">
        <input type="checkbox" className="h-4 w-4" checked={info.enabled} onChange={(e) => toggle(e.target.checked)} />
        Keep up to date as files change{info.disks.length > 0 && ` (${info.disks.join(', ')})`}
      </label>
      {status && (
        <span className="flex items-center gap-1">
          {info.running && <RefreshCw className="h-3 w-3 animate-spin" />}
          {status}
        </span>
      )}
    </div>
  )
}
