import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Copy, Trash2, Users, X } from 'lucide-react'
import { api, calendarsApi, type CalShare, type Calendar, type User } from '../api'
import { copyText } from '../lib/clipboard'
import { rich, tr, trn } from '../lib/i18n'
import { Button, Field, IconButton, Input, Modal, cx, errorText, useDialogs, useToast } from './ui'

// The settings of a calendar or a list of tasks, and what address books have
// of them too: who else has it, and its address for apps.

export const COLORS = ['#0ea5e9', '#22c55e', '#eab308', '#f97316', '#ef4444', '#ec4899', '#a855f7', '#64748b']


export function CopyRow({ label, value }: { label: string; value: string }) {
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

// tasks: it is a list of tasks.
export default function CalendarSettings({ cal, tasks, user, onClose, onMade }: { cal?: Calendar; tasks?: boolean; user: User; onClose: () => void; onMade?: (id: number) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const [name, setName] = useState(cal?.name ?? '')
  const [color, setColor] = useState(cal?.color || COLORS[0])
  const [busy, setBusy] = useState(false)
  const owner = !cal || cal.access === 'owner'
  const refresh = () => Promise.all([qc.invalidateQueries({ queryKey: ['calendars'] }), qc.invalidateQueries({ queryKey: ['tasks'] })])

  const save = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      if (cal) await calendarsApi.update(cal.id, { name, color })
      else {
        const made = await calendarsApi.create(name, color, tasks)
        onMade?.(made.id)
      }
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
    if (!(await dialogs.confirm({ title: tasks ? tr('Delete list') : tr('Delete calendar'), message: tr("Delete “{name}”{x}? Apps that sync it lose it too. This can't be undone.", { name: cal.name, x: !n ? '' : tasks ? trn(n, ' and its {n} task', ' and its {n} tasks') : trn(n, ' and its {n} event', ' and its {n} events') }), confirm: tr('Delete'), danger: true }))) return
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
    <Modal title={cal ? (tasks ? tr('List settings') : tr('Calendar settings')) : tasks ? tr('New list') : tr('New calendar')} onClose={onClose}>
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
            <SetShares
              shares={cal.shares ?? []}
              user={user}
              hint={tasks ? tr('They see it in Browsy and in their apps for tasks.') : tr('They see it in Browsy and in their calendar apps.')}
              share={(b) => calendarsApi.share(cal.id, b)}
              unshare={(id) => calendarsApi.unshare(cal.id, id)}
              onChanged={refresh}
            />
            {!tasks && <CalendarLink cal={cal} user={user} />}
            <section className="mt-5 border-t border-lift pt-4">
              <CopyRow label={tr('Address for apps')} value={cal.caldav} />
            </section>
            <section className="mt-5 border-t border-lift pt-4">
              <Button variant="ghost" className="text-bad" onClick={remove} disabled={busy}>
                <Trash2 className="h-4 w-4" /> {tasks ? tr('Delete list') : tr('Delete calendar')}
              </Button>
            </section>
          </div>
        )}
      </div>
    </Modal>
  )
}

type ShareWith = { userId?: number; groupId?: number; access: 'read' | 'write' }

// Who else has a calendar, a list of tasks or an address book.
export function SetShares({ shares, user, hint, share, unshare, onChanged }: { shares: CalShare[]; user: User; hint: string; share: (b: ShareWith) => Promise<unknown>; unshare: (id: number) => Promise<unknown>; onChanged: () => Promise<unknown> }) {
  const toast = useToast()
  const allowed = user.limits.sharePeople
  const people = useQuery({ queryKey: ['people'], queryFn: () => api.people(), enabled: allowed, staleTime: 60_000 })
  const [who, setWho] = useState('')
  const [access, setAccess] = useState<'read' | 'write'>('read')
  const [busy, setBusy] = useState(false)
  if (!allowed && !shares.length) return null
  const taken = new Set(shares.map((s) => (s.userId ? `u${s.userId}` : `g${s.groupId}`)))
  const set = async (target: { userId?: number; groupId?: number }, a: 'read' | 'write') => {
    setBusy(true)
    try {
      await share({ ...target, access: a })
      await onChanged()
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
      <p className="mb-3 text-read text-faint">{hint}</p>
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
                  await unshare(s.id).catch((err) => toast(errorText(err), 'error'))
                  await onChanged()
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

// What an app asks for: the server, the name and a password of its own.
export function AppLogin({ server, username, app }: { server: string; username: string; app: string }) {
  const toast = useToast()
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const make = async () => {
    setBusy(true)
    try {
      setPw((await api.createAppPassword(app)).password)
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
            <CopyRow label={tr('Server')} value={server} />
            <CopyRow label={tr('Username')} value={username} />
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
    </>
  )
}
