import { useEffect, useMemo, useRef, useState } from 'react'
import { copyText } from '../lib/clipboard'
import { useNavigate, useSearchParams } from 'react-router'
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query'
import { Bell, CalendarDays, ChevronLeft, ChevronRight, Columns3, Copy, List, Square, Lock, Plus, Repeat, Settings, Smartphone, Trash2, Users, X } from 'lucide-react'
import { api, calendarsApi, ApiError, type CalObject, type Calendar, type CalendarList, type EventInput, type User } from '../api'
import { parseICS, readEvent, type CalEvent } from '../lib/ical'
import { useEventDrag, type Drag, type Grab } from '../lib/calendarDrag'
import { DAY_REMINDERS, HIDDEN_KEY, TIMED_REMINDERS, convertReminders, reminderText, setRemindHere, useRemindHere } from '../lib/reminders'
import PageHeader from '../components/PageHeader'
import { Button, Field, IconButton, Input, LoadError, Modal, Waiting, cx, errorText, useDialogs, useToast } from '../components/ui'
import Choice from '../components/Choice'
import { shortDay } from '../lib/format'
import { locale, rich, tr, trn } from '../lib/i18n'
import { modulesFor, type PartCalendar } from '../modules'

// One showing of an event: a repeat is one occurrence each time.
// to: where one of a part of Browsy leads, which isn't changed here.
type Occ = { ev: CalEvent; obj: CalObject; cal: Calendar; end: Date; to?: string }

// The calendar of a part (the episodes of Movies) as one of the others.
const asCalendar = (c: PartCalendar): Calendar => ({ id: c.id, name: c.name, color: c.color, ownerId: 0, owner: '', slug: '', description: '', order: 0, components: [], access: 'read', events: 0, caldav: '' })

const DAY = 86_400_000
const COLORS = ['#0ea5e9', '#22c55e', '#eab308', '#f97316', '#ef4444', '#ec4899', '#a855f7', '#64748b']
const TZ = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const LAST_KEY = 'browsy.calendars.last' // where the last new event went

const pad = (n: number) => String(n).padStart(2, '0')
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
const hm = (d: Date) => `${pad(d.getHours())}:${pad(d.getMinutes())}`
const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate())
const addDays = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n)
const sameDay = (a: Date, b: Date) => ymd(a) === ymd(b)
const fromYmd = (s: string) => {
  const [y, m, d] = s.split('-').map(Number)
  return new Date(y, m - 1, d)
}
// Weeks start on Monday.
const weekStart = (d: Date) => addDays(dayStart(d), -((d.getDay() + 6) % 7))
// Hours since midnight as the clock shows them, so the days of a clock change
// (23 or 25 hours long) line up with the hours down the side.
const clockHours = (d: Date) => d.getHours() + d.getMinutes() / 60
// Black or white, whichever reads better on a colour.
const inkOn = (hex: string) => {
  const m = /^#?([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})/i.exec(hex)
  if (!m) return '#000'
  const [r, g, b] = m.slice(1).map((x) => (parseInt(x, 16) / 255) ** 2.2)
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.18 ? '#000' : '#fff'
}
const timeText = (d: Date) => d.toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' })

// Times as the clock shows them, kept as if they were UTC: moving an event by
// days and hours never meets a clock change.
const wall = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate(), d.getHours(), d.getMinutes())
const wallText = (ms: number, allDay: boolean) => new Date(ms).toISOString().slice(0, allDay ? 10 : 16)

const isLong = (o: Occ) => o.ev.allDay || o.end.getTime() - o.ev.start.getTime() >= DAY

// What a drag needs to know of an event picked up on a day: its hours too,
// in the week and day views.
type GrabEvent = (e: React.PointerEvent, o: Occ, day: Date, hours?: boolean) => void

// An event with other dates, for the server. The first is what changes: this
// one of a repeating event, or the event itself.
function movedInput(o: Occ, by: number, scope: 'one' | 'all'): EventInput | null {
  const form = readEvent(o.obj.data)
  if (!form) return null
  const alone = scope === 'one' && o.ev.only
  const from = alone ? o.ev : form
  const { start, allDay } = from
  const end = from.end && from.end > start ? from.end : allDay ? addDays(start, 1) : start
  return {
    name: o.obj.name,
    etag: o.obj.etag,
    summary: alone ? o.ev.summary : form.summary || tr('(No title)'),
    location: from.location ?? '',
    description: from.description ?? '',
    allDay,
    start: wallText(wall(start) + by, allDay),
    end: wallText(wall(allDay ? addDays(end, -1) : end) + by, allDay),
    tz: TZ,
    repeat: alone ? '' : form.repeat,
    interval: form.interval,
    until: !alone && form.repeat && form.repeat !== 'KEEP' && form.until ? ymd(form.until) : '',
    only: alone || undefined,
  }
}

type View = 'month' | 'week' | 'day' | 'agenda'
const VIEWS: [View, string, typeof List][] = [
  ['month', tr('Month'), CalendarDays],
  ['week', tr('Week'), Columns3],
  ['day', tr('Day'), Square],
  ['agenda', tr('List'), List],
]

// "December 14 – 20, 2026" in the reader's own language.
function weekTitle(a: Date, b: Date) {
  const f = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'long', year: 'numeric' })
  return f.formatRange(a, b)
}

function loadHidden(): Set<number> {
  try {
    return new Set(JSON.parse(localStorage.getItem(HIDDEN_KEY) ?? '[]'))
  } catch {
    return new Set()
  }
}

