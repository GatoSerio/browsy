import { useState } from 'react'
import { pushable } from '../lib/push'
import { setRemindHere, useRemindHere } from '../lib/reminders'
import { tr } from '../lib/i18n'
import { useToast } from './ui'

// Reminders on this device, for those who don't sync it or who rather have
// Browsy's.
export default function RemindHere() {
  const on = useRemindHere()
  const toast = useToast()
  const [busy, setBusy] = useState(false)
  return (
    <label className="mt-2 flex cursor-pointer items-start gap-2 border-t border-lift px-2 pt-3 pb-1 text-read">
      <input
        type="checkbox"
        checked={!!on}
        disabled={busy}
        onChange={async (e) => {
          setBusy(true)
          const wrong = await setRemindHere(e.target.checked)
          if (wrong) toast(wrong, 'error')
          setBusy(false)
        }}
        className="mt-0.5 h-4 w-4 shrink-0"
      />
      <span>
        {tr('Remind me on this device')}
        <span className="block text-side text-faint">
          {on === 'open' || (!on && !pushable())
            ? tr('Of events in the calendars that show on this device, while Browsy is open.')
            : tr('Of events in the calendars that show on this device, tasks and birthdays, also with Browsy closed.')}
        </span>
      </span>
    </label>
  )
}
