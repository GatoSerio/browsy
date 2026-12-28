import { Heart } from 'lucide-react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { cx, errorText, useToast } from '../../components/ui'
import type { Source } from '../../lib/player'
import { idOf } from './api'
import { report, star, starred } from './device'
import { tr } from '../../lib/i18n'

export function useRun() {
  const toast = useToast()
  return async (f: () => Promise<unknown>, done?: string) => {
    try {
      await f()
      if (done) toast(done)
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
}

// The things marked as favourites, asked for once for the whole page. Also
// without a connection (device.ts).
export function useStarred() {
  return useQuery({ queryKey: ['music', 'starred'], queryFn: starred, staleTime: 60_000, networkMode: 'always' })
}
export function useStar(id: string): [boolean, () => void] {
  const all = useStarred().data
  const qc = useQueryClient()
  const run = useRun()
  const on = !!all && [...all.songs, ...all.albums, ...all.artists].some((x) => x.id === id)
  return [
    on,
    () =>
      run(async () => {
        await star(id, !on)
        await qc.invalidateQueries({ queryKey: ['music', 'starred'] })
      }),
  ]
}
export function Star({ id, className }: { id: string; className?: string }) {
  const [on, turn] = useStar(id)
  return (
    <button aria-label={tr('Favourite')} title={on ? tr('Take out of favourites') : tr('Add to favourites')} aria-pressed={on} data-favourite className={cx('shrink-0 rounded-full p-2 hover:bg-lift', on ? 'text-rose-400' : 'text-faint', className)} onClick={turn}>
      <Heart className={cx('h-4 w-4', on && 'fill-current')} />
    </button>
  )
}

// A list that needs nothing of the server.
export const plainSource = (id: string): Source => ({ id: `music:${id}`, report, actions: (t) => <Star id={idOf(t)} /> })
