import { useState } from 'react'
import type { Effective, LimitKey, Limits, LimitsUpdate } from '../api'
import { formatBytes } from '../lib/format'
import { QuotaInput } from './Space'
import { Button, Modal, cx, errorText, useToast } from './ui'

// Limits on a person or, as defaults for its members, on a group.
// A person's own value wins; otherwise the most generous of their groups'
// applies; otherwise there is no limit.

type Kind = 'bytes' | 'speed' | 'allow' | 'require' | 'days'
const FIELDS: { key: LimitKey; label: string; kind: Kind; hint: string }[] = [
  {
    key: 'quota',
    label: 'Space for their own files',
    kind: 'bytes',
    hint: 'My files, their trash and old versions, and what others add to folders they share.',
  },
  {
    key: 'maxFile',
    label: 'Largest file',
    kind: 'bytes',
    hint: 'Uploads and new files bigger than this are refused.',
  },
  {
    key: 'rateDown',
    label: 'Download speed',
    kind: 'speed',
    hint: 'All their downloads together, in the web app and the apps.',
  },
  {
    key: 'rateUp',
    label: 'Upload speed',
    kind: 'speed',
    hint: 'All their uploads together.',
  },
  {
    key: 'sharePeople',
    label: 'Share with people and groups',
    kind: 'allow',
    hint: 'What they shared already stays shared.',
  },
  {
    key: 'shareLinks',
    label: 'Make share links',
    kind: 'allow',
    hint: 'When off, their links stop working too.',
  },
  {
    key: 'linkPassword',
    label: 'Share links need a password',
    kind: 'require',
    hint: 'For new links.',
  },
  {
    key: 'linkMaxDays',
    label: 'Share links last at most',
    kind: 'days',
    hint: 'New links get this expiry when none is chosen.',
  },
]

const DEFAULTS: Required<Limits> = {
  quota: 0,
  maxFile: 0,
  rateDown: 0,
  rateUp: 0,
  sharePeople: true,
  shareLinks: true,
  linkPassword: false,
  linkMaxDays: 0,
}

// Limits as stored, with "no limit" where none is set.
export const withDefaults = (l: Limits): Effective => ({
  ...DEFAULTS,
  ...l,
  from: {},
})

export function formatSpeed(bps: number) {
  return `${formatBytes(bps)}/s`
}

// One value as people read it.
export function limitText(key: LimitKey, v: number | boolean | undefined): string {
  const f = FIELDS.find((x) => x.key === key)!
  if (v === undefined) return '—'
  switch (f.kind) {
    case 'bytes':
      return v ? formatBytes(v as number) : 'No limit'
    case 'speed':
      return v ? formatSpeed(v as number) : 'No limit'
    case 'days':
      return v ? `${v} ${v === 1 ? 'day' : 'days'}` : 'No limit'
    case 'allow':
      return v ? 'Allowed' : 'Not allowed'
    case 'require':
      return v ? 'Required' : 'Not required'
  }
}

export const hasLimits = (eff: Effective) => (Object.keys(DEFAULTS) as LimitKey[]).some((k) => eff[k] !== DEFAULTS[k])

// The limits that differ from "no limit", as short chips.
export function LimitsSummary({ eff, skip = [], className }: { eff: Effective; skip?: LimitKey[]; className?: string }) {
  const chips: string[] = []
  const on = (k: LimitKey) => !skip.includes(k) && eff[k] !== DEFAULTS[k]
  if (on('quota')) chips.push(`Space ${formatBytes(eff.quota)}`)
  if (on('maxFile')) chips.push(`Files up to ${formatBytes(eff.maxFile)}`)
  if (on('rateDown')) chips.push(`↓ ${formatSpeed(eff.rateDown)}`)
  if (on('rateUp')) chips.push(`↑ ${formatSpeed(eff.rateUp)}`)
  if (on('sharePeople')) chips.push('No sharing with people')
  if (on('shareLinks')) chips.push('No share links')
  if (on('linkPassword') && eff.shareLinks) chips.push('Links need a password')
  if (on('linkMaxDays') && eff.shareLinks) chips.push(`Links up to ${eff.linkMaxDays} days`)
  if (!chips.length) return null
  return (
    <div className={cx('flex flex-wrap gap-1.5', className)}>
      {chips.map((c) => (
        <span key={c} className="rounded-full bg-slate-800 px-2 py-0.5 text-xs text-slate-300">
          {c}
        </span>
      ))}
    </div>
  )
}

const SPEEDS = [
  ['KB/s', 1024],
  ['MB/s', 1024 ** 2],
] as const

function SpeedInput({ value, onChange }: { value: number; onChange: (v: number) => void }) {
  const [unit, setUnit] = useState<number>(value && value < 1024 ** 2 ? 1024 : 1024 ** 2)
  const [text, setText] = useState(value ? String(+(value / unit).toFixed(2)) : '')
  const update = (t: string, u: number) => {
    setText(t)
    setUnit(u)
    const n = parseFloat(t.replace(',', '.'))
    onChange(n > 0 ? Math.round(n * u) : 0)
  }
  return (
    <div className="flex items-center gap-2">
      <input
        inputMode="decimal"
        placeholder="No limit"
        value={text}
        onChange={(e) => update(e.target.value, unit)}
        className="w-28 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm outline-none focus:border-sky-500"
        aria-label="Speed"
      />
      <select value={unit} onChange={(e) => update(text, Number(e.target.value))} className="rounded-lg border border-slate-700 bg-slate-950 px-2 py-2 text-sm" aria-label="Unit">
        {SPEEDS.map(([l, u]) => (
          <option key={l} value={u}>
            {l}
          </option>
        ))}
      </select>
      {value > 0 && <span className="text-xs text-slate-500">≈ {Math.round((value * 8) / 1e6)} Mbit/s</span>}
    </div>
  )
}

