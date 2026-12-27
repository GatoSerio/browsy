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
  [1, '1 day'],
  [7, '7 days'],
  [30, '30 days'],
  [0, 'Never'],
]

export function shareStatus(s: Share): { label: string; tone: 'ok' | 'off' } {
  if (s.revoked) return { label: 'Turned off', tone: 'off' }
  if (s.expired) return { label: 'Expired', tone: 'off' }
  if (s.expiresAt) return { label: `Until ${formatDate(s.expiresAt)}`, tone: 'ok' }
  return { label: 'No expiry', tone: 'ok' }
}

export function CopyButton({ text, label = 'Copy link' }: { text: string; label?: string }) {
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
      {done ? <Check className="h-4 w-4 text-emerald-400" /> : <Copy className="h-4 w-4" />} {done ? 'Copied' : label}
    </Button>
  )
}

// Share one file or folder: with people (for what is in My files) and by a
// public link, and manage its existing links.
export default function ShareDialog({ disk, path, name, isDir, onClose }: { disk: string; path: string; name: string; isDir: boolean; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const existing = useQuery({ queryKey: ['shares', disk, path], queryFn: () => api.shares({ disk, path }), staleTime: 0 }) // counts change as people use it
  const limits = useQuery<User>({ queryKey: ['me'], queryFn: api.me }).data?.limits
  const maxDays = limits?.linkMaxDays ?? 0
  const needPassword = limits?.linkPassword ?? false
  const expiry = EXPIRY.filter(([d]) => !maxDays || (d > 0 && d <= maxDays))
  if (maxDays && !expiry.some(([d]) => d === maxDays)) expiry.push([maxDays, `${maxDays} days`])
  const [days, setDays] = useState(maxDays && maxDays < 7 ? maxDays : 7)
  const [usePassword, setUsePassword] = useState(false)
  const [password, setPassword] = useState('')
  // Text files can be shared for editing, live (the server checks it's text).
  const editable = !isDir && kindOf(name) === 'text'
  const [canEdit, setCanEdit] = useState(false)
  const [notify, setNotify] = useState(false)
  const email = useLinkEmail()
  const [busy, setBusy] = useState(false)
  const [created, setCreated] = useState<Share | null>(null)

  const create = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    try {
      const s = await api.createShare({ disk, path, expiresDays: days, password: usePassword || needPassword ? password : undefined, canEdit: editable && canEdit, notify })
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
    <Modal title={`Share “${name}”`} onClose={onClose}>
      <div className="two">
        <PeopleSection disk={disk} path={path} />
        {created ? (
          <div className="tall space-y-3">
            <p className="text-sm text-slate-300">
              Anyone with this link can{' '}
              {isDir ? 'browse and download this folder' : created.canEdit ? 'view, download and edit this file, live with everyone else who has it open' : 'view and download this file'}
              {created.hasPassword ? ' after entering the password' : ''}. {expiryText(created.expiresAt)}.
            </p>
            {privateOnly(created) && (
              <p className="rounded-lg border border-amber-700/60 bg-amber-950/40 p-3 text-sm text-amber-200">
                This link uses the address you’re on ({window.location.host}), which only works on your own network or tailnet. To share with anyone, ask an
                admin to set <code className="font-mono">BROWSY_SHARE_URL</code> to Browsy’s public address.
              </p>
            )}
            <Input readOnly value={shareUrl(created)} onFocus={(e) => e.currentTarget.select()} aria-label="Share link" className="font-mono text-sm" />
            <div className="flex justify-end gap-2">
              <CopyButton text={shareUrl(created)} />
              <Button variant="primary" onClick={onClose}>
                Done
              </Button>
            </div>
          </div>
        ) : limits && !limits.shareLinks ? (
          <p className="text-sm text-slate-400">Share links are turned off for you. Ask an admin if you need one.</p>
        ) : (
          <form onSubmit={create} className="tall space-y-4">
            <h3 className="text-sm font-medium text-slate-300">By link</h3>
            <p className="text-sm text-slate-400">
              Make a link for people without a Browsy account. They need to reach Browsy, so the link only works for people outside your network if
              Browsy is published on the internet (a Cloudflare Tunnel, Tailscale Funnel or a reverse proxy).
            </p>
            <fieldset>
              <legend className="mb-1.5 text-sm text-slate-300">Link works for</legend>
              <div className="flex flex-wrap gap-2">
                {expiry.map(([d, label]) => (
                  <button
                    key={d}
                    type="button"
                    aria-pressed={days === d}
                    onClick={() => setDays(d)}
                    className={cx('rounded-full border px-3 py-1.5 text-sm', days === d ? 'border-sky-500 bg-sky-950 text-sky-200' : 'border-slate-700 text-slate-300')}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </fieldset>
            {maxDays > 0 && <p className="-mt-2 text-xs text-slate-500">Your links can last at most {maxDays} days.</p>}
            {editable && (
              <label className="flex items-start gap-2 text-sm">
                <input type="checkbox" className="mt-1" checked={canEdit} onChange={(e) => setCanEdit(e.target.checked)} />
                <span>
                  Let them edit it
                  <span className="block text-xs text-slate-500">They type a name and edit alongside you. Their changes are saved under your name, and earlier versions are kept.</span>
                </span>
              </label>
            )}
            {needPassword ? (
              <p className="text-xs text-slate-500">Your links need a password.</p>
            ) : (
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={usePassword} onChange={(e) => setUsePassword(e.target.checked)} /> Require a password
              </label>
            )}
            {(usePassword || needPassword) && (
              <Field label="Password for the link">
                <Input type="text" value={password} onChange={(e) => setPassword(e.target.value)} minLength={8} required autoComplete="off" placeholder="At least 8 characters" />
              </Field>
            )}
            <EmailOption checked={notify} onChange={setNotify} what="Email me when someone opens this link" />
            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={onClose}>
                Cancel
              </Button>
              <Button type="submit" variant="primary" busy={busy}>
                Create link
              </Button>
            </div>
          </form>
        )}

        {existing.isLoading ? (
          <Spinner className="mt-4" />
        ) : (
          live.length > 0 && (
            <section className="mt-5 border-t border-slate-800 pt-4">
              <h3 className="mb-2 text-sm font-medium text-slate-300">Existing links</h3>
              <ul className="space-y-2">
                {live.map((s) => {
                  const st = shareStatus(s)
                  return (
                    <li key={s.id} className="flex flex-wrap items-center gap-2 text-sm">
                      <span className={cx('min-w-0 flex-1', st.tone === 'off' && 'text-slate-500')}>
                        {s.hasPassword && <Lock className="mr-1 inline h-3.5 w-3.5" aria-label="Password" />}
                        {s.canEdit && <Pencil className="mr-1 inline h-3.5 w-3.5" aria-label="Can edit" />}
                        {s.notify && <Mail className="mr-1 inline h-3.5 w-3.5" aria-label="Emails you" />}
                        {s.revoked ? 'Turned off' : expiryText(s.expiresAt, s.expired)}
                        <span className="block text-xs text-slate-500">{shareUseText(s)}</span>
                      </span>
                      {st.tone === 'ok' && <CopyButton text={shareUrl(s)} label="Copy" />}
                      {s.canEdit && (
                        <Button
                          variant="ghost"
                          onClick={async () => {
                            await api.updateShare(s.id, { canEdit: false }).catch((e) => toast(errorText(e), 'error'))
                            qc.invalidateQueries({ queryKey: ['shares'] })
                          }}
                        >
                          Stop editing
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        onClick={async () => {
                          await api.updateShare(s.id, { revoked: !s.revoked }).catch((e) => toast(errorText(e), 'error'))
                          qc.invalidateQueries({ queryKey: ['shares'] })
                        }}
                      >
                        {s.revoked ? 'Turn on' : 'Turn off'}
                      </Button>
                      {(s.notify || email.data?.canEmail) && (
                        <Button
                          variant="ghost"
                          onClick={async () => {
                            await api.updateShare(s.id, { notify: !s.notify }).catch((e) => toast(errorText(e), 'error'))
                            qc.invalidateQueries({ queryKey: ['shares'] })
                          }}
                        >
                          {s.notify ? 'Stop emails' : 'Email me'}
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

const ACCESS_LABEL = { read: 'Can look', write: 'Can change' } as const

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
    <section className="mb-5 border-b border-slate-800 pb-5">
      <h3 className="mb-1 text-sm font-medium text-slate-300">With people</h3>
      <p className="mb-3 text-sm text-slate-400">They find it at their top level, in Browsy and in the Nextcloud apps.</p>
      {shares.length > 0 && (
        <ul className="mb-3 space-y-2">
          {shares.map((s) => (
            <li key={s.id} className="flex items-center gap-2 text-sm">
              {s.groupId ? (
                <Users className="h-4 w-4 text-slate-400" aria-label="Group" />
              ) : (
                <Avatar id={s.userId ?? 0} name={s.username ?? '?'} version={people.data?.users.find((p) => p.id === s.userId)?.avatar} size={22} />
              )}
              <span className="min-w-0 flex-1 truncate">{s.username || s.group}</span>
              <select
                aria-label={`Access for ${s.username || s.group}`}
                value={s.access}
                disabled={busy || off}
                onChange={(e) => set(s.userId ? { userId: s.userId } : { groupId: s.groupId }, e.target.value as 'read' | 'write')}
                className="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1 text-sm"
              >
                <option value="read">{ACCESS_LABEL.read}</option>
                {(canWrite || s.access === 'write') && <option value="write">{ACCESS_LABEL.write}</option>}
              </select>
              <button
                type="button"
                aria-label={`Stop sharing with ${s.username || s.group}`}
                title="Stop sharing"
                className="rounded p-1.5 text-slate-400 hover:bg-slate-800"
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
      {off && <p className="text-sm text-amber-300">{info.data.reason}. You can still stop these shares.</p>}
      {!off && (
        <form onSubmit={add} className="flex flex-wrap items-center gap-2">
          <select
            aria-label="Person or group"
            value={who}
            onChange={(e) => setWho(e.target.value)}
            className="min-w-0 flex-1 rounded-lg border border-slate-700 bg-slate-900 px-2 py-2 text-sm"
          >
            <option value="">Choose a person or group…</option>
            {(people.data?.users ?? []).some((p) => !taken.has(`u${p.id}`)) && (
              <optgroup label="People">
                {people.data!.users.filter((p) => !taken.has(`u${p.id}`)).map((p) => (
                  <option key={p.id} value={`u${p.id}`}>
                    {p.name}
                  </option>
                ))}
              </optgroup>
            )}
            {(people.data?.groups ?? []).some((g) => !taken.has(`g${g.id}`)) && (
              <optgroup label="Groups">
                {people.data!.groups.filter((g) => !taken.has(`g${g.id}`)).map((g) => (
                  <option key={g.id} value={`g${g.id}`}>
                    {g.name}
                  </option>
                ))}
              </optgroup>
            )}
          </select>
          <select aria-label="Access" value={access} onChange={(e) => setAccess(e.target.value as 'read' | 'write')} className="rounded-lg border border-slate-700 bg-slate-900 px-2 py-2 text-sm">
            <option value="read">{ACCESS_LABEL.read}</option>
            {canWrite && <option value="write">{ACCESS_LABEL.write}</option>}
          </select>
          <Button type="submit" variant="primary" busy={busy} disabled={!who}>
            Share
          </Button>
        </form>
      )}
    </section>
  )
}
