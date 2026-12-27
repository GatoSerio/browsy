import { Pause, Play, Timer, X } from 'lucide-react'
import { pauseTimer, removeTimer, useTimers } from '../lib/timers'
import { cx } from './ui'
import { tr } from '../lib/i18n'

const clock = (s: number) => {
  s = Math.max(0, Math.ceil(s))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = s % 60
  return (h ? `${h}:${String(m).padStart(2, '0')}` : String(m)) + ':' + String(sec).padStart(2, '0')
}

export function TimerList({ className }: { className: string }) {
  const { list } = useTimers()
  if (!list.length) return null
  return (
    <div className={cx('flex flex-wrap gap-2 print:hidden', className)} role="group" aria-label={tr('Timers')}>
      {list.map((t) => {
        const left = t.endsAt === null ? t.left : (t.endsAt - Date.now()) / 1000
        return (
          <div key={t.id} className={cx('flex items-center gap-1 min-h-11 rounded-control pr-1 pl-2.5 text-read', t.rang ? 'bg-warn-wash text-warn' : 'bg-lift')}>
            <Timer className="mr-1 h-4 w-4 text-violet-300" />
            <span className="max-w-40 truncate text-soft">{t.label}</span>
            <span className="mx-1 font-mono font-semibold tabular-nums">{t.rang ? tr('Done') : clock(left)}</span>
            {!t.rang && (
              <button aria-label={`${t.endsAt === null ? tr('Resume') : tr('Pause')} ${t.label}`} onClick={() => pauseTimer(t.id)} className="rounded-mark p-1.5 text-faint hover:text-ink">
                {t.endsAt === null ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}
              </button>
            )}
            <button aria-label={`${t.rang ? tr('Dismiss') : tr('Cancel timer')} ${t.label}`} onClick={() => removeTimer(t.id)} className="rounded-mark p-1.5 text-faint hover:text-ink">
              <X className="h-4 w-4" />
            </button>
          </div>
        )
      })}
      <span className="sr-only" role="alert">
        {list
          .filter((t) => t.rang)
          .map((t) => tr('{label}: time’s up.', { label: t.label }))
          .join(' ')}
      </span>
    </div>
  )
}

// In a recipe: at the bottom, or in the middle of cooking mode.
export function TimerBar({ inline }: { inline?: boolean }) {
  return <TimerList className={inline ? 'justify-center' : 'sticky bottom-0 z-10 -mx-4 mt-6 border-t border-lift bg-ground/95 px-4 py-2 backdrop-blur'} />
}
