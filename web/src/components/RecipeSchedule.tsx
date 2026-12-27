import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Bell, BellOff, Smartphone, Timer } from 'lucide-react'
import { api } from '../api'
import { backSchedule, formatMinutes, stepSeconds, type Item, type Token } from '../lib/cooklang'
import { notify } from '../lib/timers'
import { Button, Modal, cx, errorText, useToast } from './ui'
import { locale, rich, tr, trn } from '../lib/i18n'
import { count } from '../lib/counts'

// A recipe's steps worked back from when it should be ready: the clock time
// each step starts. Steps take as long as their timers; those without one
// take a few minutes, which you can change. Reminders come from this browser
// while the page is open, or, for admins with alerts set up, from the server
// through ntfy, Telegram or email.

type Step = Extract<Item, { type: 'step' }>

const DEFAULT_KEY = 'browsy.recipe.stepMinutes'

// Reminders in this browser, kept while the page is open (even with the dialog closed).
const browserTimers = new Map<string, number[]>()

function plain(tokens: Token[]): string {
  return tokens
    .map((t) => (t.t === 'text' ? t.v : t.t === 'tm' ? [t.qty, t.unit].filter(Boolean).join(' ') || t.name : t.name))
    .join('')
    .replace(/\s+/g, ' ')
    .trim()
}

// Browsers wait at most 2^31 ms (about 24 days); longer and the wait ends at once.
const LONGEST_WAIT = 2 ** 31 - 1

const short = (s: string, n = 90) => (s.length > n ? s.slice(0, n - 1).trimEnd() + '…' : s)

