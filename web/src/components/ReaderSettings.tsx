import type { ReactNode } from 'react'
import { Minus, Plus } from 'lucide-react'
import { FONTS, MAX_SIZE, MIN_SIZE, SPACINGS, THEMES, type PageTheme, type ReaderPrefs } from '../lib/readerPrefs'
import { cx } from './ui'
import Choice from './Choice'
import { tr, trc } from '../lib/i18n'

function Pick<T extends string | number | boolean>(props: { label: string; value: T; options: [T, ReactNode][]; onChange: (v: T) => void }) {
  return (
    <div>
      <p className="mb-1 text-side text-faint">{props.label}</p>
      <Choice fill {...props} />
    </div>
  )
}

export default function ReaderSettings({ prefs, set }: { prefs: ReaderPrefs; set: (p: Partial<ReaderPrefs>) => void }) {
  const size = (d: number) => set({ size: Math.min(MAX_SIZE, Math.max(MIN_SIZE, prefs.size + d)) })
  const step = 'flex min-h-9 flex-1 items-center justify-center rounded-control border border-edge text-soft hover:bg-lift disabled:opacity-40'
  return (
    <section aria-label={tr('How the book looks')} className="enter-menu absolute top-0 right-0 z-20 max-h-full w-80 max-w-full space-y-3 overflow-y-auto overscroll-contain rounded-bl-card border-b border-l border-edge bg-raised p-4 shadow-2xl">
      <Pick label={tr('Reading')} value={prefs.pages} onChange={(pages) => set({ pages })} options={[[false, tr('Scroll')], [true, tr('Pages')]]} />
      <div role="group" aria-label={tr('Colours')}>
        <p className="mb-1 text-side text-faint">{tr('Colours')}</p>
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
            title={tr('Your own')}
            aria-label={tr('Your own')}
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
                {k === 'bg' ? tr('Page') : tr('Letters')}
              </label>
            ))}
          </div>
        )}
      </div>
      <div role="group" aria-label={tr('Letter size')}>
        <p className="mb-1 text-side text-faint">{tr('Letter size')}</p>
        <div className="flex items-center gap-2">
          <button className={step} aria-label={tr('Smaller text')} disabled={prefs.size <= MIN_SIZE} onClick={() => size(-10)}>
            <Minus className="h-4 w-4" />
          </button>
          <span className="w-14 text-center text-read text-soft tabular-nums">{prefs.size}%</span>
          <button className={step} aria-label={tr('Larger text')} disabled={prefs.size >= MAX_SIZE} onClick={() => size(10)}>
            <Plus className="h-4 w-4" />
          </button>
        </div>
      </div>
      <Pick label={tr('Typeface')} value={prefs.font} onChange={(font) => set({ font })} options={(Object.keys(FONTS) as ReaderPrefs['font'][]).map((f) => [f, <span style={{ fontFamily: FONTS[f].css }}>{FONTS[f].label}</span>])} />
      <Pick label={tr('Between lines')} value={prefs.spacing} onChange={(spacing) => set({ spacing })} options={SPACINGS.map((s, i) => [s, [trc('lines', 'Close'), tr('Normal'), trc('lines', 'Open')][i]])} />
      <Pick label={tr('Length of the lines')} value={prefs.width} onChange={(width) => set({ width })} options={[['narrow', tr('Short')], ['normal', tr('Normal')], ['wide', tr('Long')]]} />
      <Pick label={tr('Right edge')} value={prefs.justify} onChange={(justify) => set({ justify })} options={[[false, tr('Ragged')], [true, tr('Straight')]]} />
      <label className="flex min-h-9 items-center gap-3 text-read text-soft">
        <input type="checkbox" checked={prefs.full} onChange={(e) => set({ full: e.target.checked })} />
        {tr('Open books in full screen')}
      </label>
      <p className="text-side text-faint">{tr('Kept in this browser.')}</p>
    </section>
  )
}
