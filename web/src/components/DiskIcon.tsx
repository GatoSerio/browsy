import { Boxes, FolderSymlink, HardDrive, Network, Usb } from 'lucide-react'
import type { Disk } from '../api'
import { TYPE_LABEL, diskType } from '../lib/disks'
import { cx } from './ui'

const ICON = {
  usb: Usb,
  drive: HardDrive,
  folder: FolderSymlink,
  network: Network,
  space: Boxes,
}
const COLOR = {
  usb: 'text-accent',
  drive: 'text-accent',
  folder: 'text-warn',
  network: 'text-violet-300',
  space: 'text-good',
}

// Icon by kind: USB disk, other drive, bind-mounted folder, network share, space.
export default function DiskIcon({ disk, className, plain }: { disk: Disk; className?: string; plain?: boolean }) {
  const t = diskType(disk)
  const Icon = ICON[t]
  return <Icon className={cx('shrink-0', className, !plain && (disk.mounted ? COLOR[t] : 'text-faint'))} aria-label={TYPE_LABEL[t]} role="img" />
}

export function TypeLabel({ disk, className }: { disk: Disk; className?: string }) {
  return <span className={cx('shrink-0 rounded-mark bg-lift px-2 py-0.5 text-side text-faint', className)}>{TYPE_LABEL[diskType(disk)]}</span>
}
