import type { ToPlay } from '../../lib/players'
import { enqueue, nowPlaying, play, seek } from '../../lib/player'
import { musicApi, trackOf } from './api'
import { source } from './parts'

// Songs that another device, or an agent, sent here.
export default async function playList({ items, at, seconds }: ToPlay, how: 'play' | 'next' | 'last') {
  const by = new Map((await musicApi.onDevice(items)).songs.map((s) => [s.id, s]))
  const there = items.flatMap((id, i) => (by.has(id) ? [{ i, t: trackOf(by.get(id)!) }] : []))
  if (!there.length) return
  const tracks = there.map((x) => x.t)
  if (how !== 'play') return enqueue(tracks, how, source('queue'))
  const first = Math.max(0, there.findIndex((x) => x.i >= at))
  const already = nowPlaying()?.key === tracks[first].key
  play(tracks, { at: first, from: seconds, source: source(`sent:${Date.now()}`), shuffle: false })
  if (already) seek(seconds)
}
