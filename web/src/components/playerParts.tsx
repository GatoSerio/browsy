import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import type { Track } from '../lib/player'
import type { VisualKind } from '../lib/visual'
import Artwork from './Artwork'
import { Visual } from './Visual'
import { cx } from './ui'

// What the page of a song, its full screen and the small player share.

export function useWords(t: Track | undefined) {
  const q = useQuery({ queryKey: ['player', 'lyrics', t?.key], queryFn: () => t!.lyrics!(), enabled: !!t?.lyrics, staleTime: 5 * 60_000, networkMode: 'always' })
  const lines = q.data ?? []
  const synced = lines.some((l) => l.time > 0) ? lines : undefined
  return { loading: q.isLoading, any: lines.length > 0, synced, plain: synced ? undefined : lines.map((l) => l.text).join('\n') }
}

const linkCls = 'hover:underline focus-visible:underline'

// Who sings and on what album, each leading to its page, if it has one.
export function ArtistNames({ t, className, onGo }: { t: Pick<Track, 'artist' | 'artists'>; className?: string; onGo?: () => void }) {
  if (!t.artists?.length) return <>{t.artist}</>
  return (
    <>
      {t.artists.map((a, i) => (
        <span key={a.page}>
          {i > 0 && ', '}
          <Link to={a.page} onClick={onGo} className={cx(linkCls, className)}>
            {a.name}
          </Link>
        </span>
      ))}
    </>
  )
}
export function AlbumName({ t, className, onGo }: { t: Pick<Track, 'album' | 'albumPage'>; className?: string; onGo?: () => void }) {
  if (!t.albumPage) return <>{t.album}</>
  return (
    <Link to={t.albumPage} onClick={onGo} className={cx(linkCls, className)}>
      {t.album}
    </Link>
  )
}
// In a row that is itself a button the names are links over it, for a mouse;
// a finger would hit them by accident.
export const overRow = 'relative z-10 py-1 pointer-coarse:pointer-events-none'

// The picture; with a ring it is round, and the ring stays in its square.
export function CoverArt({ src, visual, className }: { src?: string; visual: VisualKind; className?: string }) {
  const ring = visual === 'ring'
  return (
    <div data-cover className={cx('relative aspect-square', className)}>
      {ring && <Visual kind="ring" hole={0.74} className="absolute inset-0 h-full w-full" />}
      <Artwork src={src} fly="playing" className={ring ? 'absolute inset-[13%] rounded-full shadow-2xl' : 'h-full w-full rounded-card shadow-2xl'} />
    </div>
  )
}
