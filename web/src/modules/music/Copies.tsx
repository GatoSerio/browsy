import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, Trash2, Unlink } from 'lucide-react'
import Artwork from '../../components/Artwork'
import { Button, LoadError, Waiting, cx, errorText, useDialogs, useToast } from '../../components/ui'
import { Empty, Heading, count as counted } from '../../components/Listing'
import { formatBytes } from '../../lib/format'
import { clock } from '../../lib/subtitles'
import { coverUrl, musicApi, type CopyFile, type Copies as Group } from './api'
import { Section } from './parts'

const count = (n: number) => counted(n, 'song')
const quality = (s: CopyFile) => [s.format, s.bits ? `${s.bits} bit` : s.bitrate && `${s.bitrate} kbit/s`, s.bits && s.rate && `${s.rate / 1000} kHz`, formatBytes(s.size)].filter(Boolean).join(', ')

// What goes unless someone says otherwise: of one place on an album, all but
// the best, if the same people can open that one.
const spare = (g: Group) => (g.why === 'same' ? g.songs.slice(1).filter((s) => !s.locked && s.audience === g.songs[0].audience) : [])

// Songs that are there more than once (admins).
export default function Copies() {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()
  const list = useQuery({ queryKey: ['music', 'copies'], queryFn: musicApi.copies })
  const [picks, setPicks] = useState<Record<string, string>>({}) // group → the one that stays, or "" for all
  const [busy, setBusy] = useState('')

  const keepOf = (g: Group) => picks[g.key] ?? (spare(g).length === g.songs.length - 1 ? g.songs[0].id : '')
  const goes = (g: Group) => (keepOf(g) ? g.songs.filter((s) => s.id !== keepOf(g) && !s.locked) : [])
  const run = async (name: string, what: () => Promise<unknown>, said: string) => {
    setBusy(name)
    try {
      await what()
      toast(said)
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await qc.invalidateQueries({ queryKey: ['music'] })
    setBusy('')
  }

  const groups = list.data?.groups ?? []
  const same = groups.filter((g) => g.why === 'same')
  const albums = groups.filter((g) => g.why === 'albums')
  const easy = same.filter((g) => picks[g.key] === undefined && goes(g).length)
  const easySongs = easy.flatMap(goes)

  const all = async () => {
    const ok = await confirm({
      title: `Move ${count(easySongs.length)} to the trash?`,
      message: `Of each, the best one stays. This is about ${formatBytes(easySongs.reduce((n, s) => n + s.size, 0))}, freed when the trash is emptied.`,
      confirm: 'Move to the trash',
      danger: true,
    })
    if (!ok) return
    let moved = 0
    const errors: string[] = []
    for (const [i, g] of easy.entries()) {
      setBusy(`${i} of ${easy.length}`)
      try {
        moved += (await musicApi.trashCopies(keepOf(g), goes(g).map((s) => s.id))).gone
      } catch (e) {
        errors.push(`${g.songs[0].title}: ${errorText(e)}`)
      }
    }
    await qc.invalidateQueries({ queryKey: ['music'] })
    setBusy('')
    if (moved) toast(`${count(moved)} moved to the trash`)
    if (errors.length) toast(errors.length === 1 ? errors[0] : `${errors.length} weren’t moved. ${errors[0]}`, 'error')
  }

  const group = (g: Group) => {
    const out = goes(g)
    const stays = g.songs.find((s) => s.id === keepOf(g))
    const loses = !!stays && out.some((s) => s.audience !== stays.audience)
    return (
      <li key={g.key} className="rounded-xl border border-slate-800 p-3 sm:p-4" aria-label={g.songs[0].title}>
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <h3 className="min-w-48 flex-1 text-sm font-medium break-words">
            {g.songs[0].title} <span className="font-normal text-slate-400">{g.songs[0].artist.replace(/; /g, ', ')}</span>
          </h3>
          <Button variant="ghost" disabled={!!busy} onClick={() => run(g.key, () => musicApi.apart('copy', g.key), 'They won’t be shown together again')}>
            <Unlink className="h-4 w-4" /> Keep them all
          </Button>
          <Button variant="primary" busy={busy === g.key} disabled={!!busy || !out.length} onClick={() => run(g.key, () => musicApi.trashCopies(keepOf(g), out.map((s) => s.id)), `${count(out.length)} moved to the trash`)}>
            <Trash2 className="h-4 w-4" /> {out.length ? `Move ${out.length} to the trash` : 'Choose which stays'}
          </Button>
        </div>
        {loses && <p className="mb-3 text-sm text-amber-300">Not the same people can open the one that stays: someone may lose this song.</p>}
        <ul className={cx('grid gap-3 md:grid-cols-2', g.songs.length > 2 && 'xl:grid-cols-3')}>
          {g.songs.map((s) => {
            const gone = out.includes(s)
            return (
              <li key={s.id} className={cx('flex min-w-0 flex-col gap-3 rounded-lg border p-3 text-sm', gone ? 'border-red-900 bg-red-950/20' : 'border-slate-700')}>
                <div className="flex flex-1 gap-3">
                  <Artwork src={coverUrl(s.cover)} lazy className={cx('h-16 w-16 shrink-0 rounded', gone && 'opacity-50')} />
                  <div className="min-w-0 flex-1">
                    <p className="break-words">{s.album || 'No album'}{!!s.year && <span className="text-slate-400"> ({s.year})</span>}</p>
                    <p className="text-slate-300">{quality(s)}</p>
                    <p className="text-xs text-slate-400">{[s.track && `Number ${s.disc ? `${s.disc}-` : ''}${s.track}`, clock(s.seconds), s.words && 'with lyrics'].filter(Boolean).join(' · ')}</p>
                    <p className="mt-1 text-xs break-words text-slate-500">
                      {s.disk}/{s.path}
                    </p>
                  </div>
                </div>
                <Button aria-pressed={keepOf(g) === s.id} disabled={!!busy} onClick={() => setPicks({ ...picks, [g.key]: keepOf(g) === s.id ? '' : s.id })} className={cx('w-full border', keepOf(g) === s.id ? 'border-sky-500 text-sky-200' : 'border-transparent')}>
                  {keepOf(g) === s.id ? (
                    <>
                      <Check className="h-4 w-4" /> This one stays
                    </>
                  ) : s.locked && keepOf(g) ? (
                    'Stays: you can’t change it'
                  ) : (
                    'Keep only this one'
                  )}
                </Button>
              </li>
            )
          })}
        </ul>
      </li>
    )
  }
  const more = (shown: number, of = 0) => of > shown && <p className="mb-3 text-sm text-slate-400">The first {shown} of {of.toLocaleString()} are shown.</p>
  return (
    <>
      <Heading back="/music?view=tidy">Songs you have twice</Heading>
      <p className="mt-1 mb-4 max-w-2xl text-sm text-slate-400">The same artist, title and length. Choose the one that stays: the others go to the trash, and their hearts, ratings, plays and places in playlists pass to it.</p>
      {list.isLoading && <Waiting className="py-12" label="Comparing the songs…" />}
      {list.isError && !list.data && <LoadError query={list} />}
      {list.data && !groups.length && <Empty>No song is here twice.</Empty>}
      {same.length > 0 && (
        <Section title="Twice on the same album">
          {more(same.length, list.data?.same)}
          {easy.length > 1 && (
            <Button className="mb-4" busy={busy.includes(' of ')} disabled={!!busy} onClick={all}>
              <Copy className="h-4 w-4" /> {busy.includes(' of ') ? busy : `Keep the best of each (${count(easySongs.length)} to the trash)`}
            </Button>
          )}
          <ul className="space-y-6">{same.map(group)}</ul>
        </Section>
      )}
      {albums.length > 0 && (
        <Section title="On more than one album">
          <p className="mb-3 max-w-2xl text-sm text-slate-400">Often both are wanted, for the albums to be whole. Nothing is chosen for you here.</p>
          {more(albums.length, list.data?.albums)}
          <ul className="space-y-6">{albums.map(group)}</ul>
        </Section>
      )}
    </>
  )
}
