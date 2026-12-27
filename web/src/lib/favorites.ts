import { useCallback, useMemo } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { api, type PlaceItem } from '../api'
import { errorText, useToast } from '../components/ui'
import { tr } from './i18n'

const key = (disk: string, path: string) => `${disk}/${path}`

// The user's favorites, shared by the sidebar, home page and file menus.
export function useFavorites() {
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['favorites'], queryFn: api.favorites, staleTime: 60_000 })
  const set = useMemo(() => new Set((q.data ?? []).map((f) => key(f.disk, f.path))), [q.data])
  const isFavorite = useCallback((disk: string, path: string) => set.has(key(disk, path)), [set])
  const toggle = useCallback(
    async (disk: string, path: string, name: string, isDir: boolean) => {
      const on = !set.has(key(disk, path))
      // Show the change at once; the server's list replaces it.
      qc.setQueryData<PlaceItem[]>(['favorites'], (old = []) =>
        on
          ? [{ disk, path, name, isDir, size: 0, mtime: new Date().toISOString(), at: new Date().toISOString() }, ...old]
          : old.filter((f) => key(f.disk, f.path) !== key(disk, path)),
      )
      try {
        await api.setFavorite(disk, path, on)
        toast(on ? tr('Added {name} to favorites', { name }) : tr('Removed {name} from favorites', { name }))
      } catch (e) {
        toast(errorText(e), 'error')
      }
      qc.invalidateQueries({ queryKey: ['favorites'] })
    },
    [set, qc, toast],
  )
  return { favorites: q.data ?? [], isFavorite, toggle }
}
