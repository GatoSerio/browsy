import type { Disk } from '../api'
import { COLORS } from './charts'
import { cx } from './ui'
import { tr } from '../lib/i18n'

// Used space; turns warning / critical colored past 90% / 97% (with the text
// beside it saying the same, so color is not the only cue).
export default function CapacityBar({ disk, className }: { disk: Disk; className?: string }) {
  const pct = disk.totalBytes ? (disk.usedBytes / disk.totalBytes) * 100 : 0
  const color = pct >= 97 ? COLORS.critical : pct >= 90 ? COLORS.warning : COLORS.series
  return (
    <div
      className={cx('h-2 overflow-hidden rounded-mark bg-lift', className)}
      role="meter"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(pct)}
      aria-label={tr('{pct}% used', { pct: Math.round(pct) })}
      title={tr('{pct}% used', { pct: Math.round(pct) })}
    >
      <div className="h-full rounded-r-[4px]" style={{ width: `${pct}%`, background: color }} />
    </div>
  )
}
