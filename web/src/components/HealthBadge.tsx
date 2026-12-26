import { CircleAlert, CircleCheck, CircleHelp, Moon, OctagonAlert, Plug } from 'lucide-react'
import type { HealthStatus } from '../api'
import { COLORS } from './charts'
import { cx } from './ui'

const LOOK: Record<HealthStatus, { label: string; color: string; Icon: typeof CircleCheck }> = {
  ok: { label: 'Healthy', color: COLORS.good, Icon: CircleCheck },
  warning: { label: 'Warning', color: COLORS.warning, Icon: CircleAlert },
  failing: { label: 'Failing', color: COLORS.critical, Icon: OctagonAlert },
  unknown: { label: 'Unknown', color: COLORS.ink2, Icon: CircleHelp },
  asleep: { label: 'Asleep', color: COLORS.ink2, Icon: Moon },
  unsupported: { label: 'No SMART', color: COLORS.ink2, Icon: CircleHelp },
  'no-access': { label: 'No SMART access', color: COLORS.ink2, Icon: CircleHelp },
  offline: { label: 'Offline', color: COLORS.ink2, Icon: Plug },
}

export const healthLabel = (s: HealthStatus) => LOOK[s]?.label ?? s

// Status always shows as icon + word; color is never the only cue.
export default function HealthBadge({ status, asleep, className }: { status: HealthStatus; asleep?: boolean; className?: string }) {
  const { label, color, Icon } = LOOK[status] ?? LOOK.unknown
  return (
    <span className={cx('inline-flex items-center gap-1 text-xs font-medium text-slate-200', className)}>
      <Icon className="h-4 w-4 shrink-0" style={{ color }} aria-hidden />
      {label}
      {asleep && status !== 'asleep' && <Moon className="h-3.5 w-3.5 text-slate-500" aria-label="asleep" />}
    </span>
  )
}
