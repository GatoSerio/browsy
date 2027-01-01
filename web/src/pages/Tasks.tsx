import { useMemo, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Bell, ChevronDown, ChevronRight, Lock, Plus, Repeat, Settings, Smartphone, Trash2, Users } from 'lucide-react'
import { tasksApi, type Calendar, type Task, type TaskInput, type TaskLists, type User } from '../api'
import PageHeader from '../components/PageHeader'
import CalendarSettings, { AppLogin, COLORS } from '../components/CalendarSettings'
import ReminderList from '../components/ReminderList'
import RemindHere from '../components/RemindHere'
import { Chips } from '../components/Choice'
import { Button, Field, IconButton, Input, LoadError, Modal, Waiting, cx, errorText, useDialogs, useToast } from '../components/ui'
import { convertReminders } from '../lib/reminders'
import { locale, tr, trc, trn } from '../lib/i18n'

// Lists of tasks: to do, and to buy. Each is a calendar that holds tasks, so
// phones and apps sync them.

const pad = (n: number) => String(n).padStart(2, '0')
const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
const inDays = (n: number) => {
  const d = new Date()
  return ymd(new Date(d.getFullYear(), d.getMonth(), d.getDate() + n))
}
const LAST = 'browsy.tasks.last' // the list of the last new task

const isLate = (t: Task) => !t.done && !!t.due && (t.due.length > 10 ? new Date(t.due) < new Date() : t.due < inDays(0))

function dueText(due: string): string {
  const day = due.slice(0, 10)
  const d = new Date(`${day}T00:00`)
  const near = { [inDays(-1)]: tr('Yesterday'), [inDays(0)]: tr('Today'), [inDays(1)]: tr('Tomorrow') }[day]
  const date = near ?? d.toLocaleDateString(locale, { weekday: 'short', day: 'numeric', month: 'short', ...(d.getFullYear() !== new Date().getFullYear() ? { year: 'numeric' } : {}) })
  return due.length > 10 ? `${date}, ${new Date(due).toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' })}` : date
}

const REPEATS = { daily: tr('Every day'), weekly: tr('Every week'), monthly: tr('Every month'), yearly: tr('Every year'), keep: tr('Repeats') } as const

export default function Tasks({ user }: { user: User }) {
  const q = useQuery({ queryKey: ['tasks'], queryFn: tasksApi.list, refetchInterval: 60_000 })
  const [params, setParams] = useSearchParams()
  const [settings, setSettings] = useState<Calendar | 'new' | null>(null)
  const [editing, setEditing] = useState<Task | null>(null)
  const [connect, setConnect] = useState(false)
  const lists = q.data?.lists ?? []
  const asked = Number(params.get('list'))
  const shown = lists.find((l) => l.id === asked)
  const choose = (id: number) => setParams(id ? { list: String(id) } : {}, { replace: true })
  const writable = lists.filter((l) => l.access !== 'read')

  return (
    <div>
      <PageHeader title={tr('Tasks')}>
        <IconButton label={tr('Connect your apps')} onClick={() => setConnect(true)}>
          <Smartphone className="h-5 w-5" />
        </IconButton>
        {shown && (
          <IconButton label={tr('Settings for {name}', { name: shown.name })} onClick={() => setSettings(shown)}>
            <Settings className="h-5 w-5" />
          </IconButton>
        )}
        <Button onClick={() => setSettings('new')} aria-label={tr('New list')}>
          <Plus className="h-4 w-4" /> <span className="hidden sm:inline">{tr('List')}</span>
        </Button>
      </PageHeader>
      {q.isPending ? (
        <Waiting label={tr('Loading your tasks…')} className="py-16" />
      ) : q.isError ? (
        <LoadError query={q} />
      ) : (
        <div className="mx-auto max-w-3xl p-3 sm:p-4">
          {lists.length > 1 && (
            <Chips
              label={tr('List')}
              className="mb-4"
              value={shown?.id ?? 0}
              onChange={choose}
              options={[
                [0, tr('All')] as const,
                ...lists.map((l) => {
                  const n = q.data.tasks.filter((t) => t.list === l.id && !t.done).length
                  return [
                    l.id,
                    <span key={l.id} className="min-w-0 truncate">
                      {l.name}
                      {n > 0 && <span className="ml-1.5 text-side opacity-70">{n.toLocaleString(locale)}</span>}
                    </span>,
                    <span key="c" className="flex items-center gap-1.5">
                      <span className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ background: l.color || COLORS[0] }} />
                      {l.access === 'read' ? <Lock className="h-3.5 w-3.5" aria-label={tr('Read only')} /> : l.access === 'write' || l.shares?.length ? <Users className="h-3.5 w-3.5" aria-label={tr('Shared')} /> : null}
                    </span>,
                  ] as const
                }),
              ]}
            />
          )}
          <Adding key={shown?.id ?? 0} lists={shown ? (shown.access === 'read' ? [] : [shown]) : writable} />
          <TaskRows tasks={q.data.tasks.filter((t) => !shown || t.list === shown.id)} lists={lists} one={shown} onOpen={setEditing} />
          <div className="mt-8 rounded-card bg-raised p-2 [&>label]:mt-0 [&>label]:border-0">
            <RemindHere />
          </div>
        </div>
      )}
      {editing && <TaskDialog key={editing.name} task={editing} lists={lists} onClose={() => setEditing(null)} />}
      {settings && <CalendarSettings tasks={settings === 'new' || settings.components.length === 1} cal={settings === 'new' ? undefined : lists.find((l) => l.id === settings.id)} user={user} onClose={() => setSettings(null)} onMade={choose} />}
      {connect && q.data && <ConnectTasks list={q.data} onClose={() => setConnect(false)} />}
    </div>
  )
}

