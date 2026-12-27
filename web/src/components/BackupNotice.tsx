import { useState } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ShieldAlert, X } from 'lucide-react'
import { api, type User } from '../api'
import { formatShortDate } from '../lib/format'
import { Button, IconButton, Modal, errorText, useToast } from './ui'
import { rich, tr } from '../lib/i18n'

// Browsy is not a backup: said once to everyone, accepted by admins (in
// setup, or here after an update), and kept in sight in Admin for as long as
// there is no scheduled copy.

const LICENCE = 'https://github.com/gatoserio/browsy/blob/main/LICENSE.md'

export function BackupText() {
  return (
    <div className="space-y-3 text-read text-soft">
      <p>{tr('Disks fail, and people make mistakes. Keep a second copy of anything you can’t lose, on another device.')}</p>
      <p>{tr('A scheduled copy to another disk of this server helps when a disk fails. Against theft, fire or a broken server, only a copy somewhere else does.')}</p>
      <p>
        {rich('Browsy comes as it is, without any warranty. As far as the law allows, its makers are not liable for lost data. The <a>licence</a> has the exact words.', { a: (x) => <a href={LICENCE} target="_blank" rel="noreferrer" className="text-accent underline">{x}</a> })}
      </p>
    </div>
  )
}

export function BackupTick({ on, onChange }: { on: boolean; onChange: (on: boolean) => void }) {
  return (
    <label className="flex cursor-pointer items-start gap-3 rounded-control bg-lift/60 p-3 text-read">
      <input type="checkbox" checked={on} onChange={(e) => onChange(e.target.checked)} required className="mt-0.5" />
      {tr('I understand that backups are up to me, not Browsy.')}
    </label>
  )
}

function useAccept() {
  const qc = useQueryClient()
  const toast = useToast()
  return async () => {
    try {
      await api.acceptBackupNotice()
      qc.setQueryData<User>(['me'], (me) => me && { ...me, backupNotice: true })
    } catch (e) {
      toast(errorText(e), 'error')
    }
  }
}

// For an admin who hasn't accepted it yet. Closed without that, it comes
// back the next time Browsy is opened.
export function BackupWindow({ user }: { user: User }) {
  const [later, setLater] = useState(false)
  const [on, setOn] = useState(false)
  const [busy, setBusy] = useState(false)
  const accept = useAccept()
  if (user.role !== 'admin' || user.backupNotice || later) return null
  return (
    <Modal title={tr('Browsy is not a backup')} onClose={() => setLater(true)}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          await accept()
          setBusy(false)
        }}
      >
        <BackupText />
        <BackupTick on={on} onChange={setOn} />
        <div className="flex justify-end gap-2">
          <Button type="button" onClick={() => setLater(true)}>
            {tr('Later')}
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!on}>
            {tr('Continue')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

// For everyone else, who can't set up backups: one line on the first page, once.
export function BackupLine({ user }: { user: User }) {
  const accept = useAccept()
  if (user.role === 'admin' || user.backupNotice) return null
  return (
    <div className="mb-4 flex items-center gap-3 rounded-card bg-raised py-2 pr-2 pl-4 text-read">
      <ShieldAlert className="h-5 w-5 shrink-0 text-warn" />
      <p className="min-w-0 flex-1">{tr('Browsy is not a backup. Ask whoever runs this server how your files are backed up.')}</p>
      <IconButton label={tr('Got it')} onClick={accept}>
        <X className="h-5 w-5" />
      </IconButton>
    </div>
  )
}

// In Admin: no second copy that Browsy knows of, or one that didn't work.
export function BackupReminder() {
  const { data } = useQuery({ queryKey: ['copy-jobs'], queryFn: api.copyJobs })
  if (!data) return null
  const on = data.filter((j) => j.enabled)
  const bad = on.find((j) => j.lastStatus === 'failed' || j.lastStatus === 'partial')
  if (on.length && !bad) return null
  return (
    <p className="flex items-start gap-3 px-4 pt-3 text-read text-soft">
      <ShieldAlert className="mt-0.5 h-5 w-5 shrink-0 text-warn" />
      <span>
        {bad ? (
          <>
            {bad.lastStatus === 'failed' ? tr('The scheduled copy “{name}” failed', { name: bad.name }) : tr('The scheduled copy “{name}” had problems', { name: bad.name })}
            {bad.lastEnd && tr(' on {date}', { date: formatShortDate(bad.lastEnd) })}.{' '}
          </>
        ) : (
          <>{tr('No scheduled copy is on, so Browsy keeps no second copy of your files. If you back them up another way, that’s fine.')} </>
        )}
        <Link to="/admin?tab=copies" className="text-accent underline">
          {bad ? tr('See what happened') : tr('Set one up')}
        </Link>
      </span>
    </p>
  )
}
