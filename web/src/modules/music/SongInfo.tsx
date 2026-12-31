import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import Artwork from '../../components/Artwork'
import { LoadError, Modal, Waiting } from '../../components/ui'
import { formatBytes } from '../../lib/format'
import { clock } from '../../lib/subtitles'
import { coverUrl, musicApi } from './api'
import { digits, locale, tr, trc } from '../../lib/i18n'

const date = (at: string | number | undefined) => (at ? new Date(typeof at === 'number' ? at * 1000 : at).toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short' }) : '')

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="mt-5">
      <h3 className="mb-2 text-side font-medium text-faint">{title}</h3>
      {children}
    </section>
  )
}
const Rows = ({ rows }: { rows: [ReactNode, ReactNode][] }) => (
  <dl className="grid grid-cols-[minmax(5.5rem,auto)_1fr] gap-x-4 gap-y-2 text-read">
    {rows
      .filter(([, v]) => v)
      .map(([k, v], i) => (
        <div key={i} className="contents">
          <dt className="max-w-40 break-words text-faint sm:max-w-56">{k}</dt>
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
    <Modal title={tr('All about this file')} onClose={onClose} wide>
      {q.isLoading && <Waiting className="py-8" label={tr('Reading the file…')} />}
      {q.isError && <LoadError query={q} />}
      {x && (
        <div className="two">
          <div>
            <div className="flex items-center gap-4">
              <Artwork src={coverUrl(x.song.coverArt, 256)} className="h-20 w-20 shrink-0 rounded-mark" />
              <div className="min-w-0">
                <p className="font-medium break-words">{x.song.title}</p>
                <p className="text-read break-words text-faint">{[x.song.artist, x.song.album].filter(Boolean).join(' · ')}</p>
              </div>
            </div>
            <Part title={tr('File')}>
              <Rows
                rows={[
                  [
                    tr('Place'),
                    <Link key="p" to={`/files/${[x.disk, ...dir.split('/').filter(Boolean)].map(encodeURIComponent).join('/')}`} onClick={onClose} title={tr('Open its folder in Files')} className="text-accent hover:underline">
                      {x.disk}/{x.path}
                    </Link>,
                  ],
                  [tr('Format'), x.info.codec],
                  [
                    tr('Quality'),
                    [
                      x.info.bitrate && tr('{bitrate} kbit/s', { bitrate: x.info.bitrate.toLocaleString(locale) }),
                      x.info.sampleRate && `${digits(x.info.sampleRate / 1000, 1, 0)} kHz`,
                      x.info.bits && `${x.info.bits}-bit`,
                      x.info.channels && (x.info.channels === 1 ? tr('mono') : x.info.channels === 2 ? tr('stereo') : tr('{channels} channels', { channels: x.info.channels })),
                    ]
                      .filter(Boolean)
                      .join(' · '),
                  ],
                  [tr('Length'), x.info.duration && clock(x.info.duration)],
                  [tr('Size'), formatBytes(x.size)],
                  [tr('Loudness'), [x.info.trackGain !== undefined && tr('song {gain} dB', { gain: x.info.trackGain }), x.info.albumGain !== undefined && tr('album {gain} dB', { gain: x.info.albumGain })].filter(Boolean).join(' · ')],
                  [tr('Lyrics file'), x.lyricsFile.split('/').pop()],
                  [tr('Changed'), date(x.modified)],
                  [tr('Added'), date(x.song.created)],
                  [tr('Plays'), x.song.playCount ? tr('{playCount}, last {date}', { playCount: x.song.playCount.toLocaleString(locale), date: date(x.song.played) }) : trc('songs', 'None')],
                ]}
              />
            </Part>
            {x.pictures.length > 0 && (
              <Part title={tr('Pictures inside')}>
                <Rows rows={x.pictures.map((p) => [p.kind, [p.width && `${p.width} × ${p.height}`, p.type?.replace('image/', '').toUpperCase(), formatBytes(p.size), p.about].filter(Boolean).join(' · ')])} />
              </Part>
            )}
          </div>
          <Part title={tr('Tags ({n})', { n: x.tags.length })}>
            {!x.tags.length && <p className="text-read text-faint">{tr('The file says nothing about itself. Title and artist come from its name.')}</p>}
            <Rows
              rows={x.tags.map((t) => {
                // What the file calls it is at the end of the line, for the rows to stay close.
                const own = t.name.replace(/^TXXX /, '')
                const code = t.label ? t.name : own === t.name ? '' : 'TXXX'
                return [
                  t.label || own,
                  <div key="v" className="flex items-baseline gap-3">
                    <div className="max-h-48 min-w-0 flex-1 overflow-y-auto whitespace-pre-wrap">{t.value}</div>
                    {code && (
                      <span className="max-w-2/5 shrink-0 truncate text-side text-faint" title={code}>
                        {code}
                      </span>
                    )}
                  </div>,
                ]
              })}
            />
          </Part>
        </div>
      )}
    </Modal>
  )
}
