import { useState } from 'react'
import { ChevronDown, Play, Shuffle, Trash2 } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { AlbumName, ArtistNames } from '../../components/playerParts'
import { Empty } from '../../components/Listing'
import { Button, IconButton, Spinner, cx, useDialogs } from '../../components/ui'
import { count } from '../../lib/counts'
import { formatBytes } from '../../lib/format'
import { useAwake } from '../../lib/awake'
import { nowPlaying, play, usePlayer, type Source } from '../../lib/player'
import { clock } from '../../lib/subtitles'
import { coverUrl, trackOf, type Song } from './api'
import { SINGLES, canKeep, choice, choose, keptBytes, letGo, useKept, type KeptSet } from './device'
import { Star, plainSource, useRun } from './hearts'
import { tr } from '../../lib/i18n'

const LIMITS = [1, 2, 5, 10, 20, 50, 0]
const nameOf = (s: KeptSet) => (s.kind === 'songs' ? tr('Single songs') : s.name)

// What is kept on this device. It is all here, so it shows without a
// connection too (pages/Offline.tsx).
export default function OnDevice({ source = plainSource }: { source?: (id: string) => Source }) {
  const k = useKept()
  const [open, setOpen] = useState('')
  const dialogs = useDialogs()
  const run = useRun()
  const now = nowPlaying(usePlayer())?.key
  if (!k.ready) return <Spinner className="m-8" />
  if (!canKeep) return <Empty>{tr('To keep music here, open Browsy over HTTPS in a browser that isn’t in private mode.')}</Empty>
  const songsOf = (s: KeptSet) => s.songs.map((id) => k.songs.get(id)).filter((x) => x?.size).map((x) => x!.song)
  const sets = [...k.sets].sort((a, b) => Number(a.kind === 'songs') - Number(b.kind === 'songs') || nameOf(a).localeCompare(nameOf(b)))
  const everything = [...new Map(sets.flatMap(songsOf).map((x) => [x.id, x])).values()]
  const start = (id: string, songs: Song[], o: { at?: number; shuffle?: boolean }) => play(songs.map(trackOf), { ...o, source: source(`device:${id}`) })
  const left = [...k.songs.values()].filter((x) => !x.size && !x.refused).length
  const refused = [...k.songs.values()].filter((x) => x.refused).length
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Button variant="primary" disabled={!everything.length} onClick={() => start('all', everything, { shuffle: false })}>
          <Play className="h-4 w-4 fill-current" /> {tr('Play')}
        </Button>
        <Button disabled={!everything.length} onClick={() => start('all', everything, { shuffle: true })}>
          <Shuffle className="h-4 w-4" /> {tr('Shuffle')}
        </Button>
        <Settings bytes={keptBytes(k)} />
      </div>
      <div role="status" className="text-read text-soft">
        {k.busy && (
          <p className="mb-4 flex items-center gap-2">
            <Awake />
            <Spinner /> {tr('Bringing songs here, still to go: {left}. It goes on while Browsy is open.', { left })}
          </p>
        )}
        {!k.busy && left > 0 && (
          <p className="mb-4 text-warn">
            {k.stopped === 'full'
              ? tr('No room in the space you gave for some songs ({left}). Give more, or take something off.', { left })
              : k.stopped === 'room'
                ? tr('This device has no more room for Browsy. Songs left out: {left}.', { left })
                : tr('Songs still to come, when there is a connection: {left}.', { left })}
          </p>
        )}
        {refused > 0 && <p className="mb-4 text-warn">{tr('Songs that couldn’t be brought: {refused}. Browsy tries again the next time it opens.', { refused })}</p>}
      </div>
      {!sets.length && <Empty>{tr('Nothing yet. In an album or a playlist, press “Keep on this device”, and it plays without a connection.')}</Empty>}
      <ul>
        {sets.map((s) => {
          const songs = songsOf(s)
          const shown = open === s.id
          return (
            <li key={s.id} className="border-b border-lift">
              <div className="flex items-center gap-1">
                <button aria-expanded={shown} onClick={() => setOpen(shown ? '' : s.id)} className="flex min-w-0 flex-1 items-center gap-3 rounded-control p-2 text-left hover:bg-raised">
                  <Artwork src={coverUrl(s.cover ?? songs[0]?.coverArt, 256)} className="h-12 w-12 shrink-0 rounded-mark" />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-read font-medium">{nameOf(s)}</span>
                    <span className="block truncate text-side text-faint">{[s.by, songs.length < s.songs.length ? tr('{x} of {n} songs here', { x: songs.length, n: s.songs.length }) : count(songs.length, 'song')].filter(Boolean).join(' · ')}</span>
                  </span>
                  <ChevronDown className={cx('h-4 w-4 shrink-0 text-faint transition-transform', shown && 'rotate-180')} />
                </button>
                <IconButton label={tr('Play {name}', { name: nameOf(s) })} disabled={!songs.length} onClick={() => start(s.id, songs, { shuffle: false })}>
                  <Play className="h-5 w-5" />
                </IconButton>
                <IconButton
                  label={tr('Take {name} off this device', { name: nameOf(s) })}
                  onClick={async () => {
                    if (await dialogs.confirm({ title: tr('Take “{name}” off this device?', { name: nameOf(s) }), message: tr('It stays in Browsy, and plays with a connection.'), confirm: tr('Take off') })) run(() => letGo(s.id))
                  }}
                >
                  <Trash2 className="h-5 w-5" />
                </IconButton>
              </div>
              {shown && (
                <ul className="mb-3 pl-2 sm:pl-15">
                  {songs.map((x, i) => (
                    <li key={x.id} className={cx('relative flex min-h-12 items-center gap-3 rounded-control px-2 hover:bg-raised', now === `music:${x.id}` && 'bg-wash')}>
                      <button aria-label={tr('Play {title}', { title: x.title })} onClick={() => start(s.id, songs, { at: i })} className="absolute inset-0 rounded-control" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-read font-medium">{x.title}</span>
                        <span className="block truncate text-side text-faint">
                          <ArtistNames t={{ artist: x.artist }} />
                          {s.kind !== 'album' && x.album && (
                            <>
                              {' · '}
                              <AlbumName t={{ album: x.album }} />
                            </>
                          )}
                        </span>
                      </span>
                      <span className="text-side text-faint tabular-nums">{clock(x.duration)}</span>
                      <Star id={x.id} className="relative" />
                      {s.id === SINGLES && (
                        <IconButton label={tr('Take {name} off this device', { name: x.title })} className="relative" onClick={() => run(() => letGo(SINGLES, x.id))}>
                          <Trash2 className="h-4 w-4" />
                        </IconButton>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </li>
          )
        })}
      </ul>
    </>
  )
}

// The screen stays on meanwhile: a phone that locks stops it.
function Awake() {
  useAwake()
  return null
}

function Settings({ bytes }: { bytes: number }) {
  const c = choice()
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-read text-soft sm:ml-auto">
      <span>{c.limit ? tr('{used} of {limit} GB', { used: formatBytes(bytes), limit: c.limit }) : formatBytes(bytes)}</span>
      <label className="flex items-center gap-2">
        {tr('Space')}
        <select className="field" value={c.limit} onChange={(e) => choose({ ...c, limit: +e.target.value })}>
          {LIMITS.map((n) => (
            <option key={n} value={n}>
              {n ? tr('{x} GB', { x: n }) : tr('No limit')}
            </option>
          ))}
        </select>
      </label>
      <label className="flex items-center gap-2" title={tr('For what you keep from now on')}>
        {tr('Quality')}
        <select className="field" value={c.whole ? 'whole' : ''} onChange={(e) => choose({ ...c, whole: e.target.value === 'whole' })}>
          <option value="">{tr('MP3, 192 kbps')}</option>
          <option value="whole">{tr('The files as they are')}</option>
        </select>
      </label>
    </div>
  )
}
