import { setBar, useBar, type BarButton, type BarOpens } from '../lib/bar'
import { canMini } from '../lib/mini'
import { FIXED } from '../lib/sound'
import { Chip } from './Choice'
import { tr } from '../lib/i18n'

const BUTTONS: [BarButton, string][] = [
  ['heart', tr('Favourite')],
  ['back', tr('Previous')],
  ['order', tr('Shuffle and repeat')],
  ...(FIXED ? [] : [['volume', tr('Volume')] as [BarButton, string]]),
  ['sound', tr('Sound')],
  ['devices', tr('Play on another device')],
  ...(canMini ? [['mini', tr('Small player')] as [BarButton, string]] : []),
]
const OPENS: [BarOpens, string][] = [['player', tr('The player')], ['full', tr('Full screen')], ...(canMini ? [['mini', tr('Small player')] as [BarOpens, string]] : [])]

// How the bar at the bottom is, among the choices for the sound.
export default function BarOptions() {
  const { without, opens, wave } = useBar()
  return (
    <div role="group" aria-label={tr('Player bar')} className="space-y-3">
      <p className="font-medium">{tr('Player bar')}</p>
      <label className="flex items-center justify-between gap-3">
        <span className="text-soft">{tr('A press on the song opens')}</span>
        <select value={opens} onChange={(e) => setBar({ opens: e.target.value as BarOpens })} className="field shrink-0">
          {OPENS.map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
      </label>
      <label className="flex items-start gap-3">
        <input type="checkbox" checked={wave} onChange={(e) => setBar({ wave: e.target.checked })} />
        <span>
          <span>{tr('The wave of the song')}</span>
          <span className="block text-faint">{tr('Shows where it is loud and quiet, for songs of Music. It is made once for each song, the first time it plays.')}</span>
        </span>
      </label>
      {/* A phone has room for none of these. */}
      <div className="max-sm:hidden">
        <p className="mb-2 text-soft">{tr('Buttons')}</p>
        <div className="flex flex-wrap gap-2">
          {BUTTONS.map(([k, label]) => {
            const on = !without.includes(k)
            return (
              <Chip key={k} on={on} onClick={() => setBar({ without: on ? [...without, k] : without.filter((x) => x !== k) })}>
                {label}
              </Chip>
            )
          })}
        </div>
        <p className="mt-2 text-side text-faint">{tr('In a narrow window, only those that fit show.')}</p>
      </div>
    </div>
  )
}
