import type { ReactNode } from 'react'
import { Minus, Plus } from 'lucide-react'
import { FONTS, MAX_SIZE, MIN_SIZE, SPACINGS, THEMES, type PageTheme, type ReaderPrefs } from '../lib/readerPrefs'
import { cx } from './ui'

function Choice<T extends string | number | boolean>({ label, value, options, onChange }: { label: string; value: T; options: [T, ReactNode][]; onChange: (v: T) => void }) {
  return (
    <div role="group" aria-label={label}>
      <p className="mb-1 text-side text-faint">{label}</p>
      <div className="flex rounded-control border border-edge p-0.5">
        {options.map(([v, text]) => (
          <button key={String(v)} aria-pressed={v === value} onClick={() => onChange(v)} className={cx('min-h-8 flex-1 rounded-mark px-2 text-read', v === value ? 'bg-edge text-ink' : 'text-soft hover:bg-lift')}>
            {text}
          </button>
        ))}
      </div>
    </div>
  )
}

export default function ReaderSettings({ prefs, set }: { prefs: ReaderPrefs; set: (p: Partial<ReaderPrefs>) => void }) {
  const size = (d: number) => set({ size: Math.min(MAX_SIZE, Math.max(MIN_SIZE, prefs.size + d)) })
  const step = 'flex min-h-9 flex-1 items-center justify-center rounded-control border border-edge text-soft hover:bg-lift disabled:opacity-40'
  return (
    <section aria-label="How the book looks" className="enter-menu absolute top-0 right-0 z-20 max-h-full w-80 max-w-full space-y-3 overflow-y-auto overscroll-contain rounded-bl-card border-b border-l border-edge bg-raised p-4 shadow-2xl">
      <Choice label="Reading" value={prefs.pages} onChange={(pages) => set({ pages })} options={[[false, 'Scroll'], [true, 'Pages']]} />
      <div role="group" aria-label="Colours">
        <p className="mb-1 text-side text-faint">Colours</p>
        <div className="grid grid-cols-7 gap-1.5">
          {(Object.entries(THEMES) as [Exclude<PageTheme, 'own'>, (typeof THEMES)['light']][]).map(([k, t]) => (
            <button
              key={k}
              title={t.label}
              aria-label={t.label}
              aria-pressed={prefs.theme === k}
              onClick={() => set({ theme: k })}
              style={{ background: t.bg, color: t.fg }}
              className={cx('h-9 rounded-control border-2 text-read', prefs.theme === k ? 'border-accent' : 'border-edge')}
            >
              Aa
            </button>
          ))}
          <button
            title="Your own"
            aria-label="Your own"
            aria-pressed={prefs.theme === 'own'}
            onClick={() => set({ theme: 'own' })}
            style={{ background: prefs.own.bg, color: prefs.own.fg }}
            className={cx('h-9 rounded-control border-2 border-dashed text-read', prefs.theme === 'own' ? 'border-accent' : 'border-faint')}
          >
            Aa
          </button>
        </div>
        {prefs.theme === 'own' && (
          <div className="mt-2 flex gap-4 text-read text-soft">
            {(['bg', 'fg'] as const).map((k) => (
              <label key={k} className="flex items-center gap-2">
                <input type="color" value={prefs.own[k]} onChange={(e) => set({ own: { ...prefs.own, [k]: e.target.value } })} className="h-8 w-10 rounded-mark border border-edge bg-transparent" />
                {k === 'bg' ? 'Page' : 'Letters'}
              </label>
            ))}
          </div>
        )}
      </div>
      <div role="group" aria-label="Letter size">
        <p className="mb-1 text-side text-faint">Letter size</p>
        <div className="flex items-center gap-2">
          <button className={step} aria-label="Smaller text" disabled={prefs.size <= MIN_SIZE} onClick={() => size(-10)}>
            <Minus className="h-4 w-4" />
          </button>
          <span className="w-14 text-center text-read text-soft tabular-nums">{prefs.size}%</span>
          <button className={step} aria-label="Larger text" disabled={prefs.size >= MAX_SIZE} onClick={() => size(10)}>
            <Plus className="h-4 w-4" />
          </button>
        </div>
      </div>
      <Choice label="Typeface" value={prefs.font} onChange={(font) => set({ font })} options={(Object.keys(FONTS) as ReaderPrefs['font'][]).map((f) => [f, <span style={{ fontFamily: FONTS[f].css }}>{FONTS[f].label}</span>])} />
      <Choice label="Between lines" value={prefs.spacing} onChange={(spacing) => set({ spacing })} options={SPACINGS.map((s, i) => [s, ['Close', 'Normal', 'Open'][i]])} />
      <Choice label="Length of the lines" value={prefs.width} onChange={(width) => set({ width })} options={[['narrow', 'Short'], ['normal', 'Normal'], ['wide', 'Long']]} />
      <Choice label="Right edge" value={prefs.justify} onChange={(justify) => set({ justify })} options={[[false, 'Ragged'], [true, 'Straight']]} />
      <label className="flex min-h-9 items-center gap-3 text-read text-soft">
        <input type="checkbox" className="h-4 w-4 accent-accent" checked={prefs.full} onChange={(e) => set({ full: e.target.checked })} />
        Open books in full screen
      </label>
      <p className="text-side text-faint">Kept in this browser.</p>
    </section>
  )
}
