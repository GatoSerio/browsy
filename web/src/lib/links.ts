import { formatBytes, formatDate, formatShortDate } from './format'

// Wording about links (share links, upload requests): when they end, and
// how they have been used.

const times = (n: number) => (n === 1 ? 'once' : n === 2 ? 'twice' : `${n.toLocaleString()} times`)

// "Ends in 3 days (14 Dec)", "Ends today", "Ended 2 Dec", "No end date".
export function expiryText(expiresAt?: string, expired?: boolean): string {
  if (!expiresAt) return 'No end date'
  if (expired) return `Ended ${formatShortDate(expiresAt)}`
  const days = Math.ceil((new Date(expiresAt).getTime() - Date.now()) / 86_400_000)
  if (days <= 1) return `Ends ${new Date(expiresAt).toDateString() === new Date().toDateString() ? 'today' : 'tomorrow'}, ${formatDate(expiresAt)}`
  return `Ends in ${days} days (${formatShortDate(expiresAt)})`
}

// "Opened 4 times · Downloaded twice, last on 3 Dec 2026 14:02" or "Not opened yet".
export function shareUseText(s: { views: number; downloads: number; lastDownloadAt?: string; lastViewAt?: string }): string {
  const parts: string[] = []
  if (s.views) parts.push(`Opened ${times(s.views)}`)
  if (s.downloads) parts.push(`Downloaded ${times(s.downloads)}${s.lastDownloadAt ? `, last on ${formatDate(s.lastDownloadAt)}` : ''}`)
  else if (s.views && s.lastViewAt) parts.push(`last opened ${formatDate(s.lastViewAt)}`)
  return parts.length ? parts.join(' · ') : 'Not opened yet'
}

// "3 files (12 MB) uploaded, last on …" or "Nothing uploaded yet".
export function requestUseText(r: { files: number; bytes: number; lastUploadAt?: string }): string {
  if (!r.files) return 'Nothing uploaded yet'
  return `${r.files.toLocaleString()} file${r.files === 1 ? '' : 's'} (${formatBytes(r.bytes)}) uploaded${r.lastUploadAt ? `, last on ${formatDate(r.lastUploadAt)}` : ''}`
}
