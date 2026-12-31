import { useState } from 'react'
import { createPortal } from 'react-dom'
import { MonitorSpeaker, Pencil, Volume2 } from 'lucide-react'
import { hereId, hereName, moveTo, nameHere, usePlayers, useThere, type Player } from '../lib/players'
import { nowPlaying, usePlayer } from '../lib/player'
import { IconButton, Input, LoadError, Modal, Spinner, Button, cx } from './ui'
import { tr } from '../lib/i18n'

export function PlayersButton({ className }: { className?: string }) {
  const [open, setOpen] = useState(false)
  const there = useThere()
  return (
    <>
      <IconButton label={there ? tr('Plays on {name}. Choose where', { name: there.name }) : tr('Play on another device')} aria-haspopup="dialog" className={cx(className, there && 'text-accent')} onClick={() => setOpen(true)}>
        <MonitorSpeaker className="h-5 w-5" />
      </IconButton>
      {/* Not inside the bar, which would hold the window in it. */}
      {open && createPortal(<PlayersDialog onClose={() => setOpen(false)} />, document.body)}
    </>
  )
}

// On a phone, where nothing plays: else the bar and the player have it.
export function PlayersFirst() {
  const none = !nowPlaying(usePlayer())
  const there = useThere()
  return none && !there ? <PlayersButton className="sm:hidden" /> : null
}

const what = (p?: { title?: string; artist?: string }) => [p?.title, p?.artist].filter(Boolean).join(' · ')

// Where the music plays: here, or on another device with Browsy open.
export default function PlayersDialog({ onClose }: { onClose: () => void }) {
  const q = usePlayers(true)
  const there = useThere()
  const s = usePlayer()
  const [busy, setBusy] = useState('')
  const [naming, setNaming] = useState<string | null>(null)
  const others = q.data?.filter((p) => p.id !== hereId) ?? []
  const me = q.data?.find((p) => p.id === hereId)
  const choose = async (p: Player | null) => {
    setBusy(p?.id ?? hereId)
    await moveTo(p && { id: p.id, name: p.name })
    setBusy('')
    onClose()
  }
  const row = (id: string, name: string, on: boolean, plays: string, playing: boolean, pick: () => void) => (
    <button role="radio" aria-checked={on} disabled={!!busy} onClick={pick} className={cx('flex min-h-14 min-w-0 flex-1 items-center gap-3 rounded-control px-3 py-2 text-left', on ? 'bg-wash' : 'bg-lift/60 hover:bg-lift')}>
      <MonitorSpeaker className={cx('h-5 w-5 shrink-0', on ? 'text-accent' : 'text-faint')} />
      <span className="min-w-0 flex-1">
        <span className={cx('block font-medium break-words', on && 'text-accent')}>{name}</span>
        {plays && (
          <span className="flex items-center gap-1 text-side text-soft">
            {playing && <Volume2 aria-label={tr('Playing')} className="h-3.5 w-3.5 shrink-0" />}
            <span className="truncate">{plays}</span>
          </span>
        )}
      </span>
      {busy === id && <Spinner />}
    </button>
  )
  return (
    <Modal title={tr('Where it plays')} onClose={onClose}>
      {q.isLoading && <Spinner className="m-6" />}
      {q.isError && !q.data && <LoadError query={q} />}
      {q.data && (
        <div className="space-y-4 text-read">
          <div role="radiogroup" aria-label={tr('Where it plays')} className="space-y-2">
            <div className="flex items-center gap-1">
              {row(hereId, tr('This device: {name}', { name: hereName() || me?.name || tr('no name yet') }), !there, what(nowPlaying(s)), s.playing, () => (there ? choose(null) : onClose()))}
              <IconButton label={tr('Name this device')} onClick={() => setNaming(naming === null ? hereName() : null)}>
                <Pencil className="h-4 w-4" />
              </IconButton>
            </div>
            {naming !== null && (
              <form
                className="flex gap-2"
                onSubmit={(e) => {
                  e.preventDefault()
                  nameHere(naming)
                  setNaming(null)
                }}
              >
                <Input autoFocus aria-label={tr('Name of this device')} placeholder={tr('Such as Living room')} maxLength={60} value={naming} onChange={(e) => setNaming(e.target.value)} />
                <Button type="submit">{tr('Save')}</Button>
              </form>
            )}
            {others.map((p) => (
              <div key={p.id} className="flex">
                {row(p.id, p.name, there?.id === p.id, what(p), p.playing, () => (there?.id === p.id ? onClose() : choose(p)))}
              </div>
            ))}
          </div>
          {!others.length && <p className="text-soft">{tr('Open Browsy on another computer, phone or tablet, logged in as you, and it shows here. So does a TV with Jellyfin’s app open.')}</p>}
          <p className="text-side text-faint">{tr('Songs you choose here then play there. Browsy has to stay open on it, and a browser may want one press on the page before it makes a sound. A phone with its screen off may not answer.')}</p>
        </div>
      )}
    </Modal>
  )
}
