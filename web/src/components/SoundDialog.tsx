import { useState, useSyncExternalStore } from 'react'
import { X } from 'lucide-react'
import { BANDS, PRESETS, getSound, onSound, setSound } from '../lib/sound'
import { Button, Input, Modal, cx } from './ui'

const FADES = [0, 2, 4, 6, 8, 12]

export default function SoundDialog({ onClose }: { onClose: () => void }) {
  const s = useSyncExternalStore(onSound, getSound)
  const eq = s.eq ?? PRESETS.Flat
  const same = (p: number[]) => p.every((v, i) => v === eq[i])
  const [name, setName] = useState('')
  const own = Object.entries(s.own)
  const mine = !Object.values(PRESETS).some(same) && !own.some(([, p]) => same(p)) // set by hand
  const chip = (on: boolean) => cx('min-h-9 rounded-full border px-3', on ? 'border-sky-500 bg-sky-600/20 text-sky-200' : 'border-slate-700 text-slate-300 hover:bg-slate-800')
  return (
    <Modal title="Sound" onClose={onClose}>
      <div className="two space-y-6 text-sm" data-sound>
        <div className="space-y-6">
          <label className="flex items-start gap-3">
            <input type="checkbox" className="mt-1 h-4 w-4 accent-sky-500" checked={s.even} onChange={(e) => setSound({ even: e.target.checked })} />
            <span>
              <span className="font-medium">Same volume for all songs</span>
              <span className="block text-slate-400">Goes by the loudness in the songs’ tags (ReplayGain). Loud songs are turned down.</span>
            </span>
          </label>
          <label className="flex items-center justify-between gap-3">
            <span>
              <span className="font-medium">Blend songs into each other</span>
              <span className="block text-slate-400">The next starts as this one goes quiet.</span>
            </span>
            <select value={s.blend} onChange={(e) => setSound({ blend: +e.target.value })} className="min-h-11 shrink-0 rounded-lg border border-slate-700 bg-slate-900 px-3">
              {FADES.map((n) => (
                <option key={n} value={n}>
                  {n ? `${n} seconds` : 'Off'}
                </option>
              ))}
            </select>
          </label>
        </div>
        <div role="group" aria-label="Equaliser" className="tall">
          <p className="mb-2 font-medium">Equaliser</p>
          <div className="mb-4 flex flex-wrap gap-2">
            {Object.entries(PRESETS).map(([k, p]) => (
              <button key={k} aria-pressed={same(p)} onClick={() => setSound({ eq: k === 'Flat' ? null : p })} className={chip(same(p))}>
                {k}
              </button>
            ))}
            {own.map(([k, p]) => (
              <span key={k} className={cx(chip(same(p)), 'flex items-center pr-1')}>
                <button aria-pressed={same(p)} onClick={() => setSound({ eq: p })} className="min-h-9">
                  {k}
                </button>
                <button aria-label={`Remove ${k}`} title={`Remove ${k}`} onClick={() => setSound({ own: Object.fromEntries(own.filter(([x]) => x !== k)) })} className="p-2 text-slate-400 hover:text-slate-100">
                  <X className="h-3.5 w-3.5" />
                </button>
              </span>
            ))}
          </div>
          <div className="flex justify-between gap-0.5">
            {BANDS.map((hz, i) => {
              const label = hz < 1000 ? `${hz} Hz` : `${hz / 1000} kHz`
              return (
                <label key={hz} className="flex min-w-0 flex-1 flex-col items-center gap-2 text-xs text-slate-400 tabular-nums">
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
                    aria-valuetext={`${eq[i]} dB`}
                    onChange={(e) => setSound({ eq: eq.map((v, j) => (j === i ? +e.target.value : v)) })}
                    onDoubleClick={() => setSound({ eq: eq.map((v, j) => (j === i ? 0 : v)) })}
                    className="h-40 w-full max-w-9 cursor-pointer touch-none accent-sky-500 [direction:rtl] [writing-mode:vertical-lr]"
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
              <Input aria-label="Name for this sound" placeholder="Keep it, as…" maxLength={30} value={name} onChange={(e) => setName(e.target.value)} />
              <Button type="submit" disabled={!name.trim()}>
                Save
              </Button>
            </form>
          )}
        </div>
        <p className="text-xs text-slate-500">Kept in this browser.</p>
      </div>
    </Modal>
  )
}
