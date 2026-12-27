import { CircleAlert, CircleCheck, CircleHelp, Moon, OctagonAlert, Plug } from 'lucide-react'
import type { HealthStatus } from '../api'
import { COLORS } from './charts'
import { cx } from './ui'
import { tr } from '../lib/i18n'

const LOOK: Record<HealthStatus, { label: string; color: string; Icon: typeof CircleCheck }> = {
  ok: { label: tr('Healthy'), color: COLORS.good, Icon: CircleCheck },
  warning: { label: tr('Warning'), color: COLORS.warning, Icon: CircleAlert },
  failing: { label: tr('Failing'), color: COLORS.critical, Icon: OctagonAlert },
  unknown: { label: tr('Unknown'), color: COLORS.ink2, Icon: CircleHelp },
  asleep: { label: tr('Asleep'), color: COLORS.ink2, Icon: Moon },
  unsupported: { label: tr('No SMART'), color: COLORS.ink2, Icon: CircleHelp },
  'no-access': { label: tr('No SMART access'), color: COLORS.ink2, Icon: CircleHelp },
  offline: { label: tr('Offline'), color: COLORS.ink2, Icon: Plug },
}

export const healthLabel = (s: HealthStatus) => LOOK[s]?.label ?? s

// Status always shows as icon + word; color is never the only cue.
export default function HealthBadge({ status, asleep, className }: { status: HealthStatus; asleep?: boolean; className?: string }) {
  const { label, color, Icon } = LOOK[status] ?? LOOK.unknown
  return (
    <span className={cx('inline-flex items-center gap-1 text-side font-medium text-soft', className)}>
      <Icon className="h-4 w-4 shrink-0" style={{ color }} aria-hidden />
      {label}
      {asleep && status !== 'asleep' && <Moon className="h-3.5 w-3.5 text-faint" aria-label={tr('asleep')} />}
    </span>
  )
}
