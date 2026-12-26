import { useQuery } from '@tanstack/react-query'
import { sharingApi, type ItemTags, type LabelColor } from '../api'

// Colour labels, in the order they are offered.
export const LABELS: { color: LabelColor; name: string; dot: string; ring: string }[] = [
  { color: 'red', name: 'Red', dot: 'bg-red-500', ring: 'ring-red-400' },
  { color: 'orange', name: 'Orange', dot: 'bg-orange-500', ring: 'ring-orange-400' },
  { color: 'yellow', name: 'Yellow', dot: 'bg-yellow-400', ring: 'ring-yellow-300' },
  { color: 'green', name: 'Green', dot: 'bg-emerald-500', ring: 'ring-emerald-400' },
  { color: 'blue', name: 'Blue', dot: 'bg-sky-500', ring: 'ring-sky-400' },
  { color: 'purple', name: 'Purple', dot: 'bg-violet-500', ring: 'ring-violet-400' },
  { color: 'gray', name: 'Gray', dot: 'bg-slate-400', ring: 'ring-slate-300' },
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
