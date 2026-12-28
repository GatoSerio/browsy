import { useState } from 'react'
import { Link2 } from 'lucide-react'
import ShareDialog from '../../components/ShareDialog'
import { IconButton } from '../../components/ui'
import { tr } from '../../lib/i18n'

// A link to a song, an album, an artist or a playlist, for someone without
// an account. What it opens is LinkPage.
export const ShareMusic = ({ id, name, onClose }: { id: string; name: string; onClose: () => void }) => (
  <ShareDialog
    disk=""
    path={id}
    module="music"
    name={name}
    isDir={false}
    days={30}
    note={id.includes('-') ? tr('It shows what is there when it is opened: songs you add or take out later too.') : undefined}
    done={tr('Anyone with this link can listen and download')}
    onClose={onClose}
  />
)

export function ShareButton({ id, name }: { id: string; name: string }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <IconButton label={tr('Share')} onClick={() => setOpen(true)}>
        <Link2 className="h-5 w-5" />
      </IconButton>
      {open && <ShareMusic id={id} name={name} onClose={() => setOpen(false)} />}
    </>
  )
}