export default function CalendarPage({ user }: { user: User }) {
  const [params] = useSearchParams()
  const asked = params.get('day') ?? '' // a link to a day
  const [first] = useState(() => (/^\d{4}-\d\d-\d\d$/.test(asked) ? fromYmd(asked) : dayStart(new Date())))
  const [cursor, setCursor] = useState(() => new Date(first.getFullYear(), first.getMonth(), 1))
  const [view, setView] = useState<View>(() => {
    const v = localStorage.getItem('browsy.calendars.view') as View | null
    return v && VIEWS.some(([k]) => k === v) ? v : 'month'
  })
  const [selected, setSelectedRaw] = useState(first)
  const [hidden, setHidden] = useState(loadHidden)
  const [editing, setEditing] = useState<{ occ?: Occ; day?: Date; timed?: boolean } | null>(null)
  // The month shown follows the day picked in the week and day views.
  const setSelected = (d: Date) => {
    setSelectedRaw(dayStart(d))
    setCursor(new Date(d.getFullYear(), d.getMonth(), 1))
  }
  const [settings, setSettings] = useState<Calendar | 'new' | null>(null)
  const [connect, setConnect] = useState(false)

  useEffect(() => localStorage.setItem(HIDDEN_KEY, JSON.stringify([...hidden])), [hidden])
  useEffect(() => localStorage.setItem('browsy.calendars.view', view), [view])

  const list = useQuery({ queryKey: ['calendars'], queryFn: calendarsApi.list })
  const gridFrom = weekStart(cursor)
  const [from, to] =
    view === 'month' ? [gridFrom, addDays(gridFrom, 42)]
    : view === 'week' ? [weekStart(selected), addDays(weekStart(selected), 7)]
    : view === 'day' ? [selected, addDays(selected, 1)]
    : [cursor, new Date(cursor.getFullYear(), cursor.getMonth() + 1, 1)]
  const events = useQuery({
    queryKey: ['calendar-events', from.getTime(), to.getTime()],
    queryFn: () => calendarsApi.events(from, to),
    placeholderData: (prev) => prev,
    enabled: !!list.data,
  })

  // What the parts of Browsy have by day, each with its switch.
  const parts = useMemo(() => modulesFor(user).flatMap((m) => m.calendar ?? []), [user])
  const own = useQueries({
    queries: parts.map((c) => ({
      queryKey: ['calendar-parts', c.id, ymd(from), ymd(to)],
      queryFn: () => c.load(ymd(from), ymd(addDays(to, -1))),
      enabled: !hidden.has(c.id),
      staleTime: 60_000,
    })),
  })
  const navigate = useNavigate()
  const openOcc = (o: Occ) => (o.to ? navigate(o.to) : setEditing({ occ: o }))

  // ---- moving an event by dragging it ----
  const qc = useQueryClient()
  const toast = useToast()
  const [asking, setAsking] = useState<{ o: Occ; day: boolean; answer: (s: 'one' | 'all' | null) => void } | null>(null)
  const { drag, grab, area } = useEventDrag<Occ>(async (d) => {
    const o = d.item
    const by = Date.parse(d.toDay) - Date.parse(d.startDay) + ((d.toMin ?? 0) - (d.startMin ?? 0)) * 60_000
    const scope = o.ev.only ? await new Promise<'one' | 'all' | null>((answer) => setAsking({ o, day: d.toDay !== d.startDay, answer })) : 'all'
    setAsking(null)
    const input = scope && movedInput(o, by, scope)
    if (!input) return
    const back = movedInput(o, 0, scope)!
    try {
      const saved = await calendarsApi.saveEvent(o.cal.id, input)
      const to = new Date(`${d.toDay}T00:00`)
      if (d.toMin !== null) to.setHours(0, d.toMin)
      const where = to.toLocaleString(locale, { weekday: 'long', day: 'numeric', month: 'long', ...(d.toMin !== null ? { hour: 'numeric', minute: '2-digit' } : {}) })
      toast(tr('“{summary}” moved to {where}', { summary: o.ev.summary, where }), 'info', {
        label: tr('Undo'),
        run: () =>
          void calendarsApi
            .saveEvent(o.cal.id, { ...back, etag: saved.etag })
            .catch((err) => toast(err instanceof ApiError && err.status === 412 ? tr('This event was changed since, so it stays where it is.') : errorText(err), 'error'))
            .finally(() => qc.invalidateQueries({ queryKey: ['calendar-events'] })),
      })
    } catch (err) {
      toast(err instanceof ApiError && err.status === 412 ? tr('This event was changed elsewhere meanwhile, so it wasn’t moved.') : errorText(err), 'error')
    }
    await qc.invalidateQueries({ queryKey: ['calendar-events'] })
  })
  const onGrab: GrabEvent = (e, o, day, hours) => {
    if (o.cal.access === 'read' || !readEvent(o.obj.data)) return
    const g: Grab<Occ> = { item: o, day: ymd(day), startDay: ymd(o.ev.start), startMin: hours ? Math.round(clockHours(o.ev.start) * 60) : null }
    grab(e, g)
  }

  const cals = useMemo(() => new Map((list.data?.calendars ?? []).map((c) => [c.id, c])), [list.data])
  const occs = useMemo(() => {
    const out: Occ[] = []
    for (const obj of events.data ?? []) {
      const cal = cals.get(obj.calendar)
      if (!cal || hidden.has(cal.id) || obj.component !== 'VEVENT') continue
      for (const ev of parseICS(obj.data, new Date(), { from, to }).events) {
        const end = ev.end && ev.end > ev.start ? ev.end : ev.allDay ? addDays(ev.start, 1) : new Date(ev.start.getTime() + 1)
        if (ev.start < to && end > from) out.push({ ev, obj, cal, end })
      }
    }
    parts.forEach((c, i) => {
      if (hidden.has(c.id)) return
      const cal = asCalendar(c)
      for (const d of own[i].data ?? []) {
        const start = fromYmd(d.day)
        out.push({ ev: { uid: d.key, summary: d.title, location: d.more, start, allDay: true }, obj: { calendar: c.id, name: d.key, uid: d.key, component: 'VEVENT', etag: '', data: '', modified: '' }, cal, end: addDays(start, 1), to: d.to })
      }
    })
    // All-day first, then by start.
    return out.sort((a, b) => Number(b.ev.allDay) - Number(a.ev.allDay) || a.ev.start.getTime() - b.ev.start.getTime() || a.ev.summary.localeCompare(b.ev.summary))
  }, [events.data, cals, hidden, from.getTime(), to.getTime(), parts, ...own.map((q) => q.data)])

  const onDay = (d: Date) => {
    const a = dayStart(d).getTime()
    const b = addDays(d, 1).getTime()
    return occs.filter((o) => o.ev.start.getTime() < b && o.end.getTime() > a)
  }

  const move = (n: number) => {
    if (view === 'week') setSelected(addDays(selected, 7 * n))
    else if (view === 'day') setSelected(addDays(selected, n))
    else {
      const c = new Date(cursor.getFullYear(), cursor.getMonth() + n, 1)
      setCursor(c)
      setSelectedRaw(c)
    }
  }
  const today = () => {
    const t = new Date()
    setCursor(new Date(t.getFullYear(), t.getMonth(), 1))
    setSelected(dayStart(t))
  }
  const writable = (list.data?.calendars ?? []).filter((c) => c.access !== 'read')
  const title =
    view === 'day' ? selected.toLocaleDateString(locale, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' })
    : view === 'week' ? weekTitle(from, addDays(to, -1))
    : cursor.toLocaleDateString(locale, { month: 'long', year: 'numeric' })
  const steps = { week: [tr('Previous week'), tr('Next week')], day: [tr('Previous day'), tr('Next day')], month: [tr('Previous month'), tr('Next month')] }[view === 'week' || view === 'day' ? view : 'month']
  const newAt = writable.length ? (d: Date, timed = false) => setEditing({ day: d, timed }) : undefined

  return (
    <div>
      <PageHeader title={tr('Calendar')}>
        <IconButton label={tr('Connect your apps')} title={tr('Connect your apps')} onClick={() => setConnect(true)}>
          <Smartphone className="h-5 w-5" />
        </IconButton>
        <Button variant="primary" aria-label={tr('New event')} disabled={!writable.length} onClick={() => setEditing({ day: selected })}>
          <Plus className="h-4 w-4" /> <span className="hidden sm:inline">{tr('Event')}</span>
        </Button>
      </PageHeader>

      {list.isPending ? (
        <Waiting label={tr('Loading your calendars…')} className="py-16" />
      ) : list.isError ? (
        <LoadError query={list} />
      ) : (
        <div className="flex flex-col gap-4 p-3 sm:p-4 lg:flex-row">
          <div ref={area} className="min-w-0 flex-1">
            <div className="mb-3 flex items-center gap-2">
              <IconButton label={steps[0]} onClick={() => move(-1)}>
                <ChevronLeft className="h-5 w-5" />
              </IconButton>
              <IconButton label={steps[1]} onClick={() => move(1)}>
                <ChevronRight className="h-5 w-5" />
              </IconButton>
              <h2 className="min-w-0 flex-1 truncate text-base font-semibold first-letter:uppercase sm:text-lg">{title}</h2>
              {events.isFetching && <span className="hidden text-side text-faint sm:inline">{tr('Updating…')}</span>}
              <Button variant="ghost" onClick={today}>
                {tr('Today')}
              </Button>
            </div>
            <Choice tabs fill label={tr('View')} className="mb-3 sm:w-fit" value={view} onChange={setView} options={VIEWS.map(([k, label, Icon]) => [k, label, <Icon className="hidden h-4 w-4 sm:block" />] as const)} />
            {events.isError && (
              <p className="mb-2 flex items-center gap-3 text-read text-bad">
                {errorText(events.error)}
                <button className="text-accent hover:underline" onClick={() => events.refetch()}>
                  {tr('Try again')}
                </button>
              </p>
            )}
            {view === 'month' ? (
              <>
                <MonthGrid drag={drag} onGrab={onGrab} from={gridFrom} month={cursor.getMonth()} selected={selected} onDay={onDay} onSelect={setSelected} onOpen={openOcc} onNew={newAt} onPickDay={(d) => {
                  setSelected(d)
                  setView('day')
                }} />
                <DayList day={selected} occs={onDay(selected)} onOpen={openOcc} />
              </>
            ) : view === 'week' || view === 'day' ? (
              <TimeGrid drag={drag} onGrab={onGrab} days={view === 'week' ? Array.from({ length: 7 }, (_, i) => addDays(from, i)) : [selected]} onDay={onDay} onOpen={openOcc} onNew={newAt} onPickDay={(d) => {
                setSelected(d)
                setView('day')
              }} />
            ) : (
              <Agenda from={from} to={to} onDay={onDay} onOpen={openOcc} />
            )}
          </div>
          <CalendarSidebar list={list.data} parts={parts.map(asCalendar)} hidden={hidden} setHidden={setHidden} onSettings={setSettings} />
        </div>
      )}

      {editing && list.data && <EventDialog
          key={editing.occ?.obj.name ?? 'new'}
          occ={editing.occ}
          day={editing.day}
          timed={editing.timed}
          calendars={writable}
          onClose={() => setEditing(null)}
          onSaved={(id) => {
            // Saved to a calendar that isn't shown: it would seem to have vanished.
            if (hidden.has(id)) setHidden(new Set([...hidden].filter((x) => x !== id)))
          }}
        />}
      {asking && <MoveScope o={asking.o} day={asking.day} onAnswer={asking.answer} />}
      {settings && list.data && <CalendarSettings cal={settings === 'new' ? undefined : list.data.calendars.find((c) => c.id === settings.id)} user={user} onClose={() => setSettings(null)} />}
      {connect && list.data && <ConnectApps list={list.data} onClose={() => setConnect(false)} />}
    </div>
  )
}

// Moving one of a repeating event: only it, or all of them?
function MoveScope({ o, day, onAnswer }: { o: Occ; day: boolean; onAnswer: (s: 'one' | 'all' | null) => void }) {
  // A rule like "every Tuesday and Thursday" says the days itself: moving the
  // first one to a Friday would contradict it.
  const fixed = day && readEvent(o.obj.data)?.repeat === 'KEEP'
  return (
    <Modal title={tr('Move “{summary}”', { summary: o.ev.summary })} onClose={() => onAnswer(null)}>
      <p className="text-read text-soft">{o.ev.repeat ?? tr('This event repeats')}.</p>
      {fixed && <p className="mt-2 text-read text-faint">{tr('Its days are set by a rule from another app, so here only this one can move to another day.')}</p>}
      <div className="mt-5 flex flex-wrap justify-end gap-2">
        <Button onClick={() => onAnswer(null)}>{tr('Cancel')}</Button>
        {!fixed && <Button onClick={() => onAnswer('all')}>{tr('Every repeat')}</Button>}
        <Button variant="primary" autoFocus onClick={() => onAnswer('one')}>
          {tr('Only this one')}
        </Button>
      </div>
    </Modal>
  )
}

function Chip({ o, onOpen, onGrab, dragged, tab = true }: { o: Occ; tab?: boolean; onOpen: (o: Occ) => void; onGrab?: (e: React.PointerEvent) => void; dragged?: boolean }) {
  return (
    <button
      tabIndex={tab ? 0 : -1}
      onPointerDown={onGrab}
      onClick={(e) => {
        e.stopPropagation()
        onOpen(o)
      }}
      title={o.ev.allDay ? o.ev.summary : `${timeText(o.ev.start)} ${o.ev.summary}`}
      className={cx('block w-full truncate rounded-mark px-1 text-left text-tiny leading-5 select-none [-webkit-touch-callout:none] sm:text-side', dragged && 'opacity-40', o.ev.cancelled && 'line-through opacity-60', !o.ev.allDay && 'text-soft hover:bg-lift')}
      style={o.ev.allDay ? { background: o.cal.color || COLORS[0], color: inkOn(o.cal.color || COLORS[0]) } : undefined}
    >
      {!o.ev.allDay && <span className="mr-1 inline-block h-2 w-2 rounded-full" style={{ background: o.cal.color || COLORS[0] }} />}
      {o.ev.summary}
      {!o.ev.allDay && <span className="hidden text-faint xl:inline"> {timeText(o.ev.start)}</span>}
    </button>
  )
}

// Where a dragged event would land.
function ChipGhost({ o }: { o: Occ }) {
  return (
    <div className="pointer-events-none truncate rounded-mark border border-dashed px-1 text-tiny leading-5 text-ink sm:text-side" style={{ borderColor: o.cal.color || COLORS[0] }}>
      {o.ev.summary}
    </div>
  )
}

function MonthGrid({ drag, onGrab, from, month, selected, onDay, onSelect, onOpen, onNew, onPickDay }: { drag: Drag<Occ> | null; onGrab: GrabEvent; from: Date; month: number; selected: Date; onDay: (d: Date) => Occ[]; onSelect: (d: Date) => void; onOpen: (o: Occ) => void; onNew?: (d: Date) => void; onPickDay: (d: Date) => void }) {
  const days = Array.from({ length: 42 }, (_, i) => addDays(from, i))
  const now = new Date()
  const box = useRef<HTMLDivElement>(null)
  // The arrows go from day to day, and to the next month at its edge.
  const typed = useRef(false)
  const go = (e: React.KeyboardEvent) => {
    const by = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 }[e.key]
    if (!by || e.ctrlKey || e.metaKey || e.altKey || !(e.target as HTMLElement).matches('[data-cal-day]')) return
    e.preventDefault()
    typed.current = true
    onSelect(addDays(selected, by))
  }
  useEffect(() => {
    if (typed.current) box.current?.querySelector<HTMLElement>(`[data-cal-day="${ymd(selected)}"]`)?.focus()
    typed.current = false
  }, [selected])
  // The one the Tab key stops at.
  const stop = days.some((d) => sameDay(d, selected)) ? selected : days[0]
  return (
    <div ref={box} role="grid" aria-label={tr('Month')} onKeyDown={go} className="overflow-hidden rounded-card border border-lift">
      <div role="row" className="grid grid-cols-7 border-b border-lift bg-raised text-center text-side text-faint">
        {days.slice(0, 7).map((d) => (
          <div key={d.getDay()} role="columnheader" aria-label={d.toLocaleDateString(locale, { weekday: 'long' })} className="py-1.5">
            {shortDay(d)}
          </div>
        ))}
      </div>
      {[0, 7, 14, 21, 28, 35].map((w) => (
        <div key={w} role="row" className="grid grid-cols-7">
          {days.slice(w, w + 7).map((d) => {
            const list = onDay(d)
            const isSel = sameDay(d, selected)
            return (
              <div
                key={d.getTime()}
                data-cal-day={ymd(d)}
                role="gridcell"
                tabIndex={sameDay(d, stop) ? 0 : -1}
                aria-label={d.toLocaleDateString(locale, { dateStyle: 'full' }) + (list.length ? trn(list.length, ', {n} event', ', {n} events') : '')}
                aria-selected={isSel}
                onClick={() => onSelect(d)}
                onDoubleClick={() => onNew?.(d)}
                onKeyDown={(e) => e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), onSelect(d))}
                className={cx('min-h-16 cursor-pointer border-b border-r border-lift p-0.5 sm:min-h-24 sm:p-1 [&:nth-child(7n)]:border-r-0', d.getMonth() !== month && 'bg-ground/60 text-faint', isSel && 'bg-wash outline outline-1 -outline-offset-1 outline-accent')}
              >
                <button
                  type="button"
                  tabIndex={isSel ? 0 : -1}
                  title={tr('Open the day')}
                  aria-label={tr('Open {x}', { x: d.toLocaleDateString(locale, { dateStyle: 'long' }) })}
                  onClick={(e) => {
                    e.stopPropagation()
                    onPickDay(d)
                  }}
                  className={cx('mb-0.5 flex h-6 w-6 items-center justify-center rounded-full text-side hover:ring-1 hover:ring-faint', sameDay(d, now) && 'bg-main font-semibold text-white')}
                >
                  {d.getDate()}
                </button>
                {/* Phones get dots; wider screens the titles. */}
                <div className="flex flex-wrap gap-0.5 sm:hidden">
                  {list.slice(0, 4).map((o, i) => (
                    <span key={i} className="h-1.5 w-1.5 rounded-full" style={{ background: o.cal.color || COLORS[0] }} />
                  ))}
              </div>
              <div className="hidden space-y-0.5 sm:block">
                {drag?.toDay === ymd(d) && <ChipGhost o={drag.item} />}
                {list.slice(0, 3).map((o, i) => (
                  <Chip key={i} o={o} tab={isSel} onOpen={onOpen} onGrab={(e) => onGrab(e, o, d)} dragged={drag?.item === o} />
                ))}
                {list.length > 3 && (
                  <button
                    type="button"
                    tabIndex={isSel ? 0 : -1}
                    onClick={(e) => {
                      e.stopPropagation()
                      onPickDay(d)
                    }}
                    className="block w-full rounded-mark px-1 text-left text-side text-faint hover:bg-lift hover:text-soft"
                  >
                    {tr('{n} more', { n: list.length - 3 })}
                  </button>
                )}
              </div>
            </div>
          )
        })}
      </div>
      ))}
    </div>
  )
}

