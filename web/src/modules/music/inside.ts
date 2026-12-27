import { trServer } from '../../lib/i18n'
import { musicApi, type InsideSong } from './api'

const AT_ONCE = 10

// Writes corrections in the files, a few at a time.
export async function writeInside(songs: InsideSong[], onProgress: (done: number, of: number) => void) {
  let done = 0
  const errors: Record<string, string> = {}
  onProgress(0, songs.length)
  for (let i = 0; i < songs.length; i += AT_ONCE) {
    const r = await musicApi.insideWrite(songs.slice(i, i + AT_ONCE))
    done += r.done
    r.failed.forEach((f) => (errors[f.id] = trServer(f.error)))
    onProgress(Math.min(i + AT_ONCE, songs.length), songs.length)
  }
  return { done, errors, failed: Object.values(errors) }
}
