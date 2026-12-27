import { File, FileArchive, FileAudio, FileImage, FileSpreadsheet, FileText, FileVideo, Folder } from 'lucide-react'
import type { Kind } from '../lib/format'

const map = {
  folder: [Folder, 'text-accent'],
  image: [FileImage, 'text-good'],
  video: [FileVideo, 'text-violet-400'],
  audio: [FileAudio, 'text-pink-400'],
  pdf: [FileText, 'text-bad'],
  text: [FileText, 'text-soft'],
  document: [FileSpreadsheet, 'text-blue-400'],
  archive: [FileArchive, 'text-warn'],
  other: [File, 'text-faint'],
} as const

export default function FileIcon({ kind, className = 'h-7 w-7' }: { kind: Kind; className?: string }) {
  const [Icon, color] = map[kind]
  return <Icon className={`${className} shrink-0 ${color}`} strokeWidth={1.5} />
}
