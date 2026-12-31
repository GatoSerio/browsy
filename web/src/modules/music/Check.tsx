import { useState } from 'react'
import { Info, Pause, Play } from 'lucide-react'
import type { SuggestedItem } from '../../api'
import { IconButton } from '../../components/ui'
import { playerState, toggle, usePlayer } from '../../lib/player'
import SongInfo from './SongInfo'
import { musicApi } from './api'
import { playSongs, useRun } from './parts'
import { tr } from '../../lib/i18n'

// The song a suggestion is about, or those with a name to be changed.
export default function Check({ kind, item }: { kind: string; item: SuggestedItem }) {
  const [info, setInfo] = useState(false)
  const run = useRun()
  const s = usePlayer()
  const id = `suggested:${item.id}`
  const here = s.source?.id === `music:${id}`
  const on = here && s.playing
  const play = () =>
    run(async () => {
      if (here && playerState().tracks.length) return toggle()
      const [{ field, from, to }] = item.changes
      const songs = kind === 'name' ? await musicApi.findSongs({ named: field, name: item.state === 'done' ? to : from.split('; '), sort: 'random' }) : [(await musicApi.everything(item.key)).song]
      playSongs(id, songs)
    })
  return (
    <>
      <IconButton label={on ? tr('Pause') : tr('Play {title}', { title: item.name })} onClick={play}>
        {on ? <Pause className="h-5 w-5 text-accent" /> : <Play className="h-5 w-5" />}
      </IconButton>
      {kind !== 'name' && (
        <IconButton label={tr('All about this file')} onClick={() => setInfo(true)}>
          <Info className="h-5 w-5" />
        </IconButton>
      )}
      {info && <SongInfo id={item.key} onClose={() => setInfo(false)} />}
    </>
  )
}
