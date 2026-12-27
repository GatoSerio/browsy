import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import Artwork from '../../components/Artwork'
import { LoadError, Modal, Waiting } from '../../components/ui'
import { formatBytes } from '../../lib/format'
import { clock } from '../../lib/subtitles'
import { coverUrl, musicApi } from './api'

const date = (at: string | number | undefined) => (at ? new Date(typeof at === 'number' ? at * 1000 : at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '')

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="mt-5">
      <h3 className="mb-2 text-xs font-medium tracking-wide text-slate-400 uppercase">{title}</h3>
      {children}
    </section>
  )
}
const Rows = ({ rows }: { rows: [ReactNode, ReactNode][] }) => (
  <dl className="grid grid-cols-[minmax(5.5rem,auto)_1fr] gap-x-4 gap-y-2 text-sm">
    {rows
      .filter(([, v]) => v)
      .map(([k, v], i) => (
        <div key={i} className="contents">
          <dt className="max-w-40 break-words text-slate-400 sm:max-w-56">{k}</dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
  </dl>
)

// All a song's file says, word for word, and where it is.
export default function SongInfo({ id, onClose }: { id: string; onClose: () => void }) {
  const q = useQuery({ queryKey: ['music', 'everything', id], queryFn: () => musicApi.everything(id) })
  const x = q.data
  const dir = x?.path.split('/').slice(0, -1).join('/') ?? ''
  return (
    <Modal title="All about this file" onClose={onClose} wide>
      {q.isLoading && <Waiting className="py-8" label="Reading the file…" />}
      {q.isError && <LoadError query={q} />}
      {x && (
        <div className="two">
          <div>
            <div className="flex items-center gap-4">
              <Artwork src={coverUrl(x.song.coverArt, 256)} className="h-20 w-20 shrink-0 rounded-md" />
              <div className="min-w-0">
                <p className="font-medium break-words">{x.song.title}</p>
                <p className="text-sm break-words text-slate-400">{[x.song.artist, x.song.album].filter(Boolean).join(' · ')}</p>
              </div>
            </div>
            <Part title="File">
              <Rows
                rows={[
                  [
                    'Place',
                    <Link key="p" to={`/files/${[x.disk, ...dir.split('/').filter(Boolean)].map(encodeURIComponent).join('/')}`} onClick={onClose} title="Open its folder in Files" className="text-sky-300 hover:underline">
                      {x.disk}/{x.path}
                    </Link>,
                  ],
                  ['Format', x.info.codec],
                  [
                    'Quality',
                    [
                      x.info.bitrate && `${x.info.bitrate.toLocaleString()} kbit/s`,
                      x.info.sampleRate && `${+(x.info.sampleRate / 1000).toFixed(1)} kHz`,
                      x.info.bits && `${x.info.bits}-bit`,
                      x.info.channels && (x.info.channels === 1 ? 'mono' : x.info.channels === 2 ? 'stereo' : `${x.info.channels} channels`),
                    ]
                      .filter(Boolean)
                      .join(' · '),
                  ],
                  ['Length', x.info.duration && clock(x.info.duration)],
                  ['Size', formatBytes(x.size)],
                  ['Loudness', [x.info.trackGain !== undefined && `song ${x.info.trackGain} dB`, x.info.albumGain !== undefined && `album ${x.info.albumGain} dB`].filter(Boolean).join(' · ')],
                  ['Lyrics file', x.lyricsFile.split('/').pop()],
                  ['Changed', date(x.modified)],
                  ['Added', date(x.song.created)],
                  ['Plays', x.song.playCount ? `${x.song.playCount.toLocaleString()}, last ${date(x.song.played)}` : 'None'],
                ]}
              />
            </Part>
            {x.pictures.length > 0 && (
              <Part title="Pictures inside">
                <Rows rows={x.pictures.map((p) => [p.kind, [p.width && `${p.width} × ${p.height}`, p.type?.replace('image/', '').toUpperCase(), formatBytes(p.size), p.about].filter(Boolean).join(' · ')])} />
              </Part>
            )}
          </div>
          <Part title={`Tags (${x.tags.length})`}>
            {!x.tags.length && <p className="text-sm text-slate-400">The file says nothing about itself. Title and artist come from its name.</p>}
            <Rows
              rows={x.tags.map((t) => [
                <>
                  {t.label || t.name}
                  {t.label && <span className="block text-xs text-slate-500">{t.name}</span>}
                </>,
                <div key="v" className="max-h-48 overflow-y-auto whitespace-pre-wrap">
                  {t.value}
                </div>,
              ])}
            />
          </Part>
        </div>
      )}
    </Modal>
  )
}
