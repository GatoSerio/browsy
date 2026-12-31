import { useEffect, useRef, useState } from 'react'
import { Pause, Play, SkipBack, SkipForward, Volume2, X } from 'lucide-react'
import { setThere, tell, usePlayers, type Tell } from '../lib/players'
import { clock } from '../lib/subtitles'
import { PlayersButton } from './PlayersDialog'
import Artwork from './Artwork'
import { IconButton, cx, errorText, useToast } from './ui'
import { tr } from '../lib/i18n'

// What plays on another device, in the place of what plays here.
export default function ThereBar({ there }: { there: { id: string; name: string } }) {
  const q = usePlayers(true)
  const toast = useToast()
  const p = q.data?.find((x) => x.id === there.id)
  const [now, setNow] = useState(Date.now())
  const [drag, setDrag] = useState<{ what: 'to' | 'volume'; v: number } | null>(null)
  useEffect(() => {
    if (!p?.playing) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [p?.playing])
  const seconds = p ? Math.min((p.seconds ?? 0) + (p.playing ? Math.max(0, now - q.dataUpdatedAt) / 1000 : 0), p.length || Infinity) : 0
  const at = drag?.what === 'to' ? drag.v : seconds
  const run = async (what: Tell) => {
    try {
      await tell(there.id, what)
    } catch (e) {
      toast(`${there.name}: ${errorText(e)}`, 'error')
    }
  }
  // It stays where it was put until that is done there.
  const later = useRef<ReturnType<typeof setTimeout>>(undefined)
  const drop = async () => {
    clearTimeout(later.current)
    if (!drag) return
    await run(drag.what === 'to' ? { do: 'seek', to: drag.v } : { do: 'volume', volume: drag.v })
    setDrag((d) => (d === drag ? null : d))
  }
  const last = useRef(drop)
  last.current = drop
  const keys = () => {
    clearTimeout(later.current)
    later.current = setTimeout(() => void last.current(), 300) // several presses are one
  }
  const slider = { onPointerUp: drop, onPointerCancel: drop, onKeyUp: keys, onBlur: drop }
  const round = 'press shrink-0 rounded-full p-2 text-soft hover:bg-lift disabled:opacity-40'
  const has = !!p?.title
  return (
    <section aria-label={tr('Player on {name}', { name: there.name })} className="flex w-full min-w-0 flex-1 items-center gap-1 sm:gap-2">
      <span aria-hidden className="dock-line origin-left bg-accent lg:hidden" style={{ transform: `scaleX(${p?.length ? Math.min(1, at / p.length) : 0})` }} />
      <div className="flex min-w-0 flex-1 items-center gap-3 p-1 lg:max-w-xs lg:grow-0 lg:basis-1/4">
        <Artwork src={p?.cover} className="h-11 w-11 shrink-0 rounded-mark" />
        <span className="min-w-0 flex-1" aria-live="polite">
          <span className="block truncate text-read font-medium">{has ? p!.title : p ? tr('Nothing plays yet') : q.isLoading ? tr('Loading…') : tr('Browsy isn’t open there')}</span>
          <span className="block truncate text-side text-accent">{tr('On {name}', { name: p?.name ?? there.name })}{p?.blocked && ` · ${tr('wants a press there')}`}</span>
        </span>
      </div>
      <span className="flex items-center gap-1 lg:mx-auto">
        <button aria-label={tr('Previous song')} title={tr('Previous')} disabled={!has} className={cx(round, 'max-sm:hidden')} onClick={() => run({ do: 'back' })}>
          <SkipBack className="h-6 w-6" />
        </button>
        <button aria-label={p?.playing ? tr('Pause') : tr('Play')} title={p?.playing ? tr('Pause') : tr('Play')} disabled={!has} onClick={() => run({ do: p?.playing ? 'pause' : 'resume' })} className="press shrink-0 rounded-full bg-ink p-2.5 text-ground hover:bg-soft disabled:opacity-40">
          {p?.playing ? <Pause className="h-5 w-5 fill-current" /> : <Play className="h-5 w-5 fill-current" />}
        </button>
        <button aria-label={tr('Next song')} title={tr('Next')} disabled={!has} className={round} onClick={() => run({ do: 'skip' })}>
          <SkipForward className="h-6 w-6" />
        </button>
      </span>
      <span className="flex max-w-xl flex-1 items-center gap-3 text-side text-faint tabular-nums max-lg:hidden">
        <span className="w-10 text-right">{clock(at)}</span>
        <input type="range" aria-label={tr('Position')} min={0} max={Math.max(1, Math.floor(p?.length ?? 0))} value={Math.floor(at)} disabled={!has || !p?.length} onChange={(e) => setDrag({ what: 'to', v: +e.target.value })} {...slider} className="h-6 min-w-0 flex-1 cursor-pointer accent-accent" />
        <span className="w-10">{clock(p?.length ?? 0)}</span>
      </span>
      {p && !p.noVolume && (
        <span className="flex items-center gap-1 max-md:hidden">
          <Volume2 aria-hidden className="h-5 w-5 text-soft" />
          <input type="range" aria-label={tr('Volume')} min={0} max={1} step={0.02} value={drag?.what === 'volume' ? drag.v : p.volume} onChange={(e) => setDrag({ what: 'volume', v: +e.target.value })} {...slider} className="w-20 cursor-pointer accent-accent" />
        </span>
      )}
      <PlayersButton />
      <IconButton label={tr('Leave it playing there, and choose for this device again')} title={tr('Close')} onClick={() => setThere(null)}>
        <X className="h-5 w-5" />
      </IconButton>
    </section>
  )
}
