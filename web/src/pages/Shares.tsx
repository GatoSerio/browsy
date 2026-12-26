import { useState } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Folder, FolderInput, Lock, Mail, Trash2, User as UserIcon, Users } from 'lucide-react'
import { api, sharingApi, type User } from '../api'
import { expiryText, shareUseText } from '../lib/links'
import { RequestActions, RequestSummary } from '../components/UploadRequestDialog'
import { useLinkEmail } from '../components/LinkEmail'
import { formatDate, kindOf, parentOf } from '../lib/format'
import PageHeader from '../components/PageHeader'
import FileIcon from '../components/FileIcon'
import { CopyButton, EXPIRY, shareStatus, shareUrl } from '../components/ShareDialog'
import { Button, IconButton, Spinner, cx, errorText, useDialogs, useToast } from '../components/ui'
import { filesUrl } from './Browser'

export default function Shares({ user }: { user: User }) {
  const [all, setAll] = useState(false)
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const shares = useQuery({ queryKey: ['shares', 'list', all], queryFn: () => api.shares({ all }), staleTime: 0 })
  const refresh = () => qc.invalidateQueries({ queryKey: ['shares'] })
  const email = useLinkEmail()
  const maxDays = user.limits?.linkMaxDays ?? 0

  return (
    <div>
      <PageHeader title="Shares">
        {user.role === 'admin' && (
          <label className="flex min-h-10 items-center gap-2 text-sm text-slate-300">
            <input type="checkbox" className="h-4 w-4" checked={all} onChange={(e) => setAll(e.target.checked)} /> Everyone’s links
          </label>
        )}
      </PageHeader>
      <div className="mx-auto max-w-4xl p-4 xl:max-w-none xl:px-6 xl:flex xl:items-start xl:gap-6">
        <div className="min-w-0 xl:flex-[3]">
          <h2 className="mb-3 hidden text-sm font-medium uppercase tracking-wide text-slate-400 xl:block">Links</h2>
          {shares.isLoading ? (
            <Spinner className="m-8" />
          ) : shares.isError ? (
            <p className="text-red-400">{errorText(shares.error)}</p>
          ) : shares.data!.length === 0 ? (
            <p className="py-10 text-center text-sm text-slate-400">
              No share links yet. In a folder, open a file’s menu and choose <span className="text-slate-200">Share…</span>
            </p>
          ) : (
            <ul className="divide-y divide-slate-800 rounded-xl border border-slate-800 bg-slate-900">
              {shares.data!.map((s) => {
                const st = shareStatus(s)
                return (
                  <li key={s.id} className="flex flex-wrap items-center gap-3 p-3">
                    {s.isDir ? <Folder className="h-7 w-7 shrink-0 text-sky-400" /> : <FileIcon kind={kindOf(s.name)} />}
                    <div className="min-w-0 flex-1 max-sm:basis-[calc(100%-2.5rem)]">
                      {s.label && <p className="truncate text-sm font-medium">{s.label}</p>}
                      <Link to={filesUrl(s.disk, s.isDir ? s.path : parentOf(s.path))} className="block truncate text-sm hover:underline">
                        {s.disk}/{s.path}
                      </Link>
                      <p className={cx('text-xs', st.tone === 'off' ? 'text-amber-300' : 'text-slate-500')}>
                        {s.hasPassword && <Lock className="mr-1 inline h-3 w-3" aria-label="Password protected" />}
                        {s.notify && <Mail className="mr-1 inline h-3 w-3" aria-label="Emails you when opened" />}
                        {s.revoked ? 'Turned off · ' : ''}
                        {expiryText(s.expiresAt, s.expired)} · created {formatDate(s.createdAt)}
                        {(all || s.owner !== user.username) && s.owner && ` by ${s.owner}`}
                      </p>
                      <p className="text-xs text-slate-500">{shareUseText(s)}</p>
                    </div>
                    {st.tone === 'ok' && <CopyButton text={shareUrl(s)} label="Copy" />}
                    {!s.revoked && (
                      <select
                        aria-label="Change when the link ends"
                        value=""
                        onChange={async (e) => {
                          await api.updateShare(s.id, { expiresDays: Number(e.target.value) }).catch((err) => toast(errorText(err), 'error'))
                          refresh()
                        }}
                        className="h-10 rounded-lg border border-slate-700 bg-slate-900 px-2 text-sm text-slate-300"
                      >
                        <option value="" disabled>
                          {s.expired ? 'Extend…' : 'Ends…'}
                        </option>
                        {EXPIRY.filter(([d]) => !maxDays || (d > 0 && d <= maxDays)).map(([d, label]) => (
                          <option key={d} value={d}>
                            {d ? `In ${label}` : 'Never'}
                          </option>
                        ))}
                      </select>
                    )}
                    {(s.notify || email.data?.canEmail) && (
                      <Button
                        variant="ghost"
                        title={s.notify ? 'Stop emailing me when this link is opened' : 'Email me when someone opens this link'}
                        onClick={async () => {
                          await api.updateShare(s.id, { notify: !s.notify }).catch((e) => toast(errorText(e), 'error'))
                          refresh()
                        }}
                      >
                        {s.notify ? 'Stop emails' : 'Email me'}
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      onClick={async () => {
                        await api.updateShare(s.id, { revoked: !s.revoked }).catch((e) => toast(errorText(e), 'error'))
                        refresh()
                      }}
                    >
                      {s.revoked ? 'Turn on' : 'Turn off'}
                    </Button>
                    <IconButton
                      label="Delete link"
                      onClick={async () => {
                        const ok = await dialogs.confirm({ title: 'Delete this link?', message: 'People who have it can no longer open it.', confirm: 'Delete', danger: true })
                        if (!ok) return
                        await api.deleteShare(s.id).catch((e) => toast(errorText(e), 'error'))
                        refresh()
                      }}
                    >
                      <Trash2 className="h-4 w-4 text-red-400" />
                    </IconButton>
                  </li>
                )
              })}
            </ul>
          )}
          <UploadRequests all={all} me={user.username} />
        </div>
        <PeopleShares me={user.username} />
      </div>
    </div>
  )
}

// What the person shared from My files with people and groups, what others
// shared from in it (its owner can stop those too), and what an admin
// opened to others in it (only an admin changes those).
function PeopleShares({ me }: { me: string }) {
  const qc = useQueryClient()
  const toast = useToast()
  const list = useQuery({ queryKey: ['people-shares', 'mine'], queryFn: () => api.peopleShares() })
  const shares = list.data?.shares ?? []
  if (shares.length === 0) return null
  return (
    <section className="mt-8 min-w-0 xl:mt-0 xl:flex-[2]">
      <h2 className="mb-3 text-sm font-medium uppercase tracking-wide text-slate-400">Shared with people</h2>
      <ul className="divide-y divide-slate-800 rounded-xl border border-slate-800 bg-slate-900">
        {shares.map((s) => (
          <li key={s.id} className="flex items-center gap-3 p-3">
            {s.groupId ? <Users className="h-6 w-6 shrink-0 text-sky-400" /> : <UserIcon className="h-6 w-6 shrink-0 text-sky-400" />}
            <div className="min-w-0 flex-1">
              <Link to={filesUrl(s.disk, parentOf(s.path))} className="block truncate text-sm hover:underline">
                {s.path.slice(s.path.lastIndexOf('/') + 1)}
              </Link>
              <p className="text-xs text-slate-500">
                {s.groupId ? `Group “${s.group}”` : s.username} · {s.access === 'write' ? 'can change' : 'can look'}
                {s.via !== undefined
                  ? ` · set by an admin on ${s.via ? `${s.disk}/${s.via}` : `all of ${s.disk}`}, which holds My files`
                  : s.byAdmin
                    ? ' · set by an admin'
                    : s.sharedBy !== me && ` · shared by ${s.sharedBy}`}
              </p>
            </div>
            {s.byAdmin ? (
              <span className="shrink-0 text-xs text-slate-500" title="An admin opened this to them. Ask an admin to change it.">
                Ask an admin to change
              </span>
            ) : (
              <Button
                variant="ghost"
                onClick={async () => {
                  await api.deletePeopleShare(s.id).catch((e) => toast(errorText(e), 'error'))
                  qc.invalidateQueries({ queryKey: ['people-shares'] })
                }}
              >
                Stop sharing
              </Button>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

// Upload links: people without an account send files into a folder.
function UploadRequests({ all, me }: { all: boolean; me: string }) {
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const list = useQuery({ queryKey: ['upload-requests', 'list', all], queryFn: () => sharingApi.uploadRequests({ all }), staleTime: 0 })
  return (
    <section className="mt-8">
      <h2 className="mb-3 text-sm font-medium uppercase tracking-wide text-slate-400">Upload links</h2>
      {list.isLoading ? (
        <Spinner className="m-4" />
      ) : list.isError ? (
        <p className="text-red-400">{errorText(list.error)}</p>
      ) : list.data!.length === 0 ? (
        <p className="py-6 text-center text-sm text-slate-400">
          No upload links yet. To let people send you files, open a folder’s menu and choose <span className="text-slate-200">Request files…</span>
        </p>
      ) : (
        <ul className="divide-y divide-slate-800 rounded-xl border border-slate-800 bg-slate-900">
          {list.data!.map((r) => (
            <li key={r.id} className="flex flex-wrap items-center gap-3 p-3">
              <FolderInput className="h-7 w-7 shrink-0 text-emerald-400" />
              <div className="min-w-0 flex-1 max-sm:basis-[calc(100%-2.5rem)]">
                <Link to={filesUrl(r.disk, r.path)} className="block truncate text-xs text-slate-400 hover:underline">
                  {r.disk}/{r.path}
                  {(all || r.owner !== me) && r.owner && ` · ${r.owner}`}
                </Link>
                <RequestSummary r={r} />
              </div>
              <RequestActions
                r={r}
                onDelete={async () => {
                  const ok = await dialogs.confirm({ title: 'Delete this upload link?', message: 'People who have it can no longer send files with it. Files already sent stay.', confirm: 'Delete', danger: true })
                  if (!ok) return
                  await sharingApi.deleteUploadRequest(r.id).catch((e) => toast(errorText(e), 'error'))
                  qc.invalidateQueries({ queryKey: ['upload-requests'] })
                }}
              />
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
