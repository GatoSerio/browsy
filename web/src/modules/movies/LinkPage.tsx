import { useEffect, useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Download, Play } from 'lucide-react'
import { request } from '../../api'
import { Button, LoadError, Waiting } from '../../components/ui'
import { formatBytes } from '../../lib/format'
import { tr } from '../../lib/i18n'
import type { FilmFile, From, Item } from './api'
import { canPlay, firstSound, likes, ways } from './choose'
import { episodeCode, howLong, seasonName, titleOf } from './names'
import { Playing, Screen } from './Watch'

// What someone with a link to a film or a series sees: no account, no menu.
// They watch and download; where they are in it is kept nowhere.

type LinkFile = { id: string; kind: Item['kind']; title: string; season?: number; episode?: number; show?: string; plot?: string; size: number; seconds: number; file: FilmFile }
type Linked = { id: string; kind: Item['kind']; title: string; name: string; plot?: string; year?: number; genres?: string[]; tagline?: string; files: LinkFile[] }

const itemOf = (f: LinkFile): Item => ({ id: f.id, kind: f.kind, title: f.title, season: f.season, episode: f.episode, show: f.show, size: f.size, seconds: f.seconds, file: f.file, added: 0, picture: '', wide: false, plot: '', tagline: '', official: '', aired: '', locked: false, people: [] })

export default function LinkPage({ token }: { token: string }) {
  const at = `/api/s/${encodeURIComponent(token)}/m`
  const q = useQuery({ queryKey: ['share', token, 'movies'], queryFn: () => request<Linked>('GET', `${at}/`), retry: false })
  const [open, setOpen] = useState<string>()
  const files = q.data?.files
  const items = useMemo(() => (files ?? []).map((f, i, all) => ({ ...itemOf(f), next: all[i + 1] && itemOf(all[i + 1]) })), [files])
  const src = useMemo<From>(
    () => ({
      file: (id) => `${at}/file/${id}`,
      live: (id, from, audio, sound) => `${at}/live/${id}?${new URLSearchParams({ at: String(from), sound, ...(audio === undefined ? {} : { audio: String(audio) }) })}`,
      from: (id, seconds) => request<{ from: number }>('GET', `${at}/from/${id}?at=${seconds}`),
      words: (id, n, _, signal) => fetch(`${at}/subtitle/${id}/${n}`, { signal }),
      wordsAtOnce: 0,
      picture: (c) => `${at}/picture/${c.id}/poster`,
      still: () => fetch(`${at}/`).then((r) => (r.ok ? 'yes' : 'lost'), () => 'lost'),
    }),
    [at],
  )
  if (q.isLoading) return <Waiting className="py-12" label={tr('Loading…')} />
  if (q.isError || !q.data) return <LoadError query={q} />
  const x = q.data
  const playing = items.find((i) => i.id === open)
  const one = x.files.length === 1 ? items[0] : undefined
  const seasons = [...new Set(items.map((i) => i.season ?? 0))]
  const plays = (i: Item) => ways(i.file!, firstSound(i.file!.audio, likes()), canPlay).some((w) => w.how !== 'parts')
  return (
    <div className="p-4 sm:p-6">
      <div className="mb-6 flex gap-4 sm:gap-6">
        <Poster src={`${at}/picture/${x.id}/poster`} className="aspect-[2/3] w-28 sm:w-48" />
        <div className="min-w-0 flex-1 self-end">
          <h2 className="text-2xl font-semibold break-words sm:text-3xl">{x.name || x.title}</h2>
          <p className="mt-1 text-read text-soft">{[x.year, one && one.seconds && howLong(one.seconds), x.genres?.slice(0, 3).join(', '), one && formatBytes(one.size!)].filter(Boolean).join(' · ')}</p>
          {one && (
            <div className="mt-4 flex flex-wrap gap-2">
              {plays(one) && (
                <Button variant="primary" onClick={() => setOpen(one.id)}>
                  <Play className="h-4 w-4 fill-current" /> {tr('Play')}
                </Button>
              )}
              <Button onClick={() => location.assign(`${at}/file/${one.id}?download=1`)}>
                <Download className="h-4 w-4" /> {tr('Download')}
              </Button>
            </div>
          )}
        </div>
      </div>
      {one && !plays(one) && <p className="mb-4 text-read text-warn">{tr('This browser can’t play it. Download it instead.')}</p>}
      {x.tagline && <p className="mb-2 text-soft italic">{x.tagline}</p>}
      {x.plot && <p className="mb-6 max-w-3xl leading-relaxed whitespace-pre-line text-soft">{x.plot}</p>}
      {!one &&
        seasons.map((s) => (
          <section key={s} className="mb-6" aria-label={seasonName(s)}>
            <h3 className="mb-2 font-semibold">{seasonName(s)}</h3>
            <ul className="space-y-1">
              {items
                .filter((i) => (i.season ?? 0) === s)
                .map((i) => (
                  <li key={i.id} className="flex items-center gap-3 rounded-control p-2 hover:bg-lift">
                    <button disabled={!plays(i)} onClick={() => setOpen(i.id)} className="flex min-h-11 min-w-0 flex-1 items-center gap-3 text-left enabled:hover:text-accent">
                      {plays(i) && <Play className="h-4 w-4 shrink-0 fill-current" />}
                      <span className="min-w-0">
                        <span className="block text-read break-words">
                          {i.episode}. {titleOf(i)}
                        </span>
                        <span className="block text-side text-faint">{[i.seconds && howLong(i.seconds), formatBytes(i.size!)].filter(Boolean).join(' · ')}</span>
                      </span>
                    </button>
                    <a href={`${at}/file/${i.id}?download=1`} download title={tr('Download')} aria-label={tr('Download {name}', { name: `${episodeCode(i)} ${titleOf(i)}` })} className="flex h-11 w-11 shrink-0 items-center justify-center rounded-control text-soft hover:text-ink">
                      <Download className="h-4 w-4" />
                    </a>
                  </li>
                ))}
            </ul>
          </section>
        ))}
      {playing && (
        <Screen>
          <Playing key={playing.id} item={playing} src={src} start={0} quiet onLeave={() => setOpen(undefined)} onNext={(n) => setOpen(n.id)} />
        </Screen>
      )}
    </div>
  )
}

function Poster({ src, className }: { src: string; className: string }) {
  const [bad, setBad] = useState(false)
  useEffect(() => setBad(false), [src])
  return bad ? null : <img src={src} alt="" onError={() => setBad(true)} className={`${className} shrink-0 self-start rounded-mark bg-raised object-cover`} />
}
