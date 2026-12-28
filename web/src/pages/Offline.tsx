import { useEffect, useRef } from 'react'
import { WifiOff } from 'lucide-react'
import PlayerBar from '../components/PlayerBar'
import { Button, Spinner } from '../components/ui'
import { ActivityProvider } from '../lib/activity'
import { tr } from '../lib/i18n'
import OnDevice from '../modules/music/OnDevice'
import { useKept } from '../modules/music/device'

// What Browsy is when it opens without its server: the music kept on this
// device. It becomes all of Browsy once the server answers.
export default function Offline({ busy, retry }: { busy: boolean; retry: () => void }) {
  const k = useKept()
  const again = useRef(retry)
  again.current = retry
  useEffect(() => {
    const go = () => again.current()
    const id = setInterval(go, 20_000)
    addEventListener('online', go)
    return () => (clearInterval(id), removeEventListener('online', go))
  }, [])
  const top = (
    <Button busy={busy} onClick={retry}>
      {tr('Try again')}
    </Button>
  )
  if (!k.ready) return <Spinner className="m-8" />
  if (!k.sets.length)
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center gap-4 p-4 text-center">
        <p className="text-bad">{tr('Cannot reach the Browsy server.')}</p>
        {top}
      </div>
    )
  return (
    <ActivityProvider>
      <div className="mx-auto min-h-dvh max-w-5xl px-4 pt-[env(safe-area-inset-top)] pb-[var(--dock-h,1rem)]">
        <header className="mb-4 flex flex-wrap items-center gap-3 border-b border-lift py-3">
          <img src="/icon.svg" alt="" className="h-8 w-8" />
          <h1 className="text-lg font-semibold">{tr('On this device')}</h1>
          <span className="flex flex-1 items-center gap-2 text-read text-warn">
            <WifiOff className="h-4 w-4 shrink-0" /> {tr('No connection to Browsy')}
          </span>
          {top}
        </header>
        <OnDevice />
      </div>
      <PlayerBar />
    </ActivityProvider>
  )
}
