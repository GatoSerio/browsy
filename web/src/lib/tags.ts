import { useQuery } from '@tanstack/react-query'
import { sharingApi, type ItemTags, type LabelColor } from '../api'
import { tr } from './i18n'

// Colour labels, in the order they are offered.
export const LABELS: { color: LabelColor; name: string; dot: string; ring: string }[] = [
  { color: 'red', name: tr('Red'), dot: 'bg-red-500', ring: 'ring-red-400' },
  { color: 'orange', name: tr('Orange'), dot: 'bg-orange-500', ring: 'ring-orange-400' },
  { color: 'yellow', name: tr('Yellow'), dot: 'bg-yellow-400', ring: 'ring-yellow-300' },
  { color: 'green', name: tr('Green'), dot: 'bg-emerald-500', ring: 'ring-emerald-400' },
  { color: 'blue', name: tr('Blue'), dot: 'bg-blue-500', ring: 'ring-blue-400' },
  { color: 'purple', name: tr('Purple'), dot: 'bg-violet-500', ring: 'ring-violet-400' },
  { color: 'gray', name: tr('Gray'), dot: 'bg-gray-400', ring: 'ring-gray-300' },
]

export const labelDot = (c?: string) => LABELS.find((l) => l.color === c)?.dot

// The person's tags and labels on a folder's items, by name.
export function useFolderTags(disk: string, dir: string) {
  const q = useQuery({ queryKey: ['tags', 'folder', disk, dir], queryFn: () => sharingApi.folderTags(disk, dir), staleTime: 30_000 })
  return (name: string): ItemTags | undefined => q.data?.[name]
}

// Splits what was typed into tags: commas or new lines between them.
export function parseTags(text: string): string[] {
  return text
    .split(/[,\n]/)
    .map((t) => t.trim().replace(/^#+/, ''))
    .filter(Boolean)
}
