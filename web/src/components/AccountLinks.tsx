import { Link } from 'react-router'
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Mail } from 'lucide-react'
import { api, type AccountLink, type AdminUser } from '../api'
import { formatDate } from '../lib/format'
import { CopyButton } from './ShareDialog'
import { Button, Modal, errorText, useToast } from './ui'
import { rich, tr } from '../lib/i18n'

// Invite and reset links, as the admin hands them out: copy, show as a QR
// code for a phone, or email (when email is set up and they have an address).

export const useCanMail = () => useQuery({ queryKey: ['setup'], queryFn: api.setupNeeded }).data?.canMail ?? false

export function LinkDialog({ user, link, onClose }: { user: Pick<AdminUser, 'id' | 'username' | 'email'>; link: AccountLink; onClose: () => void }) {
  const canMail = useCanMail()
  const toast = useToast()
  const qc = useQueryClient()
  const [cur, setCur] = useState(link)
  const [sending, setSending] = useState(false)
  async function send() {
    setSending(true)
    try {
      setCur(await api.userLink(user.id, cur.kind, true))
      toast(tr('Emailed to {email}', { email: user.email }))
      qc.invalidateQueries({ queryKey: ['users'] })
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setSending(false)
    }
  }
  return (
    <Modal title={cur.kind === 'invite' ? tr('Invite for {username}', { username: user.username }) : cur.kind === 'enroll' ? tr('Activation link for {username}', { username: user.username }) : tr('Password reset for {username}', { username: user.username })} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-read text-soft">
          {tr('{x} It works once, until {date}.', { x: cur.kind === 'invite'
            ? tr('Send {username} this link. They choose their password and second step there, and are then logged in. Whoever opens it first gets the account, so send it only to them.', { username: user.username })
            : cur.kind === 'enroll'
            ? tr('With this link {username} chooses a new password and second step, also from outside. What they have works until then, and stops after. Whoever opens it first gets the account, so send it only to them.', { username: user.username })
            : tr('With this link {username} chooses a new password. Their current one works until then.', { username: user.username }), date: formatDate(cur.expiresAt) })}
        </p>
        {cur.url && (
          <>
            <div className="break-all rounded-control bg-ground p-3 font-mono text-side text-soft">{cur.url}</div>
            <div className="flex flex-wrap gap-2">
              <CopyButton text={cur.url} />
              {canMail && user.email && (
                <Button onClick={send} busy={sending}>
                  <Mail className="h-4 w-4" /> {cur.emailedTo ? tr('Email again') : tr('Email to {email}', { email: user.email })}
                </Button>
              )}
            </div>
            {cur.emailedTo && <p className="text-read text-good">{tr('Emailed to {emailedTo}.', { emailedTo: cur.emailedTo })}</p>}
            {!canMail && <p className="text-side text-faint">{rich('To email links, <a>set up email under Admin → Alerts</a>.', { a: (x) => <Link to="/admin?tab=alerts" onClick={onClose} className="text-accent hover:underline">{x}</Link> })}</p>}
            {canMail && !user.email && <p className="text-side text-faint">{tr('Add their email address to email it.')}</p>}
            {cur.qrPng && (
              <div className="flex flex-col items-center gap-1">
                <img src={cur.qrPng} alt={tr('QR code of the link for {username}', { username: user.username })} className="h-44 w-44 rounded-mark bg-white p-2" />
                <span className="text-side text-faint">{tr('Or open it on their phone with this code.')}</span>
              </div>
            )}
          </>
        )}
        <div className="flex justify-end">
          <Button variant="primary" onClick={onClose}>
            {tr('Done')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
