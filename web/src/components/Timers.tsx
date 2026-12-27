import { Pause, Play, Timer, X } from 'lucide-react'
import { pauseTimer, removeTimer, useTimers } from '../lib/timers'
import { cx } from './ui'

const clock = (s: number) => {
  s = Math.max(0, Math.ceil(s))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = s % 60
  return (h ? `${h}:${String(m).padStart(2, '0')}` : String(m)) + ':' + String(sec).padStart(2, '0')
}

function TimerList({ className }: { className: string }) {
  const { list } = useTimers()
  if (!list.length) return null
  return (
    <div className={cx('flex flex-wrap gap-2 print:hidden', className)} role="group" aria-label="Timers">
      {list.map((t) => {
        const left = t.endsAt === null ? t.left : (t.endsAt - Date.now()) / 1000
        return (
          <div key={t.id} className={cx('flex items-center gap-1 rounded-lg border py-0.5 pr-1 pl-2.5 text-sm', t.rang ? 'animate-pulse border-amber-500 bg-amber-950 text-amber-100' : 'border-slate-700 bg-slate-900')}>
            <Timer className="mr-1 h-4 w-4 text-violet-300" />
            <span className="max-w-40 truncate text-slate-300">{t.label}</span>
            <span className="mx-1 font-mono font-semibold tabular-nums">{t.rang ? 'Done' : clock(left)}</span>
            {!t.rang && (
              <button aria-label={`${t.endsAt === null ? 'Resume' : 'Pause'} ${t.label}`} onClick={() => pauseTimer(t.id)} className="rounded p-1.5 text-slate-400 hover:text-slate-100">
                {t.endsAt === null ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}
              </button>
            )}
            <button aria-label={`${t.rang ? 'Dismiss' : 'Cancel timer'} ${t.label}`} onClick={() => removeTimer(t.id)} className="rounded p-1.5 text-slate-400 hover:text-slate-100">
              <X className="h-4 w-4" />
            </button>
          </div>
        )
      })}
      <span className="sr-only" role="alert">
        {list
          .filter((t) => t.rang)
          .map((t) => `${t.label}: time’s up.`)
          .join(' ')}
      </span>
    </div>
  )
}

// In a recipe: at the bottom, or in the middle of cooking mode.
export function TimerBar({ inline }: { inline?: boolean }) {
  return <TimerList className={inline ? 'justify-center' : 'sticky bottom-0 z-10 -mx-4 mt-6 border-t border-slate-800 bg-slate-950/95 px-4 py-2 backdrop-blur'} />
}

// Anywhere else: floating over the page.
export function TimerDock() {
  const { list, shownHere } = useTimers()
  if (!list.length || shownHere) return null
  return <TimerList className="enter-rise fixed bottom-[calc(5rem+env(safe-area-inset-bottom)+var(--player-h,0px))] left-1/2 z-[70] w-max max-w-[calc(100vw-1.5rem)] -translate-x-1/2 justify-center rounded-xl border border-slate-700 bg-slate-950/95 p-2 text-slate-100 shadow-xl md:bottom-[calc(1rem+var(--player-h,0px))]" />
}