// A line to write in: Enter adds it, and the next can be written at once.
// Several pasted lines are several tasks.
function Adding({ lists }: { lists: Calendar[] }) {
  const qc = useQueryClient()
  const toast = useToast()
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const box = useRef<HTMLInputElement>(null)
  const last = Number(localStorage.getItem(LAST))
  const [to, setTo] = useState(() => lists.find((l) => l.id === last)?.id ?? lists[0]?.id)
  if (!lists.length) return null
  const add = async (titles: string[]) => {
    const l = titles.map((t) => t.replace(/^\s*(?:[-*•]|\d+[.)])\s+/, '').trim()).filter(Boolean)
    if (!l.length || busy) return
    setBusy(true)
    try {
      await tasksApi.add(to, l.map((title) => ({ title })))
      localStorage.setItem(LAST, String(to))
      setText('')
      await qc.invalidateQueries({ queryKey: ['tasks'] })
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
    box.current?.focus()
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        void add([text])
      }}
      className="mb-4 flex flex-wrap gap-2"
    >
      <Input
        ref={box}
        value={text}
        maxLength={500}
        onChange={(e) => setText(e.target.value)}
        onPaste={(e) => {
          const lines = e.clipboardData.getData('text/plain').split(/\r?\n/).filter((x) => x.trim())
          if (lines.length < 2 || text.trim()) return
          e.preventDefault()
          void add(lines.slice(0, 500))
        }}
        placeholder={tr('Add a task')}
        aria-label={tr('Add a task')}
        enterKeyHint="done"
        className="w-auto min-w-32 flex-1"
      />
      {lists.length > 1 && (
        <select aria-label={tr('List')} value={to} onChange={(e) => setTo(Number(e.target.value))} className="field max-w-28 sm:max-w-40">
          {lists.map((l) => (
            <option key={l.id} value={l.id}>
              {l.name}
            </option>
          ))}
        </select>
      )}
      <Button type="submit" variant="primary" aria-label={tr('Add')} busy={busy} disabled={!text.trim()}>
        {!busy && <Plus className="h-4 w-4 sm:hidden" />} <span className="hidden sm:inline">{tr('Add')}</span>
      </Button>
    </form>
  )
}

