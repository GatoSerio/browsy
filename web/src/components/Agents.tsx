import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Bot, Pencil, Trash2 } from 'lucide-react'
import { api, type Agent, type AgentMay, type User } from '../api'
import { AREAS, MODULES } from '../modules'
import { formatDate } from '../lib/format'
import { useConfirmed } from '../lib/reauth'
import { cancelled } from '../lib/webauthn'
import { CopyButton } from './ShareDialog'
import { Button, IconButton, Input, LoadError, errorText, useDialogs, useToast } from './ui'
import { rich, tr, trc } from '../lib/i18n'

const areaName = (id: string) => AREAS.find((m) => m.id === id)?.label ?? id
const Mono = ({ children }: { children: string }) => <span className="font-mono break-all">{children}</span>

// AI agents, in Account: a key for each, and how to connect one. Shown once
// an admin lets agents in; the admin does so here.
export default function Agents({ user, title }: { user: User; title: (children: React.ReactNode) => React.ReactNode }) {
  const q = useQuery({ queryKey: ['agents'], queryFn: api.agents })
  const qc = useQueryClient()
  const toast = useToast()
  const dialogs = useDialogs()
  const confirmed = useConfirmed()
  const [created, setCreated] = useState<{ name: string; key: string } | null>(null)
  const [changing, setChanging] = useState(0)
  const box = useRef<HTMLDivElement>(null)
  const there = !!q.data
  useEffect(() => {
    if (there && location.hash === '#agents') box.current?.scrollIntoView({ block: 'center' })
  }, [there])
  const admin = user.role === 'admin'
  const run = async (f: () => Promise<unknown>) => {
    try {
      await f()
      await qc.invalidateQueries({ queryKey: ['agents'] })
    } catch (e) {
      if (!cancelled(e)) toast(errorText(e), 'error')
    }
  }
  if (q.isError && admin) return title(<LoadError query={q} />)
  if (!q.data || !q.data.may || (!q.data.on && !admin)) return null
  const { on, areas, agents } = q.data
  const url = `${location.origin}/mcp`

  return title(
    <div ref={box}>
      <p className="mb-3 text-read text-faint">
        {tr('An AI agent such as Claude can look through your library and suggest better names and details. You accept or refuse each one in Suggestions. Your playlists, shelves, tags and what to read or watch it changes at once, and it can add events and notes. It can’t delete or share anything.')}
      </p>
      {admin && (
        <label className="mb-3 flex min-h-10 items-start gap-2 text-read">
          <input type="checkbox" className="mt-1" checked={on} onChange={(e) => run(() => api.letAgentsIn(e.target.checked))} />
          <span>
            {tr('Let AI agents in')}
            <span className="block text-side text-faint">{tr('For everyone here, each with a key of their own. Off, no key works.')}</span>
          </span>
        </label>
      )}
      {on && (
        <>
          {created ? (
            <NewKey name={created.name} secret={created.key} url={url} onDone={() => setCreated(null)} />
          ) : (
            <Add areas={areas} onAdd={(name, may) => run(async () => setCreated(await confirmed(() => api.createAgent(name, may))))} />
          )}
          {agents.length > 0 && (
            <ul className="mt-3 divide-y divide-lift">
              {agents.map((a) => (
                <li key={a.id} className="py-2">
                  <div className="flex items-center gap-3">
                    <Bot className="h-5 w-5 shrink-0 text-accent" />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-read">{a.name}</p>
                      <p className="text-side text-faint">
                        {[...a.areas.map(areaName), a.pictures && trc('agent', 'Pictures')].filter(Boolean).join(', ')} · {a.lastUsed ? tr('last used {date}', { date: formatDate(a.lastUsed) }) : tr('not used yet')}
                      </p>
                    </div>
                    <IconButton label={tr('Choose what {name} may see', { name: a.name })} aria-expanded={changing === a.id} onClick={() => setChanging(changing === a.id ? 0 : a.id)}>
                      <Pencil className="h-4 w-4" />
                    </IconButton>
                    <IconButton
                      label={tr('Revoke {name}', { name: a.name })}
                      onClick={async () => {
                        const ok = await dialogs.confirm({ title: tr('Revoke this key?'), message: tr('“{name}” can’t come in any more. What it suggested stays.', { name: a.name }), confirm: tr('Revoke'), danger: true })
                        if (ok) await run(() => api.deleteAgent(a.id))
                      }}
                    >
                      <Trash2 className="h-4 w-4" />
                    </IconButton>
                  </div>
                  {changing === a.id && <Change a={a} areas={areas} onSave={(may) => run(async () => (await confirmed(() => api.changeAgent(a.id, may)), setChanging(0)))} />}
                </li>
              ))}
            </ul>
          )}
          <Link to="/suggestions" className="mt-3 inline-block text-read text-accent hover:underline">
            {tr('See the suggestions')}
          </Link>
        </>
      )}
    </div>,
  )
}

