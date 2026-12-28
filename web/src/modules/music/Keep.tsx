import { CircleArrowDown, CircleCheckBig } from 'lucide-react'
import { IconButton, MenuItem, useDialogs } from '../../components/ui'
import type { Song } from './api'
import { SINGLES, canKeep, keep, letGo, useKept, type KeptSet } from './device'
import { useRun } from './hearts'
import { tr } from '../../lib/i18n'

const no = () => new Error(tr('To keep music here, open Browsy over HTTPS in a browser that isn’t in private mode.'))

// Keeps an album or a playlist on this device, or takes it off.
export function KeepButton({ set, songs }: { set: Omit<KeptSet, 'songs'>; songs: Song[] }) {
  const k = useKept()
  const run = useRun()
  const dialogs = useDialogs()
  const kept = k.sets.find((x) => x.id === set.id)
  if (!kept)
    return (
      <IconButton label={tr('Keep on this device')} disabled={!songs.length || !k.ready} onClick={() => run(async () => (canKeep ? keep(set, songs) : Promise.reject(no())), tr('It will play without a connection once all of it is here'))}>
        <CircleArrowDown className="h-5 w-5" />
      </IconButton>
    )
  const n = kept.songs.filter((id) => k.songs.get(id)?.size).length
  const all = n === kept.songs.length
  return (
    <IconButton
      label={all ? tr('On this device') : tr('On this device: {n} of {total} songs', { n, total: kept.songs.length })}
      className={all ? 'text-accent!' : 'relative text-accent!'}
      onClick={async () => {
        if (await dialogs.confirm({ title: tr('Take “{name}” off this device?', { name: set.name }), message: tr('It stays in Browsy, and plays with a connection.'), confirm: tr('Take off') })) run(() => letGo(set.id))
      }}
    >
      {all ? (
        <CircleCheckBig className="h-5 w-5" />
      ) : (
        <>
          <svg viewBox="0 0 36 36" aria-hidden className="absolute inset-1.5 -rotate-90">
            <circle cx="18" cy="18" r="16" fill="none" strokeWidth="3" className="stroke-lift" />
            <circle cx="18" cy="18" r="16" fill="none" strokeWidth="3" pathLength={100} strokeDasharray={`${(100 * n) / kept.songs.length} 100`} className="stroke-accent" />
          </svg>
          <CircleArrowDown className="h-4 w-4" />
        </>
      )}
    </IconButton>
  )
}

const singles = { id: SINGLES, kind: 'songs', name: '' } as const
export function useKeepSongs() {
  const run = useRun()
  return (songs: Song[]) => run(async () => (canKeep ? keep(singles, songs) : Promise.reject(no())), tr('It will play without a connection once all of it is here'))
}
export function KeepItem({ song, onDone }: { song: Song; onDone: () => void }) {
  const k = useKept()
  const run = useRun()
  const add = useKeepSongs()
  const single = k.sets.some((s) => s.id === SINGLES && s.songs.includes(song.id))
  if (!single && k.songs.has(song.id)) return null // with its album or playlist
  return (
    <MenuItem icon={single ? <CircleCheckBig className="h-4 w-4" /> : <CircleArrowDown className="h-4 w-4" />} onClick={() => (onDone(), single ? run(() => letGo(SINGLES, song.id)) : add([song]))}>
      {single ? tr('Take off this device') : tr('Keep on this device')}
    </MenuItem>
  )
}
export function KeptMark({ id }: { id: string }) {
  return useKept().songs.get(id)?.size ? <CircleArrowDown className="h-3.5 w-3.5 shrink-0 text-accent" aria-label={tr('On this device')} /> : null
}
