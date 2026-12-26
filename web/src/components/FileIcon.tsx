import { File, FileArchive, FileAudio, FileImage, FileSpreadsheet, FileText, FileVideo, Folder } from 'lucide-react'
import type { Kind } from '../lib/format'

const map = {
  folder: [Folder, 'text-sky-400'],
  image: [FileImage, 'text-emerald-400'],
  video: [FileVideo, 'text-violet-400'],
  audio: [FileAudio, 'text-pink-400'],
  pdf: [FileText, 'text-red-400'],
  text: [FileText, 'text-slate-300'],
  document: [FileSpreadsheet, 'text-blue-400'],
  archive: [FileArchive, 'text-amber-400'],
  other: [File, 'text-slate-400'],
} as const

export default function FileIcon({ kind, className = 'h-7 w-7' }: { kind: Kind; className?: string }) {
  const [Icon, color] = map[kind]
  return <Icon className={`${className} shrink-0 ${color}`} strokeWidth={1.5} />
}
