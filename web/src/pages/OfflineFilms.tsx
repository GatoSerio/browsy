import { useMemo, useState } from 'react'
import { Button } from '../components/ui'
import { tr } from '../lib/i18n'
import { device, keptItem, useKept } from '../modules/movies/device'
import OnDevice from '../modules/movies/OnDevice'
import { Playing, Screen } from '../modules/movies/Watch'

// The films kept on this device, when there is no connection. Here, and not
// with the rest of Movies, so that the app always has it.
export default function OfflineFilms() {
  const [open, setOpen] = useState('')
  const k = useKept()
  // As it was when it opened: what is noted of it while it plays doesn't
  // start it again.
  const item = useMemo(() => (k.ready ? keptItem(open) : undefined), [k.ready, open])
  return (
    <>
      <OnDevice onPlay={setOpen} />
      {open && (
        <Screen>
          {item ? (
            <Playing key={open} item={item} src={device} onLeave={() => setOpen('')} onNext={(n) => setOpen(n.id)} />
          ) : (
            <div className="flex h-full flex-col items-center justify-center gap-4">
              <p>{tr('This one isn’t on this device.')}</p>
              <Button onClick={() => setOpen('')}>{tr('Back')}</Button>
            </div>
          )}
        </Screen>
      )}
    </>
  )
}