function TaskRows({ tasks, lists, one, onOpen }: { tasks: Task[]; lists: Calendar[]; one?: Calendar; onOpen: (t: Task) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()
  const [done, setDone] = useState(false)
  const again = () => qc.invalidateQueries({ queryKey: ['tasks'] })

  // Parts of a task stand under it, where both are still to do.
  const { groups, over } = useMemo(() => {
    const open = tasks.filter((t) => !t.done)
    const ids = new Map(open.map((t) => [`${t.list} ${t.uid}`, t]))
    const under = new Map<Task, Task[]>()
    const tops: Task[] = []
    for (const t of open) {
      const p = t.parent && t.parent !== t.uid ? ids.get(`${t.list} ${t.parent}`) : undefined
      if (p && !p.parent) under.set(p, [...(under.get(p) ?? []), t])
      else tops.push(t)
    }
    const [today, week] = [inDays(0), inDays(7)]
    const when = (t: Task) => (!t.due ? 4 : isLate(t) ? 0 : t.due.slice(0, 10) <= today ? 1 : t.due.slice(0, 10) <= week ? 2 : 3)
    const names = [tr('Late'), tr('Today'), tr('In the next days'), tr('Later'), tr('With no date')]
    const groups = names.map((name, i) => ({ name, rows: tops.filter((t) => when(t) === i).flatMap((t) => [{ t, part: false }, ...(under.get(t) ?? []).map((t) => ({ t, part: true }))]) })).filter((g) => g.rows.length)
    return { groups, over: tasks.filter((t) => t.done) }
  }, [tasks])

  const tick = async (t: Task, to: boolean, quiet?: boolean) => {
    // At once on the screen; what the server has comes after.
    qc.setQueryData(['tasks'], (d: TaskLists | undefined) => d && { ...d, tasks: d.tasks.map((x) => (x.list === t.list && x.name === t.name ? { ...x, done: to } : x)) })
    try {
      await tasksApi.tick(t, to)
      if (to && !quiet && !t.repeat) toast(tr('“{title}” is done', { title: t.title }), 'info', { label: tr('Undo'), run: () => void tick(t, false, true) })
      if (to && t.repeat) toast(tr('“{title}” is done. It comes again the next time.', { title: t.title }))
    } catch (e) {
      toast(errorText(e), 'error')
    }
    await again()
  }
  const clear = async () => {
    if (!one || !(await confirm({ title: tr('Delete what is done?'), message: trn(over.length, '{n} task goes from “{list}”, also in the apps that sync it.', '{n} tasks go from “{list}”, also in the apps that sync it.', { list: one.name }), confirm: tr('Delete'), danger: true }))) return
    await tasksApi.clear(one.id).catch((e) => toast(errorText(e), 'error'))
    await again()
  }
  const row = (t: Task, part?: boolean) => {
    const list = lists.find((l) => l.id === t.list)
    return (
      <li key={`${t.list} ${t.name}`} className={cx('flex items-start gap-1 rounded-control hover:bg-lift/50', part && 'ml-8')}>
        <label className="flex h-11 w-11 shrink-0 cursor-pointer items-center justify-center">
          <input type="checkbox" checked={t.done} disabled={list?.access === 'read'} onChange={(e) => void tick(t, e.target.checked)} aria-label={tr('Done: {title}', { title: t.title })} className="h-5 w-5" style={{ accentColor: list?.color }} />
        </label>
        <button onClick={() => onOpen(t)} className="min-w-0 flex-1 py-2.5 pr-2 text-left">
          <span className={cx('block text-read break-words', t.done && 'text-faint line-through')}>
            {t.priority === 'high' && !t.done && <span className="mr-1 font-semibold text-warn" title={tr('High priority')}>!</span>}
            {t.title || tr('(No title)')}
          </span>
          {(t.due || t.notes || (!one && lists.length > 1)) && (
            <span className="flex flex-wrap items-center gap-x-2 text-side text-faint">
              {t.due && !t.done && (
                <span className={cx('inline-flex items-center gap-1', isLate(t) && 'text-bad')}>
                  {t.repeat && <Repeat className="h-3 w-3" aria-label={REPEATS[t.repeat]} />}
                  {!!t.reminders?.length && <Bell className="h-3 w-3" aria-label={tr('With a reminder')} />}
                  {dueText(t.due)}
                </span>
              )}
              {!one && lists.length > 1 && list && <span className="truncate">{list.name}</span>}
              {t.notes && <span className="max-w-full truncate">{t.notes.split('\n')[0]}</span>}
            </span>
          )}
        </button>
      </li>
    )
  }
  if (!tasks.length) return <p className="py-10 text-center text-read text-faint">{tr('Nothing to do. Write above what you don’t want to forget.')}</p>
  return (
    <>
      {groups.map((g) => (
        <section key={g.name} className="mb-4">
          {(groups.length > 1 || g.rows[0].t.due) && <h2 className={cx('mb-1 px-3 text-read font-medium', g.name === tr('Late') ? 'text-bad' : 'text-soft')}>{g.name}</h2>}
          <ul>{g.rows.map(({ t, part }) => row(t, part))}</ul>
        </section>
      ))}
      {!groups.length && <p className="py-8 text-center text-read text-faint">{tr('All done.')}</p>}
      {over.length > 0 && (
        <section>
          <div className="flex items-center gap-2">
            <button onClick={() => setDone(!done)} aria-expanded={done} className="flex min-h-11 flex-1 items-center gap-2 px-3 text-read font-medium text-soft hover:text-ink">
              {done ? <ChevronDown className="h-4 w-4" /> : <ChevronRight className="h-4 w-4" />} {tr('Done')} <span className="text-side text-faint">{over.length.toLocaleString(locale)}</span>
            </button>
            {done && one && one.access !== 'read' && (
              <Button small variant="ghost" onClick={clear}>
                <Trash2 className="h-4 w-4" /> {tr('Delete what is done')}
              </Button>
            )}
          </div>
          {done && <ul>{over.map((t) => row(t))}</ul>}
        </section>
      )}
    </>
  )
}

type Form = { title: string; notes: string; day: string; time: string; priority: Task['priority'] | ''; repeat: Task['repeat'] | ''; interval: number; reminders: number[]; list: number }

function TaskDialog({ task, lists, onClose }: { task: Task; lists: Calendar[]; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm } = useDialogs()
  const from = {
    title: task.title,
    notes: task.notes ?? '',
    day: task.due?.slice(0, 10) ?? '',
    time: task.due?.slice(11) ?? '',
    priority: task.priority ?? ('' as const),
    repeat: task.repeat ?? ('' as const),
    interval: task.interval ?? 1,
    reminders: task.reminders ?? [],
    list: task.list,
  }
  const [clean] = useState<Form>(from)
  const [f, setF] = useState<Form>(from)
  const [busy, setBusy] = useState(false)
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }))
  const dirty = JSON.stringify(f) !== JSON.stringify(clean)
  const readOnly = lists.find((l) => l.id === task.list)?.access === 'read'
  const setWhen = (p: { day?: string; time?: string }) => {
    const n = { ...f, ...p }
    if (!n.day) return set({ day: '', time: '', repeat: '', reminders: [] })
    const allDay = !n.time
    set({ ...p, reminders: f.reminders.length && allDay !== !f.time ? convertReminders(f.reminders, allDay) : f.reminders })
  }
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true)
    try {
      await f()
      onClose()
    } catch (e) {
      toast(errorText(e), 'error')
      setBusy(false)
    }
    await Promise.all([qc.invalidateQueries({ queryKey: ['tasks'] }), qc.invalidateQueries({ queryKey: ['calendars'] })])
  }
  const save = (e: React.FormEvent) => {
    e.preventDefault()
    const t: TaskInput = {
      name: task.name,
      etag: task.etag,
      list: f.list,
      title: f.title,
      notes: f.notes,
      due: f.day && f.time ? `${f.day}T${f.time}` : f.day,
      priority: f.priority || undefined,
      repeat: f.repeat || undefined,
      interval: f.interval,
      reminders: JSON.stringify(f.reminders) === JSON.stringify(clean.reminders) ? undefined : f.reminders,
    }
    void act(() => tasksApi.save(task.list, t))
  }
  const remove = async () => {
    if (await confirm({ title: tr('Delete task'), message: tr('Delete “{title}”? Apps that sync it lose it too.', { title: task.title }), confirm: tr('Delete'), danger: true })) void act(() => tasksApi.remove(task))
  }
  return (
    <Modal title={tr('Task')} onClose={onClose} dirty={dirty}>
      <form onSubmit={save}>
        <fieldset disabled={readOnly} className="space-y-3">
          <Field label={tr('Title')}>
            <Input value={f.title} onChange={(e) => set({ title: e.target.value })} required maxLength={500} />
          </Field>
          <div className="grid grid-cols-2 gap-3">
            <Field label={tr('Due')}>
              <Input type="date" value={f.day} onChange={(e) => setWhen({ day: e.target.value })} />
            </Field>
            <Field label={trc('clock', 'Time')}>
              <Input type="time" value={f.time} disabled={!f.day || readOnly} onChange={(e) => setWhen({ time: e.target.value })} />
            </Field>
            {f.day && (
              <Field label={tr('Repeat')}>
                <select value={f.repeat} onChange={(e) => set({ repeat: e.target.value as Form['repeat'], interval: 1 })} className="field w-full">
                  <option value="">{tr('Never')}</option>
                  <option value="daily">{REPEATS.daily}</option>
                  <option value="weekly">{REPEATS.weekly}</option>
                  <option value="monthly">{REPEATS.monthly}</option>
                  <option value="yearly">{REPEATS.yearly}</option>
                  {clean.repeat === 'keep' && <option value="keep">{tr('As its app made it')}</option>}
                </select>
              </Field>
            )}
            {f.repeat && f.repeat !== 'keep' && (
              <Field label={{ daily: tr('Every how many days'), weekly: tr('Every how many weeks'), monthly: tr('Every how many months'), yearly: tr('Every how many years') }[f.repeat]}>
                <Input type="number" min={1} max={999} value={f.interval} onChange={(e) => set({ interval: Number(e.target.value) })} />
              </Field>
            )}
            <Field label={tr('Priority')}>
              <select value={f.priority} onChange={(e) => set({ priority: e.target.value as Form['priority'] })} className="field w-full">
                <option value="">{trc('priority', 'None')}</option>
                <option value="high">{tr('High')}</option>
                <option value="medium">{tr('Medium')}</option>
                <option value="low">{tr('Low')}</option>
              </select>
            </Field>
            {lists.length > 1 && (
              <Field label={tr('List')}>
                <select value={f.list} onChange={(e) => set({ list: Number(e.target.value) })} className="field w-full">
                  {lists
                    .filter((l) => l.access !== 'read' || l.id === task.list)
                    .map((l) => (
                      <option key={l.id} value={l.id}>
                        {l.name}
                      </option>
                    ))}
                </select>
              </Field>
            )}
          </div>
          {f.day && <ReminderList task value={f.reminders} allDay={!f.time} onChange={(reminders) => set({ reminders })} />}
          <Field label={tr('Notes')}>
            <textarea value={f.notes} onChange={(e) => set({ notes: e.target.value })} rows={4} maxLength={20000} className="field w-full" />
          </Field>
        </fieldset>
        <div className="mt-4 flex gap-2">
          {!readOnly && (
            <Button type="button" variant="ghost" className="mr-auto text-bad" onClick={remove} disabled={busy}>
              <Trash2 className="h-4 w-4" /> {tr('Delete')}
            </Button>
          )}
          <Button type="button" onClick={onClose} className={readOnly ? 'ml-auto' : ''}>
            {readOnly ? tr('Close') : tr('Cancel')}
          </Button>
          {!readOnly && (
            <Button type="submit" variant="primary" busy={busy} disabled={!dirty}>
              {tr('Save')}
            </Button>
          )}
        </div>
      </form>
    </Modal>
  )
}

