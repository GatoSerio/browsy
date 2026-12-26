import { useQuery } from '@tanstack/react-query'
import type { Track } from '../lib/player'
import type { VisualKind } from '../lib/visual'
import Artwork from './Artwork'
import { Visual } from './Visual'
import { cx } from './ui'

// What the page of a song, its full screen and the small player share.

export function useWords(t: Track | undefined) {
  const q = useQuery({ queryKey: ['player', 'lyrics', t?.key], queryFn: () => t!.lyrics!(), enabled: !!t?.lyrics, staleTime: 5 * 60_000 })
  const lines = q.data ?? []
  const synced = lines.some((l) => l.time > 0) ? lines : undefined
  return { loading: q.isLoading, any: lines.length > 0, synced, plain: synced ? undefined : lines.map((l) => l.text).join('\n') }
}

// The picture; with a ring it is round, and the ring stays in its square.
export function CoverArt({ src, visual, className }: { src?: string; visual: VisualKind; className?: string }) {
  const ring = visual === 'ring'
  return (
    <div data-cover className={cx('relative aspect-square', className)}>
      {ring && <Visual kind="ring" hole={0.74} className="absolute inset-0 h-full w-full" />}
      <Artwork src={src} className={ring ? 'absolute inset-[13%] rounded-full shadow-2xl' : 'h-full w-full rounded-xl shadow-2xl'} />
    </div>
  )
}