// ---- Week and day: hours down the side ----

const HOUR = 48 // pixels an hour takes

// Places a day's timed events in columns, so ones at the same time sit side
// by side: each event gets its column and how many columns its group has.
function layout(list: Occ[], day: Date): { o: Occ; top: number; height: number; col: number; cols: number }[] {
  const a = dayStart(day)
  const b = addDays(day, 1)
  const items = list
    .map((o) => {
      const s = o.ev.start < a ? 0 : clockHours(o.ev.start)
      const e = o.end >= b ? 24 : clockHours(o.end)
      return { o, s, e: Math.max(e, s + 0.25), col: 0, cols: 1 }
    })
    .sort((x, y) => x.s - y.s || y.e - x.e)
  let group: typeof items = []
  let groupEnd = 0
  const close = () => {
    const n = Math.max(...group.map((g) => g.col)) + 1
    for (const g of group) g.cols = n
    group = []
  }
  for (const it of items) {
    if (group.length && it.s >= groupEnd) close()
    const used = new Set(group.filter((g) => g.e > it.s).map((g) => g.col))
    while (used.has(it.col)) it.col++
    group.push(it)
    groupEnd = Math.max(groupEnd, it.e)
  }
  if (group.length) close()
  return items.map((it) => ({ o: it.o, top: it.s * HOUR, height: Math.max((it.e - it.s) * HOUR - 2, 18), col: it.col, cols: it.cols }))
}

