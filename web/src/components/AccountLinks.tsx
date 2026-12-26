import { Link } from 'react-router'
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Mail } from 'lucide-react'
import { api, type AccountLink, type AdminUser } from '../api'
import { formatDate } from '../lib/format'
import { CopyButton } from './ShareDialog'
import { Button, Modal, errorText, useToast } from './ui'

// Invite and reset links, as the admin hands them out: copy, show as a QR
// code for a phone, or email (when email is set up and they have an address).

export const useCanMail = () => useQuery({ queryKey: ['setup'], queryFn: api.setupNeeded }).data?.canMail ?? false

export function LinkDialog({ user, link, onClose }: { user: Pick<AdminUser, 'id' | 'username' | 'email'>; link: AccountLink; onClose: () => void }) {
  const canMail = useCanMail()
  const toast = useToast()
  const qc = useQueryClient()
  const [cur, setCur] = useState(link)
  const [sending, setSending] = useState(false)
  const invite = cur.kind === 'invite'
  async function send() {
    setSending(true)
    try {
      setCur(await api.userLink(user.id, cur.kind, true))
      toast(`Emailed to ${user.email}`)
      qc.invalidateQueries({ queryKey: ['users'] })
    } catch (e) {
      toast(errorText(e), 'error')
    } finally {
      setSending(false)
    }
  }
  return (
    <Modal title={invite ? `Invite for ${user.username}` : `Password reset for ${user.username}`} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm text-slate-300">
          {invite
            ? `Send ${user.username} this link. They choose their password there, and can then log in.`
            : `With this link ${user.username} chooses a new password. Their current one works until then.`}{' '}
          It works once, until {formatDate(cur.expiresAt)}.
        </p>
        {cur.url && (
          <>
            <div className="break-all rounded-lg bg-slate-950 p-3 font-mono text-xs text-slate-200">{cur.url}</div>
            <div className="flex flex-wrap gap-2">
              <CopyButton text={cur.url} />
              {canMail && user.email && (
                <Button onClick={send} busy={sending}>
                  <Mail className="h-4 w-4" /> {cur.emailedTo ? 'Email again' : `Email to ${user.email}`}
                </Button>
              )}
            </div>
            {cur.emailedTo && <p className="text-sm text-emerald-300">Emailed to {cur.emailedTo}.</p>}
            {!canMail && <p className="text-xs text-slate-500">To email links, <Link to="/admin?tab=alerts" onClick={onClose} className="text-sky-400 hover:underline">set up email under Admin → Alerts</Link>.</p>}
            {canMail && !user.email && <p className="text-xs text-slate-500">Add their email address to email it.</p>}
            {cur.qrPng && (
              <div className="flex flex-col items-center gap-1">
                <img src={cur.qrPng} alt={`QR code of the link for ${user.username}`} className="h-44 w-44 rounded bg-white p-2" />
                <span className="text-xs text-slate-400">Or open it on their phone with this code.</span>
              </div>
            )}
          </>
        )}
        <div className="flex justify-end">
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        </div>
      </div>
    </Modal>
  )
}