function ValueInput({ kind, value, onChange }: { kind: Kind; value: number | boolean; onChange: (v: number | boolean) => void }) {
  switch (kind) {
    case 'bytes':
      return <QuotaInput value={value as number} onChange={onChange} />
    case 'speed':
      return <SpeedInput value={value as number} onChange={onChange} />
    case 'days':
      return (
        <div className="flex items-center gap-2">
          <input
            inputMode="numeric"
            placeholder="No limit"
            value={(value as number) || ''}
            onChange={(e) => onChange(Math.max(0, parseInt(e.target.value.replace(/\D/g, '') || '0', 10)))}
            className="w-24 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm outline-none focus:border-sky-500"
            aria-label="Days"
          />
          <span className="text-sm text-slate-400">days</span>
        </div>
      )
    case 'allow':
    case 'require': {
      const opts = kind === 'allow' ? (['Allowed', 'Not allowed'] as const) : (['Required', 'Not required'] as const)
      return (
        <div className="flex rounded-lg border border-slate-700 text-xs">
          {opts.map((o, i) => {
            const v = i === 0
            return (
              <button
                key={o}
                type="button"
                aria-pressed={value === v}
                onClick={() => onChange(v)}
                className={cx('px-2.5 py-1.5 first:rounded-l-lg last:rounded-r-lg', value === v ? 'bg-sky-700 text-white' : 'text-slate-400 hover:bg-slate-800')}
              >
                {o}
              </button>
            )
          })}
        </div>
      )
    }
  }
}

// Edits limits. For a person, a field not set shows what applies now
// (from their groups, or no limit).
export function LimitsEditor({ value, onChange, group, eff, admin, grouped }: { grouped?: boolean; value: Limits; onChange: (l: Limits) => void; group?: boolean; eff?: Effective; admin?: boolean }) {
  const fields = admin ? FIELDS.filter((f) => f.kind === 'bytes' || f.kind === 'speed') : FIELDS
  return (
    <div className="two space-y-3">
      {fields.map((f) => {
        const set = value[f.key] !== undefined
        const from = eff?.from[f.key]
        const inherited = eff && from !== undefined && from !== '' ? `${limitText(f.key, eff[f.key])} (from ${from})` : limitText(f.key, DEFAULTS[f.key])
        return (
          <div key={f.key} className="rounded-lg bg-slate-950 p-3">
            <div className="flex flex-wrap items-center gap-2">
              <span className="flex-1 text-sm text-slate-200">{f.label}</span>
              <select
                value={set ? 'set' : 'unset'}
                aria-label={`${f.label}: set here or not`}
                onChange={(e) => {
                  const next = { ...value }
                  if (e.target.value === 'set') (next as Record<string, unknown>)[f.key] = eff && !admin ? eff[f.key] : DEFAULTS[f.key]
                  else delete next[f.key]
                  onChange(next)
                }}
                className="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1 text-xs"
              >
                <option value="unset">{group || admin || !grouped ? 'Not set' : 'From their groups'}</option>
                <option value="set">{group ? 'Set for members' : 'Set for them'}</option>
              </select>
            </div>
            {set ? (
              <div className="mt-2">
                <ValueInput kind={f.kind} value={value[f.key]!} onChange={(v) => onChange({ ...value, [f.key]: v })} />
              </div>
            ) : (
              !group && <p className="mt-1 text-xs text-slate-400">Now: {inherited}</p>
            )}
            <p className="mt-1 text-xs text-slate-500">{f.hint}</p>
          </div>
        )
      })}
      {admin && <p className="text-xs text-slate-500">Admins can always share, and group defaults don’t apply to them.</p>}
    </div>
  )
}

// What changed between the stored limits and the edited ones, for the API.
export function limitsUpdate(before: Limits, after: Limits): LimitsUpdate {
  const set: Limits = {}
  const clear: LimitKey[] = []
  for (const f of FIELDS) {
    const a = after[f.key]
    if (a === undefined) {
      if (before[f.key] !== undefined) clear.push(f.key)
    } else if (a !== before[f.key]) {
      ;(set as Record<string, unknown>)[f.key] = a
    }
  }
  return { set, clear }
}

export function LimitsDialog({
  title,
  limits,
  eff,
  group,
  admin,
  grouped,
  intro,
  extra,
  onSave,
  onClose,
}: {
  title: string
  limits: Limits
  eff?: Effective
  group?: boolean
  admin?: boolean
  grouped?: boolean // the person is in a group
  intro?: React.ReactNode
  extra?: React.ReactNode
  onSave: (u: LimitsUpdate) => Promise<void>
  onClose: () => void
}) {
  const toast = useToast()
  const [value, setValue] = useState<Limits>(limits)
  const [busy, setBusy] = useState(false)
  return (
    <Modal title={title} onClose={onClose} dirty={JSON.stringify(value) !== JSON.stringify(limits)}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          setBusy(true)
          try {
            await onSave(limitsUpdate(limits, value))
            onClose()
          } catch (err) {
            toast(errorText(err), 'error')
          } finally {
            setBusy(false)
          }
        }}
      >
        {intro}
        <LimitsEditor value={value} onChange={setValue} group={group} eff={eff} admin={admin} grouped={grouped} />
        {extra}
        <div className="flex justify-end gap-2">
          <Button type="button" onClick={onClose}>
            Cancel
          </Button>
          <Button type="submit" variant="primary" busy={busy}>
            Save
          </Button>
        </div>
      </form>
    </Modal>
  )
}