function TimeGrid({ drag, onGrab, days, onDay, onOpen, onNew, onPickDay }: { drag: Drag<Occ> | null; onGrab: GrabEvent; days: Date[]; onDay: (d: Date) => Occ[]; onOpen: (o: Occ) => void; onNew?: (d: Date, timed?: boolean) => void; onPickDay: (d: Date) => void }) {
  const scroller = useRef<HTMLDivElement>(null)
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 60_000)
    return () => clearInterval(id)
  }, [])
  // Open at the morning, or a little before now when today is shown.
  useEffect(() => {
    const h = days.some((d) => sameDay(d, new Date())) ? Math.max(0, new Date().getHours() - 2) : 7
    scroller.current?.scrollTo({ top: h * HOUR })
  }, [days[0]?.getTime(), days.length])
  const hours = Array.from({ length: 24 }, (_, h) => h)
  const cols = `3rem repeat(${days.length}, minmax(0, 1fr))`
  const perDay = days.map((d) => {
    const list = onDay(d)
    // Events of a day or more go in the all-day row.
    return { d, top: list.filter(isLong), timed: layout(list.filter((o) => !isLong(o)), d) }
  })
  const anyTop = perDay.some((x) => x.top.length)
  const hourText = (h: number) => new Date(2000, 0, 1, h).toLocaleTimeString(locale, { hour: 'numeric' })
  return (
    <div className="overflow-hidden rounded-card border border-lift">
      <div className="grid border-b border-lift bg-raised" style={{ gridTemplateColumns: cols }}>
        <div />
        {days.map((d) => (
          <button key={d.getTime()} onClick={() => onPickDay(d)} disabled={days.length === 1} className="flex flex-col items-center py-1.5 text-side text-faint enabled:hover:text-soft">
            <span>{days.length > 1 ? shortDay(d) : d.toLocaleDateString(locale, { weekday: 'long' })}</span>
            <span className={cx('mt-0.5 flex h-7 w-7 items-center justify-center rounded-full text-read', sameDay(d, now) ? 'bg-main font-semibold text-white' : 'text-soft')}>{d.getDate()}</span>
          </button>
        ))}
      </div>
      {anyTop && (
        <div className="grid border-b border-lift" style={{ gridTemplateColumns: cols }}>
          <div className="py-1 pr-1 text-right text-tiny text-faint">{tr('all day')}</div>
          {perDay.map(({ d, top }) => (
            <div key={d.getTime()} data-cal-day={ymd(d)} className="min-w-0 space-y-0.5 border-l border-lift p-0.5">
              {drag?.startMin === null && drag.toDay === ymd(d) && <ChipGhost o={drag.item} />}
              {top.map((o, i) => (
                <Chip key={i} o={o} onOpen={onOpen} onGrab={(e) => onGrab(e, o, d)} dragged={drag?.item === o} />
              ))}
            </div>
          ))}
        </div>
      )}
      <div ref={scroller} data-cal-scroll className="max-h-[calc(100dvh-16rem)] overflow-y-auto">
        <div className="relative grid" style={{ gridTemplateColumns: cols, height: 24 * HOUR }}>
          <div className="relative">
            {hours.slice(1).map((h) => (
              <span key={h} className="absolute right-1 -translate-y-1/2 text-tiny text-faint" style={{ top: h * HOUR }}>
                {hourText(h)}
              </span>
            ))}
          </div>
          {perDay.map(({ d, timed }) => (
            <div key={d.getTime()} data-cal-day={ymd(d)} data-cal-hours className="relative border-l border-lift">
              {hours.map((h) => (
                <button
                  key={h}
                  type="button"
                  tabIndex={-1}
                  aria-label={onNew ? tr('New event at {x}', { x: hourText(h) }) : undefined}
                  disabled={!onNew}
                  onClick={() => onNew?.(new Date(d.getFullYear(), d.getMonth(), d.getDate(), h), true)}
                  className="absolute inset-x-0 border-t border-lift/70 enabled:hover:bg-lift/30"
                  style={{ top: h * HOUR, height: HOUR }}
                />
              ))}
              {timed.map(({ o, top, height, col, cols: n }, i) => (
                <button
                  key={i}
                  onClick={() => onOpen(o)}
                  onPointerDown={(e) => onGrab(e, o, d, true)}
                  title={`${timeText(o.ev.start)} – ${timeText(o.end)} ${o.ev.summary}`}
                  className={cx('absolute overflow-hidden rounded-mark border-l-4 px-1.5 py-0.5 text-left text-side leading-tight text-ink shadow-[0_0_0_1px_var(--color-ground)] select-none [-webkit-touch-callout:none]', drag?.item === o && 'opacity-40', o.ev.cancelled && 'line-through opacity-60')}
                  style={{ top, height, zIndex: col + 1, left: `calc(${(col / n) * 100}% + 1px)`, width: `calc(${Math.min(n > 1 && col < n - 1 ? (100 / n) * 1.6 : 100 / n, 100 - (col / n) * 100)}% - 2px)`, borderColor: o.cal.color || COLORS[0], background: `color-mix(in srgb, ${o.cal.color || COLORS[0]} 28%, var(--color-raised))` }}
                >
                  <span className="block truncate font-medium">{o.ev.summary}</span>
                  {height > 30 && <span className="block truncate text-soft">{timeText(o.ev.start)}{o.ev.location ? ` · ${o.ev.location}` : ''}</span>}
                </button>
              ))}
              {drag && drag.toMin !== null && drag.toDay === ymd(d) && (
                <div
                  className="pointer-events-none absolute inset-x-0.5 z-20 overflow-hidden rounded-mark border-2 border-dashed bg-raised/90 px-1.5 py-0.5 text-side leading-tight text-ink"
                  style={{ top: (drag.toMin / 60) * HOUR, height: Math.max((((drag.item.ev.end ?? drag.item.ev.start).getTime() - drag.item.ev.start.getTime()) / 3_600_000) * HOUR - 2, 20), borderColor: drag.item.cal.color || COLORS[0] }}
                >
                  <span className="font-medium">{timeText(new Date(2000, 0, 1, 0, drag.toMin))}</span> {drag.item.ev.summary}
                </div>
              )}
              {sameDay(d, now) && (
                <div className="pointer-events-none absolute inset-x-0 z-10 border-t-2 border-bad" style={{ top: clockHours(now) * HOUR }} aria-hidden>
                  <span className="absolute -top-[5px] -left-[5px] h-2 w-2 rounded-full bg-bad" />
                </div>
              )}
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}

function OccRow({ o, day, onOpen }: { o: Occ; day: Date; onOpen: (o: Occ) => void }) {
  const multi = !sameDay(o.ev.start, new Date(o.end.getTime() - 1))
  let when = tr('All day')
  if (!o.ev.allDay) {
    if (!multi) when = `${timeText(o.ev.start)} – ${timeText(o.end)}`
    else if (sameDay(o.ev.start, day)) when = tr('From {start}', { start: timeText(o.ev.start) })
    else if (sameDay(o.end, day)) when = tr('Until {end}', { end: timeText(o.end) })
  }
  return (
    <li>
      <button onClick={() => onOpen(o)} className="flex w-full items-start gap-3 rounded-control px-2 py-2 text-left hover:bg-lift/60">
        <span className="mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full" style={{ background: o.cal.color || COLORS[0] }} />
        <span className="w-24 shrink-0 text-read text-faint sm:w-40">{when}</span>
        <span className="min-w-0 flex-1">
          <span className={cx('block truncate text-read', o.ev.cancelled && 'line-through opacity-60')}>{o.ev.summary}</span>
          {(o.ev.location || o.ev.repeat) && (
            <span className="block truncate text-side text-faint">
              {o.ev.repeat && <Repeat className="mr-1 inline h-3 w-3" />}
              {[o.ev.location, o.cal.name].filter(Boolean).join(' · ')}
            </span>
          )}
        </span>
      </button>
    </li>
  )
}

function DayList({ day, occs, onOpen }: { day: Date; occs: Occ[]; onOpen: (o: Occ) => void }) {
  return (
    <section className="mt-4">
      <h3 className="mb-1 px-2 text-read font-medium text-soft first-letter:uppercase">{day.toLocaleDateString(locale, { weekday: 'long', day: 'numeric', month: 'long' })}</h3>
      {occs.length ? (
        <ul>
          {occs.map((o, i) => (
            <OccRow key={i} o={o} day={day} onOpen={onOpen} />
          ))}
        </ul>
      ) : (
        <p className="px-2 text-read text-faint">{tr('Nothing on this day.')}</p>
      )}
    </section>
  )
}

function Agenda({ from, to, onDay, onOpen }: { from: Date; to: Date; onDay: (d: Date) => Occ[]; onOpen: (o: Occ) => void }) {
  const days: Date[] = []
  for (let d = from; d < to; d = addDays(d, 1)) days.push(d)
  const shown = days.map((d) => [d, onDay(d)] as const).filter(([, l]) => l.length)
  useEffect(() => {
    document.getElementById(`day-${ymd(new Date())}`)?.scrollIntoView({ block: 'start' })
  }, [from.getTime()])
  if (!shown.length) return <p className="py-8 text-center text-faint">{tr('Nothing this month.')}</p>
  return (
    <div className="space-y-4">
      {shown.map(([d, list]) => (
        <section key={d.getTime()} id={`day-${ymd(d)}`} className="scroll-mt-16">
          <h3 className={cx('mb-1 px-2 text-read font-medium first-letter:uppercase', sameDay(d, new Date()) ? 'text-accent' : 'text-soft')}>
            {d.toLocaleDateString(locale, { weekday: 'long', day: 'numeric', month: 'long' })}
          </h3>
          <ul>
            {list.map((o, i) => (
              <OccRow key={i} o={o} day={d} onOpen={onOpen} />
            ))}
          </ul>
        </section>
      ))}
    </div>
  )
}

// Reminders shown by this browser, for those who don't sync a phone.
function RemindHere() {
  const on = useRemindHere()
  const toast = useToast()
  return (
    <label className="mt-2 flex cursor-pointer items-start gap-2 border-t border-lift px-2 pt-3 pb-1 text-read">
      <input
        type="checkbox"
       checked={on}
        onChange={async (e) => {
          const wrong = await setRemindHere(e.target.checked)
          if (wrong) toast(wrong, 'error')
        }}
        className="mt-0.5 h-4 w-4 shrink-0"
      />
      <span>
        {tr('Remind me in this browser')}
        <span className="block text-side text-faint">{tr('Of events in the calendars ticked above, while Browsy is open.')}</span>
      </span>
    </label>
  )
}

function CalendarSidebar({ list, parts, hidden, setHidden, onSettings }: { list: CalendarList; parts: Calendar[]; hidden: Set<number>; setHidden: (s: Set<number>) => void; onSettings: (c: Calendar | 'new') => void }) {
  const toggle = (id: number) => {
    const s = new Set(hidden)
    if (s.has(id)) s.delete(id)
    else s.add(id)
    setHidden(s)
  }
  const mine = list.calendars.filter((c) => c.access === 'owner')
  const shared = list.calendars.filter((c) => c.access !== 'owner')
  const row = (c: Calendar) => (
    <li key={c.id} className="flex items-center gap-1">
      <label className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-control px-2 py-1.5 hover:bg-lift/60">
        <input type="checkbox" checked={!hidden.has(c.id)} onChange={() => toggle(c.id)}  style={{ accentColor: c.color || COLORS[0] }} />
        <span className="min-w-0 flex-1 truncate text-read">{c.name}</span>
        {c.access === 'read' && <Lock className="h-3.5 w-3.5 shrink-0 text-faint" aria-label={tr('Read only')} />}
        {c.access === 'owner' && (c.shares?.length || c.link) ? <Users className="h-3.5 w-3.5 shrink-0 text-faint" aria-label={tr('Shared')} /> : null}
      </label>
      {c.id > 0 && (
        <IconButton label={tr('Settings for {name}', { name: c.name })} onClick={() => onSettings(c)}>
          <Settings className="h-4 w-4" />
        </IconButton>
      )}
    </li>
  )
  return (
    <aside className="lg:w-64 lg:shrink-0">
      <div className="rounded-card bg-raised p-2">
        <div className="mb-1 flex items-center px-2">
          <h3 className="flex-1 text-read font-medium text-soft">{tr('My calendars')}</h3>
          <IconButton label={tr('New calendar')} onClick={() => onSettings('new')}>
            <Plus className="h-4 w-4" />
          </IconButton>
        </div>
        <ul>{mine.map(row)}</ul>
        {shared.length > 0 && (
          <>
            <h3 className="mt-3 mb-1 px-2 text-read font-medium text-soft">{tr('Shared with me')}</h3>
            <ul>{shared.map(row)}</ul>
          </>
        )}
        <RemindHere />
        {parts.length > 0 && (
          <>
            <h3 className="mt-2 mb-1 border-t border-lift px-2 pt-3 text-read font-medium text-soft">{tr('From Browsy')}</h3>
            <ul>{parts.map(row)}</ul>
          </>
        )}
      </div>
    </aside>
  )
}

// ---- One event ----

const NONE: number[] = []

function ReminderList({ value, allDay, onChange }: { value: number[]; allDay: boolean; onChange: (v: number[]) => void }) {
  const usual = allDay ? DAY_REMINDERS : TIMED_REMINDERS
  const next = [...(allDay ? [900, -540] : [30, 1440]), ...usual].find((m) => !value.includes(m))
  return (
    <div>
      <span className="mb-1 block text-read text-faint">{tr('Reminders')}</span>
      {value.map((m, i) => (
        <div key={m} className="mb-1.5 flex items-center gap-1">
          <select
            value={m}
            aria-label={tr('Reminder {x}', { x: i + 1 })}
            onChange={(e) => onChange(value.map((x) => (x === m ? Number(e.target.value) : x)))}
            className="field min-w-0 flex-1"
          >
            {[...new Set([...usual, m])]
              .filter((x) => x === m || !value.includes(x))
              .sort((a, b) => a - b)
              .map((x) => (
                <option key={x} value={x}>
                  {reminderText(x, allDay)}
                </option>
              ))}
          </select>
          <IconButton label={tr('Remove the reminder: {x}', { x: reminderText(m, allDay) })} onClick={() => onChange(value.filter((x) => x !== m))}>
            <X className="h-4 w-4" />
          </IconButton>
        </div>
      ))}
      {next !== undefined && value.length < 5 && (
        <button type="button" onClick={() => onChange([...value, next])} className="flex items-center gap-1.5 py-1 text-read text-accent hover:underline">
          <Bell className="h-4 w-4" /> {value.length ? tr('Add another') : tr('Add a reminder')}
        </button>
      )}
      {value.length > 0 && <p className="mt-1 text-side text-faint">{tr('Phones and apps that sync this calendar remind you. This browser can too: see “Remind me in this browser” on the Calendar page.')}</p>}
    </div>
  )
}

function EventDialog({ occ, day, timed, calendars, onClose, onSaved }: { occ?: Occ; day?: Date; timed?: boolean; calendars: Calendar[]; onClose: () => void; onSaved: (calendar: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const form = useMemo(() => (occ ? readEvent(occ.obj.data) : null), [occ])
  const readOnly = !!occ && occ.cal.access === 'read'

  // A repeating event: this one alone, or all of them.
  const one = occ?.ev.only
  const [scope, setScope] = useState<'one' | 'all'>(one ? 'one' : 'all')

  const init = (which = scope) => {
    if (form) {
      const from = which === 'one' && occ ? { ...occ.ev, summary: occ.ev.summary === '(No title)' ? '' : occ.ev.summary, location: occ.ev.location ?? '', description: occ.ev.description ?? '' } : form
      const end = from.end ?? (from.allDay ? addDays(from.start, 1) : from.start)
      const last = from.allDay ? addDays(end, -1) : end
      return {
        summary: from.summary,
        location: from.location,
        description: from.description,
        allDay: from.allDay,
        startDate: ymd(from.start),
        startTime: hm(from.start),
        endDate: ymd(last < from.start ? from.start : last),
        endTime: hm(end),
        repeat: form.repeat,
        interval: form.interval,
        until: form.until ? ymd(form.until) : '',
        reminders: (which === 'one' && occ ? occ.ev.reminders : form.reminders) ?? NONE,
      }
    }
    const d = day ?? new Date()
    const now = new Date()
    const start = timed ? d : sameDay(d, now) ? new Date(d.getFullYear(), d.getMonth(), d.getDate(), now.getHours() + 1) : new Date(d.getFullYear(), d.getMonth(), d.getDate(), 9)
    const end = new Date(start.getTime() + 3_600_000)
    return { summary: '', location: '', description: '', allDay: false, startDate: ymd(start), startTime: hm(start), endDate: ymd(end), endTime: hm(end), repeat: '' as EventInput['repeat'], interval: 1, until: '', reminders: NONE }
  }
  const [f, setF] = useState(() => init())
  const [clean, setClean] = useState(f) // as opened, to know what was changed
  const dirty = (Object.keys(f) as (keyof typeof f)[]).some((k) => f[k] !== clean[k])
  const [calId, setCalId] = useState(() => occ?.cal.id ?? calendars.find((c) => c.id === Number(localStorage.getItem(LAST_KEY)))?.id ?? calendars[0]?.id)
  const pickScope = (s: 'one' | 'all') => {
    // The dates are of that one or of the first; the words typed stay.
    const next = init(s)
    setScope(s)
    setClean(next)
    setF({
      ...next,
      summary: f.summary !== clean.summary ? f.summary : next.summary,
      location: f.location !== clean.location ? f.location : next.location,
      description: f.description !== clean.description ? f.description : next.description,
      reminders: f.reminders !== clean.reminders && f.allDay === next.allDay ? f.reminders : next.reminders,
    })
  }
  const [busy, setBusy] = useState(false)
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }))

  // Moving the start moves the end with it.
  const setStart = (date: string, time: string) => {
    const a = fromYmd(f.startDate)
    const b = fromYmd(date)
    const shift = Math.round((b.getTime() - a.getTime()) / DAY)
    let endDate = ymd(addDays(fromYmd(f.endDate), shift))
    let endTime = f.endTime
    if (time !== f.startTime) {
      const [h1, m1] = f.startTime.split(':').map(Number)
      const [h2, m2] = time.split(':').map(Number)
      const e = new Date(fromYmd(endDate).getTime() + (Number(f.endTime.slice(0, 2)) * 60 + Number(f.endTime.slice(3)) + (h2 * 60 + m2 - (h1 * 60 + m1))) * 60_000)
      endDate = ymd(e)
      endTime = hm(e)
    }
    set({ startDate: date, startTime: time, endDate, endTime })
  }

  // An evening event running past midnight is still one day when it takes the
  // whole day, and a whole day needs hours when it no longer does.
  const setAllDay = (allDay: boolean) => {
    const from = new Date(`${f.startDate}T${f.startTime}`)
    const to = new Date(`${f.endDate}T${f.endTime}`)
    set({ reminders: f.reminders.length ? convertReminders(f.reminders, allDay) : f.reminders })
    if (allDay) set({ allDay, endDate: to.getTime() - from.getTime() < DAY ? f.startDate : f.endDate })
    else set({ allDay, ...(clean.allDay && f.startTime === '00:00' && f.endTime === '00:00' ? { startTime: '09:00', endTime: '10:00' } : {}) })
  }
  const backwards = f.allDay ? f.endDate < f.startDate : `${f.endDate}T${f.endTime}` < `${f.startDate}T${f.startTime}`

  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['calendar-events'] })
    qc.invalidateQueries({ queryKey: ['calendars'] })
  }
  const failed = (err: unknown) => {
    if (err instanceof ApiError && err.status === 412) {
      toast(tr('This event was changed elsewhere meanwhile. Open it again to see the changes.'), 'error')
      refresh()
      onClose()
    } else toast(errorText(err), 'error')
  }

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!calId || backwards) return
    setBusy(true)
    try {
      await calendarsApi.saveEvent(calId, {
        name: occ?.obj.name,
        etag: occ?.obj.etag,
        summary: f.summary,
        location: f.location,
        description: f.description,
        allDay: f.allDay,
        start: f.allDay ? f.startDate : `${f.startDate}T${f.startTime}`,
        end: f.allDay ? f.endDate : `${f.endDate}T${f.endTime}`,
        tz: TZ,
        repeat: scope === 'one' && one ? '' : f.repeat,
        interval: f.interval,
        until: f.repeat && f.repeat !== 'KEEP' ? f.until : '',
        only: scope === 'one' ? one : undefined,
        reminders: f.reminders !== clean.reminders ? f.reminders : undefined,
      })
      if (!occ) localStorage.setItem(LAST_KEY, String(calId))
      onSaved(calId)
      refresh()
      onClose()
    } catch (err) {
      failed(err)
    } finally {
      setBusy(false)
    }
  }

  const remove = async () => {
    if (!occ) return
    const alone = scope === 'one' && one
    const title = occ.ev.summary
    const message = alone
      ? tr('Delete “{title}” on {start}? The other repeats stay.', { title, start: occ.ev.start.toLocaleDateString(locale, { dateStyle: 'full' }) })
      : one
        ? tr('Delete “{title}” and every repeat of it, past ones too?', { title })
        : tr('Delete “{title}”?', { title })
    if (!(await dialogs.confirm({ title: alone ? tr('Delete this one') : tr('Delete event'), message, confirm: tr('Delete'), danger: true }))) return
    setBusy(true)
    try {
      await calendarsApi.deleteEvent(occ.cal.id, occ.obj.name, occ.obj.etag, alone || undefined, TZ)
      refresh()
      onClose()
    } catch (err) {
      failed(err)
    } finally {
      setBusy(false)
    }
  }

  if (occ && !form) {
    return (
      <Modal title={tr('Event')} onClose={onClose}>
        <p className="text-read text-faint">{tr("This event can't be read here. It's still kept as it is, and apps that made it can show it.")}</p>
      </Modal>
    )
  }

  if (readOnly && occ) {
    return (
      <Modal title={occ.ev.summary} onClose={onClose}>
        <dl className="space-y-2 text-read">
          <div>
            <dt className="text-faint">{tr('When')}</dt>
            <dd>{new Intl.DateTimeFormat(locale, occ.ev.allDay ? { dateStyle: 'full' } : { dateStyle: 'full', timeStyle: 'short' }).formatRange(occ.ev.start, occ.ev.allDay ? addDays(occ.end, -1) : occ.end)}</dd>
            {occ.ev.repeat && <dd className="text-faint">{occ.ev.repeat}</dd>}
          </div>
          {occ.ev.location && (
            <div>
              <dt className="text-faint">{tr('Where')}</dt>
              <dd>{occ.ev.location}</dd>
            </div>
          )}
          {occ.ev.description && (
            <div>
              <dt className="text-faint">{tr('Notes')}</dt>
              <dd className="whitespace-pre-wrap">{occ.ev.description}</dd>
            </div>
          )}
          <div>
            <dt className="text-faint">{tr('Calendar')}</dt>
            <dd>
              {tr('{name}, shared by {owner} to read only', { name: occ.cal.name, owner: occ.cal.owner })}
            </dd>
          </div>
        </dl>
      </Modal>
    )
  }

  return (
    <Modal title={occ ? tr('Edit event') : tr('New event')} onClose={onClose} dirty={dirty}>
      <form onSubmit={save} className="space-y-3">
        {one && (
          <div>
            <Choice fill label={tr('What to change')} value={scope} onChange={pickScope} options={[['one', tr('Only this one')], ['all', tr('Every repeat')]]} />
            <p className="mt-1 text-side text-faint">{scope === 'one' ? tr('Changes and deleting are for this day only.') : tr('The dates are those of the first one; changes apply to all of them.')}</p>
          </div>
        )}
        <div className="two space-y-3">
          <div className="space-y-3">
            <Field label={tr('Title')}>
              <Input value={f.summary} onChange={(e) => set({ summary: e.target.value })} required maxLength={500} autoFocus={!occ} />
            </Field>
            <label className="flex items-center gap-2 text-read">
              <input type="checkbox" checked={f.allDay} onChange={(e) => setAllDay(e.target.checked)}  /> {tr('All day')}
            </label>
            <div className="grid grid-cols-[1fr_auto] gap-2">
              <Field label={tr('Starts')}>
                <Input type="date" value={f.startDate} onChange={(e) => e.target.value && setStart(e.target.value, f.startTime)} required />
              </Field>
              {!f.allDay && (
                <Field label={tr('At')}>
                  <Input type="time" value={f.startTime} onChange={(e) => e.target.value && setStart(f.startDate, e.target.value)} required />
                </Field>
              )}
              <Field label={tr('Ends')}>
                <Input type="date" value={f.endDate} min={f.startDate} onChange={(e) => e.target.value && set({ endDate: e.target.value })} required />
              </Field>
              {!f.allDay && (
                <Field label={tr('At')}>
                  <Input type="time" value={f.endTime} onChange={(e) => e.target.value && set({ endTime: e.target.value })} required />
                </Field>
              )}
            </div>
            {backwards && (
              <p className="text-read text-warn" role="alert">
                {tr('It ends before it starts.')}
              </p>
            )}
            {scope === 'all' && (
              <>
                <div className="grid grid-cols-2 gap-2">
                  <Field label={tr('Repeats')}>
                    <select value={f.repeat} onChange={(e) => set({ repeat: e.target.value as EventInput['repeat'] })} className="field w-full">
                      <option value="">{tr("Doesn't repeat")}</option>
                      <option value="DAILY">{tr('Every day')}</option>
                      <option value="WEEKLY">{tr('Every week')}</option>
                      <option value="MONTHLY">{tr('Every month')}</option>
                      <option value="YEARLY">{tr('Every year')}</option>
                      {form?.repeat === 'KEEP' && <option value="KEEP">{tr('As set in another app')}</option>}
                    </select>
                  </Field>
                  {f.repeat && f.repeat !== 'KEEP' && (
                    <Field label={tr('Every')}>
                      <div className="flex items-center gap-2">
                        <Input type="number" min={1} max={999} value={f.interval} onChange={(e) => set({ interval: Math.max(1, Number(e.target.value) || 1) })} className="w-20" />
                        <span className="text-read text-faint">{{ DAILY: tr('days'), WEEKLY: tr('weeks'), MONTHLY: tr('months'), YEARLY: tr('years') }[f.repeat]}</span>
                      </div>
                    </Field>
                  )}
                </div>
                {f.repeat === 'KEEP' && <p className="text-read text-faint">{tr('{repeatText}. Change it in the app that set it, or choose another repeat here.', { repeatText: form?.repeatText })}</p>}
                {f.repeat && f.repeat !== 'KEEP' && (
                  <Field label={tr('Until (leave empty to go on)')}>
                    <Input type="date" value={f.until} min={f.startDate} onChange={(e) => set({ until: e.target.value })} />
                  </Field>
                )}
              </>
            )}
          </div>
          <div className="space-y-3">
            <ReminderList value={f.reminders} allDay={f.allDay} onChange={(reminders) => set({ reminders })} />
            <Field label={tr('Where')}>
              <Input value={f.location} onChange={(e) => set({ location: e.target.value })} maxLength={500} />
            </Field>
            <Field label={tr('Notes')}>
              <textarea value={f.description} onChange={(e) => set({ description: e.target.value })} rows={3} maxLength={20000} className="field w-full" />
            </Field>
            {occ ? (
              <p className="text-read text-faint">
                {rich('In {name}', { name: <span className="text-soft">{occ.cal.name}</span> })}
                {occ.cal.access !== 'owner' && tr(', shared by {owner}', { owner: occ.cal.owner })}
              </p>
            ) : (
              <Field label={tr('Calendar')}>
                <select value={calId} onChange={(e) => setCalId(Number(e.target.value))} className="field w-full">
                  {calendars.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                      {c.access !== 'owner' ? ` (${c.owner})` : ''}
                    </option>
                  ))}
                </select>
              </Field>
            )}
          </div>
        </div>
        <div className="flex items-center gap-2 pt-2">
          {occ && (
            <Button type="button" variant="ghost" onClick={remove} disabled={busy} className="text-bad">
              <Trash2 className="h-4 w-4" /> {tr('Delete')}
            </Button>
          )}
          <span className="flex-1" />
          <Button type="button" variant="ghost" onClick={onClose}>
            {tr('Cancel')}
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={backwards}>
            {tr('Save')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

// ---- A calendar's settings, sharing and link ----

function CopyRow({ label, value }: { label: string; value: string }) {
  const toast = useToast()
  return (
    <div>
      <div className="mb-1 text-read text-faint">{label}</div>
      <div className="flex items-center gap-2">
        <code className="min-w-0 flex-1 truncate rounded-control border border-lift bg-ground px-2 py-2 text-side">{value}</code>
        <IconButton label={tr('Copy {label}', { label: label.toLowerCase() })} onClick={async () => toast((await copyText(value)) ? tr('Copied') : tr("Couldn't copy"), 'info')}>
          <Copy className="h-4 w-4" />
        </IconButton>
      </div>
    </div>
  )
}

function CalendarSettings({ cal, user, onClose }: { cal?: Calendar; user: User; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [name, setName] = useState(cal?.name ?? '')
  const [color, setColor] = useState(cal?.color || COLORS[0])
  const [busy, setBusy] = useState(false)
  const owner = !cal || cal.access === 'owner'
  const refresh = () => qc.invalidateQueries({ queryKey: ['calendars'] })

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      if (cal) await calendarsApi.update(cal.id, { name, color })
      else await calendarsApi.create(name, color)
      await refresh()
      onClose()
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  const remove = async () => {
    if (!cal) return
    const n = cal.events
    if (!(await dialogs.confirm({ title: tr('Delete calendar'), message: tr("Delete “{name}”{x}? Apps that sync it lose it too. This can't be undone.", { name: cal.name, x: n ? trn(n, ' and its {n} event', ' and its {n} events') : '' }), confirm: tr('Delete'), danger: true }))) return
    setBusy(true)
    try {
      await calendarsApi.remove(cal.id)
      qc.invalidateQueries({ queryKey: ['calendar-events'] })
      await refresh()
      onClose()
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  if (cal && !owner) {
    return (
      <Modal title={cal.name} onClose={onClose}>
        <p className="mb-4 text-read text-soft">
          {rich('Shared with you by {owner}, {x}.', { owner: <span className="font-medium">{cal.owner}</span>, x: cal.access === 'write' ? tr('to read and change') : tr('to read only') })}
        </p>
        <CopyRow label={tr('Address for apps')} value={cal.caldav} />
      </Modal>
    )
  }

  return (
    <Modal title={cal ? tr('Calendar settings') : tr('New calendar')} onClose={onClose}>
      <div className="two">
        <form onSubmit={save} className="space-y-3">
          <Field label={tr('Name')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} autoFocus={!cal} />
          </Field>
          <div>
            <div className="mb-1 text-read text-faint">{tr('Colour')}</div>
            <div className="flex flex-wrap items-center gap-2">
              {COLORS.map((c) => (
                <button key={c} type="button" aria-label={tr('Colour {x}', { x: c })} aria-pressed={color === c} onClick={() => setColor(c)} className={cx('h-8 w-8 rounded-full border-2', color === c ? 'border-ink' : 'border-transparent')} style={{ background: c }} />
              ))}
              <input type="color" aria-label={tr('Another colour')} value={color} onChange={(e) => setColor(e.target.value)} className="h-8 w-10 rounded-mark bg-transparent" />
            </div>
          </div>
          <div className="flex justify-end gap-2">
            <Button type="submit" variant="primary" busy={busy}>
              {cal ? tr('Save') : tr('Create')}
            </Button>
          </div>
        </form>
        {cal && (
          <div className="tall">
            <CalendarShares cal={cal} user={user} />
            <CalendarLink cal={cal} user={user} />
            <section className="mt-5 border-t border-lift pt-4">
              <CopyRow label={tr('Address for apps')} value={cal.caldav} />
            </section>
            <section className="mt-5 border-t border-lift pt-4">
              <Button variant="ghost" className="text-bad" onClick={remove} disabled={busy}>
                <Trash2 className="h-4 w-4" /> {tr('Delete calendar')}
              </Button>
            </section>
          </div>
        )}
      </div>
    </Modal>
  )
}

function CalendarShares({ cal, user }: { cal: Calendar; user: User }) {
  const qc = useQueryClient()
  const toast = useToast()
  const allowed = user.limits.sharePeople
  const people = useQuery({ queryKey: ['people'], queryFn: () => api.people(), enabled: allowed, staleTime: 60_000 })
  const [who, setWho] = useState('')
  const [access, setAccess] = useState<'read' | 'write'>('read')
  const [busy, setBusy] = useState(false)
  const shares = cal.shares ?? []
  if (!allowed && !shares.length) return null
  const taken = new Set(shares.map((s) => (s.userId ? `u${s.userId}` : `g${s.groupId}`)))
  const set = async (target: { userId?: number; groupId?: number }, a: 'read' | 'write') => {
    setBusy(true)
    try {
      await calendarsApi.share(cal.id, { ...target, access: a })
      await qc.invalidateQueries({ queryKey: ['calendars'] })
      return true
    } catch (err) {
      toast(errorText(err), 'error')
      return false
    } finally {
      setBusy(false)
    }
  }
  const others = (people.data?.users ?? []).filter((p) => p.id !== user.id && !taken.has(`u${p.id}`))
  const groups = (people.data?.groups ?? []).filter((g) => !taken.has(`g${g.id}`))
  return (
    <section className="mt-5 border-t border-lift pt-4">
      <h3 className="mb-1 text-read font-medium text-soft">{tr('Share with people')}</h3>
      <p className="mb-3 text-read text-faint">{tr('They see it in Browsy and in their calendar apps.')}</p>
      {shares.length > 0 && (
        <ul className="mb-3 space-y-2">
          {shares.map((s) => (
            <li key={s.id} className="flex items-center gap-2 text-read">
              {s.groupId ? <Users className="h-4 w-4 text-faint" aria-label={tr('Group')} /> : <span className="w-4" />}
              <span className="min-w-0 flex-1 truncate">{s.name}</span>
              <select aria-label={tr('Access for {name}', { name: s.name })} value={s.access} disabled={busy || !allowed} onChange={(e) => set(s.userId ? { userId: s.userId } : { groupId: s.groupId }, e.target.value as 'read' | 'write')} className="field">
                <option value="read">{tr('Can see')}</option>
                <option value="write">{tr('Can change')}</option>
              </select>
              <button
                type="button"
                aria-label={tr('Stop sharing with {name}', { name: s.name })}
                title={tr('Stop sharing')}
                className="rounded-mark p-1.5 text-faint hover:bg-lift"
                onClick={async () => {
                  await calendarsApi.unshare(cal.id, s.id).catch((err) => toast(errorText(err), 'error'))
                  qc.invalidateQueries({ queryKey: ['calendars'] })
                }}
              >
                <X className="h-4 w-4" />
              </button>
            </li>
          ))}
        </ul>
      )}
      {!allowed ? (
        <p className="text-read text-warn">{tr('Sharing with people is turned off for your account. You can still stop these shares.')}</p>
      ) : (
        <form
          onSubmit={async (e) => {
            e.preventDefault()
            if (!who) return
            const id = Number(who.slice(1))
            if (await set(who[0] === 'u' ? { userId: id } : { groupId: id }, access)) setWho('')
          }}
          className="flex flex-wrap items-center gap-2"
        >
          <select aria-label={tr('Person or group')} value={who} onChange={(e) => setWho(e.target.value)} className="field min-w-0 flex-1">
            <option value="">{tr('Choose a person or group…')}</option>
            {others.length > 0 && (
              <optgroup label={tr('People')}>
                {others.map((p) => (
                  <option key={p.id} value={`u${p.id}`}>
                    {p.name}
                  </option>
                ))}
              </optgroup>
            )}
            {groups.length > 0 && (
              <optgroup label={tr('Groups')}>
                {groups.map((g) => (
                  <option key={g.id} value={`g${g.id}`}>
                    {g.name}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
          <select aria-label={tr('Access')} value={access} onChange={(e) => setAccess(e.target.value as 'read' | 'write')} className="field">
            <option value="read">{tr('Can see')}</option>
            <option value="write">{tr('Can change')}</option>
          </select>
          <Button type="submit" variant="primary" busy={busy} disabled={!who}>
            {tr('Share')}
          </Button>
        </form>
      )}
    </section>
  )
}

function CalendarLink({ cal, user }: { cal: Calendar; user: User }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [busy, setBusy] = useState(false)
  const allowed = user.limits.shareLinks
  if (!allowed && !cal.link) return null
  const run = async (f: () => Promise<unknown>) => {
    setBusy(true)
    try {
      await f()
      await qc.invalidateQueries({ queryKey: ['calendars'] })
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="mt-5 border-t border-lift pt-4">
      <h3 className="mb-1 text-read font-medium text-soft">{tr('Subscription link')}</h3>
      <p className="mb-3 text-read text-faint">{tr('Anyone with the link can see this calendar, read only, in any calendar app (Outlook: Add calendar, From the internet). Apps check it every few hours.')}</p>
      {cal.link ? (
        <div className="space-y-2">
          <CopyRow label={tr('Link')} value={cal.link} />
          <div className="flex gap-2">
            <Button
              variant="ghost"
              busy={busy}
              onClick={async () => {
                if (await dialogs.confirm({ title: tr('New link'), message: tr('The old link stops working. Apps that use it need the new one.'), confirm: tr('Make a new link') })) run(() => calendarsApi.makeLink(cal.id))
              }}
            >
              {tr('New link')}
            </Button>
            <Button variant="ghost" className="text-bad" busy={busy} onClick={() => run(() => calendarsApi.removeLink(cal.id))}>
              {tr('Turn off')}
            </Button>
          </div>
        </div>
      ) : (
        <Button busy={busy} onClick={() => run(() => calendarsApi.makeLink(cal.id))}>
          {tr('Make a link')}
        </Button>
      )}
    </section>
  )
}

// ---- How to connect apps ----

function ConnectApps({ list, onClose }: { list: CalendarList; onClose: () => void }) {
  const toast = useToast()
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const server = list.caldav.replace(/\/caldav\/$/, '')
  const host = server.replace(/^https?:\/\//, '')
  const make = async () => {
    setBusy(true)
    try {
      setPw((await api.createAppPassword(tr('Calendar app'))).password)
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal title={tr('Connect your calendar apps')} onClose={onClose} wide>
      {!list.apps ? (
        <p className="text-read text-warn">{tr('Your account may only use the web app. Ask your admin to let you use apps.')}</p>
      ) : (
        <div className="two space-y-4 text-read">
          <div className="space-y-4">
            <p className="text-soft">{tr('Calendar apps sync with Browsy over CalDAV, both ways. Each app signs in with your username and an app password, never your own password.')}</p>
            <CopyRow label={tr('Server')} value={list.caldav} />
            <CopyRow label={tr('Username')} value={list.username} />
            {pw ? (
              <div>
                <CopyRow label={tr('App password (shown once)')} value={pw} />
                <p className="mt-1 text-side text-faint">{tr('You can remove it later in Account, App passwords.')}</p>
              </div>
            ) : (
              <Button onClick={make} busy={busy}>
                {tr('Make an app password')}
              </Button>
            )}
          </div>
          <dl className="tall space-y-3">
            <div>
              <dt className="font-medium">{tr('iPhone and iPad')}</dt>
              <dd className="text-faint">{tr('Settings, Apps, Calendar, Calendar Accounts, Add Account, Other, Add CalDAV Account. Server: {host}.', { host })}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('Mac')}</dt>
              <dd className="text-faint">{tr('Calendar, Settings, Accounts, +, Other CalDAV Account, Account type Manual. Server address: {server}.', { server })}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('Android')}</dt>
              <dd className="text-faint">{tr("Install DAVx⁵ (free on F-Droid, paid on Google Play), choose Login with URL and user name, and give the server above. Your calendars then show in the phone's own calendar app.")}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('eM Client, Thunderbird')}</dt>
              <dd className="text-faint">{tr('Add a CalDAV account or a new network calendar with the server above; they find your calendars.')}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('Outlook')}</dt>
              <dd className="text-faint">{tr("Outlook can't sync CalDAV by itself. To see a calendar, read only, give it the calendar's subscription link (calendar settings). To change events from Outlook on Windows, add the free CalDav Synchronizer add-in, with the calendar's own address.")}</dd>
            </div>
          </dl>
        </div>
      )}
    </Modal>
  )
}
