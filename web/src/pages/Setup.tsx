import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api } from '../api'
import { Button, Field, Input, errorText } from '../components/ui'
import { BackupText, BackupTick } from '../components/BackupNotice'
import { FullScreen } from '../App'
import { rich, tr } from '../lib/i18n'

// Making the first admin always asks for the setup code Browsy prints in its
// log, wherever the page is opened from.
export default function Setup() {
  const qc = useQueryClient()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [code, setCode] = useState('')
  const [understood, setUnderstood] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (password !== repeat) return setError(tr('Passwords do not match'))
    setBusy(true)
    setError('')
    try {
      await api.setup(username, password, code, understood)
      await qc.resetQueries()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <FullScreen>
      <form onSubmit={submit} className="w-full max-w-sm space-y-4 rounded-window bg-raised p-6">
        <div className="flex items-center gap-3">
          <img src="/icon.svg" alt="" className="h-10 w-10" />
          <h1 className="text-2xl font-semibold">{tr('Welcome to Browsy')}</h1>
        </div>
        <p className="text-read text-faint">{tr('Create the administrator account. You can add other people afterwards.')}</p>
        <Field label={tr('Setup code')}>
          <Input name="setup-code" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="off" autoCapitalize="characters" spellCheck={false} required />
          <span className="mt-1 block text-side text-faint">
            {rich('Find the code in Browsy’s log: <code>docker logs browsy</code> (or the <code2>BROWSY_SETUP_TOKEN</code2> you set). It proves you run this server.', { code: (x) => <code>{x}</code>, code2: (x) => <code>{x}</code> })}
          </span>
        </Field>
        <Field label={tr('Username')}>
          <Input id="username" name="username" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" autoCapitalize="off" autoFocus required />
        </Field>
        <Field label={tr('Password (at least 8 characters)')}>
          <Input id="new-password" name="new-password" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" minLength={8} required />
        </Field>
        <Field label={tr('Repeat password')}>
          <Input name="repeat-password" type="password" value={repeat} onChange={(e) => setRepeat(e.target.value)} autoComplete="new-password" required />
        </Field>
        <section aria-labelledby="no-backup" className="space-y-3 pt-2">
          <h2 id="no-backup" className="text-base font-semibold">
            {tr('Browsy is not a backup')}
          </h2>
          <BackupText />
          <BackupTick on={understood} onChange={setUnderstood} />
        </section>
        {error && <p className="text-read text-bad">{error}</p>}
        <Button type="submit" variant="primary" busy={busy} className="w-full">
          {tr('Create admin account')}
        </Button>
      </form>
    </FullScreen>
  )
}
