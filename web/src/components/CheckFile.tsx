import { Link } from 'react-router'
import type { SuggestedItem } from '../api'
import { filesUrl } from '../pages/Browser'
import { parentOf } from '../lib/format'
import { tr } from '../lib/i18n'
import { Thumb } from './FileViews'

// The file or folder a suggestion is about: a small picture of it, that opens
// it in Files, where it is now.
export default function CheckFile({ item }: { item: SuggestedItem }) {
  let [disk, path] = [item.disk, item.path]
  if (item.state === 'done') {
    const to = (field: string) => item.changes.find((c) => c.field === field)?.to
    const into = to('folder')
    let dir = parentOf(path)
    if (into) [disk, dir] = [into.split('/')[0], into.split('/').slice(1).join('/')]
    path = [dir, to('name') ?? item.name].filter(Boolean).join('/')
  }
  const name = path.split('/').at(-1) ?? ''
  const folder = item.key.endsWith('/')
  return (
    <Link
      to={folder ? filesUrl(disk, path) : `${filesUrl(disk, parentOf(path))}?view=${encodeURIComponent(name)}`}
      className="press inline-flex h-11 w-11 shrink-0 items-center justify-center overflow-hidden rounded-control text-soft hover:bg-lift"
      aria-label={tr('Open {title}', { title: name })}
      title={tr('Open {title}', { title: name })}
    >
      <Thumb disk={disk} path={path} name={name} isDir={folder} className="h-full w-full object-cover" iconClass="h-6 w-6" />
    </Link>
  )
}