function ConnectTasks({ list, onClose }: { list: TaskLists; onClose: () => void }) {
  return (
    <Modal title={tr('Connect your apps')} onClose={onClose} wide>
      {!list.apps ? (
        <p className="text-read text-warn">{tr('Your account may only use the web app. Ask your admin to let you use apps.')}</p>
      ) : (
        <div className="two space-y-4 text-read">
          <div className="space-y-4">
            <p className="text-soft">{tr('Your lists sync with apps for tasks over CalDAV, both ways. An account that syncs your calendars has them already.')}</p>
            <AppLogin server={list.caldav} username={list.username} app={tr('Tasks app')} />
          </div>
          <dl className="tall space-y-3">
            <div>
              <dt className="font-medium">{tr('iPhone, iPad and Mac')}</dt>
              <dd className="text-faint">{tr('Add the CalDAV account as the Calendar page says, and turn on Reminders in it. The lists show in the Reminders app.')}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('Android')}</dt>
              <dd className="text-faint">{tr('Set up DAVx⁵ with the server above, and install Tasks.org or jtx Board: DAVx⁵ gives them your lists.')}</dd>
            </div>
            <div>
              <dt className="font-medium">{tr('eM Client, Thunderbird')}</dt>
              <dd className="text-faint">{tr('The CalDAV account that has your calendars shows the tasks too.')}</dd>
            </div>
          </dl>
        </div>
      )}
    </Modal>
  )
}
