import { useState } from 'react'
import { Play, Trash2 } from 'lucide-react'
import { Empty } from '../../components/Listing'
import { Button, IconButton, Spinner, useDialogs } from '../../components/ui'
import { useAwake } from '../../lib/awake'
import { formatBytes } from '../../lib/format'
import { tr } from '../../lib/i18n'
import { canKeep, keptPicture, letGo, tryAgain, useKept, type KeptFilm } from './device'
import { episodeCode, howLong, titleOf } from './names'
import { Bar } from './parts'

// The films kept on this device. All of it is here, so it shows without a
// connection too (pages/OfflineFilms.tsx).
export default function OnDevice({ onPlay }: { onPlay: (id: string) => void }) {
  const k = useKept()
  const { confirm } = useDialogs()
  if (!k.ready) return <Spinner className="m-8" />
  if (!canKeep) return <Empty>{tr('To keep films here, open Browsy over HTTPS in a browser that isn’t in private mode.')}</Empty>
  const order = (f: KeptFilm) => `${f.item.show ?? f.item.title}\n${String(f.item.season ?? 0).padStart(4, '0')}${String(f.item.episode ?? 0).padStart(5, '0')}`
  const films = [...k.films.values()].sort((a, b) => order(a).localeCompare(order(b)))
  const left = films.filter((f) => !f.done && !f.refused).length
  const seen = films.filter((f) => f.done && f.seen)
  if (!films.length) return <Empty>{tr('Nothing yet. In the page of a film or an episode, press “Keep on this device”, and it plays without a connection.')}</Empty>
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-3 text-read text-soft">
        <span className="flex-1">{formatBytes(films.reduce((n, f) => n + f.got, 0))}</span>
        {seen.length > 0 && (
          <Button
            onClick={async () => {
              if (await confirm({ title: tr('Take what you have seen off this device?'), message: tr('It stays in Browsy, and plays with a connection.'), confirm: tr('Take off') })) await letGo(seen.map((f) => f.id))
            }}
          >
            <Trash2 className="h-4 w-4" /> {tr('Take off what I have seen')}
          </Button>
        )}
      </div>
      <div role="status" className="text-read">
        {k.busy && (
          <p className="mb-4 flex items-center gap-2 text-soft">
            <Awake />
            <Spinner /> {tr('Bringing films here, still to go: {left}. It goes on while Browsy is open.', { left })}
          </p>
        )}
        {!k.busy && left > 0 && (
          <p className="mb-4 flex flex-wrap items-center gap-3 text-warn">
            {k.stopped === 'room' ? tr('This device has no more room for Browsy. Films left out: {left}.', { left }) : tr('Films still to come, when there is a connection: {left}.', { left })}
            {navigator.onLine && (
              <Button small onClick={tryAgain}>
                {tr('Try again')}
              </Button>
            )}
          </p>
        )}
      </div>
      <ul className="divide-y divide-lift">
        {films.map((f) => (
          <Film key={f.id} f={f} busy={k.busy === f.id} onPlay={() => onPlay(f.id)} />
        ))}
      </ul>
    </>
  )
}

function Film({ f, busy, onPlay }: { f: KeptFilm; busy: boolean; onPlay: () => void }) {
  const { item } = f
  const name = [item.show, item.kind === 'Episode' && episodeCode(item), titleOf(item)].filter(Boolean).join(' · ')
  const about = [item.seconds && howLong(item.seconds), f.done ? formatBytes(f.got) : f.whole ? tr('{x} of {n}', { x: formatBytes(f.got), n: formatBytes(item.size!) }) : formatBytes(f.got), f.seen && tr('Seen'), f.refused && tr('It couldn’t be brought. Browsy tries again the next time it opens.')].filter(Boolean)
  const src = keptPicture(item)
  const [bad, setBad] = useState(false)
  return (
    <li className="flex items-center gap-2 py-2">
      <button disabled={!f.done} onClick={onPlay} aria-label={tr('Play {name}', { name })} className="flex min-w-0 flex-1 items-center gap-3 rounded-control p-1 text-left enabled:hover:bg-raised">
        <span className={`relative flex shrink-0 items-center justify-center overflow-hidden rounded-mark bg-raised ${item.kind === 'Episode' ? 'aspect-video w-24' : 'aspect-[2/3] w-12'}`}>
          {src && !bad && <img src={src} alt="" onError={() => setBad(true)} className="absolute inset-0 h-full w-full object-cover" />}
          {f.done && <Play className="relative h-4 w-4 fill-current text-white drop-shadow" />}
          <Bar at={f.done ? (item.seconds ? f.at / item.seconds : 0) : f.whole && item.size ? f.got / item.size : 0} />
        </span>
        <span className="min-w-0 flex-1">
          <span className="block text-read font-medium break-words">{name}</span>
          <span className="flex items-center gap-2 text-side text-faint">
            {busy && <Spinner className="h-3 w-3" />}
            {about.join(' · ')}
          </span>
        </span>
      </button>
      <IconButton label={tr('Take {name} off this device', { name })} onClick={() => letGo([f.id])}>
        <Trash2 className="h-5 w-5" />
      </IconButton>
    </li>
  )
}

// The screen stays on meanwhile: a phone that locks stops it.
function Awake() {
  useAwake()
  return null
}
