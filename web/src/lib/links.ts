import { formatBytes, formatDate, formatShortDate } from './format'
import { locale, tr, trn } from './i18n'

// Wording about links (share links, upload requests): when they end, and
// how they have been used.

const times = (n: number) => (n === 1 ? tr('once') : n === 2 ? tr('twice') : tr('{n} times', { n: n.toLocaleString(locale) }))

// "Ends in 3 days (14 Dec)", "Ends today", "Ended 2 Dec", "No end date".
export function expiryText(expiresAt?: string, expired?: boolean): string {
  if (!expiresAt) return tr('No end date')
  if (expired) return tr('Ended {date}', { date: formatShortDate(expiresAt) })
  const days = Math.ceil((new Date(expiresAt).getTime() - Date.now()) / 86_400_000)
  if (days <= 1) return new Date(expiresAt).toDateString() === new Date().toDateString() ? tr('Ends today, {date}', { date: formatDate(expiresAt) }) : tr('Ends tomorrow, {date}', { date: formatDate(expiresAt) })
  return tr('Ends in {days} days ({date})', { days, date: formatShortDate(expiresAt) })
}

// "Opened 4 times · Downloaded twice, last on 3 Dec 2026 14:02" or "Not opened yet".
export function shareUseText(s: { views: number; downloads: number; lastDownloadAt?: string; lastViewAt?: string }): string {
  const parts: string[] = []
  if (s.views) parts.push(tr('Opened {views}', { views: times(s.views) }))
  if (s.downloads) parts.push(tr('Downloaded {downloads}{x}', { downloads: times(s.downloads), x: s.lastDownloadAt ? tr(', last on {date}', { date: formatDate(s.lastDownloadAt) }) : '' }))
  else if (s.views && s.lastViewAt) parts.push(tr('last opened {date}', { date: formatDate(s.lastViewAt) }))
  return parts.length ? parts.join(' · ') : tr('Not opened yet')
}

// "3 files (12 MB) uploaded, last on …" or "Nothing uploaded yet".
export function requestUseText(r: { files: number; bytes: number; lastUploadAt?: string }): string {
  if (!r.files) return tr('Nothing uploaded yet')
  return trn(r.files, '{n} file ({size}) uploaded{x}', '{n} files ({size}) uploaded{x}', { size: formatBytes(r.bytes), x: r.lastUploadAt ? tr(', last on {date}', { date: formatDate(r.lastUploadAt) }) : '' })
}
