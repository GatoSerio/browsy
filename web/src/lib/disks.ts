import type { Disk, DiskType } from '../api'
import { formatBytes } from './format'
import { tr } from './i18n'

export const diskType = (d: Disk): DiskType => d.type ?? 'usb'

// A disk of its own: has SMART health and a capacity worth showing.
export const isDrive = (d: Disk) => diskType(d) === 'usb' || diskType(d) === 'drive'

// Folders share the host's drive: their free space is the host's, not theirs.
export const isFolder = (d: Disk) => diskType(d) === 'folder' || diskType(d) === 'space'

export const isSpace = (d: Disk) => diskType(d) === 'space'

export const TYPE_LABEL: Record<DiskType, string> = {
  usb: tr('USB disk'),
  drive: tr('Drive'),
  folder: tr('Folder'),
  network: tr('Network share'),
  space: tr('Space'),
}

// Spaces, then disks, then "Folders & shares"; empty groups are dropped.
export function groupDisks(list: Disk[]): [string, Disk[]][] {
  const groups: [string, Disk[]][] = [
    [tr('Spaces'), list.filter(isSpace)],
    [tr('Disks'), list.filter(isDrive)],
    [tr('Folders & shares'), list.filter((d) => !isDrive(d) && !isSpace(d))],
  ]
  return groups.filter(([, l]) => l.length > 0)
}

export function spaceText(d: Disk) {
  if (!d.mounted) return tr('Not connected')
  if (isSpace(d)) return tr('{size} free', { size: formatBytes(d.freeBytes) })
  if (isFolder(d)) return tr('{size} free on the host’s drive', { size: formatBytes(d.freeBytes) })
  return tr('{size} free of {size2}', { size: formatBytes(d.freeBytes), size2: formatBytes(d.totalBytes) })
}

// The disks to list at the user's top level, as the server decides: whole
// disks and spaces; not the folder of home folders (My files opens theirs;
// admins see it if they ask in Account), nor disks only partly open (their
// folders are under Shared with me).
export function shownDisks(list: Disk[]): Disk[] {
  return list.filter((d) => d.top)
}