// "datetime-local" values, in local time.
function toLocalInput(ms: number): string {
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

function clockLabel(ms: number, now: number): string {
  const d = new Date(ms)
  const time = d.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' })
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime()
  const diff = Math.round((day(d) - day(new Date(now))) / 86400000)
  if (diff === 0) return time
  if (diff === 1) return tr('Tomorrow {time}', { time })
  return `${d.toLocaleDateString(locale, { weekday: 'short', day: 'numeric', month: 'short' })} ${time}`
}

export default function RecipeSchedule({ title, steps, reminderKey, onClose }: { title: string; steps: Step[]; reminderKey?: string; onClose: () => void }) {
  const toast = useToast()
  const qc = useQueryClient()
  const group = reminderKey || title
  const [now] = useState(() => Date.now())
  const [defMin, setDefMin] = useState(() => {
    const v = Number(localStorage.getItem(DEFAULT_KEY))
    return Number.isFinite(v) && v >= 0 && v <= 600 && localStorage.getItem(DEFAULT_KEY) !== null ? v : 5
  })
  const timed = useMemo(() => steps.map(stepSeconds), [steps])
  const seconds = timed.map((s) => s || defMin * 60)
  const total = seconds.reduce((a, b) => a + b, 0)
  // At first: as soon as it can be, on the next quarter hour.
  const [ready, setReady] = useState(() => toLocalInput(Math.ceil((now + total * 1000) / 900000) * 900000))
  const readyMs = new Date(ready).getTime()
  const valid = Number.isFinite(readyMs)
  const plan = valid ? backSchedule(seconds, readyMs) : []
  const tooSoon = valid && plan.length > 0 && plan[0].start < Date.now() - 60000

  const server = useQuery({ queryKey: ['reminders'], queryFn: api.reminders, staleTime: 30_000 })
  const mine = (server.data?.reminders ?? []).filter((r) => r.group === group)
  const [inBrowser, setInBrowser] = useState(() => browserTimers.has(group))
  const [busy, setBusy] = useState(false)

  const reminders = () =>
    plan
      .map((p, i) => ({ at: p.start, title: tr('{title}: step {x}', { title, x: i + 1 }), body: short(plain(steps[i].tokens), 300) }))
      .concat(valid ? [{ at: readyMs, title: tr('{title} is ready', { title }), body: tr('The last step is done.') }] : [])
      .filter((r) => r.at > Date.now())

  const remindHere = async () => {
    if (typeof Notification === 'undefined') return toast(tr('This browser can’t show notifications'), 'error')
    const perm = Notification.permission === 'default' ? await Notification.requestPermission() : Notification.permission
    if (perm !== 'granted') return toast(tr('Notifications are blocked for this site in your browser'), 'error')
    const all = reminders()
    if (all.some((r) => r.at - Date.now() > LONGEST_WAIT)) return toast(tr('That’s too far ahead for a page to stay open; choose a time in the next three weeks'), 'error')
    clearHere()
    const ids = all.map((r) => window.setTimeout(() => void notify(r.title, r.body), r.at - Date.now()))
    browserTimers.set(group, ids)
    setInBrowser(true)
    toast(tr('{n} set, while this page stays open', { n: count(ids.length, 'reminder') }))
  }
  const clearHere = () => {
    browserTimers.get(group)?.forEach((id) => clearTimeout(id))
    browserTimers.delete(group)
    setInBrowser(false)
  }

  const remindServer = async () => {
    setBusy(true)
    try {
      const list = reminders()
      await api.setReminders(
        group,
        list.map((r) => ({ at: Math.floor(r.at / 1000), title: r.title, body: r.body })),
      )
      await qc.invalidateQueries({ queryKey: ['reminders'] })
      toast(tr('{n} set; they’ll come by {channels}', { n: count(list.length, 'reminder'), channels: server.data?.channels.join(', ') || tr('your alerts') }))
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy(false)
    }
  }
  const clearServer = async () => {
    setBusy(true)
    try {
      await api.clearReminders(group)
      await qc.invalidateQueries({ queryKey: ['reminders'] })
      toast(tr('Reminders cancelled'))
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={tr('Schedule')} onClose={onClose} wide>
      <div className="two space-y-3 text-read">
        <div className="space-y-3">
          <p className="text-faint">{tr('Choose when it should be ready, and see when to start each step. Steps take as long as their timers.')}</p>
          <div className="flex flex-wrap items-end gap-3">
            <label className="block">
              <span className="mb-1 block text-faint">{tr('Ready at')}</span>
              <input
                type="datetime-local"
                value={ready}
                onChange={(e) => setReady(e.target.value)}
                className="field"
              />
            </label>
            <label className="block">
              <span className="mb-1 block text-faint">{tr('Steps without a timer take')}</span>
              <span className="flex items-center gap-2">
                <input
                  type="number"
                  min={0}
                  max={600}
                  value={defMin}
                  onChange={(e) => {
                    const v = Math.max(0, Math.min(600, Math.round(Number(e.target.value) || 0)))
                    setDefMin(v)
                    localStorage.setItem(DEFAULT_KEY, String(v))
                  }}
                  aria-label={tr('Minutes for a step without a timer')}
                  className="h-10 w-20 rounded-control border border-edge bg-ground px-2 text-right text-base text-ink tabular-nums outline-none focus:border-accent sm:text-read"
                />
                {tr('min')}
              </span>
            </label>
          </div>
          <p className="text-faint">
            {rich('Start to finish: {time}', { time: <b className="text-soft">{formatMinutes(total / 60)}</b> })}
          </p>
          {tooSoon && (
            <p className="rounded-control bg-warn-wash px-3 py-2 text-warn" role="alert">
              {tr('That’s too soon: the first step would have started at {start}. Choose a later time.', { start: clockLabel(plan[0].start, now) })}
            </p>
          )}

        </div>
        {valid && (
          <ol className="tall relative ml-1 border-l border-edge pl-0" aria-label={tr('Timeline')}>
            {plan.map((p, i) => (
              <li key={i} className="relative pb-3 pl-5">
                <span className={cx('absolute top-1.5 -left-[5px] h-2.5 w-2.5 rounded-full', timed[i] ? 'bg-violet-400' : 'bg-faint')} />
                <div className="flex flex-wrap items-baseline gap-x-3">
                  <span className={cx('font-semibold tabular-nums', p.start < Date.now() ? 'text-faint' : 'text-ink')}>{clockLabel(p.start, now)}</span>
                  <span className="text-faint">{tr('Step {x}', { x: i + 1 })}</span>
                  <span className={cx('inline-flex items-center gap-1 text-side', timed[i] ? 'text-violet-300' : 'text-faint italic')}>
                    {timed[i] ? <Timer className="h-3 w-3" /> : null}
                    {seconds[i] ? formatMinutes(seconds[i] / 60) : tr('no time')}
                    {!timed[i] && tr(' (no timer)')}
                  </span>
                </div>
                <p className="mt-0.5 text-soft">{short(plain(steps[i].tokens))}</p>
              </li>
            ))}
            <li className="relative pl-5">
              <span className="absolute top-1 -left-[7px] h-3.5 w-3.5 rounded-full border-2 border-raised bg-good" />
              <span className="font-semibold text-good tabular-nums">{clockLabel(readyMs, now)}</span> <span className="text-soft">{tr('Ready')}</span>
            </li>
          </ol>
        )}

        <div className="space-y-2 border-t border-lift pt-3">
          <p className="font-medium text-soft">{tr('Reminders')}</p>
          <div className="flex flex-wrap gap-2">
            {inBrowser ? (
              <Button onClick={clearHere}>
                <BellOff className="h-4 w-4" /> {tr('Stop reminders in this browser')}
              </Button>
            ) : (
              <Button onClick={remindHere} disabled={!valid || tooSoon}>
                <Bell className="h-4 w-4" /> {tr('Remind me in this browser')}
              </Button>
            )}
            {server.data?.allowed && (
              <Button onClick={remindServer} busy={busy} disabled={!valid || tooSoon}>
                <Smartphone className="h-4 w-4" /> {mine.length ? tr('Send these instead') : tr('Send to my phone')}
              </Button>
            )}
          </div>
          <p className="text-side text-faint">
            {tr('Browser reminders come only while this page stays open.')}
            {server.data?.allowed && tr(' Phone reminders come from the server by {channels}, even with Browsy closed.', { channels: server.data.channels.join(', ') })}
          </p>
          {mine.length > 0 && (
            <p className="flex flex-wrap items-center gap-2 text-side text-faint">
              {trn(mine.length, '{n} reminder set on the server for this recipe; the next: {at}.', '{n} reminders set on the server for this recipe; the next: {at}.', { at: clockLabel(mine[0].at * 1000, now) })}
              <button onClick={clearServer} disabled={busy} className="text-accent hover:underline">
                {tr('Cancel them')}
              </button>
            </p>
          )}
        </div>
      </div>
    </Modal>
  )
}