function May({ areas, may, onChange }: { areas: string[]; may: AgentMay; onChange: (may: AgentMay) => void }) {
  return (
    <fieldset className="mb-2 text-read">
      <legend className="text-faint">{tr('It may see')}</legend>
      <div className="flex flex-wrap items-center gap-x-4">
        {areas.map((a) => (
          <label key={a} className="flex min-h-10 items-center gap-2">
            <input type="checkbox" checked={may.areas.includes(a)} onChange={(e) => onChange({ ...may, areas: e.target.checked ? [...may.areas, a] : may.areas.filter((x) => x !== a) })} />
            {areaName(a)}
          </label>
        ))}
      </div>
      <p className="text-side text-faint">{tr('In Calendar, Contacts, Notes and Recipes it reads all that is written there, by you or shared with you. In Highlights in books, the passages you marked and your notes on them. In the others, names and details.')}</p>
      <label className="flex min-h-10 items-start gap-2 pt-2">
        <input type="checkbox" className="mt-1" checked={may.pictures} onChange={(e) => onChange({ ...may, pictures: e.target.checked })} />
        <span>
          {tr('Pictures and first pages too')}
          <span className="block text-side text-faint">{tr('A few moments of a film, a small photo, a cover, the first pages of a book or a document, when it asks. They go to the company that runs the agent.')}</span>
        </span>
      </label>
    </fieldset>
  )
}

function Add({ areas, onAdd }: { areas: string[]; onAdd: (name: string, may: AgentMay) => Promise<unknown> }) {
  const [name, setName] = useState('')
  const [may, setMay] = useState<AgentMay>({ areas: areas.filter((a) => MODULES.some((m) => m.id === a)), pictures: false })
  const [busy, setBusy] = useState(false)
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault()
        setBusy(true)
        await onAdd(name.trim(), may)
        setBusy(false)
      }}
    >
      <May areas={areas} may={may} onChange={setMay} />
      <div className="flex gap-2">
        <Input aria-label={tr('Name of the agent')} placeholder={tr('Name of the agent, such as Claude')} value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />
        <Button type="submit" className="shrink-0 whitespace-nowrap" busy={busy} disabled={!name.trim() || !may.areas.length}>
          {tr('Make a key')}
        </Button>
      </div>
    </form>
  )
}

// The key stays the same.
function Change({ a, areas, onSave }: { a: Agent; areas: string[]; onSave: (may: AgentMay) => Promise<unknown> }) {
  const [may, setMay] = useState<AgentMay>({ areas: a.areas, pictures: a.pictures })
  const [busy, setBusy] = useState(false)
  return (
    <div className="mt-2 rounded-control bg-raised p-3">
      <May areas={areas} may={may} onChange={setMay} />
      <Button
        busy={busy}
        disabled={!may.areas.some((x) => areas.includes(x))}
        onClick={async () => {
          setBusy(true)
          await onSave(may)
          setBusy(false)
        }}
      >
        {tr('Save')}
      </Button>
    </div>
  )
}

function NewKey({ name, secret, url, onDone }: { name: string; secret: string; url: string; onDone: () => void }) {
  const code = `claude mcp add --transport http browsy ${url} --header "Authorization: Bearer ${secret}"`
  return (
    <div className="rounded-control bg-good-wash p-3 text-read">
      <p className="mb-2">{rich('Key for {name}. Copy it now: it will not be shown again. Whoever has it can do what the agent can.', { name: <b>{name}</b> })}</p>
      <dl className="space-y-2">
        {([[tr('Address'), url], [tr('Key'), secret]] as const).map(([label, text]) => (
          <div key={label}>
            <dt className="text-side text-faint">{label}</dt>
            <dd className="flex items-center gap-2">
              <span className="min-w-0 flex-1 font-mono break-all">{text}</span>
              <CopyButton text={text} label={tr('Copy')} />
            </dd>
          </div>
        ))}
      </dl>
      <ul className="mt-3 list-disc space-y-2 pl-5 text-side text-soft">
        <li>{rich('<b>Claude</b> (web, computer and phone): Settings, Connectors, Add custom connector. Give it the address, choose to sign in with an API key, and paste the key.', { b: (x) => <b>{x}</b> })}</li>
        <li>
          {rich('<b>Claude Code:</b> {code}', { b: (x) => <b>{x}</b>, code: <Mono>{code}</Mono> })} <CopyButton text={code} label={tr('Copy')} />
        </li>
        <li>{rich('<b>Others:</b> a remote MCP server at the address, with the header {header} and the key.', { b: (x) => <b>{x}</b>, header: <Mono>{'Authorization: Bearer'}</Mono> })}</li>
      </ul>
      <p className="mt-2 text-side text-soft">{tr('Claude and most others come in over the internet, so Browsy’s address has to open from outside your home. What the agent reads here goes to the company that runs it: names and details, all that is in Calendar, Contacts, Notes and Recipes if you choose them, and what is in other files only if you let it see pictures.')}</p>
      <Button className="mt-2" variant="ghost" onClick={onDone}>
        {tr('Done')}
      </Button>
    </div>
  )
}
