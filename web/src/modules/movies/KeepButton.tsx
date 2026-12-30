import { useState } from 'react'
import { useNavigate } from 'react-router'
import { HardDriveDownload, Smartphone } from 'lucide-react'
import { Button, errorText, useDialogs, useToast } from '../../components/ui'
import { count } from '../../lib/counts'
import { formatBytes } from '../../lib/format'
import { tr, trc } from '../../lib/i18n'
import { moviesApi, type Item, type Season } from './api'
import { canKeep, howOf, keep, letGo, useKept } from './device'

// To see it without a connection.
export function KeepButton({ item }: { item: Item }) {
  const k = useKept()
  const { confirm } = useDialogs()
  const toast = useToast()
  if (!canKeep || !item.keeps || !item.file) return null
  const has = k.films.get(item.id)
  if (!has && !howOf(item)) return null // this browser can't play it
  return (
    <Button
      aria-pressed={!!has}
      onClick={async () => {
        try {
          if (!has) await keep([item])
          else if (await confirm({ title: tr('Take “{name}” off this device?', { name: item.title }), message: tr('It stays in Browsy, and plays with a connection.'), confirm: tr('Take off') })) await letGo([item.id])
        } catch (e) {
          toast(errorText(e), 'error')
        }
      }}
    >
      {has ? <Smartphone className="h-4 w-4 text-accent" /> : <HardDriveDownload className="h-4 w-4" />}
      {has?.done ? tr('On this device') : has ? tr('Bringing it: {got}', { got: has.whole ? `${Math.floor((100 * has.got) / item.size!)}%` : formatBytes(has.got) }) : tr('Keep on this device')}
    </Button>
  )
}

// Those of a season that weren't seen.
export function KeepSeason({ season }: { season: Season }) {
  const k = useKept()
  const { confirm } = useDialogs()
  const toast = useToast()
  const navigate = useNavigate()
  const [busy, setBusy] = useState(false)
  const left = season.episodes.filter((e) => !e.seen && !k.films.has(e.id))
  if (!canKeep || !k.ready || !left.length) return null
  const go = async () => {
    setBusy(true)
    try {
      const items: Item[] = []
      for (const e of left) items.push(await moviesApi.item(e.id))
      const mine = items.filter((i) => howOf(i))
      const { quota = 0, usage = 0 } = await navigator.storage.estimate()
      const size = mine.reduce((n, i) => n + i.size!, 0)
      if (!mine.length) toast(tr('This browser can’t play them.'), 'error')
      else if (await confirm({ title: tr('Keep {n} on this device?', { n: count(mine.length, 'episode') }), message: tr('They take about {size}. This browser has {room} for Browsy.', { size: formatBytes(size), room: formatBytes(Math.max(0, quota - usage)) }), confirm: trc('device', 'Keep') })) {
        await keep(mine)
        navigate('/movies/device')
      }
    } catch (e) {
      toast(errorText(e), 'error')
    }
    setBusy(false)
  }
  return (
    <Button small variant="ghost" busy={busy} onClick={go}>
      <HardDriveDownload className="h-4 w-4" /> {tr('Keep those not seen here')}
    </Button>
  )
}
