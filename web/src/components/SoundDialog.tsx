import { useState, useSyncExternalStore } from 'react'
import { X } from 'lucide-react'
import { ALL, AHEAD, setAhead, useAhead } from '../lib/ahead'
import { BANDS, FIXED, PRESETS, SOUND_NAMES, getSound, onSound, setSound } from '../lib/sound'
import { canMini } from '../lib/mini'
import { setSongNotice, useSongNotice } from '../lib/songNotice'
import { Button, Input, Modal, cx } from './ui'
import BarOptions from './BarOptions'
import { chip } from './Choice'
import Cuts from './Cuts'
import { tr } from '../lib/i18n'

const AHEADS: Record<number, string> = { 0: tr('Nothing'), 1: tr('The next song'), 3: tr('The next 3'), [ALL]: tr('The whole list') }

const FADES = [0, 2, 4, 6, 8, 12]

export default function SoundDialog({ onClose }: { onClose: () => void }) {
  const s = useSyncExternalStore(onSound, getSound)
  const eq = s.eq ?? PRESETS.Flat
  const same = (p: number[]) => p.every((v, i) => v === eq[i])
  const [name, setName] = useState('')
  const notice = useSongNotice()
  const ahead = useAhead()
  const [wrong, setWrong] = useState<string>()
  const own = Object.entries(s.own)
  const mine = !Object.values(PRESETS).some(same) && !own.some(([, p]) => same(p)) // set by hand
  return (
    <Modal title={tr('Sound')} onClose={onClose}>
      <div className="two space-y-6 text-read" data-sound>
        <div className="space-y-6">
          <label className="flex items-center justify-between gap-3">
            <span>
              <span className="font-medium">{tr('Load ahead')}</span>
              <span className="block text-faint">{tr('Songs of Music that come next are loaded while this one plays, so a poor connection isn’t heard. It uses more data if you skip them.')}</span>
            </span>
            <select value={ahead} onChange={(e) => setAhead(+e.target.value)} className="field shrink-0">
              {AHEAD.map((n) => (
                <option key={n} value={n}>
                  {AHEADS[n]}
                </option>
              ))}
            </select>
          </label>
          {!FIXED && (
            <>
              <label className="flex items-start gap-3">
                <input type="checkbox" checked={s.even} onChange={(e) => setSound({ even: e.target.checked })} />
                <span>
                  <span className="font-medium">{tr('Same volume for all songs')}</span>
                  <span className="block text-faint">{tr('Goes by the loudness in the songs’ tags (ReplayGain). Loud songs are turned down.')}</span>
                </span>
              </label>
              <label className="flex items-center justify-between gap-3">
                <span>
                  <span className="font-medium">{tr('Blend songs into each other')}</span>
                  <span className="block text-faint">{tr('The next starts as this one goes quiet.')}</span>
                </span>
                <select value={s.blend} onChange={(e) => setSound({ blend: +e.target.value })} className="field shrink-0">
                  {FADES.map((n) => (
                    <option key={n} value={n}>
                      {n ? tr('{n} seconds', { n }) : tr('Off')}
                    </option>
                  ))}
                </select>
              </label>
            </>
          )}
          {canMini && (
            <label className="flex items-start gap-3">
              <input type="checkbox" checked={notice} onChange={async (e) => setWrong(await setSongNotice(e.target.checked))} />
              <span>
                <span className="font-medium">{tr('Tell me when the song changes')}</span>
                <span className="block text-faint">{tr('A notification with its name and picture, while you are in another window.')}</span>
                {wrong && (
                  <span role="alert" className="block text-bad">
                    {wrong}
                  </span>
                )}
              </span>
            </label>
          )}
          <BarOptions />
          <Cuts />
        </div>
        {!FIXED && (
          <div role="group" aria-label={tr('Equaliser')} className="tall">
            <p className="mb-2 font-medium">{tr('Equaliser')}</p>
            <div className="mb-4 flex flex-wrap gap-2">
              {Object.entries(PRESETS).map(([k, p]) => (
                <button key={k} aria-pressed={same(p)} onClick={() => setSound({ eq: k === 'Flat' ? null : p })} className={chip(same(p))}>
                  {SOUND_NAMES[k] ?? k}
                </button>
              ))}
              {own.map(([k, p]) => (
                <span key={k} className={cx(chip(same(p)), 'flex items-center pr-1')}>
                  <button aria-pressed={same(p)} onClick={() => setSound({ eq: p })} className="min-h-9">
                    {k}
                  </button>
                  <button aria-label={tr('Remove {x}', { x: k })} title={tr('Remove {x}', { x: k })} onClick={() => setSound({ own: Object.fromEntries(own.filter(([x]) => x !== k)) })} className="p-2 text-faint hover:text-ink">
                    <X className="h-3.5 w-3.5" />
                  </button>
                </span>
              ))}
            </div>
            <div className="flex justify-between gap-0.5">
              {BANDS.map((hz, i) => {
                const label = hz < 1000 ? `${hz} Hz` : `${hz / 1000} kHz`
                return (
                  <label key={hz} className="flex min-w-0 flex-1 flex-col items-center gap-2 text-side text-faint tabular-nums">
                    <span aria-hidden>
                      {eq[i] > 0 && '+'}
                      {eq[i]}
                    </span>
                    <input
                      type="range"
                      aria-label={label}
                      aria-orientation="vertical"
                      min={-12}
                      max={12}
                      step={1}
                      value={eq[i]}
                      aria-valuetext={tr('{eq} dB', { eq: eq[i] })}
                      onChange={(e) => setSound({ eq: eq.map((v, j) => (j === i ? +e.target.value : v)) })}
                      onDoubleClick={() => setSound({ eq: eq.map((v, j) => (j === i ? 0 : v)) })}
                      className="h-40 w-full max-w-9 cursor-pointer touch-none accent-accent [direction:rtl] [writing-mode:vertical-lr]"
                    />
                    <span aria-hidden>{hz < 1000 ? hz : `${hz / 1000}k`}</span>
                  </label>
                )
              })}
            </div>
            {mine && (
              <form
                className="mt-4 flex gap-2"
                onSubmit={(e) => {
                  e.preventDefault()
                  const n = name.trim()
                  if (!n) return
                  setSound({ own: { ...s.own, [n]: eq } })
                  setName('')
                }}
              >
                <Input aria-label={tr('Name for this sound')} placeholder={tr('Keep it, as…')} maxLength={30} value={name} onChange={(e) => setName(e.target.value)} />
                <Button type="submit" disabled={!name.trim()}>
                  {tr('Save')}
                </Button>
              </form>
            )}
          </div>
        )}
        <p className="text-side text-faint">{tr('Kept in this browser.')}</p>
      </div>
    </Modal>
  )
}
