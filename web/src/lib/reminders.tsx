import { useEffect, useMemo, useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { calendarsApi } from '../api'
import { errorText, useToast } from '../components/ui'
import { parseICS } from './ical'
import { mayNotify, notify } from './timers'
import { locale, tr } from './i18n'
import { count } from './counts'
import { HIDDEN_KEY, hiddenCalendars, pushAgain, pushKept, pushOff, pushOn, pushable } from './push'

export { HIDDEN_KEY }

// Reminders of calendar events and tasks. They are kept in the event itself, so
// phones and calendar apps ring by themselves. A browser does when asked to: the
// server tells it (lib/push), and where that can't be, it looks by itself
// while Browsy is open.

const MIN = 60_000
const DAY = 86_400_000
const ON_KEY = 'browsy.calendars.remind'
const DONE_KEY = 'browsy.calendars.reminded' // shown already, by any tab
const AHEAD = 31 // days read ahead: enough for "4 weeks before"
const LATE = 60 * MIN // after waking up, those of the last hour still show

export const TIMED_REMINDERS = [0, 5, 10, 15, 30, 60, 120, 1440, 2880, 10080]
// All-day events start at midnight: 9 in the morning is 540 minutes after.
export const DAY_REMINDERS = [-540, 360, 900, 2340, 9540]

const clock = (minutes: number) => new Date(2000, 0, 1, 0, minutes).toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' })

export function reminderText(m: number, allDay: boolean, task?: boolean): string {
  if (allDay) {
    const days = Math.ceil(m / 1440)
    const at = clock(days * 1440 - m)
    if (days <= 0) return tr('On the day at {at}', { at })
    return days % 7 === 0 ? tr('{days} before at {at}', { days: count(days / 7, 'week'), at }) : tr('{days} before at {at}', { days: count(days, 'day'), at })
  }
  if (m === 0) return task ? tr('When it is due') : tr('When it starts')
  const n = Math.abs(m)
  const long = n % 10080 === 0 ? count(n / 10080, 'week') : n % 1440 === 0 ? count(n / 1440, 'day') : n % 60 === 0 ? count(n / 60, 'hour') : count(n, 'minute')
  return m > 0 ? tr('{time} before', { time: long }) : task ? tr('{time} after it is due', { time: long }) : tr('{time} after it starts', { time: long })
}

// The nearest sensible reminder when an event becomes all-day, or stops being.
export function convertReminders(list: number[], allDay: boolean): number[] {
  const to = (m: number) => (allDay ? (m < 1440 ? -540 : Math.floor(m / 1440) * 1440 - 540) : m <= 0 ? 30 : Math.ceil(m / 1440) * 1440)
  return [...new Set(list.map(to))].sort((a, b) => a - b)
}

// ---- in this browser ----

type Here = 'closed' | 'open' | '' // it comes also with Browsy closed, only while it is open, or not at all
const listeners = new Set<() => void>()
const tell = () => listeners.forEach((f) => f())
const read = (): Here => {
  try {
    if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return ''
    return pushKept().remind ? 'closed' : localStorage.getItem(ON_KEY) === '1' ? 'open' : ''
  } catch {
    return ''
  }
}
export const useRemindHere = () =>
  useSyncExternalStore((f) => {
    listeners.add(f)
    return () => void listeners.delete(f)
  }, read)

// Answers with what went wrong, or nothing.
export async function setRemindHere(on: boolean): Promise<string | undefined> {
  const wrong = on ? await mayNotify() : undefined
  if (wrong) return wrong
  try {
    if (!on && pushKept().remind) await pushOff('remind')
    if (on && pushable()) {
      await pushOn('remind')
      on = false // the server does it
    }
  } catch (e) {
    if (!on) return errorText(e)
    // Some browsers have no service for it: then while Browsy is open.
  }
  localStorage.setItem(ON_KEY, on ? '1' : '0')
  tell()
}

// The server is told when other calendars are shown here.
let later = 0
export function hiddenChanged() {
  if (!pushKept().remind) return
  clearTimeout(later)
  later = window.setTimeout(() => void pushAgain(), 1500)
}

function done(): Record<string, number> {
  try {
    return JSON.parse(localStorage.getItem(DONE_KEY) ?? '{}') ?? {}
  } catch {
    return {}
  }
}

// Mounted once, while logged in.
export function EventReminders() {
  const here = useRemindHere()
  // Turned on before the server could do it.
  useEffect(() => {
    if (here === 'open' && pushable()) void setRemindHere(true)
  }, [here])
  return here === 'open' ? <Reminding /> : null
}

function Reminding() {
  const toast = useToast()
  const events = useQuery({
    // Under calendar-events: read again after a change made here.
    queryKey: ['calendar-events', 'reminders'],
    queryFn: () => calendarsApi.events(new Date(Date.now() - DAY), new Date(Date.now() + AHEAD * DAY)),
    refetchInterval: 10 * MIN,
    refetchIntervalInBackground: true,
  })
  const due = useMemo(() => {
    const now = Date.now()
    const window = { from: new Date(now - DAY), to: new Date(now + AHEAD * DAY) }
    const out: { key: string; at: number; calendar: number; title: string; body: string }[] = []
    for (const obj of events.data ?? []) {
      if (!obj.data.includes('VALARM')) continue
      for (const ev of parseICS(obj.data, new Date(), window).events) {
        if (ev.cancelled) continue
        const when = ev.start.toLocaleString(locale, ev.allDay ? { weekday: 'long', day: 'numeric', month: 'long' } : { weekday: 'long', day: 'numeric', month: 'long', hour: 'numeric', minute: '2-digit' })
        for (const m of ev.reminders ?? []) {
          const at = new Date(ev.start)
          // Whole days by the calendar: 9:00 stays 9:00 when the clocks change.
          if (ev.allDay) at.setMinutes(-m)
          else at.setTime(at.getTime() - m * MIN)
          // Nothing about what began a while ago (a day counts from its morning).
          if (!ev.allDay && m >= 0 && ev.start.getTime() < now - 10 * MIN) continue
          if (at.getTime() > now - LATE) out.push({ key: `${obj.calendar}|${ev.uid}|${ev.start.getTime()}|${m}`, at: at.getTime(), calendar: obj.calendar, title: ev.summary, body: [when, ev.location].filter(Boolean).join(' · ') })
        }
      }
    }
    return out.sort((a, b) => a.at - b.at)
  }, [events.data])

  useEffect(() => {
    const look = () => {
      const now = Date.now()
      const ready = due.filter((r) => r.at <= now && r.at > now - LATE)
      if (!ready.length) return
      const seen = done()
      const hidden = hiddenCalendars()
      const show = ready.filter((r) => !seen[r.key] && !hidden.includes(r.calendar))
      if (!show.length) return
      for (const r of show) seen[r.key] = now
      localStorage.setItem(DONE_KEY, JSON.stringify(Object.fromEntries(Object.entries(seen).filter(([, t]) => t > now - 2 * DAY))))
      for (const r of show) {
        void notify(r.title, r.body)
        if (!document.hidden) toast(`${r.title}: ${r.body}`)
      }
    }
    look()
    const id = setInterval(look, 10_000)
    return () => clearInterval(id)
  }, [due, toast])
  return null
}
