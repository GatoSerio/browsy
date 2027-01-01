import { Bell, X } from 'lucide-react'
import { DAY_REMINDERS, TIMED_REMINDERS, reminderText } from '../lib/reminders'
import { tr } from '../lib/i18n'
import { IconButton } from './ui'

// The reminders of an event, or of a task: those count from when it is due.
export default function ReminderList({ value, allDay, task, onChange }: { value: number[]; allDay: boolean; task?: boolean; onChange: (v: number[]) => void }) {
  const usual = allDay ? DAY_REMINDERS : TIMED_REMINDERS
  const next = [...(allDay ? [900, -540] : [30, 1440]), ...usual].find((m) => !value.includes(m))
  return (
    <div>
      <span className="mb-1 block text-read text-faint">{tr('Reminders')}</span>
      {value.map((m, i) => (
        <div key={m} className="mb-1.5 flex items-center gap-1">
          <select
            value={m}
            aria-label={tr('Reminder {x}', { x: i + 1 })}
            onChange={(e) => onChange(value.map((x) => (x === m ? Number(e.target.value) : x)))}
            className="field min-w-0 flex-1"
          >
            {[...new Set([...usual, m])]
              .filter((x) => x === m || !value.includes(x))
              .sort((a, b) => a - b)
              .map((x) => (
                <option key={x} value={x}>
                  {reminderText(x, allDay, task)}
                </option>
              ))}
          </select>
          <IconButton label={tr('Remove the reminder: {x}', { x: reminderText(m, allDay, task) })} onClick={() => onChange(value.filter((x) => x !== m))}>
            <X className="h-4 w-4" />
          </IconButton>
        </div>
      ))}
      {next !== undefined && value.length < 5 && (
        <button type="button" onClick={() => onChange([...value, next])} className="flex items-center gap-1.5 py-1 text-read text-accent hover:underline">
          <Bell className="h-4 w-4" /> {value.length ? tr('Add another') : tr('Add a reminder')}
        </button>
      )}
      {value.length > 0 && <p className="mt-1 text-side text-faint">{tr('Phones and apps that sync it remind you. This device can too: see “Remind me on this device” on the Calendar page.')}</p>}
    </div>
  )
}
