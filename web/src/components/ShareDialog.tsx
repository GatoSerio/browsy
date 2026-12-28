import { useState } from 'react'
import { copyText } from '../lib/clipboard'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, Lock, Mail, Pencil, Users, X } from 'lucide-react'
import { api, type Share, type User } from '../api'
import { formatDate, kindOf } from '../lib/format'
import Avatar from './Avatar'
import { EmailOption, useLinkEmail } from './LinkEmail'
import { expiryText, shareUseText } from '../lib/links'
import { Button, Field, Input, Modal, Spinner, cx, errorText, useToast } from './ui'
import { Chips } from './Choice'
import { rich, tr, trServer } from '../lib/i18n'

// The server's public address for links (BROWSY_SHARE_URL) when it has one,
// else the address this page is open on.
export const shareUrl = (s: Share) => s.url ?? `${window.location.origin}/s/${s.token}`

// Without a public address, a link made from a private address (Tailscale,
// home network, this machine) only opens for people who can reach it too.
export function privateOnly(s: { url?: string }) {
  if (s.url) return false
  const h = window.location.hostname
  return (
    h === 'localhost' ||
    h.endsWith('.ts.net') ||
    h.endsWith('.local') ||
    !h.includes('.') ||
    /^(127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.)/.test(h) ||
    h.startsWith('[')
  )
}

export const EXPIRY: [number, string][] = [
  [1, tr('1 day')],
  [7, tr('7 days')],
  [30, tr('30 days')],
  [0, tr('No end date')],
]

export function shareStatus(s: Share): { label: string; tone: 'ok' | 'off' } {
  if (s.revoked) return { label: tr('Turned off'), tone: 'off' }
  if (s.expired) return { label: tr('Expired'), tone: 'off' }
  if (s.expiresAt) return { label: tr('Until {date}', { date: formatDate(s.expiresAt) }), tone: 'ok' }
  return { label: tr('No expiry'), tone: 'ok' }
}

export function CopyButton({ text, label = tr('Copy link') }: { text: string; label?: string }) {
  const [done, setDone] = useState(false)
  return (
    <Button
      onClick={async () => {
        if (await copyText(text)) {
          setDone(true)
          setTimeout(() => setDone(false), 1500)
        }
      }}
    >
      {done ? <Check className="h-4 w-4 text-good" /> : <Copy className="h-4 w-4" />} {done ? tr('Copied') : label}
    </Button>
  )
}

// Share one file or folder: with people (for what is in My files) and by a
// public link, and manage its existing links.
// Of a module's (an album), path is its name for it, and done and note say
// what the link does.
type Props = { disk: string; path: string; name: string; isDir: boolean; module?: string; days?: number; done?: string; note?: string; onClose: () => void }

