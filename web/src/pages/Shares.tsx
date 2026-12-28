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
import { MODULES } from '../modules'
import { rich, tr } from '../lib/i18n'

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
      <PageHeader title={tr('Shares')}>
        {user.role === 'admin' && (
          <label className="flex min-h-10 items-center gap-2 text-read text-soft">
            <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> {tr('Everyone’s links')}
          </label>
        )}
      </PageHeader>
      <div className="mx-auto max-w-4xl p-4 xl:max-w-none xl:px-6 xl:flex xl:items-start xl:gap-6">
        <div className="min-w-0 xl:flex-[3]">
          <h2 className="mb-3 hidden text-base font-semibold text-ink xl:block">{tr('Links')}</h2>
          {shares.isLoading ? (
            <Spinner className="m-8" />
          ) : shares.isError ? (
            <p className="text-bad">{errorText(shares.error)}</p>
          ) : shares.data!.length === 0 ? (
            <p className="py-10 text-center text-read text-faint">
              {rich('No share links yet. In a folder, open a file’s menu and choose <s>Share…</s>', { s: (x) => <span className="text-soft">{x}</span> })}
            </p>
          ) : (
            <ul className="divide-y divide-lift rounded-card bg-raised">
              {shares.data!.map((s) => {
                const st = shareStatus(s)
                const module = MODULES.find((m) => m.id === s.module)
                return (
                  <li key={s.id} className="flex flex-wrap items-center gap-3 p-3">
                    {module ? <module.Icon className="h-7 w-7 shrink-0 text-accent" /> : s.isDir ? <Folder className="h-7 w-7 shrink-0 text-accent" /> : <FileIcon kind={kindOf(s.name)} />}
                    <div className="min-w-0 flex-1 max-sm:basis-[calc(100%-2.5rem)]">
                      {s.label && <p className="truncate text-read font-medium">{s.label}</p>}
                      <Link to={s.module ? (module?.linkTo?.(s.path) ?? '/') : filesUrl(s.disk, s.isDir ? s.path : parentOf(s.path))} className="block truncate text-read hover:underline">
                        {s.module ? (module?.label ?? s.module) : `${s.disk}/${s.path}`}
                      </Link>
                      <p className={cx('text-side', st.tone === 'off' ? 'text-warn' : 'text-faint')}>
                        {s.hasPassword && <Lock className="mr-1 inline h-3 w-3" aria-label={tr('Password protected')} />}
                        {s.notify && <Mail className="mr-1 inline h-3 w-3" aria-label={tr('Emails you when opened')} />}
                        {s.revoked ? tr('Turned off · ') : ''}
                        {tr('{expiresAt} · created {date}', { expiresAt: expiryText(s.expiresAt, s.expired), date: formatDate(s.createdAt) })}
                        {(all || s.owner !== user.username) && s.owner && tr(' by {owner}', { owner: s.owner })}
                      </p>
                      <p className="text-side text-faint">{shareUseText(s)}</p>
                    </div>
                    {st.tone === 'ok' && <CopyButton text={shareUrl(s)} label={tr('Copy')} />}
                    {!s.revoked && (
                      <select
                        aria-label={tr('Change when the link ends')}
                        value=""
                        onChange={async (e) => {
                          await api.updateShare(s.id, { expiresDays: Number(e.target.value) }).catch((err) => toast(errorText(err), 'error'))
                          refresh()
                        }}
                        className="field"
                      >
                        <option value="" disabled>
                          {s.expired ? tr('Extend…') : tr('Ends…')}
                        </option>
                        {EXPIRY.filter(([d]) => !maxDays || (d > 0 && d <= maxDays)).map(([d, label]) => (
                          <option key={d} value={d}>
                            {d ? tr('In {label}', { label }) : tr('Never')}
                          </option>
                        ))}
                      </select>
                    )}
                    {(s.notify || email.data?.canEmail) && (
                      <Button
                        variant="ghost"
                        title={s.notify ? tr('Stop emailing me when this link is opened') : tr('Email me when someone opens this link')}
                        onClick={async () => {
                          await api.updateShare(s.id, { notify: !s.notify }).catch((e) => toast(errorText(e), 'error'))
                          refresh()
                        }}
                      >
                        {s.notify ? tr('Stop emails') : tr('Email me')}
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      onClick={async () => {
                        await api.updateShare(s.id, { revoked: !s.revoked }).catch((e) => toast(errorText(e), 'error'))
                        refresh()
                      }}
                    >
                      {s.revoked ? tr('Turn on') : tr('Turn off')}
                    </Button>
                    <IconButton
                      label={tr('Delete link')}
                      onClick={async () => {
                        const ok = await dialogs.confirm({ title: tr('Delete this link?'), message: tr('People who have it can no longer open it.'), confirm: tr('Delete'), danger: true })
                        if (!ok) return
                        await api.deleteShare(s.id).catch((e) => toast(errorText(e), 'error'))
                        refresh()
                      }}
                    >
                      <Trash2 className="h-4 w-4 text-bad" />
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
      <h2 className="mb-3 text-base font-semibold text-ink">{tr('Shared with people')}</h2>
      <ul className="divide-y divide-lift rounded-card bg-raised">
        {shares.map((s) => (
          <li key={s.id} className="flex items-center gap-3 p-3">
            {s.groupId ? <Users className="h-6 w-6 shrink-0 text-accent" /> : <UserIcon className="h-6 w-6 shrink-0 text-accent" />}
            <div className="min-w-0 flex-1">
              <Link to={filesUrl(s.disk, parentOf(s.path))} className="block truncate text-read hover:underline">
                {s.path.slice(s.path.lastIndexOf('/') + 1)}
              </Link>
              <p className="text-side text-faint">
                {s.groupId ? tr('Group “{group}”', { group: s.group }) : s.username} · {s.access === 'write' ? tr('can change') : tr('can look')}
                {s.via !== undefined
                  ? tr(' · set by an admin on {x}, which holds My files', { x: s.via ? `${s.disk}/${s.via}` : tr('all of {disk}', { disk: s.disk }) })
                  : s.byAdmin
                    ? tr(' · set by an admin')
                    : s.sharedBy !== me && tr(' · shared by {sharedBy}', { sharedBy: s.sharedBy })}
              </p>
            </div>
            {s.byAdmin ? (
              <span className="shrink-0 text-side text-faint" title={tr('An admin opened this to them. Ask an admin to change it.')}>
                {tr('Ask an admin to change')}
              </span>
            ) : (
              <Button
                variant="ghost"
                onClick={async () => {
                  await api.deletePeopleShare(s.id).catch((e) => toast(errorText(e), 'error'))
                  qc.invalidateQueries({ queryKey: ['people-shares'] })
                }}
              >
                {tr('Stop sharing')}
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
      <h2 className="mb-3 text-base font-semibold text-ink">{tr('Upload links')}</h2>
      {list.isLoading ? (
        <Spinner className="m-4" />
      ) : list.isError ? (
        <p className="text-bad">{errorText(list.error)}</p>
      ) : list.data!.length === 0 ? (
        <p className="py-6 text-center text-read text-faint">
          {rich('No upload links yet. To let people send you files, open a folder’s menu and choose <s>Request files…</s>', { s: (x) => <span className="text-soft">{x}</span> })}
        </p>
      ) : (
        <ul className="divide-y divide-lift rounded-card bg-raised">
          {list.data!.map((r) => (
            <li key={r.id} className="flex flex-wrap items-center gap-3 p-3">
              <FolderInput className="h-7 w-7 shrink-0 text-good" />
              <div className="min-w-0 flex-1 max-sm:basis-[calc(100%-2.5rem)]">
                <Link to={filesUrl(r.disk, r.path)} className="block truncate text-side text-faint hover:underline">
                  {r.disk}/{r.path}
                  {(all || r.owner !== me) && r.owner && ` · ${r.owner}`}
                </Link>
                <RequestSummary r={r} />
              </div>
              <RequestActions
                r={r}
                onDelete={async () => {
                  const ok = await dialogs.confirm({ title: tr('Delete this upload link?'), message: tr('People who have it can no longer send files with it. Files already sent stay.'), confirm: tr('Delete'), danger: true })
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
