import { locale, tr, trc, trn } from './i18n'

// Calendars (iCalendar, .ics): the events, with repeating ones worked out
// for the coming two years.

export type CalEvent = {
  uid: string
  summary: string
  start: Date
  end?: Date
  allDay: boolean
  location?: string
  description?: string
  url?: string
  repeat?: string // "Every week on Monday", when it repeats
  cancelled?: boolean
  recurrenceId?: number // an edited occurrence: the start it replaces
  only?: string // one of a repeating event: which one, for the server
  reminders?: number[] // minutes before the start (below 0: after it)
}

type Prop = { name: string; params: Record<string, string>; value: string }

function unfold(text: string): string[] {
  const out: string[] = []
  for (const l of text.replace(/\r\n?/g, '\n').split('\n')) {
    if (/^[ \t]/.test(l) && out.length) out[out.length - 1] += l.slice(1)
    else if (l) out.push(l)
  }
  return out
}

function parseLine(line: string): Prop | null {
  let q = false
  for (let i = 0; i < line.length; i++) {
    if (line[i] === '"') q = !q
    else if (line[i] === ':' && !q) {
      const [name, ...ps] = line.slice(0, i).split(';')
      const params: Record<string, string> = {}
      for (const p of ps) {
        const eq = p.indexOf('=')
        if (eq > 0) params[p.slice(0, eq).toUpperCase()] = p.slice(eq + 1).replace(/"/g, '')
      }
      return { name: name.toUpperCase(), params, value: line.slice(i + 1) }
    }
  }
  return null
}

const text = (s: string) => s.replace(/\\([nN,;\\])/g, (_, c) => (c === 'n' || c === 'N' ? '\n' : c)).trim()

// The offset of a time zone at a moment, in milliseconds.
const formats = new Map<string, Intl.DateTimeFormat | null>()
function zoneOffset(zone: string, at: number): number | null {
  let f = formats.get(zone)
  if (f === undefined) {
    try {
      f = new Intl.DateTimeFormat('en-US', { timeZone: zone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' })
    } catch {
      f = null // not a zone browsers know: read as the reader's own time
    }
    formats.set(zone, f)
  }
  if (!f) return null
  const p = Object.fromEntries(f.formatToParts(new Date(at)).map((x) => [x.type, x.value]))
  return Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour, +p.minute, +p.second) - at
}

const HERE = Intl.DateTimeFormat().resolvedOptions().timeZone

// A time as the clock on the wall shows it, kept as if it were UTC so that
// adding days never meets a clock change, and the zone that clock is in
// ('' for the reader's own).
type Wall = { wall: number; zone: string; allDay: boolean }

function parseWall(p: Prop): Wall | null {
  const m = p.value.trim().match(/^(\d{4})(\d{2})(\d{2})(?:T(\d{2})(\d{2})(\d{2})?(Z)?)?$/)
  if (!m) return null
  const wall = Date.UTC(+m[1], +m[2] - 1, +m[3], +(m[4] ?? 0), +(m[5] ?? 0), +(m[6] ?? 0))
  if (m[4] === undefined) return { wall, zone: '', allDay: true }
  const zone = m[7] ? 'UTC' : (p.params.TZID ?? '')
  return { wall, zone: zone === HERE ? '' : zone, allDay: false }
}

// The moment a wall clock shows a time.
function moment(wall: number, zone: string): Date {
  if (zone === 'UTC') return new Date(wall)
  // Guess, then correct once (enough except within the hour a clock change skips).
  const o1 = zone ? zoneOffset(zone, wall) : null
  if (o1 !== null) return new Date(wall - (zoneOffset(zone, wall - o1) ?? o1))
  const d = new Date(wall)
  return new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate(), d.getUTCHours(), d.getUTCMinutes(), d.getUTCSeconds())
}

// parseTime reads 20250101, 20250101T093000 (local or in TZID) and
// 20250101T093000Z.
function parseTime(p: Prop): { date: Date; allDay: boolean } | null {
  const w = parseWall(p)
  return w && { date: moment(w.wall, w.zone), allDay: w.allDay }
}

const DAY = 86_400_000
const DAYS: Record<string, number> = { SU: 0, MO: 1, TU: 2, WE: 3, TH: 4, FR: 5, SA: 6 }
const dayName = (n: number) => new Date(2024, 0, 7 + n).toLocaleDateString(locale, { weekday: 'long' })

type Rule = {
  freq: string
  interval: number
  count?: number
  until?: Date
  untilDay?: number // when UNTIL is a day: its wall clock, that day included
  byDay: { day: number; nth: number }[] // "2MO": the second Monday; nth 0: every one
  byMonthDay: number[]
  byMonth: number[]
  bySetPos: number[]
  weekStart: number
}

function parseRule(v: string): Rule | null {
  const r: Record<string, string> = {}
  for (const kv of v.split(';')) {
    const [k, val] = kv.split('=')
    if (k && val) r[k.toUpperCase()] = val.toUpperCase()
  }
  if (!r.FREQ) return null
  const numbers = (s?: string) => (s ?? '').split(',').map(Number).filter((n) => n && Number.isInteger(n))
  const until = r.UNTIL ? parseWall({ name: 'UNTIL', params: {}, value: r.UNTIL }) : null
  return {
    freq: r.FREQ,
    interval: Math.max(1, +(r.INTERVAL ?? 1) || 1),
    count: r.COUNT ? +r.COUNT : undefined,
    until: until ? moment(until.wall, until.zone) : undefined,
    untilDay: until?.allDay ? until.wall : undefined,
    byDay: (r.BYDAY ?? '').split(',').flatMap((d) => {
      const m = d.trim().match(/^([+-]?\d+)?([A-Z]{2})$/)
      return m && DAYS[m[2]] !== undefined ? [{ day: DAYS[m[2]], nth: +(m[1] ?? 0) }] : []
    }),
    byMonthDay: numbers(r.BYMONTHDAY),
    byMonth: numbers(r.BYMONTH),
    bySetPos: numbers(r.BYSETPOS),
    weekStart: DAYS[r.WKST] ?? 1,
  }
}

// "the first Monday": two of each, as in some languages the word before the
// day depends on the day.
const NTH: Record<number, [string, string]> = {
  1: [trc('Monday', 'the first {day}'), trc('Saturday', 'the first {day}')],
  2: [trc('Monday', 'the second {day}'), trc('Saturday', 'the second {day}')],
  3: [trc('Monday', 'the third {day}'), trc('Saturday', 'the third {day}')],
  4: [trc('Monday', 'the fourth {day}'), trc('Saturday', 'the fourth {day}')],
  5: [trc('Monday', 'the fifth {day}'), trc('Saturday', 'the fifth {day}')],
  [-1]: [trc('Monday', 'the last {day}'), trc('Saturday', 'the last {day}')],
  [-2]: [trc('Monday', 'the second last {day}'), trc('Saturday', 'the second last {day}')],
}
const nthDay = (nth: number, day: number) => (NTH[nth]?.[day === 0 || day === 6 ? 1 : 0] ?? `${nth}. {day}`).replace('{day}', dayName(day))

const EVERY: Record<string, (n: number) => string> = {
  DAILY: (n) => trn(n, 'Every day', 'Every {n} days'),
  WEEKLY: (n) => trn(n, 'Every week', 'Every {n} weeks'),
  MONTHLY: (n) => trn(n, 'Every month', 'Every {n} months'),
  YEARLY: (n) => trn(n, 'Every year', 'Every {n} years'),
}

function describe(r: Rule, start: number): string {
  let s = EVERY[r.freq]?.(r.interval) ?? r.freq.toLowerCase()
  const days = r.byDay.map((d) => (d.nth ? nthDay(d.nth, d.day) : dayName(d.day))).join(', ')
  const nth = r.bySetPos.length === 1 ? r.bySetPos[0] : 0
  if (r.freq === 'WEEKLY') s += tr(' on {days}', { days: days || dayName(new Date(start).getUTCDay()) })
  else if (days && nth) s += nth === -1 ? tr(' on the last of {days}', { days }) : nth === -2 ? tr(' on the second last of {days}', { days }) : tr(' on number {nth} of {days}', { nth, days })
  else if (days) s += tr(' on {days}', { days })
  if (r.count) s += trn(r.count, ', once', ', {n} times')
  if (r.until) s += tr(', until {date}', { date: r.until.toLocaleDateString(locale) })
  return s
}

// The days (at midnight, as wall clocks) a rule picks in one month.
function daysOfMonth(r: Rule, y: number, m: number, startDay: number): number[] {
  const first = Date.UTC(y, m, 1)
  const last = new Date(Date.UTC(y, m + 1, 0)).getUTCDate()
  const all = Array.from({ length: last }, (_, i) => i + 1)
  const weekday = (d: number) => new Date(first + (d - 1) * DAY).getUTCDay()
  let picked: number[]
  if (r.byMonthDay.length) {
    picked = all.filter((d) => r.byMonthDay.includes(d) || r.byMonthDay.includes(d - last - 1))
    if (r.byDay.length) picked = picked.filter((d) => r.byDay.some((b) => b.day === weekday(d)))
  } else if (r.byDay.length)
    picked = all.filter((d) => r.byDay.some((b) => b.day === weekday(d) && (!b.nth || b.nth === Math.ceil(d / 7) || b.nth === -Math.ceil((last - d + 1) / 7))))
  else picked = all.filter((d) => d === startDay) // the 31st only in months that have one
  return picked.map((d) => first + (d - 1) * DAY)
}

// occurrences lists the starts (wall clocks) of a repeating event, in order,
// up to the horizon. Those before from are counted (for COUNT) but left out.
function occurrences(start: Wall, r: Rule, horizon: Date, except: Set<number>, from?: Date): { wall: number; at: Date }[] {
  const out: { wall: number; at: Date }[] = []
  const s = new Date(start.wall)
  const day0 = Date.UTC(s.getUTCFullYear(), s.getUTCMonth(), s.getUTCDate())
  const clock = start.wall - day0
  // Wall clocks are within a day or so of the moments they stand for:
  // the exact moment is only worked out near the limits and for the result.
  const NEAR = 2 * DAY
  const end = Math.min(horizon.getTime(), r.untilDay !== undefined ? Infinity : (r.until?.getTime() ?? Infinity))
  let n = 0
  // Answers whether to go on.
  const add = (day: number) => {
    const wall = day + clock
    if (wall < start.wall) return true
    if (r.untilDay !== undefined && day > r.untilDay) return false
    if (wall > end + NEAR) return false
    if (!from || wall >= from.getTime() - NEAR) {
      const at = moment(wall, start.zone)
      if (at.getTime() > end) return false
      if (!except.has(at.getTime()) && !(from && at < from)) out.push({ wall, at })
    }
    n++
    return !(r.count && n >= r.count)
  }
  const inMonth = (day: number) => !r.byMonth.length || r.byMonth.includes(new Date(day).getUTCMonth() + 1)
  for (let i = 0; i < 50000 && out.length < 1000; i++) {
    let days: number[]
    let period: number // when this round begins
    switch (r.freq) {
      case 'DAILY':
        period = day0 + i * r.interval * DAY
        days = [period].filter((d) => inMonth(d) && (!r.byDay.length || r.byDay.some((b) => b.day === new Date(d).getUTCDay())))
        break
      case 'WEEKLY': {
        // The week holding the start, moved on i intervals; then its days.
        period = day0 - ((s.getUTCDay() - r.weekStart + 7) % 7) * DAY + i * 7 * r.interval * DAY
        const on = r.byDay.length ? r.byDay.map((b) => b.day) : [s.getUTCDay()]
        days = Array.from({ length: 7 }, (_, d) => period + d * DAY).filter((d) => on.includes(new Date(d).getUTCDay()) && inMonth(d))
        break
      }
      case 'MONTHLY': {
        period = Date.UTC(s.getUTCFullYear(), s.getUTCMonth() + i * r.interval, 1)
        const m = new Date(period)
        days = inMonth(period) ? daysOfMonth(r, m.getUTCFullYear(), m.getUTCMonth(), s.getUTCDate()) : []
        break
      }
      case 'YEARLY': {
        const y = s.getUTCFullYear() + i * r.interval
        period = Date.UTC(y, 0, 1)
        const months = r.byMonth.length ? [...r.byMonth].sort((a, b) => a - b).map((m) => m - 1) : [s.getUTCMonth()]
        days = months.flatMap((m) => daysOfMonth(r, y, m, s.getUTCDate()))
        break
      }
      default:
        return out
    }
    if (r.bySetPos.length) days = days.filter((_, k) => r.bySetPos.includes(k + 1) || r.bySetPos.includes(k - days.length))
    for (const d of days) if (!add(d)) return out
    if (period > end + NEAR) break
  }
  return out
}

// window: only the repeats that may fall in it (default: from the start to
// two years from now).
export type Window = { from: Date; to: Date }

// An alarm that a person can be reminded by here: a message or a sound, some
// time from the start. In minutes before it, as internal/api reminderOf.
function reminderOf(alarm: Prop[]): number | null {
  const t = alarm.find((p) => p.name === 'TRIGGER')
  const action = alarm.find((p) => p.name === 'ACTION')?.value.toUpperCase()
  if (!t || t.params.RELATED?.toUpperCase() === 'END' || (action !== 'DISPLAY' && action !== 'AUDIO')) return null
  const m = t.value.trim().match(/^([+-])?P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$/)
  if (!m) return null
  const n = (i: number) => +(m[i] ?? 0)
  const minutes = (n(2) * 7 + n(3)) * 1440 + n(4) * 60 + n(5) + n(6) / 60
  return Number.isInteger(minutes) ? (m[1] === '-' ? minutes : -minutes) || 0 : null
}

export function parseICS(input: string, now = new Date(), window?: Window): { name?: string; events: CalEvent[] } {
  const events: CalEvent[] = []
  let name: string | undefined
  let cur: Prop[] | null = null
  let alarm: Prop[] = []
  let reminders: number[] = []
  let depth = 0
  for (const l of unfold(input)) {
    const p = parseLine(l)
    if (!p) continue
    if (p.name === 'X-WR-CALNAME' && !cur) name = text(p.value)
    if (p.name === 'BEGIN') {
      if (p.value.toUpperCase() === 'VEVENT' && !cur) {
        cur = []
        reminders = []
        depth = 0
      } else if (cur && depth++ === 0) alarm = [] // an alarm inside the event
      continue
    }
    if (p.name === 'END' && cur) {
      if (depth > 0) {
        const m = --depth === 0 ? reminderOf(alarm) : null
        if (m !== null) reminders.push(m)
      } else {
        const of = reminders.length ? [...new Set(reminders)].sort((a, b) => a - b) : undefined
        for (const e of toEvents(cur, now, window)) events.push(of ? { ...e, reminders: of } : e)
        cur = null
      }
      continue
    }
    if (cur && depth === 0) cur.push(p)
    else if (cur && depth === 1) alarm.push(p)
  }
  // An edited occurrence (RECURRENCE-ID) replaces the one worked out.
  const edited = new Set(events.filter((e) => e.recurrenceId !== undefined).map((e) => `${e.uid}|${e.recurrenceId}`))
  const seen = new Map<string, CalEvent>()
  for (const e of events) {
    if (e.recurrenceId === undefined && edited.has(`${e.uid}|${e.start.getTime()}`)) continue
    seen.set(`${e.uid}|${e.start.getTime()}|${e.recurrenceId ?? ''}`, e)
  }
  return { name, events: [...seen.values()].sort((a, b) => a.start.getTime() - b.start.getTime()) }
}

function toEvents(props: Prop[], now: Date, window?: Window): CalEvent[] {
  const get = (n: string) => props.find((p) => p.name === n)
  const wall = get('DTSTART') && parseWall(get('DTSTART')!)
  if (!wall) return []
  const s = { date: moment(wall.wall, wall.zone), allDay: wall.allDay }
  let end = get('DTEND') && parseTime(get('DTEND')!)?.date
  const dur = get('DURATION')?.value.match(/^P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$/)
  if (!end && dur) end = new Date(s.date.getTime() + ((+(dur[1] ?? 0) * 7 + +(dur[2] ?? 0)) * 86400 + +(dur[3] ?? 0) * 3600 + +(dur[4] ?? 0) * 60 + +(dur[5] ?? 0)) * 1000)
  const length = end ? end.getTime() - s.date.getTime() : 0
  const base: CalEvent = {
    uid: get('UID')?.value ?? Math.random().toString(36),
    summary: get('SUMMARY') ? text(get('SUMMARY')!.value) : tr('(No title)'),
    start: s.date,
    end: end || undefined,
    allDay: s.allDay,
    location: get('LOCATION') ? text(get('LOCATION')!.value) || undefined : undefined,
    description: get('DESCRIPTION') ? text(get('DESCRIPTION')!.value) || undefined : undefined,
    url: get('URL')?.value,
    cancelled: get('STATUS')?.value.toUpperCase() === 'CANCELLED',
  }
  const recurId = get('RECURRENCE-ID') && parseTime(get('RECURRENCE-ID')!)
  // Which one it is: a day, or a moment.
  const only = (allDay: boolean, wall: number, at: Date) => (allDay ? new Date(wall).toISOString().slice(0, 10) : at.toISOString().replace(/\.\d+/, ''))
  if (recurId) {
    const id = parseWall(get('RECURRENCE-ID')!)!
    return [{ ...base, recurrenceId: recurId.date.getTime(), only: only(id.allDay, id.wall, recurId.date) }]
  }
  const rr = get('RRULE') && parseRule(get('RRULE')!.value)
  const rdates = props.filter((p) => p.name === 'RDATE').flatMap((p) => p.value.split(',').map((v) => parseWall({ ...p, value: v.split('/')[0] })))
  if (!rr && !rdates.length) return [base]
  const except = new Set(
    props
      .filter((p) => p.name === 'EXDATE')
      .flatMap((p) => p.value.split(',').map((v) => parseTime({ ...p, value: v })?.date.getTime()))
      .filter((t): t is number => t !== undefined),
  )
  const horizon = window?.to ?? new Date(now.getFullYear() + 2, now.getMonth(), now.getDate())
  const repeat = rr ? describe(rr, wall.wall) : tr('On chosen dates')
  // An occurrence that starts before the window may still run into it.
  const from = window && new Date(window.from.getTime() - length - DAY)
  const starts = rr ? occurrences(wall, rr, horizon, except, from) : [{ wall: wall.wall, at: s.date }].filter((o) => !except.has(o.at.getTime()))
  for (const w of rdates) {
    if (!w) continue
    const at = moment(w.wall, w.zone)
    if (at <= horizon && !(from && at < from) && !except.has(at.getTime()) && !starts.some((o) => o.at.getTime() === at.getTime())) starts.push({ wall: w.wall, at })
  }
  // Days are counted as days: one that begins or ends on a clock change has
  // 23 or 25 hours, and the others don't.
  const days = Math.round(length / DAY)
  const endOf = (o: { wall: number; at: Date }) => (!length ? undefined : s.allDay ? moment(o.wall + days * DAY, '') : new Date(o.at.getTime() + length))
  return starts.map((o) => ({ ...base, start: o.at, end: endOf(o), repeat, only: only(s.allDay, o.wall, o.at) }))
}

// The event as a form shows it: the main event of an .ics (not its edited
// occurrences), and whether its repeat is one the form can show.
export type EventForm = {
  summary: string
  location: string
  description: string
  allDay: boolean
  start: Date
  end?: Date
  repeat: '' | 'DAILY' | 'WEEKLY' | 'MONTHLY' | 'YEARLY' | 'KEEP'
  interval: number
  until?: Date
  repeatText?: string // for KEEP: what the other app set
  reminders?: number[] // as in CalEvent
}

export function readEvent(input: string): EventForm | null {
  let cur: Prop[] | null = null
  let alarm: Prop[] = []
  let reminders: number[] = []
  let depth = 0
  for (const l of unfold(input)) {
    const p = parseLine(l)
    if (!p) continue
    if (p.name === 'BEGIN') {
      if (p.value.toUpperCase() === 'VEVENT' && !cur) [cur, reminders, depth] = [[], [], 0]
      else if (cur && depth++ === 0) alarm = []
      continue
    }
    if (p.name === 'END' && cur) {
      if (depth > 0) {
        const m = --depth === 0 ? reminderOf(alarm) : null
        if (m !== null) reminders.push(m)
        continue
      }
      if (!cur.some((x) => x.name === 'RECURRENCE-ID')) {
        const f = formOf(cur)
        return f && { ...f, reminders: [...new Set(reminders)].sort((a, b) => a - b) }
      }
      cur = null
      continue
    }
    if (cur && depth === 0) cur.push(p)
    else if (cur && depth === 1) alarm.push(p)
  }
  return null
}

function formOf(props: Prop[]): EventForm | null {
  const get = (n: string) => props.find((p) => p.name === n)
  const s = get('DTSTART') && parseTime(get('DTSTART')!)
  if (!s) return null
  const [ev] = toEvents(props.filter((p) => p.name !== 'RRULE'), new Date())
  const f: EventForm = {
    summary: get('SUMMARY') ? text(get('SUMMARY')!.value) : '',
    location: ev?.location ?? '',
    description: ev?.description ?? '',
    allDay: s.allDay,
    start: s.date,
    end: ev?.end,
    repeat: '',
    interval: 1,
  }
  const raw = get('RRULE')?.value
  const rr = raw && parseRule(raw)
  if (!rr) return f
  f.repeatText = describe(rr, parseWall(get('DTSTART')!)!.wall)
  const keys = raw!.split(';').map((kv) => kv.split('=')[0].toUpperCase())
  const simple = ['DAILY', 'WEEKLY', 'MONTHLY', 'YEARLY'].includes(rr.freq) && keys.every((k) => ['FREQ', 'INTERVAL', 'UNTIL', 'WKST'].includes(k)) && !props.some((p) => p.name === 'RDATE')
  if (!simple) {
    f.repeat = 'KEEP'
    return f
  }
  f.repeat = rr.freq as EventForm['repeat']
  f.interval = rr.interval
  f.until = rr.until
  return f
}