export default function ShareDialog({ disk, path, name, isDir, module, days: lasts = 7, done, note, onClose }: Props) {
  const qc = useQueryClient()
  const toast = useToast()
  const existing = useQuery({ queryKey: ['shares', module ?? '', disk, path], queryFn: () => api.shares({ disk, path, module }), staleTime: 0 }) // counts change as people use it
  const limits = useQuery<User>({ queryKey: ['me'], queryFn: api.me }).data?.limits
  const maxDays = limits?.linkMaxDays ?? 0
  const needPassword = limits?.linkPassword ?? false
  const expiry = EXPIRY.filter(([d]) => !maxDays || (d > 0 && d <= maxDays))
  if (maxDays && !expiry.some(([d]) => d === maxDays)) expiry.push([maxDays, tr('{maxDays} days', { maxDays })])
  const [days, setDays] = useState(maxDays && maxDays < lasts ? maxDays : lasts)
  const [usePassword, setUsePassword] = useState(false)
  const [password, setPassword] = useState('')
  // Text files can be shared for editing, live (the server checks it's text).
  const editable = !module && !isDir && kindOf(name) === 'text'
  const [canEdit, setCanEdit] = useState(false)
  const [notify, setNotify] = useState(false)
  const email = useLinkEmail()
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<Share | null>(null)

  const create = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      const s = await api.createShare({ module, disk, path, expiresDays: days, password: usePassword || needPassword ? password : undefined, canEdit: editable && canEdit, notify })
      setCreated(s)
      qc.invalidateQueries({ queryKey: ['shares'] })
      copyText(shareUrl(s))
    } catch (err) {
      toast(errorText(err), 'error')
    } finally {
      setBusy(false)
    }
  }

  const live = (existing.data ?? []).filter((s) => s.id !== created?.id)

  return (
    <Modal title={tr('Share “{name}”', { name })} onClose={onClose}>
      <div className="two">
        {!module && <PeopleSection disk={disk} path={path} />}
        {created ? (
          <div className="tall space-y-3">
            <p className="text-read text-soft">
              {done ?? (isDir ? tr('Anyone with this link can browse and download this folder') : created.canEdit ? tr('Anyone with this link can view, download and edit this file, live with everyone else who has it open') : tr('Anyone with this link can view and download this file'))}
              {created.hasPassword ? tr(' after entering the password') : ''}. {expiryText(created.expiresAt)}.
            </p>
            {privateOnly(created) && (
              <p className="rounded-control bg-warn-wash p-3 text-read text-warn">
                {rich('This link uses the address you’re on ({host}), which only works on your own network or tailnet. To share with anyone, ask an admin to set <code>BROWSY_SHARE_URL</code> to Browsy’s public address.', { host: window.location.host, code: (x) => <code className="font-mono">{x}</code> })}
              </p>
            )}
            <Input readOnly value={shareUrl(created)} onFocus={(e) => e.currentTarget.select()} aria-label={tr('Share link')} className="font-mono text-read" />
            <div className="flex justify-end gap-2">
              <CopyButton text={shareUrl(created)} />
              <Button variant="primary" onClick={onClose}>
                {tr('Done')}
              </Button>
            </div>
          </div>
        ) : limits && !limits.shareLinks ? (
          <p className="text-read text-faint">{tr('Share links are turned off for you. Ask an admin if you need one.')}</p>
        ) : (
          <form onSubmit={create} className="tall space-y-4">
            <h3 className="text-read font-medium text-soft">{tr('By link')}</h3>
            <p className="text-read text-faint">
              {tr('Make a link for people without a Browsy account. They need to reach Browsy, so the link only works for people outside your network if Browsy is published on the internet (a Cloudflare Tunnel, Tailscale Funnel or a reverse proxy).')}
            </p>
            {note && <p className="text-read text-faint">{note}</p>}
            <Chips title={tr('Link works for')} label={tr('Link works for')} value={days} onChange={setDays} options={expiry} />
            {maxDays > 0 && <p className="-mt-2 text-side text-faint">{tr('Your links can last at most {maxDays} days.', { maxDays })}</p>}
            {editable && (
              <label className="flex items-start gap-2 text-read">
                <input type="checkbox" checked={canEdit} onChange={(e) => setCanEdit(e.target.checked)} />
                <span>
                  {tr('Let them edit it')}
                  <span className="block text-side text-faint">{tr('They type a name and edit alongside you. Their changes are saved under your name, and earlier versions are kept.')}</span>
                </span>
              </label>
            )}
            {needPassword ? (
              <p className="text-side text-faint">{tr('Your links need a password.')}</p>
            ) : (
              <label className="flex items-center gap-2 text-read">
                <input type="checkbox" checked={usePassword} onChange={(e) => setUsePassword(e.target.checked)} /> {tr('Require a password')}
              </label>
            )}
            {(usePassword || needPassword) && (
              <Field label={tr('Password for the link')}>
                <Input type="text" value={password} onChange={(e) => setPassword(e.target.value)} minLength={8} required autoComplete="off" placeholder={tr('At least 8 characters')} />
              </Field>
            )}
            <EmailOption checked={notify} onChange={setNotify} what={tr('Email me when someone opens this link')} />
            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={onClose}>
                {tr('Cancel')}
              </Button>
              <Button type="submit" variant="primary" busy={busy}>
                {tr('Create link')}
              </Button>
            </div>
          </form>
        )}

        {existing.isLoading ? (
          <Spinner className="mt-4" />
        ) : (
          live.length > 0 && (
            <section className="mt-5 border-t border-lift pt-4">
              <h3 className="mb-2 text-read font-medium text-soft">{tr('Existing links')}</h3>
              <ul className="space-y-2">
                {live.map((s) => {
                  const st = shareStatus(s)
                  return (
                    <li key={s.id} className="flex flex-wrap items-center gap-2 text-read">
                      <span className={cx('min-w-0 flex-1', st.tone === 'off' && 'text-faint')}>
                        {s.hasPassword && <Lock className="mr-1 inline h-3.5 w-3.5" aria-label={tr('Password')} />}
                        {s.canEdit && <Pencil className="mr-1 inline h-3.5 w-3.5" aria-label={tr('Can edit')} />}
                        {s.notify && <Mail className="mr-1 inline h-3.5 w-3.5" aria-label={tr('Emails you')} />}
                        {s.revoked ? tr('Turned off') : expiryText(s.expiresAt, s.expired)}
                        <span className="block text-side text-faint">{shareUseText(s)}</span>
                      </span>
                      {st.tone === 'ok' && <CopyButton text={shareUrl(s)} label={tr('Copy')} />}
                      {s.canEdit && (
                        <Button
                          variant="ghost"
                          onClick={async () => {
                            await api.updateShare(s.id, { canEdit: false }).catch((e) => toast(errorText(e), 'error'))
                            qc.invalidateQueries({ queryKey: ['shares'] })
                          }}
                        >
                          {tr('Stop editing')}
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        onClick={async () => {
                          await api.updateShare(s.id, { revoked: !s.revoked }).catch((e) => toast(errorText(e), 'error'))
                          qc.invalidateQueries({ queryKey: ['shares'] })
                        }}
                      >
                        {s.revoked ? tr('Turn on') : tr('Turn off')}
                      </Button>
                      {(s.notify || email.data?.canEmail) && (
                        <Button
                          variant="ghost"
                          onClick={async () => {
                            await api.updateShare(s.id, { notify: !s.notify }).catch((e) => toast(errorText(e), 'error'))
                            qc.invalidateQueries({ queryKey: ['shares'] })
                          }}
                        >
                          {s.notify ? tr('Stop emails') : tr('Email me')}
                        </Button>
                      )}
                    </li>
                  )
                })}
              </ul>
            </section>
          )
        )}
      </div>
    </Modal>
  )
}

const ACCESS_LABEL = { read: tr('Can look'), write: tr('Can change') } as const

// Share with people and groups: for what is in My files.
function PeopleSection({ disk, path }: { disk: string; path: string }) {
  const qc = useQueryClient()
  const toast = useToast()
  const info = useQuery({ queryKey: ['people-shares', disk, path], queryFn: () => api.peopleShares({ disk, path }) })
  const people = useQuery({ queryKey: ['people'], queryFn: () => api.people(), enabled: !!info.data?.canShare, staleTime: 60_000 })
  const [who, setWho] = useState('')
  const [access, setAccess] = useState<'read' | 'write'>('read')
  const [busy, setBusy] = useState(false)
  if (!info.data || (!info.data.canShare && info.data.shares.length === 0)) return null
  const off = !info.data.canShare
  const shares = info.data.shares
  const taken = new Set(shares.map((s) => (s.userId ? `u${s.userId}` : `g${s.groupId}`)))
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['people-shares'] })
  }
  const set = async (target: { userId?: number; groupId?: number }, a: 'read' | 'write') => {
    setBusy(true)
    try {
      await api.setPeopleShare({ disk, path, ...target, access: a })
      refresh()
      return true
    } catch (err) {
      toast(errorText(err), 'error')
      return false
    } finally {
      setBusy(false)
    }
  }
  const add = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!who) return
    const id = Number(who.slice(1))
    if (await set(who[0] === 'u' ? { userId: id } : { groupId: id }, access)) setWho('')
  }
  const canWrite = info.data.maxAccess === 'write'
  return (
    <section className="mb-5 border-b border-lift pb-5">
      <h3 className="mb-1 text-read font-medium text-soft">{tr('With people')}</h3>
      <p className="mb-3 text-read text-faint">{tr('They find it at their top level, in Browsy and in the Nextcloud apps.')}</p>
      {shares.length > 0 && (
        <ul className="mb-3 space-y-2">
          {shares.map((s) => (
            <li key={s.id} className="flex items-center gap-2 text-read">
              {s.groupId ? (
                <Users className="h-4 w-4 text-faint" aria-label={tr('Group')} />
              ) : (
                <Avatar id={s.userId ?? 0} name={s.username ?? '?'} version={people.data?.users.find((p) => p.id === s.userId)?.avatar} size={22} />
              )}
              <span className="min-w-0 flex-1 truncate">{s.username || s.group}</span>
              <select
                aria-label={tr('Access for {username}', { username: s.username || s.group })}
                value={s.access}
                disabled={busy || off}
                onChange={(e) => set(s.userId ? { userId: s.userId } : { groupId: s.groupId }, e.target.value as 'read' | 'write')}
                className="field"
              >
                <option value="read">{ACCESS_LABEL.read}</option>
                {(canWrite || s.access === 'write') && <option value="write">{ACCESS_LABEL.write}</option>}
              </select>
              <button
                type="button"
                aria-label={tr('Stop sharing with {username}', { username: s.username || s.group })}
                title={tr('Stop sharing')}
                className="rounded-mark p-1.5 text-faint hover:bg-lift"
                onClick={async () => {
                  await api.deletePeopleShare(s.id).catch((err) => toast(errorText(err), 'error'))
                  refresh()
                }}
              >
                <X className="h-4 w-4" />
              </button>
            </li>
          ))}
        </ul>
      )}
      {off && <p className="text-read text-warn">{tr('{reason}. You can still stop these shares.', { reason: trServer(info.data.reason) })}</p>}
      {!off && (
        <form onSubmit={add} className="flex flex-wrap items-center gap-2">
          <select
            aria-label={tr('Person or group')}
            value={who}
            onChange={(e) => setWho(e.target.value)}
            className="field min-w-0 flex-1"
          >
            <option value="">{tr('Choose a person or group…')}</option>
            {(people.data?.users ?? []).some((p) => !taken.has(`u${p.id}`)) && (
              <optgroup label={tr('People')}>
                {people.data!.users.filter((p) => !taken.has(`u${p.id}`)).map((p) => (
                  <option key={p.id} value={`u${p.id}`}>
                    {p.name}
                  </option>
                ))}
              </optgroup>
            )}
            {(people.data?.groups ?? []).some((g) => !taken.has(`g${g.id}`)) && (
              <optgroup label={tr('Groups')}>
                {people.data!.groups.filter((g) => !taken.has(`g${g.id}`)).map((g) => (
                  <option key={g.id} value={`g${g.id}`}>
                    {g.name}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
          <select aria-label={tr('Access')} value={access} onChange={(e) => setAccess(e.target.value as 'read' | 'write')} className="field">
            <option value="read">{ACCESS_LABEL.read}</option>
            {canWrite && <option value="write">{ACCESS_LABEL.write}</option>}
          </select>
          <Button type="submit" variant="primary" busy={busy} disabled={!who}>
            {tr('Share')}
          </Button>
        </form>
      )}
    </section>
  )
}
