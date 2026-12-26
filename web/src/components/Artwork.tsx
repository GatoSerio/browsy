import { useEffect, useState } from 'react'
import { Music } from 'lucide-react'
import { cx } from './ui'

// The picture of an album or a song, or a note where there is none.
export default function Artwork({ src, className, lazy }: { src?: string; className?: string; lazy?: boolean }) {
  const [bad, setBad] = useState(false)
  useEffect(() => setBad(false), [src])
  return (
    <span className={cx('flex items-center justify-center overflow-hidden bg-slate-800 text-slate-500', className)}>
      {src && !bad ? <img key={src} src={src} alt="" loading={lazy ? 'lazy' : undefined} decoding="async" className="h-full w-full object-cover" onError={() => setBad(true)} /> : <Music className="h-2/5 w-2/5" />}
    </span>
  )
}
