import { useEffect, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '../../api'
import { nowPlaying, playerState, playerTime, restore, usePlayer } from '../../lib/player'
import { idOf, musicApi, trackOf } from './api'
import { start } from './device'
import { source } from './parts'

const EVERY = 30_000

// Keeps the list that plays on the server, and takes it up here when it was
// left on another device.
export default function KeepQueue() {
  const s = usePlayer()
  const seen = useRef(nowPlaying() ? Date.now() : 0) // the list as the server had it when this one last knew
  const me = useQuery({ queryKey: ['me'], queryFn: api.me }).data?.id
  useEffect(() => void (me !== undefined && start(me).catch(() => {})), [me])
  const mine = useRef(false) // there is something of the library in the player
  const taken = useRef<{ tracks: unknown; at: number } | null>(null) // as it came from the server

  const keep = useRef(async (closing = false) => {
    const { tracks, at } = playerState()
    const now = nowPlaying()
    if (now && !now.key.startsWith('music:')) return void (mine.current = false) // a file from Files
    if (!now && !mine.current) return
    mine.current = !!now
    // A few of those before, and what comes.
    const first = Math.max(0, at - 50)
    await musicApi.keepQueue(tracks.slice(first, first + 1000).map(idOf), at - first, playerTime(), closing).catch(() => {})
    seen.current = Date.now()
  }).current

  // What another device left, unless something plays here.
  useEffect(() => {
    let gone = false
    const take = async () => {
      if (document.visibilityState !== 'visible' || playerState().playing) return
      const before = nowPlaying()
      if (before && !before.key.startsWith('music:')) return
      const q = await musicApi.queue().catch(() => null)
      // Clocks differ a little; its own last save isn't news.
      if (gone || !q || playerState().playing || nowPlaying() !== before || q.changed <= seen.current + 2000) return
      seen.current = q.changed
      if (!q.songs.length) return
      mine.current = true
      restore(q.songs.map(trackOf), Math.min(q.at, q.songs.length - 1), q.seconds, source('queue'))
      taken.current = { tracks: playerState().tracks, at: playerState().at }
    }
    take()
    const hide = () => (document.visibilityState === 'hidden' ? void (playerState().playing && keep(true)) : void take())
    document.addEventListener('visibilitychange', hide)
    return () => {
      gone = true
      document.removeEventListener('visibilitychange', hide)
    }
  }, [keep])

  // At each song, change of the list, and pause; and now and then while it plays.
  useEffect(() => {
    const was = taken.current
    if (was && was.tracks === s.tracks && was.at === s.at && !s.playing) return // nothing new to say
    taken.current = null
    const t = setTimeout(keep, 1500)
    const id = s.playing ? setInterval(keep, EVERY) : 0
    return () => {
      clearTimeout(t)
      clearInterval(id)
    }
  }, [s.tracks, s.at, s.playing, s.source.id, keep])
  return null
}
