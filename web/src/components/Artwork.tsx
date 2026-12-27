import { useEffect, useState } from 'react'
import { Music } from 'lucide-react'
import { cx } from './ui'

// The picture of an album or a song, or a note where there is none. `fly`
// names whose it is, where it travels to its page (lib/move.ts).
export default function Artwork({ src, className, lazy, fly }: { src?: string; className?: string; lazy?: boolean; fly?: string }) {
  const [bad, setBad] = useState(false)
  useEffect(() => setBad(false), [src])
  return (
    <span data-fly={fly} className={cx('flex items-center justify-center overflow-hidden bg-lift text-faint', className)}>
      {src && !bad ? <img key={src} src={src} alt="" loading={lazy ? 'lazy' : undefined} decoding="async" className="h-full w-full object-cover" onError={() => setBad(true)} /> : <Music className="h-2/5 w-2/5" />}
    </span>
  )
}
